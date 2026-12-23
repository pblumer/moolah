// Rules that suggest a category, a counterparty and tags, and what pages say
// about suggestions.

import { decimals, formatDecimal, parseAmount } from "./amount.ts";
import { ApiError, api, type Category, type Rule, type RuleInput, type Suggestion } from "./api.ts";
import { describeCurrencies } from "./choices.ts";
import {
  allowChanges,
  belongsTo,
  change,
  field,
  item,
  load,
  locale,
  moment,
  phrase,
  spaceId,
  text,
  translated,
} from "./content.ts";
import { suggestLabels } from "./labels.ts";
import { accountName, categoryName, loadNames, type Names } from "./names.ts";
import { askAgain, find, onClick, onSubmit, render, run, showSaved, value } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { currentSpace, mayPost, onForget } from "./spaces.ts";

const form = find<HTMLFormElement>("#rule-form");
const list = find<HTMLElement>("#rules");
const confirmDelete = find<HTMLElement>("#confirm-delete-rule");

let editing: Rule | undefined;
let operation = "";
/** What a new rule starts with, and the page to return to. */
let start: { rule: Partial<RuleInput>; back: string } | undefined;

export function describeRuleCurrencies(language: string, currencies: readonly string[]): void {
  describeCurrencies(field(form, "currency"), language, currencies);
}

/** Opens the form for a new rule. Nothing is stored until the person saves it. */
export async function proposeRule(rule: Partial<RuleInput>, back: string): Promise<void> {
  start = { rule, back };
  await go("rule/new");
}

/** Categories to choose from, without those that collect what has none. */
export function categoryOptions(names: Names, type?: Category["type"], current = ""): HTMLOptionElement[] {
  return [...names.categories.values()]
    .filter(
      (one) => (!type || one.type === type) && (!one.closed || one.id === current) && !one.uncategorized,
    )
    .map((one) => new Option(categoryName(names, one.id), one.id))
    .toSorted((a, b) => a.text.localeCompare(b.text, document.documentElement.lang));
}

const join = (parts: Node[]) => parts.flatMap((part, index) => (index > 0 ? [" · ", part] : [part]));

function conditions(names: Names, rule: Rule): (Node | string)[] {
  const parts: Node[] = [];
  if (rule.counterparty) parts.push(phrase("span", "rule.if_counterparty", { pattern: rule.counterparty }));
  if (rule.text) parts.push(phrase("span", "rule.if_text", { pattern: rule.text }));
  const limit = (amount: string) => `${rule.currency} ${formatDecimal(amount, locale())}`;
  if (rule.min) parts.push(phrase("span", "rule.if_min", { amount: limit(rule.min) }));
  if (rule.max) parts.push(phrase("span", "rule.if_max", { amount: limit(rule.max) }));
  if (rule.account_id)
    parts.push(phrase("span", "rule.if_account", { account: accountName(names, rule.account_id) }));
  return join(parts);
}

const results = (category: string, counterparty = "", tags: readonly string[] = []) =>
  [category, counterparty, ...tags.map((tag) => `#${tag}`)].filter(Boolean).join(" · ");

/** Says why something is suggested: the rule, or the numbers. */
export function explain(
  names: Names,
  rules: readonly Rule[],
  one: Suggestion,
  withRule = true,
): HTMLElement[] {
  const out: HTMLElement[] = [];
  const line = (...content: (Node | string)[]) => {
    const entry = text("p", "", "hint");
    entry.append(...content);
    out.push(entry);
  };
  const rule = rules.find(({ id }) => id === one.rule_id);
  if (rule && withRule) {
    const link = document.createElement("a");
    link.href = `#/rule/${rule.id}`;
    link.append(...conditions(names, rule));
    const category = one.by_rule && one.category_id ? categoryName(names, one.category_id) : "";
    line(
      translated("span", "rule.applies"),
      " ",
      link,
      ` → ${results(category, one.counterparty, one.tags)}`,
    );
  }
  if (one.category_id && !one.by_rule)
    line(
      phrase("span", "rule.frequent", {
        category: categoryName(names, one.category_id),
        count: one.count ?? 0,
        total: one.total ?? 0,
      }),
    );
  if (withRule && one.other_rule_ids.length > 0)
    line(phrase("span", "rule.others", { count: one.other_rule_ids.length }));
  return out;
}

// The list

async function show(all: Rule[], names: Names): Promise<void> {
  const changeable = mayPost(currentSpace());
  list.replaceChildren(
    ...all.map((rule, index) => {
      const entry = changeable ? item(`rule/${rule.id}`, "") : document.createElement("li");
      const name = entry.querySelector("a") ?? entry;
      name.append(...conditions(names, rule));
      const about = text(
        "span",
        `→ ${results(categoryName(names, rule.category_id), rule.set_counterparty, rule.tags)}`,
        "hint",
      );
      if (!rule.enabled) about.append(" · ", translated("strong", "rule.off"));
      entry.append(about);
      if (changeable && all.length > 1) {
        const order = text("span", "", "order");
        for (const [step, key] of [
          [-1, "rule.earlier"],
          [1, "rule.later"],
        ] as const) {
          const button = document.createElement("button");
          button.type = "button";
          button.className = "secondary";
          button.textContent = step < 0 ? "↑" : "↓";
          button.dataset["i18nLabel"] = key;
          button.disabled = index + step < 0 || index + step >= all.length;
          button.addEventListener("click", () => void run(() => move(all, names, index, step)));
          order.append(button);
        }
        entry.append(order);
        belongsTo(entry, [name]);
      }
      return entry;
    }),
  );
  find<HTMLElement>("#no-rules").hidden = all.length > 0;
  allowChanges();
  render();
}

async function move(all: Rule[], names: Names, index: number, step: number): Promise<void> {
  const ids = all.map(({ id }) => id);
  ids.splice(index + step, 0, ...ids.splice(index, 1));
  const ordered = await change(
    () => load((space) => api.orderRules(space, ids)),
    () => go("rules"),
  );
  if (!ordered) return;
  await show(ordered, names);
  const buttons = list.children[index + step]?.querySelectorAll<HTMLButtonElement>(".order button");
  const same = buttons?.[step < 0 ? 0 : 1];
  (same?.disabled ? buttons?.[step < 0 ? 1 : 0] : same)?.focus();
}

onPage("rules", async () => {
  list.replaceChildren();
  start = undefined;
  const names = await loadNames();
  const all = await load(api.rules);
  if (names && all) await show(all, names);
});

// The form

const input = (name: string) => field<HTMLInputElement>(form, name);

function option(key: string): HTMLOptionElement {
  const one = translated("option", key) as HTMLOptionElement;
  one.value = "";
  return one;
}

/** The ID is "new" or that of a rule. */
onPage("rule", async (id) => {
  form.hidden = true;
  editing = undefined;
  if (id !== "new") start = undefined;
  const proposed = start?.rule;
  const names = await loadNames();
  const all = await load(api.rules);
  await suggestLabels();
  if (!names || !all) return;
  editing = all.find((rule) => rule.id === id);
  if (id !== "new" && !editing) {
    await go("rules");
    throw new ApiError("rule_not_found");
  }
  const rule = editing ?? proposed;
  form.reset();
  operation = crypto.randomUUID();
  const accounts = [...names.accounts.values()].filter((one) => !one.closed || one.id === rule?.account_id);
  field(form, "account_id").replaceChildren(
    option("rule.any_account"),
    ...accounts.map((one) => new Option(one.name, one.id)),
  );
  const group = (type: Category["type"]) => {
    const element = document.createElement("optgroup");
    element.dataset["i18nLabel"] = `category.${type}`;
    element.append(...categoryOptions(names, type, rule?.category_id));
    return element;
  };
  field(form, "category_id").replaceChildren(option("rule.no_category"), group("expense"), group("income"));
  for (const name of ["counterparty", "text", "account_id", "category_id", "set_counterparty"] as const)
    input(name).value = rule?.[name] ?? "";
  for (const name of ["min", "max"] as const) input(name).value = rule?.[name] ?? "";
  input("currency").value = rule?.currency || (currentSpace()?.currency ?? "");
  input("tags").value = rule?.tags?.join(", ") ?? "";
  input("enabled").checked = editing?.enabled ?? true;
  find<HTMLElement>("#rule-title").dataset["i18n"] = editing ? "rule.change" : "rule.new";
  const about = find<HTMLElement>("#rule-changed");
  about.hidden = !editing;
  if (editing)
    about.replaceChildren(
      phrase("span", "rule.changed", { person: editing.changed_by, date: moment(editing.changed_at) }),
    );
  find<HTMLElement>("#rule-actions").hidden = !editing;
  confirmDelete.hidden = true;
  render();
  form.hidden = !mayPost(currentSpace());
});

function read(): RuleInput {
  const currency = value(form, "currency");
  const limit = (name: string) => {
    const entered = value(form, name).trim();
    const amount = entered ? parseAmount(entered, decimals(currency)) : "";
    if (amount === undefined) throw new ApiError("amount_unclear");
    return amount;
  };
  return {
    enabled: input("enabled").checked,
    counterparty: value(form, "counterparty"),
    text: value(form, "text"),
    min: limit("min"),
    max: limit("max"),
    currency,
    account_id: value(form, "account_id"),
    category_id: value(form, "category_id"),
    set_counterparty: value(form, "set_counterparty"),
    tags: value(form, "tags")
      .split(",")
      .map((tag) => tag.trim())
      .filter(Boolean),
  };
}

onSubmit(form, async () => {
  const old = editing;
  const rule = read();
  const back = start?.back ?? "rules";
  if (old)
    await change(
      () => api.changeRule(spaceId(), old, rule),
      () => go(`rule/${old.id}`),
    );
  else await api.addRule(spaceId(), operation, rule);
  await go(back);
  showSaved("settings.saved");
});

onClick("#delete-rule", async () => {
  askAgain(confirmDelete);
});
onClick("#confirm-delete-rule", async () => {
  const old = editing;
  if (!old) return;
  await change(
    () => api.deleteRule(spaceId(), old),
    () => go(`rule/${old.id}`),
  );
  await go("rules");
  showSaved("rule.deleted");
});

onForget(() => {
  editing = undefined;
  start = undefined;
  form.reset();
  for (const name of ["account_id", "category_id"]) field(form, name).replaceChildren();
  list.replaceChildren();
  find<HTMLElement>("#rule-changed").replaceChildren();
});
