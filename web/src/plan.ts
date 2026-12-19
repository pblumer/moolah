// Calculations for budgets: periods of twelve months, and distributing amounts
// exactly.

import { addAmounts, negate } from "./amount.ts";

const index = (month: string): number => {
  const [year = 0, number = 1] = month.split("-").map(Number);
  return year * 12 + number - 1;
};

const name = (at: number): string =>
  `${String(Math.floor(at / 12)).padStart(4, "0")}-${String((at % 12) + 1).padStart(2, "0")}`;

/** The twelve months of a budget. */
export function monthsFrom(first: string): string[] {
  return Array.from({ length: 12 }, (_, i) => name(index(first) + i));
}

/** The last day of a month. */
export function lastDay(month: string): string {
  const [year = 0, number = 1] = month.split("-").map(Number);
  return new Date(Date.UTC(year, number, 0)).toISOString().slice(0, 10);
}

/**
 * First months for a budget: the year before today's, today's and the next two.
 * Those that overlap another budget are left out, unless they are the same.
 */
export function periods(today: string, startMonth: number, taken: readonly string[]): string[] {
  const now = index(today.slice(0, 7));
  const current = now - ((now - (startMonth - 1) + 12) % 12);
  return [-12, 0, 12, 24]
    .map((step) => current + step)
    .filter((at) => taken.every((other) => index(other) === at || Math.abs(index(other) - at) >= 12))
    .map(name);
}

/** Next year's budget is made during the last quarter of this one. */
export function suggestPeriod(today: string, startMonth: number, free: readonly string[]): string {
  const [, current = "", next = ""] = periods(today, startMonth, []);
  const late = index(today.slice(0, 7)) - index(current) >= 9;
  return (late ? [next, current] : [current, next]).find((one) => free.includes(one)) ?? free[0] ?? "";
}

/**
 * Distributes an amount over the chosen months. What cannot be divided goes to
 * the first of them, so that the sum stays exact.
 */
export function spread(amount: string, places: number, chosen: readonly boolean[]): string[] {
  const count = BigInt(chosen.filter(Boolean).length);
  if (count === 0n) throw new RangeError("no month is chosen");
  const minor = BigInt(addAmounts([amount], places).replace(".", ""));
  let rest = minor % count;
  return chosen.map((due) => {
    if (!due) return decimal(0n, places);
    const extra = rest > 0n ? 1n : 0n;
    rest -= extra;
    return decimal(minor / count + extra, places);
  });
}

function decimal(minor: bigint, places: number): string {
  const digits = String(minor).padStart(places + 1, "0");
  const split = digits.length - places;
  return digits.slice(0, split) + (places ? `.${digits.slice(split)}` : "");
}

export function difference(a: string, b: string, places: number): string {
  return addAmounts([a, negate(b)], places);
}
