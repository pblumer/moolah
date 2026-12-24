// What all parts of the page share: texts, messages and running actions.
import { parseAmount } from "./amount.ts";
import { ApiError } from "./api.ts";
import { nextFocus } from "./focus.ts";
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
  nameTab();
}

/** A translated text for places that are not elements, such as titles. */
export function say(key: string, values: Record<string, string> = {}): string {
  return translate(messages, key, { ...parameters, ...values });
}

/** What the program is called; also the name for what it does by itself. */
export function programName(): string {
  return parameters["name"] ?? "";
}

/**
 * Names the tab after the kind of page. Browsers write titles into their
 * history, so the names of accounts, goals or spaces must not get there.
 */
function nameTab(): void {
  const heading = [...document.querySelectorAll<HTMLElement>("h1:not(#welcome *), [data-view] h2")].find(
    (one) => one.checkVisibility(),
  );
  const label = heading?.closest("[data-tab]")?.getAttribute("data-tab") ?? heading?.dataset["i18n"];
  const part = label ?? heading?.querySelector<HTMLElement>("[data-i18n]")?.dataset["i18n"];
  const name = programName();
  document.title = part ? `${say(part)} – ${name}` : name;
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
  markField(code);
}

/** Which field an error is about; the first one that is visible counts. */
const fieldOf: Readonly<Record<string, string>> = {
  amount_unclear: "input[inputmode=decimal]",
  backup_folder_inside: "[name=folder]",
  backup_folder_missing: "[name=folder]",
  backup_folder_other: "[name=folder]",
  backup_folder_path: "[name=folder]",
  backup_folder_refused: "[name=folder]",
  current_password_wrong: "[name=current]",
  login_name_invalid: "[name=login_name]",
  login_name_taken: "[name=login_name]",
  passphrase_length: "[name=passphrase]",
  passphrases_differ: "[name=repeat]",
  password_length: "[name=password], [name=new]",
  passwords_differ: "[name=repeat]",
  recovery_key_mismatch: "[name=confirmation]",
  wrong_passphrase: "[name=passphrase]",
};

/** Connects the error with its field and puts the focus there. */
function markField(code: string): void {
  const selector = fieldOf[code];
  if (!selector) return;
  const field = [...document.querySelectorAll<HTMLInputElement>(selector)].find(
    (one) =>
      one.checkVisibility() &&
      (code !== "amount_unclear" || (one.value && parseAmount(one.value, 2) === undefined)),
  );
  if (!field) return;
  field.ariaInvalid = "true";
  const described = field.getAttribute("aria-describedby");
  field.setAttribute("aria-describedby", [message.id, described].filter(Boolean).join(" "));
  const release = () => {
    field.removeEventListener("input", release);
    field.ariaInvalid = null;
    if (described) field.setAttribute("aria-describedby", described);
    else field.removeAttribute("aria-describedby");
  };
  field.addEventListener("input", release);
  marked.push(release);
  field.focus();
}
const marked: (() => void)[] = [];

export function showSaved(key: string): void {
  saved.dataset["i18n"] = key;
  render();
  saved.scrollIntoView({ block: "nearest" });
}

export function clearStatus(): void {
  for (const release of marked.splice(0)) release();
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
  // The focus gets lost when its button is disabled, hidden or removed.
  const keepFocus = nextFocus();
  const buttons = [...document.querySelectorAll("button")].filter((button) => !button.disabled);
  for (const button of buttons) button.disabled = true;
  clearStatus();
  await attempt(action);
  busy = false;
  document.body.ariaBusy = null;
  for (const button of buttons) button.disabled = false;
  keepFocus();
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

/** Shows the button that confirms, and continues there. While an action runs it is disabled. */
export function askAgain(button: HTMLElement): void {
  button.hidden = false;
  (button as HTMLButtonElement).disabled = false;
  button.focus();
}

export function onSubmit(form: HTMLFormElement, action: () => Promise<void>): void {
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    void run(action);
  });
}
