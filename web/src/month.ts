// Reports about a month: its page and the short form on the overview.

import { api, type Month, type MonthTotals, type Part, type Sums } from "./api.ts";
import {
  allowChanges,
  load,
  locale,
  money,
  month,
  rounded,
  setText,
  text,
  today,
  translated,
} from "./content.ts";
import { categoryColor, categoryName, loadNames, type Names } from "./names.ts";
import { find, render } from "./page.ts";
import { onPage } from "./pages.ts";
import { describeUse } from "./rates.ts";
import { onForget } from "./spaces.ts";

const comparedMonths = 6;

const isZero = (amount: string) => /^-?[0.]+$/.test(amount);

export function neighbour(current: string, step: number): string {
  const [year = 0, number = 1] = current.split("-").map(Number);
  return new Date(Date.UTC(year, number - 1 + step, 1)).toISOString().slice(0, 7);
}

export function shortMonth(date: string): string {
  return new Intl.DateTimeFormat(locale(), { month: "short", timeZone: "UTC" })
    .format(new Date(date))
    .replace(".", "");
}

/** Sums as a list of terms; what is left comes first on the screen. */
export function describeSums(total: Sums): HTMLElement {
  const summary = document.createElement("dl");
  summary.className = "sums";
  for (const [key, amount] of [
    ["category.income", total.income],
    ["category.expense", total.expenses],
    ["month.net", total.net],
    ["month.sent", total.sent],
    ["month.received", total.received],
  ] as const) {
    // Most months have no movements between spaces.
    if ((key === "month.sent" || key === "month.received") && isZero(amount)) continue;
    summary.append(sum(key, text("dd", money(amount, total.currency))));
  }
  return summary;
}

function sum(key: string, value: HTMLElement): HTMLElement {
  const pair = document.createElement("div");
  if (key === "month.net") pair.className = "net";
  pair.append(translated("dt", key), value);
  return pair;
}

/** Categories by amount, each with a bar. The numbers only set its length. */
function bars(all: Names, parts: readonly Part[], currency: string): HTMLElement {
  const sorted = parts.toSorted((a, b) => Number(b.amount) - Number(a.amount));
  const most = Math.max(...sorted.map(({ amount }) => Number(amount)), 0);
  const list = document.createElement("ul");
  list.className = "list bars";
  for (const part of sorted) {
    const entry = text("li", categoryName(all, part.category_id));
    const bar = document.createElement("span");
    bar.className = "bar";
    bar.dataset["color"] = categoryColor(all, part.category_id);
    const share = most > 0 ? Math.max(0, Number(part.amount) / most) : 0;
    bar.style.setProperty("--share", `${share * 100}%`);
    entry.append(text("span", money(part.amount, currency), "amount"), bar);
    list.append(entry);
  }
  return list;
}

function describeCategories(all: Names, total: MonthTotals): HTMLElement[] {
  const out: HTMLElement[] = [];
  for (const type of ["expense", "income"] as const) {
    const ofType = total.categories.filter((part) => all.categories.get(part.category_id)?.type === type);
    if (ofType.length === 0) continue;
    const section = document.createElement("section");
    section.append(translated("h2", `category.${type}`), bars(all, ofType, total.currency));
    out.push(section);
  }
  return out;
}

function isEmpty({ categories, unconverted, sent, received, difference }: Month): boolean {
  return (
    categories.length === 0 && unconverted.length === 0 && [sent, received, difference ?? "0"].every(isZero)
  );
}

onPage("month", async (wanted) => {
  const current = /^\d{4}-\d{2}$/.test(wanted) ? wanted : today().slice(0, 7);
  const totals = find<HTMLElement>("#month-totals");
  const notes = find<HTMLElement>("#month-notes");
  const content = find<HTMLElement>("#month");
  for (const element of [totals, notes, content]) element.replaceChildren();
  find<HTMLElement>("#compare").hidden = true;
  const all = await loadNames();
  const report = await load((space) => api.month(space, current));
  if (!all || !report) return;
  setText("#month-title", month(current));
  find<HTMLAnchorElement>("#previous-month").href = `#/month/${neighbour(current, -1)}`;
  find<HTMLAnchorElement>("#next-month").href = `#/month/${neighbour(current, 1)}`;
  const { unconverted, difference } = report;
  const empty = isEmpty(report);
  find<HTMLElement>("#empty-month").hidden = !empty;
  allowChanges();
  if (!empty) {
    const summary = describeSums(report);
    if (report.foreign) {
      summary.append(
        sum(
          "month.difference",
          difference === undefined
            ? translated("dd", "month.unknown")
            : text("dd", money(difference, report.currency)),
        ),
      );
    }
    totals.append(summary);
    if (report.foreign) describeUse(notes, report.rates, unconverted.length > 0);
    content.append(...describeCategories(all, report));
    for (const total of unconverted) {
      const title = document.createElement("h2");
      title.append(translated("span", "month.unconverted"), ` ${total.currency}`);
      content.append(title, describeSums(total), ...describeCategories(all, total));
    }
  }
  render();
  await compare(current, report);
});

/** Shows the expenses of the months until this one. */
async function compare(current: string, report: Month): Promise<void> {
  const names = Array.from({ length: comparedMonths }, (_, i) => neighbour(current, i + 1 - comparedMonths));
  const reports = await load((space) =>
    Promise.all(names.map((name) => (name === current ? report : api.month(space, name)))),
  );
  // One month alone is no comparison.
  if (!reports || reports.filter(({ expenses }) => !isZero(expenses)).length < 2) return;
  const most = Math.max(...reports.map(({ expenses }) => Number(expenses)));
  find<HTMLElement>("#compare-months").replaceChildren(
    ...reports.map(({ expenses }, i) => {
      const name = names[i] ?? "";
      const entry = document.createElement("li");
      const link = document.createElement("a");
      link.href = `#/month/${name}`;
      if (name === current) link.ariaCurrent = "page";
      const bar = document.createElement("span");
      bar.className = "bar";
      bar.style.setProperty("--share", `${Math.max(0, Number(expenses) / most) * 100}%`);
      link.append(text("span", rounded(expenses)), bar, text("span", shortMonth(`${name}-01`)));
      entry.append(link);
      return entry;
    }),
  );
  find<HTMLElement>("#compare-incomplete").hidden = reports.every(
    ({ unconverted }) => unconverted.length === 0,
  );
  find<HTMLElement>("#compare").hidden = false;
}

/** The current month on the overview. */
export async function showThisMonth(): Promise<void> {
  const current = today().slice(0, 7);
  const all = await loadNames();
  const report = await load((space) => api.month(space, current));
  if (!all || !report) return;
  setText("#this-month-title", month(current));
  const content = find<HTMLElement>("#this-month-content");
  content.replaceChildren();
  if (isEmpty(report)) content.append(translated("p", "month.empty"));
  else {
    if (report.unconverted.length > 0) {
      const note = translated("p", "rate.incomplete");
      note.className = "notice";
      content.append(note);
    }
    const expenses = report.categories.filter(
      (part) => all.categories.get(part.category_id)?.type === "expense",
    );
    content.append(describeSums(report), bars(all, expenses, report.currency));
  }
  find<HTMLElement>("#this-month").hidden = false;
  render();
}

onForget(() => {
  for (const id of ["month", "month-totals", "month-notes", "compare-months", "this-month-content"])
    find<HTMLElement>(`#${id}`).replaceChildren();
  for (const id of ["month-title", "this-month-title"]) setText(`#${id}`, "");
});
