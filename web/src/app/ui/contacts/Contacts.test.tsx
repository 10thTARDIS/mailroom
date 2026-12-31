// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// The Contacts list and a contact's page (#816), rendered against a fake
// ContactsApi that answers with REAL #828 responses (core/
// contactsFixtures.testdata.ts). What is pinned is what the page SENDS and
// what it SAYS: the query each filter asks for, the bound of a page, the
// user's own name and "Use theirs", the notes limit, the server's VIP rule on
// un-save, the merge's block carry-over and where it lands, Separate only with
// two or more addresses, the recent-mail search over every address, and the
// key card narrowed to this contact.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useSyncExternalStore } from "react";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { axeViolations } from "../settings/apikeys/axe.testdata";
import { MailStore } from "@mailroom/client-core/sync";
import type { AddressBook, Contact, ContactDetail, ContactGroup, ContactSeparateResult, HeldContactKey, Id } from "@mailroom/client-core/jmap";
import type { ContactsRoute } from "../../../core/routes";
import {
  ADA_MERGED,
  ADA_NAMED,
  ADA_PRE_MERGE,
  GRACE_VIP,
  MERGE_RESULT,
  NEWS_BLOCKED,
  Q_BLOCKED,
  Q_SAVED_BY_NAME,
  Q_SAVED_PAGE1,
  Q_SAVED_PAGE2,
  SEPARATE_RESULT,
  SEPARATE_RESULT_KEPT_NOTES,
  SEPARATE_RESULT_PARTIAL,
} from "../../../../../packages/client-core/src/contactsFixtures.testdata";
import {
  C1_CONTACT_KEY_ALICE,
  C1_CONTACT_KEY_BOB_REMOVED,
  C1_CONTACT_KEY_CAROL,
} from "../../../../../packages/client-core/src/keyHistoryFixtures.testdata";
import type { ContactOutcome, ContactPatch, ContactsApi, ContactsPage, RecentMail } from "./api";

const store = new MailStore(null);
const readCorrespondents = vi.fn(async (): Promise<{ keys: HeldContactKey[]; contacts: Contact[] } | null> => ({
  keys: [],
  contacts: [],
}));

vi.mock("../../state", () => ({
  useApp: () => ({ pushToast: () => 1, client: {}, actions: {} }),
  useMailState: () => useSyncExternalStore(store.subscribe, store.getState),
}));
vi.mock("../settings/keys/api", () => ({
  useKeysApi: () => ({
    readCorrespondents,
    correspondentKeyHistory: async () => ({ ok: true, value: [] }),
    refreshCorrespondentKey: async () => ({ ok: false, error: "failed" }),
    removeCorrespondentKey: async () => ({ ok: true, value: undefined }),
    decideCorrespondentKey: async () => ({ ok: true, value: undefined }),
    checkContactKey: async () => ({ kind: "failed" }),
    importContactKey: async () => ({ kind: "failed" }),
  }),
}));

import { ContactsList } from "./ContactsList";
import { ContactPage } from "./ContactPage";
import { settle } from "../../../testing/settle";

// -- the fake server --------------------------------------------------------

type QueryArgs = Parameters<ContactsApi["query"]>[0];
let queries: QueryArgs[];
let books: AddressBook[] | null;
let sentTo: [Id, Id, string[]][];
let refuse: Id[];
let groups: ContactGroup[] | null;
let searchesGroups: boolean;
let groupCalls: unknown[][];
let groupError: string | null;
let gate: Promise<void> | undefined;
let updates: { id: Id; patch: ContactPatch }[];
let merges: { into: Id; from: Id }[];
let creates: Parameters<ContactsApi["create"]>[0][];
let createOutcome: ContactOutcome<Contact> | null;
let separates: { addressIds: Id[]; mergedContactIds: Id[] }[];
let recentAsked: Contact["addresses"][];
let pages: (args: QueryArgs) => ContactsPage;
let current: Contact | null;
let byAddress: Record<string, Contact>;
let separateResult: ContactSeparateResult;

const ok = <T,>(value: T): ContactOutcome<T> => ({ ok: true, value });

function fakeApi(): ContactsApi {
  return {
    query: async (args) => {
      queries.push(args);
      return ok(pages(args));
    },
    addressBooks: async () => (books === null ? null : { accounts: [], books }),
    addToAddressBook: async (book, contact, addresses) => {
      sentTo.push([book, contact, addresses]);
      await gate;
      return refuse.includes(contact) ? "stateMismatch" : null;
    },
    searchesGroups: () => searchesGroups,
    contactGroups: async () => groups,
    createContactGroup: async (...args) => {
      groupCalls.push(["create", ...args]);
      return groupError ? { type: groupError } : { id: "new" };
    },
    updateContactGroup: async (...args) => {
      groupCalls.push(["update", ...args]);
      return groupError ? { type: groupError } : null;
    },
    deleteContactGroup: async (...args) => {
      groupCalls.push(["delete", ...args]);
      return groupError ? { type: groupError } : null;
    },
    addGroupToAddressBook: async (...args) => {
      groupCalls.push(["add", ...args]);
      return groupError;
    },
    deleteCard: async () => null,
    missingAddresses: async () => [],
    addCardAddresses: async () => null,
    detachCard: async () => ({ error: "stateMismatch" }),
    uploadContactFile: async () => null,
    contactFile: async () => null,
    lostEdits: async () => null,
    applyLostEdit: async () => null,
    dismissLostEdit: async () => null,
    get: async () => ok(current),
    byAddress: async (a) => ok(byAddress[a.trim()] ?? null),
    update: async (id, patch) => {
      updates.push({ id, patch });
      if (current) current = { ...current, ...patch } as Contact;
      return ok(undefined);
    },
    setPhoto: async () => ok(undefined),
    merge: async (into, from) => {
      merges.push({ into, from });
      return ok(MERGE_RESULT);
    },
    create: async (contact) => {
      creates.push(contact);
      return createOutcome ?? ok({ id: "new", displayName: "", name: contact.userName ?? "", userName: contact.userName ?? null, isSaved: true, addresses: [] });
    },
    separate: async (_id, addressIds, mergedContactIds) => {
      separates.push({ addressIds, mergedContactIds });
      return ok(separateResult);
    },
    recentMail: async (addresses) => {
      recentAsked.push(addresses);
      const mail: RecentMail = { ids: [], total: 0, query: "from:x@example.com", skipped: [] };
      return ok(mail);
    },
  };
}

async function settleAll(): Promise<void> {
  for (let i = 0; i < 6; i++) await settle();
}
async function click(el: Element): Promise<void> {
  flushSync(() => {
    el.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
  });
  await settleAll();
}
function type(el: HTMLInputElement | HTMLTextAreaElement, value: string): void {
  const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(proto, "value")?.set;
  flushSync(() => {
    setter?.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
}
function key(el: Element, k: string): void {
  flushSync(() => {
    el.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true }));
  });
}
const byText = (sel: string, text: string | RegExp): HTMLElement => {
  const found = [...document.querySelectorAll<HTMLElement>(sel)].find((n) =>
    typeof text === "string" ? n.textContent?.trim() === text : text.test(n.textContent ?? ""),
  );
  if (!found) throw new Error(`no ${sel} with ${String(text)}; page: ${document.body.textContent?.slice(0, 600)}`);
  return found;
};
const maybe = (sel: string, text: string): HTMLElement | undefined =>
  [...document.querySelectorAll<HTMLElement>(sel)].find((n) => n.textContent?.trim() === text);

let root: Root;
beforeEach(() => {
  queries = [];
  books = null;
  sentTo = [];
  refuse = [];
  groups = null;
  searchesGroups = true;
  groupCalls = [];
  groupError = null;
  gate = undefined;
  updates = [];
  merges = [];
  creates = [];
  createOutcome = null;
  separates = [];
  recentAsked = [];
  current = null;
  byAddress = {};
  separateResult = SEPARATE_RESULT;
  pages = () => ({ list: Q_SAVED_BY_NAME.get.list, total: Q_SAVED_BY_NAME.query.total, position: 0 });
  readCorrespondents.mockClear();
  window.location.hash = "#/contacts";
  const host = document.createElement("div");
  document.body.replaceChildren(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
});

async function renderList(route: ContactsRoute): Promise<void> {
  flushSync(() =>
    root.render(<ContactsList api={fakeApi()} route={route} version={0} onChanged={() => {}} onMessage={() => {}} />),
  );
  await settleAll();
}

async function renderPage(contact: Contact, route: ContactsRoute = { page: "contacts", id: contact.id }): Promise<void> {
  current = contact;
  flushSync(() =>
    root.render(
      <ContactPage api={fakeApi()} id={contact.id} route={route} onChanged={() => {}} onMessage={() => {}} />,
    ),
  );
  await settleAll();
}

// -- the list ----------------------------------------------------------------

describe("the Contacts list (#816)", () => {
  it("asks for SAVED contacts by default, sorted by name", async () => {
    await renderList({ page: "contacts" });
    expect(queries[0]?.filter).toEqual({ isSaved: true });
    expect(queries[0]?.sort).toEqual([{ property: "name", isAscending: true }]);
    // The captured rows: alice (no name: the address), and Ada by her own name.
    expect([...document.querySelectorAll(".contacts-row-name")].map((n) => n.textContent)).toEqual([
      "alice@example.org",
      "Countess Ada",
    ]);
  });

  it("Blocked senders asks for isBlocked WITHOUT isSaved, and lists a sender who was never saved", async () => {
    pages = () => ({ list: Q_BLOCKED.get.list, total: Q_BLOCKED.query.total, position: 0 });
    await renderList({ page: "contacts", filter: "blocked" });
    expect(queries[0]?.filter).toEqual({ isBlocked: true });
    expect(byText(".contacts-row-name", "The Grand Theatre")).toBeTruthy();
    expect(byText(".contacts-chip", "Blocked")).toBeTruthy();
  });

  it("the Blocked senders chip navigates to the blocked filter", async () => {
    await renderList({ page: "contacts" });
    expect(byText("button.chip-button", "All saved").getAttribute("aria-pressed")).toBe("true");
    await click(byText("button.chip-button", "Blocked senders"));
    expect(window.location.hash).toBe("#/contacts?filter=blocked");
  });

  it("sorts by last mail newest first when the route says so", async () => {
    await renderList({ page: "contacts", sort: "last" });
    expect(queries[0]?.sort).toEqual([{ property: "lastMailAt", isAscending: false }]);
  });

  describe("contact groups (#342)", () => {
    const person = (id: string, name: string) =>
      ({ id, displayName: "", name, userName: name, isSaved: true, addresses: [{ id, address: `${name.toLowerCase()}@example.com`, reachedMeAt: null }] }) as Contact;
    const people = [person("1", "Ann"), person("2", "Bo")];
    const place = (over = {}): ContactGroup["addressBooks"][number] => ({ addressBookId: "B", form: "card", unknownMembers: 0, isReadOnly: false, isPending: false, ...over });
    const group = (over: Partial<ContactGroup> = {}): ContactGroup => ({ id: "G", name: "Family", memberIds: { "1": true, "2": true }, onlyInMailroom: [], addressBooks: [], ...over });
    const book = (id: string, over = {}) => ({ id, addressBookAccountId: "A", name: `Book ${id}`, syncEnabled: true, isReadOnly: false, state: "ok", stateDetail: "", ...over }) as AddressBook;
    const said: string[] = [];
    let changes = 0;
    async function show(route: ContactsRoute): Promise<void> {
      said.length = changes = 0;
      pages = () => ({ list: people, total: people.length, position: 0 });
      const api = fakeApi();
      flushSync(() => root.render(<ContactsList api={api} route={route} version={0} onChanged={() => changes++} onMessage={(m) => said.push(m)} />));
      await settleAll();
    }
    function pick(select: HTMLSelectElement, value: string): void {
      flushSync(() => {
        select.value = value;
        select.dispatchEvent(new Event("change", { bubbles: true }));
      });
    }
    const page = (): string => document.body.textContent ?? "";

    it("are not mentioned by a server that has none to give", async () => {
      await show({ page: "contacts" });
      expect(page()).not.toMatch(/group/i);
    });

    it("lists everyone in the chosen one, and not by whether they are saved", async () => {
      groups = [group(), group({ id: "H", name: "Work\u202e", memberIds: {} })];
      await show({ page: "contacts" });
      const select = document.querySelector<HTMLSelectElement>(".contacts-group-select")!;
      expect([...select.options].map((o) => o.text)).toEqual(["Everyone", "Family (2)", "Work (0)"]);
      pick(select, "G");
      expect(window.location.hash).toBe("#/contacts?group=G");
      await show({ page: "contacts", group: "G", filter: "vip", q: "a" });
      expect(queries.at(-1)?.filter).toEqual({ inGroup: "G", text: "a" });
      expect(maybe("button.chip-button", "VIP")).toBeUndefined();
      expect(page()).toContain("This group is in Mailroom only.");
      expect(maybe("button", "Add to address book…")).toBeUndefined();
      expect(await axeViolations()).toEqual([]);
    });

    it("say where they are kept, and who is not there", async () => {
      books = [book("B"), book("R", { isReadOnly: true })];
      groups = [group({ onlyInMailroom: ["2"], addressBooks: [place({ unknownMembers: 3 }), place({ addressBookId: "R", isReadOnly: true })] })];
      await show({ page: "contacts", group: "G" });
      expect(page()).toContain("In Book B. 3 more people are in it there, but not in Mailroom.");
      expect(page()).toContain("In Book R, where Mailroom can’t change it.");
      expect(page()).toContain("1 person is in this group in Mailroom only.");
    });

    it("are made with a name, and a name that is taken stays in the form", async () => {
      groups = [];
      await show({ page: "contacts" });
      await click(byText("button", "New group…"));
      const input = document.querySelector<HTMLInputElement>(".contacts-add-form input")!;
      expect(document.activeElement).toBe(input);
      type(input, " Family ");
      groupError = "alreadyExists";
      await click(byText("button", "Make group"));
      expect(byText("[role=alert]", "You have a group with that name already.")).toBeTruthy();
      groupError = null;
      await click(byText("button", "Make group"));
      expect(groupCalls).toEqual([["create", "Family"], ["create", "Family"]]);
      expect(window.location.hash).toBe("#/contacts?group=new");
    });

    it("lead to the mail of the people in them", async () => {
      const link = (): HTMLAnchorElement | undefined => maybe("a", "See their mail") as HTMLAnchorElement | undefined;
      groups = [group({ name: "Book club" }), group({ id: "H", name: "Empty", memberIds: {} })];
      await show({ page: "contacts", group: "G" });
      expect(decodeURIComponent(link()?.getAttribute("href") ?? "")).toContain('from:"group:Book club" OR to:"group:Book club"');
      await show({ page: "contacts", group: "H" });
      expect(link()).toBeUndefined();
      searchesGroups = false; // an older server
      await show({ page: "contacts", group: "G" });
      expect(link()).toBeUndefined();
    });

    it("are renamed", async () => {
      groups = [group()];
      await show({ page: "contacts", group: "G" });
      await click(byText("button", "Rename…"));
      const input = document.querySelector<HTMLInputElement>(".contacts-add-form input")!;
      expect(input.value).toBe("Family");
      type(input, "Kin");
      await click(byText("button", "Save name"));
      expect(groupCalls).toEqual([["update", "G", { name: "Kin" }]]);
      expect(changes).toBe(1);
    });

    it("are deleted only after a question that names the count and the address book", async () => {
      books = [book("B")];
      groups = [group({ addressBooks: [place(), place({ form: "category" })] })];
      await show({ page: "contacts", group: "G" });
      await click(byText("button", "Delete group…"));
      const dialog = document.querySelector("[role=dialog]")!;
      expect(dialog.getAttribute("aria-label")).toBe("Delete the group Family?");
      expect(dialog.textContent).toContain("2 people are in it. They stay in your contacts.");
      expect(dialog.textContent!.split("The group is deleted from Book B too.")).toHaveLength(2);
      expect(groupCalls).toEqual([]);
      groupError = "forbidden";
      await click(byText("[role=dialog] button", "Delete group"));
      expect(byText("[role=dialog] [role=alert]", "An address book that has this group can’t be changed.")).toBeTruthy();
      groupError = null;
      await click(byText("[role=dialog] button", "Delete group"));
      expect(groupCalls).toEqual([["delete", "G"], ["delete", "G"]]);
      expect(window.location.hash).toBe("#/contacts");
    });

    it("go to an address book that does not have them", async () => {
      books = [book("B"), book("C"), book("R", { isReadOnly: true })];
      groups = [group({ addressBooks: [place()] })];
      await show({ page: "contacts", group: "G" });
      await click(byText("button", "Add to address book…"));
      expect(document.querySelector("[role=dialog]")?.getAttribute("aria-label")).toBe("Add Family to Book C?");
      await click(byText("[role=dialog] button", "Add"));
      expect(groupCalls).toEqual([["add", "C", "G"]]);
    });

    it("take the chosen contacts, or lose them", async () => {
      groups = [group({ memberIds: { "1": true } }), group({ id: "H", name: "All", memberIds: { "1": true, "2": true } })];
      await show({ page: "contacts" });
      await click(byText("button", "Choose contacts…"));
      expect(maybe("button", "Add to address book…")).toBeUndefined();
      await click(byText("button", "Choose all shown"));
      await click(byText("button", "Add to group…"));
      const select = document.querySelector<HTMLSelectElement>("[role=dialog] select")!;
      // Not the one they are all in.
      expect([...select.options].map((o) => o.text)).toEqual(["Family", "New group"]);
      expect(await axeViolations()).toEqual([]);
      await click(byText("[role=dialog] button", "Add"));
      expect(groupCalls).toEqual([["update", "G", { add: ["2"] }]]);
      expect(said).toEqual(["2 contacts are in Family."]);

      await show({ page: "contacts", group: "H" });
      await click(byText("button", "Choose contacts…"));
      await click(byText(".contacts-row-choice", /^Bo/).querySelector("input")!);
      await click(byText("button", "Remove from All"));
      expect(groupCalls.at(-1)).toEqual(["update", "H", { remove: ["2"] }]);
      expect(said).toEqual(["1 contact is no longer in All."]);
    });

    it("are on a contact's page, to leave and to join, also a new one", async () => {
      groups = [group(), group({ id: "H", name: "Other", memberIds: { "2": true } })];
      await renderPage(people[0]!);
      expect(byText(".contact-page a", "Family").getAttribute("href")).toBe("#/contacts?group=G");
      expect(maybe(".contact-page a", "Other")).toBeUndefined();
      await click(document.querySelector('[aria-label="Remove from Family"]')!);
      expect(groupCalls).toEqual([["update", "G", { remove: ["1"] }]]);
      await click(byText("button", "Add to group…"));
      pick(document.querySelector<HTMLSelectElement>("[role=dialog] select")!, "");
      expect((byText("[role=dialog] button", "Add") as HTMLButtonElement).disabled).toBe(true);
      type(document.querySelector<HTMLInputElement>("[role=dialog] input")!, "Club");
      await click(byText("[role=dialog] button", "Add"));
      expect(groupCalls.at(-1)).toEqual(["create", "Club", ["1"]]);
    });
  });

  describe("choosing several for an address book", () => {
    const book = (id: string, over = {}) => ({ id, addressBookAccountId: "A", name: `Book ${id}`, syncEnabled: true, isReadOnly: false, state: "ok", stateDetail: "", ...over }) as AddressBook;
    const person = (id: string, name: string, addresses: string[], over = {}) =>
      ({ id, displayName: "", name, userName: name || null, isSaved: true, addresses: addresses.map((address) => ({ id: address, address, reachedMeAt: null })), ...over }) as Contact;
    const people = [
      person("1", "Ann", ["ann@example.com", "learned@example.com"]),
      person("2", "Bo", ["bo@example.com"]),
      person("3", "Cy", ["cy@example.com"], { cards: [{ id: "K", addressBookId: "1", isReadOnly: false, isDeleting: false }] }),
      person("4", "Di", []),
    ];
    const said: string[] = [];
    let changes = 0;
    async function show(list = people): Promise<void> {
      said.length = changes = 0;
      pages = () => ({ list, total: list.length, position: 0 });
      const api = fakeApi();
      flushSync(() => root.render(<ContactsList api={api} route={{ page: "contacts" }} version={0} onChanged={() => changes++} onMessage={(m) => said.push(m)} />));
      await settleAll();
    }
    const row = (name: string): HTMLInputElement => byText(".contacts-row-choice", new RegExp(`^${name}`)).querySelector("input")!;

    it("is offered only when an address book can take them", async () => {
      await show();
      expect(maybe("button", "Choose contacts…")).toBeUndefined();
      flushSync(() => root.render(null));
      books = [book("1", { isReadOnly: true }), book("2", { syncEnabled: false })];
      await show();
      expect(maybe("button", "Choose contacts…")).toBeUndefined();
    });

    it("adds those not there yet, with the addresses left checked", async () => {
      books = [book("1")];
      await show();
      await click(byText("button", "Choose contacts…"));
      expect(document.querySelectorAll("a.contacts-row")).toHaveLength(0);
      expect((byText("button", "Add to address book…") as HTMLButtonElement).disabled).toBe(true);
      await click(row("Ann"));
      expect(byText("[role=status]", "1 contact chosen")).toBeTruthy();
      await click(byText("button", "Choose all shown"));
      await click(row("Bo"));
      expect(byText("[role=status]", "3 contacts chosen")).toBeTruthy();
      await click(byText("button", "Add to address book…"));
      expect(document.querySelector("[role=dialog]")?.getAttribute("aria-label")).toBe("Add 2 contacts to Book 1?");
      expect(document.body.textContent).toContain("1 of them is there already.");
      expect(sentTo).toEqual([]);
      expect(await axeViolations()).toEqual([]);
      await click(byText("[role=dialog] label", "learned@example.com").querySelector("input")!);
      await click(byText("[role=dialog] button", "Add"));
      expect(sentTo).toEqual([["1", "1", ["ann@example.com"]], ["1", "4", []]]);
      expect(said).toEqual(["2 contacts go to Book 1 within about a minute."]);
      expect(changes).toBe(1);
      expect(document.querySelector("[role=dialog], .contacts-row-choice")).toBeNull();
    });

    it("keeps those chosen that could not be added", async () => {
      books = [book("1"), book("2")];
      refuse = ["1"];
      await show();
      await click(byText("button", "Choose contacts…"));
      await click(byText("button", "Choose all shown"));
      await click(byText("button", "Add to address book…"));
      const select = document.querySelector<HTMLSelectElement>("[role=dialog] select")!;
      flushSync(() => {
        select.value = "2";
        select.dispatchEvent(new Event("change", { bubbles: true }));
      });
      await click(byText("[role=dialog] button", "Add"));
      expect(sentTo.map((s) => s.slice(0, 2))).toEqual([["2", "1"], ["2", "2"], ["2", "3"], ["2", "4"]]);
      expect(said).toEqual(["3 contacts go to Book 2 within about a minute. 1 could not be added, and is still chosen."]);
      expect(row("Ann").checked).toBe(true);
      expect(row("Bo").checked).toBe(false);
    });

    it("adds no more after Cancel", async () => {
      books = [book("2")];
      let go = (): void => {};
      gate = new Promise((done) => (go = done));
      await show();
      await click(byText("button", "Choose contacts…"));
      await click(byText("button", "Choose all shown"));
      await click(byText("button", "Add to address book…"));
      await click(byText("[role=dialog] button", "Add"));
      expect(byText("[role=dialog] button", "Adding…")).toBeTruthy();
      await click(byText("[role=dialog] button", "Cancel"));
      go();
      await settleAll();
      expect(sentTo).toHaveLength(1);
      expect(said).toEqual([]);
      expect(changes).toBe(1);
    });

    it("sends no nameless contact without an address, and nothing after Cancel", async () => {
      books = [book("1")];
      await show([person("5", "", ["only@example.com"]), people[2]!]);
      await click(byText("button", "Choose contacts…"));
      await click(row("only"));
      await click(byText("button", "Add to address book…"));
      await click(document.querySelector("[role=dialog] input[type=checkbox]")!);
      expect((byText("[role=dialog] button", "Add") as HTMLButtonElement).disabled).toBe(true);
      await click(byText("[role=dialog] button", "Cancel"));
      await click(row("only"));
      await click(row("Cy"));
      await click(byText("button", "Add to address book…"));
      expect(document.querySelector("[role=dialog]")?.getAttribute("aria-label")).toBe("They are all in Book 1");
      expect((byText("[role=dialog] button", "Add") as HTMLButtonElement).disabled).toBe(true);
      await click(byText("[role=dialog] button", "Cancel"));
      await click(byText(".contacts-choosing button", "Cancel"));
      expect(document.querySelectorAll("a.contacts-row")).toHaveLength(2);
      expect(sentTo).toEqual([]);
    });
  });

  it("says the bound of a page, and Show more asks from where it stopped", async () => {
    pages = (args) =>
      args.position === 0
        ? { list: Q_SAVED_PAGE1.get.list, total: Q_SAVED_PAGE1.query.total, position: 0 }
        : { list: Q_SAVED_PAGE2.get.list, total: Q_SAVED_PAGE2.query.total, position: 1 };
    await renderList({ page: "contacts" });
    expect(byText(".contacts-bound", "Showing 1 of 2")).toBeTruthy();
    await click(byText("button", "Show more"));
    expect(queries[1]?.position).toBe(1);
    expect(byText(".contacts-bound", "2 contacts")).toBeTruthy();
    expect(maybe("button", "Show more")).toBeUndefined();
  });

  it("an empty saved list says what saves a contact", async () => {
    pages = () => ({ list: [], total: 0, position: 0 });
    await renderList({ page: "contacts" });
    expect(document.querySelector(".contacts-empty")?.textContent).toBe(
      "People you send mail to appear here. Add anyone else with “Add a contact…”, or with “Add to contacts” next to their address.",
    );
  });

  it("a server without saved contacts is said so, not listed", async () => {
    const { isSaved: _drop, ...old } = ADA_NAMED;
    pages = () => ({ list: [old as Contact], total: 1, position: 0 });
    await renderList({ page: "contacts" });
    expect(document.body.textContent).toContain("This server cannot list saved contacts.");
    expect(document.querySelector(".contacts-row")).toBeNull();
  });

  it("opening a row keeps the list's filter in the contact's URL", async () => {
    pages = () => ({ list: Q_BLOCKED.get.list, total: 1, position: 0 });
    await renderList({ page: "contacts", filter: "blocked", q: "the" });
    await click(document.querySelector(".contacts-row") as Element);
    expect(window.location.hash).toBe(`#/contacts/${NEWS_BLOCKED.id}?filter=blocked&q=the`);
  });

  const fill = async (label: string, value: string): Promise<void> => {
    const l = byText(".contacts-add-form label", label) as HTMLLabelElement;
    type(document.getElementById(l.htmlFor) as HTMLInputElement, value);
    await settleAll();
  };
  const submit = (): HTMLButtonElement => byText(".contacts-add-form button", "Add to contacts") as HTMLButtonElement;

  it("Add a contact finds an address Mailroom knows and saves it, creating nothing", async () => {
    byAddress = { "updates@news.theatre.example.com": NEWS_BLOCKED };
    await renderList({ page: "contacts" });
    await click(byText("button", "Add a contact…"));
    await fill("Email address", "updates@news.theatre.example.com");
    await click(submit());
    expect(updates).toEqual([{ id: NEWS_BLOCKED.id, patch: { isSaved: true } }]);
    expect(creates).toEqual([]);
    expect(window.location.hash).toBe(`#/contacts/${NEWS_BLOCKED.id}`);
  });

  it("a typed name is given to a contact you had not named, and never replaces yours", async () => {
    byAddress = { "updates@news.theatre.example.com": NEWS_BLOCKED, "ada@example.org": ADA_NAMED };
    await renderList({ page: "contacts" });
    await click(byText("button", "Add a contact…"));
    await fill("Name", "The theatre");
    await fill("Email address", "updates@news.theatre.example.com");
    await click(submit());
    expect(updates).toEqual([{ id: NEWS_BLOCKED.id, patch: { isSaved: true, userName: "The theatre" } }]);
    updates = [];
    await click(byText("button", "Add a contact…"));
    await fill("Name", "Someone");
    await fill("Email address", "ada@example.org");
    await click(submit());
    expect(updates).toEqual([]);
    expect(window.location.hash).toBe(`#/contacts/${ADA_NAMED.id}`);
  });

  it("an address with no mail, or a name alone, makes a new contact", async () => {
    await renderList({ page: "contacts" });
    await click(byText("button", "Add a contact…"));
    expect(submit().disabled).toBe(true);
    await fill("Name", " Pat ");
    expect(submit().disabled).toBe(false);
    await fill("Email address", "not an address");
    expect(submit().disabled).toBe(true);
    await fill("Email address", "pat@example.net");
    await click(submit());
    expect(window.location.hash).toBe("#/contacts/new");
    await click(byText("button", "Add a contact…"));
    await fill("Name", "Sam");
    await click(submit());
    expect(creates).toEqual([{ userName: "Pat", address: "pat@example.net" }, { userName: "Sam" }]);
    expect(updates).toEqual([]);
  });

  it("says why a contact was not added: an older server, and a refused address", async () => {
    createOutcome = { ok: false, error: "unavailable" };
    await renderList({ page: "contacts" });
    await click(byText("button", "Add a contact…"));
    await fill("Email address", "nobody@example.net");
    await click(submit());
    const said = (): string => document.querySelector('.contacts-add-form [role="alert"]')?.textContent ?? "";
    expect(said()).toContain("There is no mail from or to nobody@example.net yet");
    createOutcome = { ok: false, error: "addressRefused" };
    await click(submit());
    expect(said()).toContain("Your own addresses can’t be contacts.");
    expect(window.location.hash).toBe("#/contacts");
  });
});

// -- hostile names (#816 security review) ------------------------------------

describe("a stranger's name on the Contacts surfaces", () => {
  // DERIVED from the captured theatre: a learned name with an override, and one
  // that is an address.
  const rlo: Contact = { ...NEWS_BLOCKED, name: "\u202Eevil\u202C Theatre", displayName: "\u202Eevil\u202C Theatre" };
  const ceo: Contact = { ...NEWS_BLOCKED, name: "ceo@example.com", displayName: "ceo@example.com" };

  it("the list row shows it without the control, with the real address", async () => {
    pages = () => ({ list: [rlo, ceo], total: 2, position: 0 });
    await renderList({ page: "contacts", filter: "blocked" });
    const rows = [...document.querySelectorAll(".contacts-row")];
    expect(rows[0]?.querySelector(".contacts-row-name")?.textContent).toBe("evil Theatre");
    expect(document.body.textContent).not.toContain("\u202E");
    expect(rows[1]?.querySelector(".contacts-row-name")?.textContent).toBe("ceo@example.com");
    expect(rows[1]?.querySelector(".contacts-row-address")?.textContent).toBe("updates@news.theatre.example.com");
  });

  it("the page's heading shows the real address under an address-shaped name", async () => {
    await renderPage(ceo);
    expect(document.querySelector("h1.contact-name")?.textContent).toBe("ceo@example.com");
    expect(document.querySelector(".contact-real-address")?.textContent).toBe("updates@news.theatre.example.com");
  });

  it("the merge dialog's options and preview use the formatter", async () => {
    byAddress = { "updates@news.theatre.example.com": rlo };
    pages = () => ({ list: [], total: 0, position: 0 });
    await renderPage(ADA_PRE_MERGE);
    await click(byText("button", "Merge with…"));
    const input = document.querySelector('[role="dialog"] input[role="combobox"]') as HTMLInputElement;
    type(input, "updates@news.theatre.example.com");
    await new Promise((r) => setTimeout(r, 260));
    await settleAll();
    const option = document.querySelector(".contact-merge-option") as HTMLElement;
    expect(option.querySelector(".contact-merge-option-name")?.textContent).toBe("evil Theatre");
    expect(option.querySelector(".contact-merge-option-address")?.textContent?.trim()).toBe("updates@news.theatre.example.com");
    key(input, "Enter");
    await settleAll();
    const dialog = document.querySelector('[role="dialog"]') as HTMLElement;
    expect(dialog.textContent).toContain("Merging evil Theatre <updates@news.theatre.example.com> into Countess Ada");
    expect(dialog.textContent).not.toContain("\u202E");
  });
});

// -- one contact ---------------------------------------------------------------

describe("a contact's page (#816)", () => {
  it("shows the user's name large, the learned one small, and Use theirs clears the user's", async () => {
    await renderPage(ADA_NAMED);
    expect(document.querySelector("h1.contact-name")?.textContent).toBe("Countess Ada");
    expect(document.querySelector(".contact-learned")?.textContent).toContain("Their mail says “Ada Lovelace”.");
    await click(byText("button", "Use theirs"));
    expect(updates).toEqual([{ id: ADA_NAMED.id, patch: { userName: null } }]);
  });

  it("Edit name sets userName, and an empty name clears it", async () => {
    await renderPage(ADA_NAMED);
    await click(byText("button", "Edit name"));
    const input = document.querySelector(".contact-name-form input") as HTMLInputElement;
    expect(input.value).toBe("Countess Ada");
    type(input, "  Ada L.  ");
    await click(byText("button", "Save name"));
    expect(updates[0]).toEqual({ id: ADA_NAMED.id, patch: { userName: "Ada L." } });
    await click(byText("button", "Edit name"));
    type(document.querySelector(".contact-name-form input") as HTMLInputElement, "   ");
    await click(byText("button", "Save name"));
    expect(updates[1]).toEqual({ id: ADA_NAMED.id, patch: { userName: null } });
  });

  it("a name over 200 characters is refused before it is sent", async () => {
    await renderPage(ADA_NAMED);
    await click(byText("button", "Edit name"));
    type(document.querySelector(".contact-name-form input") as HTMLInputElement, "x".repeat(201));
    await click(byText("button", "Save name"));
    expect(updates).toEqual([]);
    expect(document.querySelector('.contact-name-form [role="alert"]')?.textContent).toBe(
      "A name can be at most 200 characters.",
    );
  });

  it("notes: a live count, 4,000 characters saves, 4,001 cannot", async () => {
    await renderPage(ADA_NAMED);
    const area = document.querySelector("textarea.contact-notes") as HTMLTextAreaElement;
    expect(area.value).toBe("Met at the\nanalytical engine talk.");
    const save = byText("button", "Save notes") as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    type(area, "n".repeat(4001));
    await settleAll();
    expect(document.querySelector(".contact-notes-count")?.textContent).toBe(
      "4,001 of 4,000 characters: shorten the notes to save them.",
    );
    expect((byText("button", "Save notes") as HTMLButtonElement).disabled).toBe(true);
    type(area, "n".repeat(4000));
    await settleAll();
    expect(document.querySelector(".contact-notes-count")?.textContent).toBe("4,000 of 4,000 characters");
    await click(byText("button", "Save notes"));
    expect(updates).toEqual([{ id: ADA_NAMED.id, patch: { notes: "n".repeat(4000) } }]);
  });

  const DETAILS: ContactDetail[] = [
    { id: "d1", kind: "phone", label: "work", value: "+1 555 0100", address: null },
    { id: "d2", kind: "birthday", label: "", value: "--02-29", address: null },
    { id: "d3", kind: "url", label: "", value: "https://example.com/me", address: null },
    { id: "d4", kind: "organization", label: "", value: "javascript:alert(1)", address: null },
  ];
  const button = (name: string): HTMLButtonElement => {
    const b = [...document.body.querySelectorAll("button")].find((x) => x.textContent === name);
    if (!b) throw new Error(`no button ${name}`);
    return b;
  };
  const field = (label: string, n = 0): HTMLInputElement => {
    const l = [...document.body.querySelectorAll("label")].filter((x) => x.textContent === label)[n];
    const el = l ? document.getElementById(l.htmlFor) : null;
    if (!el) throw new Error(`no field ${label}`);
    return el as HTMLInputElement;
  };

  it("details: shown with links for a phone and a website only, and absent on a server without them", async () => {
    await renderPage({ ...ADA_NAMED, details: DETAILS });
    const box = document.body.querySelector(".contact-details")!;
    expect(box.textContent).toContain("Phone (work)");
    expect(box.textContent).toMatch(/29/);
    expect([...box.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual(["tel:+15550100", "https://example.com/me"]);
    await renderPage({ ...ADA_PRE_MERGE, details: undefined });
    expect(document.body.textContent).not.toContain("Add details");
  });

  it("details: saves the whole list, keeping each id, and focuses what was added", async () => {
    await renderPage({ ...ADA_NAMED, details: DETAILS.slice(0, 2) });
    await click(button("Edit details"));
    expect(document.activeElement).toBe(field("Phone"));
    type(field("Phone"), "+1 555 0199");
    const kind = field("Add another detail") as unknown as HTMLSelectElement;
    flushSync(() => {
      kind.value = "url";
      kind.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await click(button("Add"));
    expect(document.activeElement).toBe(field("Website"));
    type(field("Website"), "example.org");
    await click(button("Save details"));
    expect(updates).toEqual([
      {
        id: ADA_NAMED.id,
        patch: {
          details: [
            { id: "d1", kind: "phone", label: "work", value: "+1 555 0199" },
            { id: "d2", kind: "birthday", label: "", value: "--02-29" },
            { kind: "url", label: "", value: "https://example.org" },
          ],
        },
      },
    ]);
    expect(document.activeElement).toBe(button("Edit details"));
  });

  it("details: an entry the server would refuse is said beside it, and nothing is sent", async () => {
    await renderPage({ ...ADA_NAMED, details: [] });
    await click(button("Add details"));
    await click(button("Save details"));
    expect(updates).toEqual([]);
    const el = field("Phone");
    expect(el.getAttribute("aria-invalid")).toBe("true");
    expect(document.getElementById(el.getAttribute("aria-describedby")!)?.textContent).toContain("empty");
    expect(document.activeElement).toBe(el);
  });

  it("details: a list that changed elsewhere is not overwritten, and the draft stays", async () => {
    await renderPage({ ...ADA_NAMED, details: DETAILS.slice(0, 1) });
    await click(button("Edit details"));
    type(field("Phone"), "+1 555 0199");
    current = { ...ADA_NAMED, details: DETAILS.slice(0, 2) }; // another device
    await click(button("Save details"));
    expect(updates).toEqual([]);
    expect(document.body.querySelector(".contact-details-form [role=alert]")?.textContent).toContain("changed somewhere else");
    expect(field("Phone").value).toBe("+1 555 0199");
    await click(button("Cancel"));
    expect(document.body.querySelectorAll(".contact-detail")).toHaveLength(2);
  });

  it("Remove on a VIP says they stay a VIP, and sends only isSaved:false (the server keeps VIP)", async () => {
    await renderPage(GRACE_VIP);
    await click(byText("button", "Remove from contacts…"));
    const dialog = document.querySelector('[role="dialog"]') as HTMLElement;
    expect(dialog.textContent).toContain("Nothing is deleted");
    expect(dialog.textContent).toContain("Grace Hopper stays a VIP");
    await click(byText('[role="dialog"] button', "Remove from contacts"));
    expect(updates).toEqual([{ id: GRACE_VIP.id, patch: { isSaved: false } }]);
  });

  it("Remove on a contact who is not a VIP says nothing about VIP", async () => {
    await renderPage(ADA_NAMED);
    await click(byText("button", "Remove from contacts…"));
    expect(document.querySelector('[role="dialog"]')?.textContent).not.toContain("VIP");
  });

  it("an unsaved contact's page offers Add to contacts", async () => {
    await renderPage(NEWS_BLOCKED);
    expect(document.body.textContent).toContain("Not in your contacts.");
    await click(byText("button.contact-save", "Add to contacts"));
    expect(updates).toEqual([{ id: NEWS_BLOCKED.id, patch: { isSaved: true } }]);
  });

  it("Separate is offered only with two or more addresses", async () => {
    await renderPage(ADA_NAMED);
    expect(maybe("button", "Separate…")).toBeUndefined();
    flushSync(() => root.unmount());
    root = createRoot(document.body.appendChild(document.createElement("div")));
    await renderPage(ADA_MERGED);
    expect(maybe("button", "Separate…")).toBeTruthy();
  });

  it("a contact merged in without an address is separated by its name", async () => {
    separateResult = { ...SEPARATE_RESULT, addressContacts: {}, mergedContacts: { card: "back" } };
    await renderPage({ ...ADA_NAMED, mergedNoAddress: [{ id: "card", name: "Pat" }] });
    await click(byText("button", "Separate…"));
    await click(byText('[role="dialog"] label', "Pat (no email address)"));
    await click(byText('[role="dialog"] button', "Separate"));
    expect(separates).toEqual([{ addressIds: [], mergedContactIds: ["card"] }]);
    const link = byText(".contact-separated a", "Open the contact for Pat") as HTMLAnchorElement;
    expect(link.getAttribute("href")).toContain("back");
  });

  // #834: the page says what the separate did to the contact left behind.
  async function separateTheatre(result: ContactSeparateResult): Promise<string> {
    separateResult = result;
    await renderPage(ADA_MERGED);
    await click(byText("button", "Separate…"));
    await click(byText('[role="dialog"] label', "updates@news.theatre.example.com"));
    await click(byText('[role="dialog"] button', "Separate"));
    return document.querySelector(".contact-separated")?.textContent ?? "";
  }

  it("after Separate, says the contact is back as it was and which of your edits were kept", async () => {
    const said = await separateTheatre(SEPARATE_RESULT_KEPT_NOTES);
    expect(said).toContain("This contact is back as it was before the merge. Your edits to notes were kept.");
  });

  it("after a partial Separate, says nothing changed back", async () => {
    const said = await separateTheatre(SEPARATE_RESULT_PARTIAL);
    expect(said).toContain("This contact keeps its details as they are.");
    expect(said).not.toContain("back as it was");
  });

  it("after Separate on a server that does not say, claims nothing", async () => {
    const said = await separateTheatre(SEPARATE_RESULT);
    expect(said).toContain("Split off into a separate contact:");
    expect(said).not.toContain("back as it was");
    expect(said).not.toContain("keeps its details");
  });

  it("says the counts in words, and never a date it does not have", async () => {
    await renderPage({ ...ADA_NAMED, outboundCount: 0, inboundCount: 4, firstMailAt: null });
    expect(document.querySelector(".contact-counts")?.textContent).toBe(
      "You haven’t written to them · 4 other messages from them or copying them",
    );
    expect(document.querySelector(".contact-dates")?.textContent).toBe("Last mail 22 Oct 2026");
  });

  it("asks for recent mail over every address", async () => {
    await renderPage(ADA_MERGED);
    expect(recentAsked.at(-1)?.map((a) => a.address)).toEqual([
      "ada@example.com",
      "updates@news.theatre.example.com",
    ]);
  });

  it("shows only this contact's keys, and its removed key under History", async () => {
    const mine = C1_CONTACT_KEY_ALICE.contactId;
    // DERIVED: bob's captured removed key, re-homed onto this contact.
    const removed = { ...C1_CONTACT_KEY_BOB_REMOVED, contactId: mine };
    readCorrespondents.mockResolvedValue({ keys: [C1_CONTACT_KEY_ALICE, removed, C1_CONTACT_KEY_CAROL], contacts: [] });
    // DERIVED: Ada's captured contact with the id the keys are held under.
    await renderPage({ ...ADA_NAMED, id: mine, addresses: [{ address: "alice@example.org", reachedMeAt: null }] });
    const cards = [...document.querySelectorAll(".correspondent-keys > .correspondent-key-list > .correspondent-key")];
    expect(cards).toHaveLength(1);
    expect(document.querySelector(".contact-keys h2")?.textContent).toBe("Key");
    expect(document.body.textContent).not.toContain(C1_CONTACT_KEY_CAROL.fingerprint.slice(-4));
    const history = document.querySelector(".contact-keys .key-history-toggle") as HTMLElement;
    expect(history.textContent).toContain("(1)");
  });

  it("Merge with…: keyboard selection, the block carry-over said first, then it lands on the merged contact", async () => {
    byAddress = { "updates@news.theatre.example.com": NEWS_BLOCKED };
    pages = () => ({ list: [], total: 0, position: 0 });
    await renderPage(ADA_PRE_MERGE);
    await click(byText("button", "Merge with…"));
    const input = document.querySelector('[role="dialog"] input[role="combobox"]') as HTMLInputElement;
    expect(document.activeElement).toBe(input);
    type(input, "updates@news.theatre.example.com");
    await new Promise((r) => setTimeout(r, 260));
    await settleAll();
    expect(input.getAttribute("aria-expanded")).toBe("true");
    key(input, "ArrowDown");
    key(input, "Enter");
    await settleAll();
    const preview = document.querySelector(".contact-merge-preview") as HTMLElement;
    expect(preview.textContent).toContain("Merging The Grand Theatre into Countess Ada");
    expect(document.querySelector(".contact-merge-block")?.textContent).toBe(
      "Blocked: the block on The Grand Theatre carries over, so new mail from every address goes to Trash",
    );
    window.location.hash = "#/contacts";
    await click(byText('[role="dialog"] button', "Merge The Grand Theatre in"));
    expect(merges).toEqual([{ into: ADA_PRE_MERGE.id, from: NEWS_BLOCKED.id }]);
    expect(window.location.hash).toBe(`#/contacts/${MERGE_RESULT.id}`);
  });
});
