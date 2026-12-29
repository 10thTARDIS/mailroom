// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// "Show who wrote and the subject" (#365): drawn only where the server has the choice,
// named by its visible text, off until chosen, and always showing the server's answer.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { WebPushSubscription } from "@mailroom/client-core/jmap";

let row: Partial<WebPushSubscription>;
let refuse = false;
const pushToast = vi.fn();
const client = {
  accountId: "a1",
  webPushSubscriptionGet: async () => ({ list: [{ id: "s", notifyMode: "all", ...row }] }),
  webPushSubscriptionSet: async (args: { update: Record<string, Partial<WebPushSubscription>> }) => {
    if (refuse) return { notUpdated: { s: { type: "forbidden" } } };
    row = { ...row, ...args.update["s"] };
    return { updated: { s: null } };
  },
};
const app = { client, pushToast };
vi.mock("../../../state", () => ({ useApp: () => app, useMailState: () => ({}) }));

import { DeviceModeControl } from "./NotificationControls";

let root: Root;
let host: HTMLElement;
beforeEach(() => {
  (globalThis as Record<string, unknown>)["IS_REACT_ACT_ENVIRONMENT"] = true;
  localStorage.setItem("mailroom.push.subscriptionId", "s");
  refuse = false;
  pushToast.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

const draw = () => act(async () => root.render(<DeviceModeControl status="on" />));
const box = () => host.querySelector<HTMLInputElement>('input[type="checkbox"]');

describe("Show who wrote and the subject", () => {
  it("is off, says what others can see, and turns on", async () => {
    row = { showMessage: false };
    await draw();
    expect(box()?.checked).toBe(false);
    expect(box()?.closest("label")?.textContent).toBe("Show who wrote and the subject");
    const hint = document.getElementById(box()!.getAttribute("aria-describedby")!);
    expect(hint?.textContent).toContain("while it is locked");
    await act(async () => box()!.click());
    expect(row.showMessage).toBe(true);
    expect(box()?.checked).toBe(true);
  });

  it("stays as it was when the server refuses, and says so", async () => {
    row = { showMessage: false };
    refuse = true;
    await draw();
    await act(async () => box()!.click());
    expect(box()?.checked).toBe(false);
    expect(pushToast).toHaveBeenCalledOnce();
  });

  it("is not drawn against a server without it, while the mode still is", async () => {
    row = {};
    await draw();
    expect(box()).toBeNull();
    expect(host.querySelectorAll('input[type="radio"]')).toHaveLength(4);
  });
});
