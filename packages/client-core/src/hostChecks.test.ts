// SPDX-License-Identifier: AGPL-3.0-only

// Runtimes that are not browsers (ADR-077): some follow a redirect they were told to
// refuse, and some have only half of `crypto`.

import { afterEach, describe, expect, it, vi } from "vitest";

import { createDeviceAuth } from "./deviceAuth";
import type { DeviceTokens } from "./deviceAuth";
import { createDpopProof } from "./dpop";
import { authorizedFetch, cookieAuth } from "./host";
import type { AuthProvider, HttpTransport } from "./host";
import { randomId } from "./hostChecks";

const ORIGIN = "https://mail.example.com";
const bearer: AuthProvider = { mode: "bearer", headers: async () => ({}), onUnauthorized: async () => "signedOut" };

/** A transport that answers as if it had ended up at `url`. */
function endsAt(url: string, body: unknown = {}, redirected = false): HttpTransport {
  return {
    fetch: async () => {
      const res = new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
      Object.defineProperty(res, "url", { value: url });
      Object.defineProperty(res, "redirected", { value: redirected });
      return res;
    },
  };
}

afterEach(() => vi.unstubAllGlobals());

describe("a transport that follows a redirect anyway", () => {
  it("has its answer refused when it came from another server, or says it was redirected", async () => {
    const ask = (t: HttpTransport) => authorizedFetch(t, bearer, `${ORIGIN}/jmap/`, {}, ORIGIN);
    await expect(ask(endsAt("https://other.example.net/jmap/"))).rejects.toThrow(/redirect/);
    await expect(ask(endsAt(`${ORIGIN}/elsewhere`, {}, true))).rejects.toThrow(/redirect/);
    // Controls: the server itself, and a runtime that gives no URL.
    expect((await ask(endsAt(`${ORIGIN}/jmap/`))).ok).toBe(true);
    expect((await ask(endsAt(""))).ok).toBe(true);
    // The web app's cookie mode keeps the browser's own rules.
    expect((await authorizedFetch(endsAt("https://other.example.net/", {}, true), cookieAuth, "/jmap/")).ok).toBe(true);
  });

  it("cannot give the device tokens of another server, or sign it out", async () => {
    const tokens: DeviceTokens = { accessToken: "mrd_a", accessExpiresAt: 0, refreshToken: "mrdr_1" };
    let stored: DeviceTokens | null = tokens;
    const onSignedOut = vi.fn();
    const device = (t: HttpTransport) =>
      createDeviceAuth({
        transport: t,
        origin: ORIGIN,
        clientId: "https://apps.example.com/a.json",
        store: { load: () => stored, save: (x) => void (stored = x), clear: () => void (stored = null) },
        onSignedOut,
        random: { uuid: () => "attempt-0123456789abcdef" },
      });
    const pair = { access_token: "mrd_x", token_type: "Bearer", expires_in: 3600, refresh_token: "mrdr_x" };
    await device(endsAt("https://other.example.net/oauth/token", pair)).onUnauthorized().catch(() => undefined);
    expect(stored).toEqual(tokens);
    expect(onSignedOut).not.toHaveBeenCalled();
    // Control: the same answer from the server itself is taken.
    await device(endsAt(`${ORIGIN}/oauth/token`, pair)).onUnauthorized();
    expect(stored?.refreshToken).toBe("mrdr_x");
  });
});

describe("randomness on a runtime with half of crypto", () => {
  const signer = { jwk: () => ({ kty: "EC", crv: "P-256", x: "x", y: "y" }), sign: async (_h: unknown, p: Record<string, unknown>) => String(p["jti"]) };
  const proof = () => createDpopProof(signer, { method: "GET", url: `${ORIGIN}/jmap/` });

  it("uses getRandomValues when there is no randomUUID", async () => {
    let calls = 0;
    vi.stubGlobal("crypto", { getRandomValues: (a: Uint8Array) => (calls++, a.map((_, i) => i * 16 + calls)) });
    expect(randomId()).toBe("0111213141516171" + "8191a1b1c1d1e1f1");
    const a = await proof();
    expect(a).toMatch(/^[0-9a-f]{32}$/);
    expect(await proof()).not.toBe(a);
  });

  it("makes no proof at all without a secure source", async () => {
    vi.stubGlobal("crypto", {});
    await expect(proof()).rejects.toThrow(/no source of randomness/);
  });
});
