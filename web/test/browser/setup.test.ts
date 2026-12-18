// Sets up a new instance with the keyboard only, restarts it and finds the
// same settings. Runs against the finished executable; see "make browser".
import assert from "node:assert/strict";
import { type ChildProcess, spawn } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, type TestContext, test } from "node:test";
import { Page, waitForOutput } from "./browser.ts";

const passphrase = "synthetic passphrase";
const password = "synthetic password";

async function startApp(
  t: TestContext,
  data: string,
  port = "0",
): Promise<{ app: ChildProcess; address: string }> {
  const binary = process.env["APP_BINARY"];
  assert.ok(binary, "APP_BINARY is not set");
  const app = spawn(binary, ["serve", "--port", port, "--data-dir", data], { env: {} });
  t.after(() => app.kill());
  const [address] = await waitForOutput(app, "stdout", /http:\S+\/(?=\n)/);
  return { app, address };
}

async function stopApp(app: ChildProcess): Promise<void> {
  const ended = new Promise((resolve) => app.once("exit", resolve));
  app.kill("SIGINT");
  assert.equal(await ended, 0);
}

/** Waits for a view and checks what every view must fulfil. */
async function arrive(page: Page, view: string): Promise<void> {
  await page.waitFor(`document.querySelector('[data-view="${view}"]:not([hidden])')`);
  const problems = await page.evaluate<string[]>(`(() => {
    const visible = (e) => e.checkVisibility();
    const found = [];
    if (document.documentElement.scrollWidth > innerWidth) found.push("wider than the screen");
    for (const e of [...document.querySelectorAll("input, select")].filter(visible)) {
      if (![...e.labels].some((l) => l.innerText.trim())) found.push("no label: " + e.name);
    }
    for (const e of [...document.querySelectorAll("a, button, input, select")].filter(visible)) {
      if (e.getBoundingClientRect().height < 44) found.push("small target: " + (e.name || e.id));
      if (e.tagName === "BUTTON" && !e.innerText.trim()) found.push("button without text");
    }
    for (const e of [...document.querySelectorAll("[data-i18n]")].filter(visible)) {
      if (/^[a-z_]+\\.[a-z_]+$|\\{\\w+\\}/.test(e.innerText)) found.push("raw text: " + e.innerText);
    }
    return found;
  })()`);
  assert.deepEqual(problems, [], view);
}

/** Follows a link of the page and checks the result. */
async function openPage(page: Page, name: string): Promise<void> {
  await page.evaluate(
    `[...document.querySelectorAll('a[href="#/${name}"]')].find((a) => a.checkVisibility()).click()`,
  );
  await page.waitFor(`document.querySelector('[data-page="${name}"]:not([hidden])')`);
  await arrive(page, "signed_in");
}

const spaceTitle = "document.querySelector('#overview-title').textContent";
const focused = "document.activeElement.name";

// Each test has its own program, data directory and browser.
describe("setup", { concurrency: true }, () => {
  for (const [language, expected] of [
    [
      "de-CH",
      {
        lang: "de",
        space: "Privat",
        currency: "CHF",
        month: "April",
        title: "Schritt 1 von 3: Daten schützen",
        saved: "Gespeichert.",
      },
    ],
    [
      "en-GB",
      {
        lang: "en",
        space: "Personal",
        currency: "GBP",
        month: "April",
        title: "Step 1 of 3: Protect your data",
        saved: "Saved.",
      },
    ],
  ] as const) {
    test(`setup, restart and sign-in in ${language}`, { timeout: 90_000 }, async (t) => {
      const root = mkdtempSync(join(tmpdir(), "app-"));
      t.after(() => rmSync(root, { recursive: true, force: true }));
      const data = join(root, "data");
      let { app, address } = await startApp(t, data);
      const page = await Page.launch(language);
      t.after(() => page.close());

      // Without the link nobody can set up the instance.
      await page.send("Page.navigate", { url: address });
      await arrive(page, "needs_link");
      await page.send("Page.navigate", { url: readFileSync(join(data, "setup-link"), "utf8").trim() });

      await arrive(page, "passphrase");
      assert.equal(await page.evaluate("document.documentElement.lang"), expected.lang);
      assert.equal(await page.evaluate("document.querySelector('#passphrase h2').innerText"), expected.title);
      assert.equal(await page.evaluate("location.hash"), "", "the token must leave the address bar");
      assert.equal(await page.evaluate(focused), "passphrase");
      await page.type(passphrase);
      await page.press("Tab");
      await page.type("something else");
      await page.press("Enter");
      await page.waitFor("!document.querySelector('#message').hidden");
      await page.evaluate("document.querySelector('#passphrase [name=repeat]').select()");
      await page.type(passphrase);
      await page.press("Enter");

      await arrive(page, "recovery");
      const key = await page.evaluate<string>("document.querySelector('#recovery-key').textContent");
      assert.match(key, /^AGE-SECRET-KEY-/);
      await page.type("WRONG1");
      await page.press("Enter");
      await page.waitFor("!document.querySelector('#message').hidden");
      await page.evaluate("document.querySelector('#recovery input').select()");
      await page.type(key.slice(-6).toLowerCase());
      await page.press("Enter");

      await arrive(page, "owner");
      assert.equal(await page.evaluate(focused), "login_name");
      await page.type("Anna");
      await page.press("Tab");
      await page.type(password);
      await page.press("Tab");
      await page.type(password);
      const choice = (form: string, name: string) =>
        page.evaluate<string>(`document.querySelector('${form} [name=${name}]').value`);
      assert.equal(await choice("#owner", "currency"), expected.currency);
      assert.equal(await choice("#owner", "time_zone"), "Europe/Zurich");
      await page.press("Tab");
      await page.press("Tab");
      await page.press("Tab");
      assert.equal(await page.evaluate(focused), "fiscal_year_start_month");
      await page.evaluate(`(() => {
      const select = document.activeElement;
      select.value = [...select.options].find((o) => o.text === "${expected.month}").value;
    })()`);
      await page.press("Tab");
      await page.press("Enter");

      await arrive(page, "signed_in");
      assert.equal(
        await page.evaluate("[...document.querySelectorAll('input:not([name=name])')].some((i) => i.value)"),
        false,
        "secrets must not stay in the page",
      );
      assert.equal(await page.evaluate("document.querySelector('#recovery-key').textContent"), "");
      assert.equal(await page.evaluate("document.cookie"), "", "scripts must not see the session");
      assert.equal(await page.evaluate(spaceTitle), expected.space);
      await openPage(page, "space");
      assert.equal(await choice("#edit-space", "currency"), expected.currency);
      assert.equal(await choice("#edit-space", "fiscal_year_start_month"), "4");
      await openPage(page, "new-space");
      assert.equal(await choice("#new-space", "currency"), expected.currency);
      await page.evaluate("document.querySelector('#new-space [name=kind]').value = 'shared'");
      await page.evaluate("document.querySelector('#new-space [name=name]').focus()");
      await page.type("Home <b>& garden</b>");
      await page.press("Enter");
      await page.waitFor(`${spaceTitle} === "Home <b>& garden</b>"`);
      await openPage(page, "space");
      await page.evaluate("document.querySelector('#edit-space [name=name]').select()");
      await page.type("Home");
      await page.press("Enter");
      await page.waitFor(`document.querySelector('#saved').innerText === "${expected.saved}"`);
      assert.equal(await page.evaluate("document.querySelector('#space').selectedOptions[0].text"), "Home");
      await openPage(page, "settings");
      await page.evaluate("document.querySelector('#settings [name=currency]').value = 'SEK'");
      await page.evaluate("document.querySelector('#settings').requestSubmit()");
      await page.waitFor(`document.querySelector('#saved').innerText === "${expected.saved}"`);
      await page.evaluate("document.querySelector('#sign-out').click()");
      await arrive(page, "signed_out");
      assert.equal(
        await page.evaluate("document.body.textContent.includes('Home')"),
        false,
        "names must not stay",
      );

      await stopApp(app);
      // The browser remembers choices per address, so keep the port.
      ({ app, address } = await startApp(t, data, new URL(address).port));
      await page.send("Page.navigate", { url: address });
      await arrive(page, "locked");
      await page.type("wrong passphrase");
      await page.press("Enter");
      await page.waitFor("!document.querySelector('#message').hidden");
      await page.evaluate("document.querySelector('#unlock input').select()");
      await page.type(passphrase);
      await page.press("Enter");

      await arrive(page, "signed_out");
      await page.type("anna");
      await page.press("Tab");
      await page.type(password);
      await page.press("Enter");
      await arrive(page, "signed_in");
      assert.equal(await page.evaluate("document.documentElement.lang"), expected.lang);
      assert.equal(await page.evaluate(spaceTitle), "Home", "the chosen space is remembered");
      await page.evaluate(`(() => {
      const select = document.querySelector("#space");
      select.selectedIndex = 0;
      select.dispatchEvent(new Event("change"));
    })()`);
      assert.equal(await page.evaluate(spaceTitle), expected.space);
      await openPage(page, "settings");
      assert.equal(await choice("#settings", "currency"), "SEK");
      assert.equal(await choice("#settings", "time_zone"), "Europe/Zurich");
      assert.equal(await choice("#settings", "fiscal_year_start_month"), "4");
      assert.equal(await choice("#settings", "locale"), expected.lang);
      assert.deepEqual(page.problems, []);
      await stopApp(app);
    });
  }
});
