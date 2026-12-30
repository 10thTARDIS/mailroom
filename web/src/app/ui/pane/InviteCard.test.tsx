// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE INVITATION CARD (#725), rendered for real: what it shows, what its
// buttons are called and say about the recorded answer, what a click sends,
// and that a canceled card, a reply card and an unanswerable card offer no
// buttons at all.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Calendar, CalendarEvent, CalendarInvite, Email, InviteOutcome, SetError } from "@mailroom/client-core/jmap";

const replyToInvite = vi.fn(async () => ({ submissionId: "S1", sendAt: new Date(Date.now() + 10_000).toISOString() }));
const withdrawInviteReply = vi.fn(async () => true);
const offerUndo = vi.fn();
const pushToast = vi.fn();
let submissions: Record<string, { mailroomState?: string }> = {};

let calendars: Partial<Calendar>[] | null = null;
let events: Partial<CalendarEvent>[] = [];
let incomplete: string[] = [];
const client = {
  calendarsCapability: () => (calendars === null ? null : {}),
  calendars: vi.fn(async () => ({ accounts: [], calendars })),
  calendarEvents: vi.fn(async (_after: string, _before: string, _zone: string) => ({ calendarState: "1", list: events, incompleteCalendarIds: incomplete })),
  addInviteToCalendar: vi.fn(async (_m: string, _c: string, _a: string): Promise<{ ok: true; value: { eventId: string | null; outcome: InviteOutcome } } | { ok: false; error: SetError }> => ({ ok: true, value: { eventId: "E9", outcome: "added" } })),
  removeCalendarEvent: vi.fn(async (_id: string): Promise<SetError | null> => null),
};
const app = { actions: { replyToInvite, withdrawInviteReply }, offerUndo, pushToast, client };
vi.mock("../../state", () => ({
  useApp: () => app,
  useMailState: () => ({ submissions, accountId: "acct", calendarsMoved: 0 }),
}));

import { InviteCard } from "./InviteCard";
import { settle } from "../../../testing/settle";

const t = (s: string) => ({ kind: "utc" as const, utc: s, date: null, local: null, timeZone: null });

function invite(over: Partial<CalendarInvite> = {}): CalendarInvite {
  return {
    problem: null,
    method: "REQUEST",
    uid: "u1@example.com",
    sequence: 0,
    status: "CONFIRMED",
    summary: "Weekly sync",
    location: "Room 2, Building B",
    start: t("2026-10-20T15:00:00Z"),
    end: t("2026-10-20T15:30:00Z"),
    organizer: { name: "Alice Example", email: "alice@example.com" },
    attendees: [
      { name: "Alice Example", email: "alice@example.com", partstat: "ACCEPTED", role: "CHAIR" },
      { name: null, email: "bob@example.net", partstat: "NEEDS-ACTION", role: "REQ-PARTICIPANT" },
    ],
    attendeesOmitted: 0,
    recurrence: null,
    recurrenceId: null,
    cancelled: false,
    cancelledByEmailId: null,
    newerEmailId: null,
    updatesEmailId: null,
    response: null,
    canReply: true,
    cannotReplyReason: null,
    ...over,
  };
}

const email = (inv: CalendarInvite | null): Email =>
  ({ id: "M1", threadId: "T1", deliveredTo: "bob@example.net", calendarInvite: inv }) as unknown as Email;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  submissions = {};
  calendars = null;
  events = [];
  incomplete = [];
  localStorage.clear();
  vi.clearAllMocks();
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

function render(inv: CalendarInvite | null): void {
  flushSync(() => root.render(<InviteCard email={email(inv)} />));
}

const region = () => host.querySelector("section.invite-card");
const group = () => host.querySelector('[role="group"]');
const buttons = () => [...host.querySelectorAll<HTMLButtonElement>('[role="group"] button')];
const pressed = () => buttons().map((b) => `${b.textContent}:${b.getAttribute("aria-pressed")}`);

describe("an invitation", () => {
  it("is a region named for what it is, with the facts and the three answers", () => {
    render(invite());
    expect(region()?.getAttribute("aria-label")).toBe("Calendar invitation: Weekly sync");
    expect(host.querySelector("h2")?.textContent).toBe("Weekly sync");
    const facts = host.querySelector("dl")?.textContent ?? "";
    expect(facts).toContain("Room 2, Building B");
    expect(facts).toContain("Alice Example <alice@example.com>");
    expect(facts).toContain("bob@example.net — no answer yet");
    expect(group()?.getAttribute("aria-label")).toBe("Respond to this invitation");
    expect(pressed()).toEqual(["Accept:false", "Maybe:false", "Decline:false"]);
    expect(host.textContent).toContain("Your answer is sent to Alice Example <alice@example.com> from bob@example.net.");
  });

  it("Accept sends 'accepted' for THIS message and offers the Undo Send undo", async () => {
    render(invite());
    flushSync(() => buttons()[0]!.click());
    await settle();
    expect(replyToInvite).toHaveBeenCalledWith("T1", "M1", "accepted");
    expect(offerUndo).toHaveBeenCalledTimes(1);
    const [label, inverse, ttl] = offerUndo.mock.calls[0] as [string, () => Promise<boolean>, number];
    expect(label).toBe("Accepted — your answer is on its way to Alice Example <alice@example.com>.");
    expect(ttl).toBeGreaterThan(0);
    await inverse();
    expect(withdrawInviteReply).toHaveBeenCalledWith("T1", "M1", "S1");
  });

  it("Maybe and Decline send their own words", async () => {
    render(invite());
    flushSync(() => buttons()[1]!.click());
    await settle();
    flushSync(() => buttons()[2]!.click());
    await settle();
    expect(replyToInvite.mock.calls.map((c) => (c as unknown[])[2])).toEqual(["tentative", "declined"]);
  });

  it("a failed answer offers no undo and leaves the buttons usable", async () => {
    replyToInvite.mockResolvedValueOnce(null as never);
    render(invite());
    flushSync(() => buttons()[0]!.click());
    await settle();
    expect(offerUndo).not.toHaveBeenCalled();
    expect(buttons().every((b) => !b.disabled)).toBe(true);
  });

  it("the recorded answer presses its button and is said in words", () => {
    render(invite({ response: { partstat: "ACCEPTED", sequence: 0, respondedAt: "x", submissionId: "S1", emailId: "M1" } }));
    expect(pressed()).toEqual(["Accept:true", "Maybe:false", "Decline:false"]);
    expect(host.textContent).toContain("You accepted.");
  });

  it("an answer to an EARLIER version presses nothing, and says so", () => {
    render(
      invite({
        sequence: 2,
        updatesEmailId: "M0",
        response: { partstat: "DECLINED", sequence: 1, respondedAt: "x", submissionId: "S1", emailId: "M0" },
      }),
    );
    expect(pressed()).toEqual(["Accept:false", "Maybe:false", "Decline:false"]);
    expect(host.textContent).toContain("You declined. That was for an earlier version.");
    expect(host.textContent).toContain("This updates an earlier invitation.");
  });

  it("a reply whose send failed says it was not sent", () => {
    submissions = { S1: { mailroomState: "failed" } };
    render(invite({ response: { partstat: "ACCEPTED", sequence: 0, respondedAt: "x", submissionId: "S1", emailId: "M1" } }));
    expect(host.textContent).toContain("Your answer has not been sent");
  });

  it("an older version with a newer one says the details may be out of date", () => {
    render(invite({ newerEmailId: "M2" }));
    expect(host.textContent).toContain("There is a newer version of this invitation");
  });

  it("an invitation that cannot be answered says why, and has no buttons", () => {
    render(invite({ canReply: false, cannotReplyReason: "notAddressedToYou" }));
    expect(group()).toBeNull();
    expect(host.textContent).toContain("not sent to an address you can send from");
  });

  it("strips a direction override from the title, the region's name and the people", () => {
    render(invite({ summary: "Pay‮roll", organizer: { name: "Al‮ice", email: "alice@example.com" } }));
    expect(region()?.getAttribute("aria-label")).toBe("Calendar invitation: Payroll");
    expect(host.textContent).not.toContain("‮");
  });

  it("lists a bounded guest list as bounded", () => {
    render(invite({ attendeesOmitted: 7 }));
    expect(host.textContent).toContain("and 7 more");
  });
});

describe("a cancellation", () => {
  it("is a cancelled card with no buttons", () => {
    render(invite({ method: "CANCEL", cancelled: true, canReply: false, cannotReplyReason: "notAnInvitation" }));
    expect(region()?.getAttribute("aria-label")).toBe("Canceled event: Weekly sync");
    expect(host.textContent).toContain("This event has been canceled.");
    expect(group()).toBeNull();
  });

  it("never offers buttons, even if a server claimed it could be answered", () => {
    // The server already says canReply:false for a canceled event; this is
    // the client's own rule, so it is tested on its own rather than through it.
    render(invite({ cancelled: true, canReply: true }));
    expect(group()).toBeNull();
  });

  it("an invitation cancelled by a later message reads the same", () => {
    render(invite({ cancelled: true, cancelledByEmailId: "M9", canReply: false, cannotReplyReason: "cancelled" }));
    expect(host.querySelector("section")?.className).toContain("invite-cancelled");
    expect(group()).toBeNull();
    // No "cannot answer" sentence: the state line already said why.
    expect(host.querySelectorAll("p.field-hint").length).toBe(0);
  });
});

describe("verification (#725 review)", () => {
  const note = "could not be verified as coming from the organizer";
  it("an unverified cancellation says it could not be verified", () => {
    render(invite({ method: "CANCEL", cancelled: true, verified: false, canReply: false, cannotReplyReason: "notAnInvitation" }));
    expect(host.textContent).toContain(note);
  });
  it("an unverified update says so too", () => {
    render(invite({ sequence: 2, verified: false }));
    expect(host.textContent).toContain(note);
  });
  it("a verified cancellation, and a first invitation, say nothing of the kind", () => {
    render(invite({ method: "CANCEL", cancelled: true, verified: true, canReply: false }));
    expect(host.textContent).not.toContain(note);
    render(invite({ sequence: 0, verified: false }));
    expect(host.textContent).not.toContain(note);
  });
  it("an unverified reply names the guest, not the organizer", () => {
    render(invite({ method: "REPLY", verified: false, canReply: false }));
    expect(host.textContent).toContain("could not be verified as coming from the guest");
  });
});

describe("a reply", () => {
  it("says who answered and how, and offers nothing to click", () => {
    render(
      invite({
        method: "REPLY",
        summary: "Design review",
        attendees: [{ name: "Chen Wei", email: "chen@example.org", partstat: "DECLINED", role: "REQ-PARTICIPANT" }],
        canReply: false,
        cannotReplyReason: "notAnInvitation",
      }),
    );
    expect(region()?.getAttribute("aria-label")).toBe("Reply to an invitation: Design review");
    expect(host.textContent).toContain("Chen Wei <chen@example.org> declined.");
    expect(group()).toBeNull();
  });
});

describe("no card", () => {
  it("renders nothing for a message with no calendar", () => {
    render(null);
    expect(host.childNodes.length).toBe(0);
  });
  it("says a calendar was there but too large, rather than nothing", () => {
    render({ problem: "tooLarge" });
    expect(host.textContent).toContain("too large to read safely");
  });
});

describe("the reader's own calendar on the card (#15)", () => {
  const soon = (hours: number): string => new Date(Math.floor(Date.now() / 3_600_000) * 3_600_000 + (48 + hours) * 3_600_000).toISOString();
  const busy = (id: string, title: string, from: number, to: number, over: Partial<CalendarEvent> = {}): Partial<CalendarEvent> => ({
    id, uid: id, calendarId: "C1", title, location: "", start: soon(from), end: soon(to), isAllDay: false, isRecurring: false, isFree: false, ...over,
  });
  const home: Partial<Calendar> = { id: "C1", name: "Home", syncEnabled: true, isShown: true, state: "ok" };
  const upcoming = (over: Partial<CalendarInvite> = {}) => invite({ start: t(soon(0)), end: t(soon(1)), ...over });
  const said = async (inv: CalendarInvite): Promise<string> => {
    render(inv);
    await settle();
    await settle();
    return host.querySelector(".invite-clash")?.textContent ?? "";
  };

  it("lists what they have at that time", async () => {
    calendars = [home];
    events = [busy("1", "Dentist", 0, 2), busy("2", "Later", 1, 2), busy("3", "Free", 0, 2, { isFree: true }), busy("4", "<i>A</i>", 0, 1), busy("5", "B", 0, 1), busy("6", "C", 0, 1)];
    const text = await said(upcoming());
    expect(text).toContain("At that time you have:");
    expect(text).toContain("Dentist, ");
    expect(text).toContain("<i>A</i>, ");
    expect(text).toContain("and 1 more");
    expect(text).not.toContain("Later");
    expect(text).not.toContain("Free");
  });

  it("says that they are free only when it knows", async () => {
    calendars = [home];
    expect(await said(upcoming())).toBe("Your calendar is free at that time.");
    calendars = [{ ...home, state: "error" }];
    flushSync(() => root.unmount());
    root = createRoot(host);
    expect(await said(upcoming())).toBe("Mailroom doesn't have all of your calendar, so there may be more.");
    incomplete = ["C1"];
    calendars = [home];
    flushSync(() => root.unmount());
    root = createRoot(host);
    expect(await said(upcoming())).not.toContain("free");
  });

  it("knows the meeting itself, and says what it compared", async () => {
    calendars = [home];
    events = [busy("u1@example.com", "Weekly sync", 0, 1)];
    expect(await said(upcoming({ verified: false }))).toContain("At that time you have:Weekly sync");
    flushSync(() => root.unmount());
    root = createRoot(host);
    const text = await said(upcoming({ verified: true, recurrence: { freq: "WEEKLY", interval: 1, count: null, until: null, byDay: [], text: "" } }));
    expect(text).toContain("It is in your calendar Home.");
    expect(text).not.toContain("you have");
    expect(text).toContain("Only the first of the repeating dates");
  });

  it("says nothing without a calendar, and for what is over or called off", async () => {
    expect(await said(upcoming())).toBe("");
    calendars = [{ ...home, isShown: false }];
    flushSync(() => root.unmount());
    root = createRoot(host);
    expect(await said(upcoming())).toBe("");
    expect(client.calendarEvents).not.toHaveBeenCalled();
    calendars = [home];
    for (const inv of [invite({ start: t("2020-01-01T10:00:00Z"), end: t("2020-01-01T11:00:00Z") }), upcoming({ cancelled: true })]) {
      flushSync(() => root.unmount());
      root = createRoot(host);
      expect(await said(inv)).toBe("");
    }
  });

  const answer = async (name: string): Promise<void> => {
    flushSync(() => buttons().find((b) => b.textContent === name)!.click());
    for (let i = 0; i < 4; i++) await settle();
  };
  const chooser = () => host.querySelector<HTMLSelectElement>(".invite-add select");
  const choose = (value: string): void => {
    chooser()!.value = value;
    flushSync(() => chooser()!.dispatchEvent(new Event("change", { bubbles: true })));
  };

  it("puts an accepted invitation into the calendar, and Undo takes it out again", async () => {
    calendars = [{ ...home, isReadOnly: true, id: "C0" }, home, { ...home, id: "C2", name: "Work" }];
    await said(upcoming());
    expect([...chooser()!.options].map((o) => o.textContent)).toEqual(["Home", "Work", "No calendar"]);
    expect(host.querySelector(".invite-add label")?.textContent).toBe("When you accept or say maybe, add it to");
    choose("C2");
    await answer("Accept");
    expect(replyToInvite).toHaveBeenCalledTimes(1);
    expect(client.addInviteToCalendar.mock.calls).toEqual([["M1", "C2", "accepted"]]);
    const [message, undo] = offerUndo.mock.calls[0] as [string, () => Promise<boolean>];
    expect(message).toContain("it is in your calendar");
    withdrawInviteReply.mockResolvedValueOnce(false);
    expect(await undo()).toBe(false);
    expect(client.removeCalendarEvent).not.toHaveBeenCalled();
    expect(await undo()).toBe(true);
    expect(client.removeCalendarEvent).toHaveBeenCalledWith("E9");
  });

  it("takes nothing out that was there before", async () => {
    calendars = [home];
    await said(upcoming());
    for (const outcome of ["updated", "kept"] as const) {
      client.addInviteToCalendar.mockResolvedValueOnce({ ok: true, value: { eventId: "E9", outcome } });
      await answer("Maybe");
      await (offerUndo.mock.lastCall as [string, () => Promise<boolean>])[1]();
    }
    expect(client.removeCalendarEvent).not.toHaveBeenCalled();
  });

  it("adds nothing after a no, without an answer, or when it isn't wanted", async () => {
    calendars = [home];
    await said(upcoming());
    await answer("Decline");
    replyToInvite.mockResolvedValueOnce(null as never);
    await answer("Accept");
    expect(client.addInviteToCalendar).not.toHaveBeenCalled();
    choose("");
    await answer("Accept");
    expect(client.addInviteToCalendar).not.toHaveBeenCalled();
    // It stays that way for the next invitation.
    flushSync(() => root.unmount());
    root = createRoot(host);
    await said(upcoming());
    expect(chooser()!.value).toBe("");
    flushSync(() => root.unmount());
    root = createRoot(host);
    await said(upcoming({ recurrenceId: t(soon(0)) }));
    expect(chooser()).toBeNull();
  });

  it("says when the answer went and the event didn't", async () => {
    calendars = [home];
    await said(upcoming());
    client.addInviteToCalendar.mockResolvedValueOnce({ ok: false, error: { type: "transport" } });
    await answer("Accept");
    expect(pushToast.mock.calls[0]![0]).toMatchObject({ kind: "error", message: expect.stringContaining("Your answer is sent, but the event is not in your calendar. There was no answer") });
    expect(offerUndo.mock.calls[0]![0]).not.toContain("in your calendar");
  });

  it("offers to remove what was canceled or declined, from a verified sender only", async () => {
    calendars = [home];
    events = [busy("u1@example.com", "Weekly sync", 0, 1)];
    const declined = { partstat: "DECLINED" as const, sequence: 0, respondedAt: "2026-01-01T00:00:00Z", submissionId: null, emailId: null };
    for (const inv of [upcoming({ verified: true, cancelled: true, method: "CANCEL" }), upcoming({ verified: true, response: declined })]) {
      flushSync(() => root.unmount());
      root = createRoot(host);
      await said(inv);
      expect(host.textContent).toContain("It is still in your calendar Home.");
      const remove = [...host.querySelectorAll("button")].find((b) => b.textContent === "Remove it")!;
      client.removeCalendarEvent.mockResolvedValueOnce({ type: "forbidden", reason: "guests" });
      flushSync(() => remove.click());
      await settle();
      expect(host.querySelector("[role=alert]")?.textContent).toContain("has guests");
      flushSync(() => remove.click());
      await settle();
      expect(client.removeCalendarEvent).toHaveBeenLastCalledWith("u1@example.com");
      expect(pushToast).toHaveBeenLastCalledWith({ kind: "info", message: "The event is no longer in your calendar." });
    }
    for (const inv of [upcoming({ verified: true, cancelled: true, method: "CANCEL", recurrenceId: t(soon(0)) }), upcoming({ verified: true, response: declined, recurrenceId: t(soon(0)) }), upcoming({ verified: false, cancelled: true, method: "CANCEL" }), upcoming({ verified: true })]) {
      flushSync(() => root.unmount());
      root = createRoot(host);
      await said(inv);
      expect(host.textContent).not.toContain("still in your calendar");
    }
  });
});
