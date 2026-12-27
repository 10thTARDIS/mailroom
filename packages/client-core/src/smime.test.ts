// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import { smimeNotice, withoutSmimeSignature } from "./smime";

describe("smimeNotice (#431)", () => {
  it("says nothing for an ordinary message", () => {
    expect(smimeNotice(null)).toBeNull();
    expect(smimeNotice(undefined)).toBeNull();
  });

  it("names the form, and the signature part only for a signed message", () => {
    expect(smimeNotice({ form: "signed", signaturePartId: "2" })).toEqual({ form: "signed", signaturePartId: "2" });
    expect(smimeNotice({ form: "encrypted", signaturePartId: "2" })?.signaturePartId).toBeNull();
    expect(smimeNotice({ form: "opaqueSigned" })).toEqual({ form: "opaqueSigned", signaturePartId: null });
  });

  it("a form it does not know says nothing", () => {
    expect(smimeNotice({ form: "verified" } as never)).toBeNull();
  });

  // NEGATIVE CONTROL: whatever the server sends, the notice carries no verdict.
  it("never carries a verdict, a signer or a trust level", () => {
    const hostile = { form: "signed", signaturePartId: "2", verified: true, signer: "Alice", trusted: true } as never;
    const notice = smimeNotice(hostile) as Record<string, unknown>;
    expect(Object.keys(notice).sort()).toEqual(["form", "signaturePartId"]);
    // Control: the key check can see an extra key.
    expect(Object.keys({ ...notice, verified: true }).sort()).not.toEqual(["form", "signaturePartId"]);
  });

  it("lists smime.p7s as the signature, leaving smime.p7m and other files alone", () => {
    const parts = [{ partId: "2" }, { partId: "3" }];
    expect(withoutSmimeSignature(parts, { form: "signed", signaturePartId: "2" })).toEqual([{ partId: "3" }]);
    expect(withoutSmimeSignature(parts, { form: "encrypted" })).toEqual(parts);
    expect(withoutSmimeSignature(parts, null)).toEqual(parts);
  });
});
