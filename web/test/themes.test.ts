import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

const css = readFileSync(new URL("../static/style.css", import.meta.url), "utf8");
const names = ["mountains", "ledger", "colors"];
const values = names.map((name) => {
  const block =
    css.match(new RegExp(`\\n  (?::root,\\n  )?\\[data-theme="${name}"\\] \\{([^}]*)\\}`))?.[1] ?? "";
  return new Map(
    [...block.matchAll(/(--[\w-]+):\s*([^;]+);/g)].map(([, key = "", value = ""]) => [key, value]),
  );
});

test("every theme sets the same values", () => {
  const all = [...(values[0]?.keys() ?? [])];
  assert.ok(all.length > 40);
  for (const theme of values) assert.deepEqual([...theme.keys()], all);
  // The rest of the stylesheet uses only what the themes set.
  const others = new Set(["--share", "--category", "--on-category"]);
  for (const [, key = ""] of css.matchAll(/var\((--[\w-]+)/g))
    assert.ok(all.includes(key) || others.has(key), key);
});

function luminance(hex: string): number {
  const [r = 0, g = 0, b = 0] = [1, 3, 5].map((at) => {
    const part = Number.parseInt(hex.slice(at, at + 2), 16) / 255;
    return part <= 0.04045 ? part / 12.92 : ((part + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [low = 0, high = 0] = [luminance(a), luminance(b)].sort((x, y) => x - y);
  return (high + 0.05) / (low + 0.05);
}

test("texts are readable in every theme, light and dark", () => {
  const pairs: [string, string][] = [
    ["--text", "--ground"],
    ["--text", "--card"],
    ["--text", "--tint"],
    ["--text", "--notice"],
    ["--soft", "--ground"],
    ["--soft", "--card"],
    ["--link", "--ground"],
    ["--link", "--card"],
    ["--on-chosen", "--chosen"],
    ["--on-hero", "--hero"],
    ["--on-hero-soft", "--hero"],
    ["--hero-accent", "--hero"],
    ["--on-side", "--side"],
    ["--side-soft", "--side"],
    ["--on-side-current", "--side-current"],
    ["--on-nav", "--nav"],
    ["--nav-current", "--nav"],
    ["--on-strip", "--strip"],
    ["--on-accent", "--accent"],
    ["--good", "--ground"],
    ["--good", "--card"],
    ["--good", "--saved-ground"],
    ["--error", "--error-ground"],
  ];
  // The colors of the areas and categories in "colors"
  const extra = [
    ...css.matchAll(/\[data-theme="colors"\]\s+(?::is\(\s*)?\[data-(page|color)="[^{]*\{([^}]*)\}/g),
  ];
  assert.equal(extra.length, 13);
  values.forEach((theme, i) => {
    for (const side of [0, 1]) {
      const color = (value = ""): string => {
        const name = value.match(/^var\((.+)\)$/)?.[1];
        if (name) return color(theme.get(name));
        const found = value.match(/#[0-9a-f]{6}/g) ?? [];
        assert.ok(found.length > 0, value);
        return found[found.length > 1 ? side : 0] ?? "";
      };
      const check = (front: string, back: string, what: string) => {
        const is = contrast(color(front), color(back));
        assert.ok(is >= 4.5, `${names[i]}, ${side ? "dark" : "light"}, ${what}: ${is.toFixed(2)}`);
      };
      for (const [front, back] of pairs) {
        check(theme.get(front) ?? "", theme.get(back) ?? "", `${front} on ${back}`);
      }
      // The drawing of the net worth: labels stand in its front, and in the
      // theme with steps on the band; the total stands before what is behind.
      const under = theme.get("--chart") === "steps" ? "--hero" : "--chart-near";
      for (const label of ["--chart-label", "--chart-value"])
        check(theme.get(label) ?? "", theme.get(under) ?? "", `${label} on ${under}`);
      if (theme.get("--chart-far") !== "transparent")
        for (const front of ["--on-hero", "--on-hero-soft", "--hero-accent"])
          check(theme.get(front) ?? "", theme.get("--chart-far") ?? "", `${front} on --chart-far`);
      if (names[i] !== "colors") continue;
      for (const [, kind, block = ""] of extra) {
        const get = (key: string) => block.match(new RegExp(`${key}: ([^;]+);`))?.[1] ?? "";
        if (kind === "color") check(get("--on-category"), get("--category"), block);
        else
          for (const on of ["--on-hero", "--on-hero-soft", "--hero-accent"])
            check(theme.get(on) ?? "", get("--hero"), on + block);
      }
    }
  });
});
