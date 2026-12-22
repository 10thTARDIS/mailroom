// SPDX-License-Identifier: AGPL-3.0-only

// Writes internal/servertext/catalog.gen.json from the web locale files (#298).
//
//   node scripts/gen-server-catalog.mjs          rewrite the file
//   node scripts/gen-server-catalog.mjs --check  exit 1 when the file is stale
//
// CI runs the same comparison in src/app/serverCatalog.test.ts.

import { readFileSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { createServer } from "vite";

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, "..");
const target = resolve(root, "../internal/servertext/catalog.gen.json");

const server = await createServer({ root, appType: "custom", server: { middlewareMode: true }, logLevel: "error" });
try {
  const mod = await server.ssrLoadModule("/src/app/serverCatalogFiles.ts");
  const want = mod.currentServerCatalogText();
  if (process.argv.includes("--check")) {
    let have = "";
    try {
      have = readFileSync(target, "utf8");
    } catch {
      /* missing counts as stale */
    }
    if (have !== want) {
      console.error("internal/servertext/catalog.gen.json is stale. Run: cd web && npm run gen:server-catalog");
      process.exitCode = 1;
    }
  } else {
    writeFileSync(target, want);
    console.log("wrote internal/servertext/catalog.gen.json");
  }
} finally {
  await server.close();
}
