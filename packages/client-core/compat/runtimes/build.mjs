// SPDX-License-Identifier: AGPL-3.0-only
// Builds out/scenarios.js: the compatibility scenarios and client-core's source in one
// file that any JavaScript runtime can load.
import { build } from "esbuild";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const swap = { "./browser": "src/browser.ts", "./env": "src/env.ts", vitest: "src/vitest.ts" };
await build({
  absWorkingDir: here,
  entryPoints: ["src/main.ts"],
  bundle: true,
  format: "iife",
  target: "es2020",
  outfile: "out/scenarios.js",
  plugins: [
    {
      name: "runtime",
      setup(b) {
        b.onResolve({ filter: /^(\.\/browser|\.\/env|vitest)$/ }, (a) => ({ path: resolve(here, swap[a.path]) }));
        b.onResolve({ filter: /^@mailroom\/client-core\// }, (a) => ({ path: resolve(here, "../../src/entries", `${a.path.split("/").pop()}.ts`) }));
      },
    },
  ],
});
