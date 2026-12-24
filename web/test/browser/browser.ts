// A small driver for Chrome's DevTools protocol. It avoids a large test
// dependency; it supports only what the tests here need.
import { type ChildProcess, spawn, spawnSync } from "node:child_process";
import { mkdtempSync, readdirSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";

type Reply = { id?: number; method?: string; params?: unknown; result?: unknown; error?: unknown };

function findBrowser(): string {
  const candidates = [process.env["BROWSER"], "google-chrome", "chromium", "chromium-browser"];
  for (const name of candidates) {
    if (name && spawnSync(name, ["--version"]).status === 0) return name;
  }
  throw new Error("Chrome or Chromium not found; set BROWSER");
}

/** Resolves with the first match in the output of a process. */
export function waitForOutput(
  process: ChildProcess,
  stream: "stdout" | "stderr",
  pattern: RegExp,
): Promise<RegExpMatchArray> {
  return new Promise((resolve, reject) => {
    let output = "";
    process[stream]?.on("data", (data) => {
      output += data;
      const match = output.match(pattern);
      if (match) resolve(match);
    });
    process.once("error", reject);
    process.once("exit", (code) => reject(new Error(`Process ended with ${code}: ${output}`)));
  });
}

/** An address with HTTPS that leads to a port of this computer. */
export interface Secure {
  host: string;
  port: string;
  /** Hash of the key whose certificate the browser accepts, although no authority signed it. */
  key: string;
}

const keys = {
  Tab: { code: 9, text: "" },
  Enter: { code: 13, text: "\r" },
  Space: { code: 32, text: " " },
  ArrowRight: { code: 39, text: "" },
};

/** How requests fail that Chrome ends itself shortly after its start, see open. */
const startFailures = ["ERR_FAILED", "ERR_SOCKET_NOT_CONNECTED", "ERR_CONNECTION_CLOSED"];

export class Page {
  readonly problems: string[] = [];
  readonly #process: ChildProcess;
  readonly #profile: string;
  readonly #socket: WebSocket;
  readonly #waiting = new Map<number, (reply: Reply) => void>();
  #lastId = 0;
  #interrupted = false;
  readonly #started = Date.now();
  readonly #failures: string[] = [];

  private constructor(process: ChildProcess, profile: string, socket: WebSocket) {
    this.#process = process;
    this.#profile = profile;
    this.#socket = socket;
    socket.addEventListener("message", (event) => {
      const reply = JSON.parse(String(event.data)) as Reply;
      if (reply.id !== undefined) this.#waiting.get(reply.id)?.(reply);
      else if (reply.method === "Runtime.exceptionThrown") this.problems.push(JSON.stringify(reply.params));
      else if (reply.method === "Log.entryAdded") {
        const { entry } = reply.params as { entry: { text: string; level: string; source: string } };
        // Refused requests are part of the tests; everything else is a defect.
        if (entry.level === "error" && entry.source !== "network") this.problems.push(entry.text);
        // Such as ERR_NETWORK_CHANGED, when this computer joins another network.
        const reason = /net::(ERR_\w+)/.exec(entry.text)?.[1];
        if (!reason) return;
        this.#failures.push(`${new Date().toISOString()} ${reason}`);
        const starting = Date.now() - this.#started < 2000 && startFailures.includes(reason);
        if (starting || reason === "ERR_CERT_VERIFIER_CHANGED") this.#interrupted = true;
      }
    });
  }

  static async launch(languages: string, secure?: Secure): Promise<Page> {
    const profile = mkdtempSync(join(tmpdir(), "browser-"));
    const args = ["--headless=new", "--disable-gpu", "--no-first-run", "--remote-debugging-port=0"];
    if (secure) {
      args.push(`--host-resolver-rules=MAP ${secure.host}:443 127.0.0.1:${secure.port}`);
      args.push(`--ignore-certificate-errors-spki-list=${secure.key}`);
    }
    // CI containers often forbid the sandbox; only our own page is opened.
    if (process.env["CI"]) args.push("--no-sandbox");
    args.push(`--user-data-dir=${profile}`, `--accept-lang=${languages}`, "about:blank");
    const browser = spawn(findBrowser(), args, { env: { ...process.env, TZ: "Europe/Zurich" } });
    const [, port] = await waitForOutput(browser, "stderr", /ws:\/\/[^:]+:(\d+)\//);
    const targets = (await (await fetch(`http://127.0.0.1:${port}/json`)).json()) as {
      type: string;
      webSocketDebuggerUrl: string;
    }[];
    const target = targets.find(({ type }) => type === "page");
    if (!target) throw new Error("The browser has no page");
    const socket = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((resolve, reject) => {
      socket.addEventListener("open", resolve);
      socket.addEventListener("error", reject);
    });
    const page = new Page(browser, profile, socket);
    for (const domain of ["Page", "Runtime", "Log"]) await page.send(`${domain}.enable`);
    // The narrowest common phone.
    await page.send("Emulation.setDeviceMetricsOverride", {
      width: 320,
      height: 640,
      deviceScaleFactor: 1,
      mobile: true,
    });
    return page;
  }

  async send(method: string, params: object = {}): Promise<unknown> {
    const id = ++this.#lastId;
    const reply = await new Promise<Reply>((resolve) => {
      this.#waiting.set(id, resolve);
      this.#socket.send(JSON.stringify({ id, method, params }));
    });
    this.#waiting.delete(id);
    if (reply.error) throw new Error(`${method}: ${JSON.stringify(reply.error)}`);
    return reply.result;
  }

  /**
   * Opens a page over HTTPS. Shortly after its start, Chrome replaces what
   * checks certificates and ends the requests that are running, so the page
   * may have to load again. Only this one reason counts. It has several names:
   * in 1080 starts on computers of GitHub, 0.1 to 0.7 seconds after the start.
   */
  async open(url: string): Promise<void> {
    for (let i = 0; i < 3; i++) {
      this.#interrupted = false;
      await this.send("Page.navigate", { url: "about:blank" });
      await this.send("Page.navigate", { url });
      const end = Date.now() + 15_000;
      while (!this.#interrupted) {
        const state = await this.evaluate<string>("document.body?.dataset.state").catch(() => undefined);
        if (state && state !== "loading" && state !== "failed") return;
        if (Date.now() > end) throw new Error(await this.#timeout(url));
        await sleep(25);
      }
      await sleep(200);
    }
    throw new Error(`${url} was interrupted three times`);
  }

  async #timeout(what: string): Promise<string> {
    const now = new Date().toISOString();
    const failures = `requests that failed until ${now}: ${this.#failures.slice(-10).join(", ") || "none"}`;
    return `Timeout: ${what}\n${failures}\n${await this.evaluate("document.body.innerText")}`;
  }

  async evaluate<T>(expression: string): Promise<T> {
    const reply = (await this.send("Runtime.evaluate", {
      expression,
      awaitPromise: true,
      returnByValue: true,
    })) as { result: { value: T }; exceptionDetails?: unknown };
    if (reply.exceptionDetails) throw new Error(`${expression}: ${JSON.stringify(reply.exceptionDetails)}`);
    return reply.result.value;
  }

  async waitFor(expression: string): Promise<void> {
    const end = Date.now() + 15_000;
    while (!(await this.evaluate<boolean>(`Boolean(${expression})`).catch(() => false))) {
      if (Date.now() > end) {
        throw new Error(await this.#timeout(expression));
      }
      await sleep(25);
    }
  }

  /** Types into the focused element like a keyboard. */
  async type(text: string): Promise<void> {
    await this.send("Input.insertText", { text });
  }

  /** Waits until no action is running; another one would be ignored. */
  async idle(): Promise<void> {
    await this.waitFor("!document.body.ariaBusy");
  }

  async press(key: keyof typeof keys): Promise<void> {
    if (key === "Enter") await this.idle();
    const { code, text } = keys[key];
    const event = {
      key: text === " " ? " " : key,
      code: key,
      windowsVirtualKeyCode: code,
      ...(text && { text }),
    };
    await this.send("Input.dispatchKeyEvent", { type: "keyDown", ...event });
    await this.send("Input.dispatchKeyEvent", { type: "keyUp", ...event });
  }

  /** Presses the letters one after the other; a list jumps to what starts with them. */
  async spell(letters: string): Promise<void> {
    for (const text of letters) {
      await this.send("Input.dispatchKeyEvent", { type: "keyDown", key: text, text });
      await this.send("Input.dispatchKeyEvent", { type: "keyUp", key: text });
    }
  }

  async resize(width: number, height: number): Promise<void> {
    await this.send("Emulation.setDeviceMetricsOverride", {
      ...{ width, height, deviceScaleFactor: 1, mobile: width < 960 },
    });
  }

  /** Files are chosen in a window of the system, which a test cannot see. */
  async chooseFile(selector: string, file: string): Promise<void> {
    const { root } = (await this.send("DOM.getDocument")) as { root: { nodeId: number } };
    const { nodeId } = (await this.send("DOM.querySelector", { nodeId: root.nodeId, selector })) as {
      nodeId: number;
    };
    await this.send("DOM.setFileInputFiles", { nodeId, files: [file] });
  }

  /** Ends the browser like a person does and returns which of its files contain each text. */
  async leave(texts: string[]): Promise<Map<string, string[]>> {
    const ended = new Promise((resolve) => this.#process.once("exit", resolve));
    this.#socket.send(JSON.stringify({ id: ++this.#lastId, method: "Browser.close" }));
    await ended;
    const files = readdirSync(this.#profile, { recursive: true, withFileTypes: true })
      .filter((file) => file.isFile())
      .map((file) => join(file.parentPath, file.name));
    const found = new Map<string, string[]>(texts.map((text) => [text, []]));
    for (const file of files) {
      const data = readFileSync(file);
      for (const [text, places] of found) {
        if (data.includes(text) || data.includes(text, 0, "utf16le")) places.push(file);
      }
    }
    return found;
  }

  async close(): Promise<void> {
    this.#socket.close();
    const ended = new Promise((resolve) => this.#process.once("exit", resolve));
    if (this.#process.exitCode === null && this.#process.kill()) await ended;
    rmSync(this.#profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
  }
}

/** What the browser may keep: the page for an instance that cannot be reached. */
export const unreachableFiles = ["/js/reload.js?kept", "/unreachable.css", "/unreachable.html"];

/** The files in all stores of the page. */
export function keptFiles(page: Page): Promise<string[]> {
  return page.evaluate(`(async () => {
    const found = [];
    for (const name of await caches.keys()) {
      for (const { url } of await (await caches.open(name)).keys()) found.push(url.replace(location.origin, ""));
    }
    return found.sort();
  })()`);
}
