// Pages for accounts and categories of the current space.

import { addAmounts, decimals, negate, parseAmount } from "./amount.ts";
import { type Account, ApiError, api, type Category, type Worth, type WorthAt } from "./api.ts";
import { describeCurrencies } from "./choices.ts";
import { showThisBudget } from "./comparison.ts";
import {
  allowChanges,
  change,
  day,
  field,
  icon,
  item,
  load,
  money,
  month,
  rounded,
  setMessage,
  setText,
  spaceId,
  today,
  translated,
} from "./content.ts";
import { shortMonth, showThisMonth } from "./month.ts";
import { mountains } from "./mountains.ts";
import { askAgain, attempt, find, onClick, onSubmit, render, showSaved, value } from "./page.ts";
import { go, onEveryPage, onPage } from "./pages.ts";
import { describeUse } from "./rates.ts";
import { currentSpace, onForget } from "./spaces.ts";
import { showTransactions, whenRecorded } from "./transactions.ts";
import { showUnusualCount } from "./unusual.ts";

const newAccount = find<HTMLFormElement>("#new-account");
const editAccount = find<HTMLFormElement>("#edit-account");
const newCategory = find<HTMLFormElement>("#new-category");
const editCategory = find<HTMLFormElement>("#edit-category");

let account: Account | undefined;
let category: Category | undefined;
let categories: Category[] = [];
// Stays the same until the command succeeded, so that a retry is recognized.
let operation = crypto.randomUUID();

export function describeAccounts(locale: string, currencies: readonly string[]): void {
  describeCurrencies(field(newAccount, "currency"), locale, currencies);
}

// Accounts

const worthArea = find<HTMLElement>("#worth");
const open = find<HTMLElement>("#accounts");
const closed = find<HTMLElement>("#closed-accounts");
const side = find<HTMLElement>("#side-accounts");
const drawWorth = mountains(find("#worth-chart"));

onPage("overview", async () => {
  // The accounts of the last space must not appear under the name of this one.
  worthArea.hidden = true;
  find<HTMLElement>("#no-accounts").hidden = true;
  find<HTMLElement>("#this-month").hidden = true;
  find<HTMLElement>("#this-budget").hidden = true;
  find<HTMLElement>("#unusual-notice").hidden = true;
  open.replaceChildren();
  closed.replaceChildren();
  drawWorth([]);
  const loaded = await load((space) =>
    Promise.all([api.accounts(space), api.worth(space), api.worthHistory(space)]),
  );
  if (!loaded) return;
  const [accounts, worth, history] = loaded;
  open.replaceChildren();
  closed.replaceChildren();
  for (const one of accounts) {
    const entry = item(`account/${one.id}`, one.name);
    entry.prepend(icon(one.kind));
    const kind = translated("span", `account.${one.kind}`);
    kind.className = "hint";
    const balance = document.createElement("span");
    balance.className = "amount";
    balance.textContent = money(one.balance, one.currency);
    entry.append(kind, balance);
    const converted = worth.accounts[one.id];
    if (one.currency !== worth.currency && converted !== undefined) {
      const about = document.createElement("span");
      about.className = "converted hint";
      about.textContent = `≈ ${money(converted, worth.currency)}`;
      entry.append(about);
    }
    (one.closed ? closed : open).append(entry);
  }
  describeWorth(worth, history);
  worthArea.hidden = accounts.length === 0;
  find<HTMLElement>("#no-accounts").hidden = accounts.length > 0;
  const uses = find<HTMLElement>("#worth-rates");
  uses.replaceChildren();
  if (accounts.some((one) => one.currency !== worth.currency))
    describeUse(uses, worth.rates, worth.unconverted.length > 0);
  find<HTMLElement>("#closed").hidden = closed.childElementCount === 0;
  allowChanges();
  render();
  if (accounts.length > 0) await Promise.all([showThisMonth(), showUnusualCount()]);
  await showThisBudget();
});

function describeWorth(worth: Worth, history: readonly WorthAt[]): void {
  setMessage("#worth-date", "worth.on", { date: day(worth.date) });
  setText("#worth-total", money(worth.total, worth.currency));
  find<HTMLElement>("#worth-incomplete").hidden = worth.unconverted.length === 0;
  const before = history.at(-2);
  const change = find<HTMLElement>("#worth-change");
  change.hidden = true;
  if (before?.complete && history.at(-1)?.complete) {
    const difference = addAmounts([worth.total, negate(before.total)], decimals(worth.currency));
    const less = difference.startsWith("-");
    change.hidden = /^[0.]+$/.test(difference);
    setMessage("#worth-change", less ? "worth.less" : "worth.more", {
      amount: money(less ? negate(difference) : difference, worth.currency),
      month: month(before.date.slice(0, 7)),
    });
  }
  const points = history.map(({ date, total }) => ({
    month: shortMonth(date),
    text: rounded(total),
    value: Number(total), // only for the drawing
  }));
  setMessage("#worth-points", points.length > 0 ? "worth.chart" : "", {
    points: points.map((point) => `${point.month} ${point.text}`).join(", "),
  });
  drawWorth(points);
}

// The list beside the pages, only on wide screens

const wide = matchMedia("(min-width: 60rem)");
let listedSpace = "";

async function listAccounts(): Promise<void> {
  const space = currentSpace()?.id ?? "";
  if (space !== listedSpace) side.hidden = true;
  if (!wide.matches) return;
  const loaded = await load((id) => Promise.all([api.accounts(id), api.worth(id)]));
  if (!loaded) return;
  const [accounts, worth] = loaded;
  listedSpace = space;
  side.querySelector("ul")?.replaceChildren(
    ...accounts
      .filter((one) => !one.closed)
      .map((one) => {
        const entry = item(`account/${one.id}`, one.name);
        const link = entry.querySelector("a");
        if (link && link.hash === location.hash) link.ariaCurrent = "page";
        const balance = document.createElement("span");
        balance.className = "amount";
        balance.textContent = money(one.balance, one.currency);
        link?.append(balance);
        return entry;
      }),
  );
  setText("#side-total", (worth.unconverted.length > 0 ? "≈ " : "") + money(worth.total, worth.currency));
  side.hidden = accounts.length === 0;
}
onEveryPage(listAccounts);
wide.addEventListener("change", () => void attempt(listAccounts));

function describeOpening(): void {
  const card = field(newAccount, "kind").value === "card";
  find<HTMLElement>("#opening-label").dataset["i18n"] = card ? "field.opening_debt" : "field.opening";
  find<HTMLElement>("#account-number").hidden = field(newAccount, "kind").value === "cash";
  render();
}
field(newAccount, "kind").addEventListener("change", describeOpening);

onPage("new-account", () => {
  newAccount.reset();
  operation = crypto.randomUUID();
  field(newAccount, "currency").value = currentSpace()?.currency ?? "";
  field<HTMLInputElement>(newAccount, "opening_date").value = today();
  describeOpening();
});

onSubmit(newAccount, async () => {
  const kind = value(newAccount, "kind");
  const currency = value(newAccount, "currency");
  const opening = parseAmount(value(newAccount, "opening") || "0", decimals(currency));
  if (opening === undefined) throw new ApiError("amount_unclear");
  const cash = kind === "cash";
  await api.createAccount(spaceId(), {
    operation,
    kind,
    currency,
    name: value(newAccount, "name"),
    institution: cash ? "" : value(newAccount, "institution"),
    reference: cash ? "" : value(newAccount, "reference"),
    opening_balance: kind === "card" ? negate(opening) : opening,
    opening_date: value(newAccount, "opening_date"),
  });
  await go("overview");
  showSaved("account.created");
});

function showAccount(shown: Account): void {
  account = shown;
  setText("#account-title", shown.name);
  setText("#account-balance", money(shown.balance, shown.currency));
  find<HTMLElement>("#account-kind").dataset["i18n"] = `account.${shown.kind}`;
  const details = find<HTMLElement>("#account-details");
  details.replaceChildren(shown.institution ? `, ${shown.institution}` : "");
  if (shown.reference) {
    const number = translated("span", "account.number");
    number.dataset["i18nValues"] = JSON.stringify({ digits: shown.reference });
    details.append(", ", number);
  }
  for (const name of ["name", "institution", "reference"] as const) {
    field<HTMLInputElement>(editAccount, name).value = shown[name];
  }
  find<HTMLElement>("#account-closed").hidden = !shown.closed;
  find<HTMLElement>("#account-record").hidden = shown.closed;
  const importing = find<HTMLAnchorElement>("#account-import");
  importing.href = `#/imports/${shown.id}`;
  importing.hidden = shown.closed;
  find<HTMLElement>("#toggle-account").dataset["i18n"] = shown.closed ? "action.reopen" : "action.close";
  find<HTMLElement>("#confirm-close").hidden = true;
  allowChanges();
  render();
}

async function loadAccount(id: string): Promise<void> {
  account = undefined;
  const accounts = await load(api.accounts);
  if (!accounts) return;
  const found = accounts.find((one) => one.id === id);
  if (!found) {
    await go("overview");
    throw new ApiError("account_not_found");
  }
  showAccount(found);
}
onPage("account", async (id) => {
  find<HTMLDetailsElement>("#account-settings").open = false;
  const body = find<HTMLElement>("#account-body");
  body.hidden = true;
  await loadAccount(id);
  body.hidden = !account;
  if (account) await showTransactions(account);
});
whenRecorded(async () => {
  if (account) await loadAccount(account.id);
  await listAccounts();
});

onSubmit(editAccount, async () => {
  const shown = account;
  if (!shown) return;
  const details = {
    name: value(editAccount, "name"),
    institution: value(editAccount, "institution"),
    reference: value(editAccount, "reference"),
  };
  showAccount(
    await change(
      () => api.updateAccount<Account>(spaceId(), shown, details),
      () => loadAccount(shown.id),
    ),
  );
  await listAccounts();
  showSaved("settings.saved");
});

async function setAccountState(confirmed: boolean): Promise<void> {
  const shown = account;
  if (!shown) return;
  try {
    showAccount(
      await change(
        () => api.setState<Account>(spaceId(), shown, !shown.closed, confirmed),
        () => loadAccount(shown.id),
      ),
    );
  } catch (error) {
    if (error instanceof ApiError && error.code === "account_not_empty") {
      askAgain(find("#confirm-close"));
    }
    throw error;
  }
  await listAccounts();
  showSaved("settings.saved");
}
onClick("#toggle-account", () => setAccountState(false));
onClick("#confirm-close", () => setAccountState(true));

// Categories

function showCategories(loaded: Category[]): void {
  categories = loaded;
  for (const type of ["expense", "income"] as const) {
    const list = find<HTMLElement>(`#${type}-categories`);
    list.replaceChildren();
    const entries = new Map<string, HTMLElement>();
    const ofType = categories.filter((one) => one.type === type);
    // Parents first; within them, archived ones last.
    for (const one of ofType.toSorted(
      (a, b) =>
        Number(Boolean(a.parent_id)) - Number(Boolean(b.parent_id)) || Number(a.closed) - Number(b.closed),
    )) {
      const entry = item(`category/${one.id}`, one.name);
      if (one.closed) entry.append(translated("span", "category.archived"));
      entries.set(one.id, entry);
      const parent = one.parent_id ? entries.get(one.parent_id) : undefined;
      if (!parent) {
        list.append(entry);
        continue;
      }
      const children = parent.querySelector("ul") ?? document.createElement("ul");
      children.append(entry);
      parent.append(children);
    }
  }
  find<HTMLElement>("#starter").hidden = categories.length > 0;
  allowChanges();
  render();
}

onPage("categories", async () => {
  for (const type of ["expense", "income"]) find<HTMLElement>(`#${type}-categories`).replaceChildren();
  const loaded = await load(api.categories);
  if (loaded) showCategories(loaded);
});

onClick("#add-starter", async () => showCategories(await api.addStarterCategories(spaceId())));

function describeParents(): void {
  const type = value(newCategory, "type");
  const parents = categories.filter((one) => one.type === type && !one.parent_id && !one.closed);
  const none = new Option("", "");
  none.dataset["i18n"] = "category.no_parent";
  field(newCategory, "parent_id").replaceChildren(
    none,
    ...parents.map(({ id, name }) => new Option(name, id)),
  );
  render();
}
field(newCategory, "type").addEventListener("change", describeParents);

onPage("new-category", async () => {
  newCategory.reset();
  operation = crypto.randomUUID();
  categories = (await load(api.categories)) ?? [];
  describeParents();
});

onSubmit(newCategory, async () => {
  await api.createCategory(spaceId(), {
    operation,
    type: value(newCategory, "type"),
    name: value(newCategory, "name"),
    parent_id: value(newCategory, "parent_id"),
  });
  await go("categories");
  showSaved("category.created");
});

function showCategory(shown: Category): void {
  category = shown;
  setText("#category-title", shown.name);
  field<HTMLInputElement>(editCategory, "name").value = shown.name;
  find<HTMLElement>("#category-archived").hidden = !shown.closed;
  find<HTMLElement>("#toggle-category").dataset["i18n"] = shown.closed ? "action.restore" : "action.archive";
  allowChanges();
  render();
}

async function loadCategory(id: string): Promise<void> {
  category = undefined;
  const loaded = await load(api.categories);
  if (!loaded) return;
  const found = loaded.find((one) => one.id === id);
  if (!found) {
    await go("categories");
    throw new ApiError("account_not_found");
  }
  showCategory(found);
}
onPage("category", loadCategory);

onSubmit(editCategory, async () => {
  const shown = category;
  if (!shown) return;
  const details = { name: value(editCategory, "name"), institution: "", reference: "" };
  showCategory(
    await change(
      () => api.updateAccount<Category>(spaceId(), shown, details),
      () => loadCategory(shown.id),
    ),
  );
  showSaved("settings.saved");
});

onClick("#toggle-category", async () => {
  const shown = category;
  if (!shown) return;
  showCategory(
    await change(
      () => api.setState<Category>(spaceId(), shown, !shown.closed, false),
      () => loadCategory(shown.id),
    ),
  );
  showSaved("settings.saved");
});

onForget(() => {
  account = undefined;
  category = undefined;
  categories = [];
  for (const id of ["accounts", "closed-accounts", "expense-categories", "income-categories"]) {
    find<HTMLElement>(`#${id}`).replaceChildren();
  }
  side.hidden = true;
  side.querySelector("ul")?.replaceChildren();
  for (const id of [
    "account-title",
    "account-balance",
    "account-details",
    "category-title",
    "worth-total",
    "side-total",
  ])
    setText(`#${id}`, "");
  for (const id of ["worth-date", "worth-change", "worth-points"]) setMessage(`#${id}`, "");
  drawWorth([]);
  field(newCategory, "parent_id").replaceChildren();
});
