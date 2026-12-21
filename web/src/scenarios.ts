// What-if questions about the forecast. Only the changes are stored; the
// server applies them to the current forecast each time and compares. Nothing
// here changes transactions, budgets or recurring payments.

import { addAmounts, decimals, formatDecimal, negate, parseAmount } from "./amount.ts";
import {
  api,
  type Category,
  type Recurring,
  type Scenario,
  type ScenarioChange,
  type ScenarioComparison,
  type ScenarioInput,
} from "./api.ts";
import {
  allowChanges,
  change,
  day,
  item,
  load,
  locale,
  money,
  month,
  phrase,
  spaceId,
  text,
  today,
  translated,
} from "./content.ts";
import { categoryName, loadNames, type Names } from "./names.ts";
import { find, onClick, onSubmit, render, run, showSaved } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { categoryOptions } from "./rules.ts";
import { currentSpace } from "./spaces.ts";

const form = find<HTMLFormElement>("#scenario-form");
const changes = find<HTMLOListElement>("#scenario-changes");
const result = find<HTMLElement>("#scenario-result");
const estimateChoice = find<HTMLElement>("#scenario-estimate");
const kinds = ["once", "regular", "instead", "recurring"] as const;

let names: Names | undefined;
let payments: Recurring[] = [];
let editing: Scenario | undefined;
let compared: ScenarioComparison | undefined;
let operation = "";
/** A copy starts with the changes of another scenario. */
let copied: ScenarioInput | undefined;

const currency = () => currentSpace()?.currency ?? "";
const plain = (amount: string) => formatDecimal(amount, locale());
const field = <T extends HTMLElement>(entry: Element, name: string) =>
  entry.querySelector(`[name="${name}"]`) as T;

function describeChange(one: ScenarioChange): string {
  const what =
    one.kind === "recurring"
      ? (payments.find((p) => p.id === one.recurring_id)?.counterparty ?? "")
      : names
        ? categoryName(names, one.category_id)
        : "";
  const amount = one.amount ? ` ${money(one.amount, currency())}` : "";
  return `${what}${amount} · ${month(one.from)}${one.to ? ` – ${month(one.to)}` : ""}`;
}

/** Shows only the fields that the kind of change needs. */
function adjust(entry: HTMLElement): void {
  const kind = field<HTMLSelectElement>(entry, "kind").value;
  const show = (selector: string, visible: boolean) => {
    for (const element of entry.querySelectorAll<HTMLElement>(selector)) element.hidden = !visible;
  };
  show(".category", kind !== "recurring");
  show(".recurring", kind === "recurring");
  show(".to", kind === "regular" || kind === "recurring");
  show(".to-regular", kind === "regular");
  show(".to-recurring", kind === "recurring");
  for (const one of kinds) show(`.amount-${one}`, kind === one);
  field<HTMLInputElement>(entry, "to").required = kind === "regular";
  field<HTMLInputElement>(entry, "amount").required = kind !== "recurring";
}

function number(): void {
  for (const [index, legend] of [...changes.querySelectorAll("legend")].entries()) {
    legend.replaceChildren(phrase("span", "scenario.change", { number: index + 1 }));
  }
}

function addChange(one?: ScenarioChange): void {
  if (!names) return;
  const entry = find<HTMLTemplateElement>("#scenario-change").content.firstElementChild?.cloneNode(
    true,
  ) as HTMLElement;
  const group = (type: Category["type"]) => {
    const element = document.createElement("optgroup");
    element.dataset["i18nLabel"] = `category.${type}`;
    if (names) element.append(...categoryOptions(names, type, one?.category_id));
    return element;
  };
  field<HTMLSelectElement>(entry, "category_id").replaceChildren(
    new Option("", ""),
    group("expense"),
    group("income"),
  );
  field<HTMLSelectElement>(entry, "recurring_id").replaceChildren(
    new Option("", ""),
    ...payments.map((p) => new Option(`${p.counterparty} · ${money(p.amount, p.currency)}`, p.id)),
  );
  if (one) {
    for (const name of ["kind", "category_id", "recurring_id", "from", "to", "amount", "note"] as const) {
      field<HTMLInputElement>(entry, name).value = one[name];
    }
  } else {
    field<HTMLInputElement>(entry, "from").value = today().slice(0, 7);
  }
  field(entry, "kind").addEventListener("change", () => adjust(entry));
  entry.querySelector("button")?.addEventListener("click", () => {
    entry.remove();
    number();
    field<HTMLElement>(form, "name").focus();
  });
  changes.append(entry);
  adjust(entry);
  number();
  render();
}

/** What a person entered; undefined after showing why it cannot be saved. */
function read(): ScenarioInput | undefined {
  const out: ScenarioInput = { name: field<HTMLInputElement>(form, "name").value, changes: [] };
  for (const entry of changes.children) {
    const kind = field<HTMLSelectElement>(entry, "kind").value as ScenarioChange["kind"];
    const typed = field<HTMLInputElement>(entry, "amount");
    let amount = "";
    if (typed.value.trim() !== "") {
      amount = parseAmount(typed.value, decimals(currency())) ?? "";
      if (!amount) {
        typed.setCustomValidity(" ");
        typed.reportValidity();
        typed.setCustomValidity("");
        return undefined;
      }
    }
    const recurring = kind === "recurring";
    out.changes.push({
      kind,
      category_id: recurring ? "" : field<HTMLSelectElement>(entry, "category_id").value,
      recurring_id: recurring ? field<HTMLSelectElement>(entry, "recurring_id").value : "",
      from: field<HTMLInputElement>(entry, "from").value,
      to: kind === "regular" || recurring ? field<HTMLInputElement>(entry, "to").value : "",
      amount,
      note: field<HTMLInputElement>(entry, "note").value,
    });
  }
  return out;
}

const chosen = () =>
  estimateChoice.querySelector<HTMLInputElement>("input:checked")?.value === "usual" ? "usual" : "planned";

function term(key: string, ...values: (string | HTMLElement)[]): HTMLElement {
  const pair = document.createElement("div");
  const dd = document.createElement("dd");
  dd.append(...values.flatMap((one, i) => (i > 0 ? [" → ", one] : [one])));
  pair.append(translated("dt", key), dd);
  return pair;
}

/** The difference in words, with a sign. */
function difference(before: string, after: string): HTMLElement {
  const by = addAmounts([after, negate(before)], decimals(currency()));
  return text("strong", by.startsWith("-") ? money(by, currency()) : `+${money(by, currency())}`);
}

function showComparison(): void {
  const c = compared;
  if (!c) return;
  const estimate = c[chosen()];
  const sums = find<HTMLElement>("#scenario-sums");
  const table = find<HTMLTableElement>("#scenario-months");
  const possible = estimate?.without != null && estimate.with != null;
  find<HTMLElement>("#scenario-not-possible").hidden = possible;
  find<HTMLElement>("#scenario-draft").hidden = c.planned === null;
  sums.replaceChildren();
  table.replaceChildren();
  find<HTMLElement>("#scenario-range").replaceChildren(
    phrase("span", "forecast.period", { from: month(c.months[0] ?? ""), to: month(c.months.at(-1) ?? "") }),
  );
  if (!estimate?.without || !estimate.with) return;
  const { without, with: after } = estimate;
  sums.append(
    term("scenario.left", money(without.left.total, c.currency), money(after.left.total, c.currency)),
    term(
      "scenario.end",
      money(without.end, c.currency),
      money(after.end, c.currency),
      difference(without.end, after.end),
    ),
    term(
      "scenario.low",
      phrase("span", "scenario.low_on", {
        amount: money(without.low.amount, c.currency),
        date: day(without.low.date),
      }),
      phrase("span", "scenario.low_on", {
        amount: money(after.low.amount, c.currency),
        date: day(after.low.date),
      }),
    ),
  );
  const head = table.createTHead().insertRow();
  for (const key of ["scenario.month", "scenario.without", "scenario.with", "scenario.difference"]) {
    const cell = translated("th", key);
    cell.setAttribute("scope", "col");
    head.append(cell);
  }
  const body = table.createTBody();
  for (const [i, name] of c.months.entries()) {
    const row = body.insertRow();
    const label = text("th", month(name));
    label.setAttribute("scope", "row");
    const before = without.left.amounts[i] ?? "0";
    const now = after.left.amounts[i] ?? "0";
    const by = addAmounts([now, negate(before)], decimals(c.currency));
    row.append(label, text("td", plain(before), "amount"), text("td", plain(now), "amount"));
    row.append(text("td", by.replace(/[-0.]/g, "") === "" ? "" : plain(by), "amount"));
  }
  const caption = table.createCaption();
  caption.className = "unseen";
  caption.append(phrase("span", "scenario.caption", { currency: c.currency }));
}

async function compare(id: string): Promise<void> {
  const answer = await load((space) => api.compareScenario(space, id, today()));
  if (!answer) return;
  compared = answer;
  result.hidden = false;
  showComparison();
  render();
}

function fill(one: ScenarioInput | undefined): void {
  field<HTMLInputElement>(form, "name").value = one?.name ?? "";
  changes.replaceChildren();
  for (const each of one?.changes ?? []) addChange(each);
  if (changes.children.length === 0) addChange();
}

onPage("scenario", async (id) => {
  result.hidden = true;
  compared = undefined;
  editing = undefined;
  operation = crypto.randomUUID();
  changes.replaceChildren();
  find<HTMLElement>("#confirm-delete-scenario").hidden = true;
  const answer = await load(async (space) => {
    const [loaded, all, overview] = await Promise.all([
      loadNames(),
      api.scenarios(space),
      api.recurring(space, today()),
    ]);
    return { loaded, all, overview };
  });
  if (!answer?.loaded) return;
  names = answer.loaded;
  payments = answer.overview.confirmed;
  editing = answer.all.find((one) => one.id === id);
  const title = find<HTMLElement>("#scenario-title");
  title.replaceChildren(editing ? text("span", editing.name) : translated("span", "scenario.new"));
  find<HTMLElement>("#scenario-actions").hidden = !editing;
  fill(editing ?? (id === "new" ? copied : undefined));
  copied = undefined;
  allowChanges();
  find<HTMLElement>("#scenario-actions").hidden ||= !editing;
  render();
  if (editing) await compare(editing.id);
});

onPage("scenarios", async () => {
  const list = find<HTMLElement>("#scenarios-list");
  list.replaceChildren();
  const answer = await load(async (space) => {
    const [loaded, all, overview] = await Promise.all([
      loadNames(),
      api.scenarios(space),
      api.recurring(space, today()),
    ]);
    return { loaded, all, overview };
  });
  if (!answer?.loaded) return;
  names = answer.loaded;
  payments = answer.overview.confirmed;
  list.append(
    ...answer.all.map((one) => {
      const entry = item(`scenario/${one.id}`, one.name);
      entry.append(text("p", one.changes.map(describeChange).join("; "), "hint"));
      return entry;
    }),
  );
  find<HTMLElement>("#scenarios-none").hidden = answer.all.length > 0;
  allowChanges();
  render();
});

onClick("#scenario-add", async () => {
  addChange();
  const last = changes.lastElementChild;
  if (last) field<HTMLElement>(last, "kind").focus();
});

onSubmit(form, async () => {
  const input = read();
  if (!input) return;
  if (editing) {
    const id = editing.id;
    await change(
      () => api.changeScenario(spaceId(), id, editing?.version ?? 0, input),
      () => go(`scenario/${id}`),
    );
    showSaved("scenario.saved");
    await go(`scenario/${id}`);
    return;
  }
  const { id } = await api.addScenario(spaceId(), operation, input);
  showSaved("scenario.saved");
  await go(`scenario/${id}`);
});

onClick("#scenario-copy", async () => {
  const input = read();
  if (!input) return;
  copied = { ...input, name: `${input.name} (2)`.slice(0, 64) };
  await go("scenario/new");
});

onClick("#delete-scenario", async () => {
  const confirm = find<HTMLButtonElement>("#confirm-delete-scenario");
  confirm.hidden = false;
  confirm.focus();
});

onClick("#confirm-delete-scenario", async () => {
  if (!editing) return;
  const { id, version } = editing;
  await change(
    () => api.deleteScenario(spaceId(), id, version),
    () => go(`scenario/${id}`),
  );
  showSaved("scenario.deleted");
  await go("scenarios");
});

onClick("#scenario-draft", async () => {
  if (!editing) return;
  const { id } = await api.draftScenario(spaceId(), operation, editing.id, today());
  showSaved("scenario.drafted");
  await go(`budget/${id}`);
});

estimateChoice.addEventListener("change", () => void run(async () => showComparison()));
