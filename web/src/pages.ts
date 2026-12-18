// Pages of the signed-in area. The address is #/page or #/page/id.
import { attempt, clearStatus, find } from "./page.ts";

type Loader = (id: string) => Promise<void> | void;

const navigation = find<HTMLElement>("#navigation");
const pages = [...document.querySelectorAll<HTMLElement>("[data-page]")];
const loaders = new Map<string, Loader>();
let redirect: ((page: string) => string) | undefined;

let visits = 0;

/** Changes with every page shown, so that late answers can be recognized. */
export function visit(): number {
  return visits;
}

/** Sets what to load when a page is shown. */
export function onPage(name: string, loader: Loader): void {
  loaders.set(name, loader);
}

/** Enables the pages. The function may send a person to another page. */
export function enablePages(to: (page: string) => string): void {
  redirect = to;
  navigation.hidden = false;
}

export function disablePages(): void {
  redirect = undefined;
  navigation.hidden = true;
  if (location.hash.startsWith("#/")) history.replaceState(null, "", location.pathname);
}

export async function showPage(focus = true): Promise<void> {
  if (!redirect) return;
  visits++;
  const [wanted = "", id = ""] = location.hash.startsWith("#/") ? location.hash.slice(2).split("/") : [];
  const name = redirect(wanted);
  const page = pages.find((candidate) => candidate.dataset["page"] === name) ?? pages[0];
  const shown = page?.dataset["page"] ?? "";
  for (const candidate of pages) candidate.hidden = candidate !== page;
  for (const link of navigation.querySelectorAll("a")) {
    link.ariaCurrent = link.hash === `#/${page?.dataset["section"] ?? shown}` ? "page" : null;
  }
  if (focus) page?.querySelector("h1")?.focus();
  await loaders.get(shown)?.(id);
}

/** Opens a page from within an action, so that its message stays visible. */
export async function go(path: string): Promise<void> {
  history.pushState(null, "", `#/${path}`);
  await showPage();
}

// Also called for back and forward.
window.addEventListener("hashchange", () => {
  if (!redirect) return;
  clearStatus();
  void attempt(() => showPage());
});
