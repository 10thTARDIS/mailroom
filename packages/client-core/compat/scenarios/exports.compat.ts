// SPDX-License-Identifier: AGPL-3.0-only
// The package under test must export what the sign-in scenarios use. On the
// current package (CLIENT_CORE_COMPAT_KIND=current) a missing export is a RED
// test here and in every scenario that signs in; it can never turn into a skip.
// On a previous release it is reported by name and skipped, because an older
// package legitimately lacks the newer exports.
import { describe, expect, it } from "vitest";
import { env } from "./env";
import { missingExports, REQUIRED_EXPORTS, skipOnPrevious } from "./device";

describe("the package exports what an app signs in with", () => {
  it(`exports ${REQUIRED_EXPORTS.join(", ")} (${env.kind} package)`, () => {
    const gone = missingExports();
    if (env.kind === "previous") {
      // Previous releases may lack some; say which, by name.
      for (const n of gone) skipOnPrevious(`export ${n}`, true);
      return;
    }
    expect(gone, "the current package no longer exports these").toEqual([]);
  });
});
