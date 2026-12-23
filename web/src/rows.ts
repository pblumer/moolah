// Rows of people, sessions and invitations with what can be done about them.
import { translated } from "./content.ts";
import { render } from "./page.ts";

export function button(key: string, action: () => void): HTMLButtonElement {
  const element = translated("button", key) as HTMLButtonElement;
  element.type = "button";
  element.className = "secondary";
  element.addEventListener("click", action);
  return element;
}

/** A row with a name, what is known about it, and what can be done. */
export function row(
  id: string,
  name: HTMLElement,
  about: HTMLElement[],
  buttons: HTMLElement[],
): HTMLLIElement {
  const entry = document.createElement("li");
  const hint = document.createElement("span");
  hint.className = "hint";
  about.forEach((part, i) => {
    hint.append(...(i ? [" · ", part] : [part]));
  });
  entry.append(name, hint);
  if (buttons.length > 0) {
    const actions = document.createElement("div");
    actions.className = "actions";
    // A screen reader says to whom or what a button belongs.
    name.id = `row-${id}`;
    for (const one of buttons) one.setAttribute("aria-describedby", name.id);
    actions.append(...buttons);
    entry.append(actions);
  }
  return entry;
}

/** A button that asks again before something that is hard to take back. */
export function asking(key: string, confirm: string, action: () => void): HTMLButtonElement {
  const first = button(key, () => {
    const second = button(confirm, action);
    const about = first.getAttribute("aria-describedby");
    if (about) second.setAttribute("aria-describedby", about);
    first.replaceWith(second);
    render();
    second.focus();
  });
  return first;
}
