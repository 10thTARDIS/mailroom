// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import { JmapClient } from "./client";
import { CAP_ASSIST } from "./types";

const THERE = { name: "Example AI", host: "api.example.com", model: "large", isExternal: true };

function clientWith(capabilities: Record<string, unknown>): { client: JmapClient; sent: { using: string[]; methodCalls: [string, Record<string, unknown>, string][] }[] } {
  const sent: { using: string[]; methodCalls: [string, Record<string, unknown>, string][] }[] = [];
  const client = new JmapClient({
    fetch: async (_url, init) => {
      if (init?.method !== "POST")
        return Response.json({ capabilities, accounts: { u: {} }, primaryAccounts: { "urn:ietf:params:jmap:mail": "u" }, apiUrl: "/jmap", username: "", state: "0" });
      const body = JSON.parse(String(init.body)) as (typeof sent)[0];
      sent.push(body);
      return Response.json({ methodResponses: body.methodCalls.map(([name, , id]) => [name, { provider: null, askAgain: false, tokenLimit: 9, tokensUsed: 0 }, id]), sessionState: "0" });
    },
  });
  return { client, sent };
}

describe("AI help", () => {
  it("does not exist, and asks nothing, on a server without it", async () => {
    const { client, sent } = clientWith({ "urn:ietf:params:jmap:mail": {} });
    await client.connect();
    expect(client.aiProviders()).toBeNull();
    expect([await client.aiHelp(), await client.aiHelpOn(THERE), await client.aiHelpOff()]).toEqual([null, null, null]);
    expect(sent).toEqual([]);
  });
  it("sends back exactly what the person was shown", async () => {
    const { client, sent } = clientWith({ "urn:ietf:params:jmap:mail": {}, [CAP_ASSIST]: { providers: [THERE] } });
    await client.connect();
    expect(client.aiProviders()).toEqual([THERE]);
    expect(await client.aiHelpOn(THERE)).toMatchObject({ tokenLimit: 9 });
    expect(sent[0]!.using).toContain(CAP_ASSIST);
    expect(sent[0]!.methodCalls[0]).toEqual(["Assist/turnOn", { accountId: "u", name: "Example AI", host: "api.example.com", model: "large" }, "h"]);
  });
  it("says why a question was not answered, and lets a person stop one", async () => {
    let reply: (init: RequestInit) => Promise<Response> = async () => Response.error();
    const client = new JmapClient({
      fetch: async (_url, init) =>
        init?.method === "POST"
          ? reply(init)
          : Response.json({ capabilities: { [CAP_ASSIST]: { providers: [THERE] } }, accounts: { u: {} }, primaryAccounts: {}, apiUrl: "/jmap", username: "", state: "0" }),
    });
    await client.connect();
    const ask = (signal?: AbortSignal) => client.aiAsk("Assist/translate", { emailId: "m1", language: "en" }, signal);
    const refuse = (type: string) => async () => Response.json({ methodResponses: [["error", { type }, "q"]], sessionState: "0" });

    for (const [type, why] of [
      ["assistOff", "off"], ["assistAskAgain", "askAgain"], ["assistBusy", "busy"], ["assistNothingToRead", "nothingToRead"],
      ["overQuota", "overLimit"], ["requestTooLarge", "tooLong"], ["assistFailed", "failed"], ["somethingNew", "failed"],
    ] as const) {
      reply = refuse(type);
      expect(await ask(), type).toEqual({ ok: false, why });
    }
    reply = async () => { throw new TypeError("no network"); };
    expect(await ask()).toEqual({ ok: false, why: "failed" });

    const stop = new AbortController();
    reply = async (init) => {
      stop.abort();
      init.signal!.throwIfAborted();
      return Response.error();
    };
    await expect(ask(stop.signal)).rejects.toThrow();
  });
});
