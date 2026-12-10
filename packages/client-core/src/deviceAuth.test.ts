// SPDX-License-Identifier: AGPL-3.0-only

// THE APP'S DEVICE SIGN-IN (ADR-061 section 4): single-flight refresh, one
// attempt id per refresh reused on its retry, invalid_grant (and only that)
// signs the device out and wipes it, nothing else does, and the token endpoint
// is on the server's origin.

import { describe, expect, it, vi } from "vitest";

import { createDeviceAuth, DeviceRefreshUnavailable, type DeviceTokens } from "./deviceAuth";
import type { HttpTransport } from "./host";
import { JmapAuthError, JmapClient } from "./jmap/client";

const ORIGIN = "https://mail.example.com";
const NOW = 1_800_000_000_000;

function memoryStore(initial: DeviceTokens | null) {
  let t = initial;
  return { load: () => t, save: (n: DeviceTokens) => (t = n), clear: () => (t = null), peek: () => t };
}
const fresh = (): DeviceTokens => ({ accessToken: "mrd_a", accessExpiresAt: NOW + 3_600_000, refreshToken: "mrdr_1" });
const stale = (): DeviceTokens => ({ ...fresh(), accessExpiresAt: NOW + 10_000 });
const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const pair = (n: number) => json({ access_token: `mrd_${n}`, token_type: "Bearer", expires_in: 3600, refresh_token: `mrdr_${n}` });

type Post = { url: string; body: string; redirect?: string };
function tokenTransport(answers: Array<() => Response | Promise<Response>>, posts: Post[]): HttpTransport {
  return {
    fetch: async (url, init) => {
      posts.push({ url, body: String(init?.body ?? ""), redirect: init?.redirect });
      const next = answers.shift();
      if (!next) throw new Error("unexpected request " + url);
      return next();
    },
  };
}
const field = (body: string, k: string) => new URLSearchParams(body).get(k);
let n = 0;
const random = { uuid: () => `attempt-${++n}-0123456789abcdef` };

describe("device sign-in", () => {
  it("sends the access token, and refreshes it shortly before it expires, storing the rotated pair", async () => {
    const posts: Post[] = [];
    const store = memoryStore(stale());
    const auth = createDeviceAuth({ transport: tokenTransport([() => pair(2)], posts), origin: ORIGIN, clientId: "https://apps.example.com/ios.json", store, onSignedOut: vi.fn(), random, now: () => NOW });
    expect(await auth.headers()).toEqual({ Authorization: "Bearer mrd_2" });
    expect(posts).toHaveLength(1);
    expect(posts[0]!.url).toBe(`${ORIGIN}/oauth/token`);
    expect(field(posts[0]!.body, "grant_type")).toBe("refresh_token");
    expect(field(posts[0]!.body, "refresh_token")).toBe("mrdr_1");
    expect(field(posts[0]!.body, "client_id")).toBe("https://apps.example.com/ios.json");
    expect(store.peek()?.refreshToken).toBe("mrdr_2");
    // A redirect would replay the refresh token elsewhere: never followed.
    expect(posts[0]!.redirect).toBe("error");
    // Fresh now: no second refresh.
    expect(await auth.headers()).toEqual({ Authorization: "Bearer mrd_2" });
    expect(posts).toHaveLength(1);
  });

  it("refreshes once for any number of concurrent callers (single-flight)", async () => {
    const posts: Post[] = [];
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    const store = memoryStore(fresh());
    const auth = createDeviceAuth({ transport: tokenTransport([async () => (await gate, pair(3))], posts), origin: ORIGIN, clientId: "c", store, onSignedOut: vi.fn(), random, now: () => NOW });
    const all = Promise.all([auth.onUnauthorized(), auth.onUnauthorized(), auth.onUnauthorized()]);
    release();
    expect(await all).toEqual(["retry", "retry", "retry"]);
    expect(posts).toHaveLength(1);
  });

  it("retries a lost refresh once with the SAME attempt id, and uses a new one for the next refresh", async () => {
    const posts: Post[] = [];
    const store = memoryStore(fresh());
    const auth = createDeviceAuth({
      transport: tokenTransport([() => Promise.reject(new Error("network down")), () => pair(4), () => pair(5)], posts),
      origin: ORIGIN, clientId: "c", store, onSignedOut: vi.fn(), random, now: () => NOW,
    });
    expect(await auth.onUnauthorized()).toBe("retry");
    expect(posts).toHaveLength(2);
    expect(field(posts[0]!.body, "attempt_id")).toBe(field(posts[1]!.body, "attempt_id"));
    expect(field(posts[0]!.body, "attempt_id")!.length).toBeGreaterThanOrEqual(16);
    expect(await auth.onUnauthorized()).toBe("retry");
    expect(field(posts[2]!.body, "attempt_id")).not.toBe(field(posts[0]!.body, "attempt_id"));
  });

  it("signs out and wipes on invalid_grant, and only then", async () => {
    const posts: Post[] = [];
    const store = memoryStore(fresh());
    const onSignedOut = vi.fn();
    const auth = createDeviceAuth({ transport: tokenTransport([() => json({ error: "invalid_grant" }, 400)], posts), origin: ORIGIN, clientId: "c", store, onSignedOut, random, now: () => NOW });
    expect(await auth.onUnauthorized()).toBe("signedOut");
    expect(store.peek()).toBeNull();
    expect(onSignedOut).toHaveBeenCalledTimes(1);
  });

  it("never signs out on a 5xx, temporarily_unavailable, a rate limit, another 400 or a network failure", async () => {
    for (const answer of [
      () => json({ error: "temporarily_unavailable" }, 503),
      () => json({}, 500),
      () => json({ error: "slow_down" }, 429),
      () => json({ error: "invalid_request" }, 400),
      () => Promise.reject(new Error("offline")),
    ]) {
      const store = memoryStore(fresh());
      const onSignedOut = vi.fn();
      const auth = createDeviceAuth({ transport: tokenTransport([answer, answer], []), origin: ORIGIN, clientId: "c", store, onSignedOut, random, now: () => NOW });
      await expect(auth.onUnauthorized()).rejects.toBeInstanceOf(DeviceRefreshUnavailable);
      expect(store.peek()?.refreshToken).toBe("mrdr_1");
      expect(onSignedOut).not.toHaveBeenCalled();
    }
  });

  it("the app's own sign-out revokes the refresh token and wipes, even when the revoke fails", async () => {
    const posts: Post[] = [];
    const store = memoryStore(fresh());
    const onSignedOut = vi.fn();
    const auth = createDeviceAuth({ transport: tokenTransport([() => Promise.reject(new Error("offline"))], posts), origin: ORIGIN, clientId: "c", store, onSignedOut, random, now: () => NOW });
    await auth.signOut();
    expect(posts[0]!.url).toBe(`${ORIGIN}/oauth/revoke`);
    expect(field(posts[0]!.body, "token")).toBe("mrdr_1");
    expect(posts[0]!.redirect).toBe("error");
    expect(store.peek()).toBeNull();
    expect(onSignedOut).toHaveBeenCalledTimes(1);
  });

  it("with JmapClient: a 401 from the API refreshes and retries; a refresh's invalid_grant ends in JmapAuthError", async () => {
    const session = {
      capabilities: { "urn:ietf:params:jmap:core": {}, "urn:ietf:params:jmap:mail": {} },
      accounts: { acct: { name: "a", isPersonal: true, isReadOnly: false, accountCapabilities: {} } },
      primaryAccounts: { "urn:ietf:params:jmap:mail": "acct" }, username: "u",
      apiUrl: `${ORIGIN}/jmap`, downloadUrl: `${ORIGIN}/d`, uploadUrl: `${ORIGIN}/u`, eventSourceUrl: `${ORIGIN}/e`, state: "s",
    };
    const seen: Array<{ url: string; auth?: string }> = [];
    const queue: Array<() => Response> = [
      () => json(session),
      () => json({}, 401), // the access token expired
      () => pair(6), // the refresh
      () => json({ methodResponses: [], sessionState: "s" }), // the retry
    ];
    const transport: HttpTransport = {
      fetch: async (url, init) => {
        seen.push({ url, auth: (init?.headers as Record<string, string> | undefined)?.Authorization });
        return queue.shift()!();
      },
    };
    const store = memoryStore(fresh());
    const onSignedOut = vi.fn();
    const auth = createDeviceAuth({ transport, origin: ORIGIN, clientId: "c", store, onSignedOut, random, now: () => NOW });
    const client = new JmapClient({ transport, auth, origin: ORIGIN });
    await client.connect();
    await client.request([]);
    expect(seen.map((s) => s.url)).toEqual([`${ORIGIN}/jmap/session`, `${ORIGIN}/jmap`, `${ORIGIN}/oauth/token`, `${ORIGIN}/jmap`]);
    expect(seen[3]!.auth).toBe("Bearer mrd_6");
    expect(onSignedOut).not.toHaveBeenCalled();

    queue.push(() => json({}, 401), () => json({ error: "invalid_grant" }, 400));
    await expect(client.request([])).rejects.toBeInstanceOf(JmapAuthError);
    expect(onSignedOut).toHaveBeenCalledTimes(1);
    expect(store.peek()).toBeNull();
  });

  it("needs the server's origin, and posts to nowhere else", () => {
    expect(() => createDeviceAuth({ transport: tokenTransport([], []), origin: "", clientId: "c", store: memoryStore(null), onSignedOut: vi.fn() })).toThrow(/origin/);
  });
});
