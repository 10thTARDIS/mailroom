// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE SEND-AS WARNING IN THE REAL COMPOSER (ADR-047 §8). A Gmail OAuth account
// rewrites a From that is not one of its "Send mail as" addresses to its own,
// so the composer says so, as a visible line before Send — not behind a toggle.
// Mailroom cannot read Gmail's send-as list, so it says it for every From that
// differs from the account's own address (compose/sendAs.ts decides, and has
// its own unit tests; this proves the line reaches the person).

import "./editor/jsdomShim";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const alias = { id: "I1", accountId: "A1", email: "shop@example.net", name: "Shop", isWildcard: false, enabled: true };
const own = { id: "I2", accountId: "A1", email: "you@example.com", name: "You", isWildcard: false, enabled: true };
let identities: Record<string, typeof alias> = { I1: alias };
let record: Record<string, unknown> | null = null;

const actions = {
  sendMessage: vi.fn(),
  discardDraft: vi.fn(async () => true),
  saveDraft: vi.fn(async () => null),
  cancelSubmission: vi.fn(async () => true),
  releaseAttachment: vi.fn(),
};
const client = {
  hasCapability: () => false,
  pgpSigning: () => null,
  pgpEncrypt: () => null,
  pgpKeyExpiryWarningDays: () => null,
  recipientKeyLookup: async () => null,
  contactForAddress: async () => null,
};
vi.mock("../state", () => ({
  useApp: () => ({ actions, client, pushToast: vi.fn(), offerUndo: vi.fn() }),
  useMailState: () => ({ identities, mailboxes: {}, emails: {}, composeSnippets: [], session: null }),
}));
vi.mock("./useListVerbs", () => ({ requestPaneLeave: vi.fn() }));
vi.mock("./useAccounts", () => ({
  useAccounts: () => ({ byId: new Map(record ? [["A1", { record }]] : []) }),
}));

import { Compose } from "./Compose";

let root: Root;
let host: HTMLElement;

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

async function mount(): Promise<void> {
  await act(async () => {
    root.render(<Compose intent={{ kind: "new" }} placement="main" scope={null} onClose={vi.fn()} />);
  });
}

const warning = (): string | null => host.querySelector(".compose-sendas-warning")?.textContent ?? null;
const gmailRecord = { providerProfile: "gmail", authKind: "oauth2", authAddress: "you@example.com" };

describe("the Gmail send-as warning in compose", () => {
  it("shows the sentence, naming both addresses, when a Gmail account sends as another address", async () => {
    identities = { I1: alias };
    record = gmailRecord;
    await mount();
    const text = warning();
    expect(text).not.toBeNull();
    expect(text).toContain(
      "Gmail will send this from you@example.com, because shop@example.net is not set up as a 'Send mail as' address in Gmail.",
    );
    // Visible: a plain paragraph in the form, not inside a closed disclosure.
    expect(host.querySelector(".compose-sendas-warning")?.closest("details")).toBeNull();
  });

  // The negative controls: the line is for exactly this case and no other.
  it("says nothing when the From is the Gmail account's own address", async () => {
    identities = { I2: own } as unknown as typeof identities;
    record = gmailRecord;
    await mount();
    expect(warning()).toBeNull();
  });

  it("says nothing for an account that is not a Gmail OAuth account", async () => {
    identities = { I1: alias };
    record = { ...gmailRecord, providerProfile: "generic" };
    await mount();
    expect(warning()).toBeNull();
  });

  it("says nothing until the account record has loaded", async () => {
    identities = { I1: alias };
    record = null;
    await mount();
    expect(warning()).toBeNull();
  });
});
