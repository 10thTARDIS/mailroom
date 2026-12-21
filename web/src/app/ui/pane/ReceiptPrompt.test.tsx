// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE READ-RECEIPT PROMPT, rendered for real. The headline control is NEGATIVE:
// under either setting, rendering and re-rendering a message that asks for a
// receipt calls nothing; only pressing Send does, and Don't send never sends.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import type { ReactElement } from "react";

import type { Email, Receipt } from "@mailroom/client-core/jmap";

const answerReceiptRequest = vi.fn(async () => true);
const pushToast = vi.fn();

// The synced setting (DeskPreferences.readReceiptPolicy) the prompt reads.
let policy: unknown = undefined;
const saveReceiptPolicy = (p: "never" | "ask"): void => {
  policy = p;
};
vi.mock("../../state", () => ({
  useApp: () => ({ actions: { answerReceiptRequest }, pushToast }),
  useMailState: () => ({ deskPreferences: { id: "U1", readReceiptPolicy: policy } }),
}));

import { ReceiptPrompt } from "./ReceiptPrompt";
import { ReceiptsLine } from "./ReceiptsLine";

function email(over: Partial<Email> = {}): Email {
  return {
    id: "M1",
    threadId: "T1",
    from: [{ name: "Sender Example", email: "sender@example.com" }],
    keywords: { $seen: true },
    receiptRequest: { address: "sender@example.com", name: "Sender Example", answerable: true, problem: null },
    ...over,
  } as unknown as Email;
}

let host: HTMLElement;
let root: Root;

beforeEach(() => {
  localStorage.clear();
  policy = undefined;
  answerReceiptRequest.mockClear();
  pushToast.mockClear();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

function render(node: ReactElement): void {
  flushSync(() => root.render(node));
}
const button = (name: string): HTMLButtonElement | undefined =>
  [...host.querySelectorAll("button")].find((b) => b.textContent === name);

describe("ReceiptPrompt", () => {
  it("fails closed: preferences that did not load, or a value that is not exactly ask, show nothing", () => {
    for (const bad of [undefined, null, "", "ASK", "always", true]) {
      policy = bad;
      render(<ReceiptPrompt email={email()} />);
      expect(host.textContent).toBe("");
    }
    expect(answerReceiptRequest).not.toHaveBeenCalled();
  });

  it("ignores a browser-local choice: only the synced setting counts", () => {
    localStorage.setItem("mailroom.readReceipts", "ask");
    render(<ReceiptPrompt email={email()} />);
    expect(host.textContent).toBe("");
  });

  it("Never (the default) shows nothing and sends nothing", () => {
    render(<ReceiptPrompt email={email()} />);
    expect(host.textContent).toBe("");
    expect(answerReceiptRequest).not.toHaveBeenCalled();
  });

  it("Ask: shows the request with visible Send and Don't send, and opening it sends NOTHING", () => {
    saveReceiptPolicy("ask");
    render(<ReceiptPrompt email={email()} />);
    render(<ReceiptPrompt email={email()} />); // a re-render is still not a press
    expect(host.textContent).toContain("Sender Example asked for a read receipt");
    expect(button("Send")).toBeDefined();
    expect(button("Don't send")).toBeDefined();
    expect(answerReceiptRequest).not.toHaveBeenCalled();
  });

  it("Send sends once, naming the message", async () => {
    saveReceiptPolicy("ask");
    render(<ReceiptPrompt email={email()} />);
    button("Send")!.click();
    await Promise.resolve();
    expect(answerReceiptRequest).toHaveBeenCalledTimes(1);
    expect(answerReceiptRequest).toHaveBeenCalledWith("T1", "M1", true);
  });

  it("Don't send answers false (which sends nothing)", async () => {
    saveReceiptPolicy("ask");
    render(<ReceiptPrompt email={email()} />);
    button("Don't send")!.click();
    await Promise.resolve();
    expect(answerReceiptRequest).toHaveBeenCalledWith("T1", "M1", false);
  });

  it("never prompts for a request that is not answerable, or already answered, or absent", () => {
    saveReceiptPolicy("ask");
    for (const e of [
      email({ receiptRequest: { address: "x@example.com", name: null, answerable: false, problem: "junk" } }),
      email({ keywords: { $seen: true, $MDNSent: true } }),
      email({ keywords: { $mdnsent: true } }),
      email({ receiptRequest: null }),
    ]) {
      render(<ReceiptPrompt email={e} />);
      expect(host.textContent).toBe("");
    }
    expect(answerReceiptRequest).not.toHaveBeenCalled();
  });
});

describe("ReceiptsLine", () => {
  const base: Receipt = {
    recipient: "reader@example.net",
    verified: true,
    type: "displayed",
    actionMode: "manual-action",
    reportedAt: "2026-12-08T10:15:00Z",
    emailId: null,
    blobId: null,
  };

  it("states a verified receipt as fact", () => {
    render(<ReceiptsLine email={email({ receipts: [base, { ...base, type: "deleted", recipient: "other@example.net" }] })} />);
    expect(host.textContent).toContain("Read by reader@example.net on");
    expect(host.textContent).toContain("Deleted unread by other@example.net on");
  });

  it("NEVER states an unverified receipt as read: it is a claim", () => {
    render(<ReceiptsLine email={email({ receipts: [{ ...base, verified: false, recipient: "forged@example.invalid" }] })} />);
    expect(host.textContent).toContain("Receipt claimed by forged@example.invalid, not verified");
    expect(host.textContent).not.toMatch(/Read by/);
  });

  it("draws nothing for a message with no receipts", () => {
    render(<ReceiptsLine email={email({ receipts: [] })} />);
    expect(host.textContent).toBe("");
  });
});
