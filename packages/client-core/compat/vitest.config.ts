// SPDX-License-Identifier: AGPL-3.0-only
import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    include: ["scenarios/**/*.compat.ts"],
    environment: "node",
    // One server, one operator: the scenarios share it and run in file order.
    fileParallelism: false,
    testTimeout: 60_000,
    hookTimeout: 120_000,
    server: {
      deps: {
        // The package ships TypeScript source (ADR-060: no build step yet), exactly
        // as it reaches an app bundler. Vitest leaves node_modules alone by default,
        // so it is named here to be transformed like an app's own bundler would.
        // This changes HOW the source is run, never WHICH files can be imported:
        // package.json `exports` still decides that (see resolve.compat.ts).
        inline: [/@mailroom\/client-core/],
      },
    },
  },
});
