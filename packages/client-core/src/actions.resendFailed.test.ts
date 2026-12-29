// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import { MailActions } from "./actions";
import { JmapTransportError } from "./jmap/client";
import type { JmapClient } from "./jmap/client";
import type { EmailSubmission, SetArgs, SetError } from "./jmap/types";
import { StorageActionQueue } from "./queue";
import { MemoryStorage } from "./storage";
import { MailStore } from "./store";
import type { SyncEngine } from "./sync";

const failed: EmailSubmission = {
  id: "S1", identityId: "I1", emailId: "M1", threadId: null,
  sendAt: "2026-01-01T00:00:00Z", undoStatus: "final", mailroomState: "failed",
};

/** A server that knows keys, as the real one does. */
function harness(over: { refuse?: SetError; loseAnswer?: boolean } = {}) {
  const calls: SetArgs[] = [];
  const byKey = new Map<string, EmailSubmission>();
  const client = {
    submissionSet: async (args: SetArgs) => {
      calls.push(args);
      const create = (args.create as Record<string, Record<string, string>> | undefined)?.["s"];
      if (!create) return { updated: { S1: null } };
      if (over.refuse) return { notCreated: { s: over.refuse } };
      const key = create["idempotencyKey"]!;
      const made = byKey.get(key) ?? { ...failed, id: `S${byKey.size + 2}`, mailroomState: "scheduled" };
      byKey.set(key, made);
      if (over.loseAnswer) {
        over.loseAnswer = false;
        throw new JmapTransportError("connection reset");
      }
      return { created: { s: made } };
    },
  } as unknown as JmapClient;
  const store = new MailStore(null);
  store.setSession({} as never, "A1");
  store.putSubmissions([failed]);
  const errors: string[] = [];
  const actions = new MailActions(client, store, new StorageActionQueue(new MemoryStorage()),
    { poll: async () => {} } as unknown as SyncEngine, { onError: (m) => errors.push(m) });
  return { actions, store, calls, byKey, errors };
}

describe("sending a failed message again", () => {
  it("submits the same draft, then dismisses the failure", async () => {
    const h = harness();
    expect((await h.actions.resendFailed("S1"))?.id).toBe("S2");
    expect(h.calls).toHaveLength(2);
    expect(h.calls[0]!.create).toEqual({ s: { emailId: "M1", identityId: "I1", idempotencyKey: "resend-S1" } });
    expect(h.calls[0]!.update).toBeUndefined();
    expect(h.calls[1]!.update).toEqual({ S1: { dismissed: true } });
    expect(h.store.getState().submissions["S1"]?.dismissedAt).toBeTruthy();
  });

  it("keeps the failure in view when the server refuses again", async () => {
    const h = harness({ refuse: { type: "forbiddenFrom", description: "not your address" } });
    expect(await h.actions.resendFailed("S1")).toBeNull();
    expect(h.calls).toHaveLength(1);
    expect(h.store.getState().submissions["S1"]?.dismissedAt).toBeFalsy();
    expect(h.errors[0]).toContain("not your address");
  });

  it("sends once when the answer is lost and somebody presses again", async () => {
    const h = harness({ loseAnswer: true });
    expect(await h.actions.resendFailed("S1")).toBeNull();
    expect((await h.actions.resendFailed("S1"))?.id).toBe("S2");
    expect(h.byKey.size).toBe(1);
  });

  it("does nothing with one that did not fail", async () => {
    const h = harness();
    h.store.putSubmissions([{ ...failed, mailroomState: "sent" }]);
    expect(await h.actions.resendFailed("S1")).toBeNull();
    expect(h.calls).toEqual([]);
  });
});
