// SPDX-License-Identifier: AGPL-3.0-only
//
// What an app can import, and what it cannot (ADR-060 section 5, step 2): the
// package is installed from its tarball and only the entry points in its `exports`
// resolve. A negative control proves the check can fail: an internal path must be
// REFUSED, otherwise "only published entry points resolve" is an assertion about a
// resolver that resolves everything.
import { createRequire } from "node:module";
import { describe, expect, it } from "vitest";

const PUBLISHED = ["", "/jmap", "/sync", "/host", "/mail"];

describe("published entry points", () => {
  for (const sub of PUBLISHED) {
    it(`resolves @mailroom/client-core${sub}`, async () => {
      const mod = await import(/* @vite-ignore */ `@mailroom/client-core${sub}`);
      expect(Object.keys(mod).length).toBeGreaterThan(0);
    });
  }
});

describe("internal paths (negative control)", () => {
  // Resolved by Node's own resolver against the INSTALLED package, so it answers
  // for any app, not only for this test runner's.
  const req = createRequire(import.meta.url);
  // dist/ is what the tarball ships (src/ is not packed); both must be refused.
  for (const internal of ["dist/store.js", "dist/entries/sync.js", "dist/jmap/client.js", "src/store", "src/entries/sync.ts", "compat/anything"]) {
    it(`refuses @mailroom/client-core/${internal}`, () => {
      // The code matters: "not exported" is the package's `exports` map refusing,
      // where "cannot find" would only mean the file is absent.
      let code: unknown = null;
      try {
        req.resolve(`@mailroom/client-core/${internal}`);
      } catch (e) {
        code = (e as { code?: unknown }).code;
      }
      expect(code).toBe("ERR_PACKAGE_PATH_NOT_EXPORTED");
    });
  }
  it("refuses it through the test runner's resolver too", async () => {
    // A variable specifier: a literal one is resolved while the file is transformed,
    // which would fail the whole suite instead of this one assertion.
    const internal = ["@mailroom/client-core", "dist/store.js"].join("/");
    await expect(import(/* @vite-ignore */ internal)).rejects.toThrow();
  });
  it("is refused although the file is really in the tarball", async () => {
    const { existsSync } = await import("node:fs");
    const pkgJson = req.resolve("@mailroom/client-core/package.json");
    expect(existsSync(pkgJson.replace(/package\.json$/, "dist/store.js"))).toBe(true);
  });
  it("can fail: a published subpath does resolve with the same resolver", () => {
    // Without this the refusals above could be a resolver that fails on everything.
    expect(() => req.resolve("@mailroom/client-core/package.json")).not.toThrow();
  });
});
