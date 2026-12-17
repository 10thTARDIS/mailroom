// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// STUCK CHANGES CAN BE RETRIED OR DISMISSED (#216). The panel lists each change
// with how long ago it failed, a Retry and a Dismiss, and Retry all / Dismiss all
// for the account. A dismissed change leaves the list and the card stops saying
// "Needs attention"; a refused retry stays, with its reason beside it.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { AccountHealth, StuckChange, StuckChangesResponse } from "@mailroom/client-core/jmap";

const ACCT = "01JB00000000000000000000A1";
const DAY = 86_400_000;
const ago = (days: number): string => new Date(Date.now() - days * DAY).toISOString();

let stuck: StuckChange[] = [];
let total = 0;

const card = (): Partial<AccountHealth> => ({
  id: ACCT,
  name: "Home",
  syncStatus: { lastSuccessAt: null, lastAttemptAt: null, lagSeconds: 30, lastError: null, lastErrorAt: null, consecutiveFailures: 0 },
  deliveryFailures: { count: 0, recent: [] },
  deadLetters: { count: total, reasons: stuck.map((s) => s.reason), items: stuck },
  sendQuota: { sent: 0, limit: 0 },
  writeback: { enabled: true, suppressedIntents: 0 },
});

const none: StuckChangesResponse = { results: [], requeued: 0, resolved: 0, refused: 0, dismissed: 0, notFound: 0 };
const retry = vi.fn();
const dismiss = vi.fn();
const client = {
  oauthProviders: () => [] as string[],
  request: vi.fn(async () => [
    { name: "Account/get", value: { list: [{ id: ACCT, name: "Home", syncEnabled: true, writebackEnabled: true }] } },
    { name: "Account/getHealth", value: { list: [card()] } },
  ]),
  accountRetryStuckChanges: retry,
  accountDismissStuckChanges: dismiss,
};
vi.mock("../state", () => ({
  useApp: () => ({ client, actions: {} }),
  useMailState: () => ({ accountId: "U1", identities: {}, mailboxes: {} }),
}));

import { AccountHealthContent } from "./AccountHealthPanel";
import { forgetAccounts } from "./useAccounts";

let root: Root;
let host: HTMLDivElement;
async function settle(): Promise<void> {
  for (let i = 0; i < 8; i++) await Promise.resolve();
  await new Promise((r) => setTimeout(r, 0));
}
async function mount(): Promise<void> {
  flushSync(() => root.render(<AccountHealthContent />));
  await settle();
  flushSync(() => root.render(<AccountHealthContent />));
}
const buttons = (): HTMLButtonElement[] => Array.from(host.querySelectorAll("button"));
const byText = (s: string): HTMLButtonElement => {
  const b = buttons().find((x) => x.textContent === s);
  if (!b) throw new Error(`no button "${s}" in: ${buttons().map((x) => x.textContent).join(", ")}`);
  return b;
};
async function click(b: HTMLButtonElement): Promise<void> {
  flushSync(() => b.click());
  await settle();
}

const A: StuckChange = { id: "01JB000000000000000000S001", op: "move", reason: "gave up after 5 attempts: NO [UNAVAILABLE]", failedAt: ago(70), attempts: 5 };
const B: StuckChange = { id: "01JB000000000000000000S002", op: "+flag", reason: "gave up after 5 attempts: BAD [CLIENTBUG]", failedAt: ago(2), attempts: 5 };

beforeEach(() => {
  forgetAccounts();
  vi.clearAllMocks();
  stuck = [B, A];
  total = 2;
  host = document.createElement("div");
  document.body.replaceChildren(host);
  root = createRoot(host);
});
afterEach(() => flushSync(() => root.unmount()));

describe("stuck changes in the health panel", () => {
  it("lists every change with how long ago it failed and the date, and says Needs attention", async () => {
    await mount();
    const items = Array.from(host.querySelectorAll(".health-stuck-item"));
    expect(items).toHaveLength(2);
    expect(items[1]!.textContent).toContain("10 weeks ago");
    expect(items[1]!.textContent).toMatch(/Failed 10 weeks ago \(.*20\d\d\)/);
    expect(items[0]!.textContent).toContain("2 days ago");
    expect(items[1]!.textContent).toContain("Move to another folder");
    expect(items[1]!.textContent).toContain("NO [UNAVAILABLE]");
    expect(host.textContent).toContain("Needs attention");
    // Nothing hidden: no disclosure, and every action is a button in the page.
    expect(host.querySelector("details")).toBeNull();
    expect(buttons().map((b) => b.textContent)).toEqual([
      "Retry", "Dismiss", "Retry", "Dismiss", "Retry all", "Dismiss all",
    ]);
    for (const b of buttons()) expect(b.hasAttribute("hidden")).toBe(false);
  });

  it("a label case conflict links to the Labels section; other changes do not", async () => {
    const conflict: StuckChange = {
      id: "01JB000000000000000000S003",
      op: "label-rename",
      reason:
        'gmail: the label "work" differs only in capitalisation from another of your labels, and Gmail treats them as one label; nothing was written for either. Rename one of them in Mailroom',
      failedAt: ago(1),
      attempts: 1,
    };
    stuck = [A, conflict];
    total = 2;
    await mount();
    const links = Array.from(host.querySelectorAll("a")).filter((a) => a.textContent === "Rename a label in Settings");
    expect(links).toHaveLength(1);
    expect(links[0]!.getAttribute("href")).toBe("#/settings/labels");
    // It sits in the conflict's own item, not in the unrelated one.
    expect(links[0]!.closest(".health-stuck-item")!.textContent).toContain("differs only in capitalisation");
  });

  it("gives the per-change buttons a name that says which change", async () => {
    await mount();
    const names = buttons().map((b) => b.getAttribute("aria-label"));
    expect(names[0]).toBe("Retry this change: Set a flag");
    expect(names[3]).toBe("Dismiss this change: Move to another folder");
  });

  it("Retry asks for that one change, then re-reads the account", async () => {
    retry.mockResolvedValue({ ...none, requeued: 1, results: [{ id: B.id, outcome: "requeued" }] });
    await mount();
    stuck = [A];
    total = 1;
    await click(buttons()[0]!);
    expect(retry).toHaveBeenCalledWith(ACCT, [B.id]);
    expect(host.textContent).toContain("1 change will be tried again shortly.");
    expect(host.querySelectorAll(".health-stuck-item")).toHaveLength(1);
  });

  it("Dismiss all clears the list and the card stops saying Needs attention", async () => {
    dismiss.mockResolvedValue({ ...none, dismissed: 2 });
    await mount();
    expect(host.textContent).toContain("Needs attention");
    stuck = [];
    total = 0;
    await click(byText("Dismiss all"));
    expect(dismiss).toHaveBeenCalledWith(ACCT, "all");
    expect(host.querySelector(".health-stuck-item")).toBeNull();
    expect(host.textContent).toContain("No stuck changes.");
    expect(host.textContent).not.toContain("Needs attention");
    expect(host.textContent).toContain("2 changes dismissed.");
  });

  it("Retry all asks for all", async () => {
    retry.mockResolvedValue({ ...none, requeued: 2 });
    await mount();
    await click(byText("Retry all"));
    expect(retry).toHaveBeenCalledWith(ACCT, "all");
  });

  it("a refused retry stays in the list with its reason beside it", async () => {
    retry.mockResolvedValue({
      ...none,
      refused: 1,
      results: [{ id: A.id, outcome: "refused", reason: "The message is no longer in this mail account." }],
    });
    await mount();
    await click(buttons()[2]!); // A's Retry (B is newest, so first)
    expect(retry).toHaveBeenCalledWith(ACCT, [A.id]);
    const items = Array.from(host.querySelectorAll(".health-stuck-item"));
    expect(items).toHaveLength(2);
    expect(items[1]!.textContent).toContain("Not retried: The message is no longer in this mail account.");
    expect(host.textContent).toContain("1 change was not retried.");
  });

  it("says so when the call itself fails", async () => {
    retry.mockRejectedValue(new Error("network down"));
    await mount();
    await click(byText("Retry all"));
    expect(host.querySelector('[role="alert"]')!.textContent).toContain("network down");
  });

  it("says when the list is bounded, and that the all-buttons cover every change", async () => {
    total = 120;
    await mount();
    expect(host.textContent).toContain("Showing the 2 most recent of 120.");
  });

  it("an older server that sends only reasons still shows them, with no actions", async () => {
    stuck = [];
    total = 1;
    client.request.mockImplementationOnce(async () => [
      { name: "Account/get", value: { list: [{ id: ACCT, name: "Home", syncEnabled: true, writebackEnabled: true }] } },
      { name: "Account/getHealth", value: { list: [{ ...card(), deadLetters: { count: 1, reasons: ["archive role is missing"] } }] } },
    ]);
    await mount();
    expect(host.textContent).toContain("archive role is missing");
    expect(buttons()).toHaveLength(0);
  });
});
