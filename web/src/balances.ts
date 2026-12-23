// The expected balance of each account, and the regular transfers and card
// bills it depends on. The server calculates; this page only stores what a
// person decides about transfers and limits.

import { decimals, parseAmount } from "./amount.ts";
import {
  ApiError,
  api,
  type BalanceCourse,
  type Balances,
  type RecurringOverview,
  type Transfer,
  type TransferCandidate,
  type TransferInput,
} from "./api.ts";
import { lineName } from "./budget.ts";
import {
  allowChanges,
  belongsTo,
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
import { accountName, loadNames, type Names } from "./names.ts";
import { attempt, find, onClick, onSubmit, render, run, showSaved, value } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { currentSpace, mayPost, onForget } from "./spaces.ts";

const kinds = ["planned", "usual"] as const;
const choice = find<HTMLElement>("#balances-period");
const body = find<HTMLElement>("#balances-body");
const area = (name: string) => find<HTMLElement>(`#balances-${name}`);

let asked = 0;

/** What the changes on a day refer to. */
interface Known {
  names: Names;
  payments: RecurringOverview;
  transfers: Transfer[];
}

/** A line of the daily balances, with the limit if there is one. */
function sparkline(days: string[], limit: string | null): SVGElement {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("class", "spark");
  svg.setAttribute("viewBox", "0 0 300 60");
  svg.setAttribute("preserveAspectRatio", "none");
  svg.ariaHidden = "true";
  // Only for drawing; the amounts themselves are shown as text.
  const values = days.map(Number);
  // The limit only if the balance comes near it, so that the line keeps its shape.
  const lowest = Math.min(...values);
  const near = limit !== null && Number(limit) >= lowest - (Math.max(...values) - lowest) / 2;
  const all = near ? [...values, Number(limit)] : values;
  const [low, high] = [Math.min(...all), Math.max(...all)];
  const y = (amount: number) => (high === low ? 30 : 56 - ((amount - low) / (high - low)) * 52);
  const x = (i: number) => (values.length < 2 ? 0 : (i / (values.length - 1)) * 300);
  if (near) {
    const line = document.createElementNS(svg.namespaceURI, "line");
    for (const [name, value] of [
      ["x1", 0],
      ["x2", 300],
      ["y1", y(Number(limit))],
      ["y2", y(Number(limit))],
    ] as const)
      line.setAttribute(name, String(value));
    line.setAttribute("class", "limit");
    svg.append(line);
  }
  const path = document.createElementNS(svg.namespaceURI, "polyline");
  path.setAttribute("points", values.map((amount, i) => `${x(i)},${y(amount)}`).join(" "));
  svg.append(path);
  return svg;
}

function describeChange(known: Known, currency: string, one: BalanceCourse["changes"][number]): HTMLElement {
  let name = "";
  if (one.kind === "payment")
    name = known.payments.confirmed.find(({ id }) => id === one.of)?.counterparty ?? "";
  else if (one.kind === "rest") {
    const entry = document.createElement("li");
    entry.append(
      lineName(known.names, one.of),
      phrase("span", "balances.change_rest", { amount: money(one.amount, currency) }),
    );
    return entry;
  } else {
    const transfer = known.transfers.find(({ id }) => id === one.of);
    name = transfer ? transferName(known.names, transfer) : "";
  }
  return phrase("li", `balances.change_${one.kind}`, { name, amount: money(one.amount, currency) });
}

/** The lowest point and the end of both estimates, side by side. */
function describeCourses(
  known: Known,
  one: { planned?: BalanceCourse; usual?: BalanceCourse },
  currency: string,
  limit: string | null,
): Element[] {
  const list = document.createElement("dl");
  list.className = "sums estimates";
  const warnings: HTMLElement[] = [];
  for (const kind of kinds) {
    const course = one[kind];
    if (!course) continue;
    const pair = document.createElement("div");
    const low = text("dd", "", "plan-value");
    low.append(
      phrase("span", "balances.low", {
        amount: money(course.low.amount, currency),
        date: day(course.low.date),
      }),
    );
    pair.append(translated("dt", `forecast.${kind}`), text("dd", money(course.end, currency)), low);
    if (course.below && limit !== null) {
      const below = text("dd", "", "plan-value");
      below.append(
        phrase("strong", "balances.below", {
          date: day(course.below.date),
          amount: money(course.below.amount, currency),
          limit: money(limit, currency),
        }),
      );
      pair.append(below);
      if (course.changes.length > 0) {
        const details = document.createElement("details");
        const changes = text("ul", "", "reasons");
        changes.append(...course.changes.map((ch) => describeChange(known, currency, ch)));
        details.append(
          phrase("summary", `balances.that_day_${kind}`, { date: day(course.below.date) }),
          changes,
        );
        warnings.push(details);
      }
    }
    list.append(pair);
  }
  const course = one.planned ?? one.usual;
  return [list, ...(course && course.days.length > 1 ? [sparkline(course.days, limit)] : []), ...warnings];
}

function describeLimit(account: Balances["accounts"][number]): HTMLElement {
  const details = document.createElement("details");
  details.dataset["change"] = "";
  const form = document.createElement("form");
  form.className = "fields";
  const label = document.createElement("label");
  const input = document.createElement("input");
  input.name = "limit";
  input.inputMode = "decimal";
  input.autocomplete = "off";
  input.value = account.limit_version > 0 ? (account.limit ?? "") : "";
  input.placeholder = account.limit ?? "";
  label.append(translated("span", "balances.limit_amount"), input);
  const save = translated("button", "action.save") as HTMLButtonElement;
  save.type = "submit";
  const usual = translated("button", "balances.usual_limit") as HTMLButtonElement;
  usual.type = "button";
  usual.className = "secondary";
  usual.hidden = account.limit_version === 0;
  const send = (amount: string) =>
    run(async () => {
      await change(
        () => api.setLimit(spaceId(), account.account_id, account.limit_version, amount),
        calculate,
      );
      await calculate();
      showSaved("settings.saved");
    });
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    const amount = parseAmount(input.value, decimals(account.currency));
    if (amount === undefined) {
      void run(() => Promise.reject(new ApiError("amount_unclear")));
      return;
    }
    void send(amount);
  });
  usual.addEventListener("click", () => void send(""));
  const actions = text("p", "", "actions");
  actions.append(save, usual);
  form.append(label, translated("p", "balances.limit_hint"), actions);
  const summary =
    account.limit === null
      ? translated("summary", "balances.no_limit")
      : phrase("summary", "balances.limit", { amount: money(account.limit, account.currency) });
  details.append(summary, form);
  return details;
}

function describeAccount(known: Known, account: Balances["accounts"][number]): HTMLElement {
  const entry = document.createElement("li");
  entry.dataset["account"] = account.account_id;
  const title = document.createElement("h3");
  title.textContent = accountName(known.names, account.account_id);
  const recorded = account.recorded
    ? phrase("p", "balances.recorded", {
        date: day(account.recorded),
        amount: money(account.start, account.currency),
      })
    : translated("p", "balances.nothing_recorded");
  recorded.classList.add("hint");
  entry.append(
    title,
    recorded,
    ...describeCourses(known, account, account.currency, account.limit),
    describeLimit(account),
  );
  belongsTo(entry, [title]);
  return entry;
}

async function calculate(): Promise<void> {
  const mine = ++asked;
  body.ariaBusy = "true";
  try {
    const next = choice.querySelector<HTMLInputElement>("input:checked")?.value === "next";
    const settings = { today: today(), first_month: next ? today().slice(0, 7) : "", complete: [] };
    const answer = await load(async (space) => {
      const [names, balances, payments, transfers] = await Promise.all([
        loadNames(),
        api.balances(space, settings),
        api.recurring(space, today()),
        api.transfers(space, today()),
      ]);
      return { names, balances, payments, transfers };
    });
    if (!answer?.names || mine !== asked) return;
    show(
      { names: answer.names, payments: answer.payments, transfers: answer.transfers.confirmed },
      answer.balances,
    );
  } finally {
    if (mine === asked) body.ariaBusy = null;
  }
}

function show(known: Known, balances: Balances): void {
  const focused = document.activeElement?.id;
  const open = new Set(
    [...area("accounts").querySelectorAll<HTMLElement>("li:has(details[open])")].map(
      (one) => one.dataset["account"],
    ),
  );
  const total = balances.total.planned ?? balances.total.usual;
  area("range").replaceChildren(
    ...(total?.first
      ? [
          phrase("span", "balances.period", {
            from: day(total.first),
            to: day(lastDay(total.first, total.days.length)),
          }),
        ]
      : []),
  );
  const possible = balances.total.planned !== undefined || balances.total.usual !== undefined;
  area("none").hidden = possible;
  area("result").hidden = !possible;
  const all = document.createElement("section");
  all.append(
    translated("h2", "balances.all"),
    ...describeCourses(known, balances.total, balances.currency, null),
  );
  if (balances.total.unconverted.length > 0)
    all.append(
      phrase("p", "balances.unconverted", {
        accounts: balances.total.unconverted.map((id) => accountName(known.names, id)).join(", "),
      }),
    );
  area("total").replaceChildren(all);
  area("accounts").replaceChildren(...balances.accounts.map((one) => describeAccount(known, one)));
  for (const entry of area("accounts").querySelectorAll<HTMLElement>("li[data-account]"))
    if (open.has(entry.dataset["account"]))
      for (const details of entry.querySelectorAll("details")) details.open = true;
  const unplaced = text("ul", "", "reasons");
  unplaced.append(
    ...balances.unplaced.map((key) => {
      const entry = document.createElement("li");
      entry.append(lineName(known.names, key));
      return entry;
    }),
  );
  area("unplaced").replaceChildren(
    ...(balances.unplaced.length > 0 ? [translated("p", "balances.unplaced"), unplaced] : []),
  );
  body.hidden = false;
  allowChanges();
  render();
  if (focused) document.getElementById(focused)?.focus();
}

function lastDay(first: string, days: number): string {
  const end = new Date(`${first}T00:00:00Z`);
  end.setUTCDate(end.getUTCDate() + days - 1);
  return end.toISOString().slice(0, 10);
}

choice.addEventListener("change", () => void attempt(calculate));

onPage("balances", async () => {
  body.hidden = true;
  await calculate();
});

// Regular transfers

const lists = ["candidates", "confirmed", "rejected"] as const;
const list = (name: (typeof lists)[number]) => find<HTMLElement>(`#transfers-${name}`);
const form = find<HTMLFormElement>("#transfer-form");
const candidatesTitle = find<HTMLElement>("#transfers-candidates-title");
candidatesTitle.tabIndex = -1;
let editing: Transfer | undefined;
let proposed: TransferCandidate | undefined;
let operation = "";

function transferName(names: Names, one: Pick<TransferInput, "from_id" | "to_id">): string {
  return `${accountName(names, one.from_id)} → ${accountName(names, one.to_id)}`;
}

/** A card bill has no amount of its own. */
function amountOf(one: Pick<TransferInput, "amount" | "currency">, bill: boolean): HTMLElement {
  return bill
    ? translated("span", "transfers.bill")
    : text("span", money(one.amount, one.currency), "amount");
}

function about(one: { interval: number; due: string }): HTMLElement {
  const line = text("span", "", "hint");
  line.append(
    translated("span", `recurring.every_${one.interval}`),
    " · ",
    phrase("span", "transfers.on", { date: day(one.due) }),
  );
  return line;
}

const isCard = (names: Names, id: string) => names.accounts.get(id)?.kind === "card";

function button(key: string, action: () => Promise<void>, secondary = true): HTMLElement {
  const element = translated("button", key) as HTMLButtonElement;
  element.type = "button";
  if (secondary) element.className = "secondary";
  element.addEventListener("click", () => void run(action));
  return element;
}

async function decide(request: () => Promise<unknown>, message: string): Promise<void> {
  await change(request, showTransfers);
  await showTransfers();
  (candidatesTitle.checkVisibility() ? candidatesTitle : find<HTMLElement>("#transfers-title")).focus();
  showSaved(message);
}

/** A candidate to a card proposes paying the bill. */
const inputOf = (
  names: Names,
  one: TransferCandidate | Transfer,
  state: TransferInput["state"],
): TransferInput => ({
  state,
  from_id: one.from_id,
  to_id: one.to_id,
  interval: one.interval,
  due: one.due,
  amount: "id" in one || !isCard(names, one.to_id) ? one.amount : "",
  currency: one.currency,
});

function describeCandidate(names: Names, one: TransferCandidate): HTMLElement {
  const entry = document.createElement("li");
  const name = text("strong", transferName(names, one));
  const id = crypto.randomUUID();
  name.id = `transfer-${id}`;
  const line = about(one);
  const last = one.payments.at(-1);
  if (last) line.append(" · ", phrase("span", "recurring.last", { date: day(last.date) }));
  entry.append(name, amountOf(one, isCard(names, one.to_id)), line);
  const basis = document.createElement("details");
  const payments = text("ul", "", "list rows");
  for (const payment of one.payments.toReversed()) {
    const row = item(`transaction/${payment.transaction_id}`, day(payment.date));
    row.append(text("span", money(payment.amount, payment.currency), "amount"));
    payments.append(row);
  }
  basis.append(phrase("summary", "transfers.basis", { count: one.payments.length }), payments);
  const actions = text("div", "", "actions");
  actions.dataset["change"] = "";
  const transactions = one.payments.map((payment) => payment.transaction_id);
  const [confirm, reject] = [crypto.randomUUID(), crypto.randomUUID()];
  const add = (op: string, state: TransferInput["state"]) =>
    api.addTransfer(spaceId(), op, inputOf(names, one, state), transactions);
  const buttons = [
    button("recurring.confirm", () => decide(() => add(confirm, "confirmed"), "recurring.confirmed"), false),
    button("recurring.adjust", async () => {
      proposed = one;
      await go("transfer/new");
    }),
    button("recurring.reject", () => decide(() => add(reject, "rejected"), "recurring.was_rejected")),
  ];
  for (const element of buttons) element.setAttribute("aria-describedby", name.id);
  actions.append(...buttons);
  entry.append(basis, actions);
  return entry;
}

function describeConfirmed(names: Names, one: Transfer): HTMLElement {
  const name = transferName(names, one);
  const entry = mayPost(currentSpace()) ? item(`transfer/${one.id}`, name) : text("li", name);
  const line = about(one);
  if (one.last) line.append(" · ", phrase("span", "recurring.last", { date: day(one.last.date) }));
  entry.append(amountOf(one, one.amount === ""), line);
  return entry;
}

function describeRejected(names: Names, one: Transfer): HTMLElement {
  const entry = document.createElement("li");
  const name = text("strong", transferName(names, one));
  name.id = `rejected-transfer-${one.id}`;
  const actions = text("div", "", "actions");
  actions.dataset["change"] = "";
  const forget = button("recurring.forget", () =>
    decide(() => api.deleteTransfer(spaceId(), one), "recurring.forgotten"),
  );
  forget.setAttribute("aria-describedby", name.id);
  actions.append(forget);
  entry.append(name, amountOf(one, one.amount === ""), about(one), actions);
  return entry;
}

async function showTransfers(): Promise<void> {
  proposed = undefined;
  const names = await loadNames();
  const all = await load((space) => api.transfers(space, today()));
  if (!names || !all) return;
  list("candidates").replaceChildren(...all.candidates.map((one) => describeCandidate(names, one)));
  list("confirmed").replaceChildren(...all.confirmed.map((one) => describeConfirmed(names, one)));
  list("rejected").replaceChildren(...all.rejected.map((one) => describeRejected(names, one)));
  for (const [id, visible] of [
    ["no-transfer-candidates", all.candidates.length === 0],
    ["no-transfers", all.confirmed.length === 0],
    ["rejected-transfers", all.rejected.length > 0],
  ] as const)
    find<HTMLElement>(`#${id}`).hidden = !visible;
  allowChanges();
  render();
}

onPage("transfers", async () => {
  for (const name of lists) list(name).replaceChildren();
  await showTransfers();
});

const input = (name: string) => field<HTMLInputElement>(form, name);

/** Only a transfer to a card can pay its bill. */
function showBill(names: Names): void {
  const card = isCard(names, value(form, "to_id"));
  find<HTMLElement>("#transfer-bill-choice").hidden = !card;
  const bill = card && input("bill").checked;
  find<HTMLElement>("#transfer-amount").hidden = bill;
  input("amount").required = !bill;
}

onPage("transfer", async (id) => {
  form.hidden = true;
  editing = undefined;
  if (id !== "new") proposed = undefined;
  const names = await loadNames();
  const all = id === "new" ? undefined : await load((space) => api.transfers(space, today()));
  if (!names || (id !== "new" && !all)) return;
  editing = all?.confirmed.find((one) => one.id === id);
  if (id !== "new" && !editing) {
    await go("transfers");
    throw new ApiError("transfer_not_found");
  }
  const one = editing ?? (proposed && inputOf(names, proposed, "confirmed"));
  form.reset();
  operation = crypto.randomUUID();
  const options = (selected?: string) => [
    new Option("", ""),
    ...[...names.accounts.values()]
      .filter((account) => !account.closed || account.id === selected)
      .map((account) => {
        const option = new Option(`${account.name} (${account.currency})`, account.id);
        option.selected = account.id === selected;
        return option;
      }),
  ];
  field(form, "from_id").replaceChildren(...options(one?.from_id));
  field(form, "to_id").replaceChildren(...options(one?.to_id));
  input("amount").value = one?.amount ?? "";
  input("bill").checked = one !== undefined && one.amount === "";
  input("interval").value = String(one?.interval ?? 1);
  input("due").value = one?.due ?? today();
  showBill(names);
  find<HTMLElement>("#transfer-title").dataset["i18n"] = editing
    ? "transfers.change"
    : proposed
      ? "transfers.check"
      : "transfers.new";
  const changed = find<HTMLElement>("#transfer-changed");
  changed.hidden = !editing;
  if (editing)
    changed.replaceChildren(
      phrase("span", "rule.changed", { person: editing.changed_by, date: moment(editing.changed_at) }),
    );
  find<HTMLElement>("#transfer-actions").hidden = !editing;
  render();
  form.hidden = !mayPost(currentSpace());
});

form.addEventListener("change", () => {
  void loadNames().then((names) => names && showBill(names));
});

async function read(): Promise<TransferInput> {
  const names = await loadNames();
  const from = names?.accounts.get(value(form, "from_id"));
  const currency = from?.currency ?? "";
  const bill =
    isCard(names ?? { accounts: new Map(), categories: new Map() }, value(form, "to_id")) &&
    input("bill").checked;
  const amount = bill ? "" : parseAmount(value(form, "amount"), decimals(currency));
  if (amount === undefined) throw new ApiError("amount_unclear");
  return {
    state: "confirmed",
    from_id: value(form, "from_id"),
    to_id: value(form, "to_id"),
    interval: Number(value(form, "interval")),
    due: value(form, "due"),
    amount,
    currency,
  };
}

onSubmit(form, async () => {
  const old = editing;
  const entered = await read();
  if (old)
    await change(
      () => api.changeTransfer(spaceId(), old, entered),
      () => go(`transfer/${old.id}`),
    );
  else
    await change(
      () =>
        api.addTransfer(
          spaceId(),
          operation,
          entered,
          proposed?.payments.map((payment) => payment.transaction_id) ?? [],
        ),
      () => go("transfers"),
    );
  await go("transfers");
  showSaved("settings.saved");
});

onClick("#end-transfer", async () => {
  const old = editing;
  if (!old) return;
  await change(
    () => api.deleteTransfer(spaceId(), old),
    () => go(`transfer/${old.id}`),
  );
  await go("transfers");
  showSaved("transfers.ended");
});

onForget(() => {
  editing = undefined;
  proposed = undefined;
  asked++;
  body.hidden = true;
  form.reset();
  for (const name of ["from_id", "to_id"]) field(form, name).replaceChildren();
  for (const name of lists) list(name).replaceChildren();
  for (const name of ["total", "accounts", "unplaced", "range"]) area(name).replaceChildren();
  setText("#transfer-changed", "");
});
