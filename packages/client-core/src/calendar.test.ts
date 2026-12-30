// SPDX-License-Identifier: AGPL-3.0-only

// Where events go (#15). The reader is in Berlin, where the clocks change.

import { describe, expect, it } from "vitest";

import { addDays, addMonths, asDay, askFor, atThatTime, changesOf, dayOf, daysOf, draftOf, formOf, inviteSpan, lanes, moveStart, newForm, place, rebase, shownEvents, turn, weekStart } from "./calendar";
import type { Calendar, CalendarEvent, CalendarEventDetails, CalendarInvite, CalendarTime } from "./jmap/types";

// Through globalThis, because this package carries no Node types. dayOf's own test proves
// that the zone took.
(globalThis as unknown as { process: { env: Record<string, string> } }).process.env["TZ"] = "Europe/Berlin";

const event = (start: string, end: string, over: Partial<CalendarEvent> = {}): CalendarEvent => ({
  id: start, calendarId: "C1", uid: start, title: "", location: "", start, end, isAllDay: start.length === 10, isRecurring: false, isFree: false, ...over,
});
const on = (e: CalendarEvent, from: string, count: number): string[] =>
  [...place([e], Array.from({ length: count }, (_, i) => addDays(from, i))).entries()].flatMap(([day, l]) =>
    l.map((p) => `${day.slice(5)} ${p.isLong ? "long" : `${p.from}-${p.to}`}${p.before ? " <" : ""}${p.after ? " >" : ""}`));

describe("days", () => {
  it("counts days through both changes of the clocks", () => {
    expect(dayOf(new Date("2026-03-28T23:30:00Z"))).toBe("2026-03-29");
    expect(addDays("2026-03-28", 2)).toBe("2026-03-30");
    expect(addDays("2026-10-24", 2)).toBe("2026-10-26");
    expect(addDays("2026-12-31", 1)).toBe("2027-01-01");
  });

  it("starts weeks where the reader's weeks start", () => {
    expect(weekStart("2026-03-29", 1)).toBe("2026-03-23");
    expect(weekStart("2026-03-29", 7)).toBe("2026-03-29");
    expect(weekStart("2026-03-28", 6)).toBe("2026-03-28");
  });

  it("stays in the month it goes to", () => {
    expect(addMonths("2026-01-31", 1)).toBe("2026-02-28");
    expect(addMonths("2028-01-31", 1)).toBe("2028-02-29");
    expect(addMonths("2026-01-31", -1)).toBe("2025-12-31");
    expect(addMonths("2026-12-05", 1)).toBe("2027-01-05");
  });

  it("knows the days of each view", () => {
    const month = daysOf("month", "2026-03-15", 1);
    expect([month[0], month[month.length - 1], month.length]).toEqual(["2026-02-23", "2026-04-05", 42]);
    expect(daysOf("month", "2027-02-10", 1)).toHaveLength(28); // starts on a Monday and has 28 days
    expect(daysOf("week", "2026-03-29", 1)).toEqual(["2026-03-23", "2026-03-24", "2026-03-25", "2026-03-26", "2026-03-27", "2026-03-28", "2026-03-29"]);
    expect(daysOf("agenda", "2026-03-29", 1)).toHaveLength(30);
    expect([turn("month", "2026-03-31", 1), turn("week", "2026-03-29", -1), turn("agenda", "2026-03-01", 1)]).toEqual(["2026-04-30", "2026-03-22", "2026-03-31"]);
  });

  it("takes only real days from an address", () => {
    expect(asDay("2026-02-28")).toBe("2026-02-28");
    for (const s of [undefined, "", "2026-02-30", "2026-13-01", "9999-01-01", "2026-2-1", "today"]) expect(asDay(s), String(s)).toBeUndefined();
  });

  it("asks for a day more on both sides", () => {
    expect(askFor(["2026-03-28", "2026-03-29"])).toEqual({ after: "2026-03-26T23:00:00Z", before: "2026-03-30T22:00:00Z" });
    // Even the longest view stays under the server's 100 days.
    const { after, before } = askFor(daysOf("month", "2026-08-01", 1));
    expect((Date.parse(before) - Date.parse(after)) / 86_400_000).toBeLessThan(100);
  });
});

describe("events on their days", () => {
  it("puts each kind where it belongs", () => {
    expect(on(event("2026-03-02T08:00:00Z", "2026-03-02T09:30:00Z"), "2026-03-01", 4)).toEqual(["03-02 540-630"]);
    expect(on(event("2026-03-02", "2026-03-03"), "2026-03-01", 4)).toEqual(["03-02 long"]);
    expect(on(event("2026-02-27", "2026-03-03"), "2026-03-01", 4)).toEqual(["03-01 long < >", "03-02 long <"]);
    // A day with no end, and one that ends before it starts.
    expect(on(event("2026-03-02", "2026-03-02"), "2026-03-01", 4)).toEqual(["03-02 long"]);
    expect(on(event("2026-03-02T08:00:00Z", "2026-03-02T08:00:00Z"), "2026-03-01", 4)).toEqual(["03-02 540-540"]);
    expect(on(event("2026-03-02T08:00:00Z", "2026-03-01T08:00:00Z"), "2026-03-01", 4)).toEqual(["03-02 540-540"]);
  });

  it("splits a night over two days, and ends at midnight", () => {
    expect(on(event("2026-03-02T21:00:00Z", "2026-03-03T01:00:00Z"), "2026-03-01", 4)).toEqual(["03-02 1320-1440 >", "03-03 0-120 <"]);
    expect(on(event("2026-03-02T21:00:00Z", "2026-03-02T23:00:00Z"), "2026-03-01", 4)).toEqual(["03-02 1320-1440"]);
    expect(on(event("2026-03-02T08:00:00Z", "2026-03-04T09:00:00Z"), "2026-03-01", 4)).toEqual(["03-02 long >", "03-03 long < >", "03-04 long <"]);
  });

  it("goes by the clock on the wall when the clocks change", () => {
    expect(on(event("2026-03-29T07:00:00Z", "2026-03-29T08:00:00Z"), "2026-03-29", 1)).toEqual(["03-29 540-600"]);
    // From 2:30 summer time to 2:10 winter time.
    expect(on(event("2026-10-25T00:30:00Z", "2026-10-25T01:10:00Z"), "2026-10-25", 1)).toEqual(["10-25 150-150"]);
  });

  it("leaves out what it can't read, and orders the rest", () => {
    const day = place(
      [event("2026-03-02T10:00:00Z", "2026-03-02T11:00:00Z"), event("nonsense", "nonsense", { isAllDay: false }), event("2026-03-02T08:00:00Z", "2026-03-02T09:00:00Z"), event("2026-03-02", "2026-03-03")],
      ["2026-03-02"],
    ).get("2026-03-02")!;
    expect(day.map((p) => p.event.start)).toEqual(["2026-03-02", "2026-03-02T08:00:00Z", "2026-03-02T10:00:00Z"]);
    expect(place([], [])).toEqual(new Map());
  });

  it("doesn't take long over an event of thousands of years", () => {
    expect(on(event("0001-01-01", "9999-12-31"), "2026-03-01", 2)).toEqual(["03-01 long < >", "03-02 long < >"]);
  });
});

describe("events that overlap", () => {
  const at = (h: number, len: number): CalendarEvent => event(new Date(Date.UTC(2026, 2, 2, h - 1)).toISOString(), new Date(Date.UTC(2026, 2, 2, h - 1, len)).toISOString());
  const laid = (...events: CalendarEvent[]): string[] => lanes(place(events, ["2026-03-02"]).get("2026-03-02")!).map((l) => `${l.placed.from / 60} ${l.lane + 1}/${l.of}`);

  it("shares the width only among those that do", () => {
    expect(laid(at(9, 60), at(10, 60))).toEqual(["9 1/1", "10 1/1"]);
    expect(laid(at(9, 120), at(10, 60), at(11, 60), at(15, 60))).toEqual(["9 1/2", "10 2/2", "11 1/1", "15 1/1"]);
    expect(laid(at(9, 180), at(10, 60), at(11, 60))).toEqual(["9 1/2", "10 2/2", "11 2/2"]);
  });

  it("gives a short one room", () => {
    expect(laid(at(9, 0), at(9, 0))).toEqual(["9 1/2", "9 2/2"]);
  });

  it("leaves the all-day ones out", () => {
    expect(laid(event("2026-03-02", "2026-03-03"), at(9, 60))).toEqual(["9 1/1"]);
  });
});

it("shows the events of a calendar until it is hidden", () => {
  const calendars = [{ id: "C1", isShown: false }, { id: "C2", isShown: true }] as Calendar[];
  const events = [event("2026-03-01", "2026-03-02"), event("2026-03-02", "2026-03-03", { calendarId: "C2" }), event("2026-03-03", "2026-03-04", { calendarId: "new" })];
  expect(shownEvents(events, calendars).map((e) => e.calendarId)).toEqual(["C2", "new"]);
});

describe("an invitation and the calendar", () => {
  const time = (over: Partial<CalendarTime>): CalendarTime => ({ kind: "utc", utc: null, date: null, local: null, timeZone: null, ...over });
  const invite = (start: CalendarTime | null, end: CalendarTime | null, over: Partial<CalendarInvite> = {}): CalendarInvite => ({ problem: null, method: "REQUEST", start, end, ...over });
  const now = new Date("2026-03-01T00:00:00Z");
  const iso = (inv: CalendarInvite): string[] | null => {
    const s = inviteSpan(inv, now);
    return s && [s.from.toISOString(), s.to.toISOString()];
  };

  it("knows from when to when it is", () => {
    const nine = time({ utc: "2026-03-24T09:00:00Z" });
    expect(iso(invite(nine, time({ utc: "2026-03-24T10:00:00Z" })))).toEqual(["2026-03-24T09:00:00.000Z", "2026-03-24T10:00:00.000Z"]);
    expect(iso(invite(nine, null))).toEqual(["2026-03-24T09:00:00.000Z", "2026-03-24T09:00:00.000Z"]);
    expect(iso(invite(time({ kind: "floating", local: "2026-03-24T09:00:00" }), null))?.[0]).toBe("2026-03-24T08:00:00.000Z");
    // The day the clocks change has 23 hours.
    expect(iso(invite(time({ kind: "date", date: "2026-03-29" }), null))).toEqual(["2026-03-28T23:00:00.000Z", "2026-03-29T22:00:00.000Z"]);
  });

  it("says nothing about what is over, called off, endless or unreadable", () => {
    const at = time({ utc: "2026-03-24T09:00:00Z" });
    expect(iso(invite(time({ utc: "2026-02-01T09:00:00Z" }), null))).toBeNull();
    expect(iso(invite(at, null, { cancelled: true }))).toBeNull();
    // Where one that was called off is asked for, it has a time.
    expect(inviteSpan(invite(at, null, { cancelled: true, method: "CANCEL" }), now, true)?.from.toISOString()).toBe("2026-03-24T09:00:00.000Z");
    expect(iso(invite(at, null, { method: "REPLY" }))).toBeNull();
    expect(iso(invite(at, time({ utc: "2099-01-01T00:00:00Z" })))).toBeNull();
    expect(iso(invite(null, null))).toBeNull();
    expect(iso(invite(time({ utc: "soon" }), null))).toBeNull();
  });

  it("finds what the reader is busy with, and the event itself", () => {
    const span = { from: new Date("2026-03-24T09:00:00Z"), to: new Date("2026-03-24T10:00:00Z") };
    const all = [
      event("2026-03-24T08:00:00Z", "2026-03-24T09:00:00Z", { title: "before" }),
      event("2026-03-24T10:00:00Z", "2026-03-24T11:00:00Z", { title: "after" }),
      event("2026-03-24T09:30:00Z", "2026-03-24T12:00:00Z", { title: "over" }),
      event("2026-03-24T09:15:00Z", "2026-03-24T09:15:00Z", { title: "a moment" }),
      event("2026-03-24T09:00:00Z", "2026-03-24T10:00:00Z", { title: "itself", uid: "u1" }),
      event("2026-03-24", "2026-03-25", { title: "day" }),
      event("2026-03-24", "2026-03-25", { title: "free", isFree: true }),
      event("2026-03-25", "2026-03-26", { title: "tomorrow" }),
    ];
    const got = atThatTime(span, { uid: "u1", verified: true }, all);
    expect(got.itself?.title).toBe("itself");
    expect(got.busy.map((e) => e.title)).toEqual(["over", "a moment", "day"]);
    // The same identifier from somebody else, or at another time, hides nothing.
    const later = { from: new Date("2026-03-24T09:30:00Z"), to: span.to };
    for (const [when, inv] of [[span, { uid: "u1", verified: false }], [span, { uid: "u1" }], [span, { uid: null, verified: true }], [later, { uid: "u1", verified: true }]] as const) {
      const other = atThatTime(when, inv, all);
      expect(other.itself).toBeNull();
      expect(other.busy.map((e) => e.title)).toContain("itself");
    }
    // A meeting without an end still falls into what is going on.
    expect(atThatTime({ from: span.from, to: span.from }, { uid: "u1", verified: true }, [event("2026-03-24T08:30:00Z", "2026-03-24T09:30:00Z", { title: "on" }), all[0]!]).busy.map((e) => e.title)).toEqual(["on"]);
  });
});

describe("the form of an event", () => {
  const details = (over: Partial<CalendarEventDetails> = {}): CalendarEventDetails => ({
    id: "E", calendarId: "C", uid: "u", title: "Lunch", location: "", notes: "", start: "2026-03-28T11:00:00Z", end: "2026-03-28T12:30:00Z", isAllDay: false,
    isRecurring: false, isFree: false, organizer: null, guests: [], guestsOmitted: 0, version: "v", cannotChangeReason: null, cannotDeleteReason: null, ...over,
  });

  it("starts at the next hour today, and at nine on another day", () => {
    expect(newForm("2026-03-24", new Date("2026-03-24T10:20:00Z"))).toMatchObject({ fromDay: "2026-03-24", fromTime: "12:00", toDay: "2026-03-24", toTime: "13:00" });
    expect(newForm("2026-03-24", new Date("2026-03-24T22:20:00Z"))).toMatchObject({ fromDay: "2026-03-25", fromTime: "00:00", toTime: "01:00" });
    expect(newForm("2026-03-25", new Date("2026-03-24T10:20:00Z"))).toMatchObject({ fromDay: "2026-03-25", fromTime: "09:00", toTime: "10:00" });
  });

  it("sends back what it was given", () => {
    for (const e of [details(), details({ start: "2026-03-29T00:30:00Z", end: "2026-03-29T01:30:00Z" }), details({ isAllDay: true, start: "2026-03-28", end: "2026-03-30" }), details({ isAllDay: true, start: "2026-03-28", end: "2026-03-28" })]) {
      const f = formOf(e);
      const made = draftOf(f);
      if (!("draft" in made)) throw new Error(made.wrong);
      expect(made.draft).toMatchObject({ start: e.start, end: e.isAllDay && e.end === e.start ? "2026-03-29" : e.end, isAllDay: e.isAllDay });
      expect(changesOf(f, f, made.draft)).toBeNull();
    }
    expect(formOf(details({ isAllDay: true, start: "2026-03-28", end: "2026-03-30" }))).toMatchObject({ fromDay: "2026-03-28", toDay: "2026-03-29" });
  });

  it("keeps the length when the start moves, also over the night the clocks change", () => {
    const f = formOf(details());
    expect(moveStart(f, "2026-03-28", "14:00")).toMatchObject({ fromTime: "14:00", toDay: "2026-03-28", toTime: "15:30" });
    expect(moveStart(f, "2026-03-28", "23:30")).toMatchObject({ toDay: "2026-03-29", toTime: "01:00" });
    expect(moveStart(f, "2026-03-29", "01:30")).toMatchObject({ toDay: "2026-03-29", toTime: "04:00" });
    expect(moveStart(formOf(details({ isAllDay: true, start: "2026-03-28", end: "2026-03-30" })), "2026-04-01", "")).toMatchObject({ fromDay: "2026-04-01", toDay: "2026-04-02" });
    // While a field is being typed the rest stays.
    expect(moveStart(f, "", "12:00")).toMatchObject({ fromDay: "", toDay: "2026-03-28", toTime: "13:30" });
  });

  it("says what is wrong", () => {
    const f = { ...newForm("2026-03-25", new Date("2026-03-24T10:20:00Z")), title: "x" };
    for (const [over, wrong] of [[{ title: " " }, "title"], [{ fromDay: "" }, "start"], [{ fromTime: "9" }, "start"], [{ toTime: "" }, "end"], [{ toTime: "08:59" }, "end"], [{ isAllDay: true, toDay: "2026-03-24" }, "end"]] as const)
      expect(draftOf({ ...f, ...over })).toEqual({ wrong });
    expect(draftOf({ ...f, title: "" }, { ...f, title: "" })).toHaveProperty("draft");
    expect(draftOf({ ...f, title: "" }, f)).toEqual({ wrong: "title" });
    expect(draftOf({ ...f, toTime: "09:00" })).toHaveProperty("draft");
    expect(draftOf({ ...f, isAllDay: true })).toMatchObject({ draft: { start: "2026-03-25", end: "2026-03-26" } });
  });

  it("sends only what was touched, and keeps that when the event changed elsewhere", () => {
    const was = formOf(details());
    const f = { ...was, notes: "Mine", toTime: "14:00" };
    const made = draftOf(f);
    if (!("draft" in made)) throw new Error();
    expect(changesOf(was, f, made.draft)).toEqual({ notes: "Mine", start: "2026-03-28T11:00:00Z", end: "2026-03-28T13:00:00Z", isAllDay: false });
    const theirs = formOf(details({ title: "Brunch", notes: "Theirs", start: "2026-03-28T09:00:00Z" }));
    expect(rebase(was, f, theirs)).toEqual({ ...theirs, notes: "Mine", fromTime: "12:00", toTime: "14:00" });
    expect(rebase(was, { ...was, notes: "Mine" }, theirs)).toEqual({ ...theirs, notes: "Mine" });
  });
});
