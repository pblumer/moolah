// What was planned and what happened: a page for a month, and the short form
// on the overview.

import { negate } from "./amount.ts";
import {
  api,
  type BudgetAbout,
  type Comparison,
  type ComparisonRow,
  type ComparisonValues,
  type Flow,
} from "./api.ts";
import { lineName, periodName } from "./budget.ts";
import { load, money, month, phrase, setText, text, today, translated } from "./content.ts";
import { neighbour } from "./month.ts";
import { categoryName, loadNames, type Names } from "./names.ts";
import { find, render, run } from "./page.ts";
import { onPage } from "./pages.ts";
import { lastDay, monthsFrom } from "./plan.ts";
import { proposeSearch } from "./search.ts";
import { onForget } from "./spaces.ts";

const choice = find<HTMLElement>("#comparison-period");
const isZero = (amount: string) => /^-?[0.]+$/.test(amount);

type Span = "month" | "to_date";

let shown: { compared: Comparison; names: Names } | undefined;

/** The budget in force for a month. */
async function budgetFor(wanted: string): Promise<BudgetAbout | undefined> {
  const all = await load(api.budgets);
  return all
    ?.find((one) => monthsFrom(one.first_month).includes(wanted))
    ?.revisions.find(({ state }) => state === "adopted");
}

const comesIn = (row: ComparisonRow, names: Names) =>
  row.movement === "received" || names.categories.get(row.category_id ?? "")?.type === "income";

/** Says in words how the actual amount differs from the plan. */
function describeDifference(values: ComparisonValues, currency: string, income: boolean): HTMLElement {
  const less = values.difference.startsWith("-");
  if (isZero(values.difference)) return translated("span", "comparison.as_planned");
  const bad = income === less;
  return phrase(bad ? "strong" : "span", less ? "comparison.less" : "comparison.more", {
    amount: money(less ? negate(values.difference) : values.difference, currency),
  });
}

function describeRow(row: ComparisonRow, names: Names, compared: Comparison, span: Span): HTMLElement {
  const { currency } = compared;
  const values = row[span];
  const entry = document.createElement("li");
  const name = lineName(names, row.category_id ?? row.movement ?? "");
  if (row.category_id) {
    const category = row.category_id;
    const link = document.createElement("a");
    link.href = "#/search";
    link.append(name);
    // The filters must not be in the address, see search.ts.
    link.addEventListener("click", (event) => {
      event.preventDefault();
      const from = `${span === "month" ? compared.month : compared.first_month}-01`;
      void run(() => proposeSearch({ category, from, to: lastDay(compared.month) }));
    });
    entry.append(link);
  } else entry.append(name);
  entry.append(text("span", money(values.actual, currency), "amount"));
  const about = text("span", "", "hint");
  if (row.budgeted) {
    about.append(
      phrase("span", "comparison.planned", { amount: money(values.planned, currency) }),
      " · ",
      describeDifference(values, currency, comesIn(row, names)),
    );
  } else if (comesIn(row, names) && row.category_id) about.append(translated("span", "category.income"));
  if (about.hasChildNodes()) entry.append(about);
  if (row.budgeted) {
    const bar = text("span", "", "bar");
    const [planned, actual] = [Number(values.planned), Number(values.actual)]; // only for its length
    const share = planned > 0 ? actual / planned : actual > 0 ? 1 : 0;
    bar.style.setProperty("--share", `${Math.min(1, Math.max(0, share)) * 100}%`);
    entry.append(bar);
  }
  return entry;
}

function describeTotals(compared: Comparison, span: Span): HTMLElement {
  const sums = document.createElement("dl");
  sums.className = "sums";
  for (const [key, label] of [
    ["left", "budget.left"],
    ["income", "category.income"],
    ["expenses", "category.expense"],
    ["received", "month.received"],
    ["sent", "month.sent"],
  ] as const) {
    const { planned, actual } = compared.totals[key][span];
    if ((key === "sent" || key === "received") && isZero(planned) && isZero(actual)) continue;
    const pair = document.createElement("div");
    if (key === "left") pair.className = "net";
    const plan = phrase("dd", "comparison.planned", { amount: money(planned, compared.currency) });
    plan.className = "plan-value";
    pair.append(translated("dt", label), text("dd", money(actual, compared.currency)), plan);
    sums.append(pair);
  }
  return sums;
}

/** Names what has no exchange rate and is therefore not in the sums. */
export function listMissing(missing: readonly { currency: string; flow: Flow }[]): HTMLElement[] {
  const entries = missing.flatMap(({ currency, flow }) =>
    (
      [
        ["income", "category.income"],
        ["expenses", "category.expense"],
        ["received", "month.received"],
        ["sent", "month.sent"],
      ] as const
    )
      .filter(([key]) => !isZero(flow[key]))
      .map(([key, label]) => {
        const entry = document.createElement("li");
        entry.append(translated("span", label), text("span", money(flow[key], currency), "amount"));
        return entry;
      }),
  );
  if (entries.length === 0) return [];
  const note = translated("p", "comparison.incomplete");
  note.className = "notice";
  const list = text("ul", "", "list");
  list.append(...entries);
  const section = document.createElement("section");
  section.append(translated("h2", "comparison.missing"), note, list);
  return [section];
}

const spanOf = (): Span =>
  choice.querySelector<HTMLInputElement>("input:checked")?.value === "to_date" ? "to_date" : "month";

function show(): void {
  if (!shown) return;
  const { compared, names } = shown;
  const span = spanOf();
  const typeOf = (row: ComparisonRow) => names.categories.get(row.category_id ?? "")?.type;
  const groups: [string, (row: ComparisonRow) => boolean][] = [
    ["category.expense", (row) => row.budgeted && typeOf(row) === "expense"],
    ["comparison.not_budgeted", (row) => !row.budgeted && !isZero(row[span].actual)],
    ["category.income", (row) => row.budgeted && typeOf(row) === "income"],
    ["budget.movements", (row) => row.budgeted && !row.category_id],
  ];
  const name = (row: ComparisonRow) => categoryName(names, row.category_id ?? "");
  find<HTMLElement>("#comparison-rows").replaceChildren(
    ...groups.flatMap(([title, belongs]) => {
      const rows = compared.rows
        .filter(belongs)
        .toSorted((a, b) => name(a).localeCompare(name(b), document.documentElement.lang));
      if (rows.length === 0) return [];
      const section = document.createElement("section");
      const list = text("ul", "", "list bars");
      list.append(...rows.map((row) => describeRow(row, names, compared, span)));
      section.append(translated("h2", title), list);
      return [section];
    }),
    ...listMissing(compared.missing.map((one) => ({ currency: one.currency, flow: one[span] }))),
  );
  find<HTMLElement>("#comparison-totals").replaceChildren(describeTotals(compared, span));
  render();
}
choice.addEventListener("change", show);

onPage("comparison", async (wanted) => {
  const now = today().slice(0, 7);
  const current = /^\d{4}-(0[1-9]|1[0-2])$/.test(wanted) ? wanted : now;
  shown = undefined;
  for (const id of ["comparison-rows", "comparison-totals"]) find<HTMLElement>(`#${id}`).replaceChildren();
  for (const id of ["comparison-body", "no-comparison", "comparison-open"])
    find<HTMLElement>(`#${id}`).hidden = true;
  setText("#comparison-title", month(current));
  for (const [id, step] of [
    ["previous", -1],
    ["next", 1],
  ] as const)
    find<HTMLAnchorElement>(`#${id}-comparison`).href = `#/comparison/${neighbour(current, step)}`;
  const names = await loadNames();
  const budget = await budgetFor(current);
  if (!names) return;
  if (!budget) {
    find<HTMLElement>("#no-comparison").hidden = false;
    return;
  }
  const compared = await load((space) => api.compareBudget(space, budget.id, current));
  if (!compared) return;
  shown = { compared, names };
  const link = find<HTMLAnchorElement>("#compared-budget");
  link.href = `#/budget/${budget.id}`;
  setText("#compared-period", periodName(compared.first_month));
  find<HTMLElement>("#comparison-open").hidden = current < now;
  find<HTMLElement>("#comparison-body").hidden = false;
  show();
});

/** The plan of this month on the overview; nothing without a budget in force. */
export async function showThisBudget(): Promise<void> {
  const place = find<HTMLElement>("#this-budget");
  place.hidden = true;
  const current = today().slice(0, 7);
  const names = await loadNames();
  const budget = await budgetFor(current);
  if (!names || !budget) return;
  const compared = await load((space) => api.compareBudget(space, budget.id, current));
  if (!compared) return;
  const { expenses } = compared.totals;
  const sum = phrase("p", "comparison.expenses", {
    actual: money(expenses.month.actual, compared.currency),
    planned: money(expenses.month.planned, compared.currency),
  });
  sum.append(" ");
  const state = document.createElement("p");
  state.append(describeDifference(expenses.month, compared.currency, false));
  const over = compared.rows.filter(
    (row) =>
      row.budgeted &&
      !comesIn(row, names) &&
      !isZero(row.month.difference) &&
      !row.month.difference.startsWith("-"),
  );
  const list = text("ul", "", "list bars");
  list.append(...over.map((row) => describeRow(row, names, compared, "month")));
  const content = find<HTMLElement>("#this-budget-content");
  content.replaceChildren(sum, state);
  if (over.length > 0) content.append(translated("h3", "comparison.over"), list);
  if (compared.missing.length > 0) {
    const note = translated("p", "comparison.incomplete");
    note.className = "notice";
    content.append(note);
  }
  place.hidden = false;
  render();
}

onForget(() => {
  shown = undefined;
  for (const id of ["comparison-rows", "comparison-totals", "this-budget-content"])
    find<HTMLElement>(`#${id}`).replaceChildren();
  for (const id of ["comparison-title", "compared-period"]) setText(`#${id}`, "");
});
