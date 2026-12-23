import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { test } from "node:test";

/**
 * Tools for building and testing. Read the license before adding one. None of
 * them becomes part of the program; internal/notices has what does.
 */
const reviewed: Record<string, string> = {
  "@biomejs/biome": "MIT OR Apache-2.0",
  "@types/node": "MIT",
  "axe-core": "MPL-2.0",
  typescript: "Apache-2.0",
};

const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");

test("every package is reviewed, exact, and only for development", () => {
  const manifest = JSON.parse(read("../package.json")) as Record<string, Record<string, string>>;
  assert.equal(manifest["dependencies"], undefined);
  const wanted = manifest["devDependencies"] ?? {};
  assert.deepEqual(Object.keys(wanted), Object.keys(reviewed));
  const { packages } = JSON.parse(read("../package-lock.json")) as {
    packages: Record<string, { license?: string; dev?: boolean }>;
  };
  for (const [name, license] of Object.entries(reviewed)) {
    assert.match(wanted[name] ?? "", /^\d+\.\d+\.\d+$/, name);
    assert.equal(packages[`node_modules/${name}`]?.license, license, name);
  }
  for (const [path, one] of Object.entries(packages)) if (path) assert.equal(one.dev, true, path);
});

test("axe-core is used in tests only", () => {
  for (const folder of ["../src", "../worker", "../static"])
    for (const file of readdirSync(new URL(folder, import.meta.url), {
      recursive: true,
      withFileTypes: true,
    }))
      if (file.isFile())
        assert.doesNotMatch(readFileSync(`${file.parentPath}/${file.name}`, "utf8"), /axe-core/);
});
