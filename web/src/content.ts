// What the pages for the content of a space share.

import { formatAmount, formatDecimal, regional } from "./amount.ts";
import { ApiError } from "./api.ts";
import { find } from "./page.ts";
import { visit } from "./pages.ts";
import { currentSpace, mayPost, mayPrepare } from "./spaces.ts";

export function field<T extends HTMLElement = HTMLSelectElement>(form: HTMLFormElement, name: string): T {
  return form.elements.namedItem(name) as unknown as T;
}

export function setText(selector: string, text: string): void {
  find<HTMLElement>(selector).textContent = text;
}

export function text(tag: string, content: string, className = ""): HTMLElement {
  const element = document.createElement(tag);
  element.textContent = content;
  if (className) element.className = className;
  return element;
}

/** Sets a translated text with values, or none. */
export function setMessage(selector: string, key: string, values: Record<string, string> = {}): void {
  const element = find<HTMLElement>(selector);
  element.textContent = "";
  delete element.dataset["i18n"];
  if (!key) return;
  element.dataset["i18n"] = key;
  element.dataset["i18nValues"] = JSON.stringify(values);
}

export function icon(name: string): SVGElement {
  const space = "http://www.w3.org/2000/svg";
  const element = document.createElementNS(space, "svg");
  const use = document.createElementNS(space, "use");
  use.setAttribute("href", `#icon-${name}`);
  element.setAttribute("class", "icon");
  element.ariaHidden = "true";
  element.append(use);
  return element;
}

export function translated(tag: string, key: string): HTMLElement {
  const element = document.createElement(tag);
  element.dataset["i18n"] = key;
  return element;
}

/** A translated text with values. */
export function phrase(tag: string, key: string, values: Record<string, string | number> = {}): HTMLElement {
  const element = document.createElement(tag);
  element.dataset["i18n"] = key;
  element.dataset["i18nValues"] = JSON.stringify(values);
  return element;
}

export function money(amount: string, currency: string): string {
  return formatAmount(amount, currency, regional(document.documentElement.lang, navigator.languages));
}

/** Without the currency, for lists in one currency; what arrives has a plus. */
export function signed(amount: string): string {
  return (/^[0.]+$/.test(amount) || amount.startsWith("-") ? "" : "+") + formatDecimal(amount, locale());
}

/** For charts: without decimals, and shortened if it is long. */
export function rounded(amount: string): string {
  const whole = new Intl.NumberFormat(locale(), { maximumFractionDigits: 0 });
  const short = new Intl.NumberFormat(locale(), { notation: "compact", maximumSignificantDigits: 3 });
  return (amount.replace(/\D/g, "").length > 8 ? short : whole).format(amount as `${number}`);
}

/** Loads something of the current space; nothing if another page or space is shown meanwhile. */
export async function load<T>(request: (spaceId: string) => Promise<T>): Promise<T | undefined> {
  const id = currentSpace()?.id;
  if (!id) return undefined;
  const started = visit();
  const result = await request(id);
  return currentSpace()?.id === id && visit() === started ? result : undefined;
}

export function spaceId(): string {
  const space = currentSpace();
  if (!space) throw new ApiError("space_not_found");
  return space.id;
}

/** Only owners and editors can change something; reviewers can prepare imports, too. */
export function allowChanges(): void {
  for (const [selector, allowed] of [
    ["[data-change]", mayPost(currentSpace())],
    ["[data-prepare]", mayPrepare(currentSpace())],
  ] as const)
    for (const element of document.querySelectorAll<HTMLElement>(selector)) element.hidden = !allowed;
}

export function item(path: string, name: string): HTMLLIElement {
  const entry = document.createElement("li");
  const link = document.createElement("a");
  link.href = `#/${path}`;
  link.textContent = name;
  entry.append(link);
  return entry;
}

let described = 0;

/**
 * Says to which row its buttons and choices belong. Several have the same
 * name, and a screen reader does not read what stands beside them.
 */
export function belongsTo(row: HTMLElement, about: readonly HTMLElement[]): void {
  for (const one of about) one.id ||= `about-${++described}`;
  for (const control of row.querySelectorAll("button, select, input"))
    if (!control.hasAttribute("aria-describedby"))
      control.setAttribute("aria-describedby", about.map(({ id }) => id).join(" "));
}

/** Continues with the first row that was added below a list. */
export function focusRow(list: HTMLElement, index: number): void {
  list.children[index]?.querySelector<HTMLElement>("a, select, button")?.focus();
}

/** Runs a change. If somebody else was faster, shows the current values. */
export async function change<T>(request: () => Promise<T>, reload: () => Promise<void>): Promise<T> {
  try {
    return await request();
  } catch (error) {
    if (error instanceof ApiError && error.code === "changed_meanwhile") await reload();
    throw error;
  }
}

// Dates are calendar days; only moments have a time zone.

export const locale = () => regional(document.documentElement.lang, navigator.languages);

export function today(): string {
  const now = new Date();
  return [now.getFullYear(), now.getMonth() + 1, now.getDate()]
    .map((part) => String(part).padStart(2, "0"))
    .join("-");
}

export function day(date: string): string {
  return new Intl.DateTimeFormat(locale(), { dateStyle: "medium", timeZone: "UTC" }).format(new Date(date));
}

export function month(text: string): string {
  return new Intl.DateTimeFormat(locale(), { month: "long", year: "numeric", timeZone: "UTC" }).format(
    new Date(`${text}-01`),
  );
}

export function moment(at: string): string {
  return new Intl.DateTimeFormat(locale(), { dateStyle: "medium", timeStyle: "short" }).format(new Date(at));
}
