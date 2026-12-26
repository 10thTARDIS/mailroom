// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// SIGN-OUT EMPTIES THE OFFLINE CACHE, AND DOES IT FIRST (ADR-059).
//
// The order is the claim: the browser leaves for the logout route only after the
// cache is empty. A test that only checked "empty afterwards" would pass if the
// clear ran after the redirect had already torn the page down.

import { describe, expect, it } from "vitest";

import { logoutWith } from "./auth";
import { offlineMirror } from "./offline";
import { OFFLINE_USER_KEY, OFFLINE_WIPE_KEY } from "@mailroom/client-core/host";
import { makeFakeIndexedDB } from "../../../packages/client-core/src/idbShim.testdata";
import type { Email } from "@mailroom/client-core/jmap";
import { MailStore } from "@mailroom/client-core/sync";
import { settle } from "../testing/settle";

const SESSION = {
  capabilities: {},
  accounts: {},
  primaryAccounts: {},
  username: "alice@example.com",
  apiUrl: "/jmap",
  downloadUrl: "",
  uploadUrl: "",
  eventSourceUrl: "",
  state: "s0",
} as never;

const client = {
  async emailGet() {
    return { list: [], notFound: [], state: "s1" };
  },
  async emailChanges() {
    return { oldState: "s1", newState: "s1", hasMoreChanges: false, created: [], updated: [], destroyed: [] };
  },
  currentSession: SESSION,
  accountId: "A1",
} as never;

describe("sign-out", () => {
  it("clears the cache before the browser leaves", async () => {
    const idb = makeFakeIndexedDB();
    const store = new MailStore(null);
    const mirror = offlineMirror(store, idb.factory);
    await mirror.sessionStarted(SESSION, client, "A1");
    mirror.noteOpened(
      [{ id: "O1", threadId: "T1", keywords: {}, receivedAt: "2026-12-07T00:00:00Z", bodyValues: { "1": { value: "x" } } } as unknown as Email],
      [],
    );
    for (let i = 0; i < 50; i++) await Promise.resolve();
    await settle();
    // NEGATIVE CONTROL: there is something to clear.
    expect(idb.rowCount()).toBeGreaterThan(0);

    const seen: { url: string; rows: number }[] = [];
    await logoutWith((url) => seen.push({ url, rows: idb.rowCount() }));

    expect(seen).toEqual([{ url: "/auth/logout", rows: 0 }]);
  });
});

describe("sign-out and notifications (#366)", () => {
  const install = (getNotifications: () => Promise<unknown[]>) =>
    Object.defineProperty(navigator, "serviceWorker", {
      configurable: true,
      value: { getRegistration: async () => ({ getNotifications }) },
    });

  it("closes what is on the screen before the browser leaves", async () => {
    const order: string[] = [];
    install(async () => [{ close: () => order.push("closed") }]);
    await logoutWith(() => order.push("left"));
    expect(order).toEqual(["closed", "left"]);
  });

  it("leaves all the same when the browser never answers", async () => {
    install(() => new Promise(() => undefined));
    const seen: string[] = [];
    await logoutWith((url) => seen.push(url), 20);
    expect(seen).toEqual(["/auth/logout"]);
    Reflect.deleteProperty(navigator, "serviceWorker");
  });
});

describe("sign-out when the database is slow or hung", () => {
  it("sets the marker, deletes the database, and still navigates", async () => {
    window.localStorage.clear();
    const idb = makeFakeIndexedDB();
    const store = new MailStore(null);
    const mirror = offlineMirror(store, idb.factory);
    await mirror.sessionStarted(SESSION, client, "A1");
    mirror.noteOpened(
      [{ id: "O2", threadId: "T2", keywords: {}, receivedAt: "2026-12-07T00:00:00Z", bodyValues: { "1": { value: "hang-secret" } } } as unknown as Email],
      [],
    );
    for (let i = 0; i < 50; i++) await Promise.resolve();
    await settle();
    expect(idb.dump()).toContain("hang-secret");

    idb.hangClears(true); // the clear will never finish
    const seen: { url: string; user: string | null; gone: boolean }[] = [];
    await logoutWith(
      (url) => seen.push({ url, user: window.localStorage.getItem(OFFLINE_USER_KEY), gone: !idb.dump().includes("hang-secret") }),
      50,
    );
    expect(idb.deleteCalls()).toBe(1);
    expect(seen).toEqual([{ url: "/auth/logout", user: null, gone: true }]);
    // The delete succeeded, so nothing is left pending.
    expect(window.localStorage.getItem(OFFLINE_WIPE_KEY)).toBeNull();
  });

  it("if even the delete is blocked, the marker stays for the next start", async () => {
    window.localStorage.clear();
    const idb = makeFakeIndexedDB();
    const store = new MailStore(null);
    const mirror = offlineMirror(store, idb.factory);
    await mirror.sessionStarted(SESSION, client, "A1");
    mirror.noteOpened([{ id: "O3", threadId: "T3", keywords: {}, receivedAt: "2026-12-07T00:00:00Z" } as unknown as Email], []);
    for (let i = 0; i < 50; i++) await Promise.resolve();
    await settle();
    idb.hangClears(true);
    idb.blockDeletes(true);
    await logoutWith(() => undefined, 50);
    expect(window.localStorage.getItem(OFFLINE_WIPE_KEY)).toBe("1");
    expect(window.localStorage.getItem(OFFLINE_USER_KEY)).toBeNull();
  });
});
