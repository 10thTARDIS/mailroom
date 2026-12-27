// SPDX-License-Identifier: AGPL-3.0-only

// Unsubscribe/check and /send on the wire (ADR-070): what the client sends, and
// that a lost answer is never reported as "nothing was sent".

import { describe, expect, it } from "vitest";

import { JmapClient } from "./client";
import { CAP_UNSUBSCRIBE } from "./types";

type Sent = [string, Record<string, unknown>, string];

async function clientWith(
  revision: number | null,
  respond: (call: Sent) => [string, unknown] | "throw",
): Promise<{ client: JmapClient; sent: Sent[] }> {
  const sent: Sent[] = [];
  const json = (v: unknown) =>
    new Response(JSON.stringify(v), { status: 200, headers: { "Content-Type": "application/json" } });
  const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    if (String(input).includes("/jmap/session")) {
      return json({
        apiUrl: "/jmap/api",
        downloadUrl: "/jmap/download/{accountId}/{blobId}/{name}?type={type}",
        uploadUrl: "/jmap/upload/{accountId}",
        eventSourceUrl: "/jmap/eventsource",
        capabilities: revision === null ? {} : { [CAP_UNSUBSCRIBE]: { revision } },
        accounts: { acct: {} },
        primaryAccounts: { "urn:ietf:params:jmap:mail": "acct" },
        state: "s1",
      });
    }
    const call = (JSON.parse(String(init?.body)) as { methodCalls: Sent[] }).methodCalls[0]!;
    sent.push(call);
    const r = respond(call);
    if (r === "throw") throw new TypeError("network");
    return json({ methodResponses: [[r[0], r[1], call[2]]], sessionState: "s1" });
  }) as typeof fetch;
  const client = new JmapClient({ fetch: fakeFetch });
  await client.connect();
  return { client, sent };
}

describe("one-click unsubscribe", () => {
  it("asks only a server that has the methods", async () => {
    for (const rev of [null, 1]) {
      const { client, sent } = await clientWith(rev, () => ["Unsubscribe/check", {}]);
      expect(await client.unsubscribeCheck("m1")).toBeNull();
      expect(sent).toEqual([]);
    }
    const { client, sent } = await clientWith(2, () => ["Unsubscribe/check", { oneClick: true, host: "u.example.net" }]);
    expect(await client.unsubscribeCheck("m1")).toMatchObject({ oneClick: true, host: "u.example.net" });
    expect(sent[0]!.slice(0, 2)).toEqual(["Unsubscribe/check", { accountId: "acct", emailId: "m1" }]);
  });

  it("names the host, and the earlier request only when there is one", async () => {
    const { client, sent } = await clientWith(2, () => ["Unsubscribe/send", { sent: true, reason: null, request: null }]);
    await client.unsubscribeSend("m1", "u.example.net");
    await client.unsubscribeSend("m1", "u.example.net", "r1");
    expect(sent.map((c) => c[1])).toEqual([
      { accountId: "acct", emailId: "m1", host: "u.example.net" },
      { accountId: "acct", emailId: "m1", host: "u.example.net", lastRequestId: "r1" },
    ]);
  });

  it("tells a lost answer from a refusal", async () => {
    const lost = await clientWith(2, () => "throw");
    expect(await lost.client.unsubscribeSend("m1", "h.example")).toBeNull();
    expect(lost.sent).toHaveLength(1);
    const failed = await clientWith(2, () => ["error", { type: "serverFail" }]);
    expect(await failed.client.unsubscribeSend("m1", "h.example")).toBeNull();
    const gone = await clientWith(2, () => ["error", { type: "notFound" }]);
    expect(await gone.client.unsubscribeSend("m1", "h.example")).toEqual({ sent: false, reason: "notFound", request: null });
  });
});
