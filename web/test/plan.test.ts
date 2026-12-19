import assert from "node:assert/strict";
import { test } from "node:test";
import { addAmounts } from "../src/amount.ts";
import { difference, lastDay, monthsFrom, periods, spread, suggestPeriod } from "../src/plan.ts";

test("a budget has twelve months", () => {
  const months = monthsFrom("2027-04");
  assert.equal(months.length, 12);
  assert.deepEqual(
    [months[0], months[8], months[9], months[11]],
    ["2027-04", "2027-12", "2028-01", "2028-03"],
  );
  assert.equal(monthsFrom("2027-01")[11], "2027-12");
});

test("months end on their last day", () => {
  assert.deepEqual(["2028-02", "2027-02", "2026-12"].map(lastDay), [
    "2028-02-29",
    "2027-02-28",
    "2026-12-31",
  ]);
});

test("periods begin with the month of the space", () => {
  assert.deepEqual(periods("2026-12-19", 1, []), ["2025-01", "2026-01", "2027-01", "2028-01"]);
  assert.deepEqual(periods("2026-12-19", 4, []), ["2025-04", "2026-04", "2027-04", "2028-04"]);
  assert.deepEqual(periods("2026-03-31", 4, []), ["2024-04", "2025-04", "2026-04", "2027-04"]);
  assert.deepEqual(periods("2026-04-01", 4, []), ["2025-04", "2026-04", "2027-04", "2028-04"]);
  assert.deepEqual(periods("2026-12-19", 12, []), ["2025-12", "2026-12", "2027-12", "2028-12"]);
});

test("periods do not overlap other budgets", () => {
  assert.deepEqual(periods("2026-12-19", 1, ["2026-01"]), ["2025-01", "2026-01", "2027-01", "2028-01"]);
  assert.deepEqual(periods("2026-12-19", 1, ["2026-04"]), ["2025-01", "2028-01"]);
});

test("the last quarter suggests the next period", () => {
  const free = ["2025-01", "2026-01", "2027-01"];
  assert.equal(suggestPeriod("2026-09-30", 1, free), "2026-01");
  assert.equal(suggestPeriod("2026-10-01", 1, free), "2027-01");
  assert.equal(suggestPeriod("2026-12-19", 1, ["2025-01", "2026-01"]), "2026-01");
  assert.equal(suggestPeriod("2026-12-19", 1, ["2025-01"]), "2025-01");
  assert.equal(suggestPeriod("2026-12-19", 1, []), "");
  assert.equal(suggestPeriod("2026-12-19", 4, ["2026-04", "2027-04"]), "2026-04");
});

test("amounts are distributed without loss", () => {
  const all = Array<boolean>(12).fill(true);
  const months = spread("100", 2, all);
  assert.deepEqual(months.slice(3, 5), ["8.34", "8.33"]);
  assert.equal(addAmounts(months, 2), "100.00");
  const quarters = all.map((_, i) => i % 3 === 1);
  assert.deepEqual(spread("0.05", 2, quarters), [
    ...["0.00", "0.02", "0.00", "0.00", "0.01", "0.00"],
    ...["0.00", "0.01", "0.00", "0.00", "0.01", "0.00"],
  ]);
  assert.deepEqual(spread("13", 0, all), ["2", ...Array(11).fill("1")]);
  assert.equal(addAmounts(spread("9007199254740993.01", 2, all), 2), "9007199254740993.01");
  assert.throws(() => spread("1", 2, Array(12).fill(false)));
});

test("differences are exact", () => {
  assert.equal(difference("0.30", "0.1", 2), "0.20");
  assert.equal(difference("1", "2.50", 2), "-1.50");
});
