// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE COMPACT SENDER CARD (v1.105 beta 3, #151, #179): a header (name and address),
// ONE row of short actions — Images, VIP, Block, Contact, More — then Area with its
// Change menu, then Learned sorting. Move all and "Create a rule" live behind More.
//
// What is pinned: the order and the short words; that each short word has a LONGER
// accessible name containing it (WCAG 2.5.3); that More holds exactly what the old
// card's full-width buttons held and keeps it out of sight until asked; that the
// row cannot wrap and the card's panels cannot be cut off (the stylesheet's rules,
// read as source, because jsdom has no layout — the lane measures the real thing).

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useSyncExternalStore } from "react";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Contact, Email, Label, Area } from "@mailroom/client-core/jmap";
import { MailStore, effectiveEmail } from "@mailroom/client-core/sync";
import type { EffectiveEmail } from "@mailroom/client-core/sync";
import stylesCss from "../../styles.css?raw";
import deskCss from "../../desk.css?raw";

const store = new MailStore(null);
const ADDRESS = "news@example.com";
const contact: Contact = { id: "C1", displayName: "News Desk", addresses: [{ address: ADDRESS, reachedMeAt: null }], isVip: false, isBlocked: false, blockDestination: "junk", blockedAt: null, isSaved: false } as Contact;
const allowRemoteContent = vi.fn(async () => undefined);
const openRuleDraft = vi.fn();

vi.mock("../../state", () => ({
  useApp: () => ({
    actions: { relabel: vi.fn(), learnedSender: vi.fn(async () => null), setContactMarkers: vi.fn(async () => true), allowRemoteContent, revokeRemoteContent: vi.fn() },
    sync: { loadEmails: vi.fn(), allMatchingIds: vi.fn(async () => ({ ids: [], total: 0 })) },
    client: { contactForAddress: vi.fn(async () => contact) },
    store,
    offerUndo: vi.fn(),
    pushToast: vi.fn(() => 1),
  }),
  useMailState: () => useSyncExternalStore(store.subscribe, store.getState),
}));
vi.mock("../shellContext", () => ({ useShell: () => ({ openRuleDraft }) }));
vi.mock("../useMediaQuery", async (orig) => ({ ...(await orig<object>()), useMediaQuery: () => false }));

import { SenderPopover } from "./SenderPopover";

const settle = (): Promise<void> => new Promise((r) => setTimeout(r, 0));
async function click(el: Element | null): Promise<void> {
  if (!el) throw new Error("nothing to click");
  flushSync(() => el.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })));
  await settle();
  await settle();
}

let root: Root;
beforeEach(async () => {
  allowRemoteContent.mockClear();
  openRuleDraft.mockClear();
  store.setSession({ capabilities: {} } as never, "U1");
  store.putLabels([{ id: "L-WORK", name: "Work", color: null, parentId: null, mirrorToImap: false, keyword: null, tab: null } as Label]);
  store.putAreas([{ id: "A-WORK", name: "Work", position: 1, labelId: "L-WORK", tabs: [], labelIds: [], autoArchive: true, autoArchiveDays: null, hiddenFromRail: false } as Area], true);
  store.putEmails([
    { id: "m1", blobId: "b", threadId: "t1", mailboxIds: {}, keywords: {}, labelIds: { "L-WORK": true }, size: 1, receivedAt: "2026-10-01T00:00:00Z", from: [{ name: "News Desk", email: ADDRESS }], subject: "Hello", preview: "", hasAttachment: false } as unknown as Email,
  ]);
  const shown = effectiveEmail(store.getState(), "m1") as EffectiveEmail;
  const host = document.createElement("div");
  document.body.replaceChildren(host);
  root = createRoot(host);
  flushSync(() => root.render(<SenderPopover email={shown} />));
  await click(document.querySelector("button.message-from-button"));
});
afterEach(() => {
  flushSync(() => root.unmount());
});

const card = (): HTMLElement => document.querySelector(".sender-popover") as HTMLElement;
const row = (): HTMLElement => card().querySelector(".sender-actions-row") as HTMLElement;
const more = (): HTMLElement => document.querySelector('button[aria-label="More actions"]') as HTMLElement;

describe("the compact sender card", () => {
  it("is a header, one row of short actions, Area with Change, then Learned sorting", () => {
    const children = [...card().children].map((c) => c.className.split(" ")[0]);
    const at = (cls: string): number => children.indexOf(cls);
    expect(at("sender-popover-head")).toBeLessThan(at("sender-actions-row"));
    expect(at("sender-actions-row")).toBeLessThan(at("sender-popover-section"));
    const head = card().querySelector(".sender-popover-head") as HTMLElement;
    expect(head.querySelector(".sender-popover-name")?.textContent).toBe("News Desk");
    expect(head.querySelector(".sender-popover-address")?.textContent).toBe(ADDRESS);
    const area = card().querySelector(".sender-area") as HTMLElement;
    expect(area.querySelector("h3")?.textContent).toBe("Area");
    expect(area.querySelector("button")?.textContent).toBe("Change area ▾");
  });

  it("the row is Images, VIP, Block, Contact, More — short words, in that order", () => {
    expect([...row().querySelectorAll("button, a")].map((b) => b.textContent)).toEqual(["Images", "VIP", "Block", "Contact", "⋯"]);
  });

  it("each short word sits inside a longer accessible name (label in name)", () => {
    const names = [...row().querySelectorAll("button, a")].map((b) => ({ visible: b.textContent as string, name: b.getAttribute("aria-label") ?? (b.textContent as string) }));
    for (const { visible, name } of names) {
      if (visible === "⋯") continue;
      expect(name.toLowerCase(), visible).toContain(visible.toLowerCase());
    }
    expect(names.map((n) => n.name)).toEqual([`Always show images from ${ADDRESS}`, "VIP", `Block ${ADDRESS}…`, "Add as a contact", "More actions"]);
  });

  it("Images writes the always-show-images allowance for this address", async () => {
    await click(row().querySelector("button"));
    expect(allowRemoteContent).toHaveBeenCalledWith("address", ADDRESS);
  });

  it("More holds Move all and Create a rule, and nothing of them is in the card until it opens", async () => {
    const text = (): string => card().textContent ?? "";
    expect(text()).not.toContain("Move all from");
    expect(text()).not.toContain("Create a rule from this message");
    expect(more().getAttribute("aria-expanded")).toBe("false");
    await click(more());
    expect(more().getAttribute("aria-expanded")).toBe("true");
    const panel = card().querySelector(".sender-more") as HTMLElement;
    expect([...panel.querySelectorAll("button")].map((b) => b.textContent)).toEqual([`Move all from ${ADDRESS} to… ▾`, "Create a rule from this message…"]);
    await click([...panel.querySelectorAll("button")][1] as Element);
    expect(openRuleDraft).toHaveBeenCalledTimes(1);
  });

  it("Escape closes More and puts focus back on its button", async () => {
    await click(more());
    const panel = card().querySelector(".sender-more") as HTMLElement;
    flushSync(() => panel.querySelector("button")?.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    expect(card().querySelector(".sender-more")).toBeNull();
    expect(document.activeElement).toBe(more());
  });

  it("Change area opens its menu of areas inside the card", async () => {
    await click(card().querySelector(".sender-area button"));
    const menu = card().querySelector('.sender-area [role="menu"]') as HTMLElement;
    expect([...menu.querySelectorAll('[role="menuitem"]')].map((b) => b.textContent)).toEqual(["Work"]);
  });
});

describe("the card's stylesheet keeps it small and its panels on screen", () => {
  it("the action row never wraps", () => {
    expect(stylesCss).toMatch(/\.sender-actions-row\s*\{[^}]*flex-wrap: nowrap/);
  });

  it("opens its panels in flow on a desk, and fixes them to the screen on a phone (#179)", () => {
    expect(stylesCss).toMatch(/\.sender-popover \.desk-refile-menu\s*\{[^}]*position: static/);
    expect(deskCss).toMatch(/\.sender-popover\.is-sheet \.sender-more,\s*\.sender-popover\.is-sheet \.desk-refile-menu\s*\{[^}]*position: fixed/);
  });
});
