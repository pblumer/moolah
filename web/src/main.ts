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

let latestRequest = 0;

async function show(locale: Locale): Promise<void> {
  const current = ++latestRequest;
  const response = await fetch(`/locales/${locale}.json`);
  if (!response.ok) throw new Error(`Loading language ${locale} failed: ${response.status}`);
  const messages = (await response.json()) as Messages;
  if (current !== latestRequest) return; // a newer choice was made meanwhile

  const name = document.querySelector<HTMLMetaElement>('meta[name="application-name"]')?.content ?? "";
  for (const element of document.querySelectorAll<HTMLElement>("[data-i18n]")) {
    element.textContent = translate(messages, element.dataset["i18n"] ?? "", { name });
  }
  document.documentElement.lang = locale;
}

const saved = savedLocale();
const initial = isLocale(saved) ? saved : negotiate(navigator.languages);

const select = document.querySelector<HTMLSelectElement>("#language");
if (select) {
  select.value = initial;
  select.addEventListener("change", () => {
    if (!isLocale(select.value)) return;
    saveLocale(select.value);
    show(select.value).catch(console.error);
  });
}
show(initial).catch(console.error);
