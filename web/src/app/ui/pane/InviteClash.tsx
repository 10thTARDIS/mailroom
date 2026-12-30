// SPDX-License-Identifier: AGPL-3.0-only

// WHAT THE READER HAS AT THAT TIME (#15), on an invitation's card, before they answer. It
// is their own calendar and goes to nobody: an answer never says why.
//
// "Free" is said only when the calendars were read and are whole. Without a calendar, or
// when it can't be read, there is nothing here.

import { useEffect, useMemo, useState } from "react";
import type { JSX } from "react";

import type { Calendar, CalendarEvent, CalendarInvite, CalendarWindow } from "@mailroom/client-core/jmap";
import { atThatTime, inviteSpan, place, shownEvents, stripBidiControls, dayOf } from "@mailroom/client-core/mail";
import { t } from "../../i18n";
import { useApp, useMailState } from "../../state";
import { wholeTime } from "../calendar/parts";
import { calendarName } from "../settings/rows/CalendarsRow";

const SHOWN = 3;

const titleOf = (e: CalendarEvent): string => stripBidiControls(e.title).trim() || t("calendar.noTitle");

/** When it is, in the words of the calendar page. */
function whenOf(e: CalendarEvent): string {
  const day = e.isAllDay ? e.start : dayOf(new Date(e.start));
  const placed = place([e], [day]).get(day)?.[0];
  return placed ? wholeTime(placed) : "";
}

export function InviteClash({ invite }: { invite: CalendarInvite }): JSX.Element | null {
  const { client } = useApp();
  const { accountId, calendarsMoved } = useMailState();
  const [now] = useState(() => new Date());
  const span = useMemo(() => inviteSpan(invite, now), [invite, now]);
  const [got, setGot] = useState<{ window: CalendarWindow; calendars: Calendar[] } | null>(null);
  const from = span?.from.getTime();
  const to = span?.to.getTime();
  useEffect(() => {
    if (!accountId || from === undefined || to === undefined || client.calendarsCapability() === null) return;
    let cancelled = false;
    const read = async (): Promise<void> => {
      const all = await client.calendars();
      const calendars = (all?.calendars ?? []).filter((c) => c.syncEnabled && c.isShown);
      if (cancelled || calendars.length === 0) return;
      // A day more on both sides: all-day events are compared in UTC.
      const at = (ms: number): string => new Date(ms).toISOString().replace(/\.\d+Z$/, "Z");
      const window = await client.calendarEvents(at(from - 86_400_000), at(to + 86_400_000), Intl.DateTimeFormat().resolvedOptions().timeZone);
      if (!cancelled && window !== null) setGot({ window, calendars });
    };
    void read();
    return () => {
      cancelled = true;
    };
  }, [client, accountId, from, to, calendarsMoved]);
  if (span === null || got === null) return null;
  const shown = new Set(got.calendars.map((c) => c.id));
  const { itself, busy } = atThatTime(span, invite.uid, shownEvents(got.window.list, got.calendars).filter((e) => shown.has(e.calendarId)));
  const home = itself === null ? undefined : got.calendars.find((c) => c.id === itself.calendarId);
  const partial = got.calendars.some((c) => c.state !== "ok" || got.window.incompleteCalendarIds.includes(c.id));
  return (
    <div className="invite-clash">
      {home ? <p>{t("invite.clash.itself", { name: calendarName(home) })}</p> : null}
      {busy.length > 0 ? (
        <>
          <p className="invite-clash-busy">{t("invite.clash.busy")}</p>
          <ul>
            {busy.slice(0, SHOWN).map((e) => (
              <li key={e.id}>{t("invite.clash.event", { title: titleOf(e), when: whenOf(e) })}</li>
            ))}
            {busy.length > SHOWN ? <li>{t("invite.clash.more", { count: String(busy.length - SHOWN) })}</li> : null}
          </ul>
        </>
      ) : partial || home ? null : (
        <p>{t("invite.clash.none")}</p>
      )}
      {partial ? <p className="field-hint">{t("invite.clash.partial")}</p> : null}
      {invite.recurrence ? <p className="field-hint">{t("invite.clash.first")}</p> : null}
    </div>
  );
}
