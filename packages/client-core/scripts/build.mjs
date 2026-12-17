// SPDX-License-Identifier: AGPL-3.0-only
//
// Build the publishable package into dist/ (ADR-060 section 5): ES2022 JavaScript
// plus .d.ts files with their doc comments, from `tsc -p tsconfig.build.json`.
//
// Three things tsc does not do, done here:
//   1. The sources import each other without a file extension (what a bundler
//      resolves). Node's ES module loader, and a strict toolchain, need the
//      extension, so every relative specifier in the output is rewritten to name
//      its file (`./store` -> `./store.js`, `./jmap` -> `./jmap/index.js`).
//   2. src/platform.d.ts (the hand-written minimal web-platform types) is not an
//      output of tsc; it is copied next to the declarations that reference it.
//   3. LICENSE is copied in from the repository root (override: LICENSE_FILE), so
//      the tarball carries the licence it is distributed under.
import { execFileSync } from "node:child_process";
import { copyFileSync, existsSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const pkg = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const dist = join(pkg, "dist");

rmSync(dist, { recursive: true, force: true });
const tscBin = (() => {
  // The workspace hoists typescript to the repository root; walk up to find it.
  for (let d = pkg; ; d = dirname(d)) {
    const p = join(d, "node_modules", "typescript", "bin", "tsc");
    if (existsSync(p)) return p;
    if (dirname(d) === d) throw new Error("typescript is not installed (run npm ci)");
  }
})();
execFileSync(process.execPath, [tscBin, "-p", join(pkg, "tsconfig.build.json")], { cwd: pkg, stdio: "inherit" });

copyFileSync(join(pkg, "src", "platform.d.ts"), join(dist, "platform.d.ts"));

const license = process.env.LICENSE_FILE ?? resolve(pkg, "..", "..", "LICENSE");
if (!existsSync(license)) throw new Error(`LICENSE not found at ${license} (set LICENSE_FILE)`);
copyFileSync(license, join(pkg, "LICENSE"));

function* walk(dir) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) yield* walk(p);
    else yield p;
  }
}

// from "./x", import("./x"), export ... from "./x"
const spec = /((?:from|import\s*\()\s*)(["'])(\.{1,2}\/[^"']*|\.{1,2})\2/g;
let rewritten = 0;
for (const file of walk(dist)) {
  if (!/\.(js|d\.ts)$/.test(file)) continue;
  const src = readFileSync(file, "utf8");
  const out = src.replace(spec, (m, pre, q, s) => {
    if (/\.(js|json)$/.test(s)) return m;
    const base = resolve(dirname(file), s);
    let target;
    if (existsSync(base + ".js") || existsSync(base + ".d.ts")) target = s + ".js";
    else if (existsSync(join(base, "index.js"))) target = s.replace(/\/$/, "") + "/index.js";
    else throw new Error(`${file}: cannot resolve relative import ${s}`);
    rewritten++;
    return `${pre}${q}${target}${q}`;
  });
  if (out !== src) writeFileSync(file, out);
}
console.log(`built dist/: ${rewritten} relative specifiers given their extension`);
