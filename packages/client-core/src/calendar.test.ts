// SPDX-License-Identifier: AGPL-3.0-only

// Where events go (#15). The reader is in Berlin, where the clocks change.

import { describe, expect, it } from "vitest";

import { addDays, addMonths, asDay, askFor, dayOf, daysOf, lanes, place, shownEvents, turn, weekStart } from "./calendar";
import type { Calendar, CalendarEvent } from "./jmap/types";

// Through globalThis, because this package carries no Node types. dayOf's own test proves
// that the zone took.
(globalThis as unknown as { process: { env: Record<string, string> } }).process.env["TZ"] = "Europe/Berlin";

const event = (start: string, end: string, over: Partial<CalendarEvent> = {}): CalendarEvent => ({
  id: start, calendarId: "C1", title: "", location: "", start, end, isAllDay: start.length === 10, isRecurring: false, isFree: false, ...over,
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
