// Exchange rates, and what reports say about them.

import { formatDecimal, parseAmount } from "./amount.ts";
import { type Account, ApiError, api, type Rate, type UsedRate } from "./api.ts";
import { describeCurrencies } from "./choices.ts";
import {
  allowChanges,
  change,
  day,
  field,
  item,
  load,
  locale,
  setText,
  spaceId,
  today,
  translated,
} from "./content.ts";
import { find, onClick, onSubmit, render, showSaved, value } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { currentSpace, mayPost, onForget } from "./spaces.ts";

const form = find<HTMLFormElement>("#rate-form");
const rates = find<HTMLElement>("#rates");
const confirmDelete = find<HTMLElement>("#confirm-delete-rate");
const maxDecimals = 12;

let editing: Rate | undefined;
let operation = "";

export function describeRates(language: string, currencies: readonly string[]): void {
  describeCurrencies(field(form, "base"), language, currencies);
}

/** For example "1 EUR = 0.95 CHF". */
export function equation(rate: Rate): string {
  return `1 ${rate.base} = ${formatDecimal(rate.value, locale())} ${rate.quote}`;
}

export function describeRate(rate: Rate): HTMLElement {
  const about = document.createElement("span");
  about.className = "hint";
  about.textContent = `${day(rate.date)} · ${rate.source}`;
  return about;
}

/** Says below a report which rates it used and whether some are missing. */
export function describeUse(target: HTMLElement, used: readonly UsedRate[], incomplete: boolean): void {
  target.replaceChildren();
  const note = (key: string) => {
    const paragraph = translated("p", key);
    paragraph.className = "notice";
    target.append(paragraph);
  };
  if (incomplete) note("rate.incomplete");
  if (used.some(({ outdated }) => outdated)) note("rate.some_outdated");
  if (used.length > 0) {
    const details = document.createElement("details");
    const entries = document.createElement("ul");
    entries.className = "list rows rates";
    for (const rate of used) {
      const entry = document.createElement("li");
      entry.append(equation(rate));
      const about = describeRate(rate);
      if (rate.outdated) about.append(" · ", translated("span", "rate.outdated"));
      entry.append(about);
      entries.append(entry);
    }
    details.append(translated("summary", "rate.used"), entries);
    target.append(details);
  }
  const link = item("rates", "");
  link.querySelector("a")?.append(translated("span", "rate.title"));
  const paragraph = document.createElement("p");
  paragraph.append(...link.childNodes);
  target.append(paragraph);
}

onPage("rates", async () => {
  rates.replaceChildren();
  const all = await load(api.rates);
  if (!all) return;
  const changeable = mayPost(currentSpace());
  rates.replaceChildren(
    ...all.toReversed().map((rate) => {
      const entry = changeable ? item(`rate/${rate.id}`, equation(rate)) : document.createElement("li");
      if (!changeable) entry.append(equation(rate));
      entry.append(describeRate(rate));
      return entry;
    }),
  );
  find<HTMLElement>("#no-rates").hidden = all.length > 0;
  allowChanges();
  render();
});

/** The ID is "new" or that of a rate. */
async function openRate(id: string): Promise<void> {
  form.hidden = true;
  editing = undefined;
  const loaded = await load((space) => Promise.all([api.rates(space), api.accounts(space)]));
  if (!loaded) return;
  const [all, accounts] = loaded;
  editing = all.find((rate) => rate.id === id);
  if (id !== "new" && !editing) {
    await go("rates");
    throw new ApiError("rate_not_found");
  }
  const home = currentSpace()?.currency ?? "";
  form.reset();
  operation = crypto.randomUUID();
  const foreign = accounts.find((one: Account) => !one.closed && one.currency !== home);
  field(form, "base").value = editing?.base ?? foreign?.currency ?? "";
  field<HTMLInputElement>(form, "date").value = editing?.date ?? today();
  field<HTMLInputElement>(form, "value").value = editing?.value ?? "";
  field<HTMLInputElement>(form, "source").value = editing?.source ?? "";
  for (const name of ["base", "date"]) field(form, name).disabled = Boolean(editing);
  setText("#rate-quote", editing?.quote ?? home);
  find<HTMLElement>("#rate-title").dataset["i18n"] = editing ? "rate.correct" : "rate.record";
  find<HTMLElement>("#rate-actions").hidden = !editing;
  confirmDelete.hidden = true;
  allowChanges();
  render();
  form.hidden = !mayPost(currentSpace());
}
onPage("rate", openRate);

onSubmit(form, async () => {
  const old = editing;
  const number = parseAmount(value(form, "value"), maxDecimals);
  if (number === undefined) throw new ApiError("rate_invalid");
  const content = { operation, value: number, source: value(form, "source") };
  if (old) {
    await change(
      () => api.correctRate(spaceId(), old, content),
      () => go("rates"),
    );
  } else {
    const quote = currentSpace()?.currency ?? "";
    await api.addRate(spaceId(), { ...content, date: value(form, "date"), base: value(form, "base"), quote });
  }
  await go("rates");
  showSaved("settings.saved");
});

onClick("#delete-rate", async () => {
  confirmDelete.hidden = false;
  confirmDelete.focus();
});
onClick("#confirm-delete-rate", async () => {
  const old = editing;
  if (!old) return;
  await change(
    () => api.deleteRate(spaceId(), old, operation),
    () => go("rates"),
  );
  await go("rates");
  showSaved("rate.deleted");
});

onForget(() => {
  editing = undefined;
  form.reset();
  rates.replaceChildren();
  setText("#rate-quote", "");
  find<HTMLElement>("#worth-rates").replaceChildren();
});
