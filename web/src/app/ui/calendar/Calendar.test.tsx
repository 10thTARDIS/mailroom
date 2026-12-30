// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE CALENDAR PAGE (#15), rendered for real against a fake server. The reader is in Berlin
// on March 24, 2026, and the clocks change that Sunday.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useSyncExternalStore } from "react";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Calendar, CalendarAccount, CalendarEvent, CalendarEventDetails, CalendarEventDraft, CalendarWindow, SetError } from "@mailroom/client-core/jmap";
import { MailStore } from "@mailroom/client-core/sync";
import { settle } from "../../../testing/settle";
import { axeViolations } from "../settings/apikeys/axe.testdata";

vi.hoisted(() => {
  (globalThis as unknown as { process: { env: Record<string, string> } }).process.env["TZ"] = "Europe/Berlin";
});

const store = new MailStore(null);
const pushToast = vi.fn();
let calendars: Calendar[] = [];
let accounts: CalendarAccount[] = [];
let answer: CalendarWindow | null = null;
let more: Partial<CalendarEventDetails> | null = {};
const writes = {
  calendarEvent: vi.fn(async (id: string, _zone: string): Promise<CalendarEventDetails | null> => {
    const e = answer?.list.find((x) => x.id === id);
    return e && more ? { ...e, notes: "", organizer: null, guests: [], guestsOmitted: 0, version: "v1", cannotChangeReason: null, cannotDeleteReason: null, ...more } : null;
  }),
  addCalendarEvent: vi.fn(async (_c: string, _key: string, _d: CalendarEventDraft): Promise<SetError | null> => null),
  changeCalendarEvent: vi.fn(async (_id: string, _v: string, _p: Partial<CalendarEventDraft>, _z: string): Promise<SetError | null> => null),
  removeCalendarEvent: vi.fn(async (_id: string): Promise<SetError | null> => null),
};
const client = {
  calendarsCapability: vi.fn((): object | null => ({})),
  calendars: vi.fn(async () => ({ accounts, calendars })),
  calendarEvents: vi.fn(async (_after: string, _before: string, _zone: string) => answer),
  updateCalendar: vi.fn(async (id: string, patch: { isShown?: boolean }): Promise<SetError | null> => {
    calendars = calendars.map((c) => (c.id === id ? { ...c, ...patch } : c));
    return null;
  }),
};
const app = { client: { ...client, ...writes }, pushToast };
vi.mock("../../state", () => ({ useApp: () => app, useMailState: () => useSyncExternalStore(store.subscribe, store.getState) }));

import { CalendarRoute } from "../routes/CalendarRoute";
import { BesideInbox } from "./BesideInbox";

const calendar = (over: Partial<Calendar>): Calendar => ({
  id: "C1", calendarAccountId: "A1", name: "Home", color: "#ffee00", syncEnabled: true, isShown: true, isReadOnly: false,
  state: "ok", stateDetail: "", unreadableEvents: 0, lastSyncedAt: null, ...over,
});
const event = (id: string, title: string, start: string, end: string, over: Partial<CalendarEvent> = {}): CalendarEvent => ({
  id, calendarId: "C1", uid: id, title, location: "", start, end, isAllDay: start.length === 10, isRecurring: false, isFree: false, ...over,
});
const EVENTS = [
  event("E1", "Dentist", "2026-03-24T09:30:00Z", "2026-03-24T10:30:00Z", { location: "Example Street 12" }),
  event("E2", "Review", "2026-03-24T09:00:00Z", "2026-03-24T11:00:00Z", { calendarId: "C2", isRecurring: true }),
  event("E3", "Trip", "2026-03-26", "2026-03-28", { isFree: true }),
  event("E4", "", "2026-03-24T15:00:00Z", "2026-03-24T15:00:00Z"),
  event("E5", "<b>Walk</b>", "2026-03-24T17:00:00Z", "2026-03-24T18:00:00Z"),
];

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"], now: new Date("2026-03-24T10:20:00Z") });
  vi.clearAllMocks();
  vi.spyOn(navigator, "language", "get").mockReturnValue("en-GB");
  localStorage.clear();
  store.setSession({ capabilities: {} } as never, "acct");
  accounts = [{ id: "A1" } as CalendarAccount];
  calendars = [calendar({}), calendar({ id: "C2", name: "Work", color: null }), calendar({ id: "C3", name: "Off", syncEnabled: false })];
  more = {};
  answer = { calendarState: "1", list: EVENTS, incompleteCalendarIds: [] };
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
  window.location.hash = "";
  vi.useRealTimers();
});

async function show(hash: string): Promise<void> {
  window.location.hash = hash;
  window.dispatchEvent(new HashChangeEvent("hashchange"));
  flushSync(() => root.render(<CalendarRoute />));
  await settle();
  await settle();
}
const text = (): string => host.textContent ?? "";
const words = (e: Element | null | undefined): string => (e?.textContent ?? "").replace(/\s+/g, " ").trim();
const events = (within: ParentNode = host): string[] => [...within.querySelectorAll(".cal-event")].map(words);
const open = (title: string): HTMLButtonElement => {
  const b = [...host.querySelectorAll<HTMLButtonElement>(".cal-event")].find((e) => e.textContent?.includes(title));
  if (!b) throw new Error(`no event ${title} in ${text()}`);
  b.focus();
  flushSync(() => b.click());
  return b;
};

describe("the calendar page", () => {
  it("shows the week of today, each event on its day", async () => {
    await show("#/calendar");
    expect(words(host.querySelector("h1"))).toBe("Calendar: March 23 – 29, 2026");
    const columns = [...host.querySelectorAll(".cal-column")];
    expect(columns.map((c) => events(c).length)).toEqual([0, 4, 0, 0, 0, 0, 0]);
    expect(events(columns[1]!)).toEqual(["Review 10:00–12:00", "Dentist 10:30–11:30", "(no title) 16:00", "<b>Walk</b> 18:00–19:00"]);
    expect([...host.querySelectorAll(".cal-week-head")].map((h) => events(h).length)).toEqual([0, 0, 0, 1, 1, 0, 0]);
    expect(host.querySelector("[aria-current=date]")?.textContent).toBe("Tue 24, March, 4 events");
    // Those that overlap share the width.
    const [review, dentist] = [...columns[1]!.querySelectorAll("li")];
    expect([review!.style.inlineSize, dentist!.style.inlineSize, dentist!.style.insetInlineStart]).toEqual(["50%", "50%", "50%"]);
    expect(client.calendarEvents).toHaveBeenCalledWith("2026-03-21T23:00:00Z", "2026-03-30T22:00:00Z", "Europe/Berlin");
    expect(await axeViolations(host)).toEqual([]);
  });

  it("starts the week where the reader's weeks start", async () => {
    vi.spyOn(navigator, "language", "get").mockReturnValue("en-US");
    await show("#/calendar/week");
    expect(words(host.querySelector("h1"))).toBe("Calendar: March 22 – 28, 2026");
  });

  it("shows a month, and the chosen day beside it", async () => {
    await show("#/calendar/month/2026-03-26");
    expect(host.querySelectorAll(".cal-month td")).toHaveLength(42);
    expect(words(host.querySelector(".cal-more"))).toBe("2 more");
    expect(words(host.querySelector(".cal-chosen"))).toBe("Thursday, March 26All day Trip");
    expect(await axeViolations(host)).toEqual([]);
    await show("#/calendar/month/2026-03-24");
    expect(events(host.querySelector(".cal-chosen")!)).toHaveLength(4);
  });

  it("shows an agenda without the empty days, and remembers it", async () => {
    await show("#/calendar/agenda");
    expect([...host.querySelectorAll(".cal-agenda h2")].map(words)).toEqual(["Today, Tuesday, March 24", "Thursday, March 26", "Friday, March 27"]);
    expect(text()).toContain("10:30–11:30 Dentist Example Street 12");
    expect(await axeViolations(host)).toEqual([]);
    await show("#/calendar");
    expect(host.querySelector(".cal-agenda")).not.toBeNull();
  });

  it("opens an event and gives the focus back", async () => {
    await show("#/calendar/week");
    const button = open("Dentist");
    const details = host.querySelector<HTMLElement>(".cal-details")!;
    expect(document.activeElement).toBe(details);
    expect(words(details)).toContain("Tue, March 24, 2026, 10:30–11:30");
    expect(words(details)).toContain("Example Street 12");
    expect(await axeViolations(host)).toEqual([]);
    flushSync(() => details.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    expect(host.querySelector(".cal-details")).toBeNull();
    expect(document.activeElement).toBe(button);
    open("Review");
    expect(words(host.querySelector(".cal-details"))).toContain("Repeats");
    open("Trip");
    expect(words(host.querySelector(".cal-details"))).toContain("Thu, March 26, 2026 to Fri, March 27, 2026");
    expect(words(host.querySelector(".cal-details"))).toContain("Doesn't make you busy");
  });

  it("shows markup in a title as text", async () => {
    await show("#/calendar/week");
    expect(host.querySelector("b")).toBeNull();
  });

  it("hides a calendar, and doesn't ask again for its events", async () => {
    await show("#/calendar/week");
    const boxes = [...host.querySelectorAll<HTMLInputElement>(".cal-calendar input")];
    expect(boxes.map((b) => b.getAttribute("aria-label"))).toEqual(["Show Home", "Show Work"]);
    flushSync(() => boxes[1]!.click());
    await settle();
    await settle();
    expect(client.updateCalendar).toHaveBeenCalledWith("C2", { isShown: false });
    expect(text()).not.toContain("Review");
    expect(text()).toContain("Dentist");
    expect(client.calendarEvents).toHaveBeenCalledTimes(1);
  });

  it("names the calendars that are not whole or not up to date", async () => {
    answer = { ...answer!, incompleteCalendarIds: ["C2"] };
    calendars = [calendar({ state: "error" }), calendar({ id: "C2", name: "Work" })];
    await show("#/calendar/week");
    const said = [...host.querySelectorAll(".banner")].map(words);
    expect(said[0]).toContain("missing from Work:");
    expect(said[1]).toContain("Home is not up to date.");
  });

  it("says what to do when there is nothing to show", async () => {
    calendars = [calendar({ syncEnabled: false })];
    await show("#/calendar/week");
    expect(text()).toContain("None of your calendars is syncing yet");
    expect(host.querySelector<HTMLAnchorElement>("a.button-primary")?.getAttribute("href")).toBe("#/settings/calendars");
    flushSync(() => root.unmount());
    root = createRoot(host);
    accounts = [];
    calendars = [];
    await show("#/calendar/week");
    expect(text()).toContain("No calendar is connected yet");
  });

  it("reads again when a calendar changed, and keeps the events when that fails", async () => {
    await show("#/calendar/week");
    answer = null;
    store.calendarsChanged();
    await settle();
    await settle();
    expect(client.calendarEvents).toHaveBeenCalledTimes(2);
    expect(text()).toContain("Dentist");
    // Other days have no answer to keep.
    await show("#/calendar/week/2026-04-10");
    expect(host.querySelector("[role=alert]")?.textContent).toContain("couldn't read your calendars");
    expect(text()).not.toContain("Dentist");
    answer = { calendarState: "2", list: [], incompleteCalendarIds: [] };
    const again = [...host.querySelectorAll("button")].find((b) => b.textContent === "Try again")!;
    flushSync(() => again.click());
    await settle();
    await settle();
    expect(host.querySelectorAll(".cal-column")).toHaveLength(7);
  });

  it("takes nothing but a color for a color", async () => {
    calendars = [calendar({ color: "url(https://example.com/x)" })];
    await show("#/calendar/week");
    expect([...host.querySelectorAll("[style]")].map((e) => e.getAttribute("style")).join()).not.toContain("example.com/x");
  });
});

describe("writing events", () => {
  const button = (name: string, within: ParentNode = host): HTMLButtonElement => {
    const b = [...within.querySelectorAll("button")].find((x) => x.textContent === name);
    if (!b) throw new Error(`no button ${name} in ${text()}`);
    return b;
  };
  const click = async (name: string): Promise<void> => {
    flushSync(() => button(name).click());
    await settle();
    await settle();
  };
  const field = (label: string): HTMLInputElement => {
    const labeled = host.querySelector<HTMLInputElement>(`.cal-form [aria-label="${label}"]`) ?? [...host.querySelectorAll(".cal-form label")].find((l) => l.querySelector("span")?.textContent === label)?.querySelector<HTMLInputElement>("input, textarea, select");
    if (!labeled) throw new Error(`no field ${label}`);
    return labeled;
  };
  const type = (label: string, value: string): void => {
    const el = field(label);
    const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : el instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
    flushSync(() => el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? "change" : "input", { bubbles: true })));
  };

  it("adds an event on the chosen day, and remembers the calendar", async () => {
    // As in a page without https.
    vi.stubGlobal("crypto", { getRandomValues: crypto.getRandomValues.bind(crypto) });
    await show("#/calendar/week/2026-03-26");
    await click("New event");
    expect(document.activeElement).toBe(field("Title"));
    expect([field("First day").value, field("Start time").value, field("End time").value]).toEqual(["2026-03-26", "09:00", "10:00"]);
    expect(await axeViolations(host)).toEqual([]);
    await click("Save");
    expect(host.querySelector("[role=alert]")?.textContent).toBe("Give the event a title.");
    expect(writes.addCalendarEvent).not.toHaveBeenCalled();
    type("Title", "Lunch");
    type("Start time", "12:00");
    type("Notes", "Bring cake");
    type("Calendar", "C2");
    await click("Save");
    expect(writes.addCalendarEvent.mock.calls[0]).toEqual(["C2", expect.stringMatching(/^[0-9a-f]{32}$/), { title: "Lunch", location: "", notes: "Bring cake", start: "2026-03-26T11:00:00Z", end: "2026-03-26T12:00:00Z", isAllDay: false }]);
    expect(host.querySelector(".cal-form")).toBeNull();
    expect(document.activeElement).toBe(button("New event"));
    expect(client.calendarEvents).toHaveBeenCalledTimes(2);
    await click("New event");
    expect(field("Calendar").value).toBe("C2");
    vi.unstubAllGlobals();
  });

  it("keeps what was typed when there was no answer, and sends it again as the same one", async () => {
    await show("#/calendar/week");
    await click("New event");
    type("Title", "Lunch");
    writes.addCalendarEvent.mockResolvedValueOnce({ type: "transport", description: "x" });
    await click("Save");
    expect(host.querySelector("[role=alert]")?.textContent).toContain("no answer");
    expect(field("Title").value).toBe("Lunch");
    // One key doesn't throw it away.
    flushSync(() => field("Title").dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    await click("Save");
    const [a, b] = writes.addCalendarEvent.mock.calls;
    expect(a![1]).toBe(b![1]);
    expect(host.querySelector(".cal-form")).toBeNull();
  });

  it("goes to the day of an event that is not on the page", async () => {
    await show("#/calendar/week");
    await click("New event");
    type("Title", "Later");
    type("First day", "2026-05-04");
    await click("Save");
    expect(window.location.hash).toBe("#/calendar/week/2026-05-04");
  });

  it("offers nothing where no calendar can be changed", async () => {
    calendars = [calendar({ isReadOnly: true })];
    await show("#/calendar/week");
    expect(text()).not.toContain("New event");
  });

  it("changes only what was touched", async () => {
    more = { notes: "Two\nlines", version: "v7" };
    await show("#/calendar/week");
    open("Dentist");
    await settle();
    expect(host.querySelector(".cal-notes")?.textContent).toBe("Two\nlines");
    await click("Change");
    type("Title", "Doctor");
    await click("Save");
    expect(writes.changeCalendarEvent).toHaveBeenCalledWith("E1", "v7", { title: "Doctor" }, "Europe/Berlin");
    expect(host.querySelector(".cal-form")).toBeNull();
    await click("Change");
    await click("Save");
    expect(writes.changeCalendarEvent).toHaveBeenCalledTimes(1);
  });

  it("says when the event changed elsewhere, and keeps what was typed", async () => {
    await show("#/calendar/week");
    open("Dentist");
    await settle();
    await click("Change");
    type("Notes", "Mine");
    writes.changeCalendarEvent.mockResolvedValueOnce({ type: "validationFailed", reason: "changed" });
    more = { version: "v2", location: "New street", notes: "Theirs" };
    await click("Save");
    expect(host.querySelector("[role=alert]")?.textContent).toContain("changed somewhere else");
    expect([field("Notes").value, field("Where").value]).toEqual(["Mine", "New street"]);
    await click("Save");
    expect(writes.changeCalendarEvent).toHaveBeenLastCalledWith("E1", "v2", { notes: "Mine" }, "Europe/Berlin");
  });

  it("asks before it deletes", async () => {
    await show("#/calendar/week");
    const from = open("Dentist");
    await settle();
    await click("Delete");
    expect(writes.removeCalendarEvent).not.toHaveBeenCalled();
    expect(text()).toContain("It is deleted from Home");
    expect(await axeViolations(host)).toEqual([]);
    await click("Cancel");
    await click("Delete");
    writes.removeCalendarEvent.mockResolvedValueOnce({ type: "validationFailed", reason: "changed" });
    await click("Delete");
    expect(host.querySelector("[role=alert]")?.textContent).toContain("was not deleted");
    await click("Delete");
    await click("Delete");
    expect(writes.removeCalendarEvent).toHaveBeenCalledTimes(2);
    expect(host.querySelector(".cal-details")).toBeNull();
    expect(document.activeElement).toBe(from);
  });

  it("says why an event can't be changed, and shows its guests as text", async () => {
    more = { cannotChangeReason: "guests", cannotDeleteReason: "guests", guests: [{ name: "<i>Bob</i>", email: "bob@example.com", partstat: "ACCEPTED" }, { name: null, email: "x@example.com", partstat: "ODD" }], guestsOmitted: 2 };
    await show("#/calendar/week");
    open("Dentist");
    await settle();
    expect(words(host.querySelector(".cal-guests"))).toBe("<i>Bob</i> <bob@example.com> — acceptedx@example.com — no answer yetand 2 more");
    expect(text()).toContain("This event has guests");
    expect([...host.querySelectorAll(".cal-details button")].map(words)).toEqual(["Close"]);
    more = null;
    open("Review");
    await settle();
    expect(host.querySelector("[role=alert]")?.textContent).toContain("couldn't read the rest");
  });
});

describe("the coming days beside the Inbox", () => {
  let wide = true;
  beforeEach(() => {
    wide = true;
    vi.stubGlobal("matchMedia", () => ({ matches: wide, addEventListener: () => {}, removeEventListener: () => {} }));
  });
  afterEach(() => vi.unstubAllGlobals());
  const render = async (covered = false): Promise<void> => {
    flushSync(() => root.render(<BesideInbox covered={covered} />));
    await settle();
    await settle();
  };

  it("has the next seven days, and opens an event", async () => {
    await render();
    expect([...host.querySelectorAll("h2")].map(words)).toEqual(["Today, Tuesday, March 24", "Thursday, March 26", "Friday, March 27"]);
    expect(client.calendarEvents).toHaveBeenCalledWith("2026-03-22T23:00:00Z", "2026-03-31T22:00:00Z", "Europe/Berlin");
    open("Dentist");
    expect(words(host.querySelector(".cal-details"))).toContain("Example Street 12");
    expect(await axeViolations(host)).toEqual([]);
  });

  it("asks for nothing where it isn't shown", async () => {
    await render(true);
    wide = false;
    flushSync(() => root.unmount());
    root = createRoot(host);
    await render();
    expect(host.childNodes).toHaveLength(0);
    expect(client.calendars).not.toHaveBeenCalled();
    wide = true;
    calendars = [];
    flushSync(() => root.unmount());
    root = createRoot(host);
    await render();
    expect(host.childNodes).toHaveLength(0);
    expect(client.calendarEvents).not.toHaveBeenCalled();
  });

  it("stays hidden on this device until it is wanted again", async () => {
    await render();
    flushSync(() => host.querySelector<HTMLButtonElement>(".cal-beside-head button")!.click());
    expect(host.childNodes).toHaveLength(0);
    flushSync(() => root.unmount());
    root = createRoot(host);
    await render();
    expect(host.childNodes).toHaveLength(0);
    await show("#/calendar/week");
    const box = host.querySelector<HTMLInputElement>(".cal-beside-choice input")!;
    expect(box.checked).toBe(false);
    flushSync(() => box.click());
    flushSync(() => root.unmount());
    root = createRoot(host);
    await render();
    expect(host.querySelector(".cal-beside")).not.toBeNull();
  });
});
