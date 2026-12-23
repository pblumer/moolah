// Booked expenses and income that still need a category.

import { negate } from "./amount.ts";
import { api, type InboxItem, type Rule } from "./api.ts";
import {
  allowChanges,
  belongsTo,
  change,
  day,
  focusRow,
  load,
  money,
  spaceId,
  text,
  translated,
} from "./content.ts";
import { accountName, loadNames, type Names } from "./names.ts";
import { find, onClick, render, run, showSaved } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { categoryOptions, explain, proposeRule } from "./rules.ts";
import { currentSpace, mayPost, onForget } from "./spaces.ts";

const list = find<HTMLElement>("#inbox");
const more = find<HTMLElement>("#more-inbox");
const button = find<HTMLButtonElement>("#save-inbox");

/** The transactions on the page with the fields for their categories. */
let shown: { one: InboxItem; select: HTMLSelectElement }[] = [];
let next = "";
let operation = "";
let visited = 0;

const chosen = () => shown.filter(({ select }) => select.value !== "");

function describe(): void {
  button.dataset["i18n"] = "inbox.save";
  button.dataset["i18nValues"] = JSON.stringify({ count: chosen().length });
  button.hidden = shown.length === 0 || !mayPost(currentSpace());
  button.disabled = chosen().length === 0;
  render();
}

function row(names: Names, rules: readonly Rule[], one: InboxItem): HTMLLIElement {
  const entry = document.createElement("li");
  const { counterparty = "", note = "" } = one.labels ?? {};
  const open = one.parts.find((part) => names.categories.get(part.category_id)?.uncategorized);
  const amount = open?.amount ?? one.amount;
  const title = document.createElement("strong");
  const link = document.createElement("a");
  link.href = `#/transaction/${one.id}`;
  link.append(counterparty || note || translated("span", `transaction.${one.kind}`));
  title.append(link);
  const about = [
    text("span", `${day(one.date)} · ${accountName(names, one.account_id)}`, "hint"),
    text("span", money(one.kind === "expense" ? negate(amount) : amount, one.currency), "amount"),
    title,
  ];
  entry.append(...about);
  if (counterparty && note) entry.append(text("p", note, "hint"));
  // Only the category is corrected here, not the labels.
  const { suggestion } = one;
  if (suggestion?.category_id)
    entry.append(...explain(names, rules, { ...suggestion, counterparty: "", tags: [] }, suggestion.by_rule));
  if (!mayPost(currentSpace())) return entry;

  const select = document.createElement("select");
  select.name = "category";
  const none = translated("option", "import.uncategorized") as HTMLOptionElement;
  none.value = "";
  select.append(none, ...categoryOptions(names, one.kind === "income" ? "income" : "expense"));
  select.value = one.suggestion?.category_id ?? "";
  const label = document.createElement("label");
  label.append(translated("span", "field.category"), select);
  const propose = translated("button", "rule.propose") as HTMLButtonElement;
  propose.type = "button";
  propose.className = "secondary";
  propose.hidden = true;
  propose.addEventListener(
    "click",
    () =>
      void run(() =>
        proposeRule(
          {
            counterparty: counterparty,
            text: counterparty ? "" : note.slice(0, 100),
            category_id: select.value,
          },
          "inbox",
        ),
      ),
  );
  select.addEventListener("change", () => {
    operation = crypto.randomUUID();
    propose.hidden =
      !select.value || (one.suggestion?.by_rule && one.suggestion.category_id === select.value) === true;
    describe();
  });
  const area = text("div", "", "pair");
  area.append(label, propose);
  entry.append(area);
  if (currentSpace()?.model_address && !one.suggestion?.category_id) entry.append(...askModel(one, select));
  belongsTo(entry, about);
  shown.push({ one, select });
  return entry;
}

/** A button that asks the model of the space and only preselects its answer. */
function askModel(one: InboxItem, select: HTMLSelectElement): HTMLElement[] {
  const ask = translated("button", "inbox.ask_model") as HTMLButtonElement;
  ask.type = "button";
  ask.className = "secondary";
  const said = text("p", "", "hint");
  said.setAttribute("role", "status");
  ask.addEventListener(
    "click",
    () =>
      void run(async () => {
        ask.disabled = true;
        try {
          const { outcome, category_id = "" } = await api.askModel(spaceId(), one.id);
          const known = [...select.options].some((option) => option.value === category_id);
          const shown =
            outcome === "suggested" && known ? "suggested" : outcome === "suggested" ? "none" : outcome;
          if (shown === "suggested") {
            select.value = category_id;
            select.dispatchEvent(new Event("change"));
          }
          said.dataset["i18n"] = `inbox.model_${shown}`;
          render();
        } finally {
          ask.disabled = false;
        }
      }),
  );
  return [ask, said];
}

async function add(): Promise<void> {
  const started = visited;
  const names = await loadNames();
  const rules = await load(api.rules);
  if (!names || !rules) return;
  // A page can be empty although more follow.
  const before = list.childElementCount;
  do {
    const after = next;
    const page = await load((space) => api.inbox(space, after));
    if (!page || started !== visited) return;
    list.append(...page.transactions.map((one) => row(names, rules, one)));
    next = page.next ?? "";
  } while (next && list.childElementCount === before);
  more.hidden = !next;
  find<HTMLElement>("#inbox-empty").hidden = list.childElementCount > 0;
  allowChanges();
  describe();
  if (before > 0) focusRow(list, before);
}

function forget(): void {
  visited++;
  shown = [];
  next = "";
  operation = crypto.randomUUID();
  list.replaceChildren();
  more.hidden = true;
  button.hidden = true;
  find<HTMLElement>("#inbox-empty").hidden = true;
}

onPage("inbox", async () => {
  forget();
  await add();
});
onClick("#more-inbox", add);
onClick("#save-inbox", async () => {
  const choices = chosen().map(({ one, select }) => ({
    transaction_id: one.id,
    version: one.version,
    category_id: select.value,
  }));
  if (choices.length === 0) return;
  // The server takes at most 200; each command is complete in itself.
  for (let i = 0; i < choices.length; i += 200)
    await change(
      () => api.categorize(spaceId(), i === 0 ? operation : crypto.randomUUID(), choices.slice(i, i + 200)),
      () => go("inbox"),
    );
  await go("inbox");
  showSaved("settings.saved");
});

onForget(forget);
