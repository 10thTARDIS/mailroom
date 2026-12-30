// SPDX-License-Identifier: AGPL-3.0-only

// A calendar that changed (#15): it moves the signal the calendar pages listen to, and asks
// for no mail.

import { expect, it, vi } from "vitest";

import type { JmapClient } from "./jmap/client";
import { MailStore } from "./store";
import { SyncEngine } from "./sync";

it("tells the pages, and nobody else", () => {
  const store = new MailStore(null);
  store.setSession({ capabilities: {} } as never, "acct");
  const engine = new SyncEngine({} as JmapClient, store, { push: null });
  const poll = vi.spyOn(engine, "poll").mockResolvedValue();
  const say = (changed: Record<string, Record<string, string>>): void =>
    (engine as unknown as { onStateChange: (d: string) => void }).onStateChange(JSON.stringify({ "@type": "StateChange", changed }));
  say({ acct: { Calendar: "s:2" } });
  say({ acct: { CalendarAccount: "s:3" } });
  expect(store.getState().calendarsMoved).toBe(2);
  say({ acct: { Email: "s:9" } });
  say({ other: { Calendar: "s:3" } });
  expect(store.getState().calendarsMoved).toBe(2);
  expect(poll).not.toHaveBeenCalled();
});
