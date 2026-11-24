// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import { attentionCount, needsAttention } from "./accountAttention";
import type { AccountEntry } from "./useAccounts";

const e = (status: AccountEntry["status"], pending?: number): Pick<AccountEntry, "status" | "health"> => ({
  status,
  health: pending === undefined ? null : ({ pendingIntentCount: pending } as AccountEntry["health"]),
});

describe("which accounts need attention (the switcher's dot)", () => {
  it("a failing account does, whatever else is true (an error, or a sign-in that needs reconnecting)", () => {
    expect(needsAttention(e("failing"))).toBe(true);
  });
  it("a paused account does only when changes are waiting for it", () => {
    expect(needsAttention(e("paused", 3))).toBe(true);
    expect(needsAttention(e("paused", 0))).toBe(false);
    expect(needsAttention(e("paused"))).toBe(false);
  });
  it("a healthy account does not, even with a backlog counted", () => {
    expect(needsAttention(e("ok"))).toBe(false);
    expect(needsAttention(e("ok", 5))).toBe(false);
  });
  it("counts them", () => {
    expect(attentionCount([e("ok"), e("failing"), e("paused", 2), e("paused", 0)])).toBe(2);
    expect(attentionCount([])).toBe(0);
  });
});
