// SPDX-License-Identifier: AGPL-3.0-only

// Disposable* on the wire (#17): what the client SENDS, what it makes of a refusal, and that
// nothing throws.

import { describe, expect, it } from "vitest";

import { JmapClient } from "./client";
import { CAP_DISPOSABLE } from "./types";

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
        capabilities: answer === "off" ? {} : { [CAP_DISPOSABLE]: { services: ["addy"] } },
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

const ADDRESS = { id: "A1", email: "shop.x@example.com", note: "Shop", enabled: true };

describe("disposable addresses on the wire", () => {
  it("says what each call says, under its capability", async () => {
    const { client, sent } = await clientWith(([name]) => [
      name,
      name.endsWith("/get")
        ? { list: [name] }
        : name.endsWith("/relay")
          ? { address: "relay@example.com" }
          : { created: { s: {}, a: ADDRESS }, updated: { S1: null, A1: null }, destroyed: ["S1", "A1"] },
    ]);
    expect(client.disposableCapability()).toEqual({ services: ["addy"] });
    expect(await client.disposables()).toEqual({ services: ["DisposableService/get"], addresses: ["DisposableAddress/get"] });
    expect(await client.connectDisposableService({ kind: "addy", key: "k", identityId: "I1" })).toBeNull();
    expect(await client.updateDisposableService("S1", { key: "n" })).toBeNull();
    expect(await client.disconnectDisposableService("S1")).toBeNull();
    expect(await client.makeDisposableAddress({ serviceId: "S1" }, "Shop")).toEqual({ ok: true, address: ADDRESS });
    expect(await client.updateDisposableAddress("A1", { enabled: false })).toBeNull();
    expect(await client.deleteDisposableAddress("A1")).toBeNull();
    expect(await client.disposableRelay("A1", "x@example.org")).toEqual({ ok: true, address: "relay@example.com" });
    expect(sent.every((s) => s.using.includes(CAP_DISPOSABLE))).toBe(true);
    expect(sent.map((s) => s.methodCalls[0]!.slice(0, 2)).slice(2)).toEqual([
      ["DisposableService/set", { accountId: "acct", create: { s: { kind: "addy", key: "k", identityId: "I1" } } }],
      ["DisposableService/set", { accountId: "acct", update: { S1: { key: "n" } } }],
      ["DisposableService/set", { accountId: "acct", destroy: ["S1"] }],
      ["DisposableAddress/set", { accountId: "acct", create: { a: { serviceId: "S1", note: "Shop" } } }],
      ["DisposableAddress/set", { accountId: "acct", update: { A1: { enabled: false } } }],
      ["DisposableAddress/set", { accountId: "acct", destroy: ["A1"] }],
      ["DisposableAddress/relay", { accountId: "acct", id: "A1", recipient: "x@example.org" }],
    ]);
  });

  it("gives the server's reason for a refusal", async () => {
    const no = { type: "serviceKey" };
    const { client } = await clientWith(([name]) => [name, { notCreated: { s: no, a: no }, notUpdated: { A1: no }, notDestroyed: { A1: no } }]);
    expect(await client.connectDisposableService({ key: "k" })).toEqual(no);
    expect(await client.makeDisposableAddress({ identityId: "I1" }, "")).toEqual({ ok: false, error: no });
    expect(await client.updateDisposableAddress("A1", { enabled: true })).toEqual(no);
    expect(await client.deleteDisposableAddress("A1")).toEqual(no);
  });

  it("never throws, and asks nothing of a server that has none", async () => {
    const down = await clientWith("throw");
    expect(await down.client.disposables()).toBeNull();
    expect((await down.client.deleteDisposableAddress("A1"))?.type).toBe("transport");
    const off = await clientWith("off");
    expect(off.client.disposableCapability()).toBeNull();
    expect(await off.client.disposables()).toBeNull();
    expect(await off.client.disposableRelay("A1", "x@example.org")).toEqual({ ok: false, error: { type: "unavailable" } });
    expect(off.sent).toEqual([]);
  });
});
