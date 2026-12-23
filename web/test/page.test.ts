import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { locales } from "../src/i18n.ts";

const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");

test("the browser is told to remember no input", () => {
  // Browsers keep what was typed into other fields and suggest it later.
  const fields = [...read("../static/index.html").matchAll(/<(?:input|textarea)\b[^>]*>/g)].map(
    ([tag]) => tag,
  );
  const typed = fields.filter((tag) => !/type="(?:radio|checkbox|date|month|file|number)"/.test(tag));
  assert.ok(typed.length > 40);
  for (const tag of typed) assert.match(tag, /autocomplete="(?:off|username|(?:new|current)-password)"/);
});

test("texts that work without a catalog exist in every language", () => {
  for (const file of ["index", "unreachable"]) {
    const [, texts = ""] = read(`../static/${file}.html`).split('class="every-language"');
    const languages = [...texts.matchAll(/<(?:div|section)[^>]* lang="(\w+)">/g)].map(([, tag]) => tag);
    assert.deepEqual(languages.sort(), [...locales].sort(), file);
    assert.equal([...texts.matchAll(/class="(?:button )?reload"/g)].length, locales.length, file);
  }
});

test("the worker keeps only files of the page for an unreachable instance", () => {
  const kept = read("../worker/sw.ts").match(/const kept = (\[[^\]]*\]);/)?.[1] ?? "";
  const files = JSON.parse(kept) as string[];
  const page = read("../static/unreachable.html");
  const used = [...page.matchAll(/(?:href|src)="(\/[^"]+)"/g)].map(([, path]) => path);
  assert.deepEqual(files.sort(), ["/unreachable.html", ...used].sort());
});

test("every browser test is started", () => {
  const { scripts } = JSON.parse(read("../package.json")) as { scripts: Record<string, string> };
  for (const file of readdirSync(new URL("browser", import.meta.url)))
    if (file.endsWith(".test.ts")) assert.ok(scripts["test:browser"]?.includes(`test/browser/${file}`), file);
});
