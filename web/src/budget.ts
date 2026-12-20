// Pages of the budget: all revisions, one of them, and the amounts of a line.

import { addAmounts, decimals, formatDecimal, negate, parseAmount } from "./amount.ts";
import {
  ApiError,
  api,
  type Budget,
  type BudgetAbout,
  type BudgetLine,
  type BudgetRevision,
  type BudgetYear,
  type Category,
} from "./api.ts";
import {
  allowChanges,
  change,
  day,
  field,
  item,
  load,
  locale,
  moment,
  money,
  month,
  phrase,
  setText,
  spaceId,
  text,
  today,
  translated,
} from "./content.ts";
import { shortMonth } from "./month.ts";
import { categoryName, loadNames, type Names } from "./names.ts";
import { find, onClick, onSubmit, render, showSaved, value } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { difference, monthsFrom, periods, spread, suggestPeriod } from "./plan.ts";
import { explainBasis, explainGaps, explainLine, isZero, lineTotal } from "./reasons.ts";
import { currentSpace, mayPost, mayPrepare, onForget } from "./spaces.ts";

const startForm = find<HTMLFormElement>("#start-budget");
const lineForm = find<HTMLFormElement>("#line-form");
const table = find<HTMLTableElement>("#plan");
// What scrolls must have the focus, so that the arrow keys can move it.
find<HTMLElement>(".plan").tabIndex = 0;
const period = find<HTMLSelectElement>("#budget-period");
const confirmAdopt = find<HTMLButtonElement>("#confirm-adopt");
const confirmDiscard = find<HTMLButtonElement>("#confirm-discard-budget");

const movements = ["sent", "received"] as const;

let shown: BudgetRevision | undefined;
let operation = "";
let editing: { revision: BudgetRevision; key: string; type: string } | undefined;

const keyOf = (line: BudgetLine): string => line.category_id ?? line.movement ?? "";

/** "2027", or the first and last month if the budget starts during the year. */
export function periodName(first: string): string {
  const last = monthsFrom(first)[11] ?? first;
  return first.endsWith("-01") ? first.slice(0, 4) : `${month(first)} – ${month(last)}`;
}

export function lineName(names: Names, key: string): HTMLElement {
  if (key === "sent" || key === "received") return translated("span", `month.${key}`);
  const name = text("span", categoryName(names, key));
  if (names.categories.get(key)?.closed) name.append(" (", translated("span", "category.archived"), ")");
  return name;
}

// All budgets

function describeRevision(about: BudgetAbout): HTMLElement {
  const adopted = about.adopted_at !== undefined;
  return phrase("span", `budget.about_${about.state}`, {
    number: about.number,
    person: (adopted ? about.adopted_by : about.created_by) ?? "",
    date: moment(about.adopted_at ?? about.created_at),
  });
}

onPage("budgets", async () => {
  const list = find<HTMLElement>("#budgets");
  list.replaceChildren();
  startForm.hidden = true;
  const all = await load(api.budgets);
  const space = currentSpace();
  if (!all || !space) return;
  find<HTMLElement>("#no-budgets").hidden = all.length > 0;
  list.append(
    ...all.flatMap((budget) =>
      budget.revisions.map((about) => {
        const entry = item(`budget/${about.id}`, periodName(budget.first_month));
        const hint = describeRevision(about);
        hint.className = "hint";
        entry.append(hint);
        if (about.state === "archived") entry.className = "quiet";
        return entry;
      }),
    ),
  );
  fillStart(all, space.fiscal_year_start_month);
  render();
});

/** Offers the next periods, and what a draft can start with. */
function fillStart(all: Budget[], startMonth: number): void {
  operation = crypto.randomUUID();
  const drafts = all.filter(({ revisions }) => revisions.some(({ state }) => state === "draft"));
  const free = periods(
    today(),
    startMonth,
    all.map((one) => one.first_month),
  ).filter((first) => !drafts.some((one) => one.first_month === first));
  const first = field(startForm, "first_month");
  first.replaceChildren(...free.map((one) => new Option(periodName(one), one)));
  const planned = new Set(all.map((one) => one.first_month));
  const unplanned = free.filter((one) => !planned.has(one));
  first.value = suggestPeriod(today(), startMonth, unplanned.length > 0 ? unplanned : free);
  const empty = translated("option", "budget.empty_draft") as HTMLOptionElement;
  empty.value = "";
  field(startForm, "copy_of").replaceChildren(
    empty,
    ...all.flatMap((budget) =>
      budget.revisions.map((about) => {
        const option = phrase("option", `budget.copy_${about.state}`, {
          period: periodName(budget.first_month),
          number: about.number,
        }) as HTMLOptionElement;
        option.value = about.id;
        option.defaultSelected = about.id === adoptedOf(all)?.id;
        return option;
      }),
    ),
  );
  startForm.hidden = free.length === 0 || !mayPrepare(currentSpace());
}

/** The newest adopted revision, of one period if it is given. */
function adoptedOf(all: Budget[], first?: string): BudgetAbout | undefined {
  return all
    .filter((budget) => !first || budget.first_month === first)
    .flatMap(({ revisions }) => revisions)
    .find(({ state }) => state === "adopted");
}

onSubmit(startForm, async () => {
  const started = await api.startBudget(
    spaceId(),
    operation,
    value(startForm, "first_month"),
    value(startForm, "copy_of"),
  );
  await go(`budget/${started.id}`);
});

// One revision

/** Without decimals if no amount has any, so that more fits on the screen. */
function formatter(revision: BudgetRevision): (amount: string) => string {
  const amounts = [...revision.lines, ...Object.values(revision.totals)].flatMap((one) => one.amounts);
  const whole = amounts.every((amount) => /^[^.]*(\.0*)?$/.test(amount));
  return (amount) => formatDecimal(whole ? (amount.split(".")[0] ?? "") : amount, locale());
}

/** Lines in the order of the page; a draft also has the categories that can get one. */
function keysOf(revision: BudgetRevision, names: Names, type: Category["type"]): string[] {
  const planned = new Set(revision.lines.map(keyOf));
  const all = [...names.categories.values()].filter((one) => one.type === type);
  const parents = new Set(all.filter(({ id }) => planned.has(id)).map(({ parent_id }) => parent_id));
  const open = (one: Category) =>
    revision.state === "draft" &&
    mayPrepare(currentSpace()) &&
    !one.closed &&
    !one.uncategorized &&
    !planned.has(one.parent_id ?? "") &&
    !parents.has(one.id);
  return all
    .filter((one) => planned.has(one.id) || open(one))
    .map(({ id }) => id)
    .toSorted((a, b) =>
      categoryName(names, a).localeCompare(categoryName(names, b), document.documentElement.lang),
    );
}

function row(
  head: HTMLElement,
  year: BudgetYear | undefined,
  format: (amount: string) => string,
): HTMLElement {
  const entry = document.createElement("tr");
  const title = document.createElement("th");
  title.scope = "row";
  title.append(head);
  entry.append(title);
  for (const [index, amount] of [year?.total, ...(year?.amounts ?? Array(12).fill(undefined))].entries()) {
    const cell = text("td", amount === undefined ? "–" : format(amount));
    cell.dataset["column"] = String(index);
    entry.append(cell);
  }
  return entry;
}

function showPlan(revision: BudgetRevision, names: Names): void {
  const format = formatter(revision);
  const editable = revision.state === "draft" && mayPrepare(currentSpace());
  const header = document.createElement("thead");
  const titles = document.createElement("tr");
  titles.append(translated("th", "field.category"), translated("th", "budget.year"));
  const months = monthsFrom(revision.first_month);
  titles.append(...months.map((one) => text("th", shortMonth(`${one}-01`))));
  for (const [index, cell] of [...titles.children].entries()) {
    (cell as HTMLTableCellElement).scope = "col";
    if (index > 0) (cell as HTMLElement).dataset["column"] = String(index - 1);
  }
  header.append(titles);
  const groups: [string, string[], BudgetYear | undefined][] = [
    ["category.expense", keysOf(revision, names, "expense"), revision.totals.expenses],
    ["category.income", keysOf(revision, names, "income"), revision.totals.income],
    [
      "budget.movements",
      movements.filter((one) => editable || revision.lines.some(({ movement }) => movement === one)),
      undefined,
    ],
  ];
  const bodies = groups
    .filter(([, keys]) => keys.length > 0)
    .map(([title, keys, total]) => {
      const body = document.createElement("tbody");
      const heading = document.createElement("tr");
      heading.className = "group";
      const cell = translated("th", title) as HTMLTableCellElement;
      cell.scope = "rowgroup";
      cell.colSpan = 14;
      heading.append(cell);
      body.append(heading);
      for (const key of keys) {
        const line = revision.lines.find((one) => keyOf(one) === key);
        let name = lineName(names, key);
        if (editable) {
          const link = document.createElement("a");
          link.href = `#/budget-line/${revision.id}.${key}`;
          link.append(name);
          name = link;
        }
        body.append(row(name, line, format));
      }
      if (total) {
        const sum = row(translated("span", "field.total"), total, format);
        sum.className = "total";
        body.append(sum);
      }
      return body;
    });
  table.replaceChildren(header, ...bodies);
}

function showSums(revision: BudgetRevision): void {
  const at = Number(period.value);
  const { income, expenses, sent, received, left } = revision.totals;
  const sums = document.createElement("dl");
  sums.className = "sums";
  for (const [key, year] of [
    ["budget.left", left],
    ["category.income", income],
    ["category.expense", expenses],
    ["month.received", received],
    ["month.sent", sent],
  ] as const) {
    if ((key === "month.sent" || key === "month.received") && isZero(year.total)) continue;
    const pair = document.createElement("div");
    if (key === "budget.left") pair.className = "net";
    const amount = at === 0 ? year.total : (year.amounts[at - 1] ?? "0");
    pair.append(translated("dt", key), text("dd", money(amount, revision.currency)));
    sums.append(pair);
  }
  find<HTMLElement>("#budget-sums").replaceChildren(sums);
}

/** A phone shows one column, a wide screen all of them. */
function choosePeriod(): void {
  for (const cell of table.querySelectorAll<HTMLElement>("[data-column]"))
    cell.classList.toggle("other", cell.dataset["column"] !== period.value);
  if (shown) showSums(shown);
  render();
}
period.addEventListener("change", choosePeriod);

function fillPeriods(first: string): void {
  const before = period.value || "0";
  const year = translated("option", "budget.whole_year") as HTMLOptionElement;
  year.value = "0";
  period.replaceChildren(year, ...monthsFrom(first).map((one, i) => new Option(month(one), String(i + 1))));
  period.value = before;
}

/** Says what a draft changes in the adopted budget. */
function showChanges(draft: BudgetRevision, adopted: BudgetRevision, names: Names): void {
  const places = decimals(draft.currency);
  const changes: HTMLElement[] = [];
  const compare = (name: HTMLElement, before?: BudgetYear, after?: BudgetYear) => {
    if (before?.amounts.join() === after?.amounts.join()) return;
    const entry = document.createElement("li");
    const [old, now] = [before?.total ?? "0", after?.total ?? "0"];
    const by = difference(now, old, places);
    const about =
      before && after && isZero(by)
        ? translated("span", "budget.other_months")
        : phrase("span", before ? (after ? "budget.changed" : "budget.removed") : "budget.added", {
            old: money(old, draft.currency),
            now: money(now, draft.currency),
            by: (by.startsWith("-") ? "" : "+") + formatDecimal(by, locale()),
          });
    about.className = "hint";
    entry.append(name, about);
    changes.push(entry);
  };
  const keys = new Set([...adopted.lines, ...draft.lines].map(keyOf));
  const find_ = (revision: BudgetRevision, key: string) => revision.lines.find((line) => keyOf(line) === key);
  for (const key of keys) compare(lineName(names, key), find_(adopted, key), find_(draft, key));
  if (changes.length > 0)
    compare(translated("strong", "budget.left"), adopted.totals.left, draft.totals.left);
  find<HTMLElement>("#budget-changes ul").replaceChildren(...changes);
  find<HTMLElement>("#no-changes").hidden = changes.length > 0;
  find<HTMLElement>("#budget-changes").hidden = false;
}

/** Keeps the reasons visible, also after the budget is adopted. */
function showOrigin(revision: BudgetRevision, names: Names): void {
  const { proposal } = revision;
  const origin = find<HTMLDetailsElement>("#budget-origin");
  origin.hidden = !proposal;
  origin.open = false;
  const place = find<HTMLElement>("#budget-origin div");
  place.replaceChildren();
  if (!proposal) return;
  place.append(
    phrase("p", "proposal.calculated", { date: day(proposal.settings.today) }),
    ...explainBasis(proposal),
  );
  const left = proposal.one_offs.filter((one) => one.left_out);
  if (left.length > 0)
    place.append(
      phrase("p", "proposal.left_out_list", {
        names: left
          .map(
            (one) =>
              `${one.counterparty || categoryName(names, one.category_id)} (${day(one.date)}, ${money(one.amount, proposal.currency)})`,
          )
          .join(", "),
      }),
    );
  const list = text("ul", "", "list rows sided");
  for (const line of proposal.lines) {
    const entry = document.createElement("li");
    const total = money(lineTotal(line, proposal.currency), proposal.currency);
    const reasons = explainLine(proposal, line);
    reasons.classList.add("hint");
    entry.append(lineName(names, keyOf(line)), text("span", total, "amount"), reasons);
    list.append(entry);
  }
  place.append(list);
  const gaps = explainGaps(proposal, names, (id) => categoryName(names, id));
  if (gaps.length > 0) {
    const missing = document.createElement("ul");
    missing.append(...gaps);
    place.append(translated("h3", "proposal.gaps"), missing);
  }
}

onPage("budget", async (id) => {
  for (const selector of ["#budget-body", "#budget-changes"]) find<HTMLElement>(selector).hidden = true;
  for (const selector of ["#budget-sums", "#budget-about"]) find<HTMLElement>(selector).replaceChildren();
  setText("#budget-title", "");
  table.replaceChildren();
  shown = undefined;
  const names = await loadNames();
  const revision = await load((space) => api.budget(space, id));
  const all = await load(api.budgets);
  if (!names || !revision || !all) return;
  shown = revision;
  operation = crypto.randomUUID();
  const draft = revision.state === "draft";
  setText("#budget-title", periodName(revision.first_month));
  find<HTMLElement>("#budget-about").append(describeRevision(revision));
  fillPeriods(revision.first_month);
  showPlan(revision, names);
  allowChanges();
  const other = all.find((one) => one.first_month === revision.first_month);
  const started = other?.revisions.find(({ state }) => state === "draft");
  find<HTMLElement>("#draft-actions").hidden = !draft || !mayPrepare(currentSpace());
  find<HTMLElement>("#adopt").hidden = !mayPost(currentSpace()) || revision.lines.length === 0;
  for (const button of [confirmAdopt, confirmDiscard]) button.hidden = true;
  find<HTMLElement>("#draft-hint").hidden = !draft || !mayPrepare(currentSpace());
  find<HTMLElement>("#revise").hidden = draft || Boolean(started) || !mayPrepare(currentSpace());
  const months = monthsFrom(revision.first_month);
  const now = today().slice(0, 7);
  const compare = find<HTMLAnchorElement>("#to-comparison");
  compare.hidden = revision.state !== "adopted";
  compare.href = `#/comparison/${months.includes(now) ? now : now < (months[0] ?? "") ? months[0] : months[11]}`;
  const link = find<HTMLAnchorElement>("#to-draft");
  link.hidden = draft || !started;
  link.href = `#/budget/${started?.id ?? ""}`;
  showOrigin(revision, names);
  choosePeriod();
  find<HTMLElement>("#budget-body").hidden = false;
  const adopted = draft ? adoptedOf(all, revision.first_month) : undefined;
  if (!adopted) return;
  const before = await load((space) => api.budget(space, adopted.id));
  if (before) showChanges(revision, before, names);
  render();
});

onClick("#revise", async () => {
  if (!shown) return;
  const started = await api.startBudget(spaceId(), operation, shown.first_month, shown.id);
  await go(`budget/${started.id}`);
});

function ask(button: HTMLButtonElement): () => Promise<void> {
  return async () => {
    for (const one of [confirmAdopt, confirmDiscard]) one.hidden = one !== button;
    button.disabled = false;
    button.focus();
  };
}

onClick("#adopt", ask(confirmAdopt));
onClick("#confirm-adopt", async () => {
  const draft = shown;
  if (!draft) return;
  await change(
    () => api.adoptBudget(spaceId(), draft, operation),
    () => go(`budget/${draft.id}`),
  );
  await go(`budget/${draft.id}`);
  showSaved("budget.adopted");
});

onClick("#discard-budget", ask(confirmDiscard));
onClick("#confirm-discard-budget", async () => {
  const draft = shown;
  if (!draft) return;
  await change(
    () => api.discardBudget(spaceId(), draft),
    () => go(`budget/${draft.id}`),
  );
  await go("budgets");
  showSaved("budget.discarded");
});

// The amounts of one line

const monthFields = find<HTMLElement>("#line-months");
const dueFields = find<HTMLElement>("#line-due");
const methods = ["same", "year", "months"] as const;
type Method = (typeof methods)[number];

const inputs = (place: HTMLElement) => [...place.querySelectorAll("input")];
const method = () => value(lineForm, "method") as Method;

/** Reads the twelve amounts as the chosen method gives them. */
function readAmounts(currency: string): string[] {
  const places = decimals(currency);
  const read = (entered: string) => {
    const amount = entered.trim() ? parseAmount(entered, places) : "0";
    if (amount === undefined) throw new ApiError("amount_unclear");
    if (amount.startsWith("-")) throw new ApiError("budget_lines_invalid");
    return addAmounts([amount], places);
  };
  switch (method()) {
    case "same":
      return Array<string>(12).fill(read(value(lineForm, "same")));
    case "year": {
      const due = inputs(dueFields).map((one) => one.checked);
      if (!due.includes(true)) throw new ApiError("budget_no_month");
      return spread(read(value(lineForm, "year")), places, due);
    }
    default:
      return inputs(monthFields).map((one) => read(one.value));
  }
}

/** Writes the amounts into the fields of every method. */
function fillAmounts(amounts: readonly string[], currency: string): void {
  const total = addAmounts(amounts, decimals(currency));
  const plain = (amount: string) => (isZero(amount) ? "" : amount);
  const equal = amounts.every((one) => one === amounts[0]);
  field<HTMLInputElement>(lineForm, "same").value = equal ? plain(amounts[0] ?? "") : "";
  field<HTMLInputElement>(lineForm, "year").value = plain(total);
  for (const [i, one] of inputs(dueFields).entries())
    one.checked = isZero(total) || !isZero(amounts[i] ?? "0");
  for (const [i, one] of inputs(monthFields).entries()) one.value = plain(amounts[i] ?? "0");
}

function showMethod(): void {
  for (const one of methods) {
    const group = find<HTMLFieldSetElement>(`#method-${one}`);
    group.hidden = group.disabled = one !== method();
  }
  showTotal();
}

/** Shows what the entered amounts mean, or nothing while they are unclear. */
function showTotal(): void {
  const about = find<HTMLElement>("#line-total");
  about.replaceChildren();
  if (!editing) return;
  const { currency } = editing.revision;
  try {
    const amounts = readAmounts(currency);
    const due = amounts.filter((one) => !isZero(one));
    about.append(
      phrase("span", "budget.line_total", {
        amount: money(addAmounts(amounts, decimals(currency)), currency),
      }),
    );
    if (method() === "year" && due.length > 0)
      about.append(
        " ",
        phrase("span", "budget.line_spread", {
          amount: money(due.at(-1) ?? "", currency),
          count: due.length,
        }),
      );
    if (method() === "year" && due[0] !== due.at(-1))
      about.append(" ", translated("span", "budget.line_rest"));
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
  }
  showLineSums();
  render();
}

/** The sums of the draft with the amounts entered so far. */
function showLineSums(): void {
  const about = find<HTMLElement>("#line-sums");
  about.replaceChildren();
  if (!editing) return;
  const { revision, key, type } = editing;
  const { currency, totals } = revision;
  const places = decimals(currency);
  let more = "0";
  try {
    const before = revision.lines.find((one) => keyOf(one) === key)?.total ?? "0";
    more = difference(addAmounts(readAmounts(currency), places), before, places);
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
  }
  const comesIn = type === "income" || type === "received";
  const sum = (amount: string, change: string) => money(addAmounts([amount, change], places), currency);
  about.append(
    phrase("span", "budget.line_sums", {
      income: sum(totals.income.total, type === "income" ? more : "0"),
      expenses: sum(totals.expenses.total, type === "expense" ? more : "0"),
      left: sum(totals.left.total, comesIn ? more : negate(more)),
    }),
  );
}

let lastMethod: Method = "same";
lineForm.addEventListener("change", ({ target }) => {
  if ((target as HTMLInputElement).name !== "method" || !editing) return;
  // The amounts entered so far continue in the fields of the other method.
  const chosen = method();
  const { currency } = editing.revision;
  try {
    field<RadioNodeList & HTMLElement>(lineForm, "method").value = lastMethod;
    const before = readAmounts(currency);
    fillAmounts(before, currency);
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
  } finally {
    field<RadioNodeList & HTMLElement>(lineForm, "method").value = chosen;
  }
  lastMethod = chosen;
  showMethod();
});
lineForm.addEventListener("input", showTotal);

/** The ID is that of the revision and the line, with a point between them. */
onPage("budget-line", async (id) => {
  lineForm.hidden = true;
  find<HTMLElement>("#line-origin").hidden = true;
  editing = undefined;
  const [revisionId = "", key = ""] = id.split(".");
  const names = await loadNames();
  const revision = await load((space) => api.budget(space, revisionId));
  if (!names || !revision) return;
  const known = movements.some((one) => one === key) || names.categories.has(key);
  if (!known || revision.state !== "draft" || !mayPrepare(currentSpace())) {
    await go(`budget/${revision.id}`);
    return;
  }
  editing = { revision, key, type: names.categories.get(key)?.type ?? key };
  find<HTMLElement>("#line-title").replaceChildren(lineName(names, key));
  setText("#line-period", periodName(revision.first_month));
  find<HTMLAnchorElement>("#back-to-budget").href = `#/budget/${revision.id}`;
  for (const code of lineForm.querySelectorAll(".code")) code.textContent = `(${revision.currency})`;
  const months = monthsFrom(revision.first_month);
  const labelled = (one: string, type: "checkbox" | "text") => {
    const label = document.createElement("label");
    const input = document.createElement("input");
    input.type = type;
    input.name = `${type === "text" ? "month" : "due"}_${one.slice(5)}`;
    if (type === "text") {
      input.inputMode = "decimal";
      input.autocomplete = "off";
      label.append(text("span", month(one)), input);
    } else {
      label.className = "check";
      label.append(input, text("span", month(one)));
    }
    return label;
  };
  monthFields.replaceChildren(...months.map((one) => labelled(one, "text")));
  dueFields.replaceChildren(...months.map((one) => labelled(one, "checkbox")));
  const line = revision.lines.find((one) => keyOf(one) === key);
  const amounts = line?.amounts ?? Array<string>(12).fill("0");
  fillAmounts(amounts, revision.currency);
  if (line && isZero(line.total)) field<HTMLInputElement>(lineForm, "same").value = "0";
  lastMethod = amounts.every((one) => one === amounts[0]) ? "same" : "months";
  field<RadioNodeList & HTMLElement>(lineForm, "method").value = lastMethod;
  const parts = [...names.categories.values()].filter(({ parent_id }) => parent_id === key);
  find<HTMLElement>("#line-covers").hidden = parts.length === 0;
  find<HTMLElement>("#remove-line").hidden = !line;
  const { proposal } = revision;
  const proposed = proposal?.lines.find((one) => keyOf(one) === key);
  find<HTMLElement>("#line-origin").hidden = !proposed;
  const origin = find<HTMLElement>("#line-origin div");
  origin.replaceChildren();
  if (proposal && proposed) {
    origin.append(explainLine(proposal, proposed));
    if (proposed.amounts.join() !== line?.amounts.join())
      origin.append(
        phrase("p", "proposal.line_changed", {
          amount: money(lineTotal(proposed, proposal.currency), proposal.currency),
        }),
      );
  }
  showMethod();
  render();
  lineForm.hidden = false;
});

async function saveLines(revision: BudgetRevision, lines: BudgetLine[]): Promise<void> {
  const only = lines.map(({ category_id, movement, amounts }) => ({
    ...(category_id && { category_id }),
    ...(movement && { movement }),
    amounts,
  }));
  await change(
    () => api.saveBudget(spaceId(), revision, only),
    () => go(location.hash.slice(2)),
  );
  await go(`budget/${revision.id}`);
  showSaved("settings.saved");
}

onSubmit(lineForm, async () => {
  if (!editing) return;
  const { revision, key } = editing;
  const others = revision.lines.filter((one) => keyOf(one) !== key);
  const amounts = readAmounts(revision.currency);
  const movement = movements.find((one) => one === key);
  await saveLines(revision, [...others, movement ? { movement, amounts } : { category_id: key, amounts }]);
});

onClick("#remove-line", async () => {
  if (!editing) return;
  const { revision, key } = editing;
  await saveLines(
    revision,
    revision.lines.filter((one) => keyOf(one) !== key),
  );
});

onForget(() => {
  shown = undefined;
  editing = undefined;
  lineForm.reset();
  startForm.reset();
  table.replaceChildren();
  for (const selector of [
    "#budgets",
    "#budget-sums",
    "#budget-about",
    "#budget-changes ul",
    "#line-title",
    "#line-total",
    "#line-sums",
    "#line-months",
    "#line-due",
    "#line-origin div",
    "#budget-origin div",
  ])
    find<HTMLElement>(selector).replaceChildren();
  for (const name of ["first_month", "copy_of"]) field(startForm, name).replaceChildren();
  for (const selector of ["#budget-title", "#line-period"]) setText(selector, "");
});
