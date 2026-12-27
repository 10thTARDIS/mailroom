// @vitest-environment jsdom
// SPDX-License-Identifier: AGPL-3.0-only

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Contact, LostEdit } from "@mailroom/client-core/jmap";
import { axeViolations } from "../settings/apikeys/axe.testdata";
import { settle } from "../../../testing/settle";
import { LostEdits, lostLines } from "./LostEdits";

type Found = { edits: (LostEdit & { contact: Contact | null })[]; total: number };

const ann: Contact = { id: "C1", displayName: "", name: "Ann", addresses: [] };
const edit = (over: Partial<Found["edits"][number]> = {}): Found["edits"][number] => ({
  id: "E1",
  op: "update",
  addressBookId: "B1",
  contactId: "C1",
  reason: "changedThere",
  at: "2026-12-25T10:00:00Z",
  name: { was: "Ann", now: "Mine" },
  details: [],
  canApply: true,
  contact: ann,
  ...over,
});
const phone = (value: string, label = "") => ({ kind: "phone" as const, label, value });

let host: HTMLDivElement;
let root: Root;
let found: Found | null;
const api = {
  lostEdits: vi.fn(async (): Promise<Found | null> => found),
  applyLostEdit: vi.fn(async (): Promise<string | null> => null),
  dismissLostEdit: vi.fn(async (): Promise<string | null> => null),
};
const onMessage = vi.fn();
const onApplied = vi.fn();

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  vi.clearAllMocks();
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

async function show(edits: Found["edits"], contact: Contact | null = null, total = edits.length): Promise<void> {
  found = { edits, total };
  flushSync(() => root.render(<LostEdits api={api} contact={contact} onMessage={onMessage} onApplied={onApplied} />));
  await settle();
}
const text = (): string => host.textContent ?? "";
const button = (label: string): HTMLButtonElement | undefined => [...host.querySelectorAll("button")].find((b) => b.textContent === label);
async function click(label: string): Promise<void> {
  flushSync(() => button(label)!.click());
  await settle();
}

describe("edits that did not reach the address book", () => {
  it("say what of a group did not get there", () => {
    const group = (adds: number, removes: number, name = "Family") => ({ name, adds, removes });
    const none = { name: null, contactId: null, contact: null };
    expect(lostLines(edit({ name: null, group: group(1, 0) }))).toEqual(["Not added to the group Family there."]);
    expect(lostLines(edit({ name: null, group: group(0, 1) }))).toEqual(["Still in the group Family there."]);
    expect(lostLines(edit({ name: null, group: group(1, 1) }))).toEqual(["The new name of the group Family is not on this contact’s card."]);
    expect(lostLines(edit({ ...none, name: { was: "Family", now: "Kin" }, group: group(2, 1) }))).toEqual([
      "Group name: Kin (before: Family)",
      "2 people were not added to it there.",
      "1 person is still in it there.",
    ]);
    expect(lostLines(edit({ ...none, op: "add", group: group(0, 0) }))).toEqual(["This group was not added to the address book."]);
    expect(lostLines(edit({ ...none, op: "delete", group: group(0, 0) }))).toEqual(["This group was not deleted from the address book."]);
  });

  it("go by the group's name in Settings", async () => {
    await show([
      edit({ contactId: null, contact: null, name: null, op: "delete", group: { name: "Family", adds: 0, removes: 0 } }),
      edit({ id: "E2", contactId: null, contact: null, name: null, op: "delete", group: { name: "", adds: 0, removes: 0 } }),
    ]);
    expect([...host.querySelectorAll(".own-key-heading")].map((n) => n.textContent)).toEqual(["Family", "Deleted group"]);
  });

  it("say each field, what it was and what it should have become", () => {
    expect(
      lostLines(
        edit({
          details: [
            { was: phone("1", "home"), now: phone("2", "work") },
            { was: null, now: phone("3") },
            { was: phone("4"), now: null },
            { was: null, now: { kind: "birthday", label: "", value: "--02-03" } },
            { was: null, now: { kind: "newer" as "phone", label: "", value: "x\u202e" } },
          ],
        }),
      ),
    ).toEqual(["Name: Mine (before: Ann)", "Phone: 2 (work) (before: 1 (home))", "Phone: 3", "Phone: removed 4", "Birthday: February 3", "Other: x"]);
    expect(lostLines(edit({ name: null, details: [{ was: null, now: { kind: "email", label: "", value: "a@example.com" } }] }))).toEqual(["Email address: a@example.com"]);
    expect(lostLines(edit({ name: { was: "", now: "Mine" } }))).toEqual(["Name: Mine"]);
    expect(lostLines(edit({ op: "add", name: null }))).toEqual(["This contact was not added to the address book."]);
    expect(lostLines(edit({ op: "putBack", name: null }))).toEqual(["This contact was not put back in the address book."]);
    expect(lostLines(edit({ op: "delete", name: null }))).toEqual(["This contact was not deleted from the address book."]);
  });

  it("show nothing when there are none, or when they can't be read", async () => {
    await show([]);
    expect(text()).toBe("");
    api.lostEdits.mockResolvedValueOnce(null);
    await show([edit()], ann);
    expect(text()).toBe("");
  });

  it("name the contact in Settings, and link to it", async () => {
    await show([edit(), edit({ id: "E2", contactId: null, contact: null, reason: "deletedThere", canApply: false }), edit({ id: "E3", reason: "newer" })]);
    expect(api.lostEdits).toHaveBeenCalledWith(null, 10);
    expect(text()).toContain("3 changes did not reach your address book");
    expect(host.querySelector("[role=group]")?.getAttribute("aria-label")).toBe("Ann");
    expect(text()).toContain("Deleted contact");
    expect(text()).toContain("The address book did not take it.");
    expect([...host.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual(["#/contacts/C1", "#/contacts/C1"]);
    expect([...host.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Apply again", "Dismiss", "Dismiss", "Apply again", "Dismiss"]);
    expect(await axeViolations()).toEqual([]);
  });

  it("ask for one contact's on its page, without naming it", async () => {
    await show([edit()], ann);
    expect(api.lostEdits).toHaveBeenCalledWith("C1", 10);
    expect(host.querySelector("a, .own-key-heading")).toBeNull();
    expect(text()).toContain("It was changed in the address book too");
  });

  it("are applied again, and looked at again", async () => {
    await show([edit()], ann);
    vi.clearAllMocks();
    await click("Apply again");
    expect(api.applyLostEdit.mock.calls).toEqual([["E1"]]);
    expect(onMessage.mock.calls).toEqual([[expect.stringContaining("Applied again")]]);
    expect(onApplied).toHaveBeenCalledTimes(1);
    expect(api.lostEdits).toHaveBeenCalledTimes(1);
    expect(document.activeElement?.textContent).toContain("did not reach");
  });

  it("are dismissed without touching the contact", async () => {
    await show([edit()], ann);
    vi.clearAllMocks();
    found = { edits: [], total: 0 };
    await click("Dismiss");
    expect(api.dismissLostEdit.mock.calls).toEqual([["E1"]]);
    expect(api.applyLostEdit).not.toHaveBeenCalled();
    expect(onApplied).not.toHaveBeenCalled();
    expect(text()).toBe("");
  });

  it("say why one could not be applied, and nothing when it was dealt with elsewhere", async () => {
    await show([edit()], ann);
    for (const [type, said] of [
      ["stateMismatch", [["That can't be applied again. The card is gone or can't be changed.", "error"]]],
      ["serverFail", [["That didn't work. Try again.", "error"]]],
      ["notFound", []],
    ] as const) {
      vi.clearAllMocks();
      api.applyLostEdit.mockResolvedValueOnce(type);
      await click("Apply again");
      expect(onMessage.mock.calls).toEqual(said);
      expect(onApplied).not.toHaveBeenCalled();
      expect(api.lostEdits).toHaveBeenCalledTimes(1);
    }
  });

  it("are shown ten at a time, up to what the server gives at once", async () => {
    await show([edit()], null, 70);
    for (const n of [20, 30, 40, 50]) {
      await click("Show more changes");
      expect(api.lostEdits).toHaveBeenLastCalledWith(null, n);
    }
    expect(button("Show more changes")).toBeUndefined();
  });
});
