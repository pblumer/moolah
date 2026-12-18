import { ApiError, api, type Owner, type State } from "./api.ts";
import { describeChoices, readChoices, setChoices, suggest } from "./choices.ts";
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
const passphraseForm = find<HTMLFormElement>("#passphrase");
const recoveryForm = find<HTMLFormElement>("#recovery");
const ownerForm = find<HTMLFormElement>("#owner");
const unlockForm = find<HTMLFormElement>("#unlock");
const signInForm = find<HTMLFormElement>("#sign-in");
const settingsForm = find<HTMLFormElement>("#settings");
const recoveryKey = find<HTMLElement>("#recovery-key");
const copyButton = find<HTMLButtonElement>("#copy-key");
const language = find<HTMLSelectElement>("#language");

for (const place of document.querySelectorAll(".choices")) {
  place.append(find<HTMLTemplateElement>("#choices").content.cloneNode(true));
}

// Texts and language

let messages: Messages = {};
let currencies: string[] = [];
let person = "";
let latestLocale = 0;

function text(key: string): string {
  const name = find<HTMLMetaElement>('meta[name="application-name"]').content;
  return translate(messages, key, { name, person });
}

function render(): void {
  for (const element of document.querySelectorAll<HTMLElement>("[data-i18n]")) {
    element.textContent = text(element.dataset["i18n"] ?? "");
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
  language.value = locale;
  saveLocale(locale);
  for (const form of [ownerForm, settingsForm]) describeChoices(form, locale, currencies);
  render();
}

// Errors

function showError(code: string): void {
  const key = `error.${code}`;
  message.dataset["i18n"] = key in messages ? key : "error.internal";
  message.hidden = false;
  render();
  message.scrollIntoView({ block: "nearest" });
}

function clearError(): void {
  message.hidden = true;
  delete message.dataset["i18n"];
  message.textContent = "";
}

// Setup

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
  if (takeSetupToken()) void run(load);
});

/** Set while a new data directory is being prepared. */
let confirmation = "";

// Views

function open(view: string): void {
  for (const element of document.querySelectorAll<HTMLElement>("[data-view]")) {
    element.hidden = element.dataset["view"] !== view;
  }
  // Do not keep secrets in hidden fields.
  for (const input of document.querySelectorAll("input")) input.value = "";
  find<HTMLElement>("#language-choice").hidden = view === "signed_in";
  render();
  document.querySelector<HTMLElement>(`form[data-view="${view}"] input`)?.focus();
}

function viewFor(state: State): string {
  const bySetup = { no_data: "passphrase", needs_owner: "owner" } as const;
  if (state.state === "no_data" || state.state === "needs_owner") {
    return setupToken ? bySetup[state.state] : "needs_link";
  }
  return state.state;
}

async function show(state: State): Promise<void> {
  person = state.person?.login_name ?? "";
  if (state.setup_token) setupToken = state.setup_token;
  if (state.state === "signed_in") {
    setupToken = "";
    confirmation = "";
    recoveryKey.textContent = "";
    if (isLocale(state.person?.locale)) await useLocale(state.person.locale);
    const settings = await api.settings();
    const suggested = suggest();
    setChoices(settingsForm, {
      currency: settings.currency || suggested.currency,
      time_zone: settings.time_zone,
      fiscal_year_start_month: settings.fiscal_year_start_month || suggested.fiscal_year_start_month,
    });
    (settingsForm.elements.namedItem("locale") as HTMLSelectElement).value = settings.locale;
    delete find<HTMLElement>("#saved").dataset["i18n"];
    find<HTMLElement>("#saved").textContent = "";
  }
  open(viewFor(state));
}

async function load(): Promise<void> {
  await show(await api.state());
}

/** Runs one action at a time and shows its error. */
let busy = false;
async function run(action: () => Promise<void>): Promise<void> {
  if (busy) return;
  busy = true;
  const buttons = document.querySelectorAll("button");
  for (const button of buttons) button.disabled = true;
  clearError();
  try {
    await action();
  } catch (error) {
    const code = error instanceof ApiError ? error.code : "internal";
    if (!(error instanceof ApiError)) console.error(error);
    if (code === "not_signed_in") await load().catch(console.error);
    showError(code);
  } finally {
    busy = false;
    for (const button of buttons) button.disabled = false;
  }
}

function value(form: HTMLFormElement, name: string): string {
  return String(new FormData(form).get(name) ?? "");
}

function onSubmit(form: HTMLFormElement, action: () => Promise<void>): void {
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    void run(action);
  });
}

onSubmit(passphraseForm, async () => {
  const passphrase = value(passphraseForm, "passphrase");
  if (passphrase !== value(passphraseForm, "repeat")) throw new ApiError("passphrases_differ");
  const { recovery_key } = await api.prepare(setupToken, passphrase);
  recoveryKey.textContent = recovery_key;
  copyButton.dataset["i18n"] = "action.copy";
  open("recovery");
});

copyButton.addEventListener("click", () => {
  navigator.clipboard.writeText(recoveryKey.textContent).then(() => {
    copyButton.dataset["i18n"] = "action.copied";
    render();
  }, console.error);
});

onSubmit(recoveryForm, async () => {
  // The server checks this again when it creates the data.
  const typed = value(recoveryForm, "confirmation").trim().toUpperCase();
  if (typed.length !== 6 || !recoveryKey.textContent.endsWith(typed)) {
    throw new ApiError("recovery_key_mismatch");
  }
  confirmation = typed;
  open("owner");
});

onSubmit(ownerForm, async () => {
  const password = value(ownerForm, "password");
  if (password !== value(ownerForm, "repeat")) throw new ApiError("passwords_differ");
  const owner: Owner = {
    setup_token: setupToken,
    login_name: value(ownerForm, "login_name"),
    password,
    settings: { locale: language.value, ...readChoices(ownerForm) },
  };
  await show(await (confirmation ? api.finish(owner, confirmation) : api.createOwner(owner)));
});

onSubmit(unlockForm, async () => show(await api.unlock(value(unlockForm, "passphrase"))));

onSubmit(signInForm, async () =>
  show(await api.signIn(value(signInForm, "login_name"), value(signInForm, "password"))),
);

onSubmit(settingsForm, async () => {
  const saved = find<HTMLElement>("#saved");
  delete saved.dataset["i18n"];
  saved.textContent = "";
  const settings = await api.saveSettings({
    locale: value(settingsForm, "locale"),
    ...readChoices(settingsForm),
  });
  if (isLocale(settings.locale)) await useLocale(settings.locale);
  saved.dataset["i18n"] = "settings.saved";
  render();
});

for (const [id, everywhere] of [
  ["#sign-out", false],
  ["#sign-out-everywhere", true],
] as const) {
  find<HTMLButtonElement>(id).addEventListener("click", () => {
    void run(async () => {
      await api.signOut(everywhere);
      await load();
    });
  });
}

language.addEventListener("change", () => {
  if (isLocale(language.value)) useLocale(language.value).catch(console.error);
});

// Load the texts first, so that an error can be shown in the right language.
async function start(): Promise<void> {
  const saved = savedLocale();
  currencies = await api.currencies().catch(() => []);
  await useLocale(isLocale(saved) ? saved : negotiate(navigator.languages)).catch(console.error);
  setChoices(ownerForm, suggest());
  await run(load);
}
void start();
