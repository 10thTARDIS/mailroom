// SPDX-License-Identifier: AGPL-3.0-only

// #/calendar (#15, ADR-085): the calendars a person already has, beside their mail, as an
// agenda, a week or a month.
//
// A main-area route like Contacts, and not a message list: leaving it goes back to the list
// that was there. The view and the day are in the address, so Back goes to the week before
// and a link means what it says.

import { useEffect, useMemo, useRef, useState } from "react";
import type { JSX } from "react";

import type { Calendar } from "@mailroom/client-core/jmap";
import { CALENDAR_VIEWS, dayOf, daysOf, place, shownEvents, startOf, turn } from "@mailroom/client-core/mail";
import type { CalendarView, Day, Placed } from "@mailroom/client-core/mail";
import { formatRoute } from "../../../core/routes";
import type { Route } from "../../../core/routes";
import { firstWeekday, formatDate, formatDateRange } from "../../format";
import { t } from "../../i18n";
import type { MessageKey } from "../../i18n";
import { useRoute } from "../../routing";
import { useApp, useMailState } from "../../state";
import { EventDetails } from "../calendar/EventDetails";
import { EventForm, writable } from "../calendar/EventForm";
import { calendarColors, longDay } from "../calendar/parts";
import { besideInbox, setBesideInbox } from "../calendar/BesideInbox";
import { useCalendarEvents, useMinute } from "../calendar/useCalendarEvents";
import { AgendaView, DayList, MonthView, WeekView } from "../calendar/views";
import { calendarName, calendarRefusal, useCalendars } from "../settings/rows/CalendarsRow";

const VIEW_KEY = "mailroom.calendarView";

function lastView(): CalendarView {
  try {
    return CALENDAR_VIEWS.find((v) => v === localStorage.getItem(VIEW_KEY)) ?? "week";
  } catch {
    return "week";
  }
}

function titleOf(view: CalendarView, day: Day, days: readonly Day[]): string {
  if (view === "month") return formatDate(startOf(day), { month: "long", year: "numeric" });
  return formatDateRange(startOf(days[0]!), startOf(days[days.length - 1]!), { day: "numeric", month: "long", year: "numeric" });
}

export function CalendarRoute(): JSX.Element | null {
  const route = useRoute();
  const { client, pushToast } = useApp();
  const state = useMailState();
  const now = useMinute();
  const today = dayOf(now);
  const r = route.page === "calendar" ? route : null;
  const view = r?.view ?? lastView();
  const day = r?.day ?? today;
  useEffect(() => {
    try {
      localStorage.setItem(VIEW_KEY, view);
    } catch {
      // Private windows can refuse. The view is then the usual one next time.
    }
  }, [view]);

  const ready = Boolean(state.accountId);
  const { reading, reload } = useCalendars(client, ready, state.calendarsMoved);
  const days = useMemo(() => daysOf(view, day, firstWeekday()), [view, day]);
  const { window: got, failed, retry } = useCalendarEvents(client, ready && reading.kind === "loaded", days, state.calendarsMoved);

  const accounts = reading.kind === "loaded" ? reading.accounts : [];
  const synced = useMemo<Calendar[]>(() => (reading.kind === "loaded" ? reading.calendars.filter((c) => c.syncEnabled) : []), [reading]);
  const colors = useMemo(() => calendarColors(synced), [synced]);
  const placed = useMemo(() => place(shownEvents(got?.list ?? [], synced), days), [got, synced, days]);

  const [beside, setBeside] = useState(besideInbox);
  const [open, setOpen] = useState<{ id: string; day: Day } | null>(null);
  const details = open === null ? undefined : placed.get(open.day)?.find((p) => p.event.id === open.id);
  const [adding, setAdding] = useState(false);
  const opener = useRef<HTMLElement | null>(null);
  const onOpen = (p: Placed): void => {
    opener.current = document.activeElement as HTMLElement | null;
    setAdding(false);
    setOpen({ id: p.event.id, day: p.day });
  };
  const close = (): void => {
    setOpen(null);
    setAdding(false);
    opener.current?.focus();
  };

  if (r === null) return null;
  const to = (view: CalendarView, day?: Day): string => {
    const next: Route = { page: "calendar", view, ...(day && day !== today ? { day } : {}), ...(r.acct ? { acct: r.acct } : {}) };
    return formatRoute(next);
  };
  /** Goes to the day of what was written, if it isn't on the page. */
  const follow = (on: Day): void => {
    if (!placed.has(on)) window.location.hash = to(view, on);
  };
  const setShown = (c: Calendar, isShown: boolean): void => {
    void client.updateCalendar(c.id, { isShown }).then((no) => {
      if (no !== null) pushToast({ kind: "error", message: calendarRefusal(no) });
      reload();
    });
  };
  const settingsHref = formatRoute({ page: "settings", section: "calendars" });
  const title = titleOf(view, day, days);
  const drawn = { colors, selected: details?.event.id ?? null, onOpen };
  const shared = { days: placed, today, day, hrefOf: (d: Day) => to(view, d), ...drawn };

  let body: JSX.Element;
  if (reading.kind === "unavailable") body = <p className="field-hint">{t("calendars.unavailableLong")}</p>;
  else if (reading.kind === "loaded" && synced.length === 0)
    body = (
      <div className="cal-empty">
        <p>{t(accounts.length === 0 ? "calendar.noneConnected" : "calendar.noneSynced")}</p>
        <a className="button button-primary" href={settingsHref}>
          {t(accounts.length === 0 ? "calendar.connect" : "calendar.choose")}
        </a>
      </div>
    );
  else if (got === null)
    body =
      failed || reading.kind === "unread" ? (
        <div className="cal-empty">
          <p role="alert">{t("calendar.unread")}</p>
          <button
            type="button"
            className="button"
            onClick={() => {
              reload();
              retry();
            }}
          >
            {t("calendar.retry")}
          </button>
        </div>
      ) : (
        <p className="field-hint" role="status">
          {t("calendar.loading")}
        </p>
      );
  else if (view === "agenda") body = <AgendaView {...shared} />;
  else if (view === "month") body = <MonthView {...shared} title={title} />;
  else body = <WeekView {...shared} now={now.getHours() * 60 + now.getMinutes()} />;

  const missing = synced.filter((c) => c.isShown && got?.incompleteCalendarIds.includes(c.id));
  const stale = synced.filter((c) => c.isShown && c.state === "error");
  const dayList = placed.get(day) ?? [];
  return (
    <main className="content calendar-content" id="messages" tabIndex={-1} data-view={view}>
      <div className="cal-main">
        <header className="cal-header">
          <h1>
            <span className="visually-hidden">{t("calendar.title")}: </span>
            {title}
          </h1>
          <nav className="cal-turn" aria-label={t("calendar.title")}>
            <a className="button" href={to(view, turn(view, day, -1))} aria-label={t(`calendar.before.${view}` as MessageKey)}>
              ‹
            </a>
            <a className="button" href={to(view)}>
              {t("calendar.today")}
            </a>
            <a className="button" href={to(view, turn(view, day, 1))} aria-label={t(`calendar.after.${view}` as MessageKey)}>
              ›
            </a>
          </nav>
          {got !== null && writable(synced).length > 0 ? (
            <button
              type="button"
              className="button button-primary cal-new"
              aria-expanded={adding}
              onClick={(e) => {
                opener.current = e.currentTarget;
                setOpen(null);
                setAdding(true);
              }}
            >
              {t("calendar.new")}
            </button>
          ) : null}
          <nav className="cal-views" aria-label={t("calendar.view")}>
            {CALENDAR_VIEWS.map((v) => (
              <a key={v} className="button" href={to(v, day)} aria-current={v === view ? "page" : undefined}>
                {t(`calendar.view.${v}` as MessageKey)}
              </a>
            ))}
          </nav>
        </header>
        {missing.length > 0 ? (
          <p className="banner banner-warn">{t("calendar.incomplete", { names: missing.map(calendarName).join(", ") })}</p>
        ) : null}
        {stale.map((c) => (
          <p key={c.id} className="banner banner-warn">
            {t("calendar.problem", { name: calendarName(c) })} <a href={settingsHref}>{t("calendar.problem.why")}</a>
          </p>
        ))}
        {body}
      </div>
      {synced.length > 0 ? (
        <aside className="cal-side" aria-label={t("calendar.shown")}>
          {adding ? (
            <EventForm
              api={client}
              about={{ day }}
              calendars={synced}
              onCancel={close}
              onSaved={(on) => {
                close();
                pushToast({ kind: "info", message: t("calendar.added") });
                retry();
                follow(on);
              }}
            />
          ) : details ? (
            <EventDetails
              placed={details}
              calendars={synced}
              onClose={close}
              onChanged={(on) => {
                retry();
                if (on === undefined) return;
                setOpen({ id: details.event.id, day: on });
                follow(on);
              }}
            />
          ) : null}
          {view === "month" && got !== null ? (
            <section className="cal-chosen">
              <h2>{longDay(day)}</h2>
              {dayList.length === 0 ? <p className="field-hint">{t("calendar.nothingThatDay")}</p> : <DayList list={dayList} day={day} {...drawn} />}
            </section>
          ) : null}
          <fieldset className="menu-group">
            <legend>{t("calendar.shown")}</legend>
            {synced.map((c) => (
              <label key={c.id} className="checkbox cal-calendar">
                <input type="checkbox" checked={c.isShown} onChange={(e) => setShown(c, e.target.checked)} aria-label={t("calendar.show", { name: calendarName(c) })} />
                <span className="label-dot" style={{ backgroundColor: colors.get(c.id) }} aria-hidden="true" />
                <span>{calendarName(c)}</span>
              </label>
            ))}
          </fieldset>
          <label className="checkbox cal-beside-choice">
            <input
              type="checkbox"
              checked={beside}
              onChange={(e) => {
                setBesideInbox(e.target.checked);
                setBeside(e.target.checked);
              }}
            />
            <span>{t("calendar.beside.show")}</span>
          </label>
          <a href={settingsHref}>{t("calendar.choose")}</a>
        </aside>
      ) : null}
    </main>
  );
}
