// Several spaces of the signed-in person added up, for this person alone. The
// server decides which spaces that can be, and calculates everything.

import { api, type Together, type TogetherPart, type UsedRate } from "./api.ts";
import { describeCurrencies } from "./choices.ts";
import { day, field, money, month, phrase, setMessage, setText, text, today, translated } from "./content.ts";
import { describeSums, neighbour } from "./month.ts";
import { find, onSubmit, render, run, showSaved, value } from "./page.ts";
import { onPage, visit } from "./pages.ts";
import { describeRate, equation } from "./rates.ts";
import { button, row } from "./rows.ts";
import { onForget, openInSpace } from "./spaces.ts";

const form = find<HTMLFormElement>("#together-form");
const notes = find<HTMLElement>("#together-notes");
const choice = find<HTMLElement>("#together-choice");
const list = find<HTMLElement>("#together-spaces");
const rates = find<HTMLElement>("#together-rates");
let shown = "";

export function describeTogether(locale: string, currencies: readonly string[]): void {
  describeCurrencies(field(form, "currency"), locale, currencies);
}

function note(element: HTMLElement): void {
  element.className = "notice";
  notes.append(element);
}

const isZero = (amount: string) => /^-?[0.]+$/.test(amount);

/** Says what a space has that no rate converts, such as "$45.00". */
function noteMissing(part: TogetherPart): void {
  const worth = part.worth_unconverted
    .filter(({ amount }) => !isZero(amount))
    .map(({ amount, currency }) => money(amount, currency));
  const inMonth = part.month_unconverted.flatMap(({ currency, income, expenses, sent, received }) =>
    [income, expenses, sent, received]
      .filter((amount) => !isZero(amount))
      .map((amount) => money(amount, currency)),
  );
  if (worth.length > 0)
    note(phrase("p", "together.missing_worth", { name: part.name, amounts: worth.join(", ") }));
  if (inMonth.length > 0)
    note(phrase("p", "together.missing_month", { name: part.name, amounts: inMonth.join(", ") }));
}

function describePart(part: TogetherPart, currency: string): HTMLLIElement {
  const entry = row(
    part.id,
    text("span", part.name),
    [
      translated("span", `kind.${part.kind}`),
      phrase("span", "together.in_out", {
        income: money(part.month.income, currency),
        expenses: money(part.month.expenses, currency),
      }),
    ],
    [button("nav.overview", () => run(() => openInSpace(part.id, "overview")))],
  );
  entry.querySelector(".hint")?.before(text("span", money(part.worth, currency), "amount"));
  return entry;
}

function describeRates(parts: readonly TogetherPart[]): void {
  const entries = parts.flatMap((part) => {
    // The worth and the month often use the same ones.
    const used = new Map<string, UsedRate>();
    for (const rate of [...part.worth_rates, ...part.month_rates])
      if (!used.get(rate.id)?.outdated) used.set(rate.id, rate);
    return [...used.values()].map((rate) => {
      const entry = document.createElement("li");
      const about = describeRate(rate);
      about.append(` · ${part.name}`);
      if (rate.outdated) about.append(" · ", translated("span", "rate.outdated"));
      entry.append(equation(rate), about);
      return entry;
    });
  });
  rates.hidden = entries.length === 0;
  rates.querySelector("ul")?.replaceChildren(...entries);
}

function describeChoice({ spaces, excluded, currency }: Together): void {
  const names = [...spaces, ...excluded].toSorted((a, b) => a.id.localeCompare(b.id));
  choice.replaceChildren(
    ...names.map(({ id, name }) => {
      const label = document.createElement("label");
      label.className = "check";
      const box = document.createElement("input");
      box.type = "checkbox";
      box.name = "space";
      box.value = id;
      box.checked = spaces.some((one) => one.id === id);
      label.append(box, text("span", name));
      return label;
    }),
  );
  field(form, "currency").value = currency;
}

async function show(): Promise<void> {
  const started = visit();
  const report = await api.together(shown);
  if (visit() !== started) return;
  setMessage("#together-date", "worth.on", { date: day(report.date) });
  setText("#together-worth", money(report.worth, report.currency));
  find<HTMLElement>("#together-incomplete").hidden = report.complete;
  setText("#together-month", month(shown));
  find<HTMLAnchorElement>("#together-previous").href = `#/together/${neighbour(shown, -1)}`;
  find<HTMLAnchorElement>("#together-next").href = `#/together/${neighbour(shown, 1)}`;
  notes.replaceChildren();
  if (report.excluded.length > 0)
    note(phrase("p", "together.excluded", { names: report.excluded.map(({ name }) => name).join(", ") }));
  for (const part of report.spaces) noteMissing(part);
  if (report.spaces.some((part) => [...part.worth_rates, ...part.month_rates].some((one) => one.outdated)))
    note(translated("p", "rate.some_outdated"));
  find<HTMLElement>("#together-sums").replaceChildren(describeSums(report.month));
  list.replaceChildren(
    ...(report.spaces.length > 0
      ? report.spaces.map((part) => describePart(part, report.currency))
      : [translated("li", "together.empty")]),
  );
  describeRates(report.spaces);
  describeChoice(report);
  render();
}

onPage("together", async (wanted) => {
  forget();
  shown = /^\d{4}-\d{2}$/.test(wanted) ? wanted : today().slice(0, 7);
  await show();
});

onSubmit(form, async () => {
  const chosen = [...choice.querySelectorAll<HTMLInputElement>("input:checked")].map((box) => box.value);
  await api.saveTogether(value(form, "currency"), chosen);
  await show();
  showSaved("settings.saved");
});

function forget(): void {
  for (const element of [notes, choice, list, find("#together-sums")]) element.replaceChildren();
  rates.querySelector("ul")?.replaceChildren();
  rates.hidden = true;
  setText("#together-worth", "");
  setText("#together-month", "");
  setMessage("#together-date", "");
}

onForget(forget);
