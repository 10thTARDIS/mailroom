// SPDX-License-Identifier: AGPL-3.0-only

// ONE EVENT (#15), with what Mailroom knows of it, and changing or deleting it. What can't
// be done here says why, in place of its button.

import { useEffect, useRef, useState } from "react";
import type { JSX } from "react";

import type { Calendar, CalendarEventDetails, CalendarPartStat } from "@mailroom/client-core/jmap";
import { stripBidiControls } from "@mailroom/client-core/mail";
import type { Day, Placed } from "@mailroom/client-core/mail";
import { t } from "../../i18n";
import type { MessageKey } from "../../i18n";
import { useApp } from "../../state";
import { partstatLabel } from "../pane/invite";
import { calendarName } from "../settings/rows/CalendarsRow";
import { EventForm, eventRefusal, zone } from "./EventForm";
import { wholeTime } from "./parts";

const person = (p: { name: string | null; email: string }): string => stripBidiControls(p.name ? `${p.name} <${p.email}>` : p.email);

const ANSWERS: readonly CalendarPartStat[] = ["ACCEPTED", "TENTATIVE", "DECLINED", "DELEGATED"];
/** What the calendar says can be anything. */
const answerOf = (s: string | null): CalendarPartStat => ANSWERS.find((a) => a === s) ?? "NEEDS-ACTION";

/** It takes the focus, and the caller gives it back. onChanged says on which day the event is now,
 * when it was changed. */
export function EventDetails({ placed, calendars, onClose, onChanged }: { placed: Placed; calendars: readonly Calendar[]; onClose: () => void; onChanged: (day?: Day) => void }): JSX.Element {
  const { event } = placed;
  const { client, pushToast } = useApp();
  const box = useRef<HTMLElement | null>(null);
  const [mode, setMode] = useState<"read" | "change" | "delete" | "deleting">("read");
  const [more, setMore] = useState<CalendarEventDetails | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [turn, setTurn] = useState(0);
  useEffect(() => {
    if (mode === "read") box.current?.focus();
  }, [event.id, mode]);
  // Read again when the event moved or got another name: the version is then another one, too.
  useEffect(() => {
    let cancelled = false;
    void client.calendarEvent(event.id, zone()).then((got) => {
      if (cancelled) return;
      setMore(got);
      if (got === null) setError((had) => had ?? t("calendar.event.unread"));
    });
    return () => {
      cancelled = true;
    };
  }, [client, event.id, event.title, event.location, event.start, event.end, turn]);
  const calendar = calendars.find((c) => c.id === event.calendarId);
  const name = calendar ? calendarName(calendar) : "";

  if (mode === "change" && more !== null)
    return (
      <section className="cal-details" aria-label={t("calendar.event")}>
        <EventForm
          api={client}
          about={{ event: more }}
          calendars={calendars}
          onCancel={() => setMode("read")}
          onSaved={(day) => {
            setMode("read");
            setMore(null);
            setTurn((n) => n + 1);
            onChanged(day);
          }}
        />
      </section>
    );

  const remove = async (): Promise<void> => {
    setMode("deleting");
    setError(null);
    const no = await client.removeCalendarEvent(event.id);
    if (no === null) {
      pushToast({ kind: "info", message: t("calendar.deleted") });
      onChanged();
      return onClose();
    }
    setMode("read");
    setError(no.reason === "changed" ? t("calendar.delete.changed") : eventRefusal(no));
    setTurn((n) => n + 1);
    onChanged();
  };
  const asking = mode === "delete" || mode === "deleting";
  const why = more?.cannotChangeReason ?? null;
  return (
    <section
      className="cal-details"
      aria-label={t("calendar.event")}
      tabIndex={-1}
      ref={box}
      onKeyDown={(e) => {
        if (e.key !== "Escape") return;
        e.stopPropagation();
        if (mode === "delete") setMode("read");
        else onClose();
      }}
    >
      <h2>{event.title || t("calendar.noTitle")}</h2>
      <p>{wholeTime(placed)}</p>
      {error !== null ? (
        <p className="banner banner-warn" role="alert">
          {error}
        </p>
      ) : null}
      <dl>
        {event.location !== "" ? (
          <>
            <dt>{t("calendar.event.where")}</dt>
            <dd>{event.location}</dd>
          </>
        ) : null}
        {more !== null && more.notes !== "" ? (
          <>
            <dt>{t("calendar.event.notes")}</dt>
            <dd className="cal-notes">{more.notes}</dd>
          </>
        ) : null}
        {more?.organizer ? (
          <>
            <dt>{t("calendar.event.organizer")}</dt>
            <dd>{person(more.organizer)}</dd>
          </>
        ) : null}
        {more !== null && more.guests.length > 0 ? (
          <>
            <dt>{t("calendar.event.guests")}</dt>
            <dd>
              <ul className="cal-guests">
                {more.guests.map((g, i) => (
                  <li key={i}>
                    {person(g)} — {partstatLabel(answerOf(g.partstat))}
                  </li>
                ))}
                {more.guestsOmitted > 0 ? <li>{t("calendar.event.guestsMore", { count: String(more.guestsOmitted) })}</li> : null}
              </ul>
            </dd>
          </>
        ) : null}
        {calendar ? (
          <>
            <dt>{t("calendar.event.calendar")}</dt>
            <dd>{name}</dd>
          </>
        ) : null}
      </dl>
      {event.isRecurring ? <p className="field-hint">{t("calendar.event.repeats")}</p> : null}
      {event.isFree ? <p className="field-hint">{t("calendar.event.free")}</p> : null}
      {why !== null ? <p className="field-hint">{t(`calendar.cannot.${why}` as MessageKey)}</p> : null}
      {asking ? (
        <div role="group" aria-label={t("calendar.event.delete")}>
          <p>{t(event.isRecurring ? "calendar.delete.askAll" : "calendar.delete.ask", { name })}</p>
          {more?.organizer ? <p className="field-hint">{t("calendar.delete.nobody")}</p> : null}
          <div className="sheet-actions">
            <button type="button" className="button button-danger" autoFocus aria-disabled={mode === "deleting"} onClick={() => mode === "delete" && void remove()}>
              {t(mode === "deleting" ? "calendar.deleting" : "calendar.event.delete")}
            </button>
            <button type="button" className="button" disabled={mode === "deleting"} onClick={() => setMode("read")}>
              {t("calendar.form.cancel")}
            </button>
          </div>
        </div>
      ) : (
        <div className="sheet-actions">
          {more !== null && why === null ? (
            <button type="button" className="button" onClick={() => setMode("change")}>
              {t("calendar.event.change")}
            </button>
          ) : null}
          {more !== null && more.cannotDeleteReason === null ? (
            <button type="button" className="button" onClick={() => setMode("delete")}>
              {t("calendar.event.delete")}
            </button>
          ) : null}
          <button type="button" className="button" onClick={onClose}>
            {t("calendar.event.close")}
          </button>
        </div>
      )}
    </section>
  );
}
