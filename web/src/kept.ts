// Kept forecasts: as they were calculated on a day, beside what happened
// since. The server keeps them unchanged and compares; this page only shows.

import { addAmounts, decimals, formatDecimal, negate } from "./amount.ts";
import { api, type KeptComparison, type KeptForecast, type KeptRow } from "./api.ts";
import { lineName } from "./budget.ts";
import {
  allowChanges,
  day,
  load,
  locale,
  moment,
  money,
  month,
  phrase,
  spaceId,
  text,
  today,
  translated,
} from "./content.ts";
import { accountName, loadNames, type Names } from "./names.ts";
import { attempt, find, onClick, render, showSaved } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { isZero } from "./reasons.ts";

const kinds = ["planned", "usual"] as const;
const plain = (amount: string) => formatDecimal(amount, locale());
const area = (name: string) => find<HTMLElement>(`#kept-${name}`);

let names: Names | undefined;
let shown: KeptComparison | undefined;
/** Past months that the person called complete. */
let complete: string[] = [];
let asked = 0;

function describeKept(one: KeptForecast): HTMLLIElement {
  const entry = document.createElement("li");
  const link = document.createElement("a");
  link.href = `#/kept-forecast/${one.id}`;
  link.append(phrase("strong", "kept.of", { date: day(one.today) }));
  entry.append(link);
  if (one.note) entry.append(text("p", one.note));
  entry.append(phrase("p", "kept.about", { month: month(one.first_month), person: one.kept_by }));
  entry.lastElementChild?.classList.add("hint");
  return entry;
}

onPage("kept", async () => {
  area("list").replaceChildren();
  const all = await load((space) => api.keptForecasts(space));
  if (!all) return;
  area("none").hidden = all.length > 0;
  area("list").replaceChildren(...all.map(describeKept));
  render();
});

/** The difference of what happened to an estimate, in words. */
function describeDifference(estimate: string, happened: string, currency: string): HTMLElement {
  const difference = addAmounts([happened, negate(estimate)], decimals(currency));
  if (isZero(difference)) return translated("span", "kept.exact");
  const less = difference.startsWith("-");
  return phrase("span", less ? "kept.less" : "kept.more", {
    amount: money(less ? negate(difference) : difference, currency),
  });
}

/** What was expected in the compared months beside what happened. */
function describeSums(row: KeptRow, currency: string): HTMLElement {
  const list = document.createElement("dl");
  list.className = "sums estimates";
  const happened = document.createElement("div");
  happened.append(translated("dt", "kept.happened"), text("dd", money(row.sums.happened, currency)));
  list.append(happened);
  for (const kind of kinds) {
    const sum = row.sums[kind];
    if (sum === null) continue;
    const pair = document.createElement("div");
    const about = document.createElement("dd");
    about.className = "plan-value";
    about.append(describeDifference(sum, row.sums.happened, currency));
    pair.append(translated("dt", `forecast.${kind}`), text("dd", money(sum, currency)), about);
    list.append(pair);
  }
  return list;
}

/** Each compared month: the estimates as kept and what happened. */
function describeMonths(check: KeptComparison, row: KeptRow): HTMLElement {
  const table = document.createElement("table");
  const head = table.createTHead().insertRow();
  const possible = kinds.filter((kind) => row.kept[kind]);
  for (const key of ["nav.month", ...possible.map((kind) => `forecast.${kind}`), "kept.happened"]) {
    const title = translated("th", key);
    title.setAttribute("scope", "col");
    head.append(title);
  }
  const body = table.createTBody();
  for (const [i, one] of check.months.entries()) {
    if (!one.compared) continue;
    const line = body.insertRow();
    const name = document.createElement("th");
    name.setAttribute("scope", "row");
    name.append(month(one.month));
    line.append(
      name,
      ...possible.map((kind) => text("td", plain(row.kept[kind]?.amounts[i] ?? "0"))),
      text("td", plain(row.now.amounts[i] ?? "0")),
    );
  }
  const scroller = text("div", "", "scroller plan");
  scroller.append(table);
  return scroller;
}

function describeRow(check: KeptComparison, row: KeptRow, known: Names): HTMLElement {
  const key = row.category_id ?? row.movement ?? "";
  const entry = document.createElement("li");
  entry.dataset["line"] = key;
  const title = document.createElement("h3");
  title.append(lineName(known, key));
  entry.append(title, describeSums(row, check.kept.currency));
  if (!row.kept.planned && !row.kept.usual) entry.append(translated("p", "kept.new_line"));
  const details = document.createElement("details");
  details.append(translated("summary", "forecast.by_month"), describeMonths(check, row));
  entry.append(details);
  return entry;
}

function showOpen(check: KeptComparison, known: Names): void {
  const entries = check.months
    .filter((one) => one.open && one.over && (one.missing.length > 0 || complete.includes(one.month)))
    .map((one) => {
      const entry = document.createElement("li");
      const label = document.createElement("label");
      label.className = "check";
      const input = document.createElement("input");
      input.type = "checkbox";
      input.id = `kept-complete-${one.month}`;
      input.checked = complete.includes(one.month);
      input.addEventListener("change", () => {
        const before = complete;
        complete = input.checked ? [...before, one.month] : before.filter((other) => other !== one.month);
        void attempt(async () => {
          try {
            await compare(check.kept.id);
          } catch (error) {
            complete = before;
            input.checked = !input.checked;
            throw error;
          }
        });
      });
      const name = text("span", month(one.month));
      name.id = `kept-open-${one.month}`;
      input.setAttribute("aria-describedby", name.id);
      label.append(input, translated("span", "forecast.complete"));
      entry.append(
        name,
        text("span", one.missing.map((id) => accountName(known, id)).join(", "), "hint"),
        label,
      );
      return entry;
    });
  area("open").replaceChildren(...entries);
  area("open-area").hidden = entries.length === 0;
}

function show(): void {
  if (!shown || !names) return;
  const [check, known] = [shown, names];
  const focused = document.activeElement?.id;
  const { kept } = check;
  area("title").replaceChildren(phrase("span", "kept.of", { date: day(kept.today) }));
  area("about").replaceChildren(
    ...(kept.note ? [text("p", kept.note)] : []),
    phrase("p", "kept.made", {
      month: month(kept.first_month),
      person: kept.kept_by,
      at: moment(kept.kept_at),
      program: kept.program,
    }),
  );
  showOpen(check, known);
  const compared = check.months.filter((one) => one.compared).map((one) => one.month);
  area("nothing").hidden = compared.length > 0;
  area("result").hidden = compared.length === 0;
  area("months").replaceChildren(
    compared.length === 0
      ? text("span", "")
      : phrase("span", compared.length === 1 ? "kept.one_month" : "forecast.period", {
          from: month(compared[0] ?? ""),
          to: month(compared.at(-1) ?? ""),
        }),
  );
  area("notes").replaceChildren(
    ...(check.unconverted.length > 0
      ? [phrase("p", "kept.unconverted", { currencies: check.unconverted.join(", ") })]
      : []),
  );
  area("totals").replaceChildren(
    ...(
      [
        ["left", "budget.left"],
        ["income", "category.income"],
        ["expenses", "category.expense"],
      ] as const
    ).map(([name, label]) => {
      const box = document.createElement("section");
      box.append(translated("h2", label), describeSums(check.totals[name], kept.currency));
      const details = document.createElement("details");
      details.append(translated("summary", "forecast.by_month"), describeMonths(check, check.totals[name]));
      box.append(details);
      return box;
    }),
  );
  area("rows").replaceChildren(
    ...check.rows
      .filter(
        (row) =>
          !isZero(row.sums.happened) || [row.sums.planned, row.sums.usual].some((one) => one && !isZero(one)),
      )
      .map((row) => describeRow(check, row, known)),
  );
  allowChanges();
  find<HTMLElement>("#kept-body").hidden = false;
  render();
  if (focused) document.getElementById(focused)?.focus();
}

/** Only the newest answer counts. */
async function compare(id: string): Promise<void> {
  const mine = ++asked;
  const answer = await load((space) => api.checkKept(space, id, today(), complete));
  if (!answer || mine !== asked) return;
  shown = answer;
  show();
}

onPage("kept-forecast", async (id) => {
  find<HTMLElement>("#kept-body").hidden = true;
  find<HTMLElement>("#confirm-forget-kept").hidden = true;
  shown = undefined;
  complete = [];
  names = await loadNames();
  if (names) await compare(id);
});

onClick("#forget-kept", async () => {
  const confirm = find<HTMLButtonElement>("#confirm-forget-kept");
  confirm.hidden = false;
  confirm.focus();
});

onClick("#confirm-forget-kept", async () => {
  if (!shown) return;
  await api.forgetKept(spaceId(), shown.kept.id);
  showSaved("kept.forgotten");
  await go("kept");
});
