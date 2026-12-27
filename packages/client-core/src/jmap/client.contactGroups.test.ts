// SPDX-License-Identifier: AGPL-3.0-only

// ContactGroup/* and AddressBook/addGroup on the wire (#342): what is sent, that a
// refusal comes back as the server gave it, and that nothing throws.

import { describe, expect, it } from "vitest";

import { JmapClient } from "./client";
import { CAP_CONTACTS } from "./types";

type Call = [string, Record<string, unknown>, string];

async function clientWith(revision: number, respond: (call: Call) => unknown): Promise<{ client: JmapClient; sent: [string, unknown][] }> {
  const sent: [string, unknown][] = [];
  const json = (v: unknown): Response => new Response(JSON.stringify(v), { status: 200, headers: { "Content-Type": "application/json" } });
  const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    if (String(input).includes("/jmap/session")) {
      return json({
        apiUrl: "/jmap/api",
        downloadUrl: "/jmap/download/{accountId}/{blobId}/{name}?type={type}",
        uploadUrl: "/jmap/upload/{accountId}",
        eventSourceUrl: "/jmap/eventsource",
        capabilities: { [CAP_CONTACTS]: { revision } },
        accounts: { acct: {} },
        primaryAccounts: { "urn:ietf:params:jmap:mail": "acct" },
        state: "s1",
      });
    }
    const [call] = (JSON.parse(String(init?.body)) as { methodCalls: [Call] }).methodCalls;
    sent.push([call[0], call[1]]);
    const r = respond(call);
    return json({ methodResponses: [r instanceof Error ? ["error", { type: r.message }, call[2]] : [call[0], r, call[2]]], sessionState: "s1" });
  }) as unknown as typeof fetch;
  const client = new JmapClient({ fetch: fakeFetch });
  await client.connect();
  return { client, sent };
}

describe("contact groups on the wire", () => {
  it("asks nothing of a server from before 2.3", async () => {
    const { client, sent } = await clientWith(1, () => ({}));
    expect(await client.contactGroups()).toBeNull();
    expect(await client.contactGroupMembers("G")).toBeNull();
    expect(sent).toEqual([]);
  });

  it("sends each change as one object of a /set", async () => {
    const { client, sent } = await clientWith(2, ([, a]) => ({ created: a.create ? { g: { id: "G" } } : {}, updated: a.update ? { G: null } : {}, destroyed: a.destroy ?? [] }));
    expect(await client.createContactGroup("Family", ["1"])).toEqual({ id: "G" });
    expect(await client.updateContactGroup("G", { name: "Kin", add: ["2"], remove: ["1"] })).toBeNull();
    expect(await client.deleteContactGroup("G")).toBeNull();
    expect(await client.addGroupToAddressBook("B", "G")).toBeNull();
    expect(sent).toEqual([
      ["ContactGroup/set", { accountId: "acct", create: { g: { name: "Family", memberIds: { "1": true } } } }],
      ["ContactGroup/set", { accountId: "acct", update: { G: { name: "Kin", "memberIds/2": true, "memberIds/1": null } } }],
      ["ContactGroup/set", { accountId: "acct", destroy: ["G"] }],
      ["AddressBook/addGroup", { accountId: "acct", addressBookId: "B", contactGroupId: "G" }],
    ]);
  });

  it("gives back a refusal, and an answer that says nothing is a failure", async () => {
    const no = { type: "alreadyExists" };
    const { client } = await clientWith(2, ([, a]) => (a.destroy ? { notDestroyed: { G: { type: "forbidden" } } } : { notCreated: { g: no }, notUpdated: { G: no } }));
    expect(await client.createContactGroup("Family")).toEqual(no);
    expect(await client.updateContactGroup("G", { name: "x" })).toEqual(no);
    expect(await client.deleteContactGroup("G")).toEqual({ type: "forbidden" });
    const silent = (await clientWith(2, () => ({}))).client;
    expect(await silent.updateContactGroup("G", { name: "x" })).toEqual({ type: "serverFail" });
    const broken = (await clientWith(2, () => new Error("stateMismatch"))).client;
    expect(await broken.addGroupToAddressBook("B", "G")).toBe("stateMismatch");
    expect(await broken.deleteContactGroup("G")).toEqual({ type: "serverFail" });
  });

  it("reads everyone in a large group, or nobody", async () => {
    const all = Array.from({ length: 450 }, (_, i) => `c${i}`);
    let failAt = Infinity;
    let gets = 0;
    const { client } = await clientWith(2, ([name, a]) => {
      if (name === "ContactGroup/get") return { list: (a.ids as string[])[0] === "G" ? [{ id: "G", name: "", memberIds: Object.fromEntries(all.map((c) => [c, true])) }] : [] };
      if (++gets === failAt) return new Error("serverFail");
      return { list: (a.ids as string[]).map((id) => ({ id })) };
    });
    expect((await client.contactGroupMembers("G"))!.map((c) => c.id)).toEqual(all);
    expect(gets).toBe(3);
    failAt = 5;
    expect(await client.contactGroupMembers("G")).toBeNull();
    expect(await client.contactGroupMembers("gone")).toBeNull();
  });
});
