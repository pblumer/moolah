// Pages for accounts and categories of the current space.

import { decimals, formatAmount, negate, parseAmount, regional } from "./amount.ts";
import { type Account, ApiError, api, type Category } from "./api.ts";
import { describeCurrencies } from "./choices.ts";
import { find, onClick, onSubmit, render, showSaved, value } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { currentSpace, onForget } from "./spaces.ts";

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

function field<T extends HTMLElement = HTMLSelectElement>(form: HTMLFormElement, name: string): T {
  return form.elements.namedItem(name) as unknown as T;
}

function setText(selector: string, text: string): void {
  find<HTMLElement>(selector).textContent = text;
}

function translated(tag: string, key: string): HTMLElement {
  const element = document.createElement(tag);
  element.dataset["i18n"] = key;
  return element;
}

function money(amount: string, currency: string): string {
  return formatAmount(amount, currency, regional(document.documentElement.lang, navigator.languages));
}

/** Loads something of the current space; nothing if the space has changed meanwhile. */
async function load<T>(request: (spaceId: string) => Promise<T>): Promise<T | undefined> {
  const id = currentSpace()?.id;
  if (!id) return undefined;
  const result = await request(id);
  return currentSpace()?.id === id ? result : undefined;
}

function spaceId(): string {
  const space = currentSpace();
  if (!space) throw new ApiError("space_not_found");
  return space.id;
}

/** Only owners and editors can change something. */
function allowChanges(): void {
  const allowed = currentSpace()?.role !== "viewer";
  for (const element of document.querySelectorAll<HTMLElement>("[data-change]")) element.hidden = !allowed;
}

function item(path: string, name: string): HTMLLIElement {
  const entry = document.createElement("li");
  const link = document.createElement("a");
  link.href = `#/${path}`;
  link.textContent = name;
  entry.append(link);
  return entry;
}

// Accounts

onPage("overview", async () => {
  const accounts = await load(api.accounts);
  if (!accounts) return;
  const open = find<HTMLElement>("#accounts");
  const closed = find<HTMLElement>("#closed-accounts");
  open.replaceChildren();
  closed.replaceChildren();
  for (const one of accounts) {
    const entry = item(`account/${one.id}`, one.name);
    const kind = translated("span", `account.${one.kind}`);
    const balance = document.createElement("span");
    balance.className = "amount";
    balance.textContent = money(one.balance, one.currency);
    entry.append(kind, balance);
    (one.closed ? closed : open).append(entry);
  }
  find<HTMLElement>("#no-accounts").hidden = open.childElementCount > 0;
  find<HTMLElement>("#closed").hidden = closed.childElementCount === 0;
  allowChanges();
  render();
});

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
  const now = new Date();
  const local = [now.getFullYear(), now.getMonth() + 1, now.getDate()];
  field<HTMLInputElement>(newAccount, "opening_date").value = local
    .map((part) => String(part).padStart(2, "0"))
    .join("-");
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
  for (const name of ["name", "institution", "reference"] as const) {
    field<HTMLInputElement>(editAccount, name).value = shown[name];
  }
  find<HTMLElement>("#account-closed").hidden = !shown.closed;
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
onPage("account", loadAccount);

/** Runs a change. If somebody else was faster, shows the current values. */
async function change<T>(request: () => Promise<T>, reload: () => Promise<void>): Promise<T> {
  try {
    return await request();
  } catch (error) {
    if (error instanceof ApiError && error.code === "changed_meanwhile") await reload();
    throw error;
  }
}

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
      find<HTMLElement>("#confirm-close").hidden = false;
    }
    throw error;
  }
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
  for (const id of ["account-title", "account-balance", "category-title"]) setText(`#${id}`, "");
  field(newCategory, "parent_id").replaceChildren();
});
