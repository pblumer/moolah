// What every page must fulfil, whatever it shows.
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import type { Page } from "./browser.ts";

/** Sizes, labels and texts of what is visible now. */
export function problemsOf(page: Page): Promise<string[]> {
  return page.evaluate<string[]>(`(() => {
    const visible = (e) => e.checkVisibility();
    const found = [];
    if (document.documentElement.scrollWidth > document.documentElement.clientWidth) found.push("wider than the screen");
    for (const e of [...document.querySelectorAll("input, select, textarea")].filter(visible)) {
      if (![...e.labels].some((l) => l.innerText.trim())) found.push("no label: " + e.name);
    }
    for (const e of [...document.querySelectorAll("a, button, input, select, textarea")].filter(visible)) {
      // In some lists the link covers its whole row.
      const area = e.closest(".accounts li, .transactions li") ?? e;
      const { left, right, top, bottom } = area.getBoundingClientRect();
      if (bottom - top < 44) found.push("small target: " + (e.name || e.id || e.innerText));
      const y = (top + bottom) / 2;
      const free = area !== e && y > 130 && y < innerHeight - 100;
      if (free && [left + 5, right - 5].some((x) => document.elementFromPoint(x, y)?.closest("a") !== e)) {
        found.push("not the whole row: " + e.innerText);
      }
      if (e.tagName === "BUTTON" && !e.innerText.trim()) found.push("button without text");
    }
    // What has the same name needs something that tells it apart.
    const known = new Set();
    const read = (ids) => (ids ?? "").split(" ").map((id) => document.getElementById(id)?.textContent ?? "").join(" ");
    for (const e of [...document.querySelectorAll("main :is(button, select, input:not([type=radio]))")].filter(visible)) {
      const group = e.closest("fieldset[aria-label]")?.ariaLabel ?? e.closest("fieldset")?.querySelector("legend")?.innerText;
      const name = e.ariaLabel ?? (e.labels?.[0]?.querySelector("span") ?? e).innerText.trim();
      const all = [name, read(e.getAttribute("aria-describedby")), group, e.closest("form")?.id].join(" | ");
      // Two equal payments, or browsers that signed in within the same minute, are really equal.
      const same = e.closest("#sessions, #import-rows");
      if (known.has(all) && !same) found.push("twice: " + all);
      known.add(all);
    }
    for (const e of [...document.querySelectorAll("[data-i18n]")].filter(visible)) {
      if (/^[a-z_]+\\.[a-z_]+$|\\{\\w+\\}/.test(e.innerText)) found.push("raw text: " + e.innerText);
    }
    return found;
  })()`);
}

/** Loads axe-core into the page. It is used in tests only and never shipped. */
export async function useAxe(page: Page): Promise<void> {
  const path = createRequire(import.meta.url).resolve("axe-core/axe.min.js");
  await page.evaluate(`${readFileSync(path, "utf8")};0`);
}

/** What axe-core reports although it is right, and why. */
const accepted: readonly { rule: string; at: RegExp; why: string }[] = [
  {
    rule: "color-contrast",
    at: /^(text\[|\.last\[|#worth-|[ap]\[data-i18n="account\.(first|none)"\]|\.button$)/,
    why: "Text in front of the drawing. test/themes.test.ts compares its color with every color of the drawing.",
  },
  {
    rule: "color-contrast",
    at: /rule\.(earlier|later)|#scenario-sums > |^div:nth-child\(3\) > dd$|^td|> td/,
    why: "Only an arrow or a dash. It has the color of all other texts and buttons.",
  },
  {
    rule: "label-content-name-mismatch",
    at: /rule\.(earlier|later)/,
    why: "The arrows have a name in words, because an arrow cannot be said.",
  },
  {
    rule: "th-has-data-cells",
    at: /^#plan$/,
    why: "The titles of the groups are rows without amounts; the other headings have cells.",
  },
];

/** Every appearance; the first is the one of new people. */
export const looks = ["mountains", "ledger", "colors"].flatMap((theme) =>
  ["light", "dark"].map((scheme) => ({ theme, scheme })),
);

/**
 * Runs axe-core: all rules once, and the contrast of colors in each of the
 * given appearances. What is hidden leaves the document meanwhile, because axe-core
 * reads it, too, and takes five times as long.
 */
export async function axe(page: Page, wanted = looks.slice(0, 1)): Promise<string[]> {
  type Found = { rule: string; at: string; why: string; look: string; aside: boolean };
  const wide = await page.evaluate<boolean>("innerWidth > 1000");
  const found = await page.evaluate<Found[]>(`(async () => {
    const away = [...document.querySelectorAll("[data-view][hidden], [data-page][hidden]")].map((element) => {
      const place = document.createComment("");
      element.replaceWith(place);
      return [element, place];
    });
    const root = document.documentElement;
    const before = { ...root.dataset };
    const found = [];
    const run = async (look, rules) => {
      const result = await axe.run(document, { resultTypes: ["violations", "incomplete"], elementRef: true, ...rules });
      for (const { id, nodes } of [...result.violations, ...result.incomplete])
        for (const node of nodes)
          found.push({
            rule: id, at: node.target.join(" "), look,
            aside: node.element.closest(".scroller") !== null,
            why: [...node.any, ...node.all, ...node.none].map((one) => one.message).join("; "),
          });
    };
    try {
      await run("", { rules: { "color-contrast": { enabled: false } } });
      // The card before signing in stands in front of the drawing and covers it.
      const sheet = new CSSStyleSheet();
      sheet.replaceSync("#scenery { display: none }");
      document.adoptedStyleSheets = [sheet];
      for (const { theme, scheme } of ${JSON.stringify(wanted)}) {
        root.dataset.theme = theme;
        root.dataset.scheme = scheme;
        // Another appearance has another font. While it arrives, texts still move.
        root.getBoundingClientRect();
        await document.fonts.ready;
        await new Promise(requestAnimationFrame);
        await run(theme + " " + scheme, { runOnly: ["color-contrast"] });
      }
    } finally {
      document.adoptedStyleSheets = [];
      Object.assign(root.dataset, before);
      for (const [element, place] of away) place.replaceWith(element);
    }
    return found;
  })()`);
  // What a narrow screen cuts off from a table is measured on the wide one.
  const cutOff = ({ aside, why }: Found) => aside && /obscured/.test(why) && !wide;
  return found
    .filter((one) => !cutOff(one))
    .filter(({ rule, at }) => !accepted.some((one) => one.rule === rule && one.at.test(at)))
    .map(({ rule, at, why, look }) => `${rule} ${look}: ${at}: ${why}`);
}
