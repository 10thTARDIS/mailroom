// SPDX-License-Identifier: AGPL-3.0-only

// The action queue when its storage takes nothing: full, or blocked.

import { beforeEach, expect, test } from "vitest";
import { StorageActionQueue, type NewAction } from "./queue";
import { MemoryStorage } from "./storage";

class FullStorage extends MemoryStorage {
  full = false;
  override setItem(key: string, value: string): void {
    if (this.full) throw new Error("QuotaExceededError");
    super.setItem(key, value);
  }
}

let disk: FullStorage;
let queue: StorageActionQueue;
beforeEach(() => {
  disk = new FullStorage();
  queue = new StorageActionQueue(disk);
});

const action = (label: string): NewAction => ({
  accountId: "u1",
  entity: "Email",
  op: "update",
  targetId: "m",
  payload: { "keywords/$seen": true },
  label,
});
const labels = async (q = queue): Promise<string[]> => (await q.list()).map((a) => a.label);
/** What the next start of the app would find. */
const next = (): Promise<string[]> => labels(new StorageActionQueue(disk));

test("an action that cannot be written is still in the queue, and in its place", async () => {
  await queue.enqueue(action("a"));
  disk.full = true;
  await queue.enqueue(action("b"));
  await queue.enqueue(action("c"));
  expect(await labels()).toEqual(["a", "b", "c"]);
  expect(await next()).toEqual(["a"]);
});

test("it is written as soon as the storage takes it", async () => {
  disk.full = true;
  await queue.enqueue(action("a"));
  disk.full = false;
  await queue.enqueue(action("b"));
  expect(await next()).toEqual(["a", "b"]);
});

test("an action that is done does not come back when its removal cannot be written", async () => {
  const a = await queue.enqueue(action("a"));
  await queue.enqueue(action("b"));
  disk.full = true;
  await queue.remove(a.queueId);
  expect(await labels()).toEqual(["b"]);
  const c = await queue.enqueue(action("c"));
  await queue.remove(c.queueId);
  expect(await labels()).toEqual(["b"]);
  disk.full = false;
  await queue.enqueue(action("d"));
  expect(await next()).toEqual(["b", "d"]);
});

test("the draft a send made is remembered when that cannot be written", async () => {
  const a = await queue.enqueue(action("a"));
  disk.full = true;
  await queue.setPayload(a.queueId, { draftId: "d1" });
  await queue.markFailed(a.queueId, "no network");
  expect((await queue.list())[0]).toMatchObject({ payload: { draftId: "d1" }, attempts: 1, lastError: "no network" });
  await queue.setPayload("gone", { draftId: "d2" });
  expect(await labels()).toEqual(["a"]);
});

test("clearing forgets what was never written", async () => {
  disk.full = true;
  await queue.enqueue(action("a"));
  await queue.clear();
  expect(await labels()).toEqual([]);
});
