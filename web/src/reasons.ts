// Explains where the amounts of a proposed budget come from.

import { addAmounts, decimals } from "./amount.ts";
import type { BudgetProposal, ProposedLine } from "./api.ts";
import { day, money, month, phrase, text } from "./content.ts";
import type { Names } from "./names.ts";

export const isZero = (amount: string): boolean => /^-?[0.]+$/.test(amount);

/** The reasons for one line as a list. */
export function explainLine(proposal: BudgetProposal, line: ProposedLine): HTMLElement {
  const list = text("ul", "", "reasons");
  const { currency, settings } = proposal;
  const shown = (amount: string) => money(amount, currency);
  const add = (key: string, values: Record<string, string | number>) => {
    list.append(phrase("li", `reason.${key}`, values));
  };
  for (const one of line.recurring) {
    const values = { name: one.counterparty, count: one.times, amount: shown(one.amount) };
    if (one.paid) add("recurring_paid", { ...values, date: day(one.paid) });
    else add("recurring", values);
  }
  const count = settings.months.length;
  if (line.seasonal) add("season", { rest: shown(line.rest) });
  else if (!isZero(line.rest)) {
    const key = line.recurring.length > 0 ? "average_rest" : "average";
    add(key, {
      rest: shown(line.rest),
      count,
      average: shown(line.average),
      monthly: shown(line.monthly),
    });
  }
  if (!isZero(line.left_out)) add("left_out", { amount: shown(line.left_out) });
  if (line.trend) add("trend", { recent: shown(line.trend.recent), before: shown(line.trend.before) });
  return list;
}

export const lineTotal = (line: ProposedLine, currency: string): string =>
  addAmounts(line.amounts, decimals(currency));

/** The months that were used, and how far to trust the result. */
export function explainBasis(proposal: BudgetProposal): HTMLElement[] {
  const { months } = proposal.settings;
  const [first, last] = [months[0], months.at(-1)];
  if (!first || !last) return [phrase("p", "proposal.no_months")];
  const out = [phrase("p", "proposal.basis", { count: months.length, from: month(first), to: month(last) })];
  const warning = months.length < 6 ? "proposal.weak" : months.length < 12 ? "proposal.short" : undefined;
  if (warning) {
    const element = phrase("p", warning);
    element.className = "notice";
    out.push(element);
  }
  return out;
}

/** What the months have, but the proposal does not. */
export function explainGaps(
  proposal: BudgetProposal,
  names: Names,
  name: (id: string) => string,
): HTMLElement[] {
  const out = proposal.skipped.map((one) =>
    phrase("li", `proposal.skipped_${one.reason}`, {
      category: names.categories.has(one.category_id) ? name(one.category_id) : "",
      amount: money(one.amount, proposal.currency),
    }),
  );
  for (const { currency, count } of proposal.unconverted)
    out.push(phrase("li", "proposal.unconverted", { currency, count }));
  return out;
}
