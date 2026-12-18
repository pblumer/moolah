import assert from "node:assert/strict";
import { test } from "node:test";
import { suggestCurrency } from "../src/choices.ts";

test("the currency is suggested only for a known region", () => {
  assert.equal(suggestCurrency(["de-CH", "en-US"]), "CHF");
  assert.equal(suggestCurrency(["de", "de-DE"]), "EUR");
  assert.equal(suggestCurrency(["de"]), ""); // a language is not a region
  assert.equal(suggestCurrency(["pt-BR"]), "");
  assert.equal(suggestCurrency([]), "");
});
