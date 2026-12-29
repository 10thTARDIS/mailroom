// SPDX-License-Identifier: AGPL-3.0-only
//
// THE CLIENT-CORE COMPATIBILITY SCENARIOS (ADR-060 section 5).
//
// What this proves: the package, installed from its packed tarball into a fresh
// project and imported only through its published entry points, works against the
// real server with a device signed in through the real app sign-in flow (ADR-061).
// Every server-side fact is read from the server, never from what the client
// believes: a store that agrees with itself proves nothing.
//
// The scenarios share one server, one operator and one signed-in device, and run
// in order; each one leaves the mailbox in a state the next expects. Test data is
// synthetic (seed/Inbox).
import { beforeAll, describe, expect, it } from "vitest";
import { JmapClient, downloadUrl, eventSourceUrl, uploadBlob, uploadUrl } from "@mailroom/client-core/jmap";
import { authorizedFetch, onOrigin } from "@mailroom/client-core/host";
import { fetchEventStream, type PushHandlers } from "@mailroom/client-core/sync";
import type { Email } from "@mailroom/client-core/jmap";
import { makeApp, waitFor, type App } from "./app";
import { env } from "./env";
import { newDevice, type Device } from "./device";

const CAP_MAIL = "urn:ietf:params:jmap:mail";
const CAP_CORE = "urn:ietf:params:jmap:core";

let dev: Device; // the device the scenarios sign in as
let app: App;
let second: App; // "a second client": another device of the same user
let secondDev: Device;
let accountId = "";

const subjects = (a: App): string[] => Object.values(a.store.getState().emails).map((e) => e.subject);
function byEmailSubject(a: App, subject: string): Email {
  const e = Object.values(a.store.getState().emails).find((x) => x.subject === subject);
  if (!e) throw new Error(`no loaded message with subject ${JSON.stringify(subject)}; have ${JSON.stringify(subjects(a))}`);
  return e;
}
/** The server's own record of a message, bypassing every client cache. */
async function serverEmail(c: JmapClient, id: string): Promise<Email> {
  const r = await c.emailGet({ accountId, ids: [id], properties: ["id", "threadId", "mailboxIds", "keywords", "labelIds", "subject"] });
  const e = r.list[0];
  if (!e) throw new Error(`the server has no message ${id}`);
  return e;
}
function mailboxByRole(a: App, role: string): string {
  const m = Object.values(a.store.getState().mailboxes).find((x) => x.role === role);
  if (!m) throw new Error(`no ${role} mailbox`);
  return m.id;
}

beforeAll(async () => {
  dev = await newDevice("Compat device");
  secondDev = await newDevice("Compat second device");
  app = makeApp(dev);
  second = makeApp(secondDev, { push: false });
});

describe("sign-in and the bearer gate", () => {
  it("issues a device token pair through authorize, consent, code and PKCE", () => {
    expect(dev.access).toMatch(/^mrd_/);
    expect(dev.refresh).toMatch(/^mrdr_/);
    expect(dev.access).not.toEqual(secondDev.access);
    // Which sign-in produced the device is itself asserted: on the current package
    // it is the package's own, bound to a key; on a previous release the hand-written one.
    expect(dev.kind).toBe(env.kind === "current" ? "package" : "handwritten");
    expect(dev.scheme).toBe(env.kind === "current" ? "DPoP" : "Bearer");
  });

  it("is the bearer token that authenticates, not dev-auth's open door (negative control)", async () => {
    // Under dev-auth a request with NO credential is the operator, so a suite that
    // never sent its token would pass. A WRONG token must be refused, and the
    // device the token belongs to must be listed: that is the observable that
    // separates "authenticated as the device" from "no authentication happened".
    const bad = await fetch(new URL("/jmap/session", env.origin), { headers: { Authorization: "Bearer mrd_not-a-real-token" } });
    expect(bad.status).toBe(401);
    const sessionUrl = new URL("/jmap/session", env.origin);
    // The device's own headers: a DPoP proof for this very request when it is key-bound.
    const good = await fetch(sessionUrl, { headers: await dev.headers({ method: "GET", url: sessionUrl.toString() }) });
    expect(good.status).toBe(200);
    if (dev.scheme === "DPoP") {
      // A bound token is no bearer token: presented as one it is refused.
      const asBearer = await fetch(sessionUrl, { headers: { Authorization: `Bearer ${dev.access}` } });
      expect(asBearer.status).toBe(401);
    }
  });
});

describe("connect", () => {
  it("fetches the session and binds it to the configured origin", async () => {
    const session = await app.client.connect();
    expect(session.capabilities[CAP_CORE]).toBeTruthy();
    expect(session.capabilities[CAP_MAIL]).toBeTruthy();
    expect(app.client.supports(CAP_MAIL)).toBe(true);
    // Probe self-check (COMPAT_PROBE=extra-capability, see the script): when the
    // server was made to advertise an unknown capability, prove it really did, so a
    // green run means "the client ignored it" and not "it was never sent".
    if (env.probe === "extra-capability") {
      expect(session.capabilities["urn:example:unknown-extension"]).toBeTruthy();
      expect(app.client.supports("urn:example:unknown-extension")).toBe(true);
    }
    accountId = app.client.accountId;
    expect(accountId).toMatch(/^[0-9A-Z]{26}$/);
    for (const url of [session.apiUrl, session.downloadUrl, session.uploadUrl, session.eventSourceUrl]) {
      expect(onOrigin(url, env.origin)).toBe(true);
    }
  });

  it("sent every request with the bearer token and none in cookie mode", () => {
    expect(app.transport.sent.length).toBeGreaterThan(0);
    for (const r of app.transport.sent) {
      expect(r.authorization, r.url).toBe(`${dev.scheme} ${dev.access}`);
      expect(r.credentials, r.url).toBeNull();
    }
  });

  it("lists the signed-in device on the server", async () => {
    expect(app.client.supports("urn:mailroom:devices")).toBe(true);
    const list = await app.client.signedInDevices();
    expect(list, "SignedInDevice/get failed").not.toBeNull();
    const mine = list!.find((d) => d.deviceName === "Compat device");
    expect(mine, JSON.stringify(list)).toBeTruthy();
    expect(mine!.kind).toBe("app");
  });
});

describe("initial sync, views and threads", () => {
  it("syncs mailboxes and the inbox, and opens the event stream", async () => {
    await app.sync.start({ kind: "role", role: "inbox" });
    const st = app.store.getState();
    expect(st.conn).toBe("online");
    for (const role of ["inbox", "archive", "trash", "drafts", "sent"]) mailboxByRole(app, role);
    expect(Object.keys(st.identities).length).toBeGreaterThan(0);
    expect(st.list.total).toBe(8);
    expect(subjects(app)).toEqual(expect.arrayContaining(["Quarterly planning", "Lunch", "Notes attached"]));
    await waitFor("the event stream to open", () => app.sync.pushing);
    expect(st.cursor.Email).toMatch(/^s:\d+$/);
  });

  it("runs view queries: unread, starred, and a mailbox", async () => {
    await app.sync.loadView({ kind: "unread" });
    expect(app.store.getState().list.total).toBe(8);
    await app.sync.loadView({ kind: "starred" });
    expect(app.store.getState().list.total).toBe(0);
    await app.sync.loadView({ kind: "role", role: "inbox" });
    expect(app.store.getState().list.ids.length).toBe(8);
  });

  it("offers no search by meaning on a server where it is off", async () => {
    // Raw as well as through the package: an older one doesn't know about it.
    const cap = app.client.currentSession?.capabilities["urn:mailroom:search"] as { operators: string[]; revision: number };
    expect(cap.revision).toBeGreaterThanOrEqual(2);
    expect(cap.operators).not.toContain("about");
    if (env.kind === "current") expect(app.client.findsByMeaning()).toBe(false);
    // Asked anyway, it is refused, never answered as if the clause weren't there.
    await app.sync.loadView({ kind: "search", query: "about:lunch" });
    expect(app.store.getState().list.ids).toEqual([]);
    expect(app.store.getState().list.error !== null || app.store.getState().list.searchUnavailable).toBe(true);
    await app.sync.loadView({ kind: "role", role: "inbox" });
    expect(app.store.getState().list.error).toBeNull();
  });

  it("reads a thread, with its bodies", async () => {
    const e = byEmailSubject(app, "Quarterly planning");
    await app.sync.loadThread(e.threadId, e.id);
    const thread = Object.values(app.store.getState().emails).filter((x) => x.threadId === e.threadId);
    expect(thread.map((x) => x.subject).sort()).toEqual(["Quarterly planning", "Re: Quarterly planning"]);
    const text = JSON.stringify(thread.map((x) => (x as unknown as { bodyValues?: unknown }).bodyValues));
    expect(text).toContain("Thursday works for me");
  });
});

describe("changing mail", () => {
  it("labels a message", async () => {
    const label = await app.actions.createLabel("Compat work");
    expect(label).toBeTruthy();
    const e = byEmailSubject(app, "Lunch");
    await app.actions.applyLabel([e.id], label!, true);
    expect(await app.actions.settle()).toBe(true);
    const onServer = await serverEmail(app.client, e.id);
    expect(Object.keys(onServer.labelIds ?? {})).toContain(label!.id);
    // ...and a query by that label's keyword finds it, and only it. (The label VIEW
    // goes through the search index, which this server build does not have.)
    expect(label!.keyword).toBeTruthy();
    const found = await app.client.emailQuery({ accountId, filter: { hasKeyword: label!.keyword! } });
    expect(found.ids).toEqual([e.id]);
  });

  it("archives a message", async () => {
    const e = byEmailSubject(app, "Weekend hike");
    expect(await app.actions.archive([e.id])).toBe(true);
    expect(await app.actions.settle()).toBe(true);
    const onServer = await serverEmail(app.client, e.id);
    expect(Object.keys(onServer.mailboxIds)).toEqual([mailboxByRole(app, "archive")]);
  });

  it("moves a message to the trash and back to the inbox", async () => {
    // A trash is a state the server tracks (ADR-009), not a changed mailboxIds map:
    // the message leaves every ordinary query and returns on restore. (The Trash
    // FOLDER listing needs the IMAP provenance a synced message has and a seeded
    // one does not, so it is not asserted here.)
    const e = byEmailSubject(app, "Room booking");
    const listed = async (role: "inbox"): Promise<string[]> => {
      const r = await app.client.emailQuery({ accountId, filter: { inMailbox: mailboxByRole(app, role) } });
      return r.ids;
    };
    expect(await listed("inbox")).toContain(e.id);
    await app.actions.trash([e.id]);
    expect(await app.actions.settle()).toBe(true);
    expect(await listed("inbox")).not.toContain(e.id);
    expect(await app.actions.restoreToInbox([e.id])).toBe(true);
    expect(await app.actions.settle()).toBe(true);
    expect(await listed("inbox")).toContain(e.id);
  });
});

describe("offline queue", () => {
  it("holds an action through an outage and replays it when the network returns", async () => {
    const e = byEmailSubject(app, "Invoice 1001");
    app.transport.down = true;
    await app.actions.setFlagged([e.id], true);
    // Held: queued locally, optimistic in the store, and the server has not heard.
    expect((await app.queue.list()).length).toBeGreaterThan(0);
    expect(app.store.getState().queue.length).toBeGreaterThan(0);
    const before = app.transport.sent.length;
    await new Promise((r) => setTimeout(r, 1500)); // a retry fires into the outage
    expect(app.transport.sent.length).toBeGreaterThan(before);
    await second.client.connect();
    expect(Object.keys((await serverEmail(second.client, e.id)).keywords)).not.toContain("$flagged");

    app.transport.down = false;
    await waitFor("the queue to replay", async () => (await app.queue.list()).length === 0, 30_000);
    expect(Object.keys((await serverEmail(second.client, e.id)).keywords)).toContain("$flagged");
  });
});

describe("draft and send", () => {
  it.skipIf(!env.send)("saves a draft and sends a message that the SMTP sink receives", async () => {
    await fetch(`${env.sinkUrl}/messages`, { method: "DELETE" });
    const identity = Object.values(app.store.getState().identities).find((i) => i.enabled) ?? Object.values(app.store.getState().identities)[0]!;
    const from = { name: identity.name, email: identity.email };
    const draft = await app.actions.saveDraft({
      previousDraftId: null,
      from,
      to: [{ name: "Sink Recipient", email: "recipient@example.net" }],
      subject: "Compat draft",
      text: "A draft body.",
    });
    expect(draft.ok).toBe(true);
    const draftEmail = await serverEmail(app.client, (draft as { draftId: string }).draftId);
    expect(Object.keys(draftEmail.mailboxIds)).toEqual([mailboxByRole(app, "drafts")]);

    const out = await app.actions.sendMessage({
      from,
      to: [{ name: "Sink Recipient", email: "recipient@example.net" }],
      subject: "Compat send",
      text: "Hello from the compatibility suite.",
      identityId: identity.id,
    });
    expect(out?.refused).toBeFalsy();
    expect(out?.submissionId).toBeTruthy();
    const got = await waitFor(
      "the SMTP sink to receive the message",
      async () => {
        const msgs = (await (await fetch(`${env.sinkUrl}/messages`)).json()) as { from: string; to: string[]; data: string }[];
        return msgs.find((m) => m.data.includes("Subject: Compat send"));
      },
      30_000,
    );
    expect(got.to).toEqual(["recipient@example.net"]);
    expect(got.data).toContain("Hello from the compatibility suite.");
  });
});

describe("another client's changes", () => {
  it("reaches /changes and the store when a second client changes a message", async () => {
    const e = byEmailSubject(app, "Newsletter June");
    await second.client.connect();
    const before = app.store.getState().cursor.Email;
    const r = await second.client.emailSet({ accountId, update: { [e.id]: { "keywords/$seen": true } } });
    expect(r.updated && Object.keys(r.updated)).toContain(e.id);

    // The raw protocol: Email/changes from the cursor the first client holds.
    const ch = await app.client.emailChanges({ accountId, sinceState: before! });
    expect([...ch.created, ...ch.updated]).toContain(e.id);
    expect(ch.newState).not.toEqual(before);

    // The sync engine: one poll brings the change into the store.
    await app.sync.poll();
    await waitFor("the store to show the message read", () => app.store.getState().emails[e.id]?.keywords?.["$seen"] === true);
    expect(app.store.getState().cursor.Email).not.toEqual(before);
  });
});

describe("event stream", () => {
  it("pushes a state change that the engine applies without a poll", async () => {
    // The engine polls every 10 minutes in this suite, so anything that arrives in
    // seconds arrived by push. A bare stream of our own sees the raw StateChange.
    const seen: string[] = [];
    const session = app.client.currentSession!;
    const handlers: PushHandlers = { onOpen: () => {}, onError: () => {}, onState: (d) => seen.push(d) };
    const channel = fetchEventStream(app.transport, dev, { origin: env.origin, retryMs: 500 })(
      eventSourceUrl(session, { types: ["Email"] }),
      handlers,
    );
    expect(channel).not.toBeNull();
    try {
      await new Promise((r) => setTimeout(r, 500));
      const e = byEmailSubject(app, "Room booking");
      await second.client.emailSet({ accountId, update: { [e.id]: { "keywords/$flagged": true } } });
      const raw = await waitFor("a StateChange on the raw stream", () => seen[0], 15_000);
      const sc = JSON.parse(raw) as { "@type": string; changed: Record<string, Record<string, string>> };
      expect(sc["@type"]).toBe("StateChange");
      expect(sc.changed[accountId]?.Email).toMatch(/^s:\d+$/);
      // And the engine's own stream applied it: the star is in its store, unpolled.
      await waitFor("the engine to apply the pushed change", () => app.store.getState().emails[e.id]?.keywords?.["$flagged"] === true, 15_000);
    } finally {
      channel!.close();
    }
  });
});

describe("blobs", () => {
  it("uploads a blob and downloads the same bytes", async () => {
    const session = app.client.currentSession!;
    const bytes = new Uint8Array(4096).map((_, i) => (i * 7) % 251);
    const doFetch = (url: string, init?: RequestInit) => authorizedFetch(app.transport, dev, url, init, env.origin);
    const up = await uploadBlob(doFetch, uploadUrl(session, accountId), new Blob([bytes], { type: "application/octet-stream" }));
    expect(up.size).toBe(bytes.length);
    expect(up.blobId).toBeTruthy();
    const res = await doFetch(downloadUrl(session, accountId, up.blobId, "compat.bin", "application/octet-stream"));
    expect(res.status).toBe(200);
    expect(new Uint8Array(await res.arrayBuffer())).toEqual(bytes);
  });

  it("downloads a seeded attachment by its part blob id", async () => {
    const e = byEmailSubject(app, "Notes attached");
    const r = await app.client.emailGet({ accountId, ids: [e.id], properties: ["attachments"] });
    const att = (r.list[0] as unknown as { attachments?: { blobId: string; name: string; type: string }[] }).attachments?.[0];
    expect(att?.name).toBe("notes.txt");
    const res = await authorizedFetch(app.transport, dev, downloadUrl(app.client.currentSession!, accountId, att!.blobId, att!.name, att!.type), {}, env.origin);
    expect(res.status).toBe(200);
    expect(await res.text()).toContain("synthetic attachment body");
  });
});

describe("cannotCalculateChanges", () => {
  it("is answered for a state the server cannot calculate from, and the engine recovers", async () => {
    // The server's answer, raw: a state it cannot continue from is the RFC 8620
    // method error, not an empty change set.
    const raw = await app.client.request([{ name: "Email/changes", args: { accountId, sinceState: "not-a-state" }, id: "x" }]);
    expect((raw[0]?.error as { type?: string } | undefined)?.type).toBe("cannotCalculateChanges");

    // The engine: hand it a cursor the server cannot honor, change something from
    // the other client, and one poll must re-establish the cursor and show the change.
    const e = byEmailSubject(app, "Lunch");
    const cursor = { ...app.store.getState().cursor, Email: "not-a-state", Mailbox: "not-a-state" };
    app.store.setCursor(cursor);
    await second.client.emailSet({ accountId, update: { [e.id]: { "keywords/$seen": true } } });
    await app.sync.poll();
    await waitFor("the cursor to be re-established", () => /^s:\d+$/.test(app.store.getState().cursor.Email ?? ""));
    await waitFor("the change to appear after recovery", async () => {
      await app.sync.poll();
      return app.store.getState().emails[e.id]?.keywords?.["$seen"] === true;
    });
    expect(app.store.getState().conn).toBe("online");
  });
});

describe("access token refresh", () => {
  it("refreshes once on a 401 with an attempt_id and retries the request", async () => {
    const d = await newDevice("Compat refresh device");
    const oldRefresh = d.refresh!;
    d.setAccess("mrd_stale-access-token-that-the-server-does-not-know");
    const a = makeApp(d, { push: false });
    const session = await a.client.connect(); // 401 -> refresh -> retry
    expect(session.capabilities[CAP_MAIL]).toBeTruthy();
    expect(d.refreshes).toHaveLength(1);
    expect(d.refreshes[0]!.outcome).toBe("ok");
    expect(d.refreshes[0]!.attemptId).toMatch(/^[A-Za-z0-9_.~-]{16,128}$/);
    expect(d.refresh).not.toEqual(oldRefresh); // rotated
    expect(d.access).not.toContain("stale");
    const sent = a.transport.sent.filter((r) => r.url.endsWith("/jmap/session"));
    expect(sent).toHaveLength(2); // the 401 and the one retry, never a third

    // The server's idempotent-retry rule: the SAME attempt_id presented again for
    // the consumed token returns the same pair; a refresh without one is refused.
    const again = await d.rawRefresh(oldRefresh, d.refreshes[0]!.attemptId);
    expect(again.kind).toBe("ok");
    if (again.kind === "ok") expect(again.tokens.access).toEqual(d.access);
    const noAttempt = await d.rawRefresh(d.refresh!, null);
    expect(noAttempt.kind).not.toBe("ok");
  });
});
