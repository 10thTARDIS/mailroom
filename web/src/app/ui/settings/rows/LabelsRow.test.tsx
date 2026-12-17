// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// SETTINGS -> LABELS: rename and delete. What is pinned here is what the user would
// notice if it broke: a rename that sends the new name, a duplicate that is refused
// WITHOUT a request (Gmail treats "Work" and "work" as one label), a delete that
// asks first and only then sends, a cancel that sends nothing, and an area's own
// label that cannot be deleted from here.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Area, Label } from "@mailroom/client-core/jmap";
import { MailStore } from "@mailroom/client-core/sync";
import type { MailState } from "@mailroom/client-core/sync";

let state: MailState;
const renameLabel = vi.fn(async (_id: string, _name: string): Promise<{ ok: boolean; refusal: string | null }> => ({ ok: true, refusal: null }));
const destroyLabel = vi.fn(async (_id: string): Promise<{ ok: boolean; refusal: string | null }> => ({ ok: true, refusal: null }));
const appValue = { actions: { renameLabel, destroyLabel }, store: { getState: () => state } };
vi.mock("../../../state", () => ({
  useApp: () => appValue,
  useMailState: () => state,
}));

import { LabelsBody } from "./LabelsRow";

const label = (id: string, name: string): Label =>
  ({ id, name, color: null, parentId: null, mirrorToImap: false, keyword: null, tab: null }) as Label;
const area = (id: string, name: string, labelId: string): Area =>
  ({ id, name, position: 1, labelId, tabs: [], labelIds: [], autoArchive: true, autoArchiveDays: null, hiddenFromRail: false }) as Area;

let root: Root;
let host: HTMLElement;
beforeEach(() => {
  renameLabel.mockClear();
  destroyLabel.mockClear();
  const store = new MailStore(null);
  store.setSession({ capabilities: {} } as never, "U1");
  store.putLabels([label("L-WORK", "Work"), label("L-GYM", "Gym"), label("L-REC", "Receipts")]);
  store.putAreas([area("A1", "Receipts area", "L-REC")], true);
  state = store.getState();
  window.location.hash = "#/settings/labels";
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  flushSync(() => root.render(<LabelsBody />));
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

const settle = (): Promise<void> => new Promise((r) => setTimeout(r, 0));
async function click(el: Element | null): Promise<void> {
  if (!el) throw new Error("nothing to click");
  flushSync(() => el.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })));
  await settle();
}
const named = (name: string): HTMLElement => {
  const el = document.querySelector<HTMLElement>(`[aria-label="${name}"]`);
  if (!el) throw new Error(`nothing named ${name}`);
  return el;
};
const maybeNamed = (name: string): HTMLElement | null => document.querySelector<HTMLElement>(`[aria-label="${name}"]`);
function typeInto(input: HTMLElement, value: string): void {
  const el = input as HTMLInputElement;
  flushSync(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
}
async function submitRename(from: string, to: string): Promise<void> {
  await click(named(`Rename ${from}`));
  const input = document.querySelector<HTMLInputElement>(`input[aria-label="Rename ${from}"]`)!;
  typeInto(input, to);
  const form = input.closest("form")!;
  flushSync(() => form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
  await settle();
}
const buttonText = (txt: string): HTMLButtonElement | null =>
  [...document.querySelectorAll("button")].find((b) => b.textContent === txt) ?? null;

describe("the Labels table", () => {
  it("lists every label with Rename visible, and Delete for the ones no area owns", () => {
    const names = [...host.querySelectorAll("tbody th .setting-area-name")].map((n) => n.textContent);
    expect(names).toEqual(["Gym", "Receipts", "Work"]);
    expect(maybeNamed("Rename Work")).not.toBeNull();
    expect(maybeNamed("Delete Work")).not.toBeNull();
    // Nothing folded away.
    expect(host.querySelector("details, [aria-expanded], [role=menu]")).toBeNull();
    for (const cell of host.querySelectorAll("tbody td")) expect(cell.getAttribute("data-label")).not.toBeNull();
  });
});

describe("rename", () => {
  it("sends the new, trimmed name", async () => {
    await submitRename("Gym", "  Fitness ");
    expect(renameLabel).toHaveBeenCalledTimes(1);
    expect(renameLabel).toHaveBeenCalledWith("L-GYM", "Fitness");
  });

  it("refuses a name another label has in different capitals, with no request", async () => {
    await submitRename("Gym", "work");
    expect(renameLabel).not.toHaveBeenCalled();
    const alert = host.querySelector('[role="alert"]');
    expect(alert?.textContent).toContain("Another label is already called Work");
  });

  it("refuses an empty name and an unchanged name, with no request", async () => {
    await submitRename("Gym", "   ");
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("needs a name");
    await submitRename("Gym", "Gym");
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("already the label's name");
    expect(renameLabel).not.toHaveBeenCalled();
  });

  it("allows changing only the capitals of the label's own name", async () => {
    await submitRename("Gym", "GYM");
    expect(renameLabel).toHaveBeenCalledWith("L-GYM", "GYM");
  });

  it("shows the server's refusal text and keeps the field open", async () => {
    renameLabel.mockResolvedValueOnce({ ok: false, refusal: "label name contains a control character" });
    await submitRename("Gym", "Fit\u0007ness");
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("control character");
    expect(document.querySelector('input[aria-label="Rename Gym"]')).not.toBeNull();
  });
});

describe("delete", () => {
  it("asks first, names the consequence, and sends nothing until confirmed", async () => {
    await click(named("Delete Work"));
    expect(destroyLabel).not.toHaveBeenCalled();
    const dialog = document.body.textContent ?? "";
    expect(dialog).toContain("Delete the label Work?");
    expect(dialog).toContain("removed from every message");
    expect(dialog).toContain("in Gmail");
    expect(dialog).toContain("No message is deleted");
    await click(buttonText("Delete the label"));
    expect(destroyLabel).toHaveBeenCalledTimes(1);
    expect(destroyLabel).toHaveBeenCalledWith("L-WORK");
  });

  it("Cancel sends nothing and closes the dialog", async () => {
    await click(named("Delete Work"));
    await click(buttonText("Cancel"));
    expect(destroyLabel).not.toHaveBeenCalled();
    expect(document.body.textContent).not.toContain("Delete the label Work?");
  });

  it("shows a refusal on the row", async () => {
    destroyLabel.mockResolvedValueOnce({ ok: false, refusal: "not allowed" });
    await click(named("Delete Work"));
    await click(buttonText("Delete the label"));
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("not allowed");
  });

  it("an area's own label has no Delete; the row says which area owns it and links to Areas", () => {
    expect(maybeNamed("Delete Receipts")).toBeNull();
    expect(maybeNamed("Rename Receipts")).not.toBeNull();
    const row = document.getElementById("label-row-L-REC")!;
    expect(row.textContent).toContain("The area Receipts area owns this label");
    const link = [...row.querySelectorAll("a")].find((a) => a.textContent === "Open Areas and drawers");
    expect(link?.getAttribute("href")).toBe("#/settings/areas/A1");
  });
});
