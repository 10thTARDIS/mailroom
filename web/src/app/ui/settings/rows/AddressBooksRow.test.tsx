// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// SETTINGS → ADDRESS BOOKS (#339), rendered for real against a fake server.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { AddressBook, AddressBookAccount, SetError } from "@mailroom/client-core/jmap";
import { setLocale } from "../../../i18n";
import { axeViolations } from "../apikeys/axe.testdata";
import { settle } from "../../../../testing/settle";
import { AddressBooksBody, addressBookRefusal, addressBooksFacts } from "./AddressBooksRow";
import type { AddressBooksApi, AddressBooksReading } from "./AddressBooksRow";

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
  connectAddressBooks: vi.fn(async (): Promise<SetError | null> => null),
  updateAddressBookAccount: vi.fn(async (): Promise<SetError | null> => null),
  disconnectAddressBooks: vi.fn(async (): Promise<SetError | null> => null),
  setAddressBookSync: vi.fn(async (): Promise<SetError | null> => null),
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

function render(reading: AddressBooksReading): void {
  flushSync(() =>
    root.render(
      <section aria-label="Settings">
        <h3>Address books</h3>
        <AddressBooksBody reading={reading} reload={reload} api={api} notify={notify} />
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
  it("lists its address books and turns one on", async () => {
    render(loaded());
    expect(text()).toContain("Signed in to dav.example.com as ada");
    const boxes = [...host.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')];
    expect(boxes.map((b) => [b.closest("label")?.textContent, b.checked])).toEqual([
      ["Sync Friends", false],
      ["Sync Unnamed address book", true],
    ]);
    expect(text().match(/Read-only/g)).toHaveLength(1);
    flushSync(() => boxes[0]!.click());
    await settle();
    expect(api.setAddressBookSync.mock.calls).toEqual([["B1", true]]);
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
    expect(api.disconnectAddressBooks.mock.calls).toEqual([["A1"]]);
    expect(notify).toHaveBeenCalledWith({ kind: "info", message: "Disconnected dav.example.com." });
  });

  it("has no accessibility violations, with the question open or not", async () => {
    render(loaded([{ ...ACCOUNT, state: "needsPassword" }]));
    expect(await axeViolations(host)).toEqual([]);
    await click("Disconnect…");
    expect(await axeViolations(host)).toEqual([]);
  });
});
