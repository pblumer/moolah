// How twelve months will probably end: as planned, and as so far. Everything
// here is an estimate that the server calculates; nothing is stored.

import { addAmounts, decimals, formatDecimal, negate } from "./amount.ts";
import { api, type Forecast, type ForecastEstimate, type ForecastRow } from "./api.ts";
import { lineName } from "./budget.ts";
import { listMissing } from "./comparison.ts";
import {
  allowChanges,
  day,
  load,
  locale,
  money,
  month,
  phrase,
  spaceId,
  text,
  today,
  translated,
} from "./content.ts";
import { accountName, categoryName, loadNames, type Names } from "./names.ts";
import { attempt, find, onSubmit, render, showSaved } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { explainBasis, explainGaps, isZero } from "./reasons.ts";
import { scrolling } from "./scrollers.ts";
import { onForget } from "./spaces.ts";

const choice = find<HTMLElement>("#forecast-period");
const body = find<HTMLElement>("#forecast-body");
const area = (name: string) => find<HTMLElement>(`#forecast-${name}`);
const areas = ["range", "notes", "open", "totals", "rows", "missing", "basis"];
const kinds = ["planned", "usual"] as const;
/** Without the currency, which is above the table. */
const plain = (amount: string) => formatDecimal(amount, locale());

let names: Names | undefined;
let shown: Forecast | undefined;
/** Past months that the person called complete. */
let complete: string[] = [];
let asked = 0;
/** Keeping the same forecast twice keeps it once. */
let keeping = "";
const keepForm = find<HTMLFormElement>("#keep-form");

const nextTwelve = () =>
  choice.querySelector<HTMLInputElement>("input:checked")?.value === "next" ? today().slice(0, 7) : "";

/** Only the newest answer counts. */
async function calculate(): Promise<void> {
  const mine = ++asked;
  body.ariaBusy = "true";
  try {
    const settings = { today: today(), first_month: nextTwelve(), complete };
    const answer = await load((space) => api.forecast(space, settings));
    if (!answer || mine !== asked) return;
    shown = answer;
    show();
  } finally {
    if (mine === asked) body.ariaBusy = null;
  }
}

/** Says in words how an estimate differs from the budget. */
function describeDifference(amount: string, budget: string, currency: string, comes: boolean): HTMLElement {
  const difference = addAmounts([amount, negate(budget)], decimals(currency));
  if (isZero(difference)) return translated("span", "forecast.same");
  const less = difference.startsWith("-");
  return phrase(comes === less ? "strong" : "span", less ? "forecast.less" : "forecast.more", {
    amount: money(less ? negate(difference) : difference, currency),
  });
}

/** Both estimates beside each other, with the budget below. */
function describeEstimates(one: ForecastEstimate, currency: string, comes: boolean): HTMLElement {
  const list = document.createElement("dl");
  list.className = "sums estimates";
  for (const kind of kinds) {
    const year = one[kind];
    if (!year) continue;
    const pair = document.createElement("div");
    pair.append(translated("dt", `forecast.${kind}`), text("dd", money(year.total, currency)));
    if (one.budget) {
      const about = document.createElement("dd");
      about.className = "plan-value";
      about.append(describeDifference(year.total, one.budget.total, currency, comes));
      pair.append(about);
    }
    list.append(pair);
  }
  return list;
}

function describeSoFar(one: ForecastEstimate, currency: string): HTMLElement {
  const hint = text("p", "", "hint");
  hint.append(phrase("span", "forecast.happened", { amount: money(one.happened.total, currency) }));
  if (one.budget)
    hint.append(" · ", phrase("span", "comparison.planned", { amount: money(one.budget.total, currency) }));
  return hint;
}

/**
 * One line for the months that are over, then one for each that is open. All
 * amounts are in the currency of the forecast.
 */
function describeMonths({ months, currency }: Forecast, row: ForecastRow): HTMLElement {
  const table = document.createElement("table");
  const head = table.createTHead().insertRow();
  const possible = kinds.filter((kind) => row[kind]);
  for (const key of ["nav.month", "forecast.actual", ...possible.map((kind) => `forecast.${kind}`)]) {
    const title = translated("th", key);
    title.setAttribute("scope", "col");
    head.append(title);
  }
  const rows = table.createTBody();
  const add = (name: HTMLElement, happened: string, estimates: readonly string[]) => {
    const line = rows.insertRow();
    const title = document.createElement("th");
    title.setAttribute("scope", "row");
    title.append(name);
    line.append(title, text("td", plain(happened)), ...estimates.map((one) => text("td", plain(one))));
  };
  const first = months.findIndex(({ open }) => open);
  if (first > 0) {
    const sum = addAmounts(row.happened.amounts.slice(0, first), decimals(currency));
    const [from, to] = [month(months[0]?.month ?? ""), month(months[first - 1]?.month ?? "")];
    const name = first === 1 ? text("span", from) : phrase("span", "forecast.period", { from, to });
    add(
      name,
      sum,
      possible.map(() => sum),
    );
  }
  for (const [i, one] of months.entries()) {
    if (i < first) continue;
    const at = (year?: { amounts: string[] }) => year?.amounts[i] ?? "0";
    add(
      text("span", month(one.month)),
      at(row.happened),
      possible.map((kind) => at(row[kind])),
    );
  }
  return scrolling(table, "forecast.by_month");
}

function describeRow(forecast: Forecast, row: ForecastRow, known: Names): HTMLElement {
  const { currency } = forecast;
  const key = row.category_id ?? row.movement ?? "";
  const entry = document.createElement("li");
  entry.dataset["line"] = key;
  const title = document.createElement("h3");
  title.append(lineName(known, key));
  const comes = key === "received" || known.categories.get(key)?.type === "income";
  entry.append(title, describeEstimates(row, currency, comes), describeSoFar(row, currency));
  const details = document.createElement("details");
  details.append(translated("summary", "forecast.by_month"), describeMonths(forecast, row));
  if (row.due.length > 0) {
    const list = text("ul", "", "reasons");
    list.append(
      ...row.due.map((one) =>
        phrase("li", "forecast.due_one", {
          name: one.counterparty,
          amount: money(one.amount, currency),
          date: day(one.date),
        }),
      ),
    );
    details.append(translated("p", "forecast.due"), list);
  }
  entry.append(details);
  return entry;
}

function describeTotals({ totals, currency }: Forecast): HTMLElement[] {
  return (
    [
      ["left", "budget.left"],
      ["income", "category.income"],
      ["expenses", "category.expense"],
      ["received", "month.received"],
      ["sent", "month.sent"],
    ] as const
  ).flatMap(([key, label]) => {
    const one = totals[key];
    const everything = [one.happened, one.budget, one.planned, one.usual];
    if ((key === "sent" || key === "received") && everything.every((year) => !year || isZero(year.total)))
      return [];
    const comes = key === "left" || key === "income" || key === "received";
    const section = document.createElement("section");
    section.append(
      translated("h2", label),
      describeEstimates(one, currency, comes),
      describeSoFar(one, currency),
    );
    return [section];
  });
}

/** Past months that count as open, each with the accounts that miss something. */
function showOpen(forecast: Forecast, known: Names): void {
  const now = today().slice(0, 7);
  const entries = forecast.months
    .filter((one) => one.month < now && (one.open || complete.includes(one.month)))
    .map((one) => {
      const entry = document.createElement("li");
      const label = document.createElement("label");
      label.className = "check";
      const input = document.createElement("input");
      input.type = "checkbox";
      input.id = `complete-${one.month}`;
      input.checked = !one.open;
      input.addEventListener("change", () => {
        const before = complete;
        complete = input.checked ? [...before, one.month] : before.filter((other) => other !== one.month);
        void attempt(async () => {
          try {
            await calculate();
          } catch (error) {
            complete = before;
            input.checked = !input.checked;
            throw error;
          }
        });
      });
      const name = text("span", month(one.month));
      name.id = `open-${one.month}`;
      input.setAttribute("aria-describedby", name.id);
      label.append(input, translated("span", "forecast.complete"));
      const accounts = one.missing.map((id) => accountName(known, id)).join(", ");
      entry.append(name);
      if (accounts) entry.append(text("span", accounts, "hint"));
      entry.append(label);
      return entry;
    });
  area("open").replaceChildren(...entries);
  area("open-area").hidden = entries.length === 0;
}

function show(): void {
  if (!shown || !names) return;
  const [forecast, known] = [shown, names];
  const focused = document.activeElement?.id;
  const { months, basis } = forecast;
  const possible = kinds.some((kind) => forecast.totals.left[kind]);
  const opened = new Set(
    [...area("rows").querySelectorAll<HTMLElement>("li:has(> details[open])")].map(
      (entry) => entry.dataset["line"],
    ),
  );
  area("range").replaceChildren(
    phrase("span", "forecast.period", {
      from: month(months[0]?.month ?? ""),
      to: month(months.at(-1)?.month ?? ""),
    }),
  );
  area("none").hidden = possible;
  area("result").hidden = !possible;
  showOpen(forecast, known);
  const unplanned = forecast.totals.left.planned && months.some((one) => one.open && !one.budgeted);
  area("notes").replaceChildren(...(unplanned ? [translated("p", "forecast.no_budget")] : []));
  area("totals").replaceChildren(...describeTotals(forecast));

  const group = (row: ForecastRow) =>
    row.movement ? 2 : known.categories.get(row.category_id ?? "")?.type === "income" ? 1 : 0;
  const name = (row: ForecastRow) => categoryName(known, row.category_id ?? "");
  area("rows").replaceChildren(
    ...forecast.rows
      .toSorted(
        (a, b) => group(a) - group(b) || name(a).localeCompare(name(b), document.documentElement.lang),
      )
      .map((row) => describeRow(forecast, row, known)),
  );
  for (const entry of area("rows").querySelectorAll<HTMLElement>("li[data-line]"))
    if (opened.has(entry.dataset["line"])) entry.querySelector("details")?.setAttribute("open", "");
  area("missing").replaceChildren(
    ...listMissing(forecast.missing.map((one) => ({ currency: one.currency, flow: one }))),
  );
  const gaps = explainGaps(basis, known, (id) => categoryName(known, id));
  const left = text("ul", "", "reasons");
  left.append(...gaps);
  area("basis").replaceChildren(
    ...explainBasis(basis),
    ...(gaps.length > 0 ? [translated("h3", "proposal.gaps"), left] : []),
    ...(basis.undecided_recurring > 0
      ? [phrase("p", "proposal.undecided", { count: basis.undecided_recurring })]
      : []),
  );
  allowChanges();
  find<HTMLElement>("#forecast-keep").hidden ||= !possible;
  body.hidden = false;
  render();
  if (focused) document.getElementById(focused)?.focus();
}

onSubmit(keepForm, async () => {
  const note = keepForm.querySelector<HTMLInputElement>("[name=note]")?.value ?? "";
  const { id } = await api.keepForecast(spaceId(), keeping, note, nextTwelve(), complete);
  keeping = crypto.randomUUID();
  keepForm.reset();
  showSaved("kept.stored");
  await go(`kept-forecast/${id}`);
});

choice.addEventListener("change", () => void attempt(calculate));

onPage("forecast", async () => {
  keeping = crypto.randomUUID();
  body.hidden = true;
  shown = undefined;
  complete = [];
  names = await loadNames();
  if (names) await calculate();
});

onForget(() => {
  names = undefined;
  shown = undefined;
  complete = [];
  body.hidden = true;
  for (const name of areas) area(name).replaceChildren();
});
