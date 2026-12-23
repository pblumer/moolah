// Finds transactions of the current space. The filters stay in the page and
// not in its address, because the browser would keep that in its history.

import { decimals, negate, parseAmount } from "./amount.ts";
import { ApiError, api, type Transaction } from "./api.ts";
import { allowChanges, day, field, focusRow, load, money, setMessage, text } from "./content.ts";
import { suggestLabels } from "./labels.ts";
import { accountName, categoryName, loadNames, type Names, noNames } from "./names.ts";
import { find, onClick, onSubmit, render } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { onForget } from "./spaces.ts";
import { row } from "./transactions.ts";

const form = find<HTMLFormElement>("#search-form");
const found = find<HTMLElement>("#found");
const more = find<HTMLButtonElement>("#more-found");

let names: Names = noNames();
let query: Record<string, string> = {};
let next = "";
let searches = 0;
let proposed: Record<string, string> | undefined;

/** Opens the page with these filters only. */
export async function proposeSearch(filters: Record<string, string>): Promise<void> {
  proposed = filters;
  await go("search");
}

/** Keeps the choice if it still exists. */
function fill(name: string, options: HTMLOptionElement[]): void {
  const select = field(form, name);
  const chosen = select.value;
  const any = new Option("", "");
  any.dataset["i18n"] = "search.any";
  select.replaceChildren(any, ...options);
  select.value = options.some(({ value }) => value === chosen) ? chosen : "";
}

const byText = (a: HTMLOptionElement, b: HTMLOptionElement) =>
  a.text.localeCompare(b.text, document.documentElement.lang);

function readQuery(): Record<string, string> {
  const currencies = [...names.accounts.values()].map(({ currency }) => decimals(currency));
  const out: Record<string, string> = {};
  for (const [name, content] of new FormData(form)) {
    const entered = String(content).trim();
    if (!entered) continue;
    const limit = name === "min" || name === "max";
    const read = limit ? parseAmount(entered, Math.max(2, ...currencies)) : entered;
    if (read === undefined) throw new ApiError("amount_unclear");
    out[name] = read;
  }
  return out;
}

function amount(one: Transaction): HTMLElement {
  const arrives = one.kind === "income" || one.kind === "refund" || one.kind === "received";
  const leaves = one.kind === "expense" || one.kind === "sent";
  const shown = money(leaves ? negate(one.amount) : one.amount, one.currency);
  return text("span", arrives ? `+${shown}` : shown, arrives ? "amount arriving" : "amount");
}

async function showFound(): Promise<void> {
  const started = searches;
  const after = next;
  const page = await load((space) => api.search(space, after ? { ...query, after } : query));
  if (!page || started !== searches) return;
  if (!after) found.replaceChildren();
  const before = found.childElementCount;
  for (const one of page.transactions) {
    const about = text("span", `${day(one.date)} · ${accountName(names, one.account_id)}`, "hint");
    found.append(row(names, one, one.account_id, amount(one), about));
  }
  next = page.next ?? "";
  more.hidden = !next;
  const count = found.childElementCount;
  const all = Object.keys(query).length === 0;
  find<HTMLElement>("#none-found").hidden = count > 0 || all;
  find<HTMLElement>("#nothing-recorded").hidden = count > 0 || !all;
  const key = count === 1 ? "search.one" : next ? "search.first" : "search.count";
  setMessage("#found-count", count === 0 && all ? "" : key, { count: String(count) });
  allowChanges();
  render();
  if (after) focusRow(found, before);
}

async function search(): Promise<void> {
  query = readQuery();
  searches++;
  next = "";
  await showFound();
}

onPage("search", async () => {
  const loaded = await loadNames();
  const tags = await suggestLabels();
  if (!loaded) return;
  names = loaded;
  fill("account", [...names.accounts.values()].map((one) => new Option(one.name, one.id)).sort(byText));
  fill(
    "category",
    [...names.categories.values()].map((one) => new Option(categoryName(names, one.id), one.id)).sort(byText),
  );
  fill(
    "tag",
    tags.map((tag) => new Option(tag, tag)),
  );
  if (proposed) {
    form.reset();
    for (const [name, content] of Object.entries(proposed)) field(form, name).value = content;
    find<HTMLDetailsElement>("#search-filters").open = true;
    proposed = undefined;
  }
  await search();
});

onSubmit(form, search);
onClick("#more-found", showFound);
onClick("#reset-search", async () => {
  form.reset();
  await search();
});

onForget(() => {
  searches++;
  names = noNames();
  query = {};
  proposed = undefined;
  next = "";
  setMessage("#found-count", "");
  form.reset();
  for (const name of ["account", "category", "tag"]) field(form, name).replaceChildren();
  found.replaceChildren();
});
