// Two years of a category, or of all income and expenses, each month beside
// the same month a year before. The server reads the monthly reports; nothing
// here is estimated or calculated beyond a difference.

import { addAmounts, decimals, formatDecimal, negate } from "./amount.ts";
import { api, type Trend } from "./api.ts";
import { allowChanges, load, locale, money, month, phrase, text, today, translated } from "./content.ts";
import { shortMonth } from "./month.ts";
import { categoryName, loadNames, type Names } from "./names.ts";
import { attempt, find, render, say } from "./page.ts";
import { onPage } from "./pages.ts";
import { isZero } from "./reasons.ts";
import { onForget } from "./spaces.ts";

const choice = find<HTMLSelectElement>("#trend-category");
const area = (name: string) => find<HTMLElement>(`#trend-${name}`);
const areas = ["range", "notes", "sums", "chart", "table"];
/** Choices that are not a category; all three come in one answer. */
const totals = ["expenses", "income", "left"];

/** Without the currency, which is above the table. */
const plain = (amount: string) => formatDecimal(amount, locale());

let names: Names | undefined;
let asked = 0;

function difference(amount: string, before: string, currency: string): string {
  return addAmounts([amount, negate(before)], decimals(currency));
}

function term(key: string, amount: string, currency: string): HTMLElement {
  const pair = document.createElement("div");
  pair.append(translated("dt", key), text("dd", money(amount, currency)));
  return pair;
}

/** Two thin bars a month: the year before quiet, the month itself strong. */
function describeChart(trend: Trend, line: Trend["lines"][number]): HTMLElement[] {
  if ([...line.amounts, ...line.year_before].some((one) => one.startsWith("-"))) return [];
  const most = Math.max(...[...line.amounts, ...line.year_before].map(Number));
  if (most <= 0) return [];
  const share = (amount: string) => `${(Number(amount) / most) * 100}%`; // only drawn
  return trend.months.map((name, i) => {
    const amount = line.amounts[i] ?? "0";
    const before = line.year_before[i] ?? "0";
    const entry = document.createElement("li");
    const other = say("trend.year_before_of", { amount: money(before, trend.currency) });
    entry.title = `${month(name)}: ${money(amount, trend.currency)} · ${other}`;
    if (i === trend.months.length - 1) entry.ariaCurrent = "date";
    const bars = text("span", "", "pair");
    const quiet = text("span", "", "bar before");
    quiet.style.setProperty("--share", share(before));
    const strong = text("span", "", "bar");
    strong.style.setProperty("--share", share(amount));
    bars.append(quiet, strong);
    const label = text(
      "span",
      name.endsWith("-01") || i === 0 ? `${shortMonth(`${name}-01`)} ${name.slice(2, 4)}` : "",
    );
    entry.append(bars, label);
    return entry;
  });
}

function describeTable(trend: Trend, line: Trend["lines"][number]): HTMLElement {
  const table = document.createElement("table");
  const head = table.createTHead().insertRow();
  for (const key of ["nav.month", "trend.amount", "trend.year_before", "trend.change"]) {
    const title = translated("th", key);
    title.setAttribute("scope", "col");
    head.append(title);
  }
  const body = table.createTBody();
  for (let i = trend.months.length - 1; i >= 0; i--) {
    const amount = line.amounts[i] ?? "0";
    const before = line.year_before[i] ?? "0";
    const row = body.insertRow();
    const name = document.createElement("th");
    name.setAttribute("scope", "row");
    name.append(month(trend.months[i] ?? ""));
    if (i === trend.months.length - 1) name.append(" ", translated("span", "trend.so_far"));
    const change = difference(amount, before, trend.currency);
    row.append(
      name,
      text("td", plain(amount)),
      text("td", plain(before)),
      text("td", isZero(change) ? "–" : `${change.startsWith("-") ? "" : "+"}${plain(change)}`),
    );
  }
  return table;
}

function show(trend: Trend, key: string): void {
  const line = trend.lines.find((one) => one.key === key) ?? trend.lines[0];
  if (!line) return;
  const c = trend.currency;
  area("range").replaceChildren(
    phrase("span", "forecast.period", {
      from: month(trend.months[0] ?? ""),
      to: month(trend.months.at(-1) ?? ""),
    }),
  );
  const notes: HTMLElement[] = [];
  if (trend.unconverted.length > 0)
    notes.push(phrase("p", "trend.unconverted", { months: trend.unconverted.map(month).join(", ") }));
  area("notes").replaceChildren(...notes);
  area("sums").replaceChildren(
    term("trend.year", line.year, c),
    term("trend.before", line.before, c),
    term("trend.change", difference(line.year, line.before, c), c),
  );
  const bars = describeChart(trend, line);
  area("chart").replaceChildren(...bars);
  area("picture").hidden = bars.length === 0;
  area("table").replaceChildren(describeTable(trend, line));
  render();
}

/** Only the newest answer counts. */
async function calculate(): Promise<void> {
  const mine = ++asked;
  const key = choice.value;
  const category = totals.includes(key) ? "" : key;
  const answer = await load((space) => api.trend(space, category, today()));
  if (!answer || mine !== asked) return;
  const empty = answer.lines.every((line) => [...line.amounts, ...line.year_before].every(isZero));
  allowChanges();
  // Amounts without a rate are named in the notes, although they are not in the lines.
  find<HTMLElement>("#trend-none").hidden = !empty || answer.unconverted.length > 0;
  find<HTMLElement>("#trend-body").hidden = empty && answer.unconverted.length === 0;
  show(answer, key);
}

function fillChoice(known: Names): void {
  const before = choice.value || "expenses";
  const lang = document.documentElement.lang;
  const all = totals.map((key) => {
    const option = new Option("", key);
    option.dataset["i18n"] = `trend.${key}`;
    return option;
  });
  const order = { expense: 0, income: 1 };
  const categories = [...known.categories.values()]
    .sort(
      (a, b) =>
        order[a.type] - order[b.type] ||
        categoryName(known, a.id).localeCompare(categoryName(known, b.id), lang),
    )
    .map((one) => new Option(categoryName(known, one.id), one.id));
  choice.replaceChildren(...all, ...categories);
  choice.value = [...choice.options].some((one) => one.value === before) ? before : "expenses";
  render();
}

choice.addEventListener("change", () => void attempt(calculate));

onPage("trends", async () => {
  find<HTMLElement>("#trend-body").hidden = true;
  find<HTMLElement>("#trend-none").hidden = true;
  names = await loadNames();
  if (!names) return;
  fillChoice(names);
  await calculate();
});

onForget(() => {
  names = undefined;
  choice.replaceChildren();
  for (const name of areas) area(name).replaceChildren();
});
