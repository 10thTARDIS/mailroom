// SPDX-License-Identifier: AGPL-3.0-only

// Answering a read-receipt request: nothing is sent unless the user pressed
// Send. "Don't send" writes the same $mdnsent keyword (so it never asks again)
// and sends nothing.

import { describe, expect, it } from "vitest";

import { MailActions } from "./actions";
import type { ActionEvents } from "./actions";
import type { JmapClient } from "./jmap/client";
import type { OfflineActionQueue } from "./queue";
import type { MailStore } from "./store";
import type { SyncEngine } from "./sync";

function harness(notSent: Record<string, { type: string; description?: string }> | null = null) {
  const mdn: unknown[] = [];
  const queued: { payload: unknown }[] = [];
  const errors: string[] = [];
  const reloads: unknown[] = [];
  const client = {
    mdnSend(args: unknown) {
      mdn.push(args);
      return Promise.resolve({ accountId: "A", sent: notSent ? null : { r1: {} }, notSent });
    },
  } as unknown as JmapClient;
  const sync = {
    loadThread: (...a: unknown[]) => (reloads.push(a), Promise.resolve()),
    poll: () => Promise.resolve(),
  } as unknown as SyncEngine;
  const store = { getState: () => ({ accountId: "A" }), applyKeyword: () => undefined, setQueue: () => undefined } as unknown as MailStore;
  const queue = { enqueue: (a: { payload: unknown }) => queued.push(a), list: () => Promise.resolve([]) } as unknown as OfflineActionQueue;
  const events: ActionEvents = { onError: (m) => errors.push(m), onInfo: () => undefined };
  const actions = new MailActions(client, store, queue, sync, events);
  return { actions, mdn, queued, errors, reloads };
}

describe("answerReceiptRequest", () => {
  it("Send makes one manual MDN/send call for the message", async () => {
    const h = harness();
    expect(await h.actions.answerReceiptRequest("T1", "M1", true)).toBe(true);
    expect(h.mdn).toEqual([
      {
        accountId: "A",
        send: {
          r1: {
            forEmailId: "M1",
            disposition: { actionMode: "manual-action", sendingMode: "MDN-sent-manually", type: "displayed" },
          },
        },
      },
    ]);
    expect(h.reloads.length).toBe(1);
  });

  it("Don't send sends NOTHING and only writes $mdnsent", async () => {
    const h = harness();
    expect(await h.actions.answerReceiptRequest("T1", "M1", false)).toBe(true);
    expect(h.mdn).toEqual([]);
    expect(h.queued.map((q) => q.payload)).toEqual([{ "keywords/$mdnsent": true }]);
  });

  it("a refusal is said in the server's words", async () => {
    const h = harness({ r1: { type: "forbidden", description: "Mailroom never answers a receipt request on junk mail." } });
    expect(await h.actions.answerReceiptRequest("T1", "M1", true)).toBe(false);
    expect(h.errors.join(" ")).toContain("junk mail");
  });
});
