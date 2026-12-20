// Proposes a budget from what happened. The person chooses what counts; every
// choice calculates it again. Nothing is stored until the draft is made.

import { addAmounts, decimals, negate } from "./amount.ts";
import { ApiError, api, type BudgetAbout, type BudgetProposal, type ProposalSettings } from "./api.ts";
import { lineName, periodName } from "./budget.ts";
import {
  allowChanges,
  change,
  day,
  field,
  load,
  money,
  month,
  phrase,
  spaceId,
  text,
  today,
  translated,
} from "./content.ts";
import { accountName, categoryName, loadNames, type Names } from "./names.ts";
import { attempt, find, onClick, onSubmit, render, showSaved, value } from "./page.ts";
import { go, onPage, visit } from "./pages.ts";
import { periods, suggestPeriod } from "./plan.ts";
import { explainBasis, explainGaps, explainLine, isZero, lineTotal } from "./reasons.ts";
import { currentSpace, onForget } from "./spaces.ts";

const form = find<HTMLFormElement>("#proposal-form");
const result = find<HTMLElement>("#proposal-result");
const confirm = find<HTMLElement>("#confirm-replace");
const area = (name: string) => find<HTMLElement>(`#proposal-${name}`);
const areas = ["accounts", "months", "basis", "one-offs", "sums", "lines", "gaps"];

let names: Names | undefined;
let settings: ProposalSettings | undefined;
let shown: (BudgetProposal & { fingerprint: string }) | undefined;
let operation = "";
/** The draft that a person agreed to replace. */
let replaces: BudgetAbout | undefined;
let asked = 0;

/** Calculates with other settings. Only the newest answer counts. */
async function calculate(next: ProposalSettings): Promise<void> {
  const mine = ++asked;
  form.ariaBusy = "true";
  try {
    const proposal = await load((space) => api.propose(space, next));
    if (!proposal || mine !== asked) return;
    settings = next;
    shown = proposal;
    operation = crypto.randomUUID();
    show();
  } finally {
    if (mine === asked) form.ariaBusy = null;
  }
}

/** Calculates with one other choice, or shows the choices as before. */
function choose(other: (before: ProposalSettings) => Partial<ProposalSettings>): void {
  const before = settings;
  if (!before) return;
  void attempt(async () => {
    try {
      await calculate({ ...before, ...other(before) });
    } catch (error) {
      show();
      throw error;
    }
  });
}

function toggle(
  id: string,
  label: HTMLElement,
  checked: boolean,
  other: (on: boolean) => Partial<ProposalSettings>,
): HTMLLabelElement {
  const element = document.createElement("label");
  element.className = "check";
  const input = document.createElement("input");
  input.type = "checkbox";
  input.id = id;
  input.checked = checked;
  input.addEventListener("change", () => choose(() => other(input.checked)));
  element.append(input, label);
  return element;
}

/** Adds or removes one choice. */
const changed = (all: readonly string[], one: string, on: boolean): string[] =>
  on ? [...all, one] : all.filter((other) => other !== one);

/** The server fills in empty lists, so one has to stay. */
function atLeastOne(all: string[]): string[] {
  if (all.length === 0) throw new ApiError("proposal_nothing_chosen");
  return all;
}

function showAccounts(names: Names, proposal: BudgetProposal): void {
  area("accounts").replaceChildren(
    ...proposal.accounts.map(({ id, used }) =>
      toggle(`use-${id}`, text("span", accountName(names, id)), used, (on) => ({
        accounts: atLeastOne(changed(proposal.settings.accounts, id, on)),
        months: [], // others can be complete now
      })),
    ),
  );
}

function showMonths(names: Names, proposal: BudgetProposal): void {
  const known = proposal.months.slice(
    Math.max(
      proposal.months.findIndex(({ recorded }) => recorded),
      0,
    ),
  );
  const summary = phrase("summary", "proposal.months", {
    complete: known.filter(({ complete }) => complete).length,
    count: known.length,
  });
  const list = text("ul", "", "list checks");
  for (const one of known) {
    const entry = document.createElement("li");
    const label = text("span", month(one.month));
    if (one.recorded)
      entry.append(
        toggle(`use-${one.month}`, label, one.used, (on) => ({
          span: proposal.settings.span,
          months: atLeastOne(changed(proposal.settings.months, one.month, on)),
        })),
      );
    else entry.append(label);
    if (!one.complete) {
      const accounts = one.missing.map((id) => accountName(names, id)).join(", ");
      const hint = phrase("span", one.recorded ? "proposal.incomplete" : "proposal.empty", { accounts });
      hint.className = "hint";
      entry.append(" ", hint);
    }
    list.append(entry);
  }
  const before = area("months").querySelector("details");
  const details = document.createElement("details");
  details.open = before?.open ?? false;
  details.append(summary, translated("p", "proposal.months_hint"), list);
  area("months").replaceChildren(details);
}

function showOneOffs(names: Names, proposal: BudgetProposal): void {
  area("one-offs-area").hidden = proposal.one_offs.length === 0;
  area("one-offs").replaceChildren(
    ...proposal.one_offs.map((one) => {
      const entry = document.createElement("li");
      const link = document.createElement("a");
      link.href = `#/transaction/${one.transaction_id}`;
      link.textContent = one.counterparty || categoryName(names, one.category_id);
      const about = [day(one.date), one.counterparty && categoryName(names, one.category_id)];
      const label = translated("span", "proposal.leave_out");
      const choice = toggle(
        `leave-${one.transaction_id}.${one.category_id}`,
        label,
        one.left_out,
        (leave) => ({
          left_out: changed(proposal.settings.left_out, one.transaction_id, leave),
        }),
      );
      // Several have the same label.
      link.id = `one-off-${one.transaction_id}.${one.category_id}`;
      choice.querySelector("input")?.setAttribute("aria-describedby", link.id);
      entry.append(
        link,
        text("span", money(one.amount, proposal.currency), "amount"),
        text("span", about.filter(Boolean).join(" · "), "hint"),
        choice,
      );
      return entry;
    }),
  );
}

function showSums(names: Names, proposal: BudgetProposal): void {
  const places = decimals(proposal.currency);
  const sum = (wanted: "income" | "expense" | "sent" | "received") =>
    addAmounts(
      proposal.lines
        .filter((line) => (line.movement ?? names.categories.get(line.category_id ?? "")?.type) === wanted)
        .map((line) => lineTotal(line, proposal.currency)),
      places,
    );
  const [income, expenses, sent, received] = [sum("income"), sum("expense"), sum("sent"), sum("received")];
  const list = document.createElement("dl");
  list.className = "sums";
  for (const [key, amount] of [
    ["budget.left", addAmounts([income, received, negate(expenses), negate(sent)], places)],
    ["category.income", income],
    ["category.expense", expenses],
    ["month.received", received],
    ["month.sent", sent],
  ] as const) {
    if (key.startsWith("month.") && isZero(amount)) continue;
    const pair = document.createElement("div");
    if (key === "budget.left") pair.className = "net";
    pair.append(translated("dt", key), text("dd", money(amount, proposal.currency)));
    list.append(pair);
  }
  area("sums").replaceChildren(list);
}

function showLines(names: Names, proposal: BudgetProposal): void {
  const open = new Set(
    [...area("lines").querySelectorAll<HTMLElement>("li:has(> details[open])")].map(
      (entry) => entry.dataset["line"],
    ),
  );
  const group = (key: string) => {
    const movement = key === "sent" || key === "received";
    return movement ? 2 : names.categories.get(key)?.type === "income" ? 1 : 0;
  };
  const lines = proposal.lines
    .map((line) => ({ line, key: line.category_id ?? line.movement ?? "" }))
    .toSorted((a, b) => group(a.key) - group(b.key));
  area("lines").replaceChildren(
    ...lines.map(({ line, key }) => {
      const entry = document.createElement("li");
      entry.dataset["line"] = key;
      const total = money(lineTotal(line, proposal.currency), proposal.currency);
      const arrives = group(key) === 1 || key === "received";
      const [least, most] = [Math.min, Math.max].map((pick) => pick(...line.amounts.map(Number)));
      const at = (wanted?: number) =>
        money(line.amounts.find((amount) => Number(amount) === wanted) ?? "0", proposal.currency);
      const hint =
        least === most
          ? phrase("span", "proposal.each_month", { amount: at(least) })
          : phrase("span", "proposal.by_month", { least: at(least), most: at(most) });
      hint.className = "hint";
      const details = document.createElement("details");
      details.open = open.has(key);
      details.append(translated("summary", "proposal.why"), explainLine(proposal, line));
      if (line.season)
        details.append(
          toggle(`season-${key}`, translated("span", "proposal.use_season"), line.seasonal, (on) => ({
            season: changed(proposal.settings.season, key, on),
          })),
        );
      entry.append(
        lineName(names, key),
        text("span", arrives ? `+${total}` : total, arrives ? "amount arriving" : "amount"),
        hint,
        details,
      );
      return entry;
    }),
  );
}

function show(): void {
  const proposal = shown;
  if (!proposal || !names) return;
  const known = names;
  const focused = document.activeElement?.id;
  field(form, "first_month").value = proposal.settings.first_month;
  field(form, "span").value = String(proposal.settings.span);
  showAccounts(known, proposal);
  showMonths(known, proposal);
  area("basis").replaceChildren(
    ...(proposal.accounts.length === 0 ? [translated("p", "proposal.no_payments")] : explainBasis(proposal)),
  );
  showOneOffs(known, proposal);
  area("undecided").hidden = proposal.undecided_recurring === 0 || proposal.lines.length === 0;
  find<HTMLElement>("#undecided-count").replaceChildren(
    phrase("span", "proposal.undecided", { count: proposal.undecided_recurring }),
  );
  showSums(known, proposal);
  showLines(known, proposal);
  area("gaps").replaceChildren(...explainGaps(proposal, known, (id) => categoryName(known, id)));
  area("gaps-area").hidden = area("gaps").childElementCount === 0;
  result.hidden = proposal.lines.length === 0;
  area("settings").hidden = proposal.accounts.length === 0;
  hideQuestion();
  allowChanges();
  render();
  if (focused) document.getElementById(focused)?.focus();
}

function hideQuestion(): void {
  confirm.hidden = true;
  replaces = undefined;
}

onPage("proposal", async () => {
  form.hidden = result.hidden = area("gaps-area").hidden = true;
  shown = settings = undefined;
  hideQuestion();
  const space = currentSpace();
  const loaded = await loadNames();
  const all = await load(api.budgets);
  if (!loaded || !all || !space) return;
  names = loaded;
  const taken = all.map(({ first_month }) => first_month);
  const free = periods(today(), space.fiscal_year_start_month, taken);
  const first = field(form, "first_month");
  first.replaceChildren(...free.map((one) => new Option(periodName(one), one)));
  // Also a year that has a draft already: a better proposal can replace it.
  first.value = suggestPeriod(today(), space.fiscal_year_start_month, free);
  await calculate({
    today: today(),
    first_month: first.value,
    accounts: [],
    span: 0,
    months: [],
    left_out: [],
    season: [],
  });
  form.hidden = !shown;
});

form.addEventListener("change", ({ target }) => {
  const { name } = target as HTMLSelectElement;
  if (name === "span") choose(() => ({ span: Number(value(form, "span")), months: [] }));
  if (name === "first_month") choose(() => ({ first_month: value(form, "first_month") }));
});

async function start(): Promise<void> {
  const [chosen, proposal, id] = [settings, shown, operation];
  if (!chosen || !proposal) return;
  try {
    const draft = await change(
      () => api.startProposed(spaceId(), id, chosen, proposal.fingerprint, replaces),
      async () => hideQuestion(),
    );
    await go(`budget/${draft.id}`);
    showSaved("proposal.started");
  } catch (error) {
    if (error instanceof ApiError && error.code === "budget_proposal_changed") await calculate(chosen);
    throw error;
  }
}

onSubmit(find<HTMLFormElement>("#start-proposed"), async () => {
  const chosen = settings;
  const here = visit();
  const all = await load(api.budgets);
  if (!chosen || !all || here !== visit()) return;
  const same = all.find(({ first_month }) => first_month === chosen.first_month);
  const draft = same?.revisions.find(({ state }) => state === "draft");
  if (!draft) {
    replaces = undefined;
    await start();
    return;
  }
  // What somebody changed by hand must not disappear without asking.
  replaces = draft;
  find<HTMLElement>("#replace-question").replaceChildren(
    phrase("span", "proposal.replace", { period: periodName(chosen.first_month) }),
  );
  confirm.hidden = false;
  render();
  const button = find<HTMLButtonElement>("#replace-draft");
  button.disabled = false;
  button.focus();
});
onClick("#replace-draft", start);

onForget(() => {
  names = undefined;
  settings = undefined;
  shown = undefined;
  hideQuestion();
  form.reset();
  field(form, "first_month").replaceChildren();
  for (const name of areas) area(name).replaceChildren();
  for (const selector of ["#undecided-count", "#replace-question"])
    find<HTMLElement>(selector).replaceChildren();
});
