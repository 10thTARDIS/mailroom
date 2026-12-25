// SPDX-License-Identifier: AGPL-3.0-only

/// <reference types="vitest/config" />
// A TYPE-ONLY reference, deliberately: it teaches vite's `defineConfig` about
// the `test` block below without importing anything from vitest at config-load
// time, so `vite build` (and the image build, which runs it) never depends on a
// test runner being installed.

import { defaultClientConditions, defaultServerConditions, defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Vite config for the Mailroom web app (spec docs/mailroom-spec.md §12).
//
// Same-origin deployment: the Go server serves this build's dist/ output at "/"
// (cmd/mailroom webHandler → http.FileServer over config.WebRoot, /srv/web in
// the image), and JMAP/auth live on the same origin — so there is no CORS, no
// bearer token, and no base-path rewriting.
//
// The dev server proxies the API to a locally running `mailroom` so
// `npm run dev` works against a real backend (MAILROOM_API overrides the target).
const target = process.env["MAILROOM_API"] ?? "http://127.0.0.1:8080";

export default defineConfig({
  plugins: [react()],
  // The web app builds @mailroom/client-core from its TypeScript source through
  // the workspace link, via the package's "source" export condition (the
  // published tarball carries compiled dist/ instead, ADR-060 section 5). tsconfig.json
  // sets the same condition for the type checker.
  resolve: { conditions: ["source", ...defaultClientConditions] },
  // Tests run through the server-side resolver, which does not read
  // resolve.conditions: without these the workspace package is externalised to
  // Node, which looks for the unbuilt dist/ and fails to resolve.
  ssr: { resolve: { conditions: ["source", ...defaultServerConditions], externalConditions: ["source"] } },
  // ⚠ `css: true` IS LOAD-BEARING FOR ONE TEST (#514). Vitest stubs CSS imports
  // to the empty string by default — including `import "./tokens.css?raw"` —
  // and prefs.readingComfort.test.ts reads that stylesheet to prove the five
  // `html[data-text-size]` font sizes are the same five numbers prefs.ts's
  // TEXT_SIZE_PX names. With the stub the regex matched nothing, the test
  // compared two empty lists and PASSED, which is the exact shape of a check
  // that cannot fail. Nothing else in the suite imports a stylesheet, so this
  // costs the run nothing.
  // reactWork lets the tests' settle() know when React has finished drawing.
  test: { css: true, setupFiles: ["./src/testing/reactWork.ts"] },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    sourcemap: true,
  },
  server: {
    // ⚠ A TEST READS FILES OUTSIDE web/ (`?raw` imports of docs/mcp.md, Go
    // source, and the server's rendered pages in internal/oauthserver/testdata,
    // for the twins that must not drift). Under the jsdom environment vite
    // refuses a file outside the project root unless it is allowed, as
    // "Denied ID". Only those directories are allowed, not the repository
    // root, so the dev server cannot serve anything else outside web/ (setting
    // `allow` replaces vite's default, hence "." for web/ itself).
    // The workspace's own packages and its lockfile are read the same way: the
    // client-core's source (symlinked into node_modules, resolved to its real
    // path) and the root lockfile that supplyChain/checkLock.test.ts checks.
    fs: { allow: [".", "../docs", "../internal/oauthserver/testdata", "../internal/servertext", "../cmd/mailroom", "../packages", "../package-lock.json"] },
    proxy: {
      "/jmap": { target, changeOrigin: false },
      "/.well-known/jmap": { target, changeOrigin: false },
      "/auth": { target, changeOrigin: false },
    },
  },
});
