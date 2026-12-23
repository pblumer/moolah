import { describeAccounts } from "./accounts.ts";
import "./agents.ts";
import { ApiError, api, type Owner, type Person, type State } from "./api.ts";
import { useAppearance } from "./appearance.ts";
import { describeChoices, readChoices, setChoices, setTimeZone, suggest } from "./choices.ts";
import "./export.ts";
import "./balances.ts";
import "./reserves.ts";
import "./goals.ts";
import "./kept.ts";
import "./trends.ts";
import "./scenarios.ts";
import "./unusual.ts";
import "./forecast.ts";
import { isLocale, type Locale, type Messages, negotiate } from "./i18n.ts";
import "./imports.ts";
import "./approvals.ts";
import "./inbox.ts";
import { describeOffer, invitedForm, openOffer, takeInvitation, useInvitations } from "./join.ts";
import "./members.ts";
import "./month.ts";
import { mountains } from "./mountains.ts";
import {
  find,
  onClick,
  onSubmit,
  parameters,
  remember,
  remembered,
  render,
  run,
  setMessages,
  showSaved,
  value,
  whenSignedOut,
} from "./page.ts";
import { describeDefaults, useAdministrator } from "./people.ts";
import { describeRates } from "./rates.ts";
import { describeRecurringCurrencies } from "./recurring.ts";
import { describeRuleCurrencies } from "./rules.ts";
import "./budget.ts";
import "./proposal.ts";
import "./search.ts";
import { closeSpaces, describeSpaces, openSpaces } from "./spaces.ts";
import { describeTogether } from "./together.ts";
import { describeTransactions } from "./transactions.ts";

const passphraseForm = find<HTMLFormElement>("#passphrase");
const recoveryForm = find<HTMLFormElement>("#recovery");
const ownerForm = find<HTMLFormElement>("#owner");
const unlockForm = find<HTMLFormElement>("#unlock");
const signInForm = find<HTMLFormElement>("#sign-in");
const settingsForm = find<HTMLFormElement>("#settings");
const recoveryKey = find<HTMLElement>("#recovery-key");
const copyButton = find<HTMLButtonElement>("#copy-key");
const language = find<HTMLSelectElement>("#language");
mountains(find("#scenery"));

for (const place of document.querySelectorAll(".choices")) {
  place.append(find<HTMLTemplateElement>("#choices").content.cloneNode(true));
}

// Language

let currencies: string[] = [];
let latestLocale = 0;

async function useLocale(locale: Locale): Promise<void> {
  const current = ++latestLocale;
  const response = await fetch(`/locales/${locale}.json`);
  if (!response.ok) throw new Error(`Loading language ${locale} failed: ${response.status}`);
  const loaded = (await response.json()) as Messages;
  if (current !== latestLocale) return; // a newer choice was made meanwhile
  setMessages(loaded);
  document.documentElement.lang = locale;
  language.value = locale;
  remember("locale", locale);
  for (const form of [ownerForm, invitedForm, settingsForm]) describeChoices(form, locale, currencies);
  describeDefaults(locale, currencies);
  describeSpaces(locale, currencies);
  describeAccounts(locale, currencies);
  describeRates(locale, currencies);
  describeTogether(locale, currencies);
  describeRuleCurrencies(locale, currencies);
  describeRecurringCurrencies(locale, currencies);
  describeTransactions(locale, currencies);
  render();
}

// Setup

// The setup token and invitations arrive in the fragment. Remove them from the
// address bar and the history; they stay only in this page.
let setupToken = "";
const arrived = location.hash;
function takeTokens(): boolean {
  const fragment = new URLSearchParams(location.hash.slice(1));
  const setup = fragment.get("setup");
  const invitation = fragment.get("invite");
  if (!setup && !invitation) return false;
  if (setup) setupToken = setup;
  if (invitation) takeInvitation(invitation);
  history.replaceState(null, "", location.pathname);
  return true;
}
if (takeTokens()) {
  // The page did not load completely and starts again (reload.ts): with the link.
  for (const link of document.querySelectorAll("#not-loaded .reload")) {
    link.addEventListener("click", () => history.replaceState(null, "", arrived));
  }
}
// Opening the link in a tab that already shows the page does not reload it.
window.addEventListener("hashchange", () => {
  if (takeTokens()) void run(load);
});

/** Set while a new data directory is being prepared. */
let confirmation = "";

// Views

function open(view: string): void {
  for (const element of document.querySelectorAll<HTMLElement>("[data-view]")) {
    element.hidden = element.dataset["view"] !== view;
  }
  // Do not keep secrets in hidden fields.
  for (const input of document.querySelectorAll("input:not([type=radio])")) {
    (input as HTMLInputElement).value = "";
  }
  for (const id of ["#language-choice", "#welcome"]) {
    find<HTMLElement>(id).hidden = view === "signed_in";
  }
  find<HTMLElement>("#scenery").toggleAttribute("hidden", view === "signed_in");
  document.body.dataset["state"] = view;
  if (view !== "signed_in") closeSpaces();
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
  parameters["person"] = state.person?.login_name ?? "";
  if (state.setup_token) setupToken = state.setup_token;
  if (state.person) {
    setupToken = "";
    confirmation = "";
    recoveryKey.textContent = "";
    if (isLocale(state.person.locale)) await useLocale(state.person.locale);
    useAppearance(state.person);
  }
  if (state.state !== "signed_in" && state.state !== "signed_out") {
    open(viewFor(state));
    return;
  }
  let refused: unknown;
  try {
    const offer = await openOffer();
    if (offer) {
      open("invited");
      describeOffer(offer, state.person);
      render();
      find<HTMLElement>("#invited-title").focus();
      return;
    }
  } catch (error) {
    refused = error; // shown beside what the person would see without the link
  }
  if (state.person) await enter(state.person);
  else open("signed_out");
  if (refused) throw refused;
}

async function enter(person: Person): Promise<void> {
  const settings = await api.settings();
  useAdministrator(person.administrator);
  setTimeZone(settingsForm, settings.time_zone);
  (settingsForm.elements.namedItem("locale") as HTMLSelectElement).value = settings.locale;
  open("signed_in");
  await openSpaces(settings);
}

async function load(): Promise<void> {
  await show(await api.state());
}

useInvitations({ show, load, signIn: () => open("signed_out"), locale: () => language.value });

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

onClick("#try-again", load);
onSubmit(unlockForm, async () => show(await api.unlock(value(unlockForm, "passphrase"))));

onSubmit(signInForm, async () =>
  show(await api.signIn(value(signInForm, "login_name"), value(signInForm, "password"))),
);

onSubmit(settingsForm, async () => {
  const settings = await api.saveSettings({
    locale: value(settingsForm, "locale"),
    time_zone: value(settingsForm, "time_zone"),
  });
  if (isLocale(settings.locale)) await useLocale(settings.locale);
  showSaved("settings.saved");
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
  const saved = remembered("locale");
  whenSignedOut(load);
  currencies = await api.currencies();
  await useLocale(isLocale(saved) ? saved : negotiate(navigator.languages));
  setChoices(ownerForm, suggest());
  await run(load);
}
await start().catch(console.error);
if (document.body.dataset["state"] === "loading") document.body.dataset["state"] = "failed";

// Shows a page when the instance cannot be reached; keeps nothing else.
navigator.serviceWorker?.register("/sw.js").catch(console.error);
