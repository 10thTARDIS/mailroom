// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// A REPLY OR FORWARD NEVER ALTERS THE ORIGINAL (ADR-051 section 8, #456), through
// the real composer: the editor holds only the user's text, the original is a
// read-only preview in the reader's sandboxed frame below it, "Remove the
// original" is an explicit choice, and what a send or a save carries is the
// user's text plus a `quoteOf` naming the original (the SERVER builds the rest).
// An encrypted original keeps today's escaped plain-text quote, pinned here.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
vi.setConfig({ testTimeout: 60_000 });

const identity = { id: "I1", accountId: "A1", email: "me@example.com", name: "Me", isWildcard: false };
const mailState: {
  identities: Record<string, unknown>;
  mailboxes: object;
  emails: Record<string, unknown>;
  composeSnippets: unknown[];
  remoteAllows: object;
  session: null;
} = {
  identities: { I1: identity },
  mailboxes: {},
  emails: {},
  composeSnippets: [],
  remoteAllows: {},
  session: null,
};
const actions = {
  sendMessage: vi.fn(async () => null),
  discardDraft: vi.fn(async () => true),
  saveDraft: vi.fn(async () => ({ ok: false as const, reason: "test", retiredPrevious: false })),
  cancelSubmission: vi.fn(async () => true),
  releaseAttachment: vi.fn(),
};
const sync = { loadEmails: vi.fn(async () => ({ notFound: [] as string[], failed: false })) };
const client = {
  hasCapability: () => false,
  pgpSigning: () => null,
  pgpEncrypt: () => null,
  pgpKeyExpiryWarningDays: () => null,
  recipientKeyLookup: async () => null,
  contactForAddress: async () => null,
  imageProxyEnabled: () => false,
  blobUrl: () => "",
  fetchInlineImage: async () => null,
};
vi.mock("../state", () => ({
  useApp: () => ({ actions, client, sync, pushToast: vi.fn(), offerUndo: vi.fn() }),
  useMailState: () => mailState,
}));
vi.mock("./useListVerbs", () => ({ requestPaneLeave: vi.fn() }));

import "./editor/jsdomShim";
import { Compose, attributionLines, openingBodies } from "./Compose";
import { t } from "../i18n";

const part = (over: Record<string, unknown>) => ({
  partId: "1", blobId: "B1", size: 100, name: null, type: "text/html", charset: null, disposition: null, cid: null, ...over,
});
const htmlPart = part({ partId: "h", blobId: "BH", type: "text/html" });
const textPart = part({ partId: "t", blobId: "BT", type: "text/plain" });

// A booking-shaped original: layout tables and a picture from the web, which the
// editor could not hold. It must NOT be in the editor; the preview shows it.
const HTML = '<table role="presentation"><tr><td><img src="https://img.example.com/logo.png" width="100" height="40"> Booking <b>ABC123</b></td></tr></table>';

function parentOf(over: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    id: "P1", blobId: "BLOBP1", size: 999, threadId: "T1", mailboxIds: {}, keywords: {}, isSeen: true,
    messageId: ["<p1@example.com>"], references: [],
    from: [{ name: "Alice", email: "alice@example.net" }],
    to: [{ name: null, email: "me@example.com" }], cc: [],
    subject: "the plan", receivedAt: "2026-03-02T10:00:00Z", attachments: [],
    textBody: [textPart], htmlBody: [htmlPart],
    bodyValues: {
      h: { value: HTML, isEncodingProblem: false, isTruncated: false },
      t: { value: "Booking ABC123", isEncodingProblem: false, isTruncated: false },
    },
    ...over,
  };
}

let root: Root;
let host: HTMLElement;
const settle = (): Promise<void> => new Promise((r) => setTimeout(r, 15));
async function until(cond: () => boolean, what: string): Promise<void> {
  for (let i = 0; i < 1500; i += 1) {
    if (cond()) return;
    await act(async () => settle());
  }
  throw new Error(`timed out waiting for ${what}`);
}

type Intent = "reply" | "replyAll" | "forward";
async function open(kind: Intent, parent: Record<string, unknown>): Promise<void> {
  await act(async () => {
    root.render(<Compose intent={{ kind, parent: parent as never }} placement="full" scope={null} onClose={vi.fn()} />);
  });
  await until(() => host.querySelector(".ProseMirror") !== null, "the editor");
}
async function openDraft(draft: Record<string, unknown>): Promise<void> {
  await act(async () => {
    root.render(<Compose intent={{ kind: "draft", draft: draft as never }} placement="full" scope={null} onClose={vi.fn()} />);
  });
  await until(() => host.querySelector(".ProseMirror") !== null, "the editor");
}

type Sent = { html?: string; text?: string; quoteOf?: { emailId: string; kind: string; attribution?: string[]; acceptPlain?: boolean }; attachments?: unknown[] };
async function sent(): Promise<Sent> {
  actions.sendMessage.mockClear();
  const form = host.querySelector("form") as HTMLFormElement;
  await act(async () => {
    form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
  const call = actions.sendMessage.mock.calls[0] as unknown as [Sent] | undefined;
  if (!call) throw new Error("nothing was sent (the form refused)");
  return call[0];
}
const button = (label: string): HTMLButtonElement | undefined =>
  Array.from(host.querySelectorAll("button")).find((b) => b.textContent?.trim() === label);
const editorText = (): string => (host.querySelector(".ProseMirror") as HTMLElement).textContent ?? "";
const header = (p: Record<string, unknown>): string =>
  t("compose.quoteHeader", { who: "Alice", date: new Date(p["receivedAt"] as string).toLocaleString() });

beforeEach(() => {
  vi.clearAllMocks();
  mailState.composeSnippets = [];
  mailState.emails = {};
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

describe("the editor holds only the user's own text", () => {
  for (const kind of ["reply", "replyAll", "forward"] as const) {
    it(`${kind}: nothing of the original is in the editor, and it is previewed below`, async () => {
      await open(kind, parentOf());
      expect(editorText()).not.toContain("Booking");
      expect(editorText()).not.toContain(header(parentOf()));
      expect(host.querySelector(".ProseMirror table, .ProseMirror img, .ProseMirror blockquote")).toBeNull();
      const preview = host.querySelector("section.compose-original") as HTMLElement;
      expect(preview).not.toBeNull();
      // The reader's own frame: sandboxed, and the only iframe in the composer.
      const frame = preview.querySelector("iframe.message-html") as HTMLIFrameElement;
      expect(frame).not.toBeNull();
      expect(frame.getAttribute("sandbox")).toBeTruthy();
      expect(frame.getAttribute("sandbox")).not.toContain("allow-same-origin");
      // The original, as the reader would show it, with the remote picture still
      // blocked (parked by the server in real use; here the frame is the reader's).
      expect(frame.getAttribute("srcdoc")).toContain("Booking");
      expect(button(t("compose.removeOriginal"))).toBeDefined();
    });
  }

  it("a send names the original and carries none of it", async () => {
    const parent = parentOf();
    await open("reply", parent);
    const out = await sent();
    expect(out.quoteOf).toEqual({ emailId: "P1", kind: "reply", attribution: [header(parent)] });
    expect(out.html ?? "").not.toContain("Booking");
    expect(out.html ?? "").not.toContain("blockquote");
    expect(out.text ?? "").not.toContain("Booking");
  });

  it("a forward's attribution is the header block, in the user's language", () => {
    const lines = attributionLines(parentOf() as never, "forward");
    expect(lines[0]).toBe(t("compose.forwardedHeader"));
    expect(lines).toContain(t("compose.forwardedFrom", { value: "Alice <alice@example.net>" }));
    expect(lines).toContain(t("compose.forwardedSubject", { value: "the plan" }));
    expect(lines).toContain(t("compose.forwardedTo", { value: "me@example.com" }));
  });
});

describe("Remove the original", () => {
  it("is an explicit choice: the preview goes, and the send names nothing", async () => {
    await open("reply", parentOf());
    await act(async () => {
      button(t("compose.removeOriginal"))?.click();
    });
    expect(host.querySelector("section.compose-original")).toBeNull();
    const out = await sent();
    expect(out.quoteOf).toBeUndefined();
  });
});

describe("an encrypted original (ADR-037) is quoted exactly as before", () => {
  const decrypted = (over: Record<string, unknown> = {}) =>
    parentOf({
      encrypted: true,
      decrypted: true,
      bodyValues: {
        h: { value: "<p><strong>secret</strong></p>", isEncodingProblem: false, isTruncated: false },
        t: { value: "secret <plan>", isEncodingProblem: false, isTruncated: false },
      },
      ...over,
    });

  for (const [name, over] of [
    ["decrypted", {}],
    ["could not be decrypted", { decrypted: false }],
    ["encrypted, no attempt made", { decrypted: null }],
  ] as const) {
    it(`${name}: the old escaped plain-text quote, to the byte`, () => {
      const parent = decrypted(over) as never;
      const out = openingBodies(parent, null);
      expect(out.html).toBe(`<p><br></p><p>${header(decrypted(over))}</p><blockquote>secret &lt;plan&gt;</blockquote>`);
      expect(out.text).toBe(`\n\n${header(decrypted(over))}\n> secret <plan>\n`);
    });
  }

  it("through the composer: the quote is in the editor, no preview, no quoteOf", async () => {
    await open("reply", decrypted());
    expect(host.querySelector("section.compose-original")).toBeNull();
    const out = await sent();
    expect(out.quoteOf).toBeUndefined();
    expect(out.html).toContain("<blockquote>secret &lt;plan&gt;</blockquote>");
    expect(out.html).not.toContain("<strong>");
  });
});

describe("a plain-only original", () => {
  it("is still named, not quoted client-side (the server quotes its text)", async () => {
    const parent = parentOf({ htmlBody: [textPart], bodyValues: { t: { value: "just text", isEncodingProblem: false, isTruncated: false } } });
    await open("reply", parent);
    expect(editorText()).not.toContain("just text");
    expect(host.querySelector("section.compose-original pre")?.textContent).toContain("just text");
    expect((await sent()).quoteOf?.emailId).toBe("P1");
  });
});

describe("resuming a draft that quotes an original", () => {
  const draft = (over: Record<string, unknown> = {}) =>
    parentOf({
      id: "D1",
      subject: "Re: the plan",
      from: [{ name: "Me", email: "me@example.com" }],
      to: [{ name: null, email: "alice@example.net" }],
      quoteOf: { emailId: "P1", kind: "reply" },
      bodyValues: {
        h: {
          value: `<p>My own note</p><div data-mailroom-original="reply"><p>On a day, Alice wrote:</p><blockquote><div data-mailroom-body="">${HTML}</div></blockquote></div>`,
          isEncodingProblem: false, isTruncated: false,
        },
        t: { value: "My own note\n\nOn a day, Alice wrote:\n> Booking ABC123", isEncodingProblem: false, isTruncated: false },
      },
      ...over,
    });

  it("the editor gets the user's part; the original is looked up and previewed", async () => {
    mailState.emails = { P1: parentOf() };
    await openDraft(draft());
    expect(editorText()).toContain("My own note");
    expect(editorText()).not.toContain("Booking");
    expect(editorText()).not.toContain("wrote:");
    expect(host.querySelector("section.compose-original iframe.message-html")).not.toBeNull();
    const out = await sent();
    expect(out.quoteOf?.emailId).toBe("P1");
    expect(out.quoteOf?.kind).toBe("reply");
    expect(out.html).toContain("My own note");
    expect(out.html).not.toContain("data-mailroom-original");
    expect(out.html).not.toContain("Booking");
  });

  it("an original that is gone is said so and is not named", async () => {
    sync.loadEmails.mockResolvedValueOnce({ notFound: ["P1"], failed: false });
    await openDraft(draft());
    await until(() => host.textContent?.includes(t("compose.originalGone")) === true, "the gone note");
    expect((await sent()).quoteOf).toBeUndefined();
  });
});

describe("when the server could not verify the original as HTML", () => {
  it("a saved draft says the original goes as plain text", async () => {
    actions.saveDraft.mockResolvedValueOnce({ ok: true, draftId: "D9", retiredPrevious: false, quoteFallback: true } as never);
    await open("reply", parentOf());
    expect(host.textContent).not.toContain(t("compose.originalPlain"));
    const surface = host.querySelector(".ProseMirror") as HTMLElement;
    await act(async () => {
      surface.dispatchEvent(new Event("input", { bubbles: true }));
      surface.dispatchEvent(new FocusEvent("blur"));
    });
    await until(() => actions.saveDraft.mock.calls.length > 0, "the save");
    const saved = (actions.saveDraft.mock.calls[0] as unknown as [{ quoteOf?: { emailId: string } }])[0];
    expect(saved.quoteOf?.emailId).toBe("P1");
    await until(() => host.textContent?.includes(t("compose.originalPlain")) === true, "the note");
  });
});

describe("an original that cannot be sent exactly as it arrived (#456)", () => {
  const refusedOnce = (): void => {
    actions.sendMessage.mockResolvedValueOnce({ emailId: "X1", submissionId: null, refused: true, quoteFallback: true } as never);
  };

  it("a refused send shows the choice, and does not send quietly", async () => {
    refusedOnce();
    await open("reply", parentOf());
    await sent();
    expect(host.textContent).toContain(t("compose.originalPlain"));
    expect(button(t("compose.forwardAttachedInstead"))).toBeDefined();
    expect(button(t("compose.sendPlainOriginal"))).toBeDefined();
  });

  it("Send the original as plain text: the next send carries acceptPlain", async () => {
    refusedOnce();
    await open("reply", parentOf());
    expect((await sent()).quoteOf?.acceptPlain).toBeUndefined();
    await act(async () => {
      button(t("compose.sendPlainOriginal"))?.click();
    });
    expect(host.textContent).toContain(t("compose.originalPlainAccepted"));
    expect(button(t("compose.sendPlainOriginal"))).toBeUndefined();
    expect((await sent()).quoteOf?.acceptPlain).toBe(true);
  });

  it("Forward as attachment instead: the original goes as a .eml and is no longer quoted", async () => {
    refusedOnce();
    await open("reply", parentOf());
    await sent();
    await act(async () => {
      button(t("compose.forwardAttachedInstead"))?.click();
    });
    expect(host.querySelector("section.compose-original")).toBeNull();
    const out = await sent();
    expect(out.quoteOf).toBeUndefined();
    expect(out.attachments).toEqual([{ blobId: "BLOBP1", type: "message/rfc822", name: "the plan.eml" }]);
  });
});
