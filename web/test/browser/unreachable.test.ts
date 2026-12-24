// What a device shows when the instance, a file or the network is missing, and
// after an update. A small proxy stands between the browser and the program.
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer, request } from "node:http";
import type { AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, type TestContext, test } from "node:test";
import { makeCertificate, startApp, stopApp } from "./app.ts";
import { keptFiles, Page, unreachableFiles } from "./browser.ts";

/** What the proxy does: with everything, and with single files. */
interface Network {
  all: "pass" | "cut" | "silent" | "bad gateway";
  lost: string;
  silent: string;
  /** Changes files as a new version of the program would. */
  updated: boolean;
}

function change(path: string, text: string): string {
  if (path === "/js/main.js") return `${text}\ndocument.body.dataset.version = "next";`;
  if (path === "/unreachable.html") return text.replaceAll("<h1>", "<h1>Next: ");
  return text;
}

async function startNetwork(t: TestContext, address: string): Promise<{ network: Network; url: string }> {
  const network: Network = { all: "pass", lost: "", silent: "", updated: false };
  const { host, port } = new URL(address);
  const server = createServer((req, res) => {
    const path = req.url ?? "";
    if (network.all === "silent" || network.silent === path) return;
    if (network.all === "cut" || network.lost === path) return void res.destroy();
    if (network.all === "bad gateway") return void res.writeHead(502).end("no answer");
    const headers = { ...req.headers, host };
    const mark = network.updated ? '"next-' : '"';
    const known = String(headers["if-none-match"] ?? "");
    delete headers["if-none-match"];
    if (known.startsWith(mark) && (network.updated || !known.startsWith('"next-')))
      headers["if-none-match"] = known.replace(mark, '"');
    request({ port, host: "127.0.0.1", path, method: req.method, headers }, (answer) => {
      const parts: Buffer[] = [];
      answer.on("data", (part) => parts.push(part));
      answer.on("end", () => {
        const sent = { ...answer.headers };
        delete sent["content-length"];
        if (sent.etag) sent.etag = sent.etag.replace('"', mark);
        const body = Buffer.concat(parts);
        res.writeHead(answer.statusCode ?? 500, sent);
        res.end(network.updated && body.length > 0 ? changed(path, body) : body);
      });
    }).end();
  });
  const changed = (path: string, body: Buffer) =>
    /\.(js|html)$/.test(path) ? change(path, body.toString()) : body;
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  return { network, url: `http://127.0.0.1:${(server.address() as AddressInfo).port}/` };
}

const state = (name: string) => `document.body?.dataset.state === "${name}"`;
const visible =
  "[...document.querySelectorAll('.reload')].filter((e) => e.checkVisibility({ visibilityProperty: true }))";
const shown = (page: Page) => page.evaluate<string>("document.body.innerText");

/** Loads again with the link of the page, and waits for the result. */
async function again(page: Page, expected: string): Promise<void> {
  await page.evaluate("window.before = true");
  // The script that chooses the language runs after the page is there.
  await page.waitFor(`${visible}.length === 1`);
  await page.evaluate(`${visible}[0].click()`);
  await page.waitFor(`!window.before && ${state(expected)}`);
}

describe("a device without the instance", { concurrency: true }, () => {
  for (const [language, texts] of [
    [
      "de-CH",
      {
        incomplete: "wurde nicht vollständig geladen",
        unreachable: "ist nicht erreichbar",
        other: "cannot be reached",
        message: "Dieses Gerät braucht eine Verbindung zum Computer",
      },
    ],
    [
      "fr-CH, en",
      {
        incomplete: "did not load completely",
        unreachable: "cannot be reached",
        other: "ist nicht erreichbar",
        message: "This device needs a connection to the computer",
      },
    ],
  ] as const) {
    test(`in ${language}`, { timeout: 60_000 }, async (t) => {
      const root = mkdtempSync(join(tmpdir(), "app-"));
      t.after(() => rmSync(root, { recursive: true, force: true }));
      makeCertificate(root);
      const { app, address } = await startApp(t, root);
      const { network, url } = await startNetwork(t, address);
      const page = await Page.launch(language);
      t.after(() => page.close());

      // One of many scripts is lost. The link of an invitation survives.
      network.lost = "/js/rows.js";
      await page.send("Page.navigate", { url: `${url}#invite=synthetic` });
      await page.waitFor(state("failed"));
      assert.match(await shown(page), new RegExp(texts.incomplete));
      await again(page, "failed");
      assert.equal(await page.evaluate("location.hash"), "#invite=synthetic");

      // The scripts are there, but the first answer of the API is not.
      network.lost = "/api/v1/currencies";
      await again(page, "failed");
      assert.equal(await page.evaluate("location.hash"), "");
      assert.match(await shown(page), new RegExp(texts.incomplete));
      network.lost = "/js/rows.js";
      await again(page, "failed");
      assert.equal(await page.evaluate("location.hash"), "#invite=synthetic");
      network.lost = "/api/v1/session";
      await again(page, "failed");
      assert.match(await shown(page), new RegExp(texts.message));
      network.lost = "";
      await again(page, "needs_link");

      // A script that never ends to load; ten seconds pass at once.
      network.silent = "/js/rows.js";
      await page.send("Page.navigate", { url: "about:blank" });
      void page.send("Page.navigate", { url });
      await page.waitFor("document.querySelector('#not-loaded')?.getAnimations().length");
      assert.equal(await page.evaluate(`${visible}.length`), 0);
      await page.evaluate("document.querySelector('#not-loaded').getAnimations()[0].finish()");
      network.silent = "";
      await again(page, "needs_link");

      await page.waitFor("navigator.serviceWorker.controller");
      assert.deepEqual(await keptFiles(page), unreachableFiles);

      // Nobody answers, or only a proxy. The address stays.
      await page.evaluate("history.replaceState(null, '', '#/month')");
      network.all = "cut";
      await page.send("Page.reload");
      await page.waitFor(`${state("unreachable")} && ${visible}.length === 1`);
      const text = await shown(page);
      assert.match(text, new RegExp(texts.unreachable));
      assert.equal(text.includes(texts.other), false, "only one language");
      assert.equal(
        await page.evaluate("document.documentElement.lang"),
        texts.other === "cannot be reached" ? "de" : "en",
      );
      assert.equal(await page.evaluate("getComputedStyle(document.body).display"), "grid", "with its style");
      assert.equal(await page.evaluate("document.documentElement.scrollWidth <= innerWidth"), true);
      network.all = "bad gateway";
      await again(page, "unreachable");
      assert.equal(await page.evaluate("location.hash"), "#/month");
      network.all = "pass";
      await again(page, "needs_link");

      // A new version is used at once, also for the page that is kept.
      assert.equal(await page.evaluate("document.body.dataset.version"), undefined);
      network.updated = true;
      await page.send("Page.reload");
      await page.waitFor(`${state("needs_link")} && document.body.dataset.version === "next"`);
      await page.waitFor(
        "caches.match('/unreachable.html').then((file) => file.text()).then((text) => text.includes('Next: '))",
      );
      assert.deepEqual(await keptFiles(page), unreachableFiles);

      // A computer that sleeps stays silent.
      network.all = "silent";
      await page.send("Page.reload");
      await page.waitFor(state("unreachable"));
      assert.match(await shown(page), /Next: /);
      network.all = "pass";
      await page.evaluate("window.dispatchEvent(new Event('online'))");
      await page.waitFor(state("needs_link"));

      assert.deepEqual(page.problems, []);
      await stopApp(app);
    });
  }
});
