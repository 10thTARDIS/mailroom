// SPDX-License-Identifier: AGPL-3.0-only

// THE PIECES the agenda, the week and the month share (#15).
//
// A CALENDAR'S COLOR IS ONLY EVER A STRIPE. It comes from another server and can be any
// color, so no text is drawn on it or in it.

import { useEffect, useRef } from "react";
import type { JSX } from "react";

import type { Calendar, Id } from "@mailroom/client-core/jmap";
import { startOf } from "@mailroom/client-core/mail";
import type { Day, Placed } from "@mailroom/client-core/mail";
import { formatDate } from "../../format";
import { t } from "../../i18n";
import { calendarName } from "../settings/rows/CalendarsRow";

const OWN_COLORS = ["var(--label-4)", "var(--label-1)", "var(--label-3)", "var(--label-2)"];

/** Each calendar's color: its own, or one of ours. */
export function calendarColors(calendars: readonly Calendar[]): Map<Id, string> {
  return new Map(calendars.map((c, i) => [c.id, c.color !== null && /^#[0-9a-f]{6}$/i.test(c.color) ? c.color : OWN_COLORS[i % OWN_COLORS.length]!]));
}

export const clock = (d: Date): string => formatDate(d, { hour: "2-digit", minute: "2-digit", hour12: false });
export const longDay = (day: Day): string => formatDate(startOf(day), { weekday: "long", day: "numeric", month: "long" });

/** When an event is, on the day it is shown on. */
export function whenOn(p: Placed): string {
  if (p.event.isAllDay || (p.before && p.after)) return t("calendar.allDay");
  const from = clock(new Date(p.event.start));
  const to = clock(new Date(p.event.end));
  if (p.before) return t("calendar.time.until", { to });
  if (p.after) return t("calendar.time.from", { from });
  return from === to ? from : t("calendar.time.range", { from, to });
}

export interface Drawn {
  colors: Map<Id, string>;
  selected: string | null;
  onOpen: (p: Placed) => void;
}

/** `order` is what comes first where there is little room: in the hours of a week the time is
 * where the event is, so its title leads; in a month only the start fits. */
export function EventButton({ placed, colors, selected, onOpen, order = "list" }: Drawn & { placed: Placed; order?: "list" | "hours" | "month" }): JSX.Element {
  const { event } = placed;
  const title = <span className="cal-event-title">{event.title || t("calendar.noTitle")}</span>;
  const short = order !== "list" && placed.isLong;
  const time = <span className={short ? "visually-hidden" : "cal-event-time"}>{order === "month" && !placed.isLong && !placed.before ? clock(new Date(event.start)) : whenOn(placed)}</span>;
  return (
    <button
      type="button"
      className={`cal-event${event.isFree ? " is-free" : ""}`}
      style={{ borderInlineStartColor: colors.get(event.calendarId) ?? "var(--border-strong)" }}
      aria-expanded={selected === event.id}
      data-event={`${event.id} ${placed.day}`}
      onClick={() => onOpen(placed)}
    >
      <span className="cal-event-words">
      {order === "hours" ? title : time} {order === "hours" ? time : title}
      {order === "list" && event.location !== "" ? <span className="cal-event-place"> {event.location}</span> : null}
      </span>
    </button>
  );
}

/** The whole time of an event, in words. */
export function wholeTime(p: Placed): string {
  const { event } = p;
  const day = (d: Date): string => formatDate(d, { weekday: "short", day: "numeric", month: "long", year: "numeric" });
  if (event.isAllDay) {
    const from = startOf(event.start);
    const last = startOf(event.end > event.start ? event.end : event.start);
    if (event.end > event.start) last.setDate(last.getDate() - 1);
    return last > from ? t("calendar.event.range", { from: day(from), to: day(last) }) : `${day(from)}, ${t("calendar.allDay").toLocaleLowerCase()}`;
  }
  const a = new Date(event.start);
  const b = new Date(event.end);
  const at = (d: Date): string => t("calendar.event.at", { day: day(d), time: clock(d) });
  if (b <= a) return at(a);
  return day(a) === day(b) ? t("calendar.event.at", { day: day(a), time: t("calendar.time.range", { from: clock(a), to: clock(b) }) }) : t("calendar.event.range", { from: at(a), to: at(b) });
}

/** One event, with what Mailroom knows of it. It takes the focus, and gives it back. */
export function EventDetails({ placed, calendars, onClose }: { placed: Placed; calendars: readonly Calendar[]; onClose: () => void }): JSX.Element {
  const { event } = placed;
  const box = useRef<HTMLElement | null>(null);
  useEffect(() => box.current?.focus(), [event.id]);
  const calendar = calendars.find((c) => c.id === event.calendarId);
  return (
    <section
      className="cal-details"
      aria-label={t("calendar.event")}
      tabIndex={-1}
      ref={box}
      onKeyDown={(e) => {
        if (e.key !== "Escape") return;
        e.stopPropagation();
        onClose();
      }}
    >
      <h2>{event.title || t("calendar.noTitle")}</h2>
      <p>{wholeTime(placed)}</p>
      <dl>
        {event.location !== "" ? (
          <>
            <dt>{t("calendar.event.where")}</dt>
            <dd>{event.location}</dd>
          </>
        ) : null}
        {calendar ? (
          <>
            <dt>{t("calendar.event.calendar")}</dt>
            <dd>{calendarName(calendar)}</dd>
          </>
        ) : null}
      </dl>
      {event.isRecurring ? <p className="field-hint">{t("calendar.event.repeats")}</p> : null}
      {event.isFree ? <p className="field-hint">{t("calendar.event.free")}</p> : null}
      <div className="sheet-actions">
        <button type="button" className="button" onClick={onClose}>
          {t("calendar.event.close")}
        </button>
      </div>
    </section>
  );
}
