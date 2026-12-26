// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// #747: a device's notification mode survives off/on. Turning notifications off
// destroys the server row, so the mode is kept client-side and sent on re-enable.

import { beforeEach, describe, expect, it, vi } from "vitest";

import type { JmapClient } from "@mailroom/client-core/jmap";
import { closeShownNotifications, disablePush, enablePush, readDeviceMode, setDeviceMode, setDeviceShowMessage } from "./push";

type Create = Record<string, Record<string, unknown>>;

function fakeClient() {
  const calls: Array<Record<string, unknown>> = [];
  const client = {
    accountId: "a1",
    vapidPublicKey: () => "AAAA",
    webPushSubscriptionSet: vi.fn(async (args: Record<string, unknown>) => {
      calls.push(args);
      if (args.create) return { created: { web: { id: "sub-" + calls.length } } };
      if (args.update) return { updated: Object.fromEntries(Object.keys(args.update as object).map((k) => [k, null])) };
      return { destroyed: args.destroy };
    }),
    webPushSubscriptionGet: vi.fn(),
  };
  return { client: client as unknown as JmapClient, calls };
}

function installBrowser() {
  let sub: { endpoint: string; getKey: () => ArrayBuffer; unsubscribe: () => Promise<boolean> } | null = null;
  const mk = () => ({
    endpoint: "https://push.example/ep",
    getKey: () => new Uint8Array([1, 2, 3]).buffer,
    unsubscribe: async () => {
      sub = null;
      return true;
    },
  });
  const reg = {
    pushManager: {
      getSubscription: async () => sub,
      subscribe: async () => (sub = mk()),
    },
  };
  Object.defineProperty(navigator, "serviceWorker", {
    configurable: true,
    value: { ready: Promise.resolve(reg), getRegistration: async () => reg },
  });
  vi.stubGlobal("PushManager", class {});
  vi.stubGlobal("Notification", { permission: "granted", requestPermission: async () => "granted" });
}

describe("device push mode across re-subscribe (#747)", () => {
  beforeEach(() => {
    localStorage.clear();
    installBrowser();
  });

  it("sends the remembered mode with the new registration after off/on", async () => {
    const { client, calls } = fakeClient();
    await enablePush(client);
    expect((calls[0]?.create as Create).web).not.toHaveProperty("notifyMode");

    const id = localStorage.getItem("mailroom.push.subscriptionId") as string;
    expect(await setDeviceMode(client, id, "vip")).toBe(true);
    await disablePush(client);
    await enablePush(client);

    const recreate = calls.filter((c) => c.create).at(-1)?.create as Create;
    expect(recreate.web?.notifyMode).toBe("vip");
  });

  it("ignores a stored value it does not know", async () => {
    localStorage.setItem("mailroom.push.notifyMode", "bogus");
    const { client, calls } = fakeClient();
    await enablePush(client);
    expect((calls[0]?.create as Create).web).not.toHaveProperty("notifyMode");
  });
});

describe("showing who wrote and the subject (#365)", () => {
  beforeEach(() => {
    localStorage.clear();
    installBrowser();
  });

  it("is not sent until chosen, and survives off and on", async () => {
    const { client, calls } = fakeClient();
    await enablePush(client);
    expect((calls[0]?.create as Create).web).not.toHaveProperty("showMessage");

    const id = localStorage.getItem("mailroom.push.subscriptionId") as string;
    expect(await setDeviceShowMessage(client, id, true)).toBe(true);
    await disablePush(client);
    await enablePush(client);
    expect((calls.filter((c) => c.create).at(-1)?.create as Create).web?.showMessage).toBe(true);

    const again = localStorage.getItem("mailroom.push.subscriptionId") as string;
    await setDeviceShowMessage(client, again, false);
    await disablePush(client);
    await enablePush(client);
    expect((calls.filter((c) => c.create).at(-1)?.create as Create).web).not.toHaveProperty("showMessage");
  });

  it("is remembered only when the server accepted it", async () => {
    const { client } = fakeClient();
    client.webPushSubscriptionSet = vi.fn(async () => ({ notUpdated: { s: { type: "invalidProperties" } } })) as never;
    expect(await setDeviceShowMessage(client, "s", true)).toBe(false);
    expect(localStorage.getItem("mailroom.push.showMessage")).toBeNull();
  });

  it("reads null from a server that does not have the choice", async () => {
    localStorage.setItem("mailroom.push.subscriptionId", "s");
    const { client } = fakeClient();
    const row = { id: "s", notifyMode: "all" };
    client.webPushSubscriptionGet = vi.fn(async () => ({ list: [row] })) as never;
    expect(await readDeviceMode(client)).toEqual({ id: "s", mode: "all", showMessage: null });
    client.webPushSubscriptionGet = vi.fn(async () => ({ list: [{ ...row, showMessage: true }] })) as never;
    expect(await readDeviceMode(client)).toEqual({ id: "s", mode: "all", showMessage: true });
  });

  it("takes shown notifications off the screen, and never throws", async () => {
    const closed: number[] = [];
    const registration = { getNotifications: async () => [1, 2].map((n) => ({ close: () => closed.push(n) })) };
    Object.defineProperty(navigator, "serviceWorker", { configurable: true, value: { getRegistration: async () => registration } });
    await closeShownNotifications();
    expect(closed).toEqual([1, 2]);
    Object.defineProperty(navigator, "serviceWorker", { configurable: true, value: { getRegistration: async () => Promise.reject(new Error("no")) } });
    await closeShownNotifications();
  });
});
