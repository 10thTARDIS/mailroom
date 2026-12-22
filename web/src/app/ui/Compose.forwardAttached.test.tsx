// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// FORWARD AS ATTACHMENT (ADR-051 §8 item 7, #456), through the real composer: the
// subject is `Fwd: …`, the body is empty (nothing of the original is quoted), and
// the original rides along as one message/rfc822 file named by its subject, carried
// by the message's own blob reference.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
vi.setConfig({ testTimeout: 60_000 });

const identity = { id: "I1", accountId: "A1", email: "me@example.com", name: "Me", isWildcard: false };
const mailState = {
  identities: { I1: identity },
  mailboxes: {},
  emails: {},
  composeSnippets: [] as unknown[],
  session: null,
};
const actions = {
  sendMessage: vi.fn(async () => null),
  discardDraft: vi.fn(async () => true),
  saveDraft: vi.fn(async () => ({ ok: false as const, reason: "test", retiredPrevious: false })),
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
  useMailState: () => mailState,
}));
vi.mock("./useListVerbs", () => ({ requestPaneLeave: vi.fn() }));

import { Compose, emlFileName } from "./Compose";
import { composeParam, parseComposeParam } from "../../core/routes";

const parent = {
  id: "P1",
  blobId: "BLOBP1",
  size: 4321,
  threadId: "T1",
  mailboxIds: {},
  keywords: {},
  isSeen: true,
  messageId: ["<p1@example.com>"],
  references: [],
  from: [{ name: "Alice", email: "alice@example.net" }],
  to: [{ name: null, email: "me@example.com" }],
  cc: [],
  subject: "Booking: the plan / v2",
  receivedAt: "2026-03-02T10:00:00Z",
  // A real attachment of the original must NOT be listed again: it is inside the .eml.
  attachments: [
    { partId: "2", blobId: "BLOBP1-2", size: 10, name: "ticket.pdf", type: "application/pdf", charset: null, disposition: "attachment", cid: null },
  ],
  textBody: [],
  htmlBody: [],
  bodyValues: {},
};

let root: Root;
let host: HTMLElement;
beforeEach(() => {
  vi.clearAllMocks();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

describe("forward as attachment", () => {
  it("opens with Fwd: as the subject, an empty body, and the original as one .eml", async () => {
    await act(async () => {
      root.render(
        <Compose intent={{ kind: "forwardAttached", parent: parent as never }} placement="full" scope={null} onClose={vi.fn()} />,
      );
    });
    for (let i = 0; i < 400 && !host.querySelector(".ProseMirror"); i += 1) {
      await act(async () => new Promise((r) => setTimeout(r, 15)));
    }
    expect(host.querySelector('input[value="Fwd: Booking: the plan / v2"]')).not.toBeNull();
    expect((host.querySelector(".ProseMirror") as HTMLElement).textContent?.trim()).toBe("");
    const text = host.textContent ?? "";
    expect(text).toContain("Booking the plan v2.eml");
    // The original's own file is inside the .eml, not a second tile.
    expect(text).not.toContain("ticket.pdf");
  });

  it("names the file after the subject, without characters a file name cannot hold", () => {
    expect(emlFileName("a/b:c*d?")).toBe("a b c d.eml");
    expect(emlFileName("")).toBe("Forwarded message.eml");
    expect(emlFileName("x".repeat(500)).length).toBe(124);
  });

  it("is its own route kind, so it survives a reload", () => {
    const p = composeParam({ forwardAttached: "P1" as never });
    expect(p).toBe("forwardeml:P1");
    expect(parseComposeParam(p)).toEqual({ forwardAttached: "P1" });
    expect(parseComposeParam("forward:P1")).toEqual({ forward: "P1" });
  });
});
