// SPDX-License-Identifier: AGPL-3.0-only

// THE AGENDA, THE WEEK AND THE MONTH (#15). They draw the same placed events
// (client-core calendar.ts) and differ only in the arrangement.
//
// ON A PHONE the week is a strip of seven days over the hours of one of them, because
// seven columns would be too narrow to read, and a day in the month has a mark for each
// event. The stylesheet decides that, so turning the phone needs nothing from here.

import { useEffect, useRef } from "react";
import type { JSX } from "react";

import { lanes, startOf } from "@mailroom/client-core/mail";
import type { Day, Placed } from "@mailroom/client-core/mail";
import { formatDate } from "../../format";
import { t, tCount } from "../../i18n";
import { EventButton, longDay } from "./parts";
import type { Drawn } from "./parts";

type Days = Map<Day, Placed[]>;

interface ViewProps extends Drawn {
  days: Days;
  today: Day;
  /** The day the reader chose. */
  day: Day;
  hrefOf: (day: Day) => string;
}

const countText = (n: number): string => (n === 0 ? t("calendar.count.none") : tCount("calendar.count", n));

/** A day's own link: its number, and for a screen reader the month and how full it is. What is shown is
 * part of the link's name, so that a person who uses their voice can say what they see. */
function DayLink({ day, today, chosen, href, count, weekday }: { day: Day; today: Day; chosen: boolean; href: string; count: number; weekday: boolean }): JSX.Element {
  return (
    <a
      className={`cal-day${day === today ? " is-today" : ""}`}
      href={href}
      aria-current={day === today ? "date" : undefined}
      data-chosen={chosen}
    >
      {weekday ? <span className="cal-weekday">{formatDate(startOf(day), { weekday: "short" })}</span> : null}{" "}
      <span className="cal-number">{formatDate(startOf(day), { day: "numeric" })}</span>
      <span className="visually-hidden">{t("calendar.day.rest", { month: formatDate(startOf(day), { month: "long" }), count: countText(count) })}</span>
    </a>
  );
}

export function DayList({ list, day, ...drawn }: Drawn & { list: readonly Placed[]; day: Day }): JSX.Element {
  return (
    <ul className="cal-list" aria-label={longDay(day)}>
      {list.map((p) => (
        <li key={p.event.id}>
          <EventButton placed={p} {...drawn} />
        </li>
      ))}
    </ul>
  );
}

export function AgendaView({ days, today, hrefOf: _h, day: _d, ...drawn }: ViewProps): JSX.Element {
  const full = [...days].filter(([, list]) => list.length > 0);
  const all = [...days.keys()];
  if (full.length === 0) {
    const say = (d: Day): string => formatDate(startOf(d), { day: "numeric", month: "long" });
    return <p className="field-hint cal-nothing">{t("calendar.nothing", { from: say(all[0]!), to: say(all[all.length - 1]!) })}</p>;
  }
  return (
    <div className="cal-agenda">
      {full.map(([day, list]) => (
        <section key={day} className="cal-agenda-day">
          <h2 className={day === today ? "is-today" : undefined}>{day === today ? `${t("calendar.today")}, ${longDay(day)}` : longDay(day)}</h2>
          <DayList list={list} day={day} {...drawn} />
        </section>
      ))}
    </div>
  );
}

const LEAST = 30;
const HOURS = Array.from({ length: 24 }, (_, h) => h);
const percent = (minutes: number): string => `${(minutes / 1440) * 100}%`;

export function WeekView({ days, today, day: chosen, hrefOf, now, ...drawn }: ViewProps & { now: number }): JSX.Element {
  const scroller = useRef<HTMLDivElement | null>(null);
  const first = [...days.keys()][0];
  // Opens at the start of a working day. An earlier event is reached by scrolling up.
  useEffect(() => {
    const s = scroller.current;
    if (s) s.scrollTop = (s.scrollHeight / 24) * 7.5;
  }, [first]);
  return (
    <div className="cal-week">
      <div className="cal-week-top">
        <span />
        {[...days].map(([day, list]) => (
          <div key={day} className="cal-week-head" data-chosen={day === chosen}>
            <DayLink day={day} today={today} chosen={day === chosen} href={hrefOf(day)} count={list.length} weekday />
            <ul className="cal-list" aria-label={`${longDay(day)}, ${t("calendar.allDay").toLocaleLowerCase()}`} hidden={!list.some((p) => p.isLong)}>
              {list
                .filter((p) => p.isLong)
                .map((p) => (
                  <li key={p.event.id}>
                    <EventButton placed={p} order="hours" {...drawn} />
                  </li>
                ))}
            </ul>
          </div>
        ))}
      </div>
      <div className="cal-hours" ref={scroller} tabIndex={0} role="region" aria-label={t("calendar.hours")}>
        <div className="cal-hours-grid">
          <div className="cal-hour-names" aria-hidden="true">
            {HOURS.map((h) => (
              <span key={h} style={{ insetBlockStart: percent(h * 60) }}>
                {h === 0 ? "" : `${String(h).padStart(2, "0")}:00`}
              </span>
            ))}
          </div>
          {[...days].map(([day, list]) => (
            <div key={day} className="cal-column" data-chosen={day === chosen}>
              <ul aria-label={longDay(day)}>
                {lanes(list, LEAST).map(({ placed, lane, of }) => (
                  <li
                    key={placed.event.id}
                    style={{
                      insetBlockStart: percent(Math.min(placed.from, 1440 - LEAST)),
                      blockSize: percent(Math.max(placed.to - placed.from, LEAST)),
                      insetInlineStart: `${(lane / of) * 100}%`,
                      inlineSize: `${100 / of}%`,
                    }}
                  >
                    <EventButton placed={placed} order="hours" {...drawn} />
                  </li>
                ))}
              </ul>
              {day === today ? <span className="cal-now" style={{ insetBlockStart: percent(now) }} aria-hidden="true" /> : null}
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}

/** Events a day in the month has room for; the rest are in the day's own list. */
const IN_MONTH = 3;

export function MonthView({ days, today, day: chosen, hrefOf, title, ...drawn }: ViewProps & { title: string }): JSX.Element {
  const all = [...days];
  const weeks = Array.from({ length: all.length / 7 }, (_, i) => all.slice(i * 7, i * 7 + 7));
  return (
    <table className="cal-month">
      <caption className="visually-hidden">{title}</caption>
      <thead>
        <tr>
          {weeks[0]!.map(([day]) => (
            <th key={day} scope="col" abbr={formatDate(startOf(day), { weekday: "long" })}>
              {formatDate(startOf(day), { weekday: "short" })}
            </th>
          ))}
        </tr>
      </thead>
      <tbody>
        {weeks.map((week) => (
          <tr key={week[0]![0]}>
            {week.map(([day, list]) => {
              const shown = list.length > IN_MONTH ? list.slice(0, IN_MONTH - 1) : list;
              return (
                <td key={day} data-outside={day.slice(0, 7) !== chosen.slice(0, 7)} data-chosen={day === chosen}>
                  <DayLink day={day} today={today} chosen={day === chosen} href={hrefOf(day)} count={list.length} weekday={false} />
                  <span className="cal-dots" aria-hidden="true">
                    {list.slice(0, 4).map((p) => (
                      <span key={p.event.id} style={{ backgroundColor: drawn.colors.get(p.event.calendarId) }} />
                    ))}
                  </span>
                  <ul className="cal-list">
                    {shown.map((p) => (
                      <li key={p.event.id}>
                        <EventButton placed={p} order="month" {...drawn} />
                      </li>
                    ))}
                    {list.length > shown.length ? (
                      <li>
                        <a className="cal-more" href={hrefOf(day)} aria-label={t("calendar.moreOn", { count: String(list.length - shown.length), day: longDay(day) })}>
                          {t("calendar.more", { count: String(list.length - shown.length) })}
                        </a>
                      </li>
                    ) : null}
                  </ul>
                </td>
              );
            })}
          </tr>
        ))}
      </tbody>
    </table>
  );
}
