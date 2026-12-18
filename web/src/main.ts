import { ApiError, api, type State } from "./api.ts";
import { isLocale, type Locale, type Messages, negotiate, translate } from "./i18n.ts";

const storageKey = "locale";

// Storage can be unavailable, for example when the browser blocks site data.
function savedLocale(): string | null {
  try {
    return localStorage.getItem(storageKey);
  } catch {
    return null;
  }
}

function saveLocale(locale: Locale): void {
  try {
    localStorage.setItem(storageKey, locale);
  } catch {
    // The choice then lasts until the page is reloaded.
  }
}

function find<T extends Element>(selector: string): T {
  const element = document.querySelector<T>(selector);
  if (!element) throw new Error(`The page has no ${selector}`);
  return element;
}

const message = find<HTMLElement>("#message");
const ownerForm = find<HTMLFormElement>("#owner");
const signInForm = find<HTMLFormElement>("#sign-in");
const language = find<HTMLSelectElement>("#language");

let messages: Messages = {};
let person = "";
let latestLocale = 0;

function render(): void {
  const name = find<HTMLMetaElement>('meta[name="application-name"]').content;
  for (const element of document.querySelectorAll<HTMLElement>("[data-i18n]")) {
    element.textContent = translate(messages, element.dataset["i18n"] ?? "", { name, person });
  }
}

async function useLocale(locale: Locale): Promise<void> {
  const current = ++latestLocale;
  const response = await fetch(`/locales/${locale}.json`);
  if (!response.ok) throw new Error(`Loading language ${locale} failed: ${response.status}`);
  const loaded = (await response.json()) as Messages;
  if (current !== latestLocale) return; // a newer choice was made meanwhile
  messages = loaded;
  document.documentElement.lang = locale;
  render();
}

function showError(code: string): void {
  const key = `error.${code}`;
  message.dataset["i18n"] = key in messages ? key : "error.internal";
  message.hidden = false;
  render();
}

function clearError(): void {
  message.hidden = true;
  delete message.dataset["i18n"];
  message.textContent = "";
}

// The setup token arrives in the fragment. Remove it from the address bar and
// the history; it stays only in this page.
let setupToken = "";
function takeSetupToken(): boolean {
  const token = new URLSearchParams(location.hash.slice(1)).get("setup");
  if (!token) return false;
  setupToken = token;
  history.replaceState(null, "", location.pathname);
  return true;
}
takeSetupToken();
// Opening the link in a tab that already shows the page does not reload it.
window.addEventListener("hashchange", () => {
  if (takeSetupToken()) void run(api.state);
});

function show(state: State): void {
  person = state.person?.login_name ?? "";
  const view = state.state === "needs_owner" && !setupToken ? "needs_link" : state.state;
  for (const element of document.querySelectorAll<HTMLElement>("[data-view]")) {
    element.hidden = element.dataset["view"] !== view;
  }
  ownerForm.reset();
  signInForm.reset();
  render();
  document.querySelector<HTMLElement>(`form[data-view="${view}"] input`)?.focus();
}

/** Runs one action at a time and shows its error. */
let busy = false;
async function run(action: () => Promise<State>): Promise<void> {
  if (busy) return;
  busy = true;
  const buttons = document.querySelectorAll("button");
  for (const button of buttons) button.disabled = true;
  clearError();
  try {
    show(await action());
  } catch (error) {
    const code = error instanceof ApiError ? error.code : "internal";
    if (code === "not_signed_in") show({ state: "signed_out" });
    showError(code);
  } finally {
    busy = false;
    for (const button of buttons) button.disabled = false;
  }
}

function field(form: HTMLFormElement, name: string): string {
  return String(new FormData(form).get(name) ?? "");
}

ownerForm.addEventListener("submit", (event) => {
  event.preventDefault();
  void run(async () => {
    const password = field(ownerForm, "password");
    if (password !== field(ownerForm, "repeat")) throw new ApiError("passwords_differ");
    return api.createOwner(setupToken, field(ownerForm, "login_name"), password);
  });
});

signInForm.addEventListener("submit", (event) => {
  event.preventDefault();
  void run(() => api.signIn(field(signInForm, "login_name"), field(signInForm, "password")));
});

for (const [id, everywhere] of [
  ["#sign-out", false],
  ["#sign-out-everywhere", true],
] as const) {
  find<HTMLButtonElement>(id).addEventListener("click", () => {
    void run(async () => {
      await api.signOut(everywhere);
      return api.state();
    });
  });
}

const saved = savedLocale();
const initial = isLocale(saved) ? saved : negotiate(navigator.languages);
language.value = initial;
language.addEventListener("change", () => {
  if (!isLocale(language.value)) return;
  saveLocale(language.value);
  useLocale(language.value).catch(console.error);
});

// Load the texts first, so that an error can be shown in the right language.
useLocale(initial)
  .catch(console.error)
  .then(() => run(api.state));
