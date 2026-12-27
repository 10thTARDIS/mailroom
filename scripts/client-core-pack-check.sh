#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# The packed @mailroom/client-core must work the way an app uses it (ADR-060
# section 5): installed from the TARBALL into an empty project and imported by
# plain Node ESM, with no bundler, no TypeScript loader and no workspace link.
# Checks, in order:
#   1. `npm pack --dry-run --json` lists LICENSE, package.json, the .d.ts files and
#      the compiled entry points, and lists no compat/, src/ or test file.
#   2. The real tarball installs into a fresh project and a plain `node` script
#      imports every entry point (., ./jmap, ./sync, ./host, ./mail), each with
#      exports, and a deep import of anything else is refused.
# Requires `npm ci` at the repository root first. Leaves package.json untouched.
set -eu
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
PKG="$ROOT/packages/client-core"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

cd "$PKG"
npm run build >/dev/null
npm pack --dry-run --json 2>/dev/null > "$WORK/dry.json"
node -e '
const [{ files }] = JSON.parse(require("fs").readFileSync(process.argv[1], "utf8"));
const names = files.map((f) => f.path);
const need = ["LICENSE", "LICENSE-APP-STORES", "package.json", "README.md", "dist/index.js", "dist/index.d.ts", "dist/platform.d.ts",
  ...["jmap", "sync", "host", "mail"].flatMap((e) => [`dist/entries/${e}.js`, `dist/entries/${e}.d.ts`])];
const bad = [];
for (const n of need) if (!names.includes(n)) bad.push(`missing from the tarball: ${n}`);
for (const n of names) {
  if (/^(compat|src|scripts)\//.test(n) || /\.(test|testdata)\./.test(n) || /fixture/.test(n) || /tsconfig/.test(n))
    bad.push(`must not be in the tarball: ${n}`);
  if (!/^(dist\/|LICENSE(-APP-STORES)?$|package\.json$|README\.md$)/.test(n)) bad.push(`unexpected file in the tarball: ${n}`);
}
const dts = names.filter((n) => n.endsWith(".d.ts"));
if (dts.length < 10) bad.push(`only ${dts.length} .d.ts files; expected the whole API surface`);
if (bad.length) { console.error(bad.join("\n")); process.exit(1); }
console.log(`tarball contents ok: ${names.length} files, ${dts.length} .d.ts, LICENSE present, no compat/src/test files`);
' "$WORK/dry.json"

mkdir "$WORK/tarball" "$WORK/app"
npm pack --loglevel=warn --pack-destination "$WORK/tarball" >/dev/null
TGZ="$(ls "$WORK"/tarball/*.tgz)"
# Doc comments must survive into the declarations (ADR-060 section 5).
tar -xzOf "$TGZ" package/dist/entries/sync.d.ts package/dist/sync.d.ts 2>/dev/null | grep -q '/\*\*' \
  || { echo "FAIL: no doc comments in the packed declarations" >&2; exit 1; }

cd "$WORK/app"
cat > package.json <<'JSON'
{ "name": "pack-check-app", "version": "0.0.0", "private": true, "type": "module" }
JSON
npm install --no-audit --no-fund --ignore-scripts "$TGZ" >/dev/null
cat > check.mjs <<'JS'
const names = ["", "/jmap", "/sync", "/host", "/mail"];
let failed = false;
for (const n of names) {
  const spec = "@mailroom/client-core" + n;
  try {
    const m = await import(spec);
    const keys = Object.keys(m);
    if (keys.length === 0) throw new Error("module has no exports");
    console.log(`ok ${spec}: ${keys.length} exports`);
  } catch (e) {
    failed = true;
    console.error(`FAIL ${spec}: ${e && e.message}`);
  }
}
// Negative control: a deep import must NOT resolve, or the check above could be
// passing for a package whose exports map is not the one being enforced.
try {
  await import("@mailroom/client-core/dist/store.js");
  failed = true;
  console.error("FAIL a deep import resolved; package.json exports is not enforced");
} catch {
  console.log("ok a deep import is refused");
}
process.exit(failed ? 1 : 0);
JS
node check.mjs
