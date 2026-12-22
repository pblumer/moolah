import type { Defaults, Settings } from "./api.ts";

// Suggestions only; everybody can choose another currency.
const currencyByRegion: Readonly<Record<string, string>> = {
  CH: "CHF",
  LI: "CHF",
  GB: "GBP",
  US: "USD",
  ...Object.fromEntries(
    ["AT", "BE", "DE", "ES", "FI", "FR", "IE", "IT", "LU", "NL", "PT"].map((region) => [region, "EUR"]),
  ),
};

/** The currency for the first language tag with a known region, or "". */
export function suggestCurrency(languages: readonly string[]): string {
  for (const tag of languages) {
    const currency = currencyByRegion[tag.split("-").at(-1)?.toUpperCase() ?? ""];
    if (tag.includes("-") && currency) return currency;
  }
  return "";
}

export type Choices = Omit<Settings, "locale">;

export function suggest(): Choices {
  return {
    currency: suggestCurrency(navigator.languages),
    time_zone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    fiscal_year_start_month: 1,
  };
}

function fill(select: HTMLSelectElement, options: readonly (readonly [string, string])[]): void {
  const value = select.value;
  // An empty first option makes a missing choice visible.
  select.replaceChildren(new Option("", ""), ...options.map(([id, text]) => new Option(text, id)));
  select.value = value;
}

export function describeCurrencies(
  select: HTMLSelectElement,
  locale: string,
  currencies: readonly string[],
): void {
  const names = new Intl.DisplayNames([locale], { type: "currency" });
  fill(
    select,
    currencies.map((code) => [code, `${code} – ${names.of(code) ?? code}`]),
  );
}

/** Writes the options in the given language and keeps the selected values. */
export function describeChoices(form: HTMLFormElement, locale: string, currencies: readonly string[]): void {
  // The time zone belongs to a person, the others to a space or the instance.
  if (form.elements.namedItem("currency")) {
    const month = new Intl.DateTimeFormat(locale, { month: "long", timeZone: "UTC" });
    describeCurrencies(select(form, "currency"), locale, currencies);
    fill(
      select(form, "fiscal_year_start_month"),
      Array.from({ length: 12 }, (_, i) => [String(i + 1), month.format(new Date(Date.UTC(2024, i, 1)))]),
    );
  }
  if (!form.elements.namedItem("time_zone")) return;

  // Some browsers leave UTC out of the list.
  const zones = new Set(["UTC", Intl.DateTimeFormat().resolvedOptions().timeZone]);
  for (const zone of Intl.supportedValuesOf("timeZone")) zones.add(zone);
  const current = select(form, "time_zone").dataset["current"];
  if (current) zones.add(current);

  fill(
    select(form, "time_zone"),
    [...zones].sort().map((zone) => [zone, zone.replaceAll("_", " ")]),
  );
}

export function setTimeZone(form: HTMLFormElement, chosen: string): void {
  const zone = select(form, "time_zone");
  zone.dataset["current"] = chosen;
  if (![...zone.options].some((option) => option.value === chosen)) zone.add(new Option(chosen, chosen));
  zone.value = chosen;
}

export function setChoices(form: HTMLFormElement, choices: Choices): void {
  setTimeZone(form, choices.time_zone);
  setDefaultChoices(form, choices);
}

export function setDefaultChoices(form: HTMLFormElement, choices: Defaults): void {
  select(form, "currency").value = choices.currency;
  select(form, "fiscal_year_start_month").value = String(choices.fiscal_year_start_month || "");
}

export function readChoices(form: HTMLFormElement): Choices {
  return { time_zone: select(form, "time_zone").value, ...readDefaultChoices(form) };
}

export function readDefaultChoices(form: HTMLFormElement): Defaults {
  return {
    currency: select(form, "currency").value,
    fiscal_year_start_month: Number(select(form, "fiscal_year_start_month").value),
  };
}

function select(form: HTMLFormElement, name: string): HTMLSelectElement {
  return form.elements.namedItem(name) as HTMLSelectElement;
}
