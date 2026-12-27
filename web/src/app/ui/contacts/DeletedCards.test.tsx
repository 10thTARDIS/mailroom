// @vitest-environment jsdom
// SPDX-License-Identifier: AGPL-3.0-only

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { AddressBook, DeletedCard } from "@mailroom/client-core/jmap";
import { axeViolations } from "../settings/apikeys/axe.testdata";
import { settle } from "../../../testing/settle";
import { DeletedCards } from "./DeletedCards";

type Found = { cards: DeletedCard[]; total: number };
const card = (over: Partial<DeletedCard> = {}): DeletedCard => ({
  cardId: "K1",
  addressBookId: "B1",
  name: "Ann",
  addresses: ["ann@example.com", "a@example.com"],
  deletedAt: "2026-12-25T12:00:00Z",
  canPutBack: true,
  isOnItsWay: false,
  ...over,
});
const books = [{ id: "B1", name: "Phone" }] as AddressBook[];

let host: HTMLDivElement;
let root: Root;
let found: Found | null;
const api = {
  deletedCards: vi.fn(async (): Promise<Found | null> => found),
  putBackCard: vi.fn(async (): Promise<string | null> => null),
};
const onMessage = vi.fn();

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

async function show(f: Found | null): Promise<void> {
  found = f;
  flushSync(() => root.render(<DeletedCards api={api} books={books} onMessage={onMessage} />));
  await settle();
}
const text = (): string => host.textContent ?? "";
const button = (label: string): HTMLButtonElement | undefined => [...host.querySelectorAll("button")].find((b) => b.textContent === label);
async function click(label: string): Promise<void> {
  flushSync(() => button(label)!.click());
  await settle();
}

describe("cards deleted from an address book", () => {
  it("show nothing when there are none, or when they can't be read", async () => {
    await show({ cards: [], total: 0 });
    expect(text()).toBe("");
    flushSync(() => root.unmount());
    root = createRoot(host);
    await show(null);
    expect(text()).toBe("");
  });

  it("say whose each was, and offer to put back only what can be", async () => {
    await show({
      cards: [
        card(),
        card({ cardId: "K2", name: "", addresses: ["x@example.com\u202e"], canPutBack: false, isOnItsWay: true }),
        card({ cardId: "K3", name: "", addresses: [], addressBookId: "gone", canPutBack: false }),
      ],
      total: 3,
    });
    expect(api.deletedCards).toHaveBeenCalledWith(10);
    expect(text()).toContain("3 contacts deleted from your address books");
    expect([...host.querySelectorAll("[role=group]")].map((g) => g.getAttribute("aria-label"))).toEqual(["Ann", "x@example.com", "No name"]);
    const [ann, x, none] = [...host.querySelectorAll("li")].map((l) => l.textContent);
    expect(ann).toBe("Annann@example.com, a@example.comDeleted from Phone on December 25, 2026Put back");
    expect(x).toBe("x@example.comDeleted from Phone on December 25, 2026On its way back.");
    expect(none).toContain("Deleted from Unnamed address book on");
    expect(await axeViolations()).toEqual([]);
  });

  it("are put back, and looked at again", async () => {
    await show({ cards: [card()], total: 1 });
    vi.clearAllMocks();
    found = { cards: [card({ canPutBack: false, isOnItsWay: true })], total: 1 };
    await click("Put back");
    expect(api.putBackCard.mock.calls).toEqual([["K1"]]);
    expect(onMessage.mock.calls).toEqual([["It is back in Phone within about a minute."]]);
    expect(api.deletedCards).toHaveBeenCalledTimes(1);
    expect(button("Put back")).toBeUndefined();
    expect(document.activeElement?.textContent).toContain("deleted from your address books");
  });

  it("say why one could not be put back", async () => {
    await show({ cards: [card()], total: 1 });
    for (const [type, said] of [
      ["stateMismatch", "It can't be put back now. The address book may be read-only or not syncing, or the 30 days are over."],
      ["serverFail", "That didn't work. Try again."],
    ] as const) {
      vi.clearAllMocks();
      api.putBackCard.mockResolvedValueOnce(type);
      await click("Put back");
      expect(onMessage.mock.calls).toEqual([[said, "error"]]);
      expect(api.deletedCards).toHaveBeenCalledTimes(1);
      expect(button("Put back")!.disabled).toBe(false);
    }
  });

  it("are shown ten at a time, up to what the server gives at once", async () => {
    await show({ cards: [card()], total: 70 });
    for (const n of [20, 30, 40, 50]) {
      await click("Show more deleted contacts");
      expect(api.deletedCards).toHaveBeenLastCalledWith(n);
    }
    expect(button("Show more deleted contacts")).toBeUndefined();
  });
});
