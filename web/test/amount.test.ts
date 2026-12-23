import assert from "node:assert/strict";
import { test } from "node:test";
import { addAmounts, formatAmount, formatDecimal, negate, parseAmount, regional } from "../src/amount.ts";

test("amounts are read in common notations", () => {
  for (const [text, expected] of [
    ["1234.5", "1234.5"],
    ["1234,50", "1234.50"],
    ["1'234.50", "1234.50"],
    ["1’234’567.05", "1234567.05"],
    ["1 234,50", "1234.50"],
    ["1\u202f234,50", "1234.50"],
    ["1.234,50", "1234.50"],
    ["1,234.50", "1234.50"],
    ["1,234,567", "1234567"],
    ["1'234", "1234"],
    ["-0.05", "-0.05"],
    ["−12", "-12"],
    [" 007 ", "7"],
    ["0", "0"],
    ["9007199254740993.01", "9007199254740993.01"],
  ] as const) {
    assert.equal(parseAmount(text, 2), expected, text);
  }
  assert.equal(parseAmount("1.234", 3), "1.234"); // the Kuwaiti dinar has three decimals
  assert.equal(parseAmount("1234.567", 3), "1234.567");
  assert.equal(parseAmount("0.5", 0), undefined);
});

test("unclear or invalid amounts are refused", () => {
  for (const text of [
    ...["", "-", "abc", "1.234", "1,234", "1.005", "1.", ".5", "1..2", "1.2.3", "12,34,56"],
    ...["1.234.50", "1,234.567,8", "1'23", "1e3", "0x1", "--1", "1-", "NaN", "1.234'567", "CHF 5"],
  ]) {
    assert.equal(parseAmount(text, 2), undefined, text);
  }
});

test("amounts are formatted without loss", () => {
  const plain = (text: string) => text.replace(/\s/g, " ").replaceAll("’", "'");
  assert.equal(plain(formatAmount("9007199254740993.01", "CHF", "de-CH")), "CHF 9'007'199'254'740'993.01");
  assert.equal(plain(formatAmount("-0.05", "EUR", "de-DE")), "-0,05 €");
  assert.equal(plain(formatAmount("1500", "JPY", "en-GB")), "JP¥1,500");
  assert.equal(negate("-5.00"), "5.00");
  assert.equal(negate("5.00"), "-5.00");
  assert.equal(negate("0.00"), "0.00");
  assert.equal(negate("-0"), "0");
  assert.equal(regional("de", ["en-US", "de-CH"]), "de-CH");
  assert.equal(regional("de", ["en-US"]), "de");
});

test("amounts are added exactly", () => {
  assert.equal(addAmounts(["0.1", "0.2", "10"], 2), "10.30");
  assert.equal(addAmounts(["9007199254740993.01", "0.01"], 2), "9007199254740993.02");
  assert.equal(addAmounts(["0.05", "-0.10"], 2), "-0.05");
  assert.equal(addAmounts(["5", "7"], 0), "12");
  assert.equal(addAmounts([], 3), "0.000");
});

test("rates keep all digits", () => {
  assert.equal(formatDecimal("0.0058", "de-CH"), "0.0058");
  assert.equal(formatDecimal("0.950", "de-DE"), "0,950");
  assert.equal(formatDecimal("123456789012345.678", "en"), "123,456,789,012,345.678");
  assert.equal(parseAmount("1.234", 12), "1.234");
  assert.equal(parseAmount("0,95", 12), "0.95");
});
