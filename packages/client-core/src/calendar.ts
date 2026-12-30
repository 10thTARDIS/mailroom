// SPDX-License-Identifier: AGPL-3.0-only

// WHERE EVENTS GO (#15, ADR-085): which days a view has, which events are on each day, and
// how those that overlap share its width. The server works out what repeats; this only
// places what it answered.
//
// A DAY IS A STRING, "2026-03-29". Arithmetic on days is in UTC, where every day has 24
// hours, so the two days a year that don't can't shift anything. An hour of the day is what
// the clock on the wall shows in the reader's time zone.

import type { Calendar, CalendarEvent, CalendarEventDetails, CalendarEventDraft, CalendarInvite, CalendarTime, Id } from "./jmap/types";

export type Day = string;
export type CalendarView = "agenda" | "week" | "month";
export const CALENDAR_VIEWS: readonly CalendarView[] = ["agenda", "week", "month"];

/** Days in one page of the agenda. */
export const AGENDA_DAYS = 30;

const pad = (n: number): string => String(n).padStart(2, "0");
const DAY_MS = 86_400_000;

/** The day it is at `d`, where the reader is. */
export function dayOf(d: Date): Day {
  return `${String(d.getFullYear()).padStart(4, "0")}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/** The day, if `s` names a real one between 1900 and 2200. */
export function asDay(s: string | undefined): Day | undefined {
  if (s === undefined || !/^(19|20|21)\d\d-\d\d-\d\d$/.test(s)) return undefined;
  const t = Date.parse(`${s}T00:00:00Z`);
  return !Number.isNaN(t) && new Date(t).toISOString().slice(0, 10) === s ? s : undefined;
}

export function addDays(day: Day, n: number): Day {
  return new Date(Date.parse(`${day}T00:00:00Z`) + n * DAY_MS).toISOString().slice(0, 10);
}

/** 1 is Monday and 7 Sunday, as in Intl.Locale. */
export function weekdayOf(day: Day): number {
  return new Date(`${day}T00:00:00Z`).getUTCDay() || 7;
}

export function weekStart(day: Day, firstDay: number): Day {
  return addDays(day, -((weekdayOf(day) - firstDay + 7) % 7));
}

/** The same date in another month, or that month's last day. */
export function addMonths(day: Day, n: number): Day {
  const [y, m, d] = day.split("-").map(Number) as [number, number, number];
  const last = new Date(Date.UTC(y, m + n, 0)).getUTCDate();
  return new Date(Date.UTC(y, m - 1 + n, Math.min(d, last))).toISOString().slice(0, 10);
}

/** The days a view shows around `day`. A month is whole weeks. */
export function daysOf(view: CalendarView, day: Day, firstDay: number): Day[] {
  let from = day;
  let count = AGENDA_DAYS;
  if (view === "week") {
    from = weekStart(day, firstDay);
    count = 7;
  } else if (view === "month") {
    const first = `${day.slice(0, 8)}01`;
    from = weekStart(first, firstDay);
    const last = addDays(addMonths(first, 1), -1);
    count = weekStart(last, firstDay) === from ? 7 : 7 * (1 + Math.round((Date.parse(weekStart(last, firstDay)) - Date.parse(from)) / (7 * DAY_MS)));
  }
  return Array.from({ length: count }, (_, i) => addDays(from, i));
}

/** The page before (-1) or after (1). */
export function turn(view: CalendarView, day: Day, by: -1 | 1): Day {
  return view === "month" ? addMonths(day, by) : addDays(day, by * (view === "week" ? 7 : AGENDA_DAYS));
}

/** Midnight at the start of `day`, where the reader is. */
export function startOf(day: Day): Date {
  const [y, m, d] = day.split("-").map(Number) as [number, number, number];
  return new Date(y, m - 1, d);
}

/** What to ask the server for. A day more on both sides, because it compares all-day events
 * as if their days were in UTC. */
export function askFor(days: readonly Day[]): { after: string; before: string } {
  const iso = (d: Date): string => d.toISOString().replace(/\.\d+Z$/, "Z");
  return { after: iso(startOf(addDays(days[0]!, -1))), before: iso(startOf(addDays(days[days.length - 1]!, 2))) };
}

/** An event on one of its days. */
export interface Placed {
  event: CalendarEvent;
  day: Day;
  /** It goes with the all-day events: it is one, or it lasts a day or longer. */
  isLong: boolean;
  /** Minutes on the wall clock, from 0 to 1440, within this day. */
  from: number;
  to: number;
  /** It began on an earlier day, or goes on on a later one. */
  before: boolean;
  after: boolean;
}

const minuteOf = (d: Date): number => d.getHours() * 60 + d.getMinutes();

/** The events of each day, all-day ones first and then by start. Every day has a list. */
export function place(events: readonly CalendarEvent[], days: readonly Day[]): Map<Day, Placed[]> {
  const out = new Map<Day, Placed[]>(days.map((d) => [d, []]));
  const first = days[0];
  const last = days[days.length - 1];
  if (first === undefined || last === undefined) return out;
  for (const event of events) {
    let from: Day;
    let to: Day; // the last day it is on
    let start = 0;
    let end = 1440;
    let isLong = true;
    if (event.isAllDay) {
      from = event.start;
      to = event.end > event.start ? addDays(event.end, -1) : event.start;
    } else {
      const a = new Date(event.start);
      const b = new Date(event.end);
      if (Number.isNaN(a.getTime()) || Number.isNaN(b.getTime())) continue;
      from = dayOf(a);
      start = minuteOf(a);
      // Ending at midnight is not being on the next day.
      const lastMoment = b > a ? new Date(b.getTime() - 1) : a;
      to = dayOf(lastMoment);
      end = b > a ? (dayOf(b) === to ? minuteOf(b) : 1440) : start;
      isLong = b.getTime() - a.getTime() >= DAY_MS;
      // The hour that comes twice in autumn can end before it starts, by the clock.
      if (from === to && end < start) end = start;
    }
    for (let day = from < first ? first : from; day <= to && day <= last; day = addDays(day, 1)) {
      out.get(day)?.push({ event, day, isLong, from: day === from ? start : 0, to: day === to ? end : 1440, before: day > from, after: day < to });
    }
  }
  for (const list of out.values()) {
    list.sort((a, b) => Number(b.isLong) - Number(a.isLong) || a.from - b.from || b.to - a.to || (a.event.id < b.event.id ? -1 : 1));
  }
  return out;
}

/** Where a timed event goes in the width of its day. */
export interface Lane {
  placed: Placed;
  lane: number;
  /** How many share the width at that time. */
  of: number;
}

/** Events that overlap go beside each other. `least` is how many minutes the shortest one
 * takes up on screen, so that two short ones don't cover each other. */
export function lanes(list: readonly Placed[], least = 30): Lane[] {
  const out: Lane[] = [];
  let group: Lane[] = [];
  let ends: number[] = [];
  let groupEnd = -1;
  const close = (): void => {
    for (const l of group) l.of = ends.length;
    out.push(...group);
    group = [];
    ends = [];
  };
  for (const placed of [...list].filter((p) => !p.isLong).sort((a, b) => a.from - b.from || b.to - a.to)) {
    if (placed.from >= groupEnd) close();
    let lane = ends.findIndex((e) => e <= placed.from);
    if (lane === -1) lane = ends.length;
    ends[lane] = Math.max(placed.to, placed.from + least);
    groupEnd = Math.max(...ends);
    group.push({ placed, lane, of: 1 });
  }
  close();
  return out;
}

/** The events of the calendars that are shown. */
export function shownEvents(events: readonly CalendarEvent[], calendars: readonly Calendar[]): CalendarEvent[] {
  const hidden = new Set<Id>(calendars.filter((c) => !c.isShown).map((c) => c.id));
  return events.filter((e) => !hidden.has(e.calendarId));
}

/** The moment a time of an invitation means where the reader is: a day begins at midnight. */
function momentOf(time: CalendarTime | null | undefined): Date | null {
  if (!time) return null;
  const d = time.kind === "utc" ? new Date(time.utc ?? "") : time.kind === "date" ? (asDay(time.date ?? undefined) ? startOf(time.date!) : null) : new Date(time.local ?? "");
  return d === null || Number.isNaN(d.getTime()) ? null : d;
}

/** From when to when an invitation is, or null when it can't be told or is over. */
export function inviteSpan(inv: CalendarInvite, now: Date, canceled = false): { from: Date; to: Date } | null {
  if (inv.problem || (!canceled && (inv.method !== "REQUEST" || inv.cancelled))) return null;
  const from = momentOf(inv.start);
  if (from === null) return null;
  const end = momentOf(inv.end);
  // Without an end, a day lasts one day and a time is a moment.
  const to = end !== null && end > from ? end : inv.start?.kind === "date" ? startOf(addDays(inv.start.date!, 1)) : from;
  // Longer than the server answers for: nothing sensible to compare with.
  return to < now || to.getTime() - from.getTime() > 31 * DAY_MS ? null : { from, to };
}

/** What the reader's calendars say about an invitation: the event itself, when it is in one
 * of them, and what they are busy with at that time. Anybody can put the identifier of a real
 * event into an invitation, so it counts only from a verified sender and for the same start.
 * Otherwise the event stays among what they are busy with. */
export function atThatTime(span: { from: Date; to: Date }, inv: Pick<CalendarInvite, "uid" | "verified">, events: readonly CalendarEvent[]): { itself: CalendarEvent | null; busy: CalendarEvent[] } {
  const touches = (e: CalendarEvent): boolean => {
    const from = e.isAllDay ? startOf(e.start) : new Date(e.start);
    const to = e.isAllDay ? startOf(e.end > e.start ? e.end : addDays(e.start, 1)) : new Date(e.end);
    // One that ends when the other begins is no clash, and a moment is within what surrounds it.
    return (from < span.to && to > span.from) || (from >= span.from && from < span.to) || (span.from >= from && span.from < to);
  };
  const there = events.filter(touches);
  const startOfEvent = (e: CalendarEvent): number => (e.isAllDay ? startOf(e.start) : new Date(e.start)).getTime();
  const itself = inv.uid && inv.verified === true ? (there.find((e) => e.uid === inv.uid && startOfEvent(e) === span.from.getTime()) ?? null) : null;
  return { itself, busy: there.filter((e) => !e.isFree && e !== itself) };
}

/** An event as a form has it: days and hours where the reader is. The last day is one of the
 * event's own, and not the one after it. */
export interface EventForm {
  title: string;
  location: string;
  notes: string;
  isAllDay: boolean;
  fromDay: Day;
  fromTime: string;
  toDay: Day;
  toTime: string;
}

const HOUR_MS = 3_600_000;
const timeOf = (d: Date): string => `${pad(d.getHours())}:${pad(d.getMinutes())}`;

function at(day: Day, time: string): Date | null {
  if (asDay(day) === undefined || !/^([01]\d|2[0-3]):[0-5]\d$/.test(time)) return null;
  const d = startOf(day);
  d.setHours(Number(time.slice(0, 2)), Number(time.slice(3)));
  return d;
}

/** A new event on `day`: at the next full hour if that is today, or at nine, for an hour. */
export function newForm(day: Day, now: Date): EventForm {
  const from = day === dayOf(now) ? new Date(now.getFullYear(), now.getMonth(), now.getDate(), now.getHours() + 1) : at(day, "09:00")!;
  const to = new Date(from.getTime() + HOUR_MS);
  return { title: "", location: "", notes: "", isAllDay: false, fromDay: dayOf(from), fromTime: timeOf(from), toDay: dayOf(to), toTime: timeOf(to) };
}

export function formOf(e: CalendarEventDetails): EventForm {
  const words = { title: e.title, location: e.location, notes: e.notes, isAllDay: e.isAllDay };
  if (e.isAllDay) return { ...words, fromDay: e.start, fromTime: "09:00", toDay: e.end > e.start ? addDays(e.end, -1) : e.start, toTime: "10:00" };
  const from = new Date(e.start);
  const to = new Date(e.end);
  return { ...words, fromDay: dayOf(from), fromTime: timeOf(from), toDay: dayOf(to), toTime: timeOf(to) };
}

/** Another start takes the end with it, so the event stays as long as it was. */
export function moveStart(f: EventForm, fromDay: string, fromTime: string): EventForm {
  const next = { ...f, fromDay, fromTime };
  if (f.isAllDay) {
    if (asDay(f.fromDay) === undefined || asDay(fromDay) === undefined || asDay(f.toDay) === undefined) return next;
    return { ...next, toDay: addDays(f.toDay, Math.round((Date.parse(fromDay) - Date.parse(f.fromDay)) / DAY_MS)) };
  }
  const was = at(f.fromDay, f.fromTime);
  const now = at(fromDay, fromTime);
  const to = at(f.toDay, f.toTime);
  if (was === null || now === null || to === null || to < was) return next;
  const end = new Date(now.getTime() + to.getTime() - was.getTime());
  return { ...next, toDay: dayOf(end), toTime: timeOf(end) };
}

const iso = (d: Date): string => d.toISOString().replace(/\.\d+Z$/, "Z");

/** What to send for a form, or what is wrong with it. An event that had no title needs none. */
export function draftOf(f: EventForm, was?: EventForm): { draft: CalendarEventDraft } | { wrong: "title" | "start" | "end" } {
  if (f.title.trim() === "" && (was === undefined || was.title !== f.title)) return { wrong: "title" };
  const words = { title: f.title.trim(), location: f.location.trim(), notes: f.notes.trimEnd() };
  if (f.isAllDay) {
    if (asDay(f.fromDay) === undefined) return { wrong: "start" };
    if (asDay(f.toDay) === undefined || f.toDay < f.fromDay) return { wrong: "end" };
    return { draft: { ...words, isAllDay: true, start: f.fromDay, end: addDays(f.toDay, 1) } };
  }
  const from = at(f.fromDay, f.fromTime);
  const to = at(f.toDay, f.toTime);
  if (from === null) return { wrong: "start" };
  if (to === null || to < from) return { wrong: "end" };
  return { draft: { ...words, isAllDay: false, start: iso(from), end: iso(to) } };
}

const TIMES = ["isAllDay", "fromDay", "fromTime", "toDay", "toTime"] as const;

/** Only what is different in `f` from `was`: a form shows less than an event has, so what
 * nobody touched is not sent. Null when nothing is. */
export function changesOf(was: EventForm, f: EventForm, draft: CalendarEventDraft): Partial<CalendarEventDraft> | null {
  const out: Partial<CalendarEventDraft> = {};
  if (f.title !== was.title) out.title = draft.title;
  if (f.location !== was.location) out.location = draft.location;
  if (f.notes !== was.notes) out.notes = draft.notes;
  if (TIMES.some((k) => f[k] !== was[k])) Object.assign(out, { start: draft.start, end: draft.end, isAllDay: draft.isAllDay });
  return Object.keys(out).length === 0 ? null : out;
}

/** The form after the event changed somewhere else: what the reader touched stays, and the
 * rest is what it is now. */
export function rebase(was: EventForm, f: EventForm, now: EventForm): EventForm {
  const out = { ...now };
  for (const k of ["title", "location", "notes"] as const) if (f[k] !== was[k]) out[k] = f[k];
  if (TIMES.some((k) => f[k] !== was[k])) for (const k of TIMES) Object.assign(out, { [k]: f[k] });
  return out;
}
