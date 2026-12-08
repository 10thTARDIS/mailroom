// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { gmailSendAsWarning } from "./sendAs";

const gmail = { providerProfile: "gmail", authKind: "oauth2" as const, authAddress: "you@example.com" };

describe("gmailSendAsWarning", () => {
  it("warns when the From differs from the Gmail account's own address", () => {
    expect(gmailSendAsWarning("shop@example.net", gmail)).toEqual({
      account: "you@example.com",
      alias: "shop@example.net",
    });
  });

  it("says nothing for the account's own address, in any case", () => {
    expect(gmailSendAsWarning("you@example.com", gmail)).toBeNull();
    expect(gmailSendAsWarning("You@Example.COM", gmail)).toBeNull();
  });

  it("says nothing before the account has loaded, or without an address to name", () => {
    expect(gmailSendAsWarning("shop@example.net", null)).toBeNull();
    expect(gmailSendAsWarning("shop@example.net", undefined)).toBeNull();
    expect(gmailSendAsWarning("shop@example.net", { ...gmail, authAddress: null })).toBeNull();
  });

  // The negative controls: the warning is for a Gmail OAuth account only.
  it("says nothing for an account that is not a Gmail OAuth account", () => {
    expect(gmailSendAsWarning("shop@example.net", { ...gmail, providerProfile: "generic" })).toBeNull();
    expect(gmailSendAsWarning("shop@example.net", { ...gmail, authKind: "password" })).toBeNull();
    expect(gmailSendAsWarning("shop@example.net", { ...gmail, providerProfile: "microsoft" })).toBeNull();
  });

  it("does not warn about a catch-all address that is still being typed", () => {
    expect(gmailSendAsWarning("", gmail)).toBeNull();
    expect(gmailSendAsWarning("@example.net", gmail)).toBeNull();
    expect(gmailSendAsWarning("shop@", gmail)).toBeNull();
  });
});
