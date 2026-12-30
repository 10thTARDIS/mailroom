// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// SETTINGS → CALENDARS (#15), rendered for real against a fake server.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Calendar, CalendarAccount, SetError } from "@mailroom/client-core/jmap";
import { setLocale } from "../../../i18n";
import { axeViolations } from "../apikeys/axe.testdata";
import { settle } from "../../../../testing/settle";
import { CalendarsBody, calendarRefusal, calendarsFacts, useCalendars } from "./CalendarsRow";
import type { CalendarsApi, CalendarsReading } from "./CalendarsRow";

const SERVER: CalendarAccount = {
  id: "A1", kind: "server", name: "dav.example.com", serverUrl: "https://dav.example.com/", username: "ada",
  allowedHosts: ["b.example.net"], state: "ok", stateDetail: "", checkedAt: null,
};
const LINK: CalendarAccount = { ...SERVER, id: "A2", kind: "link", name: "Team", serverUrl: "https://feeds.example.com", username: "", allowedHosts: [] };
const calendar = (over: Partial<Calendar>): Calendar => ({
  id: "C1", calendarAccountId: "A1", name: "Home", color: null, syncEnabled: false, isShown: true, isReadOnly: false,
  state: "idle", stateDetail: "", unreadableEvents: 0, lastSyncedAt: null, ...over,
});
const CALENDARS = [calendar({}), calendar({ id: "C2", name: "", syncEnabled: true, isReadOnly: true }), calendar({ id: "C3", calendarAccountId: "A2", name: "Team", syncEnabled: true, state: "ok", unreadableEvents: 2 })];
const loaded = (accounts = [SERVER, LINK], calendars = CALENDARS): CalendarsReading => ({ kind: "loaded", accounts, calendars });

let host: HTMLDivElement;
let root: Root;
const reload = vi.fn();
const notify = vi.fn();
const api = {
  calendarsCapability: vi.fn((): object | null => ({})),
  calendars: vi.fn(async (): Promise<{ accounts: CalendarAccount[]; calendars: Calendar[] } | null> => null),
  connectCalendars: vi.fn(async (): Promise<SetError | null> => null),
  updateCalendarAccount: vi.fn(async (): Promise<SetError | null> => null),
  disconnectCalendars: vi.fn(async (): Promise<SetError | null> => null),
  updateCalendar: vi.fn(async (): Promise<SetError | null> => null),
} satisfies CalendarsApi;

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  vi.clearAllMocks();
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
  setLocale("en");
});

function render(reading: CalendarsReading): void {
  flushSync(() =>
    root.render(
      <section aria-label="Settings">
        <h3>Calendars</h3>
        <CalendarsBody reading={reading} reload={reload} api={api} notify={notify} />
      </section>,
    ),
  );
}
const text = (): string => host.textContent ?? "";
const button = (label: string): HTMLButtonElement => {
  const b = [...host.querySelectorAll("button")].find((x) => x.textContent === label);
  if (!b) throw new Error(`no button ${label} in: ${text()}`);
  return b;
};
const click = async (label: string): Promise<void> => {
  flushSync(() => button(label).click());
  await settle();
};
const field = (label: string): HTMLInputElement => {
  const l = [...host.querySelectorAll("label")].find((x) => x.textContent?.startsWith(label));
  const i = l?.querySelector("input");
  if (!i) throw new Error(`no field ${label}`);
  return i;
};
const type = (label: string, value: string): void => {
  const i = field(label);
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(i, value);
  flushSync(() => i.dispatchEvent(new Event("input", { bubbles: true })));
};

describe("calendars in Settings", () => {
  it("says where it stands before there is a list", () => {
    expect(calendarsFacts({ kind: "unavailable" })[0]?.text).toBe("not available on this server");
    expect(calendarsFacts({ kind: "asking" })).toEqual([]);
    expect(calendarsFacts(loaded([], []))[0]?.text).toBe("none connected");
    expect(calendarsFacts(loaded())[0]?.text).toBe("2 calendars syncing");
    for (const [kind, says] of [["unread", "couldn't read your calendars"], ["unavailable", "not available on this server"], ["asking", "Reading your calendars"]] as const) {
      render({ kind });
      expect(text()).toContain(says);
      expect(host.querySelector("form")).toBeNull();
    }
  });

  it("shows each account and what its calendars do, accessibly", async () => {
    render(loaded());
    expect(text()).toContain("Signed in to dav.example.com as ada");
    expect(text()).toContain("Subscribed at feeds.example.com");
    expect(text()).toContain("Sync Unnamed calendar");
    expect(text()).toContain("Reading it for the first time");
    expect(text()).toContain("2 events can't be shown");
    expect(await axeViolations(host)).toEqual([]);
  });

  it("turns a calendar on and off", async () => {
    render(loaded());
    const [home, unnamed] = [...host.querySelectorAll<HTMLInputElement>("input[type=checkbox]")];
    flushSync(() => home!.click());
    await settle();
    flushSync(() => unnamed!.click());
    await settle();
    expect(api.updateCalendar.mock.calls).toEqual([["C1", { syncEnabled: true }], ["C2", { syncEnabled: false }]]);
    expect(reload).toHaveBeenCalledTimes(2);
  });

  it("asks before it signs in to another host, with the same password", async () => {
    api.connectCalendars.mockResolvedValueOnce({ type: "validationFailed", reason: "host", host: "b.example.net" });
    render(loaded([], []));
    type("Server address", " dav.example.com ");
    type("User name", "ada");
    type("Password", "s3cret");
    await click("Connect");
    expect(document.body.textContent).toContain("Sign in to b.example.net?");
    const agree = [...document.querySelectorAll("button")].find((b) => b.textContent === "Sign in there")!;
    flushSync(() => agree.click());
    await settle();
    const signIn = { serverUrl: "dav.example.com", username: "ada", password: "s3cret" };
    expect(api.connectCalendars.mock.calls).toEqual([[{ ...signIn, allowedHosts: [] }], [{ ...signIn, allowedHosts: ["b.example.net"] }]]);
    expect(field("Password").value).toBe("");
    expect(notify).toHaveBeenCalledWith({ kind: "info", message: "Connected. Choose which calendars to sync." });
  });

  it("subscribes with a link, and keeps the link when it fails", async () => {
    api.connectCalendars.mockResolvedValueOnce({ type: "validationFailed", reason: "notACalendar" });
    render(loaded([], []));
    type("Link", " webcal://example.com/a.ics ");
    await click("Subscribe");
    expect(api.connectCalendars).toHaveBeenCalledWith({ link: "webcal://example.com/a.ics" });
    expect(host.querySelector("[role=alert]")?.textContent).toContain("not to a calendar");
    expect(field("Link").value).not.toBe("");
    await click("Subscribe");
    expect(field("Link").value).toBe("");
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it("takes a new password or a new link, by kind", async () => {
    render(loaded([{ ...SERVER, state: "needsPassword" }], []));
    expect(text()).toContain("no longer accepts the password");
    await click("Change password");
    type("Password", "new");
    await click("Save password");
    expect(api.updateCalendarAccount).toHaveBeenCalledWith("A1", { password: "new", allowedHosts: ["b.example.net"] });
    render(loaded([{ ...LINK, state: "needsPassword" }], []));
    expect(text()).toContain("The link no longer works");
    await click("Change link");
    type("Link", "https://example.com/n.ics");
    await click("Save link");
    expect(api.updateCalendarAccount).toHaveBeenLastCalledWith("A2", { link: "https://example.com/n.ics" });
  });

  it("disconnects only after asking", async () => {
    render(loaded([LINK], []));
    await click("Disconnect…");
    expect(api.disconnectCalendars).not.toHaveBeenCalled();
    expect(document.body.textContent).toContain("Mailroom forgets the link");
    const yes = [...document.querySelectorAll("button")].find((b) => b.textContent === "Disconnect")!;
    flushSync(() => yes.click());
    await settle();
    expect(api.disconnectCalendars).toHaveBeenCalledWith("A2");
  });

  it("has a sentence for every refusal", () => {
    const other = calendarRefusal({ type: "serverFail" });
    for (const reason of ["host", "password", "authMethod", "privateAddress", "insecure", "notFound", "link", "notACalendar", "tooLarge", "unreachable"]) {
      expect(calendarRefusal({ type: "validationFailed", reason }), reason).not.toBe(other);
    }
    for (const e of [{ type: "alreadyExists" }, { type: "overQuota" }, ...["link", "serverUrl", "username", "password"].map((p) => ({ type: "invalidProperties", properties: [p] }))]) {
      expect(calendarRefusal(e), JSON.stringify(e)).not.toBe(other);
    }
  });

  it("reads again when a calendar changed, and keeps the list when that fails", async () => {
    api.calendars.mockResolvedValueOnce({ accounts: [SERVER], calendars: CALENDARS });
    const Probe = ({ moved }: { moved: number }) => <p>{useCalendars(api, true, moved).reading.kind}</p>;
    flushSync(() => root.render(<Probe moved={0} />));
    await settle();
    expect(text()).toBe("loaded");
    flushSync(() => root.render(<Probe moved={1} />));
    await settle();
    expect(api.calendars).toHaveBeenCalledTimes(2);
    expect(text()).toBe("loaded");
  });
});
