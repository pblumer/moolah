// The theme and whether it is light or dark. The stylesheet does the rest.

import { type Appearance, api } from "./api.ts";
import { redraw } from "./mountains.ts";
import { attempt, find, remember, remembered, showSaved, value } from "./page.ts";

const form = find<HTMLFormElement>("#appearance");

/** Shows the page like this. The browser remembers it for the sign-in page. */
export function useAppearance(chosen: Appearance): void {
  for (const name of ["theme", "scheme"] as const) {
    document.documentElement.dataset[name] = chosen[name];
    (form.elements.namedItem(name) as RadioNodeList).value = chosen[name];
    remember(name, chosen[name]);
  }
  // Phones color the edge of the screen like the top of the page.
  find<HTMLMetaElement>('meta[name="theme-color"]').content = getComputedStyle(find("#top")).backgroundColor;
  redraw();
}

useAppearance({ theme: remembered("theme") ?? "mountains", scheme: remembered("scheme") ?? "device" });

// Every choice works at once. The order matters if somebody chooses quickly.
let saving = Promise.resolve();
form.addEventListener("change", () => {
  const chosen = { theme: value(form, "theme"), scheme: value(form, "scheme") };
  useAppearance(chosen);
  saving = saving.then(() =>
    attempt(async () => {
      await api.saveAppearance(chosen);
      showSaved("settings.saved");
    }),
  );
});
