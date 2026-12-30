// SPDX-License-Identifier: AGPL-3.0-only

// WHAT HAPPENS IN SOME DAYS (#15), kept current: read again when the server says that a
// calendar changed, when the reader comes back to the page, and every five minutes for a
// device that can't be told.

import { useCallback, useEffect, useState } from "react";

import type { CalendarWindow } from "@mailroom/client-core/jmap";
import type { JmapClient } from "@mailroom/client-core/jmap";
import { askFor } from "@mailroom/client-core/mail";
import type { Day } from "@mailroom/client-core/mail";

export type CalendarEventsApi = Pick<JmapClient, "calendarEvents">;

const AGAIN_MS = 5 * 60_000;

export interface EventsReading {
  /** The last answer for these days, or null before there is one. */
  window: CalendarWindow | null;
  failed: boolean;
  retry: () => void;
}

export function useCalendarEvents(api: CalendarEventsApi, ready: boolean, days: readonly Day[], moved: number): EventsReading {
  const { after, before } = askFor(days);
  const key = `${after} ${before}`;
  const [got, setGot] = useState<{ key: string; window: CalendarWindow | null; failed: boolean } | null>(null);
  const [turn, setTurn] = useState(0);
  const retry = useCallback(() => setTurn((n) => n + 1), []);
  useEffect(() => {
    const timer = setInterval(retry, AGAIN_MS);
    const back = (): void => {
      if (document.visibilityState === "visible") retry();
    };
    document.addEventListener("visibilitychange", back);
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", back);
    };
  }, [retry]);
  useEffect(() => {
    if (!ready) return;
    let cancelled = false;
    void api.calendarEvents(after, before, Intl.DateTimeFormat().resolvedOptions().timeZone).then((window) => {
      if (cancelled) return;
      // A failed re-read keeps what is on screen.
      setGot((prev) => ({ key, window: window ?? (prev?.key === key ? prev.window : null), failed: window === null }));
    });
    return () => {
      cancelled = true;
    };
  }, [api, ready, after, before, key, moved, turn]);
  const mine = got?.key === key ? got : null;
  return { window: mine?.window ?? null, failed: mine?.failed ?? false, retry };
}

/** The minute it is, so that "today" and the line across it move by themselves. */
export function useMinute(): Date {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const timer = setInterval(() => setNow(new Date()), 60_000);
    return () => clearInterval(timer);
  }, []);
  return now;
}
