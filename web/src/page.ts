// What all parts of the page share: texts, messages and running actions.
import { ApiError } from "./api.ts";
import { type Messages, translate } from "./i18n.ts";

export function find<T extends Element>(selector: string): T {
  const element = document.querySelector<T>(selector);
  if (!element) throw new Error(`The page has no ${selector}`);
  return element;
}

// Storage can be unavailable, for example when the browser blocks site data.
export function remembered(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

export function remember(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {
    // The choice then lasts until the page is reloaded.
  }
}

// Texts

let messages: Messages = {};

export function setMessages(loaded: Messages): void {
  messages = loaded;
}

/** Values for the placeholders in texts. */
export const parameters: Record<string, string> = {
  name: find<HTMLMetaElement>('meta[name="application-name"]').content,
  person: "",
};

export function render(): void {
  const text = (key: string | undefined, values = "{}") =>
    translate(messages, key ?? "", { ...parameters, ...JSON.parse(values) });
  for (const element of document.querySelectorAll<HTMLElement>("[data-i18n]")) {
    element.textContent = text(element.dataset["i18n"], element.dataset["i18nValues"]);
  }
  for (const element of document.querySelectorAll<HTMLElement>("[data-i18n-label]")) {
    element.ariaLabel = text(element.dataset["i18nLabel"], element.dataset["i18nValues"]);
  }
}

// Messages

const message = find<HTMLElement>("#message");
const saved = find<HTMLElement>("#saved");

function showError(code: string): void {
  const key = `error.${code}`;
  message.dataset["i18n"] = key in messages ? key : "error.internal";
  message.hidden = false;
  render();
  message.scrollIntoView({ block: "nearest" });
}

export function showSaved(key: string): void {
  saved.dataset["i18n"] = key;
  render();
  saved.scrollIntoView({ block: "nearest" });
}

export function clearStatus(): void {
  message.hidden = true;
  for (const element of [message, saved]) {
    delete element.dataset["i18n"];
    element.textContent = "";
  }
}

// Actions

let reload: () => Promise<void> = async () => {};

/** Sets what to do when the session has ended. */
export function whenSignedOut(action: () => Promise<void>): void {
  reload = action;
}

/** Runs one action at a time and shows its error. */
let busy = false;
export async function run(action: () => Promise<void>): Promise<void> {
  if (busy) return;
  busy = true;
  document.body.ariaBusy = "true";
  const buttons = [...document.querySelectorAll("button")].filter((button) => !button.disabled);
  for (const button of buttons) button.disabled = true;
  clearStatus();
  await attempt(action);
  busy = false;
  document.body.ariaBusy = null;
  for (const button of buttons) button.disabled = false;
}

/** Shows the error of an action that may run beside others. */
export async function attempt(action: () => Promise<void>): Promise<void> {
  try {
    await action();
  } catch (error) {
    const code = error instanceof ApiError ? error.code : "internal";
    if (!(error instanceof ApiError)) console.error(error);
    if (code === "not_signed_in") await reload().catch(console.error);
    showError(code);
  }
}

export function value(form: HTMLFormElement, name: string): string {
  return String(new FormData(form).get(name) ?? "");
}

export function onClick(selector: string, action: () => Promise<void>): void {
  find<HTMLButtonElement>(selector).addEventListener("click", () => void run(action));
}

export function onSubmit(form: HTMLFormElement, action: () => Promise<void>): void {
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    void run(action);
  });
}
