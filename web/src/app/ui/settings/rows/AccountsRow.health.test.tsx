// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// ACCOUNT HEALTH IN SETTINGS › ACCOUNTS (#162). Health used to live only inside the
// account switcher's dropdown. Settings is where someone goes to fix an account, so
// the same cards (the same component) are under the account list as well; and the
// switcher carries a status dot when any account needs attention.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Account, AccountHealth } from "../../../../core/jmap/types";

let records: Partial<Account>[] = [];
let health: Partial<AccountHealth>[] = [];
const client = {
  oauthProviders: () => [] as string[],
  request: vi.fn(async () => [
    { name: "Account/get", value: { list: records } },
    { name: "Account/getHealth", value: { list: health } },
  ]),
};
vi.mock("../../../state", () => ({
  useApp: () => ({ client, actions: { updateAccount: vi.fn(async () => true) } }),
  useMailState: () => ({ accountId: "U1", identities: {}, mailboxes: {} }),
}));
vi.mock("../nav", async (orig) => ({ ...(await orig<object>()), useKeepScope: () => () => {} }));
vi.mock("../../AddAccountWizard", async (orig) => ({ ...(await orig<object>()), AddAccountWizard: () => null }));
vi.mock("../../shellContext", () => ({ useShell: () => ({ railKeys: { current: null } }) }));
vi.mock("../../../routing", async (orig) => ({ ...(await orig<object>()), useListRoute: () => ({ page: "inbox", tab: null }) }));

import { AccountSwitcher } from "../../AccountSwitcher";
import { forgetAccounts } from "../../useAccounts";
import { AccountsBody } from "./AccountsRow";

const base = { imapHost: "imap.example.com", imapPort: 993, smtpHost: "smtp.example.com", smtpPort: 587,
  syncEnabled: true, writebackEnabled: true, color: null, authKind: "password" as const, providerProfile: "generic" };
const OK = { ...base, id: "01JB00000000000000000000A1", name: "Home" };
const BAD = { ...base, id: "01JB00000000000000000000A2", name: "Work" };
const card = (id: string, name: string, extra: Partial<AccountHealth["syncStatus"]> = {}, rest: Partial<AccountHealth> = {}): Partial<AccountHealth> => ({
  id,
  name,
  syncStatus: { lastSuccessAt: null, lastAttemptAt: null, lagSeconds: null, lastError: null, lastErrorAt: null, consecutiveFailures: 0, ...extra },
  deliveryFailures: { count: 0, recent: [] },
  deadLetters: { count: 0, reasons: [] },
  sendQuota: { sent: 0, limit: 0 },
  writeback: { enabled: true, suppressedIntents: 0 },
  ...rest,
});

let root: Root;
let host: HTMLDivElement;
async function settle(): Promise<void> {
  for (let i = 0; i < 5; i++) await Promise.resolve();
  await new Promise((r) => setTimeout(r, 0));
}
async function mount(el: React.JSX.Element): Promise<void> {
  flushSync(() => root.render(el));
  await settle();
  flushSync(() => root.render(el));
}

beforeEach(() => {
  forgetAccounts();
  host = document.createElement("div");
  document.body.replaceChildren(host);
  root = createRoot(host);
  vi.clearAllMocks();
});
afterEach(() => flushSync(() => root.unmount()));

describe("Settings › Accounts shows account health", () => {
  it("has an Account health heading and one card per account, with the failing one marked", async () => {
    records = [OK, BAD];
    health = [card(OK.id, "Home"), card(BAD.id, "Work", { consecutiveFailures: 3, lastError: "login refused" })];
    await mount(<AccountsBody accountId={null} />);
    expect(Array.from(host.querySelectorAll("h4")).map((h) => h.textContent)).toContain("Account health");
    const cards = Array.from(host.querySelectorAll(".health-card"));
    expect(cards).toHaveLength(2);
    expect(cards[0]!.textContent).toContain("Home");
    expect(cards[1]!.textContent).toContain("Work");
    expect(cards[1]!.textContent).toContain("login refused");
    // It is the same component the switcher uses, so the dot has its words beside it.
    expect(cards[1]!.querySelector(".health-dot-error")).not.toBeNull();
  });

  it("asks for no second request: the list and the cards read one snapshot", async () => {
    records = [OK];
    health = [card(OK.id, "Home")];
    await mount(<AccountsBody accountId={null} />);
    expect(client.request).toHaveBeenCalledTimes(1);
  });

  it("is not shown inside a single account's detail (which has its own state controls)", async () => {
    records = [OK];
    health = [card(OK.id, "Home")];
    await mount(<AccountsBody accountId={OK.id} />);
    expect(host.querySelector(".health-card")).toBeNull();
  });
});

describe("the account switcher's status dot", () => {
  const dot = (): Element | null => host.querySelector(".rail-switcher-line .rail-switcher-attention");

  it("is absent when every account is fine", async () => {
    records = [OK, BAD];
    health = [card(OK.id, "Home"), card(BAD.id, "Work")];
    await mount(<AccountSwitcher />);
    expect(dot()).toBeNull();
  });

  it("shows, with a name for screen readers, when an account is failing", async () => {
    records = [OK, BAD];
    health = [card(OK.id, "Home"), card(BAD.id, "Work", { consecutiveFailures: 2, lastError: "timeout" })];
    await mount(<AccountSwitcher />);
    expect(dot()).not.toBeNull();
    expect(dot()!.getAttribute("role")).toBe("img");
    expect(dot()!.getAttribute("aria-label")).toBe("An account needs attention");
  });

  it("shows for a sign-in that needs reconnecting", async () => {
    records = [{ ...OK, authKind: "oauth2", authState: "needs_reauth" }];
    health = [card(OK.id, "Home")];
    await mount(<AccountSwitcher />);
    expect(dot()).not.toBeNull();
  });

  it("shows for a paused account with changes waiting, and not for a paused one with none", async () => {
    records = [{ ...OK, syncEnabled: false }];
    health = [card(OK.id, "Home", {}, { pendingIntentCount: 4 })];
    await mount(<AccountSwitcher />);
    expect(dot()).not.toBeNull();
    flushSync(() => root.unmount());
    forgetAccounts();
    root = createRoot(host);
    health = [card(OK.id, "Home", {}, { pendingIntentCount: 0 })];
    await mount(<AccountSwitcher />);
    expect(dot()).toBeNull();
  });
});
