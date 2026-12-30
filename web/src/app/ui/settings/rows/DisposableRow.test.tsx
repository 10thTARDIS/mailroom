// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { DisposableAddress, DisposableService, Identity, SetError } from "@mailroom/client-core/jmap";

import { DisposableBody, disposableFacts } from "./DisposableRow";
import type { DisposableApi, DisposableReading } from "./DisposableRow";

const identity = (over: Partial<Identity>): Identity =>
  ({ id: "I1", name: "", email: "me@example.com", accountId: "M1", isWildcard: false, enabled: true, ...over }) as Identity;
const IDENTITIES = [identity({}), identity({ id: "I2", email: "*@own.example", isWildcard: true }), identity({ id: "I3", email: "off@example.com", enabled: false }), identity({ id: "I4", email: "made@masked.example" })];
const SERVICE: DisposableService = { id: "S1", kind: "addy", url: "https://alias.example", username: null, mailbox: "me@example.com", mailAccountId: "M1", createdAt: "" };
const address = (over: Partial<DisposableAddress>): DisposableAddress => ({
  id: "A1", email: "shop.x@alias.example", note: "Garden shop", enabled: true, serviceId: "S1", mailAccountId: "M1", writeFrom: "relay", createdAt: "", ...over,
});
const OWN = address({ id: "A2", email: "bank.y@own.example", note: "", serviceId: null, writeFrom: "itself" });
const loaded = (services = [SERVICE], addresses = [address({}), OWN]): DisposableReading => ({ kind: "loaded", services, addresses });

let host: HTMLDivElement;
let root: Root;
const reload = vi.fn();
const notify = vi.fn();
const api = {
  disposableCapability: vi.fn(() => ({ services: ["simplelogin", "addy", "fastmail", "migadu"], selfHosted: ["simplelogin", "addy"] })),
  disposables: vi.fn(async () => null),
  connectDisposableService: vi.fn(async (): Promise<SetError | null> => null),
  updateDisposableService: vi.fn(async (): Promise<SetError | null> => null),
  disconnectDisposableService: vi.fn(async (): Promise<SetError | null> => null),
  makeDisposableAddress: vi.fn(async (): Promise<{ ok: true; address: DisposableAddress } | { ok: false; error: SetError }> => ({ ok: true, address: address({ email: "new.z@alias.example" }) })),
  updateDisposableAddress: vi.fn(async (): Promise<SetError | null> => null),
  deleteDisposableAddress: vi.fn(async (): Promise<SetError | null> => null),
  disposableRelay: vi.fn(async (): Promise<{ ok: true; address: string } | { ok: false; error: SetError }> => ({ ok: true, address: "shop.x+a=b@alias.example" })),
} satisfies DisposableApi;

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  vi.clearAllMocks();
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

const show = (reading: DisposableReading, identities = IDENTITIES): Promise<void> =>
  act(async () => root.render(<DisposableBody reading={reading} reload={reload} api={api} notify={notify} identities={identities} />));
const button = (name: string): HTMLButtonElement => {
  const all = [...document.querySelectorAll("button")].filter((b) => (b.getAttribute("aria-label") ?? b.textContent) === name);
  if (all.length !== 1) throw new Error(`${all.length} buttons are called ${name}`);
  return all[0]!;
};
const press = (name: string): Promise<void> => act(async () => button(name).click());
const field = (label: string): HTMLInputElement | HTMLSelectElement => {
  const l = [...document.querySelectorAll("label")].find((x) => x.textContent === label);
  if (!l) throw new Error(`no field ${label}`);
  return document.getElementById(l.htmlFor) as HTMLInputElement;
};
const fill = (label: string, value: string): Promise<void> =>
  act(async () => {
    const el = field(label);
    const proto = el instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
  });

describe("disposable addresses in Settings", () => {
  it("offers services, whole domains and addresses with a +, and leaves out what is off or was made", async () => {
    await show(loaded([SERVICE], [address({ email: "made@masked.example" })]));
    expect([...(field("Make it with") as HTMLSelectElement).options].map((o) => o.textContent)).toEqual([
      "addy.io at alias.example", "Any name at own.example", "me@example.com with a + in it",
    ]);
    expect([...(field("Address its mail goes to") as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(["me@example.com"]);
    expect(host.textContent).not.toContain("can also see your real one");
    await fill("Make it with", "I1");
    expect(host.textContent).toContain("can also see your real one");
  });

  it("makes one where the person chose, and shows it", async () => {
    await show(loaded());
    await fill("Make it with", "I2");
    await fill("What it's for", " Garden shop ");
    await press("Make address");
    expect(api.makeDisposableAddress).toHaveBeenCalledWith({ identityId: "I2" }, "Garden shop");
    expect(host.textContent).toContain("Your new address is new.z@alias.example.");
    expect(reload).toHaveBeenCalled();
  });

  it("words a refusal itself", async () => {
    api.makeDisposableAddress.mockResolvedValueOnce({ ok: false, error: { type: "servicePlan", description: "raw words" } });
    await show(loaded());
    await press("Make address");
    expect(host.querySelector("[role=alert]")!.textContent).toBe("Your plan at the service doesn't allow this, or you've reached a limit there.");
    expect(host.textContent).not.toContain("raw words");
  });

  it("turns one off, and says where its mail goes then", async () => {
    await show(loaded());
    await press("Turn off shop.x@alias.example");
    expect(api.updateDisposableAddress).toHaveBeenCalledWith("A1", { enabled: false });
    expect(notify).toHaveBeenLastCalledWith({ kind: "info", message: "Turned off shop.x@alias.example. You get no new mail from it." });
    await press("Turn off bank.y@own.example");
    expect(notify).toHaveBeenLastCalledWith({ kind: "info", message: "Turned off bank.y@own.example. New mail to it goes to Trash." });
    await show(loaded([SERVICE], [address({ enabled: false })]));
    await press("Turn on shop.x@alias.example");
    expect(api.updateDisposableAddress).toHaveBeenLastCalledWith("A1", { enabled: true });
  });

  it("deletes only after asking, and says what that means for each kind", async () => {
    await show(loaded());
    await press("Delete bank.y@own.example");
    expect(document.body.textContent).toContain("comes into your Inbox again");
    await press("Cancel");
    await press("Delete shop.x@alias.example");
    expect(document.body.textContent).toContain("You can't get it back");
    expect(api.deleteDisposableAddress).not.toHaveBeenCalled();
    await press("Delete");
    expect(api.deleteDisposableAddress).toHaveBeenCalledWith("A1");
  });

  it("gives the address to write to only where the service needs one", async () => {
    await show(loaded());
    expect([...host.querySelectorAll("button")].some((b) => b.getAttribute("aria-label") === "Write from bank.y@own.example")).toBe(false);
    await press("Write from shop.x@alias.example");
    await fill("Their address", "a@b");
    await press("Get the address");
    expect(api.disposableRelay).toHaveBeenCalledWith("A1", "a@b");
    expect(host.textContent).toContain("shop.x+a=b@alias.example");
  });

  it("asks for what the service needs, sends the key once and forgets it", async () => {
    await show(loaded([], []));
    await fill("Server address, if you run it yourself", "https://own.example");
    await fill("Service", "migadu");
    expect(host.textContent).toContain("can change everything in your Migadu account");
    expect([...host.querySelectorAll("label")].some((l) => l.textContent?.startsWith("Server address"))).toBe(false);
    await fill("Email address you sign in to Migadu with", "admin@example.com");
    await fill("API key", "k3y");
    expect((field("API key") as HTMLInputElement).type).toBe("password");
    api.connectDisposableService.mockResolvedValueOnce({ type: "serviceKey" });
    await press("Connect");
    expect(host.querySelector("[role=alert]")!.textContent).toBe("The service didn't accept the API key.");
    expect(field("API key").value).toBe("k3y");
    await press("Connect");
    // The address of another service's server is not sent.
    expect(api.connectDisposableService).toHaveBeenLastCalledWith({ kind: "migadu", key: "k3y", identityId: "I1", username: "admin@example.com" });
    expect(field("API key").value).toBe("");
  });

  it("replaces a key, and disconnects after asking", async () => {
    await show(loaded());
    await press("Change the API key for addy.io at alias.example");
    const form = host.querySelector('form[aria-label^="Change the API key"]')!;
    const input = form.querySelector("input")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "n3w");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await press("Save");
    expect(api.updateDisposableService).toHaveBeenCalledWith("S1", { key: "n3w" });
    await press("Disconnect addy.io at alias.example");
    expect(api.disconnectDisposableService).not.toHaveBeenCalled();
    await press("Disconnect");
    expect(api.disconnectDisposableService).toHaveBeenCalledWith("S1");
  });

  it("says what it has", () => {
    expect(disposableFacts(loaded()).map((f) => f.text)).toEqual(["2 addresses"]);
    expect(disposableFacts(loaded([], [])).map((f) => f.text)).toEqual(["none"]);
    expect(disposableFacts({ kind: "unavailable" }).map((f) => f.text)).toEqual(["not available"]);
  });
});
