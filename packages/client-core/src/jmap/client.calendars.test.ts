// SPDX-License-Identifier: AGPL-3.0-only

// Calendar* on the wire (#15): what the client SENDS, what it makes of a refusal, and that
// nothing throws.

import { describe, expect, it } from "vitest";

import { JmapClient } from "./client";
import { emptySyncCursor, pushTypesFor } from "../session";
import { CAP_CALENDARS } from "./types";

type Call = [string, Record<string, unknown>, string];
type Sent = { using: string[]; methodCalls: Call[] };

async function clientWith(answer: ((call: Call) => [string, unknown]) | "throw" | "off"): Promise<{ client: JmapClient; sent: Sent[] }> {
  const sent: Sent[] = [];
  const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { "Content-Type": "application/json" } });
  const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    if (String(input).includes("/jmap/session")) {
      return json({
        apiUrl: "/jmap/api",
        downloadUrl: "/jmap/download/{accountId}/{blobId}/{name}?type={type}",
        uploadUrl: "/jmap/upload/{accountId}",
        eventSourceUrl: "/jmap/eventsource",
        capabilities: answer === "off" ? {} : { [CAP_CALENDARS]: { maxDays: 100 } },
        accounts: { acct: {} },
        primaryAccounts: { "urn:ietf:params:jmap:mail": "acct" },
        state: "s1",
      });
    }
    const body = JSON.parse(String(init?.body)) as Sent;
    sent.push(body);
    if (typeof answer !== "function") throw new Error("network down");
    const [name, value] = answer(body.methodCalls[0]!);
    return json({ methodResponses: [[name, value, body.methodCalls[0]![2]]], sessionState: "s1" });
  }) as unknown as typeof fetch;
  const client = new JmapClient({ fetch: fakeFetch });
  await client.connect();
  return { client, sent };
}

describe("calendars on the wire", () => {
  it("says what each call says, under its capability", async () => {
    const { client, sent } = await clientWith(([name]) => [
      name,
      name.endsWith("/get")
        ? { list: [name] }
        : name.endsWith("/between")
          ? { calendarState: "s:1", list: [], incompleteCalendarIds: ["C1"] }
          : { created: { n: {} }, updated: { A1: null, C1: null }, destroyed: ["A1"] },
    ]);
    expect(client.calendarsCapability()).toEqual({ maxDays: 100 });
    expect(await client.calendars()).toEqual({ accounts: ["CalendarAccount/get"], calendars: ["Calendar/get"] });
    expect(await client.connectCalendars({ link: "webcal://example.com/a.ics" })).toBeNull();
    expect(await client.updateCalendarAccount("A1", { password: "n", allowedHosts: ["b.example.com"] })).toBeNull();
    expect(await client.disconnectCalendars("A1")).toBeNull();
    expect(await client.updateCalendar("C1", { isShown: false })).toBeNull();
    expect((await client.calendarEvents("2026-03-01T00:00:00Z", "2026-04-01T00:00:00Z", "Europe/Berlin"))?.incompleteCalendarIds).toEqual(["C1"]);
    expect(sent.every((s) => s.using.includes(CAP_CALENDARS))).toBe(true);
    expect(sent.map((s) => s.methodCalls[0]!.slice(0, 2)).slice(2)).toEqual([
      ["CalendarAccount/set", { accountId: "acct", create: { n: { link: "webcal://example.com/a.ics" } } }],
      ["CalendarAccount/set", { accountId: "acct", update: { A1: { password: "n", allowedHosts: ["b.example.com"] } } }],
      ["CalendarAccount/set", { accountId: "acct", destroy: ["A1"] }],
      ["Calendar/set", { accountId: "acct", update: { C1: { isShown: false } } }],
      ["CalendarEvent/between", { accountId: "acct", after: "2026-03-01T00:00:00Z", before: "2026-04-01T00:00:00Z", timeZone: "Europe/Berlin" }],
    ]);
  });

  it("reads and writes an event", async () => {
    const { client, sent } = await clientWith(([name]) => [
      name,
      name.endsWith("/get") ? { list: [{ id: "E1" }] } : name.endsWith("/addInvite") ? { eventId: "E2", outcome: "added" } : { created: { n: { id: "E3" } }, updated: { E1: null }, destroyed: ["E1"] },
    ]);
    const draft = { title: "Lunch", location: "", notes: "", start: "2026-03-28", end: "2026-03-29", isAllDay: true };
    expect(await client.calendarEvent("E1", "Europe/Berlin")).toEqual({ id: "E1" });
    expect(await client.addCalendarEvent("C1", "k1", draft)).toBeNull();
    expect(await client.changeCalendarEvent("E1", "v1", { title: "Tea" }, "Europe/Berlin")).toBeNull();
    expect(await client.removeCalendarEvent("E1.2026-03-28T11:00:00Z")).toBeNull();
    expect(await client.addInviteToCalendar("M1", "C1", "tentative")).toEqual({ ok: true, value: { eventId: "E2", outcome: "added" } });
    expect(sent.every((s) => s.using.includes(CAP_CALENDARS))).toBe(true);
    expect(sent.map((s) => s.methodCalls[0]!.slice(0, 2))).toEqual([
      ["CalendarEvent/get", { accountId: "acct", ids: ["E1"], timeZone: "Europe/Berlin" }],
      ["CalendarEvent/set", { accountId: "acct", create: { n: { calendarId: "C1", key: "k1", ...draft } } }],
      ["CalendarEvent/set", { accountId: "acct", timeZone: "Europe/Berlin", update: { E1: { version: "v1", title: "Tea" } } }],
      ["CalendarEvent/set", { accountId: "acct", destroy: ["E1"] }],
      ["CalendarEvent/addInvite", { accountId: "acct", emailId: "M1", calendarId: "C1", partstat: "tentative" }],
    ]);
  });

  it("gives the server's reason, and doesn't throw", async () => {
    const no = { type: "validationFailed", reason: "host", host: "b.example.com" };
    const refused = await clientWith(([name]) => [name, { notCreated: { n: no } }]);
    expect(await refused.client.connectCalendars({ serverUrl: "a.example.com", username: "u", password: "p" })).toEqual(no);
    const down = await clientWith("throw");
    expect(await down.client.calendars()).toBeNull();
    expect(await down.client.calendarEvents("a", "b", "c")).toBeNull();
    expect((await down.client.disconnectCalendars("A1"))?.type).toBe("transport");
    const off = await clientWith("off");
    expect(off.client.calendarsCapability()).toBeNull();
    expect((await off.client.updateCalendar("C1", { isShown: true }))?.type).toBe("unavailable");
    expect(off.sent).toEqual([]);
  });

  it("asks to be told about calendars only where the server has them", async () => {
    const on = await clientWith("throw");
    const off = await clientWith("off");
    const sessionOf = (caps: Record<string, unknown>) => ({ capabilities: caps }) as unknown as Parameters<typeof pushTypesFor>[0];
    expect(pushTypesFor(sessionOf({ [CAP_CALENDARS]: {} }))).toEqual(expect.arrayContaining(["Calendar", "CalendarAccount"]));
    expect(pushTypesFor(sessionOf({}))).not.toContain("Calendar");
    // They have no cursor: nothing here follows their changes one by one.
    expect(Object.keys(emptySyncCursor("a"))).not.toContain("Calendar");
    expect([on.client.calendarsCapability(), off.client.calendarsCapability()]).toEqual([{ maxDays: 100 }, null]);
  });
});
