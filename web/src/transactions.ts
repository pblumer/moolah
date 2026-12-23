// Pages to record, show, correct and delete transactions.

import { addAmounts, decimals, formatDecimal, negate, parseAmount } from "./amount.ts";
import {
  type Account,
  ApiError,
  api,
  type Candidate,
  type Labels,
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
  focusRow,
  item,
  load,
  locale,
  moment,
  money,
  setText,
  signed,
  spaceId,
  text,
  today,
  translated,
} from "./content.ts";
import { addLabelFields, fillLabels, labelLine, readLabels, suggestLabels } from "./labels.ts";
import { accountName, categoryColor, categoryName, loadNames, type Names, noNames } from "./names.ts";
import { askAgain, attempt, find, onClick, onSubmit, render, run, showSaved, value } from "./page.ts";
import { go, onPage, visit } from "./pages.ts";
import { currentSpace, mayPost, onForget, openInSpace, otherSpaces, spaceName } from "./spaces.ts";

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

// Lists of an account

let shownAccount = "";
let shownCurrency = "";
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

/** One transaction in a list. */
export function row(
  names: Names,
  one: Transaction,
  accountId: string,
  amount: HTMLElement,
  about: HTMLElement,
): HTMLLIElement {
  const entry = item(`transaction/${one.id}`, "");
  entry.querySelector("a")?.append(...title(names, one, accountId));
  if (one.corrected) about.append(" · ", translated("span", "transaction.corrected"));
  if (one.link && one.link !== "linked") about.append(" · ", translated("span", `movement.mark_${one.link}`));
  entry.append(amount, about, labelLine(one.labels) ?? "");
  return entry;
}

async function addTransactions(target: HTMLElement, deleted: boolean): Promise<void> {
  const account = shownAccount;
  const after = deleted ? "" : next;
  const names = await loadNames();
  const page = await load((space) => api.transactions(space, account, after, deleted));
  if (!names || !page || account !== shownAccount) return;
  if (!after) target.replaceChildren();
  if (!deleted) fillQuick(names);
  const before = target.childElementCount;
  for (const one of page.transactions) {
    const amount = text("span", signed(one.change), "amount");
    if (!one.change.startsWith("-")) amount.classList.add("arriving");
    const entry = row(names, one, account, amount, text("span", day(one.date), "hint"));
    if (one.balance !== undefined) {
      const balance = document.createElement("span");
      balance.className = "balance hint";
      balance.append(translated("span", "transaction.balance"), ` ${formatDecimal(one.balance, locale())}`);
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
  if (after) focusRow(target, before);
}

/** Shows the transactions on the page of an account. */
export async function showTransactions({ id: accountId, currency, closed }: Account): Promise<void> {
  shownAccount = accountId;
  shownCurrency = currency;
  quick.hidden = closed || !mayPost(currentSpace());
  quick.reset();
  field<HTMLInputElement>(quick, "date").value = today();
  quickOperation = crypto.randomUUID();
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

// One line to record something with a category, above the list

const quick = find<HTMLFormElement>("#quick");
let quickOperation = "";
let recorded: () => Promise<void> = async () => {};

/** Sets what else to show again after recording in the list. */
export function whenRecorded(action: () => Promise<void>): void {
  recorded = action;
}

const byText = (a: HTMLOptionElement, b: HTMLOptionElement) =>
  a.text.localeCompare(b.text, document.documentElement.lang);

function fillQuick(names: Names): void {
  const select = field(quick, "category");
  const selected = select.value;
  const groups = (["expense", "income"] as const).map((type) => {
    const group = document.createElement("optgroup");
    group.dataset["i18nLabel"] = `category.${type}`;
    group.append(
      ...[...names.categories.values()]
        .filter((one) => one.type === type && !one.closed)
        .map((one) => new Option(categoryName(names, one.id), `${type} ${one.id}`))
        .toSorted(byText),
    );
    return group;
  });
  select.replaceChildren(new Option("", ""), ...groups);
  select.value = [...select.options].some(({ value }) => value === selected) ? selected : "";
}

onSubmit(quick, async () => {
  // The category says whether it is an expense or an income.
  const [type = "", category_id = ""] = value(quick, "category").split(" ");
  const amount = parseAmount(value(quick, "quick_amount"), decimals(shownCurrency));
  if (amount === undefined) throw new ApiError("amount_unclear");
  await api.record(spaceId(), {
    operation: quickOperation,
    kind: type as TransactionKind,
    date: value(quick, "date"),
    account_id: shownAccount,
    to_account_id: "",
    amount: "",
    parts: [{ category_id, amount }],
    refunds: "",
  });
  quickOperation = crypto.randomUUID();
  const amountField = field<HTMLInputElement>(quick, "quick_amount");
  amountField.value = "";
  next = "";
  await Promise.all([addTransactions(list, false), recorded()]);
  showSaved("settings.saved");
  amountField.focus();
});

// The form

let names: Names = noNames();
/** How often each category was used lately. */
let used = new Map<string, number>();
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
  const own = (refunded ?? editing)?.parts.map((part) => part.category_id) ?? [];
  const options = [...names.categories.values()]
    .filter(
      (one) => one.type === type && (refunded ? own.includes(one.id) : !one.closed || own.includes(one.id)),
    )
    .map((one) => new Option(categoryName(names, one.id), one.id))
    .toSorted(byText);
  select.replaceChildren(new Option("", ""), ...options);
  select.value = options.some((option) => option.value === selected) ? selected : "";
  offerFrequent(select, options);
}

const offered = 7;

/** Buttons for the categories used most; the list below has all of them. */
function offerFrequent(select: HTMLSelectElement, options: readonly HTMLOptionElement[]): void {
  const buttons = options
    .toSorted((a, b) => (used.get(b.value) ?? 0) - (used.get(a.value) ?? 0))
    .slice(0, offered)
    .map((option) => {
      const button = text("button", option.text) as HTMLButtonElement;
      button.type = "button";
      button.value = option.value;
      button.dataset["color"] = categoryColor(names, option.value);
      button.addEventListener("click", () => {
        select.value = option.value;
        markChosen(select);
      });
      return button;
    });
  select
    .closest(".part")
    ?.querySelector(".quick span")
    ?.replaceChildren(...buttons);
  markChosen(select);
}

function markChosen(select: HTMLSelectElement): void {
  for (const button of select.closest(".part")?.querySelectorAll<HTMLButtonElement>(".quick button") ?? [])
    button.ariaPressed = String(button.value === select.value);
}
parts.addEventListener("change", (event) => {
  if (event.target instanceof HTMLSelectElement) markChosen(event.target);
});

const rows = () => [...parts.querySelectorAll<HTMLElement>(".part")];

function addPart(category = "", amount = ""): void {
  const row = partTemplate.content.cloneNode(true) as DocumentFragment;
  const select = row.querySelector("select");
  const amountField = row.querySelector("input");
  if (select && amountField) {
    fillCategories(select);
    select.value = category;
    markChosen(select);
    amountField.value = amount;
  }
  row.querySelector(".remove")?.addEventListener("click", (event) => {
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
  for (const button of parts.querySelectorAll<HTMLElement>(".remove")) button.hidden = !several;
  for (const [index, row] of rows().entries()) {
    row.dataset["i18nLabel"] = "transaction.part";
    row.dataset["i18nValues"] = JSON.stringify({ number: String(index + 1) });
  }
  const total = find<HTMLElement>("#total");
  const code = currency();
  const amounts = code
    ? rows().map((row) => parseAmount(row.querySelector("input")?.value || "0", decimals(code)))
    : [];
  const known = amounts.every((amount) => amount !== undefined);
  total.hidden = !several || !code;
  setText("#total-amount", known && code ? money(addAmounts(amounts, decimals(code)), code) : "–");
  for (const element of form.querySelectorAll(".code")) element.textContent = code && `(${code})`;
  const arriving = names.accounts.get(field(form, "to_account_id").value)?.currency;
  setText("#to-code", arriving ? `(${arriving})` : "");
  describeAfter();
  render();
}
parts.addEventListener("input", describeParts);
form.addEventListener("input", describeAfter);

/** Says what the account will have after saving something new. */
function describeAfter(): void {
  const account = names.accounts.get(field(form, "account_id").value);
  const area = find<HTMLElement>("#after");
  area.hidden = true;
  if (!account || editing || kind === "opening") return;
  const places = decimals(account.currency);
  const typed = withoutParts()
    ? [input("amount").value]
    : rows().map((row) => row.querySelector("input")?.value ?? "");
  const amounts = typed.map((content) => parseAmount(content, places));
  if (!amounts.every((amount) => amount !== undefined)) return;
  const amount = addAmounts(amounts, places);
  const arrives = kind === "income" || kind === "refund" || kind === "received";
  const after = addAmounts([account.balance, arrives ? amount : negate(amount)], places);
  setText("#after-amount", `${account.name}, ${money(after, account.currency)}`);
  area.hidden = false;
}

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
  // A payment turned out to be between own accounts.
  const mayBecome = editing?.kind === "expense" || editing?.kind === "income";
  show("#kind-field", (!editing || mayBecome) && !refunded && !isOpening);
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
  show("#original", !simple);
  show("#labels", !editing);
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
const kinds = [...form.querySelectorAll<HTMLInputElement>("[name=kind]")];
find<HTMLElement>("#kind-field").addEventListener("change", () => {
  kind = value(form, "kind") as TransactionKind;
  describeForm();
  if (editing) {
    const arriving = kind === "transfer" && editing.kind === "income";
    field(form, "account_id").value = arriving ? "" : editing.account_id;
    describeForm();
    if (arriving) field(form, "to_account_id").value = editing.account_id;
    if (kind === "transfer") input("amount").value = editing.amount;
    describeParts();
  }
  void attempt(describeOther);
});
field(form, "to_account_id").addEventListener("change", describeParts);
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
  // Any account tells which categories are common.
  const usual = other?.account_id ?? (id || [...loaded.accounts.values()].find((one) => !one.closed)?.id);
  const recent = usual
    ? await load((space) => api.transactions(space, usual, "", false))
    : await go("new-account"); // nothing can be recorded without an account
  if (!recent) return;
  const expense = mode === "refund" ? other : other?.refunds ? await get(other.refunds) : undefined;
  if (visit() !== started) return;
  names = loaded;
  used = new Map();
  for (const { category_id } of recent.transactions.flatMap((one) => one.parts))
    used.set(category_id, (used.get(category_id) ?? 0) + 1);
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
  for (const one of kinds) {
    const impossible =
      (one.value === "exchange" && currencies.size < 2) ||
      (editing !== undefined && one.value !== editing.kind && one.value !== "transfer");
    one.checked = one.value === kind;
    if (impossible) one.disabled = true;
    one.closest("label")?.toggleAttribute("hidden", impossible);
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
  find<HTMLDetailsElement>("#labels").open = false;
  await Promise.all([describeOther(), suggestLabels()]);
  form.hidden = false;
}
addLabelFields(form, "#labels .fields");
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
    ...(editing ? {} : { labels: readLabels(form) }),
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

const labelForm = find<HTMLFormElement>("#label-form");
addLabelFields(labelForm, ".fields");
let labeling = "";

function describeLabels(labels?: Labels, details = document.createElement("dl")): HTMLElement {
  const add = (key: string, content = "") => {
    if (content) details.append(translated("dt", key), text("dd", content));
  };
  add("field.counterparty", labels?.counterparty);
  add("field.note", labels?.note);
  add("field.tags", labels?.tags.join(", "));
  return details;
}

onSubmit(labelForm, async () => {
  const one = shown;
  if (!one) return;
  const again = () => showTransaction(one.id);
  await change(() => api.setLabels(spaceId(), one, labeling, readLabels(labelForm)), again);
  await again();
  showSaved("settings.saved");
});

function describe(all: Names, one: Transaction): HTMLDListElement {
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
  find<HTMLElement>("#transaction-details").replaceChildren(describeLabels(one.labels, describe(all, one)));
  labeling = crypto.randomUUID();
  fillLabels(labelForm, one.labels);
  const editLabels = find<HTMLDetailsElement>("#edit-labels");
  editLabels.open = false;
  editLabels.hidden = one.deleted;
  find<HTMLElement>("#transaction-deleted").hidden = !one.deleted;
  find<HTMLElement>("#transaction-actions").hidden = one.deleted || one.kind === "journal";
  find<HTMLAnchorElement>("#correct").href = `#/entry/edit-${id}`;
  const refund = find<HTMLAnchorElement>("#refund");
  refund.href = `#/entry/refund-${id}`;
  refund.hidden = one.kind !== "expense";
  confirmDelete.hidden = true;
  const back = find<HTMLAnchorElement>('[data-page="transaction"] .back');
  back.href = `#/account/${one.account_id}`;
  setText("#transaction-account", accountName(all, one.account_id));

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
  const line = (key: string, at: string, by: string) => {
    const paragraph = document.createElement("p");
    paragraph.append(translated("span", key), `: ${moment(at)} · ${by}`);
    return paragraph;
  };
  const versions = one.versions.map((version, i) => {
    const entry = document.createElement("li");
    entry.append(
      line(i === 0 ? "history.recorded" : "history.corrected", version.created_at, version.created_by),
    );
    entry.append(describe(all, version));
    if (version.deleted)
      entry.append(line("history.deleted", version.ended_at ?? "", version.ended_by ?? ""));
    return { at: version.created_at, entry };
  });
  const changes = one.label_changes.map((labels) => {
    const entry = document.createElement("li");
    entry.append(line("history.labeled", labels.created_at, labels.created_by), describeLabels(labels));
    return { at: labels.created_at, entry };
  });
  const history = [...versions, ...changes].sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
  find<HTMLElement>("#versions").replaceChildren(...history.map(({ entry }) => entry));
  body.hidden = false;
  allowChanges();
  render();
  await suggestLabels();
}
onPage("transaction", showTransaction);

onClick("#delete", async () => {
  askAgain(confirmDelete);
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

onForget(() => {
  shown = undefined;
  editing = undefined;
  refunded = undefined;
  shownAccount = "";
  names = noNames();
  used = new Map();
  form.reset();
  labelForm.reset();
  for (const name of ["account_id", "to_account_id", "other_space_id", "other_account_id"])
    field(form, name).replaceChildren();
  for (const id of ["parts", "versions", "transaction-details", "transaction-links", "candidates"]) {
    find<HTMLElement>(`#${id}`).replaceChildren();
  }
  for (const id of ["total-amount", "after-amount", "other-space", "transaction-account"])
    setText(`#${id}`, "");
  list.replaceChildren();
  deletedList.replaceChildren();
  quick.reset();
  field(quick, "category").replaceChildren();
  shownCurrency = "";
});
