import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { locales, type Messages, negotiate, translate } from "../src/i18n.ts";
import { kindKey, sameAs } from "../src/kinds.ts";

const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");
const catalog = (locale: string) => JSON.parse(read(`../locales/${locale}.json`)) as Messages;
const placeholders = (text = "") => (text.match(/\{\w+\}/g) ?? []).sort();

test("all catalogs have the same keys and placeholders", () => {
  const english = catalog("en");
  for (const locale of locales) {
    const messages = catalog(locale);
    assert.deepEqual(Object.keys(messages).sort(), Object.keys(english).sort(), locale);
    for (const [key, text] of Object.entries(messages)) {
      assert.notEqual(text.trim(), "", `${locale}: ${key}`);
      assert.deepEqual(placeholders(text), placeholders(english[key]), `${locale}: ${key}`);
    }
  }
});

test("every key used in the page exists", () => {
  const used = [...read("../static/index.html").matchAll(/data-(?:i18n|i18n-label|tab)="([^"]+)"/g)].map(
    (m) => m[1] ?? "",
  );
  assert.ok(used.length > 0);
  for (const key of used) assert.ok(key in catalog("en"), key);
  // Titles end up in the history of the browser: only texts, never names.
  for (const [, heading = ""] of read("../static/index.html").matchAll(/<h1[^>]*data-i18n="([^"]+)"/g))
    assert.deepEqual(placeholders(catalog("en")[heading]), [], heading);
});

test("the English texts in the page match the catalog", () => {
  const page = read("../static/index.html");
  for (const [, key = "", text = ""] of page.matchAll(/data-i18n="([^"]+)"[^>]*>([^<]*)</g)) {
    const shown = text.replace(/\s+/g, " ").trim().replace("{{.Name}}", "{name}");
    if (shown) assert.equal(shown, catalog("en")[key], key);
  }
});

test("negotiate picks the first supported language", () => {
  assert.equal(negotiate(["de-CH", "en"]), "de");
  assert.equal(negotiate(["fr-CH", "DE"]), "de");
  assert.equal(negotiate(["fr"]), "en");
  assert.equal(negotiate([]), "en");
});

test("translate fills placeholders and keeps unknown ones visible", () => {
  assert.equal(translate({ a: "{x} and {y}" }, "a", { x: "1" }), "1 and {y}");
  assert.equal(translate({}, "missing.key"), "missing.key");
});

test("every error code of the server has a text", () => {
  const server = read("../../internal/transport/httpserver/api.go");
  const codes = [...server.matchAll(/fail(?:With)?\(w, http\.Status\w+, "(\w+)"[,)]/g)].map(
    (m) => m[1] ?? "",
  );
  assert.ok(codes.length > 5);
  // These answer requests that the page itself never makes.
  const internal = new Set(["not_found", "json_required", "invalid_request"]);
  for (const code of codes) assert.ok(internal.has(code) || `error.${code}` in catalog("en"), code);
});

test("every state, reason and problem of an imported row has a text", () => {
  const importer = read("../../internal/importer/importer.go");
  const ledger = read("../../internal/ledger/statement.go");
  const find = (text: string, pattern: RegExp) => [...text.matchAll(pattern)].map((m) => m[1] ?? "");
  const codes = [
    ...find(importer, /^\t\w+ +Code += "(\w+)"/gm),
    ...find(ledger, /^\t\w+ +Reason += "(\w+)"/gm),
  ].map((code) => `row.${code}`);
  const states = [
    ...find(ledger, /^\t\w+ +RowState += "(\w+)"/gm).map((state) => `import.state_${state}`),
    ...find(ledger, /^\t\w+ +ImportState += "(\w+)"/gm).map((state) => `import.${state}`),
  ];
  assert.equal(codes.length, 24);
  assert.equal(states.length, 7);
  for (const key of [...codes, ...states]) assert.ok(key in catalog("en"), key);
});

test("every reason why a backup failed has a text", () => {
  const reasons = [...read("../../internal/backup/backup.go").matchAll(/^\t\w+ +Reason = "(\w+)"/gm)];
  assert.equal(reasons.length, 6);
  for (const [, reason] of reasons) assert.ok(`error.backup_${reason}` in catalog("en"), reason);
});

test("every text named in the scripts exists", () => {
  for (const file of readdirSync(new URL("../src", import.meta.url))) {
    for (const [, key = ""] of read(`../src/${file}`).matchAll(
      /"((?:import|columns|row|balance|rule|inbox|approval|people|security|member|invite|together)\.\w+)"/g,
    ))
      assert.ok(key in catalog("en"), `${file}: ${key}`);
  }
});

test("every id of the page is unique", () => {
  const ids = [...read("../static/index.html").matchAll(/\sid="([^"]+)"/g)].map(([, id]) => id);
  assert.ok(ids.length > 100);
  assert.deepEqual(
    ids.filter((id, index) => ids.indexOf(id) !== index),
    [],
  );
});

test("every kind in the audit trail has a text", () => {
  const source = read("../../internal/activity/kinds.go");
  const kinds = [...source.matchAll(/^\t"([a-z._]+)": +\{([^}]+)\}/gm)].flatMap(
    ([, action = "", outcomes = ""]) =>
      [...outcomes.matchAll(/"(\w+)"/g)].map(([, outcome = ""]) => kindKey(action, outcome)),
  );
  const tools = [...source.matchAll(/^\t"(\w+)",$/gm)].flatMap(([, tool]) =>
    ["success", "denied", "failure"].map((outcome) => kindKey(`agent.call.${tool}`, outcome)),
  );
  assert.ok(kinds.length > 90 && tools.length === 3 * 18, `${kinds.length} ${tools.length}`);
  const needed = new Set([...kinds, ...tools]);
  for (const locale of locales) {
    const texts = Object.keys(catalog(locale)).filter((key) => key.startsWith("done."));
    assert.deepEqual(texts.sort(), [...needed].sort(), locale);
  }
});

test("only events that read the same are put together", () => {
  const read = {
    id: "1",
    at: "",
    action: "agent.call.get_month",
    outcome: "success",
    person: "anna",
    agent: "x",
  } as const;
  assert.ok(sameAs(read, { ...read, id: "2" }));
  const refused = { ...read, action: "session.created", outcome: "denied" } as const;
  assert.ok(sameAs(refused, { ...refused, id: "2" }));
  const signedIn = { ...refused, outcome: "success" } as const;
  assert.ok(!sameAs(signedIn, { ...signedIn, id: "2" }));
  for (const other of [
    { agent: "y" },
    { person: "bea" },
    { outcome: "denied" as const },
    { action: "x" },
    { name: "Bank" },
  ])
    assert.ok(!sameAs(read, { ...read, ...other }), JSON.stringify(other));
});
