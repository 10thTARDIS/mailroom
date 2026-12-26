// SPDX-License-Identifier: AGPL-3.0-only

// Webhook/* on the wire (#373): what the client SENDS, that the signing secret comes back
// apart from the webhook, and that nothing throws.

import { describe, expect, it } from "vitest";

import { JmapClient } from "./client";
import { CAP_WEBHOOKS } from "./types";

type Sent = { using: string[]; methodCalls: [string, Record<string, unknown>, string][] };

async function clientWith(answer: ((name: string) => [string, unknown]) | "throw" | "off"): Promise<{ client: JmapClient; sent: Sent[] }> {
  const sent: Sent[] = [];
  const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { "Content-Type": "application/json" } });
  const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    if (String(input).includes("/jmap/session")) {
      return json({
        apiUrl: "/jmap/api",
        downloadUrl: "/jmap/download/{accountId}/{blobId}/{name}?type={type}",
        uploadUrl: "/jmap/upload/{accountId}",
        eventSourceUrl: "/jmap/eventsource",
        capabilities: answer === "off" ? {} : { [CAP_WEBHOOKS]: { maxPerKey: 5 } },
        accounts: { acct: {} },
        primaryAccounts: { "urn:ietf:params:jmap:mail": "acct" },
        state: "s1",
      });
    }
    const body = JSON.parse(String(init?.body)) as Sent;
    sent.push(body);
    if (typeof answer !== "function") throw new Error("network down");
    const [name, value] = answer(body.methodCalls[0]![0]);
    return json({ methodResponses: [[name, value, body.methodCalls[0]![2]]], sessionState: "s1" });
  }) as unknown as typeof fetch;
  const client = new JmapClient({ fetch: fakeFetch });
  await client.connect();
  return { client, sent };
}

const HOOK = { id: "W1", apiKeyId: "K1", name: "Automation", url: "https://hooks.example.com/a", state: "new" };
const ATTEMPT = { deliveryId: "D1", at: "2026-03-01T07:00:00Z", event: "webhook.test", messages: 0, accepted: true, reason: null, status: 204 };

describe("webhooks on the wire", () => {
  it("says what each call says, under its capability", async () => {
    const { client, sent } = await clientWith((name) => [
      name,
      name === "Webhook/get"
        ? { list: [HOOK] }
        : name === "Webhook/test"
          ? { attempt: ATTEMPT, state: "on" }
          : name === "Webhook/getAttempts"
            ? { list: [ATTEMPT] }
            : { created: { w: { ...HOOK, secret: "whsec_x" } }, updated: { W1: null }, destroyed: ["W1"] },
    ]);
    expect(client.webhooksCapability()).toEqual({ maxPerKey: 5 });
    expect(await client.webhooksGet()).toEqual([HOOK]);
    const made = await client.webhookCreate({ apiKeyId: "K1", name: "Automation" });
    expect(made).toStrictEqual({ ok: true, webhook: HOOK, secret: "whsec_x" });
    expect(await client.webhookUpdate("W1", { enabled: false })).toEqual({ ok: true, secret: null });
    expect(await client.webhookDelete("W1")).toEqual({ ok: true });
    expect(await client.webhookTest("W1")).toEqual({ ok: true, attempt: ATTEMPT, state: "on" });
    expect(await client.webhookAttempts("W1")).toEqual([ATTEMPT]);
    expect(sent.every((s) => s.using.includes(CAP_WEBHOOKS))).toBe(true);
    expect(sent.map((s) => s.methodCalls[0]!.slice(0, 2))).toEqual([
      ["Webhook/get", { accountId: "acct", ids: null }],
      ["Webhook/set", { accountId: "acct", create: { w: { apiKeyId: "K1", name: "Automation" } } }],
      ["Webhook/set", { accountId: "acct", update: { W1: { enabled: false } } }],
      ["Webhook/set", { accountId: "acct", destroy: ["W1"] }],
      ["Webhook/test", { accountId: "acct", id: "W1" }],
      ["Webhook/getAttempts", { accountId: "acct", id: "W1" }],
    ]);
  });

  it("gives a new secret back", async () => {
    const { client } = await clientWith((n) => [n, { updated: { W1: { secret: "whsec_y" } } }]);
    expect(await client.webhookUpdate("W1", { newSecret: true })).toEqual({ ok: true, secret: "whsec_y" });
  });

  it("passes a refusal on", async () => {
    const refused = { type: "invalidProperties", properties: ["url"], description: "no" };
    const { client } = await clientWith((n) => [n, { notCreated: { w: refused }, notUpdated: { W1: refused }, notDestroyed: { W1: refused } }]);
    expect(await client.webhookCreate({})).toEqual({ ok: false, error: refused });
    expect(await client.webhookUpdate("W1", {})).toEqual({ ok: false, error: refused });
    expect(await client.webhookDelete("W1")).toEqual({ ok: false, error: refused });
  });

  it("never throws, and asks nothing of a server without webhooks", async () => {
    const down = await clientWith("throw");
    expect(await down.client.webhooksGet()).toBeNull();
    expect(await down.client.webhookTest("W1")).toMatchObject({ ok: false, error: { type: "transport" } });
    const refused = await clientWith(() => ["error", { type: "forbidden" }]);
    expect(await refused.client.webhookTest("W1")).toMatchObject({ ok: false, error: { type: "forbidden" } });
    expect(await refused.client.webhookAttempts("W1")).toBeNull();
    const off = await clientWith("off");
    expect(off.client.webhooksCapability()).toBeNull();
    expect(await off.client.webhooksGet()).toBeNull();
    expect(await off.client.webhookDelete("W1")).toMatchObject({ ok: false, error: { type: "unavailable" } });
    expect(off.sent).toHaveLength(0);
  });
});
