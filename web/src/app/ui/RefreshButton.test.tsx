// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE CHECK-FOR-MAIL BUTTON (#251): it asks the server to check the provider
// (Account/syncNow) before polling, polls again a little later, says when the
// next check is allowed inside the one-a-minute gap, and still polls when the
// server cannot check.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";

const calls: string[] = [];
const client = { accountSyncNow: vi.fn() };
const sync = { poll: vi.fn(async () => void calls.push("poll")) };
const pushToast = vi.fn();

vi.mock("../state", () => ({ useApp: () => ({ client, sync, pushToast }) }));

import { FOLLOW_UP_MS, RefreshButton } from "./RefreshButton";

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  calls.length = 0;
  client.accountSyncNow.mockReset();
  sync.poll.mockClear();
  pushToast.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<RefreshButton />));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

const button = () => host.querySelector("button")!;
const status = () => host.querySelector('[role="status"]')!.textContent ?? "";

describe("RefreshButton", () => {
  it("is labelled for what it does", () => {
    expect(button().getAttribute("aria-label")).toBe("Check for new mail");
  });

  it("asks the server to check first, then polls, then polls again a little later", async () => {
    vi.useFakeTimers();
    client.accountSyncNow.mockImplementation(async () => {
      calls.push("syncNow");
      return { accountId: "U", started: ["A"], notBefore: {}, notSyncable: [], notFound: [] };
    });
    await act(async () => button().click());
    expect(calls).toEqual(["syncNow", "poll"]);
    expect(status()).toBe("Checking for new mail…");
    await act(async () => {
      vi.advanceTimersByTime(FOLLOW_UP_MS);
    });
    expect(calls).toEqual(["syncNow", "poll", "poll"]);
    expect(status()).toBe("");
    expect(pushToast).not.toHaveBeenCalled(); // a started check needs no message
  });

  it("says when the next check is allowed inside the gap, without a second poll", async () => {
    vi.useFakeTimers();
    client.accountSyncNow.mockResolvedValue({
      accountId: "U", started: [], notBefore: { A: "2026-12-10T21:31:00Z" }, notSyncable: [], notFound: [],
    });
    await act(async () => button().click());
    expect(status()).toMatch(/^Checked less than a minute ago\. You can check again at .+\.$/);
    // Visible, not only announced.
    expect(pushToast).toHaveBeenCalledWith(expect.objectContaining({ message: status() }));
    await act(async () => {
      vi.advanceTimersByTime(FOLLOW_UP_MS);
    });
    expect(sync.poll).toHaveBeenCalledTimes(1);
  });

  it("still shows what the server has when it cannot check", async () => {
    client.accountSyncNow.mockRejectedValue(new Error("unknownMethod"));
    await act(async () => button().click());
    expect(sync.poll).toHaveBeenCalledTimes(1);
    expect(status()).toMatch(/could not check for new mail now/);
    expect(pushToast).toHaveBeenCalledTimes(1);
  });

  it("ignores a second press while a check is running", async () => {
    let release!: () => void;
    client.accountSyncNow.mockImplementation(
      () => new Promise((r) => (release = () => r({ accountId: "U", started: ["A"], notBefore: {}, notSyncable: [], notFound: [] }))),
    );
    await act(async () => button().click());
    await act(async () => button().click());
    expect(client.accountSyncNow).toHaveBeenCalledTimes(1);
    await act(async () => release());
  });
});
