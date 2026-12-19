// SPDX-License-Identifier: AGPL-3.0-only

// "Mark as read when archiving" (#393) for the per-message Archive verb and its
// Undo. The claims, each with a control that can fail:
//
//   * with the preference on (the default) the unread messages get
//     `keywords/$seen: true` in the SAME queued patch as the move;
//   * with it off, the patch is the bare move;
//   * Undo gives each message back the read state it had: a previously read one
//     stays read (the negative control: marking it unread is the bug), and a
//     previously unread one comes back unread;
//   * the setting arrives through DeskPreferences, so another session that syncs
//     it behaves differently.

import { describe, expect, it } from "vitest";

import { MailActions } from "./actions";
import type { Call, CallResult, JmapClient } from "./jmap/client";
import type { DeskPreferences, Email, Mailbox } from "./jmap/types";
import { StorageActionQueue } from "./queue";
import { MemoryStorage } from "./storage";
import { MailStore } from "./store";
import type { SyncEngine } from "./sync";

const ACCOUNT = "U1";
const SEEN = "keywords/$seen";

function mailbox(id: string, role: Mailbox["role"]): Mailbox {
  return {
    id,
    accountId: ACCOUNT,
    name: role ?? id,
    parentId: null,
    role,
    sortOrder: 1,
    totalEmails: 0,
    unreadEmails: 0,
    totalThreads: 0,
    unreadThreads: 0,
    isSubscribed: true,
  };
}

function email(id: string, read: boolean): Email {
  return {
    id,
    blobId: "b" + id,
    threadId: "t" + id,
    mailboxIds: { "MB-I": true },
    keywords: read ? { $seen: true } : {},
    size: 1,
    receivedAt: "2026-10-01T00:00:00Z",
    subject: id,
    preview: "",
    hasAttachment: false,
  } as unknown as Email;
}

function prefs(over: Partial<DeskPreferences> = {}): DeskPreferences {
  return {
    id: ACCOUNT,
    lineThreshold: 0.5,
    drawerDefaultDays: 30,
    trayNagDays: 7,
    setupCompletedAt: "2026-01-01T00:00:00Z",
    drawerSweepEnabled: false,
    ...over,
  };
}

function harness() {
  const store = new MailStore(null);
  store.setSession({} as never, ACCOUNT);
  store.setConn("online");
  store.putMailboxes([mailbox("MB-I", "inbox"), mailbox("MB-A", "archive")]);
  store.putEmails([
    email("read1", true),
    email("unread1", false),
    email("unread2", false),
  ]);
  const client = {
    request: async (calls: Call[]): Promise<CallResult[]> =>
      calls.map(
        (c) =>
          ({
            id: c.id,
            name: c.name,
            value: { updated: {}, notUpdated: {} },
            error: null,
          }) as CallResult,
      ),
  } as unknown as JmapClient;
  const sync = {
    poll: async () => {},
    refreshDesk: async () => {},
  } as unknown as SyncEngine;
  const queue = new StorageActionQueue(new MemoryStorage());
  const actions = new MailActions(client, store, queue, sync, {
    onError: () => {},
  });
  // Hold the drain: inspect exactly what was queued.
  actions.drain = async () => {};
  return { store, actions, queue };
}

async function payloads(
  h: ReturnType<typeof harness>,
): Promise<Record<string, unknown>> {
  const out: Record<string, unknown> = {};
  for (const a of await h.queue.list()) out[a.targetId as string] = a.payload;
  return out;
}

describe("Archive marks read (#393)", () => {
  it("by default: unread messages get $seen in the same patch, read ones get the bare move", async () => {
    const h = harness();
    const res = await h.actions.archiveTracked(["read1", "unread1", "unread2"]);
    expect(res).toEqual({ ok: true, markedRead: ["unread1", "unread2"] });
    expect(await payloads(h)).toEqual({
      read1: { "mailboxIds/MB-A": true },
      unread1: { "mailboxIds/MB-A": true, [SEEN]: true },
      unread2: { "mailboxIds/MB-A": true, [SEEN]: true },
    });
    // And it shows at once, before any round trip.
    expect(h.store.getState().overlay["unread1"]?.keywords["$seen"]).toBe(true);
  });

  it("archive() takes the same path", async () => {
    const h = harness();
    expect(await h.actions.archive(["unread1"])).toBe(true);
    expect((await payloads(h))["unread1"]).toEqual({
      "mailboxIds/MB-A": true,
      [SEEN]: true,
    });
  });

  it("with the setting off, archiving leaves unread mail unread", async () => {
    const h = harness();
    h.store.setDeskPreferences(prefs({ archiveMarksRead: false }));
    const res = await h.actions.archiveTracked(["unread1"]);
    expect(res.markedRead).toEqual([]);
    expect((await payloads(h))["unread1"]).toEqual({ "mailboxIds/MB-A": true });
    expect(
      h.store.getState().overlay["unread1"]?.keywords["$seen"],
    ).toBeUndefined();
  });

  it("the setting synced from another session changes the behaviour (off, then on again)", async () => {
    const h = harness();
    h.store.setDeskPreferences(prefs({ archiveMarksRead: false }));
    expect((await h.actions.archiveTracked(["unread1"])).markedRead).toEqual(
      [],
    );
    h.store.setDeskPreferences(prefs({ archiveMarksRead: true }));
    expect((await h.actions.archiveTracked(["unread2"])).markedRead).toEqual([
      "unread2",
    ]);
  });

  it("a server that does not send the property behaves as the default (on)", async () => {
    const h = harness();
    h.store.setDeskPreferences(prefs());
    expect((await h.actions.archiveTracked(["unread1"])).markedRead).toEqual([
      "unread1",
    ]);
  });

  it("a message the client has no record of is left alone rather than guessed at", async () => {
    const h = harness();
    const res = await h.actions.archiveTracked(["ghost"]);
    expect(res.markedRead).toEqual([]);
    expect((await payloads(h))["ghost"]).toEqual({ "mailboxIds/MB-A": true });
  });
});

describe("Undo of an archive restores each message's read state (#393)", () => {
  it("a mixed selection: the unread come back unread, the read one stays read", async () => {
    const h = harness();
    const ids = ["read1", "unread1", "unread2"];
    const { markedRead } = await h.actions.archiveTracked(ids);
    await h.queue.clear();

    await h.actions.restoreToInbox(ids, { markedRead });
    const sent = await payloads(h);
    expect(sent["unread1"]).toEqual({ "mailboxIds/MB-I": true, [SEEN]: null });
    expect(sent["unread2"]).toEqual({ "mailboxIds/MB-I": true, [SEEN]: null });
    // NEGATIVE CONTROL: a previously read message must NOT be marked unread.
    expect(sent["read1"]).toEqual({ "mailboxIds/MB-I": true });
    expect(
      h.store.getState().overlay["read1"]?.keywords["$seen"],
    ).toBeUndefined();
    expect(h.store.getState().overlay["unread1"]?.keywords["$seen"]).toBe(
      false,
    );
  });

  it("with the setting off there is nothing to undo about reading", async () => {
    const h = harness();
    h.store.setDeskPreferences(prefs({ archiveMarksRead: false }));
    const { markedRead } = await h.actions.archiveTracked(["unread1"]);
    await h.queue.clear();
    await h.actions.restoreToInbox(["unread1"], { markedRead });
    expect((await payloads(h))["unread1"]).toEqual({ "mailboxIds/MB-I": true });
  });

  it("restoreToInbox without markedRead never touches the read flag (drag to Inbox)", async () => {
    const h = harness();
    await h.actions.restoreToInbox(["read1"]);
    expect((await payloads(h))["read1"]).toEqual({ "mailboxIds/MB-I": true });
  });
});
