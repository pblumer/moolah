// Note, counterparty and tags of a transaction.

import { api, type LabelInput, type Labels } from "./api.ts";
import { field, load, text } from "./content.ts";
import { find } from "./page.ts";
import { onForget } from "./spaces.ts";

const counterparties = find<HTMLDataListElement>("#counterparties");
const tagList = find<HTMLDataListElement>("#tags");
let tags: string[] = [];

const input = (form: HTMLFormElement, name: string) => field<HTMLInputElement>(form, name);
const options = (names: string[]) => names.map((name) => new Option("", name));

/** Adds the fields to a form that has none yet. */
export function addLabelFields(form: HTMLFormElement, area: string): void {
  const template = find<HTMLTemplateElement>("#label-fields");
  form.querySelector(area)?.append(template.content.cloneNode(true));
  const field = input(form, "tags");
  // Suggests the next tag after those before the last comma.
  field.addEventListener("input", () => {
    const before = field.value.slice(0, field.value.lastIndexOf(",") + 1);
    const chosen = split(before);
    const rest = tags.filter((tag) => !chosen.includes(tag));
    tagList.replaceChildren(...options(rest.map((tag) => [...chosen, tag].join(", "))));
  });
}

const split = (content: string) =>
  content
    .split(",")
    .map((tag) => tag.trim())
    .filter(Boolean);

export function readLabels(form: HTMLFormElement): LabelInput {
  const read = (name: string) => input(form, name).value;
  return { note: read("note"), counterparty: read("counterparty"), tags: split(read("tags")) };
}

export function fillLabels(form: HTMLFormElement, labels?: Labels): void {
  input(form, "note").value = labels?.note ?? "";
  input(form, "counterparty").value = labels?.counterparty ?? "";
  input(form, "tags").value = labels?.tags.join(", ") ?? "";
}

/** Suggests what was used before, and returns the tags. */
export async function suggestLabels(): Promise<string[]> {
  const names = await load(api.labels);
  if (!names) return [];
  tags = names.tags;
  counterparties.replaceChildren(...options(names.counterparties));
  tagList.replaceChildren(...options(tags));
  return tags;
}

/** One line for lists, or nothing. */
export function labelLine(labels?: Labels): HTMLElement | undefined {
  const content = [labels?.counterparty, labels?.note, ...(labels?.tags ?? []).map((tag) => `#${tag}`)];
  const shown = content.filter(Boolean).join(" · ");
  return shown ? text("span", shown, "labels hint") : undefined;
}

onForget(() => {
  tags = [];
  counterparties.replaceChildren();
  tagList.replaceChildren();
});
