// @vitest-environment jsdom
// SPDX-License-Identifier: AGPL-3.0-only

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { AddressBook, Contact } from "@mailroom/client-core/jmap";
import { axeViolations } from "../settings/apikeys/axe.testdata";
import { settle } from "../../../testing/settle";
import { ContactBooks } from "./ContactBooks";

const book = (id: string, over: Partial<AddressBook> = {}): AddressBook =>
  ({ id, addressBookAccountId: "A", name: `Book ${id}`, syncEnabled: true, isReadOnly: false, state: "ok", stateDetail: "", ...over }) as AddressBook;
const ada: Contact = {
  id: "C1",
  displayName: "",
  name: "Ada",
  cards: [],
  addresses: ["ada@example.com", "learned@example.com"].map((address) => ({ id: address, address, reachedMeAt: null })),
};

let host: HTMLDivElement;
let root: Root;
let books: AddressBook[];
const api = {
  addressBooks: vi.fn(async () => ({ accounts: [], books })),
  addToAddressBook: vi.fn(async (): Promise<string | null> => null),
  deleteCard: vi.fn(async (): Promise<string | null> => null),
  missingAddresses: vi.fn(async (): Promise<{ cardId: string; addressBookId: string; addresses: string[] }[]> => []),
  addCardAddresses: vi.fn(async (): Promise<string | null> => null),
  detachCard: vi.fn(async (): Promise<{ contactId: string } | { error: string }> => ({ contactId: "N" })),
};
const onMessage = vi.fn();
const onChanged = vi.fn();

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

async function show(contact: Contact, list: AddressBook[]): Promise<void> {
  books = list;
  flushSync(() => root.render(<ContactBooks api={api} contact={contact} onMessage={onMessage} onChanged={onChanged} />));
  await settle();
}
const text = (): string => document.body.textContent ?? "";
const button = (label: string): HTMLButtonElement | undefined => [...document.body.querySelectorAll("button")].find((b) => b.textContent === label);
async function click(label: string): Promise<void> {
  flushSync(() => button(label)!.click());
  await settle();
}
const box = (n: number): HTMLInputElement => document.body.querySelectorAll<HTMLInputElement>("input[type=checkbox]")[n]!;

describe("the address books of a contact", () => {
  it("show nothing without one that could take it", async () => {
    await show(ada, []);
    expect(text()).toBe("");
    await show(ada, [book("1", { syncEnabled: false }), book("2", { isReadOnly: true })]);
    expect(text()).toBe("");
  });

  it("say where it is, and where it is on its way to", async () => {
    await show({ ...ada, cards: [{ id: "K", addressBookId: "1", isReadOnly: true, isDeleting: false }, { id: null, addressBookId: "2", isReadOnly: false, isDeleting: false }] }, [book("1"), book("2")]);
    expect(text()).toContain("Book 1 Read-only: changes you make here stay in Mailroom.");
    expect(text()).toContain("On its way to Book 2");
    expect(button("Add to address book…")).toBeUndefined();
    expect(await axeViolations()).toEqual([]);
  });

  it("delete it from one that can be written to, after a question", async () => {
    const card = (id: string, addressBookId: string, over = {}) => ({ id, addressBookId, isReadOnly: false, isDeleting: false, ...over });
    await show({ ...ada, cards: [card("K1", "1", { isReadOnly: true }), card("K2", "2"), card("K3", "3", { isDeleting: true }), card("K4", "4")] }, [
      book("1"),
      book("2", { isReadOnly: true }),
      book("3"),
      book("4", { syncEnabled: false }),
    ]);
    // A card Mailroom can't edit can still be deleted. One in a read-only address book can't.
    expect([...document.body.querySelectorAll("button")].map((b) => b.getAttribute("aria-label"))).toEqual(["Delete from Book 1", "Not this person in Book 1", "Not this person in Book 2"]);
    expect(text()).toContain("Being deleted from Book 3");
    await click("Delete…");
    expect(text()).toContain("Delete Ada from Book 1?");
    expect(api.deleteCard).not.toHaveBeenCalled();
    expect(await axeViolations()).toEqual([]);
    api.deleteCard.mockResolvedValueOnce("stateMismatch");
    await click("Delete");
    expect(document.body.querySelector("[role=alert]")?.textContent).toContain("can't be deleted");
    expect(onChanged).not.toHaveBeenCalled();
    await click("Delete");
    expect(api.deleteCard.mock.calls).toEqual([["K1"], ["K1"]]);
    expect(onChanged).toHaveBeenCalledTimes(1);
    expect(button("Delete")).toBeUndefined();
  });

  it("give an entry that is someone else a contact of its own, and go there", async () => {
    await show({ ...ada, cards: [{ id: "K1", addressBookId: "1", isReadOnly: false, isDeleting: false }] }, [book("1")]);
    await click("Not this person…");
    expect(text()).toContain("Is the entry in Book 1 someone else?");
    expect(text()).toContain("stay with Ada.");
    expect(api.detachCard).not.toHaveBeenCalled();
    expect(await axeViolations()).toEqual([]);
    api.detachCard.mockResolvedValueOnce({ error: "stateMismatch" });
    await click("Make a separate contact");
    expect(document.body.querySelector("[role=alert]")?.textContent).toContain("Ada may have nothing else");
    expect(onChanged).not.toHaveBeenCalled();
    await click("Make a separate contact");
    expect(api.detachCard.mock.calls).toEqual([["K1"], ["K1"]]);
    expect(onChanged).toHaveBeenCalledTimes(1);
    expect(onMessage.mock.calls).toEqual([[expect.stringContaining("This is the separate contact.")]]);
    expect(window.location.hash).toBe("#/contacts/N");
    expect(button("Make a separate contact")).toBeUndefined();
  });

  it("offer to add the email addresses an entry lacks, and send those left checked", async () => {
    const contact = { ...ada, cards: [{ id: "K1", addressBookId: "1", isReadOnly: false, isDeleting: false }] };
    api.missingAddresses.mockResolvedValueOnce([{ cardId: "K1", addressBookId: "1", addresses: ["learned@example.com", "other@example.com"] }]);
    await show(contact, [book("1")]);
    expect(api.missingAddresses.mock.calls).toEqual([["C1"]]);
    expect(text()).toContain("2 email addresses are not in Book 1.");
    await click("Add there…");
    expect(text()).toContain("Add email addresses to Book 1?");
    expect(api.addCardAddresses).not.toHaveBeenCalled();
    expect(await axeViolations()).toEqual([]);
    flushSync(() => box(0).click());
    flushSync(() => box(1).click());
    expect(button("Add")!.disabled).toBe(true);
    flushSync(() => box(1).click());
    api.addCardAddresses.mockResolvedValueOnce("stateMismatch");
    await click("Add");
    expect(document.body.querySelector("[role=alert]")?.textContent).toContain("can't be added now");
    await click("Add");
    expect(api.addCardAddresses.mock.calls).toEqual([
      ["K1", ["other@example.com"]],
      ["K1", ["other@example.com"]],
    ]);
    expect(onChanged).toHaveBeenCalledTimes(1);
    expect(button("Add")).toBeUndefined();
  });

  it("don't look for missing addresses without an entry that could take them", async () => {
    await show({ ...ada, cards: [{ id: "K1", addressBookId: "1", isReadOnly: true, isDeleting: false }, { id: null, addressBookId: "2", isReadOnly: false, isDeleting: false }] }, [book("1"), book("2")]);
    expect(api.missingAddresses).not.toHaveBeenCalled();
  });

  it("send only the addresses that are left checked", async () => {
    await show(ada, [book("1")]);
    await click("Add to address book…");
    expect(text()).toContain("Add Ada to Book 1?");
    expect(document.body.querySelector("select")).toBeNull();
    expect(await axeViolations()).toEqual([]);
    expect(api.addToAddressBook).not.toHaveBeenCalled();
    flushSync(() => box(1).click());
    await click("Add");
    expect(api.addToAddressBook.mock.calls).toEqual([["1", "C1", ["ada@example.com"]]]);
    expect(onMessage.mock.calls).toEqual([["It goes to Book 1 within about a minute."]]);
    expect(onChanged).toHaveBeenCalledTimes(1);
    expect(button("Add")).toBeUndefined();
  });

  it("let the reader choose between several, and leave out those it is in", async () => {
    await show({ ...ada, cards: [{ id: "K", addressBookId: "1", isReadOnly: false, isDeleting: false }] }, [book("1"), book("2"), book("3")]);
    await click("Add to address book…");
    const select = document.body.querySelector("select")!;
    expect([...select.options].map((o) => o.value)).toEqual(["2", "3"]);
    flushSync(() => {
      select.value = "3";
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await click("Add");
    expect(api.addToAddressBook.mock.calls).toEqual([["3", "C1", ["ada@example.com", "learned@example.com"]]]);
  });

  it("need an address when there is no name", async () => {
    await show({ ...ada, name: "", addresses: ada.addresses.slice(0, 1) }, [book("1")]);
    await click("Add to address book…");
    expect(button("Add")!.disabled).toBe(false);
    flushSync(() => box(0).click());
    expect(button("Add")!.disabled).toBe(true);
    expect(text()).toContain("Choose at least one address.");
  });

  it("keep the question open with what went wrong", async () => {
    await show(ada, [book("1")]);
    await click("Add to address book…");
    for (const [type, said] of [
      ["stateMismatch", "can't take this contact now"],
      ["serverFail", "That didn't work"],
    ] as const) {
      api.addToAddressBook.mockResolvedValueOnce(type);
      await click("Add");
      expect(document.body.querySelector("[role=alert]")?.textContent).toContain(said);
    }
    expect(onChanged).not.toHaveBeenCalled();
  });
});
