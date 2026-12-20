// SPDX-License-Identifier: AGPL-3.0-only

// "Mark as junk" (#310, #86) through the offline queue.
//
// What these pin, in order of how expensive the failure is:
//   1. THE MOVE ALONE BLOCKS NOTHING. "Also block?" is an offer the user answers;
//      a move that quietly wrote a block marker would junk a sender's future mail
//      on a mis-click. The negative control is the contact-write counter: it must
//      be 0 after the move, and must become 1 only after `blockSenders`.
//   2. NO `$junk`. The patch is a mailbox move and nothing else.
//   3. UNDO puts each message back where it was, not into the inbox.

import { describe, expect, it } from "vitest";

import { MailActions } from "./actions";
import type { Call, CallResult, JmapClient } from "./jmap/client";
import type { Contact, Email, Mailbox } from "./jmap/types";
import { StorageActionQueue } from "./queue";
import { MemoryStorage } from "./storage";
import { MailStore } from "./store";
import type { SyncEngine } from "./sync";

const ACCOUNT = "U1";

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

function email(id: string, mailboxId: string, from = "spammer@example.com"): Email {
  return {
    id,
    blobId: "b",
    threadId: `t-${id}`,
    mailboxIds: { [mailboxId]: true },
    keywords: {},
    size: 1,
    receivedAt: "2026-07-01T00:00:00Z",
    sentAt: null,
    subject: id,
    preview: "",
    hasAttachment: false,
    from: [{ name: null, email: from }],
    messageId: [],
    inReplyTo: [],
    references: [],
  } as unknown as Email;
}

function harness(opts: { mailboxes?: Mailbox[]; contacts?: Record<string, string> } = {}) {
  const store = new MailStore(null);
  store.setSession({} as never, ACCOUNT);
  store.setConn("online");
  store.putMailboxes(
    opts.mailboxes ?? [
      mailbox("MB-I", "inbox"),
      mailbox("MB-A", "archive"),
      mailbox("MB-J", "junk"),
      mailbox("MB-F", null),
    ],
  );
  store.putEmails([
    email("m1", "MB-I"),
    email("m2", "MB-F", "other@example.com"),
    email("m3", "MB-J", "inj@example.com"),
  ]);

  const errors: string[] = [];
  const sets: Call[] = [];
  const contactWrites: Array<Record<string, unknown>> = [];
  const contacts = opts.contacts ?? { "spammer@example.com": "C1", "other@example.com": "C2" };
  const client = {
    request: async (calls: Call[]): Promise<CallResult[]> =>
      calls.map((c): CallResult => {
        sets.push(c);
        const update = (c.args["update"] as Record<string, unknown>) ?? {};
        const updated: Record<string, null> = {};
        for (const id of Object.keys(update)) updated[id] = null;
        return { id: c.id, name: c.name, value: { updated, notUpdated: {}, newState: "e2" }, error: null };
      }),
    contactForAddress: async (address: string): Promise<Contact | null> => {
      const id = contacts[address];
      return id ? ({ id, addresses: [{ address }] } as unknown as Contact) : null;
    },
    contactSet: async (args: { update: Record<string, unknown> }) => {
      contactWrites.push(args.update);
      return { updated: Object.fromEntries(Object.keys(args.update).map((k) => [k, null])), notUpdated: {} };
    },
  } as unknown as JmapClient;
  const sync = { poll: async () => {}, refreshDesk: async () => {} } as unknown as SyncEngine;
  const queue = new StorageActionQueue(new MemoryStorage());
  const actions = new MailActions(client, store, queue, sync, { onError: (m) => errors.push(m) });
  return { store, actions, queue, errors, sets, contactWrites };
}

/** Queue without draining, so the exact outgoing patch can be read. */
async function queued(h: ReturnType<typeof harness>, run: () => Promise<unknown>) {
  const drain = h.actions.drain.bind(h.actions);
  h.actions.drain = async () => {};
  const result = await run();
  h.actions.drain = drain;
  return { result, list: await h.queue.list() };
}

describe("MailActions.markAsJunk (#310)", () => {
  it("is one mailbox-move intent per message, and never a $junk keyword", async () => {
    const h = harness();
    const { result, list } = await queued(h, () => h.actions.markAsJunk(["m1", "m2"]));
    expect(result).not.toBeNull();
    expect(list.map((a) => a.targetId)).toEqual(["m1", "m2"]);
    for (const a of list) {
      expect(a.entity).toBe("Email");
      expect(a.op).toBe("update");
      // The WHOLE payload: the Junk mailbox and nothing else. Any keywords/* key
      // here would be Mailroom asserting the provider's verdict.
      expect(a.payload).toEqual({ "mailboxIds/MB-J": true });
      expect(Object.keys(a.payload ?? {}).some((k) => k.startsWith("keywords/"))).toBe(false);
    }
    expect(h.store.getState().overlay["m1"]?.move).toBe("junk");
  });

  it("NEGATIVE CONTROL: the move alone applies no block; only blockSenders does", async () => {
    const h = harness();
    await h.actions.markAsJunk(["m1"]);
    await h.actions.drain();
    expect(h.contactWrites).toEqual([]);
    expect(h.sets.some((c) => c.name === "Contact/set")).toBe(false);

    const blocked = await h.actions.blockSenders(["spammer@example.com"]);
    expect(blocked.addresses).toEqual(["spammer@example.com"]);
    expect(h.contactWrites).toEqual([{ C1: { isBlocked: true, blockDestination: "junk" } }]);
  });

  it("reports where each message was, so undo can put it back there", async () => {
    const h = harness();
    const restore = await h.actions.markAsJunk(["m1", "m2"]);
    expect(restore).toEqual([
      { id: "m1", mailboxId: "MB-I" },
      { id: "m2", mailboxId: "MB-F" },
    ]);
  });

  it("undo moves each message back to its own mailbox, not the inbox", async () => {
    const h = harness();
    const restore = await h.actions.markAsJunk(["m1", "m2"]);
    await h.actions.drain();
    const { list } = await queued(h, () => h.actions.restoreFromJunk(restore ?? []));
    expect(list.map((a) => [a.targetId, a.payload])).toEqual([
      ["m1", { "mailboxIds/MB-I": true }],
      ["m2", { "mailboxIds/MB-F": true }],
    ]);
    // The role-based optimistic overlay: back in the inbox at once. The custom
    // folder one drops its pending junk move instead of claiming a role.
    expect(h.store.getState().overlay["m1"]?.move).toBe("inbox");
    expect(h.store.getState().overlay["m2"]?.move ?? null).toBeNull();
  });

  it("says so plainly and does nothing when the account has no Junk folder", async () => {
    const h = harness({ mailboxes: [mailbox("MB-I", "inbox")] });
    expect(await h.actions.markAsJunk(["m1"])).toBeNull();
    expect(h.errors.join(" ")).toContain("no Junk folder");
    expect(await h.queue.list()).toHaveLength(0);
    expect(h.store.getState().overlay["m1"]).toBeUndefined();
  });

  it("leaves a message already in Junk alone (no move, nothing to undo)", async () => {
    const h = harness();
    expect(await h.actions.markAsJunk(["m3"])).toBeNull();
    expect(await h.queue.list()).toHaveLength(0);
  });

  it("symmetry: Not junk on the marked message still works", async () => {
    const h = harness();
    await h.actions.markAsJunk(["m1"]);
    await h.actions.drain();
    expect(h.store.getState().overlay["m1"]?.move).toBe("junk");
    expect(await h.actions.notJunk(["m1"])).toBe(true);
    expect(h.store.getState().overlay["m1"]?.move).toBe("inbox");
  });
});

describe("MailActions.blockSenders (#310)", () => {
  it("says so, and writes nothing, for a sender with no contact", async () => {
    const h = harness({ contacts: {} });
    const done = await h.actions.blockSenders(["ghost@example.com"]);
    expect(done.addresses).toEqual([]);
    expect(h.contactWrites).toEqual([]);
    expect(h.errors.join(" ")).toContain("ghost@example.com");
  });
});
