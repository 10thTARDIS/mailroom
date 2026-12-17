// SPDX-License-Identifier: AGPL-3.0-only

// Renaming and deleting a label through Label/set: what goes on the wire, and that
// a refusal puts the label back (the screen shows the change at once).

import { describe, expect, it } from "vitest";

import { MailActions } from "./actions";
import type { Call, CallResult, JmapClient } from "./jmap/client";
import type { Area, Label } from "./jmap/types";
import { StorageActionQueue } from "./queue";
import { MemoryStorage } from "./storage";
import { MailStore } from "./store";
import type { SyncEngine } from "./sync";

const label = (id: string, name: string): Label =>
  ({ id, name, color: null, parentId: null, mirrorToImap: true, keyword: null, tab: null }) as Label;

function harness(opts: { refuse?: boolean } = {}) {
  const store = new MailStore(null);
  store.setSession({} as never, "U1");
  store.setConn("online");
  store.putLabels([label("L1", "Work"), label("L2", "Gym"), label("L3", "Receipts")]);
  store.putAreas([{ id: "A1", name: "Receipts", position: 1, labelId: "L3", tabs: [], labelIds: [] } as unknown as Area], true);
  const errors: string[] = [];
  const calls: Call[] = [];
  const client = {
    request: async (cs: Call[]): Promise<CallResult[]> =>
      cs.map((c): CallResult => {
        calls.push(c);
        return { id: c.id, name: c.name, value: { list: [] }, error: null };
      }),
    labelSet: async (args: Record<string, unknown>) => {
      calls.push({ name: "Label/set", args, id: "x" } as Call);
      const update = (args["update"] as Record<string, unknown>) ?? {};
      const destroy = (args["destroy"] as string[]) ?? [];
      if (opts.refuse) {
        return {
          notUpdated: Object.fromEntries(Object.keys(update).map((k) => [k, { type: "invalidProperties", description: "refused for the test" }])),
          notDestroyed: Object.fromEntries(destroy.map((k) => [k, { type: "forbidden", description: "refused for the test" }])),
        };
      }
      return { updated: Object.fromEntries(Object.keys(update).map((k) => [k, null])), destroyed: destroy };
    },
  } as unknown as JmapClient;
  const sync = { poll: async () => {}, refreshDesk: async () => {}, refreshView: async () => {} } as unknown as SyncEngine;
  const actions = new MailActions(client, store, new StorageActionQueue(new MemoryStorage()), sync, { onError: (m) => errors.push(m) });
  const sets = () => calls.filter((c) => c.name === "Label/set");
  return { store, actions, errors, sets };
}

describe("MailActions.renameLabel", () => {
  it("sends Label/set update {name} and shows the new name", async () => {
    const h = harness();
    const res = await h.actions.renameLabel("L2", " Fitness ");
    expect(res.ok).toBe(true);
    expect(h.sets()[0]!.args).toMatchObject({ update: { L2: { name: "Fitness" } } });
    expect(h.store.getState().labels["L2"]!.name).toBe("Fitness");
  });

  it("refuses a case-insensitive duplicate without a request", async () => {
    const h = harness();
    const res = await h.actions.renameLabel("L2", "WORK");
    expect(res.ok).toBe(false);
    expect(res.refusal).toContain("Work");
    expect(h.sets()).toHaveLength(0);
    expect(h.store.getState().labels["L2"]!.name).toBe("Gym");
  });

  it("puts the old name back and returns the server's text when refused", async () => {
    const h = harness({ refuse: true });
    const res = await h.actions.renameLabel("L2", "Fitness");
    expect(res.ok).toBe(false);
    expect(res.refusal).toContain("refused for the test");
    expect(h.store.getState().labels["L2"]!.name).toBe("Gym");
  });
});

describe("MailActions.destroyLabel", () => {
  it("sends Label/set destroy and drops the label", async () => {
    const h = harness();
    const res = await h.actions.destroyLabel("L1");
    expect(res.ok).toBe(true);
    expect(h.sets()[0]!.args).toMatchObject({ destroy: ["L1"] });
    expect(h.store.getState().labels["L1"]).toBeUndefined();
  });

  it("brings the label back when refused", async () => {
    const h = harness({ refuse: true });
    const res = await h.actions.destroyLabel("L1");
    expect(res.ok).toBe(false);
    expect(h.store.getState().labels["L1"]?.name).toBe("Work");
  });

  it("will not send a destroy for the label an area owns", async () => {
    const h = harness();
    const res = await h.actions.destroyLabel("L3");
    expect(res.ok).toBe(false);
    expect(res.refusal).toContain("Receipts");
    expect(h.sets()).toHaveLength(0);
    expect(h.store.getState().labels["L3"]).toBeDefined();
  });
});
