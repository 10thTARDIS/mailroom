// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// SETTINGS → ADDRESS BOOKS (#339), rendered for real against a fake server.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Account as MailAccount, AddressBook, AddressBookAccount, AddressBookPreview, AddressBookQuestion, AddressBookReport, Contact, SetError } from "@mailroom/client-core/jmap";
import { setLocale } from "../../../i18n";
import { axeViolations } from "../apikeys/axe.testdata";
import { settle } from "../../../../testing/settle";
import { AddressBooksBody, addressBookRefusal, addressBooksFacts, previewLines, useGoogleContactsReturn } from "./AddressBooksRow";
import type { AddressBooksApi, AddressBooksReading } from "./AddressBooksRow";
import { resetOAuthReturn } from "../../oauthReturn";

const ACCOUNT: AddressBookAccount = {
  id: "A1",
  name: "dav.example.com",
  serverUrl: "https://dav.example.com/",
  username: "ada",
  allowedHosts: ["books.example.net"],
  state: "ok",
  stateDetail: "",
  checkedAt: "2026-12-25T10:00:00Z",
};
const book = (over: Partial<AddressBook>): AddressBook => ({
  id: "B1",
  addressBookAccountId: "A1",
  name: "Friends",
  url: "https://dav.example.com/ada/friends/",
  syncEnabled: false,
  isReadOnly: false,
  state: "idle",
  stateDetail: "",
  missingCards: 0,
  lastSyncedAt: null,
  ...over,
});
const BOOKS = [book({}), book({ id: "B2", name: "", isReadOnly: true, syncEnabled: true })];
const loaded = (accounts = [ACCOUNT], books = BOOKS): AddressBooksReading => ({ kind: "loaded", accounts, books });
const hostError = (host: string): SetError => ({ type: "validationFailed", reason: "host", host });

let host: HTMLDivElement;
let root: Root;
const reload = vi.fn();
const notify = vi.fn();
const api = {
  hasAddressBooks: vi.fn(() => true),
  addressBooks: vi.fn(async () => null),
  hasGoogleContacts: vi.fn(() => true),
  connectGoogleContacts: vi.fn(async (): Promise<SetError | null> => null),
  accountOAuthStart: vi.fn(async () => ({ authorizationUrl: "", expiresAt: "" })),
  connectAddressBooks: vi.fn(async (): Promise<SetError | null> => null),
  updateAddressBookAccount: vi.fn(async (): Promise<SetError | null> => null),
  disconnectAddressBooks: vi.fn(async (): Promise<SetError | null> => null),
  setAddressBookSync: vi.fn(async (): Promise<SetError | null> => null),
  removeMissingCards: vi.fn(async (): Promise<SetError | null> => null),
  previewAddressBook: vi.fn(async (): Promise<AddressBookPreview | null> => null),
  addressBookQuestions: vi.fn(async (): Promise<{ questions: AddressBookQuestion[]; total: number } | null> => null),
  answerAddressBookQuestion: vi.fn(async (): Promise<string | null> => null),
  lostEdits: vi.fn(async (): Promise<null> => null),
  applyLostEdit: vi.fn(async (): Promise<string | null> => null),
  dismissLostEdit: vi.fn(async (): Promise<string | null> => null),
  deletedCards: vi.fn(async (): Promise<null> => null),
  putBackCard: vi.fn(async (): Promise<string | null> => null),
} satisfies AddressBooksApi;

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  vi.clearAllMocks();
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
  setLocale("en");
});

function render(reading: AddressBooksReading, mailAccounts: MailAccount[] = []): void {
  flushSync(() =>
    root.render(
      <section aria-label="Settings">
        <h3>Address books</h3>
        <AddressBooksBody reading={reading} reload={reload} api={api} notify={notify} mailAccounts={mailAccounts} />
      </section>,
    ),
  );
}
const text = (): string => host.textContent ?? "";
const button = (label: string): HTMLButtonElement => {
  const b = [...host.querySelectorAll("button")].find((x) => x.textContent === label);
  if (!b) throw new Error(`no button ${label} in: ${text()}`);
  return b;
};
const click = async (label: string): Promise<void> => {
  flushSync(() => button(label).click());
  await settle();
};
const field = (label: string): HTMLInputElement => {
  const l = [...host.querySelectorAll("label")].find((x) => x.textContent?.startsWith(label));
  const i = l?.querySelector("input");
  if (!i) throw new Error(`no field ${label}`);
  return i;
};
const type = (label: string, value: string): void => {
  const i = field(label);
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(i, value);
  flushSync(() => i.dispatchEvent(new Event("input", { bubbles: true })));
};
const connect = async (): Promise<void> => {
  type("Server address", " dav.example.com ");
  type("User name", "ada");
  type("Password", "s3cret");
  await click("Connect");
};

describe("what the section says before it can list anything", () => {
  it("distinguishes a server without it, asking, and a failed read", () => {
    expect(addressBooksFacts({ kind: "unavailable" })[0]?.text).toBe("not available on this server");
    expect(addressBooksFacts({ kind: "asking" })).toEqual([]);
    expect(addressBooksFacts({ kind: "unread" })).toEqual([]);
    expect(addressBooksFacts(loaded([], []))[0]?.text).toBe("none connected");
    expect(addressBooksFacts(loaded())[0]?.text).toBe("1 address book syncing");
    render({ kind: "unread" });
    expect(text()).toContain("couldn't read your address books");
    expect(host.querySelector("form")).toBeNull();
  });
});

describe("connecting", () => {
  it("sends what was typed once, clears the form and reads the list again", async () => {
    render(loaded([], []));
    await connect();
    expect(api.connectAddressBooks.mock.calls).toEqual([
      [{ serverUrl: "dav.example.com", username: "ada", password: "s3cret", allowedHosts: [] }],
    ]);
    expect(field("Password").value).toBe("");
    expect(reload).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledWith({ kind: "info", message: "Connected. Choose which address books to sync." });
  });

  it("asks before signing in to another host, and once for each", async () => {
    api.connectAddressBooks.mockResolvedValueOnce(hostError("one.example.net")).mockResolvedValueOnce(hostError("two.example.net"));
    render(loaded([], []));
    await connect();
    expect(host.querySelector('[role="dialog"]')?.getAttribute("aria-label")).toBe("Sign in to one.example.net?");
    expect(text()).toContain("dav.example.com sends you to another host, one.example.net");
    expect(api.connectAddressBooks).toHaveBeenCalledTimes(1);
    expect(reload).not.toHaveBeenCalled();
    await click("Sign in there");
    expect(host.querySelector('[role="dialog"]')?.getAttribute("aria-label")).toBe("Sign in to two.example.net?");
    await click("Sign in there");
    expect(api.connectAddressBooks.mock.calls.map((c) => (c as unknown as [{ allowedHosts: string[] }])[0].allowedHosts)).toEqual([
      [],
      ["one.example.net"],
      ["one.example.net", "two.example.net"],
    ]);
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it("goes nowhere when the reader says no, and keeps what they typed", async () => {
    api.connectAddressBooks.mockResolvedValueOnce(hostError("one.example.net"));
    render(loaded([], []));
    await connect();
    await click("Cancel");
    expect(host.querySelector('[role="dialog"]')).toBeNull();
    expect(api.connectAddressBooks).toHaveBeenCalledTimes(1);
    expect(field("Password").value).toBe("s3cret");
  });

  it("says why it failed, in words of ours", async () => {
    api.connectAddressBooks.mockResolvedValueOnce({ type: "validationFailed", reason: "password", description: "SERVER ENGLISH" });
    render(loaded([], []));
    await connect();
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("app password");
    expect(text()).not.toContain("SERVER ENGLISH");
    expect(field("Password").value).toBe("s3cret");
    expect(reload).not.toHaveBeenCalled();
  });

  it("has a sentence of its own for every reason the server gives", () => {
    const other = addressBookRefusal({ type: "serverFail" });
    const all = [
      ...["password", "notFound", "privateAddress", "authMethod", "insecure", "unreachable"].map((reason) =>
        addressBookRefusal({ type: "validationFailed", reason }),
      ),
      addressBookRefusal({ type: "alreadyExists" }),
      addressBookRefusal({ type: "overQuota" }),
      addressBookRefusal({ type: "invalidProperties", properties: ["serverUrl"] }),
      addressBookRefusal({ type: "invalidProperties", properties: ["username"] }),
    ];
    expect(new Set([...all, other]).size).toBe(all.length + 1);
  });
});

describe("a connected server", () => {
  it("lists its address books and turns one off without a question", async () => {
    render(loaded());
    expect(text()).toContain("Signed in to dav.example.com as ada");
    const boxes = [...host.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')];
    expect(boxes.map((b) => [b.closest("label")?.textContent, b.checked])).toEqual([
      ["Sync Friends", false],
      ["Sync Unnamed address book", true],
    ]);
    expect(text().match(/Read-only/g)).toHaveLength(1);
    flushSync(() => boxes[1]!.click());
    await settle();
    expect(api.setAddressBookSync.mock.calls).toEqual([["B2", false]]);
    expect(api.previewAddressBook).not.toHaveBeenCalled();
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it("changes the password with the hosts already agreed to", async () => {
    render(loaded());
    await click("Change password");
    const form = host.querySelector(".address-book-account form")!;
    const input = form.querySelector("input")!;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "n3w");
    flushSync(() => input.dispatchEvent(new Event("input", { bubbles: true })));
    await click("Save password");
    expect(api.updateAddressBookAccount.mock.calls).toEqual([["A1", { password: "n3w", allowedHosts: ["books.example.net"] }]]);
    expect(host.querySelector(".address-book-account form")).toBeNull();
  });

  it("agrees to a new host without the password, only when the account waits for it", async () => {
    render(loaded());
    expect(text()).not.toContain("Sign in there");
    render(loaded([{ ...ACCOUNT, state: "needsHost", stateDetail: "new.example.net" }]));
    expect(text()).toContain("The server now sends you to new.example.net");
    await click("Sign in there");
    expect(api.updateAddressBookAccount.mock.calls).toEqual([["A1", { allowedHosts: ["books.example.net", "new.example.net"] }]]);
  });

  it("disconnects only after the question", async () => {
    render(loaded());
    await click("Disconnect…");
    expect(api.disconnectAddressBooks).not.toHaveBeenCalled();
    expect(text()).toContain("Nothing is deleted on the server");
    await click("Disconnect");
    expect(api.disconnectAddressBooks.mock.calls).toEqual([["A1", false]]);
    expect(notify).toHaveBeenCalledWith({ kind: "info", message: "Disconnected dav.example.com." });
  });

  it("removes what was imported only when asked, and asks afresh each time", async () => {
    render(loaded());
    const box = (): HTMLInputElement => host.querySelector<HTMLInputElement>('[role="dialog"] input[type="checkbox"]')!;
    await click("Disconnect…");
    flushSync(() => box().click());
    await click("Cancel");
    await click("Disconnect…");
    expect(box().checked).toBe(false);
    flushSync(() => box().click());
    await click("Disconnect");
    expect(api.disconnectAddressBooks.mock.calls).toEqual([["A1", true]]);
  });

  it("has no accessibility violations, with the question open or not", async () => {
    render(loaded([{ ...ACCOUNT, state: "needsPassword" }]));
    expect(await axeViolations(host)).toEqual([]);
    await click("Disconnect…");
    expect(await axeViolations(host)).toEqual([]);
  });
});

const REPORT: AddressBookReport = {
  cards: 0, newContacts: 0, newWithoutAddress: 0, linked: 0, askSeveral: 0, askSecond: 0, groups: 0, unreadable: 0,
  alreadyHere: 0, notFetched: 0, saved: 0, keepsName: 0, readOnly: 0, ownAddresses: 0, badAddresses: 0, leftOut: 0,
};
const RUNNING: AddressBookPreview = { status: "running", reason: null, report: null };
const done = (report: Partial<AddressBookReport>): AddressBookPreview => ({ status: "done", reason: null, report: { ...REPORT, ...report } });
const failed = (reason: string): AddressBookPreview => ({ status: "failed", reason, report: null });
const checkFriends = async (): Promise<void> => {
  flushSync(() => host.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
  await settle();
};

describe("turning an address book on", () => {
  it("shows what would happen first, and only Import turns it on", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    try {
      api.previewAddressBook.mockResolvedValueOnce(RUNNING).mockResolvedValueOnce(done({ cards: 3, newContacts: 2, newWithoutAddress: 1, linked: 1 }));
      render(loaded());
      const flush = async (): Promise<void> => {
        for (let i = 0; i < 5; i++) await Promise.resolve();
        flushSync(() => undefined);
      };
      flushSync(() => host.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click());
      await flush();
      expect(text()).toContain("Reading Friends to see what would be imported");
      expect(button("Import").disabled).toBe(true);
      await vi.advanceTimersByTimeAsync(3000);
      await flush();
      expect([...host.querySelectorAll(".address-book-preview li")].map((l) => l.textContent)).toEqual([
        "3 new contacts",
        "1 card joins a contact you already have, matched by email address",
      ]);
      // An answer ends the asking, while it is still on screen.
      await vi.advanceTimersByTimeAsync(60000);
      expect(api.previewAddressBook.mock.calls).toEqual([["B1", false], ["B1", false]]);
      expect(api.setAddressBookSync).not.toHaveBeenCalled();
      flushSync(() => button("Import").click());
      await flush();
      expect(api.setAddressBookSync.mock.calls).toEqual([["B1", true]]);
      expect(notify).toHaveBeenCalledWith({ kind: "info", message: expect.stringContaining("Importing Friends") });
      await vi.advanceTimersByTimeAsync(60000);
      expect(api.previewAddressBook).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("stops asking and changes nothing on Cancel", async () => {
    api.previewAddressBook.mockResolvedValue(done({ cards: 1, newContacts: 1 }));
    render(loaded());
    await checkFriends();
    await click("Cancel");
    expect(host.querySelector(".address-book-preview")).toBeNull();
    expect(host.querySelector<HTMLInputElement>('input[type="checkbox"]')!.checked).toBe(false);
    expect(api.setAddressBookSync).not.toHaveBeenCalled();
  });

  it("says why it failed, offers no Import, and looks again when asked", async () => {
    api.previewAddressBook.mockResolvedValueOnce(failed("tooManyCards")).mockResolvedValueOnce(null).mockResolvedValueOnce(done({}));
    render(loaded());
    await checkFriends();
    expect(text()).toContain("more than 10,000 cards");
    expect(() => button("Import")).toThrow();
    await click("Try again");
    expect(text()).toContain("couldn't reach that server");
    await click("Try again");
    expect(text()).toContain("This address book is empty");
    expect(button("Import").disabled).toBe(false);
    expect(api.previewAddressBook.mock.calls).toEqual([["B1", false], ["B1", true], ["B1", true]]);
  });

  it("has a line for every card that is not simply imported", () => {
    const one = previewLines({ ...REPORT, newContacts: 1, linked: 1, askSeveral: 1, groups: 1, unreadable: 1, alreadyHere: 1, keepsName: 1 });
    expect(one).toHaveLength(7);
    expect(previewLines({ ...REPORT, askSeveral: 1, askSecond: 2 })[0]).toMatch(/^3 cards wait for your answer/);
    expect(previewLines({ ...REPORT, unreadable: 1, notFetched: 1 })[0]).toMatch(/^2 cards can't be read/);
  });
});

describe("an address book that is not syncing as it should", () => {
  const paused = book({ syncEnabled: true, state: "paused", stateDetail: "12 of 40", missingCards: 12 });

  it("asks before anything is removed, and answers for the number shown", async () => {
    render(loaded([ACCOUNT], [paused]));
    expect(text()).toContain("Paused: 12 cards disappeared from the server at once.");
    expect(text()).toContain("The contacts and your notes stay");
    await click("Check again");
    await click("Remove their details");
    expect(api.removeMissingCards.mock.calls).toEqual([["B1", 0], ["B1", 12]]);
  });

  it("says why, and nothing about one that is off", () => {
    const off = { stateDetail: "the address book has more than 10,000 cards", state: "error" };
    render(loaded([ACCOUNT], [book({ ...off, syncEnabled: true })]));
    expect(text()).toContain("Not syncing: the address book has more than 10,000 cards");
    render(loaded([ACCOUNT], [book(off), { ...paused, id: "B3", syncEnabled: false }]));
    expect(text()).not.toContain("Not syncing");
    expect(text()).not.toContain("Paused");
  });

  it("has no accessibility violations", async () => {
    api.previewAddressBook.mockResolvedValue(done({ cards: 1, newContacts: 1 }));
    render(loaded([ACCOUNT], [book({}), { ...paused, id: "B3" }]));
    await checkFriends();
    expect(host.querySelectorAll(".address-book-preview")).toHaveLength(2);
    expect(await axeViolations(host)).toEqual([]);
  });
});

describe("cards that could belong to more than one person", () => {
  const contact = (id: string, name: string, ...addresses: string[]): Contact => ({
    id,
    displayName: "",
    name,
    addresses: addresses.map((address) => ({ id: address, address, reachedMeAt: null })),
  });
  const ada = contact("C1", "Ada", "ada@example.com");
  const bea = contact("C2", "", "bea@example.com");
  const question = (over: Partial<AddressBookQuestion>): AddressBookQuestion => ({
    cardId: "K1",
    name: "Both",
    addresses: ["ada@example.com", "bea@example.com"],
    contacts: [ada, bea],
    hasOtherCard: false,
    ...over,
  });
  const show = async (questions: AddressBookQuestion[], total = questions.length): Promise<void> => {
    api.addressBookQuestions.mockResolvedValue({ questions, total });
    render(loaded());
    await settle();
  };
  afterEach(() => api.addressBookQuestions.mockResolvedValue(null));

  it("are listed for a syncing address book only, without being asked for", async () => {
    await show([question({})]);
    expect(api.addressBookQuestions.mock.calls).toEqual([["B2", 10]]);
    expect(text()).toContain("1 card needs your answer");
    expect(text()).toContain("Ada has ada@example.com");
    expect(text()).not.toContain("bea@example.com has");
    expect(text()).toContain("It's bea@example.com");
    expect(text()).not.toContain("already has another card");
    expect(await axeViolations(host)).toEqual([]);
  });

  it("send each answer, say what it did, and look again", async () => {
    await show([question({})]);
    for (const [label, ids, said] of [
      ["It's Ada", ["C1"], "The card now belongs to Ada."],
      ["They are all one person", ["C1", "C2"], "Merged into Ada."],
      ["Someone else", [], "Added as a new contact."],
    ] as const) {
      vi.clearAllMocks();
      await click(label);
      expect(api.answerAddressBookQuestion.mock.calls).toEqual([["K1", ids]]);
      expect(notify.mock.calls[0]?.[0]).toMatchObject({ kind: "info", message: expect.stringContaining(said) });
      expect(api.addressBookQuestions).toHaveBeenCalledTimes(1);
      expect(document.activeElement?.textContent).toBe("1 card needs your answer");
    }
  });

  it("go away with the last answer", async () => {
    await show([question({})]);
    api.addressBookQuestions.mockResolvedValue({ questions: [], total: 0 });
    await click("Someone else");
    expect(text()).not.toContain("your answer");
  });

  it("don't offer to merge one contact, and say that it has another card", async () => {
    await show([question({ name: "", contacts: [ada], hasOtherCard: true })]);
    expect(text()).toContain("Card without a name");
    expect(text()).toContain("Ada already has another card in this address book.");
    expect(text()).not.toContain("They are all one person");
  });

  it("show the choices again when they were out of date, and say other failures", async () => {
    await show([question({})]);
    for (const [type, said] of [
      ["stateMismatch", "Your contacts have changed since"],
      ["notFound", "Your contacts have changed since"],
      ["notesTooLong", "Their notes are too long"],
      ["serverFail", "That didn't work"],
    ] as const) {
      vi.clearAllMocks();
      api.answerAddressBookQuestion.mockResolvedValueOnce(type);
      await click("It's Ada");
      expect(notify.mock.calls).toEqual([[{ kind: "error", message: expect.stringContaining(said) }]]);
      expect(api.addressBookQuestions).toHaveBeenCalledTimes(1);
    }
  });

  it("are shown ten at a time, up to what the server gives at once", async () => {
    await show([question({})], 70);
    expect(text()).toContain("70 cards need your answer");
    for (const n of [20, 30, 40, 50]) {
      await click("Show more cards");
      expect(api.addressBookQuestions).toHaveBeenLastCalledWith("B2", n);
    }
    expect(text()).not.toContain("Show more cards");
  });
});

describe("Google contacts", () => {
  const gmail = (over: Partial<MailAccount> = {}): MailAccount =>
    ({ id: "M1", name: "Mail", authKind: "oauth2", authProvider: "google", authState: "active", authAddress: "ada@example.com", ...over }) as MailAccount;
  const GOOGLE: AddressBookAccount = { ...ACCOUNT, id: "G1", name: "ada@example.com", username: "ada@example.com", serverUrl: "https://www.googleapis.com/.well-known/carddav", allowedHosts: [], mailAccountId: "M1" };
  const add = "Add the contacts of ada@example.com";
  const no = (reason: string): SetError => ({ type: "validationFailed", reason });
  const leaving = vi.fn();

  beforeEach(() => {
    vi.stubGlobal("location", { ...window.location, assign: leaving });
    leaving.mockClear();
    api.hasGoogleContacts.mockReturnValue(true);
    api.connectGoogleContacts.mockReset().mockResolvedValue(null);
    api.accountOAuthStart.mockReset().mockResolvedValue({ authorizationUrl: "https://accounts.example/x", expiresAt: "" });
  });
  afterEach(() => vi.unstubAllGlobals());

  it("offers the working Google accounts that are not here yet, and only where it is on", () => {
    const others = [gmail({ id: "M2", authProvider: "microsoft" }), gmail({ id: "M3", authState: "needs_reauth" }), gmail({ id: "M4", authProvider: null })];
    render(loaded([], []), others);
    expect(text()).not.toContain("Google contacts");
    render(loaded([], []), [gmail(), ...others]);
    expect([...host.querySelectorAll("button")].filter((b) => b.textContent?.startsWith("Add the contacts of"))).toHaveLength(1);
    render(loaded([GOOGLE], []), [gmail()]);
    expect(text()).not.toContain(add);
    api.hasGoogleContacts.mockReturnValue(false);
    render(loaded([], []), [gmail()]);
    expect(text()).not.toContain(add);
  });

  it("adds them without leaving when Google already allows it", async () => {
    render(loaded([], []), [gmail()]);
    await click(add);
    expect(api.connectGoogleContacts).toHaveBeenCalledWith("M1");
    expect(api.accountOAuthStart).not.toHaveBeenCalled();
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it("says what Google will ask before going there", async () => {
    api.connectGoogleContacts.mockResolvedValue(no("permission"));
    render(loaded([], []), [gmail()]);
    await click(add);
    expect(host.querySelector('[role="dialog"]')?.textContent).toContain("Mailroom only reads them");
    expect(api.accountOAuthStart).not.toHaveBeenCalled();
    expect(await axeViolations(host)).toEqual([]);
    await click("Continue to Google");
    expect(api.accountOAuthStart).toHaveBeenCalledWith("google", "M1", true);
    expect(leaving).toHaveBeenCalledWith("https://accounts.example/x");
  });

  it("stays and says so when Google can't be reached or the sign-in can't start", async () => {
    api.connectGoogleContacts.mockResolvedValueOnce(no("unreachable")).mockResolvedValueOnce(no("permission"));
    api.accountOAuthStart.mockRejectedValue(new Error("off"));
    render(loaded([], []), [gmail()]);
    await click(add);
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("couldn't reach");
    expect(host.querySelector('[role="dialog"]')).toBeNull();
    await click(add);
    await click("Continue to Google");
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("Couldn't start signing in with Google");
    expect(leaving).not.toHaveBeenCalled();
  });

  it("has a sign-in in place of a password", async () => {
    render(loaded([GOOGLE], []), [gmail()]);
    expect(text()).toContain("Google contacts of ada@example.com. Mailroom only reads them.");
    expect(text()).not.toContain("Change password");
    expect(text()).not.toContain("Sign in again");
    render(loaded([{ ...GOOGLE, state: "needsPassword" }], []), [gmail()]);
    expect(text()).toContain("Google no longer accepts the sign-in");
    await click("Sign in again");
    expect(api.accountOAuthStart).toHaveBeenCalledWith("google", "M1", true);
    render(loaded([{ ...GOOGLE, state: "needsPassword", mailAccountId: null }], []), []);
    expect(text()).toContain("The mail account ada@example.com is no longer in Mailroom");
    expect(text()).not.toContain("Sign in again");
  });

  it("finishes once after Google, however often Settings is opened", async () => {
    const M = "01JEXAMP1EACC0VNT000000000";
    const Back = ({ ready }: { ready: boolean }): null => {
      useGoogleContactsReturn(api, ready, reload, notify);
      return null;
    };
    const land = async (search: string): Promise<void> => {
      resetOAuthReturn();
      vi.stubGlobal("location", { ...window.location, pathname: "/", hash: "#/settings", search });
      for (const ready of [false, true, false, true]) {
        flushSync(() => root.render(<Back key={String(ready)} ready={ready} />));
        await settle();
      }
    };
    await land(`?oauth=reconnected&provider=google&account=${M}`);
    await land("?oauth=contacts_allowed&provider=google");
    expect(api.connectGoogleContacts).not.toHaveBeenCalled();
    await land(`?oauth=contacts_allowed&provider=google&account=${M}`);
    expect(api.connectGoogleContacts.mock.calls).toEqual([[M]]);
    expect(notify).toHaveBeenLastCalledWith({ kind: "info", message: "Added. Choose which address books to sync." });
    // Allowed, and Google still says no: words, and not the same question again.
    api.connectGoogleContacts.mockResolvedValue(no("permission"));
    await land(`?oauth=contacts_allowed&provider=google&account=${M}`);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ kind: "error" });
    expect(notify.mock.lastCall?.[0].message).toContain("the person who runs this server");
    resetOAuthReturn();
  });
});
