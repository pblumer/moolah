// A small driver for Chrome's DevTools protocol. It avoids a large test
// dependency; it supports only what the tests here need.
import { type ChildProcess, spawn, spawnSync } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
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

export class Page {
  readonly problems: string[] = [];
  readonly #process: ChildProcess;
  readonly #profile: string;
  readonly #socket: WebSocket;
  readonly #waiting = new Map<number, (reply: Reply) => void>();
  #lastId = 0;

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
      }
    });
  }

  static async launch(languages: string): Promise<Page> {
    const profile = mkdtempSync(join(tmpdir(), "browser-"));
    const args = ["--headless=new", "--disable-gpu", "--no-first-run", "--remote-debugging-port=0"];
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
        throw new Error(`Timeout: ${expression}\n${await this.evaluate("document.body.innerText")}`);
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

  async press(key: "Tab" | "Enter"): Promise<void> {
    if (key === "Enter") await this.idle();
    const code = key === "Tab" ? 9 : 13;
    const event = { key, code: key, windowsVirtualKeyCode: code, ...(key === "Enter" ? { text: "\r" } : {}) };
    await this.send("Input.dispatchKeyEvent", { type: "keyDown", ...event });
    await this.send("Input.dispatchKeyEvent", { type: "keyUp", ...event });
  }

  async close(): Promise<void> {
    this.#socket.close();
    const ended = new Promise((resolve) => this.#process.once("exit", resolve));
    this.#process.kill();
    await ended;
    rmSync(this.#profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
  }
}
