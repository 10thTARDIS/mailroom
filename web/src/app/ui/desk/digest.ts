// SPDX-License-Identifier: AGPL-3.0-only

// THE DIGEST'S PURE DECISIONS (ADR-065 section 5): how many messages one page
// holds, where "next" and "previous" land, and which messages "Archive all read"
// takes. Kept apart from the view so each is a function a test can call.

import type { Id } from "@mailroom/client-core/jmap";

/** THE PAGE CAP. A digest draws this many messages, then a "Show more" button.
 * Each message past the first screens is a sandboxed frame and a body fetch, so
 * the number is a bound on both, and the button says how many are left. */
export const DIGEST_PAGE = 10;

/** The index `step` places away from `current`, held to the list's ends (no
 * wrap: pressing j on the last message stays on it). -1 for an empty list. */
export function stepIndex(current: number, step: 1 | -1, count: number): number {
  if (count <= 0) return -1;
  return Math.min(Math.max(current + step, 0), count - 1);
}

/** The messages "Archive all read" takes: those the reader has marked read in
 * this digest, in the order shown. A message that is unread is never in the list. */
export function readIds(ids: readonly Id[], isSeen: (id: Id) => boolean): Id[] {
  return ids.filter((id) => isSeen(id));
}

/** The snapshot a digest is opened on: the unread messages of a group, newest
 * first as the group holds them. Taken once, so marking one read does not make
 * it vanish from under the reader. */
export function digestIds(unreadIds: readonly Id[]): Id[] {
  return [...unreadIds];
}
