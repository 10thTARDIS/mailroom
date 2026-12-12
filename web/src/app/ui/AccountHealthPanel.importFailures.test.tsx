// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// MESSAGES NOT IMPORTED (#228). A message sync could not import is listed with
// its mailbox and reason. Set-aside messages offer Retry and Dismiss and make
// the card say "Needs attention"; one still being retried says so and offers
// only Dismiss. A server before v1.108 sends no section, and none is drawn.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { AccountHealth, AccountImportFailure, AccountImportFailures } from "@mailroom/client-core/jmap";

const ACCT = "01JB00000000000000000000A1";
const ago = (hours: number): string => new Date(Date.now() - hours * 3_600_000).toISOString();

let failures: AccountImportFailures | undefined;

const card = (): Partial<AccountHealth> => ({
  id: ACCT,
  name: "Home",
  syncStatus: { lastSuccessAt: null, lastAttemptAt: null, lagSeconds: 30, lastError: null, lastErrorAt: null, consecutiveFailures: 0 },
  deliveryFailures: { count: 0, recent: [] },
  deadLetters: { count: 0, reasons: [], items: [] },
  ...(failures ? { importFailures: failures } : {}),
  sendQuota: { sent: 0, limit: 0 },
  writeback: { enabled: true, suppressedIntents: 0 },
});

const retry = vi.fn(async () => ({ accountId: "U1", changed: 1 }));
const dismiss = vi.fn(async () => ({ accountId: "U1", changed: 2 }));
const client = {
  oauthProviders: () => [] as string[],
  request: vi.fn(async () => [
    { name: "Account/get", value: { list: [{ id: ACCT, name: "Home", syncEnabled: true, writebackEnabled: true }] } },
    { name: "Account/getHealth", value: { list: [card()] } },
  ]),
  accountRetryImportFailures: retry,
  accountDismissImportFailures: dismiss,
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
const byText = (s: string): HTMLButtonElement[] => buttons().filter((x) => x.textContent === s);

const ASIDE: AccountImportFailure = {
  id: "01JB000000000000000000MB01.7.41", mailbox: "[Gmail]/All Mail", state: "set_aside", attempts: 3,
  error: "store: create thread: refused", firstFailedAt: ago(30), lastFailedAt: ago(2),
};
const RETRYING: AccountImportFailure = {
  id: "01JB000000000000000000MB01.7.42", mailbox: "INBOX", state: "retrying", attempts: 1,
  error: "server returned no body", firstFailedAt: ago(1), lastFailedAt: ago(1),
};

beforeEach(() => {
  forgetAccounts();
  vi.clearAllMocks();
  failures = { setAside: 1, retrying: 1, items: [ASIDE, RETRYING] };
  host = document.createElement("div");
  document.body.replaceChildren(host);
  root = createRoot(host);
});
afterEach(() => flushSync(() => root.unmount()));

describe("messages not imported in the health panel", () => {
  // WCAG 2.5.3 (label in name), which the a11y lane's axe run checks as
  // label-content-name-mismatch: every action button's spoken name starts with
  // the word it shows, so a voice user saying "click Retry" reaches it.
  it("names every action button starting with its visible word", async () => {
    await mount();
    const actions = Array.from(host.querySelectorAll(".health-stuck-actions button"));
    expect(actions.length).toBeGreaterThanOrEqual(3); // Retry and Dismiss, Dismiss (the retrying one)
    for (const b of actions) {
      const shown = (b.textContent ?? "").trim().toLowerCase();
      const name = (b.getAttribute("aria-label") ?? b.textContent ?? "").trim().toLowerCase();
      expect(name.startsWith(shown), `"${name}" should start with "${shown}"`).toBe(true);
    }
  });

  it("lists both, with mailbox and reason, and says Needs attention", async () => {
    await mount();
    const text = host.textContent ?? "";
    expect(text).toContain("Messages not imported");
    expect(text).toContain("1 message could not be imported and has been set aside");
    expect(text).toContain("1 message could not be imported yet");
    expect(text).toContain("A message in [Gmail]/All Mail");
    expect(text).toContain("A message in INBOX (trying again)");
    expect(text).toContain("store: create thread: refused");
    expect(text).toContain("3 attempts");
    expect(text).toContain("Needs attention");
  });

  it("offers Retry only for the set-aside one; Retry and Dismiss call the server with its id", async () => {
    await mount();
    const retryButtons = buttons().filter((b) => b.getAttribute("aria-label")?.startsWith("Retry importing"));
    expect(retryButtons).toHaveLength(1);
    flushSync(() => retryButtons[0]!.click());
    await settle();
    expect(retry).toHaveBeenCalledWith(ACCT, [ASIDE.id]);
    expect(host.textContent).toContain("1 message will be tried again on the next sync.");
    flushSync(() => byText("Dismiss all")[0]!.click());
    await settle();
    expect(dismiss).toHaveBeenCalledWith(ACCT, "all");
    expect(host.textContent).toContain("2 messages dismissed.");
  });

  it("only retrying: no Needs attention and no Retry all", async () => {
    failures = { setAside: 0, retrying: 1, items: [RETRYING] };
    await mount();
    expect(host.textContent).not.toContain("Needs attention");
    expect(byText("Retry all")).toHaveLength(0);
  });

  it("none: says every message was imported", async () => {
    failures = { setAside: 0, retrying: 0, items: [] };
    await mount();
    expect(host.textContent).toContain("Every message has been imported.");
  });

  it("an older server: no section at all", async () => {
    failures = undefined;
    await mount();
    expect(host.textContent).not.toContain("Messages not imported");
  });
});
