// Saving goals. A goal counts the whole balance of one account or amounts that
// a person assigns; the server calculates the progress. Assigning is not a
// transaction, so nothing here changes a balance or an expense.

import { addAmounts, decimals, negate, parseAmount } from "./amount.ts";
import { type Account, api, type Goal, type GoalInput, type Goals } from "./api.ts";
import {
  allowChanges,
  change,
  day,
  load,
  money,
  phrase,
  spaceId,
  text,
  today,
  translated,
} from "./content.ts";
import { accountName, loadNames, type Names } from "./names.ts";
import { askAgain, find, onClick, onSubmit, render, showSaved } from "./page.ts";
import { go, onPage } from "./pages.ts";

const area = (name: string) => find<HTMLElement>(`#goals-${name}`);
const form = find<HTMLFormElement>("#goal-form");
const parts = find<HTMLOListElement>("#goal-parts");
const field = <T extends HTMLElement>(within: Element, name: string) =>
  within.querySelector(`[name="${name}"]`) as T;

let names: Names | undefined;
let editing: Goal | undefined;
let operation = "";

/** Accounts that can count for a goal in a currency. */
function saving(currency: string, current = ""): HTMLOptionElement[] {
  const all = [...(names?.accounts.values() ?? [])] as Account[];
  return all
    .filter(
      (a) =>
        (a.kind === "bank" || a.kind === "cash") &&
        a.currency === currency &&
        (!a.closed || a.id === current),
    )
    .map((a) => new Option(a.name, a.id));
}

function describe(one: Goal): HTMLElement {
  const entry = document.createElement("li");
  const link = document.createElement("a");
  link.href = `#/goal/${one.id}`;
  link.append(text("strong", one.name));
  const progress = document.createElement("progress");
  progress.max = Number(one.amount);
  progress.value = Math.min(Number(one.saved), Number(one.amount)); // only drawn, never calculated with
  progress.setAttribute("aria-hidden", "true");
  const saved = phrase("p", "goal.saved", {
    saved: money(one.saved, one.currency),
    amount: money(one.amount, one.currency),
  });
  entry.append(link, saved, progress);
  if (one.missing.replace(/[-0.]/g, "") === "") entry.append(translated("p", "goal.reached"));
  else if (one.per_month !== null)
    entry.append(
      phrase("p", "goal.per_month", {
        missing: money(one.missing, one.currency),
        amount: money(one.per_month, one.currency),
        date: day(one.due),
        months: one.months,
      }),
    );
  else entry.append(phrase("p", "goal.missing", { missing: money(one.missing, one.currency) }));
  const source = names
    ? one.account_id
      ? phrase("p", "goal.from_account", { account: accountName(names, one.account_id) })
      : one.parts.length === 0
        ? translated("p", "goal.nothing_assigned")
        : phrase("p", "goal.from_parts", {
            parts: one.parts
              .map((p) => `${accountName(names as Names, p.account_id)} ${money(p.amount, one.currency)}`)
              .join(", "),
          })
    : text("p", "");
  source.className = "hint";
  entry.append(source);
  return entry;
}

function term(key: string, amount: string, currency: string): HTMLElement {
  const pair = document.createElement("div");
  pair.append(translated("dt", key), text("dd", money(amount, currency)));
  return pair;
}

function show(all: Goals): void {
  const c = all.currency;
  area("over").replaceChildren(
    ...all.over.map((one) => {
      const notice = phrase("p", "goal.over", {
        account: names ? accountName(names, one.account_id) : "",
        assigned: money(one.assigned, c),
        balance: money(one.balance, c),
      });
      notice.className = "notice";
      return notice;
    }),
  );
  area("sums").replaceChildren(
    term("goal.money", all.money, c),
    term("goal.reserved", negate(all.reserved), c),
    term("goal.in_goals", negate(all.assigned), c),
    term("goal.free", all.free, c),
  );
  const month = area("month");
  month.hidden = all.per_month.replace(/[-0.]/g, "") === "";
  if (!month.hidden) {
    const values = { need: money(all.per_month, c), left: money(all.left ?? "0", c) };
    const enough =
      all.left !== null && !addAmounts([all.left, negate(all.per_month)], decimals(c)).startsWith("-");
    month.replaceChildren(
      all.left === null
        ? phrase("span", "goal.need", values)
        : phrase("span", enough ? `goal.enough_${all.estimate}` : `goal.short_${all.estimate}`, values),
    );
  }
  area("none").hidden = all.goals.length > 0;
  area("list").replaceChildren(...all.goals.map(describe));
  allowChanges();
  render();
}

onPage("goals", async () => {
  area("list").replaceChildren();
  const answer = await load(async (space) => {
    const [loaded, goals] = await Promise.all([loadNames(), api.goals(space, today())]);
    return { loaded, goals };
  });
  if (!answer?.loaded) return;
  names = answer.loaded;
  show(answer.goals);
});

function adjust(): void {
  const whole =
    field<HTMLInputElement>(form, "how").form?.querySelector<HTMLInputElement>("[name=how]:checked")
      ?.value !== "parts";
  find<HTMLElement>("#goal-whole").hidden = !whole;
  field<HTMLSelectElement>(form, "account_id").required = whole;
  find<HTMLElement>("#goal-parts-area").hidden = whole;
  for (const select of parts.querySelectorAll("select")) select.required = !whole;
  for (const input of parts.querySelectorAll("input")) input.required = !whole;
  for (const [index, group] of parts.querySelectorAll("fieldset").entries()) {
    group.dataset["i18nLabel"] = "transaction.part";
    group.dataset["i18nValues"] = JSON.stringify({ number: String(index + 1) });
  }
  render();
}

function fillAccounts(): void {
  const currency = field<HTMLSelectElement>(form, "currency").value;
  const whole = field<HTMLSelectElement>(form, "account_id");
  const chosen = whole.value;
  whole.replaceChildren(new Option("", ""), ...saving(currency, chosen));
  whole.value = chosen;
  for (const select of parts.querySelectorAll("select")) {
    const before = select.value;
    select.replaceChildren(new Option("", ""), ...saving(currency, before));
    select.value = before;
  }
}

function addPart(part?: { account_id: string; amount: string }): void {
  const entry = find<HTMLTemplateElement>("#goal-part").content.firstElementChild?.cloneNode(
    true,
  ) as HTMLElement;
  parts.append(entry);
  fillAccounts();
  if (part) {
    field<HTMLSelectElement>(entry, "part_account").value = part.account_id;
    field<HTMLInputElement>(entry, "part_amount").value = part.amount;
  }
  entry.querySelector("button")?.addEventListener("click", () => {
    entry.remove();
    adjust();
    find<HTMLButtonElement>("#goal-add-part").focus();
  });
  adjust();
}

onPage("goal", async (id) => {
  editing = undefined;
  operation = crypto.randomUUID();
  parts.replaceChildren();
  form.reset();
  find<HTMLElement>("#confirm-delete-goal").hidden = true;
  const answer = await load(async (space) => {
    const [loaded, goals] = await Promise.all([loadNames(), api.goals(space, today())]);
    return { loaded, goals };
  });
  if (!answer?.loaded) return;
  names = answer.loaded;
  editing = answer.goals.goals.find((one) => one.id === id);
  const currencies = new Set([answer.goals.currency]);
  for (const a of names.accounts.values())
    if (a.kind === "bank" || a.kind === "cash") currencies.add(a.currency);
  if (editing) currencies.add(editing.currency);
  const currency = field<HTMLSelectElement>(form, "currency");
  currency.replaceChildren(...[...currencies].sort().map((one) => new Option(one, one)));
  currency.value = editing?.currency ?? answer.goals.currency;
  find<HTMLElement>("#goal-title").replaceChildren(
    editing ? text("span", editing.name) : translated("span", "goal.new"),
  );
  field<HTMLInputElement>(form, "name").value = editing?.name ?? "";
  field<HTMLInputElement>(form, "amount").value = editing?.amount ?? "";
  field<HTMLInputElement>(form, "due").value = editing?.due ?? "";
  fillAccounts();
  field<HTMLSelectElement>(form, "account_id").value = editing?.account_id ?? "";
  const byHand = editing !== undefined && !editing.account_id;
  form.querySelector<HTMLInputElement>(`[name=how][value=${byHand ? "parts" : "whole"}]`)?.click();
  for (const part of editing?.parts ?? []) addPart(part);
  if (parts.children.length === 0) addPart();
  allowChanges();
  find<HTMLElement>("#goal-actions").hidden ||= !editing;
  adjust();
  render();
});

form.addEventListener("change", (event) => {
  const target = event.target as HTMLInputElement;
  if (target.name === "how") adjust();
  if (target.name === "currency") fillAccounts();
});

onClick("#goal-add-part", async () => {
  addPart();
  parts.lastElementChild?.querySelector("select")?.focus();
});

/** What a person entered; undefined after showing why it cannot be saved. */
function read(): GoalInput | undefined {
  const currency = field<HTMLSelectElement>(form, "currency").value;
  const places = decimals(currency);
  const parse = (input: HTMLInputElement) => {
    const amount = parseAmount(input.value, places);
    if (amount === undefined) {
      input.setCustomValidity(" ");
      input.reportValidity();
      input.setCustomValidity("");
    }
    return amount;
  };
  const amount = parse(field<HTMLInputElement>(form, "amount"));
  if (amount === undefined) return undefined;
  const whole = !find<HTMLElement>("#goal-whole").hidden;
  const out: GoalInput = {
    name: field<HTMLInputElement>(form, "name").value,
    amount,
    currency,
    due: field<HTMLInputElement>(form, "due").value,
    account_id: whole ? field<HTMLSelectElement>(form, "account_id").value : "",
    parts: [],
  };
  if (!whole)
    for (const entry of parts.children) {
      const part = parse(field<HTMLInputElement>(entry, "part_amount"));
      if (part === undefined) return undefined;
      out.parts.push({ account_id: field<HTMLSelectElement>(entry, "part_account").value, amount: part });
    }
  return out;
}

onSubmit(form, async () => {
  const input = read();
  if (!input) return;
  if (editing) {
    const { id, version } = editing;
    await change(
      () => api.changeGoal(spaceId(), id, version, input),
      () => go(`goal/${id}`),
    );
  } else await api.addGoal(spaceId(), operation, input);
  showSaved("goal.stored");
  await go("goals");
});

onClick("#delete-goal", async () => {
  askAgain(find("#confirm-delete-goal"));
});

onClick("#confirm-delete-goal", async () => {
  if (!editing) return;
  const { id, version } = editing;
  await change(
    () => api.deleteGoal(spaceId(), id, version),
    () => go(`goal/${id}`),
  );
  showSaved("goal.deleted");
  await go("goals");
});
