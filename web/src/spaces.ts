// The area after sign-in: navigation, choice of space and its settings.
import { ApiError, api, type Defaults, type Settings, type Space, type SpaceDetails } from "./api.ts";
import { describeChoices, suggest } from "./choices.ts";
import {
  askAgain,
  attempt,
  clearStatus,
  find,
  onClick,
  onSubmit,
  remember,
  remembered,
  render,
  showSaved,
  value,
} from "./page.ts";
import { disablePages, enablePages, go, showPage } from "./pages.ts";

const choice = find<HTMLSelectElement>("#space");
const editForm = find<HTMLFormElement>("#edit-space");
const newForm = find<HTMLFormElement>("#new-space");

for (const place of document.querySelectorAll(".space-fields")) {
  place.append(find<HTMLTemplateElement>("#space-fields").content.cloneNode(true));
}

let spaces: Space[] = [];
let defaults: Omit<SpaceDetails, "name"> = {
  currency: "",
  fiscal_year_start_month: 1,
  keep_originals: false,
  keep_months: 0,
};

export function describeSpaces(locale: string, currencies: readonly string[]): void {
  for (const form of [editForm, newForm]) describeChoices(form, locale, currencies);
}

const forget: (() => void)[] = [];

/** Registers how to remove data of the space from the page. */
export function onForget(action: () => void): void {
  forget.push(action);
}

/** Whether the role may record and change something. */
export function mayPost(space: Space | undefined): boolean {
  return space?.role === "owner" || space?.role === "editor";
}

/** Whether the role may prepare imports. */
export function mayPrepare(space: Space | undefined): boolean {
  return mayPost(space) || space?.role === "reviewer";
}

export function currentSpace(): Space | undefined {
  return spaces.find(({ id }) => id === choice.value) ?? spaces[0];
}

/** Other spaces in which the person can record something. */
export function otherSpaces(): Space[] {
  return spaces.filter((space) => space.id !== currentSpace()?.id && mayPost(space));
}

export function spaceName(id: string): string {
  return spaces.find((one) => one.id === id)?.name ?? "";
}

/** Changes to another space and opens a page there. */
export async function openInSpace(id: string, path: string): Promise<void> {
  choice.value = id;
  remember("space", id);
  fillPages();
  await go(path);
}

function fillForm(form: HTMLFormElement, details: SpaceDetails): void {
  for (const [name, content] of Object.entries(details)) {
    const field = form.elements.namedItem(name) as HTMLInputElement | HTMLSelectElement | null;
    if (!field) continue; // the model is chosen after creating a space
    if (typeof content === "boolean") (field as HTMLInputElement).checked = content;
    else field.value = String(content);
  }
}

function readForm(form: HTMLFormElement): SpaceDetails {
  return {
    name: value(form, "name"),
    currency: value(form, "currency"),
    fiscal_year_start_month: Number(value(form, "fiscal_year_start_month")),
    keep_originals: (form.elements.namedItem("keep_originals") as HTMLInputElement).checked,
    keep_months: Number(value(form, "keep_months")),
    model_address: value(form, "model_address").trim(),
    model_name: value(form, "model_name").trim(),
  };
}

function askDeletion(asking: boolean): void {
  find<HTMLElement>("#delete-originals").hidden = asking;
  find<HTMLElement>("#confirm-originals").hidden = !asking;
}

/** Writes the current space into all pages. */
function fillPages(): void {
  const space = currentSpace();
  find<HTMLElement>("#space-choice").hidden = !space;
  find<HTMLElement>("#record").hidden = !mayPost(space);
  fillForm(newForm, { name: "", ...defaults });
  for (const link of document.querySelectorAll<HTMLElement>("[data-several]"))
    link.hidden = spaces.length < 2;
  if (!space) return;
  find<HTMLElement>("#overview-title").textContent = space.name;
  find<HTMLElement>("#space-kind").dataset["i18n"] = `kind.${space.kind}`;
  find<HTMLElement>("#space-role").dataset["i18n"] = `role.${space.role}`;
  const {
    name,
    currency,
    fiscal_year_start_month,
    keep_originals,
    keep_months,
    model_address = "",
    model_name = "",
  } = space;
  fillForm(editForm, {
    name,
    currency,
    fiscal_year_start_month,
    keep_originals,
    keep_months,
    model_address,
    model_name,
  });
  find<HTMLElement>("#to-members").hidden = space.kind !== "shared";
  find<HTMLElement>("#to-export").hidden = !mayPost(space);
  find<HTMLElement>("#stored-files").hidden = space.role !== "owner";
  find<HTMLElement>("#to-activity").hidden = space.role !== "owner";
  askDeletion(false);
  for (const field of editForm.elements) {
    (field as HTMLInputElement | HTMLSelectElement | HTMLButtonElement).disabled = space.role !== "owner";
  }
  render();
}

/** Loads the spaces again, for example after a role changed. */
export async function refresh(selected?: string): Promise<void> {
  const wanted = selected ?? (choice.value || remembered("space"));
  spaces = await api.spaces();
  choice.replaceChildren(...spaces.map(({ id, name }) => new Option(name, id)));
  const space = spaces.find(({ id }) => id === wanted) ?? spaces[0];
  if (space) choice.value = space.id;
  fillPages();
}

/** Shows the area. The settings suggest the values for new spaces. */
export async function openSpaces(settings: Settings): Promise<void> {
  setDefaults(settings);
  await refresh();
  // Without a space, for example after an update, first create one.
  enablePages((page) => (spaces.length === 0 && page !== "settings" ? "new-space" : page));
  await showPage();
}

export function setDefaults(settings: Defaults): void {
  const suggested = suggest();
  defaults = {
    currency: settings.currency || suggested.currency,
    fiscal_year_start_month: settings.fiscal_year_start_month || suggested.fiscal_year_start_month,
    keep_originals: false,
    keep_months: 0,
  };
  fillForm(newForm, { name: "", ...defaults });
}

/** Hides the area and forgets its contents, for example after signing out. */
export function closeSpaces(): void {
  spaces = [];
  for (const action of forget) action();
  choice.replaceChildren();
  fillPages();
  find<HTMLElement>("#overview-title").textContent = "";
  disablePages();
}

choice.addEventListener("change", () => {
  remember("space", choice.value);
  clearStatus();
  fillPages();
  // An address with an ID belongs to the previous space.
  if (location.hash.split("/").length > 2) history.replaceState(null, "", "#/overview");
  void attempt(() => showPage(false));
});

onSubmit(editForm, async () => {
  const space = currentSpace();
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

onClick("#delete-originals", async () => {
  askDeletion(true);
  askAgain(find("#confirm-originals"));
});
onClick("#confirm-originals", async () => {
  const space = currentSpace();
  if (!space) return;
  await api.deleteOriginals(space.id);
  askDeletion(false);
  showSaved("original.all_deleted");
});

onSubmit(newForm, async () => {
  const created = await api.createSpace(value(newForm, "kind"), readForm(newForm));
  remember("space", created.id);
  await refresh(created.id);
  await go("overview");
  showSaved("space.created");
});
