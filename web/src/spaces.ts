// The area after sign-in: navigation, choice of space and its settings.
import { ApiError, api, type Settings, type Space, type SpaceDetails } from "./api.ts";
import { describeChoices, suggest } from "./choices.ts";
import { clearStatus, find, onSubmit, remember, remembered, render, showSaved, value } from "./page.ts";

const choice = find<HTMLSelectElement>("#space");
const editForm = find<HTMLFormElement>("#edit-space");
const newForm = find<HTMLFormElement>("#new-space");
const navigation = find<HTMLElement>("#navigation");
const pages = [...document.querySelectorAll<HTMLElement>("[data-page]")];

for (const place of document.querySelectorAll(".space-fields")) {
  place.append(find<HTMLTemplateElement>("#space-fields").content.cloneNode(true));
}

let opened = false;
let spaces: Space[] = [];
let defaults: Omit<SpaceDetails, "name"> = { currency: "", fiscal_year_start_month: 1 };

export function describeSpaces(locale: string, currencies: readonly string[]): void {
  for (const form of [editForm, newForm]) describeChoices(form, locale, currencies);
}

function current(): Space | undefined {
  return spaces.find(({ id }) => id === choice.value) ?? spaces[0];
}

function fillForm(form: HTMLFormElement, details: SpaceDetails): void {
  for (const [name, content] of Object.entries(details)) {
    (form.elements.namedItem(name) as HTMLInputElement | HTMLSelectElement).value = String(content);
  }
}

function readForm(form: HTMLFormElement): SpaceDetails {
  return {
    name: value(form, "name"),
    currency: value(form, "currency"),
    fiscal_year_start_month: Number(value(form, "fiscal_year_start_month")),
  };
}

/** Writes the current space into all pages. */
function fillPages(): void {
  const space = current();
  find<HTMLElement>("#space-choice").hidden = !space;
  navigation.hidden = !opened;
  fillForm(newForm, { name: "", ...defaults });
  if (!space) return;
  find<HTMLElement>("#overview-title").textContent = space.name;
  find<HTMLElement>("#overview-kind").dataset["i18n"] = `kind.${space.kind}`;
  find<HTMLElement>("#space-role").dataset["i18n"] = `role.${space.role}`;
  const { name, currency, fiscal_year_start_month } = space;
  fillForm(editForm, { name, currency, fiscal_year_start_month });
  for (const field of editForm.elements) {
    (field as HTMLInputElement | HTMLSelectElement | HTMLButtonElement).disabled = space.role !== "owner";
  }
  render();
}

async function refresh(selected?: string): Promise<void> {
  const wanted = selected ?? (choice.value || remembered("space"));
  spaces = await api.spaces();
  choice.replaceChildren(...spaces.map(({ id, name }) => new Option(name, id)));
  const space = spaces.find(({ id }) => id === wanted) ?? spaces[0];
  if (space) choice.value = space.id;
  fillPages();
}

function showPage(focus: boolean): void {
  if (!opened) return;
  const wanted = location.hash.startsWith("#/") ? location.hash.slice(2) : "overview";
  // Without a space, for example after an update, first create one.
  const name = spaces.length === 0 && wanted !== "settings" ? "new-space" : wanted;
  const page = pages.find((candidate) => candidate.dataset["page"] === name) ?? pages[0];
  for (const candidate of pages) candidate.hidden = candidate !== page;
  for (const link of navigation.querySelectorAll("a")) {
    link.ariaCurrent = link.hash === `#/${page?.dataset["page"]}` ? "page" : null;
  }
  if (focus) page?.querySelector("h1")?.focus();
}

/** Shows the area. The settings suggest the values for new spaces. */
export async function openSpaces(settings: Settings): Promise<void> {
  setDefaults(settings);
  opened = true;
  await refresh();
  showPage(true);
}

export function setDefaults(settings: Settings): void {
  const suggested = suggest();
  defaults = {
    currency: settings.currency || suggested.currency,
    fiscal_year_start_month: settings.fiscal_year_start_month || suggested.fiscal_year_start_month,
  };
  fillForm(newForm, { name: "", ...defaults });
}

/** Hides the area and forgets its contents, for example after signing out. */
export function closeSpaces(): void {
  opened = false;
  spaces = [];
  choice.replaceChildren();
  fillPages();
  find<HTMLElement>("#overview-title").textContent = "";
  if (location.hash.startsWith("#/")) history.replaceState(null, "", location.pathname);
}

window.addEventListener("hashchange", () => {
  if (opened) clearStatus();
  showPage(true);
});

choice.addEventListener("change", () => {
  remember("space", choice.value);
  clearStatus();
  fillPages();
});

onSubmit(editForm, async () => {
  const space = current();
  if (!space) return;
  try {
    await api.updateSpace(space, readForm(editForm));
  } catch (error) {
    if (error instanceof ApiError && error.code === "changed_meanwhile") await refresh();
    throw error;
  }
  await refresh();
  showSaved("settings.saved");
});

onSubmit(newForm, async () => {
  const created = await api.createSpace(value(newForm, "kind"), readForm(newForm));
  remember("space", created.id);
  await refresh(created.id);
  history.replaceState(null, "", "#/overview");
  showPage(true);
  showSaved("space.created");
});
