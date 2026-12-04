// SPDX-License-Identifier: AGPL-3.0-only

// WHICH ACCOUNTS NEED THE USER (#162). One pure decision, used by the switcher's
// status dot and tested without a DOM. An account needs attention when it is
// failing (a sync error, or a sign-in that needs reconnecting — useAccounts.ts
// folds both into "failing"), or when it is paused WITH CHANGES WAITING, because
// those changes are mail work the user has done that has not reached the mailbox.
// A healthy account, and a paused one with nothing queued, do not: a dot that is
// lit all the time is a dot nobody reads.

import type { AccountEntry } from "./useAccounts";

export function needsAttention(entry: Pick<AccountEntry, "status" | "health">): boolean {
  if (entry.status === "failing") return true;
  return entry.status === "paused" && (entry.health?.pendingIntentCount ?? 0) > 0;
}

export function attentionCount(accounts: ReadonlyArray<Pick<AccountEntry, "status" | "health">>): number {
  return accounts.filter(needsAttention).length;
}
