// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// Settings, This device: the offline reading switch (ADR-059). The accessible
// name is the visible text; the line under it counts what is stored; switching
// it off clears the cache.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { makeFakeIndexedDB } from "../../../../../../packages/client-core/src/idbShim.testdata";
import type { FakeIndexedDB } from "../../../../../../packages/client-core/src/idbShim.testdata";
import { MailStore } from "@mailroom/client-core/sync";

let store: MailStore;
vi.mock("../../../state", () => ({
  useApp: () => ({ store }),
}));

import { offlineMirror } from "../../../offline";
import { OfflineBody, storedLine } from "./OfflineRow";
import { settle } from "../../../../testing/settle";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLElement;
let idb: FakeIndexedDB;
beforeEach(() => {
  window.localStorage.clear();
  store = new MailStore(null);
  idb = makeFakeIndexedDB();
  offlineMirror(store, idb.factory);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

async function flush(): Promise<void> {
  await act(async () => {
    for (let i = 0; i < 30; i++) await Promise.resolve();
    await settle();
  });
}

describe("OfflineBody", () => {
  it("is on by default, named by its visible text, with every explanation printed", async () => {
    act(() => root.render(<OfflineBody />));
    await flush();
    const box = host.querySelector("input[type=checkbox]") as HTMLInputElement;
    expect(box.checked).toBe(true);
    expect(box.closest("label")?.textContent).toBe("Keep recently read mail on this device for offline reading");
    expect(host.textContent).toContain("in this order");
    expect(host.textContent).toContain("never saved");
    expect(host.querySelector("details")).toBeNull();
    expect(host.querySelector("[data-testid=offline-stored]")?.textContent).toBe("Nothing is stored on this device yet.");
  });

  it("switching it off clears the cache and the box follows", async () => {
    const mirror = offlineMirror(store, idb.factory);
    await mirror.sessionStarted({ username: "alice@example.com" } as never, {
      async emailGet() { return { list: [], notFound: [], state: "s1" }; },
      async emailChanges() { return { oldState: "s1", newState: "s1", hasMoreChanges: false, created: [], updated: [], destroyed: [] }; },
      currentSession: null,
      accountId: "A1",
    } as never, "A1");
    mirror.noteOpened([{ id: "O1", threadId: "T1", keywords: {}, receivedAt: "2026-12-07T00:00:00Z" } as never], []);
    await flush();
    expect(idb.rowCount()).toBeGreaterThan(0);

    act(() => root.render(<OfflineBody />));
    await flush();
    const box = host.querySelector("input[type=checkbox]") as HTMLInputElement;
    await act(async () => box.click());
    await flush();
    expect(box.checked).toBe(false);
    expect(idb.rowCount()).toBe(0);
    expect(host.querySelector("[data-testid=offline-stored]")?.textContent).toBe("Nothing is stored. The setting is off.");
  });
});

describe("storedLine", () => {
  const base = { enabled: true, available: true, deskRows: 0 };
  it("says how many, split by kind, and roughly how large", () => {
    expect(storedLine({ ...base, opened: 3, fresh: 4, bytes: 3_400_000 })).toBe(
      "7 messages stored: 3 recently opened, 4 new. About 3.2 MB.",
    );
    expect(storedLine({ ...base, opened: 1, fresh: 0, bytes: 900 })).toBe(
      "1 message stored: 1 recently opened, 0 new. About 1 KB.",
    );
  });
});
