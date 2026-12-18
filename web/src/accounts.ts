// Pages for accounts and categories of the current space.

import { decimals, negate, parseAmount } from "./amount.ts";
import { type Account, ApiError, api, type Category } from "./api.ts";
import { describeCurrencies } from "./choices.ts";
import {
  allowChanges,
  change,
  field,
  item,
  load,
  money,
  setText,
  spaceId,
  today,
  translated,
} from "./content.ts";
import { find, onClick, onSubmit, render, showSaved, value } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { describeUse } from "./rates.ts";
import { currentSpace, onForget } from "./spaces.ts";
import { showTransactions } from "./transactions.ts";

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

onPage("overview", async () => {
  const worthArea = find<HTMLElement>("#worth");
  const open = find<HTMLElement>("#accounts");
  const closed = find<HTMLElement>("#closed-accounts");
  // The accounts of the last space must not appear under the name of this one.
  worthArea.hidden = true;
  open.replaceChildren();
  closed.replaceChildren();
  const loaded = await load((space) => Promise.all([api.accounts(space), api.worth(space)]));
  if (!loaded) return;
  const [accounts, worth] = loaded;
  open.replaceChildren();
  closed.replaceChildren();
  for (const one of accounts) {
    const entry = item(`account/${one.id}`, one.name);
    const kind = translated("span", `account.${one.kind}`);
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
  worthArea.hidden = accounts.length === 0;
  setText("#worth-total", money(worth.total, worth.currency));
  const uses = find<HTMLElement>("#worth-rates");
  uses.replaceChildren();
  if (accounts.some((one) => one.currency !== worth.currency))
    describeUse(uses, worth.rates, worth.unconverted.length > 0);
  find<HTMLElement>("#no-accounts").hidden = open.childElementCount > 0;
  find<HTMLElement>("#record").hidden = open.childElementCount === 0;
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
  for (const name of ["name", "institution", "reference"] as const) {
    field<HTMLInputElement>(editAccount, name).value = shown[name];
  }
  find<HTMLElement>("#account-closed").hidden = !shown.closed;
  find<HTMLElement>("#account-record").hidden = shown.closed;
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
  if (account) await showTransactions(account.id);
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
  for (const id of ["account-title", "account-balance", "category-title", "worth-total"])
    setText(`#${id}`, "");
  field(newCategory, "parent_id").replaceChildren();
});
