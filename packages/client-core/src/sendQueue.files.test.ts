// SPDX-License-Identifier: AGPL-3.0-only

// A message that goes by way of the queue (#306): it is on the device before the
// server is asked anything, with files that still have to be uploaded, and when the
// server says no, the host gets it back.

import { describe, expect, it, vi } from "vitest";

import { MailActions, type ActionEvents, type OutgoingMessage } from "./actions";
import { JmapTransportError } from "./jmap/client";
import type { JmapClient } from "./jmap/client";
import type { BlobId, EmailSubmission, SetArgs, SetError } from "./jmap/types";
import { StorageActionQueue } from "./queue";
import { asQueuedSend, FileRefusedError, type QueuedFile, type QueuedSend } from "./sendQueue";
import { MemoryStorage } from "./storage";
import { MailStore } from "./store";
import type { SyncEngine } from "./sync";

const lost = () => new JmapTransportError("connection reset");
const noSync = { poll: async () => {} } as unknown as SyncEngine;
const message: OutgoingMessage = {
  from: { name: null, email: "me@example.com" },
  to: [{ name: null, email: "friend@example.net" }],
  subject: "photos",
  text: "here they are",
};
const a: QueuedFile = { key: "file-a", name: "a.jpg", type: "image/jpeg" };
const b: QueuedFile = { key: "file-b", name: "b.pdf", type: "application/pdf" };

/** Everything that happened, in order, and what should fail next. */
function harness(storage = new MemoryStorage(), withEvents = true) {
  const log: string[] = [];
  const drafts: Record<string, unknown>[] = [];
  const fail: { upload?: Error; draft?: Error | SetError; send?: Error | SetError } = {};
  const take = <K extends keyof typeof fail>(k: K) => {
    const v = fail[k];
    delete fail[k];
    return v;
  };
  const gone = new Set<string>();
  let asked: () => void = () => {};
  /** Runs when that step has reached the server. */
  const after: Partial<Record<"upload" | "draft", () => void>> = {};
  const kept = async (): Promise<QueuedSend[]> =>
    (await queue.list()).map((q) => asQueuedSend(q.payload) as QueuedSend);
  const client = {
    emailSet: async (args: SetArgs) => {
      const no = take("draft");
      if (no instanceof Error) throw no;
      if (no) return { notCreated: { d: no } };
      drafts.push((args.create as Record<string, Record<string, unknown>>)["d"]!);
      log.push("draft");
      after.draft?.();
      return { created: { d: { id: `M${drafts.length}`, keywords: {}, mailboxIds: {} } } };
    },
    // How a change to mail that is here goes out.
    request: async () => {
      log.push("star");
      throw lost();
    },
    submissionSet: async () => {
      const no = take("send");
      if (no instanceof Error) throw no;
      if (no) return { notCreated: { s: no } };
      log.push("send");
      return { created: { s: { id: "S1", emailId: "M1", undoStatus: "pending" } } };
    },
  } as unknown as JmapClient;
  const store = new MailStore(null);
  store.setSession({} as never, "A1");
  const queue = new StorageActionQueue(storage);
  const sent: [QueuedSend, EmailSubmission | null][] = [];
  const refused: { send: QueuedSend; reason: string; stillQueued: number }[] = [];
  const errors: string[] = [];
  let keep: () => void = () => {};
  const events: ActionEvents = {
    onError: (m) => errors.push(m),
    ...(withEvents
      ? {
          onSent: (s: QueuedSend, sub: EmailSubmission | null) => void sent.push([s, sub]),
          onSendRefused: async (send: QueuedSend, reason: string) => {
            keep();
            refused.push({ send, reason, stillQueued: (await queue.list()).length });
          },
        }
      : {}),
  };
  const actions = new MailActions(client, store, queue, noSync, events, undefined, {
    upload: async (f, accountId) => {
      asked();
      const no = take("upload");
      if (no instanceof Error) throw no;
      if (gone.has(f.key)) return null;
      log.push(`upload ${f.name} for ${accountId}`);
      after.upload?.();
      return { blobId: `blob-${f.key}` as BlobId };
    },
  });
  return {
    store, log, drafts, fail, gone, after, kept, sent, refused, errors, storage, queue, actions,
    onUpload: (then: () => void) => (asked = then),
    cannotKeep: () => (keep = () => { throw new Error("full"); }),
  };
}

describe("files that are not on the server yet", () => {
  it("are uploaded in order, before the draft that names them", async () => {
    const h = harness();
    await h.actions.queueMessage({ ...message, attachments: [{ blobId: "had" as BlobId, name: "had.txt", type: "text/plain" }] }, [a, b]);
    await h.actions.drain();
    expect(h.log).toEqual(["upload a.jpg for A1", "upload b.pdf for A1", "draft", "send"]);
    expect(h.drafts[0]!["attachments"]).toEqual([
      { blobId: "had", name: "had.txt", type: "text/plain" },
      { blobId: "blob-file-a", name: "a.jpg", type: "image/jpeg" },
      { blobId: "blob-file-b", name: "b.pdf", type: "application/pdf" },
    ]);
    expect(await h.kept()).toEqual([]);
    expect(h.sent).toHaveLength(1);
    expect(h.sent[0]![1]?.id).toBe("S1");
  });

  it("are not uploaded again after the app ended in between", async () => {
    const h = harness();
    h.fail.draft = lost();
    await h.actions.queueMessage(message, [a, b]);
    await h.actions.drain();
    expect(h.log).toEqual(["upload a.jpg for A1", "upload b.pdf for A1"]);

    const next = harness(h.storage);
    await next.actions.drain();
    expect(next.log).toEqual(["draft", "send"]);
    expect(next.drafts[0]!["attachments"]).toHaveLength(2);
  });

  it("wait with the message when the server is away", async () => {
    const h = harness();
    h.fail.upload = lost();
    await h.actions.queueMessage(message, [a]);
    await h.actions.drain();
    expect(h.drafts).toEqual([]);
    expect((await h.kept())[0]!.files).toEqual([a]);
    await h.actions.drain();
    expect(h.log).toEqual(["upload a.jpg for A1", "draft", "send"]);
  });

  it("never let the message go without them", async () => {
    const h = harness();
    h.gone.add(b.key);
    await h.actions.queueMessage(message, [a, b]);
    await h.actions.drain();
    expect(h.log).toEqual(["upload a.jpg for A1"]);
    expect(h.refused[0]!.reason).toContain("b.pdf");
    expect(h.refused[0]!.send.draft["bodyValues"]).toEqual({ body: { value: "here they are" } });
  });

  it("give the message back when the server refuses one", async () => {
    const h = harness();
    h.fail.upload = new FileRefusedError("too large");
    await h.actions.queueMessage(message, [a]);
    await h.actions.drain();
    expect(h.refused[0]).toMatchObject({ reason: "too large", send: { files: [a], draftId: null } });
    expect(await h.kept()).toEqual([]);
  });
});

describe("a message the server refuses", () => {
  it("is given back while it is still in the queue, and then leaves it", async () => {
    const h = harness();
    h.fail.draft = { type: "overQuota", description: "no room" };
    await h.actions.queueMessage(message);
    await h.actions.drain();
    expect(h.refused).toMatchObject([{ reason: "no room", stillQueued: 1, send: { draftId: null } }]);
    expect(await h.kept()).toEqual([]);
    expect(h.errors).toEqual([]);
  });

  it("names its draft when it has one", async () => {
    const h = harness();
    h.fail.send = { type: "forbiddenFrom" };
    await h.actions.queueMessage(message);
    await h.actions.drain();
    expect(h.refused).toMatchObject([{ reason: "forbiddenFrom", send: { draftId: "M1" } }]);
  });

  it("stays in the queue when the host could not keep it", async () => {
    const h = harness();
    h.cannotKeep();
    h.fail.draft = { type: "overQuota" };
    await h.actions.queueMessage(message);
    await h.actions.drain();
    expect(await h.kept()).toHaveLength(1);
  });

  it("is told as an error by a host that keeps nothing", async () => {
    const h = harness(undefined, false);
    h.fail.draft = { type: "overQuota", description: "no room" };
    await h.actions.queueMessage(message);
    await h.actions.drain();
    expect(h.errors).toHaveLength(1);
    expect(h.errors[0]).toContain("no room");
    expect(await h.kept()).toEqual([]);
  });
});

it("of another account waits, and nothing of it is uploaded, sent or shown", async () => {
  const h = harness();
  h.fail.upload = lost();
  await h.actions.queueMessage(message, [a]);
  await h.actions.drain();

  const other = harness(h.storage);
  other.store.setSession({} as never, "A2");
  await other.actions.drain();
  expect(other.log).toEqual([]);
  expect([other.errors, other.refused, other.sent]).toEqual([[], [], []]);
  expect(await other.kept()).toHaveLength(1);

  other.store.setSession({} as never, "A1");
  await other.actions.drain();
  expect(other.log).toEqual(["upload a.jpg for A1", "draft", "send"]);
});

it("is on the device before the server is asked", async () => {
  const h = harness();
  h.fail.draft = lost();
  const waiting = h.actions.queueMessage(message);
  await waiting;
  expect(await h.kept()).toHaveLength(1);
  expect(h.drafts).toEqual([]);
});

describe("a message queued while others are being sent", () => {
  it("goes out when it arrives in the middle of a pass", async () => {
    const h = harness();
    await h.actions.queueMessage(message, [a]);
    // The first is on its way, and has read the queue.
    const first = h.actions.drain();
    await h.actions.queueMessage(message, [b]);
    await first;
    expect(h.log.filter((l) => l === "send")).toHaveLength(2);
  });

  it("does not make the one that failed be tried again at once", async () => {
    const h = harness();
    h.fail.draft = lost();
    await h.actions.queueMessage(message);
    await Promise.all([h.actions.drain(), h.actions.drain(), h.actions.drain()]);
    expect(h.log).toEqual([]);
    expect(await h.kept()).toHaveLength(1);
  });
});

describe("after the session ended", () => {
  it("the retry sends nothing, and what waited stays", async () => {
    vi.useFakeTimers();
    try {
      for (const ended of [false, true]) {
        const h = harness();
        h.fail.draft = lost();
        await h.actions.queueMessage(message);
        await h.actions.drain();
        if (ended) h.actions.stop();
        await vi.advanceTimersByTimeAsync(120_000);
        await h.actions.drain();
        expect(h.log).toEqual(ended ? [] : ["draft", "send"]);
        expect(await h.kept()).toHaveLength(ended ? 1 : 0);
      }
    } finally {
      vi.useRealTimers();
    }
  });

  it.each(["upload", "draft"] as const)("in the middle of a send, the step after the %s is not taken", async (step) => {
    const h = harness();
    h.after[step] = () => h.actions.stop();
    await h.actions.queueMessage(message, [a, b]);
    await h.actions.drain();
    expect(h.log).toEqual(step === "upload" ? ["upload a.jpg for A1"] : ["upload a.jpg for A1", "upload b.pdf for A1", "draft"]);
    // The next session goes on from there.
    const next = harness(h.storage);
    await next.actions.drain();
    expect(next.log).toEqual(step === "upload" ? ["upload b.pdf for A1", "draft", "send"] : ["send"]);
    expect(await next.kept()).toEqual([]);
  });

  it("nor is anything after the last file, or behind the message", async () => {
    const h = harness();
    h.after.upload = () => h.actions.stop();
    await h.queue.enqueue({ accountId: "A1", entity: "Email", op: "update", targetId: "M9", payload: { "keywords/$flagged": true }, label: "Star" });
    await h.actions.queueMessage(message, [a]);
    await h.actions.drain();
    expect(h.log).toEqual(["upload a.jpg for A1"]);
    const next = harness(h.storage);
    await next.actions.drain();
    expect(next.log).toEqual(["draft", "send", "star"]);
  });

  it.each([new FileRefusedError("too large"), lost()])("an answer that comes too late is told to the next session: %s", async (no) => {
    const h = harness();
    h.fail.upload = no;
    h.onUpload(() => h.actions.stop());
    await h.actions.queueMessage(message, [a]);
    await h.actions.drain();
    expect((await h.queue.list())[0]!.attempts).toBe(0);
    expect(h.refused).toEqual([]);
    expect(await h.kept()).toHaveLength(1);
  });
});
