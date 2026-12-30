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
import { eventRefusal } from "../calendar/EventForm";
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

export interface InviteCalendar {
  /** Every calendar that syncs. */
  calendars: Calendar[];
  /** What was found at the time of the invitation, or null when that wasn't read. */
  found: { itself: CalendarEvent | null; busy: CalendarEvent[]; partial: boolean } | null;
  retry: () => void;
}

/** The reader's calendars, and what is in them at the time of an invitation. */
export function useInviteCalendar(invite: CalendarInvite | null): InviteCalendar {
  const { client } = useApp();
  const { accountId, calendarsMoved } = useMailState();
  const [now] = useState(() => new Date());
  const span = useMemo(() => (invite === null || invite.method === "REPLY" ? null : inviteSpan(invite, now, true)), [invite, now]);
  const [got, setGot] = useState<{ window: CalendarWindow | null; calendars: Calendar[] } | null>(null);
  const [turn, setTurn] = useState(0);
  const from = span?.from.getTime();
  const to = span?.to.getTime();
  const wanted = invite !== null && invite.method !== "REPLY";
  useEffect(() => {
    if (!accountId || !wanted || client.calendarsCapability() === null) return;
    let cancelled = false;
    const read = async (): Promise<void> => {
      const all = await client.calendars();
      const calendars = (all?.calendars ?? []).filter((c) => c.syncEnabled);
      if (cancelled || calendars.length === 0) return;
      // A day more on both sides: all-day events are compared in UTC.
      const at = (ms: number): string => new Date(ms).toISOString().replace(/\.\d+Z$/, "Z");
      const window =
        from === undefined || to === undefined || !calendars.some((c) => c.isShown)
          ? null
          : await client.calendarEvents(at(from - 86_400_000), at(to + 86_400_000), Intl.DateTimeFormat().resolvedOptions().timeZone);
      if (!cancelled) setGot({ window, calendars });
    };
    void read();
    return () => {
      cancelled = true;
    };
  }, [client, accountId, wanted, from, to, calendarsMoved, turn]);
  const retry = (): void => setTurn((n) => n + 1);
  if (got === null) return { calendars: [], found: null, retry };
  if (span === null || invite === null || got.window === null) return { calendars: got.calendars, found: null, retry };
  const window = got.window;
  const shown = got.calendars.filter((c) => c.isShown);
  const ids = new Set(shown.map((c) => c.id));
  const found = atThatTime(span, invite, shownEvents(window.list, got.calendars).filter((e) => ids.has(e.calendarId)));
  return { calendars: got.calendars, found: { ...found, partial: shown.some((c) => c.state !== "ok" || window.incompleteCalendarIds.includes(c.id)) }, retry };
}

const homeOf = ({ calendars, found }: InviteCalendar): Calendar | undefined => calendars.find((c) => c.id === found?.itself?.calendarId);

export function InviteClash({ invite, calendar }: { invite: CalendarInvite; calendar: InviteCalendar }): JSX.Element | null {
  const { found } = calendar;
  if (found === null) return null;
  const { busy, partial } = found;
  const home = homeOf(calendar);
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

/** For an event that was canceled or that the reader declined, and that is still there. */
export function StillInCalendar({ calendar }: { calendar: InviteCalendar }): JSX.Element | null {
  const { client, pushToast } = useApp();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const home = homeOf(calendar);
  const itself = calendar.found?.itself;
  if (!home || !itself) return null;
  const remove = async (): Promise<void> => {
    setBusy(true);
    setError(null);
    const no = await client.removeCalendarEvent(itself.id);
    setBusy(false);
    if (no !== null && no.type !== "notFound") return setError(eventRefusal(no));
    pushToast({ kind: "info", message: t("invite.removed") });
    calendar.retry();
  };
  return (
    <div className="invite-clash">
      <p>{t("invite.still", { name: calendarName(home) })}</p>
      {error !== null ? (
        <p role="alert" className="banner banner-warn">
          {error}
        </p>
      ) : null}
      {home.isReadOnly ? null : (
        <button type="button" className="button" aria-disabled={busy} onClick={() => !busy && void remove()}>
          {t(busy ? "invite.removing" : "invite.remove")}
        </button>
      )}
    </div>
  );
}
