// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// ACTIVITY AND SIGNED-IN DEVICES SAY EVERYTHING FROM THE CATALOG (#450). Both pages
// are rendered in the pseudo-locale from what a v2.2 server sends, with its English
// strings set to words that must never appear. The same pages from an older server,
// which sends only the English, are the negative control.

import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { ActivityEntry, SignedInDevice } from "@mailroom/client-core/jmap";
import { setLocale } from "../../../i18n";
import { plainTextNodes } from "../../../pseudoLocale.testdata";
import { ActivityBody, NO_FILTERS } from "../rows/ActivityRow";
import { DevicesBody } from "../rows/DevicesRow";
import { appOnDeviceWords, browserWords, platformWords } from "./words";

const AT = "2026-11-02T10:00:00Z";
const OLD_WORDS = "SERVER ENGLISH";

const device = (over: Partial<SignedInDevice>): SignedInDevice => ({
  id: "S",
  description: OLD_WORDS,
  createdAt: AT,
  lastSeenAt: AT,
  lastAddr: "",
  isCurrent: false,
  kind: "browser",
  browser: null,
  system: null,
  ...over,
});
const app = (over: Partial<SignedInDevice>) =>
  device({ kind: "app", clientName: "Example app", clientHost: "apps.example.com", platform: "ios", ...over });
const DEVICES = [
  device({ id: "1", isCurrent: true, browser: "Firefox", system: "Linux" }),
  device({ id: "2", browser: "Firefox" }),
  device({ id: "3" }),
  app({ id: "4", deviceName: "Kitchen iPad" }),
  app({ id: "5", deviceName: OLD_WORDS, deviceUnnamed: true }),
  app({ id: "6", deviceName: OLD_WORDS, deviceUnnamed: true, platform: "other" }),
];

const entry = (id: string, over: Partial<ActivityEntry>): ActivityEntry => ({
  id,
  kind: "sign_in",
  source: "session",
  at: AT,
  outcome: null,
  keyName: null,
  method: null,
  reason: null,
  purpose: null,
  fingerprint: null,
  device: OLD_WORDS,
  deviceKind: "browser",
  browser: null,
  system: null,
  deviceName: null,
  senderMissing: false,
  count: null,
  object: null,
  ...over,
});
const ENTRIES = [
  entry("1", { browser: "Firefox", system: "Linux" }),
  entry("2", { browser: "Firefox" }),
  entry("3", {}),
  entry("4", { kind: "sign_out", browser: "Firefox", system: "Linux" }),
  ...["device.sign_in", "device.sign_out", "device.refresh_reuse", "device.code_replay", "device.dpop_mismatch", "device.provider_refused", "new.event"].flatMap((outcome, i) => [
    entry(`a${i}`, { kind: "app_device", outcome, deviceKind: "app", keyName: "Example app", deviceName: "Kitchen iPad" }),
    entry(`b${i}`, { kind: "app_device", outcome, deviceKind: "app", keyName: "Example app" }),
    entry(`c${i}`, { kind: "app_device", outcome, deviceKind: "app" }),
  ]),
  entry("8", { kind: "learned_sender", source: "bulk", device: null, deviceKind: null, keyName: OLD_WORDS, senderMissing: true }),
];

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  setLocale("pseudo");
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
  setLocale("en");
});

const api = { capability: () => ({}), list: async () => [], signOut: async () => ({ destroyed: [], notDestroyed: [] }), signOutHere: () => undefined };
function showDevices(devices: SignedInDevice[]): void {
  flushSync(() =>
    root.render(<DevicesBody reading={{ kind: "loaded", devices }} reload={() => undefined} api={api} notify={() => undefined} now={() => Date.parse(AT)} />),
  );
}
function showActivity(entries: ActivityEntry[]): void {
  flushSync(() =>
    root.render(<ActivityBody reading={{ kind: "loaded", entries, next: null, covers: {}, more: "idle" }} loadMore={() => undefined} filters={NO_FILTERS} setFilters={() => undefined} />),
  );
}

// Names stay as they are: a browser's, an app's own, a device's own and the app's
// site. A date is the browser's own formatting for the locale, not catalog text.
const NAMES = ["Firefox", "Example app", "Kitchen iPad", "apps.example.com"];
const plain = () => plainTextNodes(host).filter((s) => !NAMES.includes(s) && !/^\d+ \w+ 2026 \d\d:\d\d$/.test(s));

describe("Signed-in devices in another language", () => {
  it("has no words of the server's", () => {
    showDevices(DEVICES);
    expect(host.textContent).toContain("Firefox");
    expect(host.textContent).toContain("Kitchen iPad");
    expect(host.textContent).not.toContain(OLD_WORDS);
    expect(plain()).toEqual([]);
  });

  it("NEGATIVE CONTROL: an older server's English is shown, and caught", () => {
    showDevices([{ ...DEVICES[0]!, browser: undefined, system: undefined }]);
    expect(plain()).toEqual([OLD_WORDS]);
  });
});

describe("Activity in another language", () => {
  it("has no words of the server's", () => {
    showActivity(ENTRIES);
    expect(host.textContent).toContain("Firefox");
    expect(host.textContent).toContain("Kitchen iPad");
    expect(host.textContent).not.toContain(OLD_WORDS);
    expect(plain()).toEqual([]);
  });

  it("NEGATIVE CONTROL: an older server's English is shown", () => {
    showActivity([entry("1", { deviceKind: undefined, browser: undefined, system: undefined })]);
    expect(host.textContent).toContain(OLD_WORDS);
  });
});

describe("the English words", () => {
  beforeEach(() => setLocale("en"));

  it("match what older servers say", () => {
    expect(browserWords("Firefox", "Linux")).toBe("Firefox on Linux");
    expect(browserWords("Firefox", null)).toBe("Firefox");
    expect(browserWords(null, null)).toBe("Unknown browser");
    expect(appOnDeviceWords("Example app", "Kitchen iPad")).toBe("Example app on Kitchen iPad");
    expect(appOnDeviceWords("Example app", null)).toBe("Example app on an unnamed device");
  });

  it("name a platform by its maker's spelling", () => {
    expect(platformWords("ios")).toBe("iOS");
    expect(platformWords("other")).toBeNull();
    expect(platformWords(undefined)).toBeNull();
    expect(platformWords("newos")).toBe("newos");
  });
});
