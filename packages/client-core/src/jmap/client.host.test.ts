// SPDX-License-Identifier: AGPL-3.0-only

// The host interfaces (ADR-060 increment 2): cookie mode sends no Authorization
// header, bearer mode sends the provider's headers and retries once on a 401, a
// session naming another origin is refused in bearer mode, and `using` is computed.

import { describe, expect, it } from "vitest";

import { authorizedFetch, type AuthProvider, type HttpTransport } from "../host";
import { CAP_CORE, CAP_MAIL, CAP_PGP, CAP_SUBMISSION } from "./types";
import { JmapAuthError, JmapClient, JmapUnsupportedError } from "./client";

const ORIGIN = "https://mail.example.com";

function session(over: Record<string, unknown> = {}, caps: Record<string, unknown> = {}) {
  return {
    apiUrl: `${ORIGIN}/jmap`,
    downloadUrl: `${ORIGIN}/jmap/download/{accountId}/{blobId}/{name}?type={type}`,
    uploadUrl: `${ORIGIN}/jmap/upload/{accountId}/`,
    eventSourceUrl: `${ORIGIN}/jmap/eventsource/`,
    capabilities: { [CAP_CORE]: {}, [CAP_MAIL]: {}, [CAP_SUBMISSION]: {}, ...caps },
    accounts: { acct: {} },
    primaryAccounts: { "urn:ietf:params:jmap:mail": "acct" },
    username: "u",
    state: "s1",
    ...over,
  };
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

interface Seen {
  url: string;
  init: RequestInit;
}

/** A transport that answers the session fetch with `sess`, then every API call
 * from `api` in turn (the last answer repeats). */
function transportFor(sess: unknown, api: (() => Response)[], seen: Seen[]): HttpTransport {
  let n = 0;
  return {
    fetch: async (url, init) => {
      seen.push({ url, init: init ?? {} });
      if (url.endsWith("/jmap/session")) return json(sess);
      const make = api[Math.min(n++, api.length - 1)];
      return make ? make() : json({ methodResponses: [], sessionState: "s1" });
    },
  };
}

function bearer(verdict: "retry" | "signedOut", calls: { unauthorized: number }): AuthProvider {
  return {
    mode: "bearer",
    headers: async () => ({ Authorization: "Bearer tok" }),
    onUnauthorized: async () => {
      calls.unauthorized++;
      return verdict;
    },
  };
}

const ok = () => json({ methodResponses: [], sessionState: "s1" });
const unauthorized = () => new Response(null, { status: 401 });

describe("cookie mode (the web default)", () => {
  it("sends credentials: include and no Authorization header on every request", async () => {
    const seen: Seen[] = [];
    const client = new JmapClient({ transport: transportFor(session({ apiUrl: "/jmap" }), [ok], seen) });
    await client.connect();
    await client.request([]);
    await client.probeBlob("/jmap/download/x").catch(() => undefined);
    expect(seen.length).toBe(3);
    for (const { init } of seen) {
      expect(init.credentials).toBe("include");
      const headers = init.headers ?? {};
      expect(Object.keys(headers).map((h) => h.toLowerCase())).not.toContain("authorization");
    }
  });

  it("never asks a cookie AuthProvider for headers, even one that offers some", async () => {
    const seen: Seen[] = [];
    const auth: AuthProvider = {
      mode: "cookie",
      headers: async () => ({ Authorization: "Bearer nope" }),
      onUnauthorized: async () => "signedOut",
    };
    const client = new JmapClient({ auth, transport: transportFor(session({ apiUrl: "/jmap" }), [ok], seen) });
    await client.connect();
    expect(JSON.stringify(seen)).not.toContain("Bearer");
  });

  it("reads a 401 as signed out without consulting the provider", async () => {
    const calls = { unauthorized: 0 };
    const auth: AuthProvider = { ...bearer("retry", calls), mode: "cookie" };
    const client = new JmapClient({ auth, transport: transportFor(session({ apiUrl: "/jmap" }), [unauthorized], []) });
    await client.connect();
    await expect(client.request([])).rejects.toBeInstanceOf(JmapAuthError);
    expect(calls.unauthorized).toBe(0);
  });
});

describe("bearer mode", () => {
  it("sends the provider's headers and never credentials, on every request", async () => {
    const seen: Seen[] = [];
    const client = new JmapClient({
      origin: ORIGIN,
      auth: bearer("signedOut", { unauthorized: 0 }),
      transport: transportFor(session(), [ok], seen),
    });
    await client.connect();
    await client.request([]);
    expect(seen.length).toBe(2);
    expect(seen[0]?.url).toBe(`${ORIGIN}/jmap/session`);
    for (const { init } of seen) {
      expect((init.headers as Record<string, string>).Authorization).toBe("Bearer tok");
      expect("credentials" in init).toBe(false);
    }
  });

  it("retries exactly once after a 401 when the provider says retry", async () => {
    const calls = { unauthorized: 0 };
    const seen: Seen[] = [];
    const client = new JmapClient({
      origin: ORIGIN,
      auth: bearer("retry", calls),
      transport: transportFor(session(), [unauthorized, ok], seen),
    });
    await client.connect();
    await client.request([]);
    expect(calls.unauthorized).toBe(1);
    expect(seen.filter((s) => s.url === `${ORIGIN}/jmap`).length).toBe(2);
  });

  it("throws JmapAuthError after a second 401, asking the provider only once", async () => {
    const calls = { unauthorized: 0 };
    const seen: Seen[] = [];
    const client = new JmapClient({
      origin: ORIGIN,
      auth: bearer("retry", calls),
      transport: transportFor(session(), [unauthorized], seen),
    });
    await client.connect();
    await expect(client.request([])).rejects.toBeInstanceOf(JmapAuthError);
    expect(calls.unauthorized).toBe(1);
    expect(seen.filter((s) => s.url === `${ORIGIN}/jmap`).length).toBe(2);
  });

  it("throws JmapAuthError without retrying when the provider says signedOut", async () => {
    const calls = { unauthorized: 0 };
    const seen: Seen[] = [];
    const client = new JmapClient({
      origin: ORIGIN,
      auth: bearer("signedOut", calls),
      transport: transportFor(session(), [unauthorized], seen),
    });
    await client.connect();
    await expect(client.request([])).rejects.toBeInstanceOf(JmapAuthError);
    expect(calls.unauthorized).toBe(1);
    expect(seen.filter((s) => s.url === `${ORIGIN}/jmap`).length).toBe(1);
  });

  it("refuses a session whose URLs point at another origin", async () => {
    for (const field of ["apiUrl", "downloadUrl", "uploadUrl", "eventSourceUrl"]) {
      const client = new JmapClient({
        origin: ORIGIN,
        auth: bearer("signedOut", { unauthorized: 0 }),
        transport: transportFor(session({ [field]: "https://evil.example.net/x" }), [ok], []),
      });
      await expect(client.connect(), field).rejects.toThrow(/refused/);
      expect(client.currentSession).toBeNull();
    }
  });

  it("refuses every URL form a parser might resolve to another host (fail closed)", async () => {
    // Each would have been passed through untouched before: a scheme-relative
    // URL, backslash forms, "scheme:host" with no "//", a userinfo trick, a
    // look-alike host, whitespace and a control character.
    for (const bad of [
      "//evil.example.net/jmap",
      "\\\\evil.example.net/jmap",
      "/\\evil.example.net/jmap",
      "https:evil.example.net/jmap",
      `${ORIGIN}@evil.example.net/jmap`,
      `${ORIGIN}.evil.example.net/jmap`,
      " /jmap",
      "/jmap\u0000",
    ]) {
      const client = new JmapClient({
        origin: ORIGIN,
        auth: bearer("signedOut", { unauthorized: 0 }),
        transport: transportFor(session({ apiUrl: bad }), [ok], []),
      });
      await expect(client.connect(), bad).rejects.toThrow(/refused/);
    }
  });

  it("never sends a bearer request off the configured origin, whatever URL reaches the transport", async () => {
    const seen: string[] = [];
    const transport: HttpTransport = { fetch: async (url) => (seen.push(url), json({})) };
    const auth = bearer("signedOut", { unauthorized: 0 });
    for (const bad of ["//evil.example.net/x", "https://evil.example.net/x", `${ORIGIN}.evil.example.net/x`, "/relative"]) {
      await expect(authorizedFetch(transport, auth, bad, {}, ORIGIN), bad).rejects.toThrow(/refused/);
    }
    await expect(authorizedFetch(transport, auth, `${ORIGIN}/jmap`, {}, ORIGIN)).resolves.toBeDefined();
    expect(seen).toEqual([`${ORIGIN}/jmap`]);
  });

  it("never follows a redirect in bearer mode, and leaves cookie mode as it was", async () => {
    const seen: RequestInit[] = [];
    const transport: HttpTransport = { fetch: async (_u, init) => (seen.push(init ?? {}), json({})) };
    await authorizedFetch(transport, bearer("signedOut", { unauthorized: 0 }), `${ORIGIN}/jmap`, {}, ORIGIN);
    expect(seen[0]!.redirect).toBe("error");
    await authorizedFetch(transport, { mode: "cookie", headers: async () => ({}), onUnauthorized: async () => "signedOut" }, "/jmap", {});
    expect(seen[1]!.redirect).toBeUndefined();
  });

  it("keeps a request's headers in bearer mode whatever form they come in", async () => {
    const seen: RequestInit[] = [];
    const transport: HttpTransport = { fetch: async (_u, init) => (seen.push(init ?? {}), json({})) };
    const auth = bearer("signedOut", { unauthorized: 0 });
    for (const headers of [new Headers({ "Content-Type": "text/plain" }), [["Content-Type", "text/plain"]] as [string, string][], { "Content-Type": "text/plain" }]) {
      await authorizedFetch(transport, auth, `${ORIGIN}/up`, { headers }, ORIGIN);
    }
    for (const init of seen) {
      const h = init.headers as Record<string, string>;
      expect(h["content-type"] ?? h["Content-Type"]).toBe("text/plain");
      expect(h.Authorization).toBe("Bearer tok");
    }
  });

  it("resolves a relative session against the origin and needs an origin at all", async () => {
    const client = new JmapClient({
      origin: `${ORIGIN}/`,
      auth: bearer("signedOut", { unauthorized: 0 }),
      transport: transportFor(session({ apiUrl: "/jmap" }), [ok], []),
    });
    expect((await client.connect()).apiUrl).toBe(`${ORIGIN}/jmap`);
    expect(() => new JmapClient({ auth: bearer("signedOut", { unauthorized: 0 }) })).toThrow(/origin/);
  });

  it("sends blob uploads through the transport with the headers", async () => {
    const seen: Seen[] = [];
    const client = new JmapClient({
      origin: ORIGIN,
      auth: bearer("signedOut", { unauthorized: 0 }),
      transport: transportFor(session(), [() => json({ accountId: "acct", blobId: "b", type: "text/plain", size: 1 })], seen),
    });
    await client.connect();
    await client.upload(new Blob(["x"], { type: "text/plain" }));
    const up = seen.find((s) => s.url.includes("/upload/"));
    expect((up?.init.headers as Record<string, string>).Authorization).toBe("Bearer tok");
    expect(up && "credentials" in up.init).toBe(false);
  });
});

describe("computed using and supports()", () => {
  it("sends only the capabilities the session advertises, in the client's order", async () => {
    const bodies: { using: string[] }[] = [];
    const t: HttpTransport = {
      fetch: async (url, init) => {
        if (url.endsWith("/jmap/session")) return json(session({ apiUrl: "/jmap" }));
        bodies.push(JSON.parse(String(init?.body)));
        return ok();
      },
    };
    const client = new JmapClient({ transport: t });
    await client.connect();
    await client.request([]);
    expect(bodies[0]?.using).toEqual([CAP_CORE, CAP_MAIL, CAP_SUBMISSION]);
  });

  it("supports() reads the session, and a revision when given", async () => {
    const client = new JmapClient({
      transport: transportFor(session({ apiUrl: "/jmap" }, { [CAP_PGP]: { revision: 3 }, "urn:x:old": {} }), [ok], []),
    });
    expect(client.supports(CAP_MAIL)).toBe(false); // before connect()
    await client.connect();
    expect(client.supports(CAP_MAIL)).toBe(true);
    expect(client.supports("urn:mailroom:calendar")).toBe(false);
    expect(client.supports(CAP_PGP, 3)).toBe(true);
    expect(client.supports(CAP_PGP, 4)).toBe(false);
    expect(client.supports("urn:x:old", 1)).toBe(true);
    expect(client.supports("urn:x:old", 2)).toBe(false);
  });

  it("refuses a method whose capability is not advertised before any request", async () => {
    const seen: Seen[] = [];
    const client = new JmapClient({ transport: transportFor(session({ apiUrl: "/jmap" }), [ok], seen) });
    await client.connect();
    const before = seen.length;
    const err = await client
      .request([{ name: "UserKey/get", args: {}, id: "c0" }], [CAP_CORE, CAP_PGP])
      .catch((e: unknown) => e);
    expect(err).toBeInstanceOf(JmapUnsupportedError);
    expect((err as JmapUnsupportedError).urn).toBe(CAP_PGP);
    expect(seen.length).toBe(before);
  });
});
