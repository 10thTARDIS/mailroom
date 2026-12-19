// SPDX-License-Identifier: AGPL-3.0-only

// The health card's in-between state after a reconnect (#395).

import { describe, expect, it } from "vitest";

import type { AccountHealth } from "@mailroom/client-core/jmap";
import { reconnectedAwaitingSync } from "./AccountHealthPanel";

const h = (state: string | null, changed: string | null, last: string | null): AccountHealth =>
  ({
    syncStatus: { lastSuccessAt: last },
    auth: { state, stateChangedAt: changed },
  }) as unknown as AccountHealth;

describe("reconnectedAwaitingSync", () => {
  it("is true while the last success predates the grant becoming active", () => {
    expect(reconnectedAwaitingSync(h("active", "2026-01-02T00:00:00Z", "2026-01-01T00:00:00Z"))).toBe(true);
  });
  it("is false once a sync has succeeded since", () => {
    expect(reconnectedAwaitingSync(h("active", "2026-01-02T00:00:00Z", "2026-01-02T00:05:00Z"))).toBe(false);
  });
  it("is false for a never-synced account, a password account and a broken grant", () => {
    expect(reconnectedAwaitingSync(h("active", "2026-01-02T00:00:00Z", null))).toBe(false);
    expect(reconnectedAwaitingSync({ syncStatus: { lastSuccessAt: "2026-01-01T00:00:00Z" } } as AccountHealth)).toBe(false);
    expect(reconnectedAwaitingSync(h("needs_reauth", "2026-01-02T00:00:00Z", "2026-01-01T00:00:00Z"))).toBe(false);
  });
});
