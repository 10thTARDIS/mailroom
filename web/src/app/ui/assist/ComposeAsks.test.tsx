// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// AI HELP WHILE WRITING (ADR-068, #358), in the composer itself: a suggestion only ever
// changes the draft, one press at a time, and nothing here sends.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { AIReply } from "@mailroom/client-core/jmap";
import { axeViolations } from "../settings/apikeys/axe.testdata";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
vi.setConfig({ testTimeout: 60_000 });

const PROVIDER = { name: "Model here", host: "ollama:11434", model: "small", isExternal: false };
const signature = { id: "S1", kind: "signature", name: "Mine", bodyHtml: "<p>Sam, 555 0100</p>", bodyText: "Sam, 555 0100", isDefault: true, identityId: "I1", position: 0 };
const mailState = {
  accountId: "A1",
  identities: { I1: { id: "I1", accountId: "A1", email: "me@example.com", name: "Me", isWildcard: false, enabled: true } },
  mailboxes: {},
  emails: {} as Record<string, unknown>,
  overlay: {},
  labels: {},
  composeSnippets: {} as Record<string, unknown>,
  remoteAllows: {},
  session: null,
};
const actions = {
  sendMessage: vi.fn(async () => null),
  discardDraft: vi.fn(async () => true),
  saveDraft: vi.fn(async (_d: Record<string, unknown>) => ({ ok: false as const, reason: "test", retiredPrevious: false })),
  cancelSubmission: vi.fn(async () => true),
  releaseAttachment: vi.fn(),
};
let asked: [string, Record<string, unknown>][] = [];
let reply: AIReply<unknown>;
const client = {
  hasCapability: () => false,
  pgpSigning: () => null,
  pgpEncrypt: () => null,
  pgpKeyExpiryWarningDays: () => null,
  recipientKeyLookup: async () => null,
  contactForAddress: async () => null,
  fetchInlineImage: async () => null,
  imageProxyEnabled: () => false,
  blobUrl: () => "",
  aiProviders: () => [PROVIDER],
  aiHelp: async () => ({ provider: { ...PROVIDER, agreedAt: "2026-11-02T10:00:00Z" }, askAgain: false, tokenLimit: 9, tokensUsed: 0 }),
  aiAsk: async (method: string, args: Record<string, unknown>) => {
    asked.push([method, args]);
    return reply;
  },
};
const app = { actions, client, sync: { loadEmails: async () => ({ notFound: [], failed: false }) }, pushToast: vi.fn(), offerUndo: vi.fn() };
vi.mock("../../state", () => ({ useApp: () => app, useMailState: () => mailState }));
vi.mock("../useListVerbs", () => ({ requestPaneLeave: vi.fn() }));

import "../editor/jsdomShim";
import { Compose } from "../Compose";

const parent = (over: object = {}): never =>
  ({
    id: "P1", threadId: "T1", mailboxIds: {}, keywords: {}, isSeen: true, messageId: ["<p1@example.com>"], references: [],
    from: [{ name: "Alice", email: "alice@example.net" }], to: [{ name: null, email: "me@example.com" }], cc: [],
    subject: "the plan", receivedAt: "2026-03-02T10:00:00Z",
    textBody: [{ partId: "t", blobId: "BT", size: 9, type: "text/plain" }], htmlBody: [], attachments: [],
    bodyValues: { t: { value: "SECRET of Alice", isTruncated: false } },
    ...over,
  }) as never;

let host: HTMLDivElement;
let root: Root;
const flush = async (): Promise<void> => {
  for (let i = 0; i < 12; i++) await act(async () => { await new Promise((r) => setTimeout(r, 5)); });
};
async function open(intent: object): Promise<void> {
  await act(async () => root.render(<Compose intent={intent as never} placement="full" scope={null} onClose={() => {}} />));
  await flush();
}
const button = (label: string): HTMLButtonElement | undefined => [...host.querySelectorAll("button")].find((b) => b.textContent === label);
async function press(label: string): Promise<void> {
  await act(async () => button(label)!.click());
  await flush();
}
const editor = (): HTMLElement => host.querySelector<HTMLElement>("[contenteditable=true]")!;
const said = (o: object): AIReply<unknown> => ({ ok: true, answer: { provider: "Model here", isExternal: false, isCut: false, ...o } });

beforeEach(() => {
  vi.clearAllMocks();
  asked = [];
  mailState.composeSnippets = {};
  mailState.emails = {};
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

describe("AI help in the composer", () => {
  it("puts a suggested reply in the draft, where it can be edited, and sends nothing", async () => {
    mailState.composeSnippets = { S1: signature };
    await open({ kind: "reply", parent: parent() });
    // An untouched reply has nothing of the person's own to check.
    expect(button("Check my text")).toBeUndefined();
    reply = said({ replies: ["Thank you, that works.", "<b>No</b>, sorry."] });
    await press("Suggest replies");
    expect(asked).toEqual([["Assist/draftReplies", { emailId: "P1" }]]);
    expect(editor().textContent).not.toContain("sorry");
    expect(await axeViolations(host.querySelector(".ask")!)).toEqual([]);
    await act(async () => [...host.querySelectorAll("button")].filter((b) => b.textContent === "Put it in my draft")[1]!.click());
    await flush();
    expect(editor().textContent).toMatch(/^<b>No<\/b>, sorry\./);
    expect(editor().textContent).toContain("Sam, 555 0100");
    expect(button("Put it in my draft")).toBeUndefined();
    expect(actions.sendMessage).not.toHaveBeenCalled();
  });

  it("sends only the person's words to be checked, and changes only what they accept", async () => {
    mailState.composeSnippets = { S1: signature };
    await open({ kind: "reply", parent: parent() });
    reply = said({ replies: ["It are a vry good plan."] });
    await press("Suggest replies");
    await press("Put it in my draft");
    asked = [];
    reply = said({ text: "It is a very good plan." });
    await press("Check my text");
    expect(asked).toEqual([["Assist/improve", { text: "It are a vry good plan." }]]);
    expect(editor().textContent).toContain("It are a vry good plan.");
    expect([...host.querySelectorAll("del")].map((d) => d.textContent)).toEqual(["are", "vry"]);
    expect(await axeViolations(host.querySelector(".ask")!)).toEqual([]);
    await press("Leave as it is");
    expect(host.querySelectorAll("del").length).toBe(1);
    await press("Make this change");
    expect(editor().textContent).toContain("It are a very good plan.");
    expect(host.textContent).toContain("Those were all the corrections.");
    expect(actions.sendMessage).not.toHaveBeenCalled();
  });

  it("leaves the signature out of a draft that was opened again", async () => {
    mailState.composeSnippets = { S1: signature };
    const html = "<p>It are fine.</p><p>Sam, 555 0100</p>";
    await open({ kind: "draft", draft: parent({ htmlBody: [{ partId: "h", blobId: "BH", size: 9, type: "text/html" }], bodyValues: { h: { value: html, isTruncated: false } } }) });
    reply = said({ text: "It is fine." });
    await press("Check my text");
    expect(asked).toEqual([["Assist/improve", { text: "It are fine." }]]);
  });

  it("works on a plain-text draft, and drops its places once the text was changed by hand", async () => {
    await open({ kind: "reply", parent: parent() });
    await press("Plain text");
    const area = host.querySelector<HTMLTextAreaElement>("textarea.editor-plain")!;
    const type = async (v: string): Promise<void> => {
      await act(async () => {
        Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(area, v);
        area.dispatchEvent(new Event("input", { bubbles: true }));
      });
    };
    await type("They was here.\nIt are fine.\n> It are quoted.");
    reply = said({ text: "They were here.\nIt is fine." });
    await press("Check my text");
    expect(asked[0]![1]).toEqual({ text: "They was here.\nIt are fine." });
    await press("Make this change");
    expect(area.value).toBe("They were here.\nIt are fine.\n> It are quoted.");
    await type("Well. They were here.\nIt are fine.");
    expect(host.textContent).toContain("You changed the text.");
    expect(button("Make this change")).toBeUndefined();
  });

  it("offers nothing on an answer to encrypted mail, and says why", async () => {
    await open({ kind: "reply", parent: parent({ encrypted: true }) });
    expect(host.textContent).toContain("AI help is not available here");
    expect(button("Suggest replies")).toBeUndefined();
    expect(button("Check my text")).toBeUndefined();
    expect(asked).toEqual([]);
  });

  it("does not suggest a reply to a message in Junk, or for a new message", async () => {
    const junk = parent({ keywords: { $junk: true } });
    mailState.emails = { P1: junk };
    await open({ kind: "reply", parent: junk });
    expect(button("Suggest replies")).toBeUndefined();
    await act(async () => root.render(null));
    await open({ kind: "new" });
    expect(button("Suggest replies")).toBeUndefined();
  });
});
