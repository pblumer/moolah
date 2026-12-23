// Compiles the frontend into dist/, which the Go build embeds.
import { execFileSync } from "node:child_process";
import { cpSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join } from "node:path";

process.chdir(import.meta.dirname);
rmSync("dist", { recursive: true, force: true });
cpSync("static", "dist", { recursive: true });
cpSync("locales", "dist/locales", { recursive: true });
writeFileSync("dist/.gitkeep", "");

const manifest = createRequire(import.meta.url).resolve("typescript/package.json");
const tsc = join(dirname(manifest), "bin", "tsc");
for (const project of ["tsconfig.json", "tsconfig.worker.json"]) {
  execFileSync(process.execPath, [tsc, "-p", project], { stdio: "inherit" });
}
