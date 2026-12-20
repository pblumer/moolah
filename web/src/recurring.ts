// Recurring payments: what is due, what the program proposes, and what people
// decided about it.

import { decimals, parseAmount } from "./amount.ts";
import {
  ApiError,
  api,
  type Category,
  type Recurring,
  type RecurringCandidate,
  type RecurringInput,
  type RecurringOverview,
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
  phrase,
  setText,
  spaceId,
  text,
  today,
  translated,
} from "./content.ts";
import { suggestLabels } from "./labels.ts";
import { categoryName, loadNames, type Names } from "./names.ts";
import { find, onClick, onSubmit, render, run, showSaved, value } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { categoryOptions } from "./rules.ts";
import { currentSpace, mayPost, onForget } from "./spaces.ts";

const form = find<HTMLFormElement>("#recurring-form");
const lists = ["due", "candidates", "confirmed", "rejected"] as const;
const list = (name: (typeof lists)[number]) => find<HTMLElement>(`#recurring-${name}`);
const candidatesTitle = find<HTMLElement>("#recurring-candidates-title");
candidatesTitle.tabIndex = -1;

let editing: Recurring | undefined;
let operation = "";
/** A candidate that a person wants to change before confirming it. */
let proposed: RecurringCandidate | undefined;

export function describeRecurringCurrencies(language: string, currencies: readonly string[]): void {
  describeCurrencies(field(form, "currency"), language, currencies);
}

type Described = Pick<RecurringInput, "counterparty" | "category_id" | "amount" | "currency">;

function amountOf(names: Names, one: Described): HTMLElement {
  const arrives = names.categories.get(one.category_id)?.type === "income";
  const shown = money(one.amount, one.currency);
  return text("span", arrives ? `+${shown}` : shown, arrives ? "amount arriving" : "amount");
}

function about(names: Names, one: { interval: number; category_id: string }): HTMLElement {
  const line = text("span", "", "hint");
  line.append(
    translated("span", `recurring.every_${one.interval}`),
    ` · ${categoryName(names, one.category_id)}`,
  );
  return line;
}

function button(key: string, action: () => Promise<void>, secondary = true): HTMLElement {
  const element = translated("button", key) as HTMLButtonElement;
  element.type = "button";
  if (secondary) element.className = "secondary";
  element.addEventListener("click", () => void run(action));
  return element;
}

/** Runs a decision and shows the lists again; the focus stays at the candidates. */
async function decide(request: () => Promise<unknown>, message: string): Promise<void> {
  await change(request, show);
  await show();
  (candidatesTitle.checkVisibility() ? candidatesTitle : find<HTMLElement>("#recurring-title")).focus();
  showSaved(message);
}

function describeCandidate(names: Names, one: RecurringCandidate): HTMLElement {
  const entry = document.createElement("li");
  const last = one.payments.at(-1);
  const line = about(names, one);
  if (last) line.append(" · ", phrase("span", "recurring.last", { date: day(last.date) }));
  entry.append(text("strong", one.counterparty), amountOf(names, one), line);

  const basis = document.createElement("details");
  const payments = text("ul", "", "list rows");
  for (const payment of one.payments.toReversed()) {
    const row = item(`transaction/${payment.transaction_id}`, day(payment.date));
    row.append(amountOf(names, { ...one, ...payment }));
    payments.append(row);
  }
  basis.append(phrase("summary", "recurring.basis", { count: one.payments.length }), payments);

  const actions = text("div", "", "actions");
  actions.dataset["change"] = "";
  const transactions = one.payments.map((payment) => payment.transaction_id);
  const [confirm, reject] = [crypto.randomUUID(), crypto.randomUUID()];
  const add = (id: string, state: Recurring["state"]) =>
    api.addRecurring(spaceId(), id, inputOf(one, state), transactions);
  const buttons = [
    button("recurring.confirm", () => decide(() => add(confirm, "confirmed"), "recurring.confirmed"), false),
    button("recurring.adjust", async () => {
      proposed = one;
      await go("recurring-payment/new");
    }),
    button("recurring.reject", () => decide(() => add(reject, "rejected"), "recurring.was_rejected")),
  ];
  // Buttons with the same text need to say what they are for.
  for (const element of buttons) element.setAttribute("aria-describedby", `candidate-${confirm}`);
  entry.querySelector("strong")?.setAttribute("id", `candidate-${confirm}`);
  actions.append(...buttons);
  entry.append(basis, actions);
  return entry;
}

const inputOf = (one: RecurringCandidate | Recurring, state: Recurring["state"]): RecurringInput => ({
  state,
  counterparty: one.counterparty,
  category_id: one.category_id,
  interval: one.interval,
  due: one.due,
  amount: one.amount,
  currency: one.currency,
});

function describeConfirmed(names: Names, one: Recurring): HTMLElement {
  const entry = mayPost(currentSpace())
    ? item(`recurring-payment/${one.id}`, one.counterparty)
    : text("li", one.counterparty);
  const line = about(names, one);
  if (one.last) {
    const date = day(one.last.date);
    const same = one.last.amount === one.amount && one.last.currency === one.currency;
    line.append(
      " · ",
      same
        ? phrase("span", "recurring.last", { date })
        : phrase("strong", "recurring.last_other", {
            date,
            amount: money(one.last.amount, one.last.currency),
          }),
    );
  }
  entry.append(amountOf(names, one), line);
  return entry;
}

function describeRejected(names: Names, one: Recurring): HTMLElement {
  const entry = document.createElement("li");
  const name = text("strong", one.counterparty);
  name.id = `rejected-${one.id}`;
  const actions = text("div", "", "actions");
  actions.dataset["change"] = "";
  const forget = button("recurring.forget", () =>
    decide(() => api.deleteRecurring(spaceId(), one), "recurring.forgotten"),
  );
  forget.setAttribute("aria-describedby", name.id);
  actions.append(forget);
  entry.append(name, amountOf(names, one), about(names, one), actions);
  return entry;
}

function describeDue(names: Names, all: RecurringOverview): HTMLElement[] {
  return all.due.flatMap(({ recurring_id, date }) => {
    const one = all.confirmed.find(({ id }) => id === recurring_id);
    if (!one) return [];
    const entry = text("li", one.counterparty);
    entry.append(amountOf(names, one), text("span", day(date), "hint"));
    return [entry];
  });
}

async function show(): Promise<void> {
  proposed = undefined;
  const names = await loadNames();
  const all = await load((space) => api.recurring(space, today()));
  if (!names || !all) return;
  const byName = (a: Recurring, b: Recurring) =>
    a.counterparty.localeCompare(b.counterparty, document.documentElement.lang);
  list("due").replaceChildren(...describeDue(names, all));
  list("candidates").replaceChildren(...all.candidates.map((one) => describeCandidate(names, one)));
  list("confirmed").replaceChildren(
    ...all.confirmed.toSorted(byName).map((one) => describeConfirmed(names, one)),
  );
  list("rejected").replaceChildren(
    ...all.rejected.toSorted(byName).map((one) => describeRejected(names, one)),
  );
  for (const [id, visible] of [
    ["due-area", all.confirmed.length > 0],
    ["none-due", all.due.length === 0],
    ["no-recurring-candidates", all.candidates.length === 0],
    ["no-recurring", all.confirmed.length === 0],
    ["rejected-area", all.rejected.length > 0],
  ] as const)
    find<HTMLElement>(`#${id}`).hidden = !visible;
  allowChanges();
  render();
}

onPage("recurring", async () => {
  for (const name of lists) list(name).replaceChildren();
  await show();
});

// The form

const input = (name: string) => field<HTMLInputElement>(form, name);

/** The ID is "new" or that of a confirmed payment. */
onPage("recurring-payment", async (id) => {
  form.hidden = true;
  editing = undefined;
  if (id !== "new") proposed = undefined;
  const names = await loadNames();
  const all = id === "new" ? undefined : await load((space) => api.recurring(space, today()));
  await suggestLabels();
  if (!names || (id !== "new" && !all)) return;
  editing = all?.confirmed.find((one) => one.id === id);
  if (id !== "new" && !editing) {
    await go("recurring");
    throw new ApiError("recurring_not_found");
  }
  const one = editing ?? proposed;
  form.reset();
  operation = crypto.randomUUID();
  const group = (type: Category["type"]) => {
    const element = document.createElement("optgroup");
    element.dataset["i18nLabel"] = `category.${type}`;
    element.append(...categoryOptions(names, type, one?.category_id));
    return element;
  };
  field(form, "category_id").replaceChildren(new Option("", ""), group("expense"), group("income"));
  for (const name of ["counterparty", "category_id", "amount"] as const)
    input(name).value = one?.[name] ?? "";
  input("currency").value = one?.currency ?? currentSpace()?.currency ?? "";
  input("interval").value = String(one?.interval ?? 1);
  input("due").value = one?.due ?? today();
  find<HTMLElement>("#recurring-payment-title").dataset["i18n"] = editing
    ? "recurring.change"
    : proposed
      ? "recurring.check"
      : "recurring.new";
  const changed = find<HTMLElement>("#recurring-changed");
  changed.hidden = !editing;
  if (editing)
    changed.replaceChildren(
      phrase("span", "rule.changed", { person: editing.changed_by, date: moment(editing.changed_at) }),
    );
  find<HTMLElement>("#recurring-actions").hidden = !editing;
  render();
  form.hidden = !mayPost(currentSpace());
});

function read(): RecurringInput {
  const currency = value(form, "currency");
  const amount = parseAmount(value(form, "amount"), decimals(currency));
  if (amount === undefined) throw new ApiError("amount_unclear");
  return {
    state: "confirmed",
    counterparty: value(form, "counterparty"),
    category_id: value(form, "category_id"),
    interval: Number(value(form, "interval")),
    due: value(form, "due"),
    amount,
    currency,
  };
}

onSubmit(form, async () => {
  const old = editing;
  const entered = read();
  if (old)
    await change(
      () => api.changeRecurring(spaceId(), old, entered),
      () => go(`recurring-payment/${old.id}`),
    );
  else
    await change(
      () =>
        api.addRecurring(
          spaceId(),
          operation,
          entered,
          proposed?.payments.map((payment) => payment.transaction_id) ?? [],
        ),
      () => go("recurring"),
    );
  await go("recurring");
  showSaved("settings.saved");
});

onClick("#end-recurring", async () => {
  const old = editing;
  if (!old) return;
  await change(
    () => api.changeRecurring(spaceId(), old, inputOf(old, "rejected")),
    () => go(`recurring-payment/${old.id}`),
  );
  await go("recurring");
  showSaved("recurring.ended");
});

onForget(() => {
  editing = undefined;
  proposed = undefined;
  form.reset();
  field(form, "category_id").replaceChildren();
  for (const name of lists) list(name).replaceChildren();
  setText("#recurring-changed", "");
});
