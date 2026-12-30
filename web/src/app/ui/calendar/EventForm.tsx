// SPDX-License-Identifier: AGPL-3.0-only

// WRITING AN EVENT (#15). It goes to the person's calendar server while they wait, and from
// there to their phone, so the form stays until the server said yes, with all that was typed.

import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent, JSX } from "react";

import type { Calendar, CalendarEventDetails, Id, JmapClient, SetError } from "@mailroom/client-core/jmap";
import { changesOf, draftOf, formOf, moveStart, newForm, rebase } from "@mailroom/client-core/mail";
import type { Day, EventForm as Form } from "@mailroom/client-core/mail";
import { t } from "../../i18n";
import type { MessageKey } from "../../i18n";
import { calendarName, calendarRefusal } from "../settings/rows/CalendarsRow";

export type EventWritingApi = Pick<JmapClient, "calendarEvent" | "addCalendarEvent" | "changeCalendarEvent" | "removeCalendarEvent">;

const LAST_KEY = "mailroom.calendarForNew";
export const zone = (): string => Intl.DateTimeFormat().resolvedOptions().timeZone;

/** The calendars that an event can go into. */
export const writable = (calendars: readonly Calendar[]): Calendar[] => calendars.filter((c) => c.syncEnabled && !c.isReadOnly);

type Use = "events" | "invitations";
const keyOf = (use: Use): string => (use === "events" ? LAST_KEY : `${LAST_KEY}.invitations`);

/** The one used last, or the first that is shown. Undefined when none can take an event, and
 * for invitations also when the reader wants them in none. */
export function calendarForNew(calendars: readonly Calendar[], use: Use = "events"): Calendar | undefined {
  const may = writable(calendars);
  let last: string | null = null;
  try {
    last = localStorage.getItem(keyOf(use));
  } catch {
    // Private windows can refuse.
  }
  if (last === "" && use === "invitations") return undefined;
  return may.find((c) => c.id === last) ?? may.find((c) => c.isShown) ?? may[0];
}

/** `id` is "" for none. */
export function rememberCalendar(id: Id | "", use: Use = "events"): void {
  try {
    localStorage.setItem(keyOf(use), id);
  } catch {
    // The first one is chosen next time.
  }
}

const OWN_REASONS: Record<string, MessageKey> = {
  changed: "calendar.failed.changed",
  refused: "calendar.failed.refused",
  unreachable: "calendar.failed.unreachable",
  readOnly: "calendar.cannot.readOnly",
  repeats: "calendar.cannot.repeats",
  guests: "calendar.cannot.guests",
  unreadable: "calendar.cannot.unreadable",
};

export function eventRefusal(e: SetError): string {
  if (e.reason !== undefined && OWN_REASONS[e.reason] !== undefined) return t(OWN_REASONS[e.reason]!);
  if (e.type === "notFound") return t("calendar.failed.gone");
  if (e.type === "transport" || e.type === "serverFail") return t("calendar.failed.unreachable");
  if (e.type === "invalidProperties") return t("calendar.failed.tooLong");
  return calendarRefusal(e);
}

interface Props {
  api: EventWritingApi;
  /** The event to change, or the day of a new one. */
  about: { event: CalendarEventDetails } | { day: Day };
  calendars: readonly Calendar[];
  /** It is written: the day it is on now. */
  onSaved: (day: Day) => void;
  onCancel: () => void;
}

export function EventForm({ api, about, calendars, onSaved, onCancel }: Props): JSX.Element {
  const isNew = "day" in about;
  const [event, setEvent] = useState(isNew ? null : about.event);
  const [was, setWas] = useState<Form>(() => (isNew ? newForm(about.day, new Date()) : formOf(about.event)));
  const [form, setForm] = useState<Form>(was);
  const [calendar, setCalendar] = useState(() => calendarForNew(calendars)?.id ?? "");
  // Not randomUUID: a browser has that only over https, and some people reach their own server without it.
  const [key] = useState(() => Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join(""));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{ text: string; field?: "title" | "start" | "end" } | null>(null);
  const id = useId();
  const title = useRef<HTMLInputElement | null>(null);
  const fromDay = useRef<HTMLInputElement | null>(null);
  const toDay = useRef<HTMLInputElement | null>(null);
  useEffect(() => title.current?.focus(), []);

  const save = async (): Promise<void> => {
    const made = draftOf(form, isNew ? undefined : was);
    if ("wrong" in made) {
      setError({ text: t(`calendar.wrong.${made.wrong}` as MessageKey), field: made.wrong });
      ({ title, start: fromDay, end: toDay })[made.wrong].current?.focus();
      return;
    }
    const patch = event === null ? null : changesOf(was, form, made.draft);
    if (event !== null && patch === null) return onCancel();
    setBusy(true);
    setError(null);
    const no = event === null ? await api.addCalendarEvent(calendar, key, made.draft) : await api.changeCalendarEvent(event.id, event.version, patch!, zone());
    if (no === null) {
      if (event === null) rememberCalendar(calendar);
      return onSaved(form.fromDay);
    }
    if (no.reason === "changed" && event !== null) {
      const now = await api.calendarEvent(event.id, zone());
      if (now !== null) {
        const next = formOf(now);
        setForm(rebase(was, form, next));
        setWas(next);
        setEvent(now);
      }
    }
    setBusy(false);
    setError({ text: eventRefusal(no) });
  };

  const text = (k: "title" | "location", label: MessageKey, max: number): JSX.Element => (
    <label className="field">
      <span className="field-label">{t(label)}</span>
      <input
        ref={k === "title" ? title : undefined}
        className="text-input"
        type="text"
        maxLength={max}
        value={form[k]}
        required={k === "title"}
        aria-invalid={k === "title" && error?.field === "title"}
        onChange={(e) => setForm({ ...form, [k]: e.target.value })}
      />
    </label>
  );
  const when = (end: boolean): JSX.Element => {
    const day = end ? form.toDay : form.fromDay;
    const time = end ? form.toTime : form.fromTime;
    const set = (d: string, h: string): void => setForm(end ? { ...form, toDay: d, toTime: h } : moveStart(form, d, h));
    const bad = error?.field === (end ? "end" : "start");
    return (
      <div className="cal-form-when" role="group" aria-labelledby={`${id}-${end ? "to" : "from"}`}>
        <span className="field-label" id={`${id}-${end ? "to" : "from"}`}>
          {t(end ? "calendar.form.to" : "calendar.form.from")}
        </span>
        <input ref={end ? toDay : fromDay} className="text-input" type="date" min="1900-01-01" max="2199-12-31" value={day} aria-label={t(end ? "calendar.form.toDay" : "calendar.form.fromDay")} aria-invalid={bad} onChange={(e) => set(e.target.value, time)} />
        {form.isAllDay ? null : <input className="text-input" type="time" value={time} aria-label={t(end ? "calendar.form.toTime" : "calendar.form.fromTime")} aria-invalid={bad} onChange={(e) => set(day, e.target.value)} />}
      </div>
    );
  };
  return (
    <form
      className="cal-form"
      noValidate
      aria-labelledby={`${id}-h`}
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        if (!busy) void save();
      }}
      onKeyDown={(e) => {
        if (e.key !== "Escape") return;
        e.stopPropagation();
        // What was typed is not thrown away by one key.
        if (!busy && JSON.stringify(form) === JSON.stringify(was)) onCancel();
      }}
    >
      <h2 id={`${id}-h`}>{t(isNew ? "calendar.new" : "calendar.change.title")}</h2>
      {error !== null ? (
        <p className="banner banner-warn" role="alert">
          {error.text}
        </p>
      ) : null}
      {text("title", "calendar.form.title", 500)}
      <label className="checkbox">
        <input type="checkbox" checked={form.isAllDay} onChange={(e) => setForm({ ...form, isAllDay: e.target.checked })} />
        <span>{t("calendar.allDay")}</span>
      </label>
      {when(false)}
      {when(true)}
      {text("location", "calendar.event.where", 1000)}
      <label className="field">
        <span className="field-label">{t("calendar.event.notes")}</span>
        <textarea className="text-input" rows={4} maxLength={20_000} value={form.notes} onChange={(e) => setForm({ ...form, notes: e.target.value })} />
      </label>
      {isNew ? (
        <label className="field">
          <span className="field-label">{t("calendar.event.calendar")}</span>
          <select className="select" value={calendar} onChange={(e) => setCalendar(e.target.value)}>
            {writable(calendars).map((c) => (
              <option key={c.id} value={c.id}>
                {calendarName(c)}
              </option>
            ))}
          </select>
        </label>
      ) : null}
      <div className="sheet-actions">
        <button type="submit" className="button button-primary" aria-disabled={busy}>
          {t(busy ? "calendar.form.saving" : "calendar.form.save")}
        </button>
        <button type="button" className="button" disabled={busy} onClick={onCancel}>
          {t("calendar.form.cancel")}
        </button>
      </div>
    </form>
  );
}
