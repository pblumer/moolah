// Areas that scroll sideways. The keyboard reaches them only while there is
// something to scroll; otherwise they would be a stop without a purpose.
import { text } from "./content.ts";

function update(area: HTMLElement): void {
  if (area.scrollWidth > area.clientWidth) area.tabIndex = 0;
  else area.removeAttribute("tabindex");
}

const sizes = new ResizeObserver((entries) => {
  for (const { target } of entries) update(target as HTMLElement);
});
function watch(area: HTMLElement): void {
  sizes.observe(area);
  new MutationObserver(() => update(area)).observe(area, { childList: true, subtree: true });
}
for (const area of document.querySelectorAll<HTMLElement>(".scroller")) watch(area);

/** Puts a table of amounts into such an area; the key names it. */
export function scrolling(table: HTMLTableElement, key: string): HTMLElement {
  const area = text("div", "", "scroller plan");
  area.setAttribute("role", "group");
  area.dataset["i18nLabel"] = key;
  area.append(table);
  watch(area);
  return area;
}
