// What the pages for the content of a space share.

import { formatAmount, regional } from "./amount.ts";
import { ApiError } from "./api.ts";
import { find } from "./page.ts";
import { visit } from "./pages.ts";
import { currentSpace } from "./spaces.ts";

export function field<T extends HTMLElement = HTMLSelectElement>(form: HTMLFormElement, name: string): T {
  return form.elements.namedItem(name) as unknown as T;
}

export function setText(selector: string, text: string): void {
  find<HTMLElement>(selector).textContent = text;
}

export function translated(tag: string, key: string): HTMLElement {
  const element = document.createElement(tag);
  element.dataset["i18n"] = key;
  return element;
}

export function money(amount: string, currency: string): string {
  return formatAmount(amount, currency, regional(document.documentElement.lang, navigator.languages));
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

/** Only owners and editors can change something. */
export function allowChanges(): void {
  const allowed = currentSpace()?.role !== "viewer";
  for (const element of document.querySelectorAll<HTMLElement>("[data-change]")) element.hidden = !allowed;
}

export function item(path: string, name: string): HTMLLIElement {
  const entry = document.createElement("li");
  const link = document.createElement("a");
  link.href = `#/${path}`;
  link.textContent = name;
  entry.append(link);
  return entry;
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
