// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// Settings, Accounts, junk learning folders (#414): two labeled pickers over the
// account's own folders, a suggestion that only resolves a name to an existing
// folder, and a Save that writes both ids (null for none).

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Account } from "@mailroom/client-core/jmap";

let records: Partial<Account>[] = [];
const updateAccount = vi.fn(async (..._a: unknown[]) => true);
const client = {
  oauthProviders: () => [],
  request: vi.fn(async () => [
    { name: "Account/get", value: { list: records } },
    { name: "Account/getHealth", value: { list: [] } },
  ]),
};
const ACCT = "01JB00000000000000000000A1";
const mailboxes = {
  m1: { id: "m1", name: "Learn as spam", accountId: ACCT },
  m2: { id: "m2", name: "learn as not spam", accountId: ACCT },
  m3: { id: "m3", name: "Receipts", accountId: ACCT },
  // Another account's folder with a matching name must never be offered.
  x1: { id: "x1", name: "Learn as spam", accountId: "01JB00000000000000000000B2" },
  // A roled folder (Junk) is not offered either.
  j1: { id: "j1", name: "Junk", role: "junk", accountId: ACCT },
};
vi.mock("../../../state", () => ({
  useApp: () => ({ client, actions: { updateAccount } }),
  useMailState: () => ({ accountId: "U1", identities: {}, mailboxes }),
}));
vi.mock("../nav", async (orig) => ({ ...(await orig<object>()), useKeepScope: () => () => {} }));
vi.mock("../../AddAccountWizard", async (orig) => ({ ...(await orig<object>()), AddAccountWizard: () => null }));

import { forgetAccounts } from "../../useAccounts";
import { AccountsBody, learnFolderChoice } from "./AccountsRow";

const base = { id: ACCT, name: "Mail", providerProfile: "fastmail", imapHost: "imap.example.com", imapPort: 993,
  smtpHost: "smtp.example.com", smtpPort: 465, syncEnabled: true, writebackEnabled: true, color: null,
  learnFolderSuggestions: { asJunk: ["learn as spam"], asNotJunk: ["learn as not spam"] } };

let root: Root;
let host: HTMLDivElement;
async function settle(): Promise<void> {
  for (let i = 0; i < 5; i++) await Promise.resolve();
  await new Promise((r) => setTimeout(r, 0));
}
async function mount(): Promise<void> {
  flushSync(() => root.render(<AccountsBody accountId={ACCT} />));
  await settle();
  flushSync(() => root.render(<AccountsBody accountId={ACCT} />));
}
const select = (label: string): HTMLSelectElement => {
  const l = [...host.querySelectorAll("label")].find((x) => x.textContent === label);
  return host.querySelector(`#${l!.htmlFor}`) as HTMLSelectElement;
};
const saveButton = () =>
  [...host.querySelectorAll("button")].find((b) => b.textContent === "Save junk learning folders")!;

beforeEach(() => {
  forgetAccounts();
  host = document.createElement("div");
  document.body.replaceChildren(host);
  root = createRoot(host);
  vi.clearAllMocks();
});
afterEach(() => flushSync(() => root.unmount()));

describe("learnFolderChoice", () => {
  const folders = [{ id: "a", name: "Learn As Spam" }, { id: "b", name: "Receipts" }];
  it("the stored folder wins over a suggestion", () => {
    expect(learnFolderChoice(folders, "b", ["learn as spam"])).toEqual({ id: "b", suggested: false });
  });
  it("resolves a suggested name to an existing folder without regard to case", () => {
    expect(learnFolderChoice(folders, null, ["learn as spam"])).toEqual({ id: "a", suggested: true });
  });
  it("a name that matches no folder suggests nothing: nothing is created", () => {
    expect(learnFolderChoice(folders, null, ["learn as not spam"])).toEqual({ id: "", suggested: false });
    expect(learnFolderChoice(folders, null, undefined)).toEqual({ id: "", suggested: false });
  });
});

describe("the junk learning folders control", () => {
  it("offers only this account's ordinary folders, in two labeled pickers", async () => {
    records = [{ ...base, providerProfile: "generic", learnFolderSuggestions: { asJunk: [], asNotJunk: [] } }];
    await mount();
    const names = [...select("Folder for Mark as junk").options].map((o) => o.textContent);
    expect(names).toEqual(["None", "learn as not spam", "Learn as spam", "Receipts"]);
    expect(select("Folder for Not junk")).toBeDefined();
    expect(host.textContent).toContain("Off: choose both folders to turn it on.");
    expect(saveButton().hasAttribute("disabled")).toBe(true);
  });

  it("pre-selects the provider's names, saves nothing until Save, then writes both ids", async () => {
    records = [{ ...base, learnAsJunkMailboxId: null, learnAsNotJunkMailboxId: null, junkFeedbackEnabled: false }];
    await mount();
    expect(select("Folder for Mark as junk").value).toBe("m1");
    expect(select("Folder for Not junk").value).toBe("m2");
    expect(host.textContent).toContain("Nothing is saved until you choose Save.");
    expect(updateAccount).not.toHaveBeenCalled();
    flushSync(() => saveButton().click());
    await settle();
    expect(updateAccount).toHaveBeenCalledWith(
      ACCT,
      { learnAsJunkMailboxId: "m1", learnAsNotJunkMailboxId: "m2" },
      expect.any(String),
    );
  });

  it("shows the stored choice as on, and clearing one writes null", async () => {
    records = [{ ...base, learnAsJunkMailboxId: "m1", learnAsNotJunkMailboxId: "m3", junkFeedbackEnabled: true }];
    await mount();
    expect(host.textContent).toContain("On: Mark as junk and Not junk also copy");
    expect(select("Folder for Not junk").value).toBe("m3");
    const s = select("Folder for Not junk");
    s.value = "";
    flushSync(() => s.dispatchEvent(new Event("change", { bubbles: true })));
    flushSync(() => saveButton().click());
    await settle();
    expect(updateAccount).toHaveBeenCalledWith(
      ACCT,
      { learnAsJunkMailboxId: "m1", learnAsNotJunkMailboxId: null },
      expect.any(String),
    );
  });
});
