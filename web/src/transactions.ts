// Pages to record, show, correct and delete transactions, and the monthly summary.

import { addAmounts, decimals, negate, parseAmount } from "./amount.ts";
import {
  type Account,
  ApiError,
  api,
  type Candidate,
  type Category,
  type MonthTotals,
  type Transaction,
  type TransactionHistory,
  type TransactionKind,
} from "./api.ts";
import { describeCurrencies } from "./choices.ts";
import {
  allowChanges,
  change,
  day,
  field,
  item,
  load,
  moment,
  money,
  month,
  setText,
  spaceId,
  today,
  translated,
} from "./content.ts";
import { attempt, find, onClick, onSubmit, render, run, showSaved, value } from "./page.ts";
import { go, onPage, visit } from "./pages.ts";
import { describeUse } from "./rates.ts";
import { onForget, openInSpace, otherSpaces, spaceName } from "./spaces.ts";

const form = find<HTMLFormElement>("#transaction-form");

export function describeTransactions(language: string, currencies: readonly string[]): void {
  describeCurrencies(field(form, "original_currency"), language, currencies);
}

const parts = find<HTMLElement>("#parts");
const partTemplate = find<HTMLTemplateElement>("#part");
const list = find<HTMLElement>("#transactions");
const more = find<HTMLButtonElement>("#more-transactions");
const deletedArea = find<HTMLDetailsElement>("#deleted");
const deletedList = find<HTMLElement>("#deleted-transactions");

/** What transactions refer to, by ID. */
interface Names {
  accounts: Map<string, Account>;
  categories: Map<string, Category>;
}

function loadNames(): Promise<Names | undefined> {
  return load(async (space) => {
    const [accounts, categories] = await Promise.all([api.accounts(space), api.categories(space)]);
    const byId = <T extends { id: string }>(all: T[]) => new Map(all.map((one) => [one.id, one]));
    return { accounts: byId(accounts), categories: byId(categories) };
  });
}

function categoryName(names: Names, id: string): string {
  const one = names.categories.get(id);
  const parent = one?.parent_id ? `${categoryName(names, one.parent_id)} › ` : "";
  return parent + (one?.name ?? "");
}

const accountName = (names: Names, id: string) => names.accounts.get(id)?.name ?? "";

function text(tag: string, content: string, className = ""): HTMLElement {
  const element = document.createElement(tag);
  element.textContent = content;
  if (className) element.className = className;
  return element;
}

// Lists of an account

let shownAccount = "";
let next = "";

/** A title for the list: the categories, or where a transfer goes. */
function title(names: Names, one: Transaction, accountId: string): (Node | string)[] {
  if (one.kind === "transfer" || one.kind === "exchange") {
    const outgoing = one.account_id === accountId;
    const other = outgoing ? (one.to_account_id ?? "") : one.account_id;
    return [
      translated("span", outgoing ? "transaction.to" : "transaction.from"),
      ` ${accountName(names, other)}`,
    ];
  }
  const categories = one.parts.map((part) => categoryName(names, part.category_id)).join(", ");
  if (one.kind === "refund") return [translated("span", "transaction.refund"), `: ${categories}`];
  return categories ? [categories] : [translated("span", `transaction.${one.kind}`)];
}

async function addTransactions(target: HTMLElement, deleted: boolean): Promise<void> {
  const account = shownAccount;
  const after = deleted ? "" : next;
  const names = await loadNames();
  const page = await load((space) => api.transactions(space, account, after, deleted));
  if (!names || !page || account !== shownAccount) return;
  if (!after) target.replaceChildren();
  for (const one of page.transactions) {
    const entry = item(`transaction/${one.id}`, "");
    entry.querySelector("a")?.append(...title(names, one, account));
    const about = text("span", day(one.date), "hint");
    if (one.corrected) about.append(" · ", translated("span", "transaction.corrected"));
    if (one.link && one.link !== "linked")
      about.append(" · ", translated("span", `movement.mark_${one.link}`));
    entry.append(text("span", money(one.change, one.currency), "amount"), about);
    if (one.balance !== undefined) {
      const balance = document.createElement("span");
      balance.className = "amount hint";
      balance.append(translated("span", "transaction.balance"), ` ${money(one.balance, one.currency)}`);
      entry.append(balance);
    }
    target.append(entry);
  }
  if (!deleted) {
    next = page.next ?? "";
    more.hidden = !next;
    find<HTMLElement>("#no-transactions").hidden = target.childElementCount > 0;
    const hasOpening = page.transactions.some(({ kind }) => kind === "opening");
    find<HTMLElement>("#add-opening").hidden = hasOpening || Boolean(next);
  }
  render();
}

/** Shows the transactions on the page of an account. */
export async function showTransactions(accountId: string): Promise<void> {
  shownAccount = accountId;
  next = "";
  deletedArea.open = false;
  list.replaceChildren();
  deletedList.replaceChildren();
  find<HTMLAnchorElement>("#account-record").href = `#/entry/new-${accountId}`;
  find<HTMLAnchorElement>("#add-opening a").href = `#/entry/opening-${accountId}`;
  await addTransactions(list, false);
}

onClick("#more-transactions", () => addTransactions(list, false));
deletedArea.addEventListener("toggle", () => {
  if (deletedArea.open) void attempt(() => addTransactions(deletedList, true));
});

// The form

let names: Names = { accounts: new Map(), categories: new Map() };
let kind: TransactionKind = "expense";
let editing: TransactionHistory | undefined;
let refunded: Transaction | undefined;
// Stays the same until the command succeeded, so that a retry is recognized.
let operation = "";

const input = (name: string) => field<HTMLInputElement>(form, name);

function usedAccounts(): (string | undefined)[] {
  return [editing?.account_id, editing?.to_account_id];
}

function fillAccounts(name: string, fits: (account: Account) => boolean): void {
  const select = field(form, name);
  const selected = select.value;
  const options = [...names.accounts.values()].filter(
    (one) => (!one.closed || usedAccounts().includes(one.id)) && fits(one),
  );
  select.replaceChildren(new Option("", ""), ...options.map((one) => new Option(one.name, one.id)));
  select.value = options.some(({ id }) => id === selected) ? selected : "";
}

function fillCategories(select: HTMLSelectElement): void {
  const selected = select.value;
  const type = kind === "income" ? "income" : "expense";
  const used = (refunded ?? editing)?.parts.map((part) => part.category_id) ?? [];
  const options = [...names.categories.values()]
    .filter(
      (one) => one.type === type && (refunded ? used.includes(one.id) : !one.closed || used.includes(one.id)),
    )
    .map((one) => new Option(categoryName(names, one.id), one.id))
    .toSorted((a, b) => a.text.localeCompare(b.text, document.documentElement.lang));
  select.replaceChildren(new Option("", ""), ...options);
  select.value = options.some((option) => option.value === selected) ? selected : "";
}

const rows = () => [...parts.querySelectorAll<HTMLElement>(".part")];

function addPart(category = "", amount = ""): void {
  const row = partTemplate.content.cloneNode(true) as DocumentFragment;
  const select = row.querySelector("select");
  const amountField = row.querySelector("input");
  if (select && amountField) {
    fillCategories(select);
    select.value = category;
    amountField.value = amount;
  }
  row.querySelector("button")?.addEventListener("click", (event) => {
    (event.currentTarget as HTMLElement).closest(".part")?.remove();
    describeParts();
    parts.querySelector("select")?.focus();
  });
  parts.append(row);
}

function currency(): string {
  return names.accounts.get(field(form, "account_id").value)?.currency ?? "";
}

/** Updates what depends on the number of parts and their amounts. */
function describeParts(): void {
  const several = rows().length > 1;
  for (const button of parts.querySelectorAll("button")) button.hidden = !several;
  const total = find<HTMLElement>("#total");
  const code = currency();
  const amounts = code
    ? rows().map((row) => parseAmount(row.querySelector("input")?.value || "0", decimals(code)))
    : [];
  const known = amounts.every((amount) => amount !== undefined);
  total.hidden = !several || !code;
  setText("#total-amount", known && code ? money(addAmounts(amounts, decimals(code)), code) : "–");
  render();
}
parts.addEventListener("input", describeParts);

/** Kinds with one amount instead of categories. */
const withoutParts = () => ["transfer", "exchange", "opening", "sent", "received"].includes(kind);

/** Fills the accounts of the chosen other space, which has to be loaded first. */
async function describeOther(): Promise<void> {
  const select = field(form, "other_account_id");
  const chosen = field(form, "other_space_id").value;
  const movement = kind === "sent" || kind === "received";
  const shown = movement && !editing && chosen !== "";
  find<HTMLElement>("#other-account-field").hidden = !shown;
  select.disabled = !shown;
  select.replaceChildren(new Option("", ""));
  if (!shown) return;
  find<HTMLElement>("#other-account-label").dataset["i18n"] =
    `field.account_${kind === "sent" ? "received" : "sent"}`;
  render();
  const accounts = await load(() => api.accounts(chosen));
  if (!accounts || chosen !== field(form, "other_space_id").value) return;
  const fitting = accounts.filter((one) => !one.closed && (!currency() || one.currency === currency()));
  select.replaceChildren(new Option("", ""), ...fitting.map((one) => new Option(one.name, one.id)));
}

/** Shows the fields for the kind of transaction. */
function describeForm(): void {
  const isOpening = kind === "opening";
  const movement = kind === "sent" || kind === "received";
  const simple = withoutParts();
  const show = (selector: string, shown: boolean) => {
    const element = find<HTMLElement>(selector);
    element.hidden = !shown;
    for (const one of element.querySelectorAll<HTMLInputElement>("input, select")) one.disabled = !shown;
  };
  show("#kind-field", !editing && !refunded && !isOpening);
  show("#account-field", !isOpening);
  show("#to-field", kind === "transfer" || kind === "exchange");
  show("#amount-field", simple);
  show("#to-amount-field", kind === "exchange");
  find<HTMLElement>("#exchange-note").hidden = kind !== "exchange";
  show("#other-field", movement && !editing && otherSpaces().length > 0);
  const note = find<HTMLElement>("#other-note");
  note.hidden = !movement || editing?.link !== "linked";
  note.dataset["i18n"] = editing?.other?.can_change ? "movement.both_sides" : "movement.one_side";
  show("#parts-area", !simple);
  const action = editing ? "correct" : "record";
  const what = isOpening || kind === "refund" ? `${action}_${kind}` : action;
  find<HTMLElement>("#entry-title").dataset["i18n"] = `transaction.${what}`;
  find<HTMLElement>("#account-label").dataset["i18n"] = `field.account_${kind}`;
  const debt = names.accounts.get(field(form, "account_id").value)?.kind === "card";
  find<HTMLElement>("#amount-label").dataset["i18n"] = !isOpening
    ? kind === "exchange"
      ? "field.amount_out"
      : "field.amount"
    : debt
      ? "field.opening_debt"
      : "field.opening";
  fillAccounts("account_id", () => true);
  const from = field(form, "account_id").value;
  fillAccounts("to_account_id", (one) =>
    kind === "exchange"
      ? one.id !== from && one.currency !== currency()
      : one.id !== from && (!from || one.currency === currency()),
  );
  for (const select of parts.querySelectorAll("select")) fillCategories(select);
  describeParts();
}
field(form, "account_id").addEventListener("change", () => {
  describeForm();
  void attempt(describeOther);
});
field(form, "kind").addEventListener("change", () => {
  kind = field(form, "kind").value as TransactionKind;
  describeForm();
  void attempt(describeOther);
});
field(form, "other_space_id").addEventListener("change", () => void attempt(describeOther));
onClick("#add-part", async () => {
  addPart();
  describeParts();
  rows().at(-1)?.querySelector("select")?.focus();
});

/** The ID is new, new-ACCOUNT, opening-ACCOUNT, refund-EXPENSE or edit-TRANSACTION. */
async function openForm(path: string): Promise<void> {
  const [, mode = "", id = ""] = /^(\w+)-?(.*)$/.exec(path) ?? [];
  // The previous content must not be used while the new one is loading.
  form.hidden = true;
  parts.replaceChildren();
  const loaded = await loadNames();
  if (!loaded) return;
  const started = visit();
  const get = (wanted: string) => load((space) => api.transaction(space, wanted));
  const other = mode === "edit" || mode === "refund" ? await get(id) : undefined;
  const expense = mode === "refund" ? other : other?.refunds ? await get(other.refunds) : undefined;
  if (visit() !== started) return;
  names = loaded;
  editing = mode === "edit" ? other : undefined;
  refunded = expense;
  operation = crypto.randomUUID();
  form.reset();
  parts.replaceChildren();
  kind = editing?.kind ?? (mode === "opening" || mode === "refund" ? mode : "expense");
  const onlyHere = new Option("", "");
  onlyHere.dataset["i18n"] = "movement.only_here";
  field(form, "other_space_id").replaceChildren(
    onlyHere,
    ...otherSpaces().map((one) => new Option(one.name, one.id)),
  );
  describeForm();

  const currencies = new Set(
    [...names.accounts.values()].filter((one) => !one.closed).map((one) => one.currency),
  );
  for (const option of field(form, "kind").options) {
    option.hidden = option.value === "exchange" && currencies.size < 2;
    option.disabled = option.hidden;
  }
  const account = editing?.account_id ?? (mode === "refund" ? other?.account_id : id);
  const only = [...names.accounts.values()].filter((one) => !one.closed);
  field(form, "account_id").value = account || (only.length === 1 ? (only[0]?.id ?? "") : "");
  input("date").value = editing?.date ?? today();
  for (const part of editing?.parts ?? []) addPart(part.category_id, part.amount);
  if (!editing) addPart(refunded?.parts.length === 1 ? refunded.parts[0]?.category_id : "");
  describeForm();
  field(form, "to_account_id").value = editing?.to_account_id ?? "";
  if (editing && editing.parts.length === 0) {
    const debt = kind === "opening" && names.accounts.get(editing.account_id)?.kind === "card";
    input("amount").value = debt ? negate(editing.amount) : editing.amount;
  }
  input("to_amount").value = editing?.to_amount?.amount ?? "";
  input("original_amount").value = editing?.original?.amount ?? "";
  field(form, "original_currency").value = editing?.original?.currency ?? "";
  find<HTMLDetailsElement>("#original").open = Boolean(editing?.original);
  await describeOther();
  form.hidden = false;
}
onPage("entry", openForm);

function readAmount(content: string, code = currency()): string {
  const amount = parseAmount(content, decimals(code));
  if (amount === undefined) throw new ApiError("amount_unclear");
  return amount;
}

onSubmit(form, async () => {
  const account = names.accounts.get(field(form, "account_id").value);
  if (!account) throw new ApiError("account_not_found");
  const simple = withoutParts();
  const otherSpace = value(form, "other_space_id");
  let amount = simple ? readAmount(input("amount").value) : "";
  if (kind === "opening" && account.kind === "card") amount = negate(amount);
  const arriving = names.accounts.get(value(form, "to_account_id"))?.currency;
  const original = simple ? "" : input("original_amount").value.trim();
  const originalCurrency = value(form, "original_currency");
  if (original && !originalCurrency) throw new ApiError("original_unclear");
  const content = {
    kind,
    date: value(form, "date"),
    account_id: account.id,
    to_account_id: kind === "transfer" || kind === "exchange" ? value(form, "to_account_id") : "",
    amount,
    parts: simple
      ? []
      : rows().map((row) => ({
          category_id: row.querySelector("select")?.value ?? "",
          amount: readAmount(row.querySelector("input")?.value ?? ""),
        })),
    refunds: kind === "refund" ? (refunded?.id ?? "") : "",
    ...(kind === "exchange" ? { to_amount: readAmount(input("to_amount").value, arriving) } : {}),
    ...(original
      ? { original_amount: readAmount(original, originalCurrency), original_currency: originalCurrency }
      : {}),
    ...(otherSpace && !editing
      ? { other_space_id: otherSpace, other_account_id: value(form, "other_account_id") }
      : {}),
  };
  const old = editing;
  if (old) {
    await change(
      () => api.correct(spaceId(), old, { operation, ...content }),
      () => openForm(`edit-${old.id}`),
    );
    await go(`transaction/${old.id}`);
  } else {
    await api.record(spaceId(), { operation, ...content });
    await go(`account/${account.id}`);
  }
  showSaved("settings.saved");
});

// One transaction

let shown: TransactionHistory | undefined;
let deletion = "";
const confirmDelete = find<HTMLButtonElement>("#confirm-delete");

function describe(all: Names, one: Transaction): HTMLElement {
  const details = document.createElement("dl");
  const add = (key: string, content: string) => {
    details.append(translated("dt", key), text("dd", content));
  };
  add("field.date", day(one.date));
  add(one.kind === "exchange" ? "field.amount_out" : "field.amount", money(one.amount, one.currency));
  add(`field.account_${one.kind}`, accountName(all, one.account_id));
  if (one.to_account_id) add("field.to_account", accountName(all, one.to_account_id));
  if (one.to_amount) add("field.amount_in", money(one.to_amount.amount, one.to_amount.currency));
  if (one.original) add("field.original", money(one.original.amount, one.original.currency));
  for (const part of one.parts) {
    const amount = one.parts.length > 1 ? `: ${money(part.amount, one.currency)}` : "";
    add("field.category", categoryName(all, part.category_id) + amount);
  }
  return details;
}

async function showTransaction(id: string): Promise<void> {
  const body = find<HTMLElement>("#transaction-body");
  body.hidden = true;
  shown = undefined;
  deletion = crypto.randomUUID();
  const all = await loadNames();
  const one = await load((space) => api.transaction(space, id));
  if (!all || !one) return;
  shown = one;
  find<HTMLElement>("#transaction-title").dataset["i18n"] = `transaction.${one.kind}`;
  find<HTMLElement>("#transaction-details").replaceChildren(describe(all, one));
  find<HTMLElement>("#transaction-deleted").hidden = !one.deleted;
  find<HTMLElement>("#transaction-actions").hidden = one.deleted || one.kind === "journal";
  find<HTMLAnchorElement>("#correct").href = `#/entry/edit-${id}`;
  const refund = find<HTMLAnchorElement>("#refund");
  refund.href = `#/entry/refund-${id}`;
  refund.hidden = one.kind !== "expense";
  confirmDelete.hidden = true;

  const links = find<HTMLElement>("#transaction-links");
  links.replaceChildren();
  if (one.refunds) {
    const entry = item(`transaction/${one.refunds}`, "");
    entry.querySelector("a")?.append(translated("span", "transaction.refunded_expense"));
    links.append(entry);
  }
  for (const refund of one.refunded_by) {
    const entry = item(`transaction/${refund.id}`, "");
    entry.querySelector("a")?.append(translated("span", "transaction.refund"), ` ${day(refund.date)}`);
    entry.append(text("span", money(refund.amount, refund.currency), "amount"));
    links.append(entry);
  }

  describeMovement(one);
  const versions = one.versions.map((version, i) => {
    const entry = document.createElement("li");
    const line = (key: string, at: string, by: string) => {
      const paragraph = document.createElement("p");
      paragraph.append(translated("span", key), `: ${moment(at)} · ${by}`);
      return paragraph;
    };
    entry.append(
      line(i === 0 ? "history.recorded" : "history.corrected", version.created_at, version.created_by),
    );
    entry.append(describe(all, version));
    if (version.deleted)
      entry.append(line("history.deleted", version.ended_at ?? "", version.ended_by ?? ""));
    return entry;
  });
  find<HTMLElement>("#versions").replaceChildren(...versions);
  body.hidden = false;
  allowChanges();
  render();
}
onPage("transaction", showTransaction);

onClick("#delete", async () => {
  confirmDelete.hidden = false;
  confirmDelete.focus();
});
onClick("#confirm-delete", async () => {
  const one = shown;
  if (!one) return;
  await change(
    () => api.deleteTransaction(spaceId(), one, deletion),
    () => showTransaction(one.id),
  );
  await go(`account/${one.account_id}`);
  showSaved("transaction.deleted");
});

// The other side of a movement between spaces

const candidates = find<HTMLElement>("#candidates");

function describeMovement(one: TransactionHistory): void {
  candidates.replaceChildren();
  find<HTMLElement>("#no-candidates").hidden = true;
  find<HTMLElement>("#movement").hidden = !one.link;
  if (!one.link) return;
  const isLinked = one.link === "linked";
  find<HTMLElement>("#movement-state").dataset["i18n"] = `movement.${one.link}`;
  const note = find<HTMLElement>("#movement-note");
  note.hidden = !isLinked;
  note.dataset["i18n"] = one.other?.can_change ? "movement.both_sides" : "movement.one_side";
  find<HTMLElement>("#show-other").hidden = !one.other;
  setText("#other-space", one.other ? `: ${spaceName(one.other.space_id)}` : "");
  find<HTMLElement>("#unlink").hidden = !isLinked || !one.other?.can_change;
  find<HTMLElement>("#find-other").hidden = isLinked || otherSpaces().length === 0;
}

onClick("#show-other", async () => {
  const other = shown?.other;
  if (other) await openInSpace(other.space_id, `transaction/${other.transaction_id}`);
});

onClick("#unlink", async () => {
  const one = shown;
  if (!one) return;
  const again = () => showTransaction(one.id);
  await change(() => api.unlink(spaceId(), one, crypto.randomUUID()), again);
  await again();
  showSaved("settings.saved");
});

async function connect(one: Transaction, other: Candidate, button: HTMLElement): Promise<void> {
  const again = () => showTransaction(one.id);
  // Pressing the button again after the warning confirms the difference.
  const confirmed = button.dataset["confirm"] === "true";
  try {
    await change(() => api.link(spaceId(), one, other, crypto.randomUUID(), confirmed), again);
  } catch (error) {
    if (error instanceof ApiError && error.code === "movements_differ") {
      button.dataset["confirm"] = "true";
      button.dataset["i18n"] = "movement.link_anyway";
    }
    throw error;
  }
  await again();
  showSaved("settings.saved");
}

onClick("#find-other", async () => {
  const one = shown;
  if (!one) return;
  const found = await load((space) => api.candidates(space, one.id));
  if (!found) return;
  find<HTMLElement>("#no-candidates").hidden = found.length > 0;
  candidates.replaceChildren(
    ...found.map((other) => {
      const entry = document.createElement("li");
      const button = translated("button", "movement.link") as HTMLButtonElement;
      button.type = "button";
      button.className = "secondary";
      button.addEventListener("click", () => void run(() => connect(one, other, button)));
      entry.append(
        text("span", `${spaceName(other.space_id)}, ${other.account_name}`),
        text("span", money(other.amount, other.currency), "amount"),
        text("span", day(other.date), "hint"),
        button,
      );
      return entry;
    }),
  );
  render();
});

// Monthly summary

function neighbour(current: string, step: number): string {
  const [year = 0, number = 1] = current.split("-").map(Number);
  return new Date(Date.UTC(year, number - 1 + step, 1)).toISOString().slice(0, 7);
}

/** The sums and categories of one currency. */
function describeTotals(all: Names, total: MonthTotals): HTMLElement[] {
  const summary = document.createElement("dl");
  for (const [key, amount] of [
    ["category.income", total.income],
    ["category.expense", total.expenses],
    ["month.net", total.net],
    ["month.sent", total.sent],
    ["month.received", total.received],
  ] as const) {
    // Most months have no movements between spaces.
    if ((key === "month.sent" || key === "month.received") && isZero(amount)) continue;
    summary.append(translated("dt", key), text("dd", money(amount, total.currency)));
  }
  const out: HTMLElement[] = [summary];
  for (const type of ["expense", "income"] as const) {
    const ofType = total.categories.filter((part) => all.categories.get(part.category_id)?.type === type);
    if (ofType.length === 0) continue;
    const entries = document.createElement("ul");
    entries.className = "list";
    for (const part of ofType.toSorted((a, b) => Number(b.amount) - Number(a.amount))) {
      const entry = text("li", categoryName(all, part.category_id));
      entry.append(text("span", money(part.amount, total.currency), "amount"));
      entries.append(entry);
    }
    out.push(translated("h3", `category.${type}`), entries);
  }
  return out;
}

const isZero = (amount: string) => /^-?[0.]+$/.test(amount);

onPage("month", async (wanted) => {
  const current = /^\d{4}-\d{2}$/.test(wanted) ? wanted : today().slice(0, 7);
  const content = find<HTMLElement>("#month");
  content.replaceChildren();
  const all = await loadNames();
  const report = await load((space) => api.month(space, current));
  if (!all || !report) return;
  setText("#month-title", month(current));
  find<HTMLAnchorElement>("#previous-month").href = `#/month/${neighbour(current, -1)}`;
  find<HTMLAnchorElement>("#next-month").href = `#/month/${neighbour(current, 1)}`;
  const { unconverted, difference } = report;
  const empty =
    report.categories.length === 0 &&
    unconverted.length === 0 &&
    [report.sent, report.received, difference ?? "0"].every(isZero);
  find<HTMLElement>("#empty-month").hidden = !empty;
  if (!empty) {
    const [summary, ...categories] = describeTotals(all, report);
    if (report.foreign) {
      summary?.append(
        translated("dt", "month.difference"),
        difference === undefined
          ? translated("dd", "month.unknown")
          : text("dd", money(difference, report.currency)),
      );
    }
    if (summary) content.append(summary);
    if (report.foreign) {
      const uses = document.createElement("div");
      describeUse(uses, report.rates, unconverted.length > 0);
      content.append(uses);
    }
    content.append(...categories);
    for (const total of unconverted) {
      const heading = translated("span", "month.unconverted");
      const title = document.createElement("h2");
      title.append(heading, ` ${total.currency}`);
      content.append(title, ...describeTotals(all, total));
    }
  }
  render();
});

onForget(() => {
  shown = undefined;
  editing = undefined;
  refunded = undefined;
  shownAccount = "";
  names = { accounts: new Map(), categories: new Map() };
  form.reset();
  for (const name of ["account_id", "to_account_id", "other_space_id", "other_account_id"])
    field(form, name).replaceChildren();
  for (const id of ["parts", "month", "versions", "transaction-details", "transaction-links", "candidates"]) {
    find<HTMLElement>(`#${id}`).replaceChildren();
  }
  for (const id of ["total-amount", "month-title", "other-space"]) setText(`#${id}`, "");
  list.replaceChildren();
  deletedList.replaceChildren();
});
