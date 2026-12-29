// SPDX-License-Identifier: AGPL-3.0-only

// AddressBookAccount/* and AddressBook/* on the wire (#339): what is sent, that a
// refusal comes back as the server gave it, and that nothing throws.

import { describe, expect, it } from "vitest";

import { JmapClient } from "./client";
import { CAP_ACCOUNTS, CAP_CONTACTS } from "./types";

type Call = [string, Record<string, unknown>, string];

async function clientWith(
  revision: number,
  respond: (call: Call) => unknown,
): Promise<{ client: JmapClient; sent: { using: string[]; methodCalls: Call[] }[] }> {
  const sent: { using: string[]; methodCalls: Call[] }[] = [];
  const json = (v: unknown): Response => new Response(JSON.stringify(v), { status: 200, headers: { "Content-Type": "application/json" } });
  const fakeFetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
    if (String(input).includes("/jmap/session")) {
      return json({
        apiUrl: "/jmap/api",
        downloadUrl: "/jmap/download/{accountId}/{blobId}/{name}?type={type}",
        uploadUrl: "/jmap/upload/{accountId}",
        eventSourceUrl: "/jmap/eventsource",
        capabilities: { [CAP_CONTACTS]: { revision }, [CAP_ACCOUNTS]: {} },
        accounts: { acct: {} },
        primaryAccounts: { "urn:ietf:params:jmap:mail": "acct" },
        state: "s1",
      });
    }
    const body = JSON.parse(String(init?.body)) as { using: string[]; methodCalls: Call[] };
    sent.push(body);
    return json({ methodResponses: body.methodCalls.map((c) => [c[0], respond(c), c[2]]), sessionState: "s1" });
  }) as unknown as typeof fetch;
  const client = new JmapClient({ fetch: fakeFetch });
  await client.connect();
  return { client, sent };
}

const signIn = { serverUrl: "dav.example.com", username: "ada", password: "s3cret", allowedHosts: [] };

describe("address books on the wire", () => {
  it("asks nothing of a server from before 2.3", async () => {
    const { client, sent } = await clientWith(1, () => ({}));
    expect(client.hasAddressBooks()).toBe(false);
    expect(await client.addressBooks()).toBeNull();
    expect(sent).toEqual([]);
  });

  it("reads servers and address books in one request", async () => {
    const { client, sent } = await clientWith(2, ([name]) => ({ list: [{ id: name }] }));
    expect(await client.addressBooks()).toEqual({ accounts: [{ id: "AddressBookAccount/get" }], books: [{ id: "AddressBook/get" }] });
    expect(sent).toHaveLength(1);
    expect(sent[0]!.using).toContain(CAP_CONTACTS);
  });

  it("adds Google contacts, and signs the ones that are there in again", async () => {
    const { client, sent } = await clientWith(3, ([, args]) =>
      args.create ? { notCreated: { n: { type: "alreadyExists", existingId: "A" } } } : { updated: { A: null } },
    );
    expect(client.hasGoogleContacts()).toBe(false); // a server can have revision 3 with them off
    expect(await client.connectGoogleContacts("M")).toBeNull();
    expect(sent.map((s) => s.methodCalls[0]![1])).toEqual([
      { accountId: "acct", create: { n: { mailAccountId: "M" } } },
      { accountId: "acct", update: { A: { mailAccountId: "M" } } },
    ]);
    const no = await clientWith(3, () => ({ notCreated: { n: { type: "validationFailed", reason: "permission" } } }));
    expect(await no.client.connectGoogleContacts("M")).toEqual({ type: "validationFailed", reason: "permission" });
    expect(no.sent).toHaveLength(1);
  });

  it("asks for the contacts only when told to", async () => {
    const { client, sent } = await clientWith(3, () => ({ authorizationUrl: "https://accounts.example/", expiresAt: "" }));
    await client.accountOAuthStart("google", "M");
    await client.accountOAuthStart("google", "M", true);
    expect(sent.map((s) => s.methodCalls[0]![1])).toEqual([
      { accountId: "acct", provider: "google", id: "M" },
      { accountId: "acct", provider: "google", id: "M", contacts: true },
    ]);
  });

  it("sends each change as one object of a /set", async () => {
    const { client, sent } = await clientWith(2, ([, args]) => ({
      created: args.create ? { n: {} } : {},
      updated: Object.fromEntries(Object.keys(args.update ?? {}).map((k) => [k, null])),
      destroyed: args.destroy ?? [],
    }));
    expect(await client.connectAddressBooks(signIn)).toBeNull();
    expect(await client.updateAddressBookAccount("A", { password: "n3w" })).toBeNull();
    expect(await client.disconnectAddressBooks("A")).toBeNull();
    expect(await client.setAddressBookSync("B", true)).toBeNull();
    expect(await client.removeMissingCards("B", 12)).toBeNull();
    expect(await client.disconnectAddressBooks("A", true)).toBeNull();
    expect(sent.map((s) => s.methodCalls[0]!.slice(0, 2))).toEqual([
      ["AddressBookAccount/set", { accountId: "acct", create: { n: signIn } }],
      ["AddressBookAccount/set", { accountId: "acct", update: { A: { password: "n3w" } } }],
      ["AddressBookAccount/set", { accountId: "acct", destroy: ["A"] }],
      ["AddressBook/set", { accountId: "acct", update: { B: { syncEnabled: true } } }],
      ["AddressBook/set", { accountId: "acct", update: { B: { removeMissing: 12 } } }],
      ["AddressBookAccount/set", { accountId: "acct", destroy: ["A"], removeImported: true }],
    ]);
  });

  it("asks for a preview, and says null when it can't", async () => {
    const answer = { status: "running", reason: null, report: null };
    const { client, sent } = await clientWith(2, () => answer);
    expect(await client.previewAddressBook("B")).toEqual(answer);
    await client.previewAddressBook("B", true);
    expect(sent.map((s) => s.methodCalls[0]![1])).toEqual([
      { accountId: "acct", addressBookId: "B", refresh: false },
      { accountId: "acct", addressBookId: "B", refresh: true },
    ]);
    const broken = await clientWith(2, () => {
      throw new Error("network down");
    });
    expect(await broken.client.previewAddressBook("B")).toBeNull();
  });

  it("reads the waiting cards with their contacts, and sends an answer", async () => {
    const q = { cardId: "K", name: "Both", addresses: ["ada@example.com"], hasOtherCard: false };
    const { client, sent } = await clientWith(2, ([name]) =>
      name === "Contact/get"
        ? { list: [{ id: "C2", addresses: [] }, { id: "C1", addresses: [] }] }
        : { list: [{ ...q, contactIds: ["C1", "C2", "deleted"] }], total: 7 },
    );
    expect(await client.addressBookQuestions("B", 5)).toEqual({
      questions: [{ ...q, contacts: [{ id: "C1", addresses: [] }, { id: "C2", addresses: [] }] }],
      total: 7,
    });
    expect(await client.answerAddressBookQuestion("K", ["C1"])).toBeNull();
    expect(sent.map((s) => s.methodCalls[0]!.slice(0, 2))).toEqual([
      ["AddressBook/questions", { accountId: "acct", addressBookId: "B", limit: 5 }],
      ["Contact/get", { accountId: "acct", ids: ["C1", "C2", "deleted"] }],
      ["AddressBook/answer", { accountId: "acct", cardId: "K", contactIds: ["C1"] }],
    ]);
  });

  it("reads the lost edits, with their contacts when they are of several, and acts on one", async () => {
    const e = { id: "E", op: "update", addressBookId: "B", contactId: "C", reason: "refused", at: "2026-12-25T00:00:00Z", name: null, details: [], canApply: true };
    const { client, sent } = await clientWith(2, ([name]) =>
      name === "Contact/get" ? { list: [{ id: "C", addresses: [] }] } : { list: [e, { ...e, id: "F", contactId: null }], total: 3 },
    );
    expect(await client.lostEdits(null, 5)).toEqual({ edits: [{ ...e, contact: { id: "C", addresses: [] } }, { ...e, id: "F", contactId: null, contact: null }], total: 3 });
    expect((await client.lostEdits("C"))?.total).toBe(3);
    expect(await client.applyLostEdit("E")).toBeNull();
    expect(await client.dismissLostEdit("E")).toBeNull();
    expect(sent.map((s) => s.methodCalls[0]!.slice(0, 2))).toEqual([
      ["AddressBook/lostEdits", { accountId: "acct", limit: 5 }],
      ["Contact/get", { accountId: "acct", ids: ["C"] }],
      ["AddressBook/lostEdits", { accountId: "acct", contactId: "C", limit: 20 }],
      ["AddressBook/applyLostEdit", { accountId: "acct", id: "E" }],
      ["AddressBook/dismissLostEdit", { accountId: "acct", id: "E" }],
    ]);
    const broken = await clientWith(2, () => {
      throw new Error("network down");
    });
    expect(await broken.client.lostEdits(null)).toBeNull();
    expect(await broken.client.applyLostEdit("E")).toBe("serverFail");
    const old = await clientWith(1, () => ({}));
    expect(await old.client.lostEdits(null)).toBeNull();
    expect(old.sent).toEqual([]);
  });

  it("adds a contact to an address book", async () => {
    const { client, sent } = await clientWith(2, () => ({}));
    expect(await client.addToAddressBook("B", "C", ["ada@example.com"])).toBeNull();
    expect(sent[0]!.methodCalls[0]!.slice(0, 2)).toEqual(["AddressBook/addContact", { accountId: "acct", addressBookId: "B", contactId: "C", addresses: ["ada@example.com"] }]);
    const broken = await clientWith(2, () => {
      throw new Error("network down");
    });
    expect(await broken.client.addToAddressBook("B", "C", [])).toBe("serverFail");
    expect(await client.deleteCard("K")).toBeNull();
    expect(sent[1]!.methodCalls[0]!.slice(0, 2)).toEqual(["AddressBook/deleteCard", { accountId: "acct", cardId: "K" }]);
    expect(await broken.client.deleteCard("K")).toBe("serverFail");
  });

  it("reads which addresses a card lacks, and adds them", async () => {
    const { client, sent } = await clientWith(2, () => ({ list: [{ cardId: "K", addressBookId: "B", addresses: ["a@example.com"] }] }));
    expect(await client.missingAddresses("C")).toEqual([{ cardId: "K", addressBookId: "B", addresses: ["a@example.com"] }]);
    expect(await client.addCardAddresses("K", ["a@example.com"])).toBeNull();
    expect(sent.map((s) => s.methodCalls[0]!.slice(0, 2))).toEqual([
      ["AddressBook/missingAddresses", { accountId: "acct", contactId: "C" }],
      ["AddressBook/addAddresses", { accountId: "acct", cardId: "K", addresses: ["a@example.com"] }],
    ]);
    const broken = await clientWith(2, () => {
      throw new Error("network down");
    });
    expect(await broken.client.missingAddresses("C")).toEqual([]);
    expect(await broken.client.addCardAddresses("K", [])).toBe("serverFail");
    const old = await clientWith(1, () => ({}));
    expect(await old.client.missingAddresses("C")).toEqual([]);
    expect(old.sent).toEqual([]);
  });

  it("takes a card from a contact", async () => {
    const { client, sent } = await clientWith(2, () => ({ cardId: "K", contactId: "N" }));
    expect(await client.detachCard("K")).toEqual({ contactId: "N" });
    expect(sent[0]!.methodCalls[0]!.slice(0, 2)).toEqual(["AddressBook/detachCard", { accountId: "acct", cardId: "K" }]);
    const broken = await clientWith(2, () => {
      throw new Error("network down");
    });
    expect(await broken.client.detachCard("K")).toEqual({ error: "serverFail" });
  });

  it("reads the deleted cards and puts one back", async () => {
    const { client, sent } = await clientWith(2, () => ({ list: [{ cardId: "K" }], total: 4 }));
    expect(await client.deletedCards(5)).toEqual({ cards: [{ cardId: "K" }], total: 4 });
    expect(await client.putBackCard("K")).toBeNull();
    expect(sent.map((s) => s.methodCalls[0]!.slice(0, 2))).toEqual([
      ["AddressBook/deletedCards", { accountId: "acct", limit: 5 }],
      ["AddressBook/putBackCard", { accountId: "acct", cardId: "K" }],
    ]);
    const broken = await clientWith(2, () => {
      throw new Error("network down");
    });
    expect(await broken.client.deletedCards()).toBeNull();
    expect(await broken.client.putBackCard("K")).toBe("serverFail");
    const old = await clientWith(1, () => ({}));
    expect(await old.client.deletedCards()).toBeNull();
    expect(old.sent).toEqual([]);
  });

  it("asks for no contacts when no card has any, and never throws", async () => {
    const { client, sent } = await clientWith(2, () => ({ list: [{ cardId: "K", name: "", addresses: [], contactIds: [], hasOtherCard: false }], total: 1 }));
    expect((await client.addressBookQuestions("B"))?.questions[0]?.contacts).toEqual([]);
    expect(sent).toHaveLength(1);
    const broken = await clientWith(2, () => {
      throw new Error("network down");
    });
    expect(await broken.client.addressBookQuestions("B")).toBeNull();
    expect(await broken.client.answerAddressBookQuestion("K", [])).toBe("serverFail");
  });

  it("returns the server's refusal, and a failure when nothing says it worked", async () => {
    const refusal = { type: "validationFailed", reason: "host", host: "books.example.net" };
    const refused = await clientWith(2, () => ({ notCreated: { n: refusal } }));
    expect(await refused.client.connectAddressBooks(signIn)).toEqual(refusal);
    const silent = await clientWith(2, () => ({}));
    expect(await silent.client.connectAddressBooks(signIn)).toEqual({ type: "serverFail" });
    expect(await silent.client.disconnectAddressBooks("A")).toEqual({ type: "serverFail" });
    const broken = await clientWith(2, () => {
      throw new Error("network down");
    });
    expect(await broken.client.addressBooks()).toBeNull();
    expect(await broken.client.setAddressBookSync("B", true)).toEqual({ type: "serverFail" });
  });
});
