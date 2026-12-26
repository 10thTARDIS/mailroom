// SPDX-License-Identifier: AGPL-3.0-only

// Search by meaning is offered only by a server that has it on (ADR-067).

import { expect, it } from "vitest";

import { JmapClient } from "./client";
import { CAP_SEARCH } from "./types";

async function connected(capabilities: Record<string, unknown>): Promise<JmapClient> {
  const session = {
    apiUrl: "/jmap/api",
    downloadUrl: "/jmap/download/{accountId}/{blobId}/{name}?type={type}",
    uploadUrl: "/jmap/upload/{accountId}",
    eventSourceUrl: "/jmap/eventsource",
    capabilities,
    accounts: { acct: {} },
    primaryAccounts: { "urn:ietf:params:jmap:mail": "acct" },
    state: "s1",
  };
  const client = new JmapClient({
    fetch: (async () =>
      new Response(JSON.stringify(session), { status: 200, headers: { "Content-Type": "application/json" } })) as typeof fetch,
  });
  await client.connect();
  return client;
}

it("follows the operators in the session", async () => {
  expect(new JmapClient({ fetch }).findsByMeaning()).toBe(false);
  for (const [capabilities, want] of [
    [{}, false],
    [{ [CAP_SEARCH]: {} }, false],
    [{ [CAP_SEARCH]: { operators: ["from"], revision: 2 } }, false],
    [{ [CAP_SEARCH]: { operators: ["from", "about"] } }, true],
  ] as const) {
    expect((await connected(capabilities)).findsByMeaning(), JSON.stringify(capabilities)).toBe(want);
  }
});
