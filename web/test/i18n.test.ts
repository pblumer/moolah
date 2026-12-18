import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { locales, type Messages, negotiate, translate } from "../src/i18n.ts";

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
  const used = [...read("../static/index.html").matchAll(/data-i18n="([^"]+)"/g)].map((m) => m[1] ?? "");
  assert.ok(used.length > 0);
  for (const key of used) assert.ok(key in catalog("en"), key);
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
