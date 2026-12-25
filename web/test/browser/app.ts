// Starts and stops the finished program for the browser tests.
import assert from "node:assert/strict";
import { type ChildProcess, spawn, spawnSync } from "node:child_process";
import { createHash, X509Certificate } from "node:crypto";
import { chmodSync, readFileSync } from "node:fs";
import { join } from "node:path";
import type { TestContext } from "node:test";
import { waitForOutput } from "./browser.ts";

export const passphrase = "synthetic passphrase";
export const password = "synthetic password";

/** The name under which the second person reaches the instance over HTTPS. */
export const publicHost = "moolah.example.net";

/** Makes a certificate for the public name and returns the hash of its key. */
export function makeCertificate(root: string): string {
  const made = spawnSync("openssl", [
    ..."req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1".split(" "),
    ...["-subj", `/CN=${publicHost}`, "-addext", `subjectAltName=DNS:${publicHost}`],
    ...["-keyout", join(root, "key.pem"), "-out", join(root, "cert.pem")],
  ]);
  assert.equal(made.status, 0, String(made.stderr));
  chmodSync(join(root, "key.pem"), 0o600);
  const { publicKey } = new X509Certificate(readFileSync(join(root, "cert.pem")));
  return createHash("sha256")
    .update(publicKey.export({ type: "spki", format: "der" }))
    .digest("base64");
}

/** Starts the program with both doors, with the files of makeCertificate. */
export async function startApp(
  t: TestContext,
  root: string,
  port = "0",
  { data = join(root, "data"), remotePort: wanted = "0" } = {},
): Promise<{ app: ChildProcess; address: string; remotePort: string }> {
  const binary = process.env["APP_BINARY"];
  assert.ok(binary, "APP_BINARY is not set");
  const remote = ["--public-url", `https://${publicHost}`, "--listen", `127.0.0.1:${wanted}`];
  remote.push("--tls-cert", join(root, "cert.pem"), "--tls-key", join(root, "key.pem"));
  const app = spawn(binary, ["serve", "--port", port, "--data-dir", data, ...remote], {
    env: {},
  });
  t.after(() => app.kill());
  const [, address = "", remotePort = ""] = await waitForOutput(
    app,
    "stdout",
    /(http:\S+\/)\n[\s\S]*listening on 127\.0\.0\.1:(\d+)\)/,
  );
  return { app, address, remotePort };
}

export async function stopApp(app: ChildProcess): Promise<void> {
  const ended = new Promise((resolve) => app.once("exit", resolve));
  app.kill("SIGINT");
  assert.equal(await ended, 0);
}
