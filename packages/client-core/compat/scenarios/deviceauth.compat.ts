// SPDX-License-Identifier: AGPL-3.0-only

// THE PACKAGE'S OWN DEVICE SIGN-IN AGAINST THE REAL SERVER (ADR-061 increment 3).
//
// The other scenarios sign in through BearerDevice (signin.ts), written out in
// the suite so that the same scenarios can run against older package releases
// that do not have createDeviceAuth. This file tests createDeviceAuth itself,
// and runs only when the installed package exports it (skipped, by name, for an
// older one): a stale access token is refreshed against the real token
// endpoint and the client keeps working; the app's own sign-out revokes the
// device on the server and wipes; after it, the server refuses the refresh
// token.

import { describe, expect, it } from "vitest";

import * as host from "@mailroom/client-core/host";
import { JmapClient } from "@mailroom/client-core/jmap";
import { env } from "./env";
import { authorizeCode, newAttemptId, refreshGrant, signIn } from "./signin";

type Stored = { accessToken: string; accessExpiresAt: number; refreshToken: string } | null;
type DeviceAuthModule = {
  createDeviceAuth?: (opts: Record<string, unknown>) => {
    adopt(r: Record<string, unknown>): void;
    signOut(): Promise<void>;
  } & host.AuthProvider;
};
const createDeviceAuth = (host as unknown as DeviceAuthModule).createDeviceAuth;

describe.skipIf(typeof createDeviceAuth !== "function")("the package's createDeviceAuth, against the real server", () => {
  it("refreshes a stale access token, keeps the client working, and signs the device out for real", async () => {
    const tokens = await signIn("Compat createDeviceAuth device");
    let stored: Stored = null;
    let wiped = 0;
    const store = { load: () => stored, save: (t: Stored) => void (stored = t), clear: () => void (stored = null) };
    const transport = host.fetchTransport();
    const auth = createDeviceAuth!({
      transport, origin: env.origin, clientId: env.clientId, store,
      onSignedOut: () => void wiped++,
    });
    auth.adopt({ access_token: tokens.access, token_type: "Bearer", expires_in: tokens.expiresIn || 3600, refresh_token: tokens.refresh });
    // The access token goes bad while it still looks fresh: only the server's
    // 401 can tell the provider, and the provider must refresh and retry.
    stored = { ...stored!, accessToken: "mrd_stale-but-unexpired" };
    const client = new JmapClient({ transport, auth, origin: env.origin });
    await client.connect();
    expect(stored).not.toBeNull();
    expect(stored!.accessToken).not.toBe("mrd_stale-but-unexpired");
    expect(stored!.refreshToken).not.toBe(tokens.refresh);
    expect(wiped).toBe(0);
    await client.request([{ name: "Mailbox/get", args: { accountId: client.accountId, ids: null }, id: "m" }]);

    const last = stored!.refreshToken;
    await auth.signOut();
    expect(wiped).toBe(1);
    expect(stored).toBeNull();
    // The server agrees: the device's refresh token no longer works.
    expect((await refreshGrant(last, newAttemptId())).kind).toBe("invalid_grant");
  });
});

// THE PACKAGE'S DPOP BINDING AGAINST THE REAL SERVER (ADR-062 section 7). A
// WebCrypto ES256 key stands in for the platform's secure key. The device is
// bound at sign-in (the token endpoint's nonce round trip included), every
// request carries a proof, a refresh works with one; and, the negative control,
// the same access token without its proof is refused, so the server really is
// enforcing the binding rather than ignoring the header.
type BoundAuth = host.AuthProvider & {
  redeemCode(g: { code: string; codeVerifier: string; redirectUri: string }): Promise<void>;
  onUnauthorized(): Promise<"retry" | "signedOut">;
};
const hasDpop = typeof (host as unknown as { createDpopProof?: unknown }).createDpopProof === "function";

describe.skipIf(typeof createDeviceAuth !== "function" || !hasDpop)("the package's DPoP binding, against the real server", () => {
  it("binds the device at sign-in, proves every request, refreshes with a proof, and the token alone is refused", async () => {
    const enc = (o: unknown) => Buffer.from(JSON.stringify(o)).toString("base64url");
    const pair = (await crypto.subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, false, ["sign", "verify"])) as CryptoKeyPair;
    const jwk = (await crypto.subtle.exportKey("jwk", pair.publicKey)) as { kty: string; crv: string; x: string; y: string };
    const signer = {
      jwk: () => jwk,
      async sign(header: Record<string, unknown>, payload: Record<string, unknown>) {
        const input = enc(header) + "." + enc(payload);
        const sig = await crypto.subtle.sign({ name: "ECDSA", hash: "SHA-256" }, pair.privateKey, new TextEncoder().encode(input));
        return input + "." + Buffer.from(sig).toString("base64url");
      },
    };
    let stored: (NonNullable<Stored> & { tokenType?: string }) | null = null;
    const store = { load: () => stored, save: (t: typeof stored) => void (stored = t), clear: () => void (stored = null) };
    const transport = host.fetchTransport();
    const auth = createDeviceAuth!({
      transport, origin: env.origin, clientId: env.clientId, store, signer,
      onSignedOut: () => undefined,
    }) as unknown as BoundAuth;

    const { code, verifier } = await authorizeCode("Compat DPoP device");
    await auth.redeemCode({ code, codeVerifier: verifier, redirectUri: env.redirectUri });
    expect(stored?.tokenType).toBe("DPoP");

    const client = new JmapClient({ transport, auth, origin: env.origin });
    await client.connect();
    await client.request([{ name: "Mailbox/get", args: { accountId: client.accountId, ids: null }, id: "m" }]);

    // The negative control: the bound token as a bearer token, and as DPoP with no proof.
    const session = new URL("/jmap/session", env.origin);
    const asBearer = await fetch(session, { headers: { Authorization: `Bearer ${stored!.accessToken}` } });
    expect(asBearer.status).toBe(401);
    const noProof = await fetch(session, { headers: { Authorization: `DPoP ${stored!.accessToken}` } });
    expect(noProof.status).toBe(401);

    // A refresh with a proof from the key: a new bound pair, and the client keeps working.
    const before = stored!.refreshToken;
    expect(await auth.onUnauthorized()).toBe("retry");
    expect(stored!.refreshToken).not.toBe(before);
    expect(stored!.tokenType).toBe("DPoP");
    await client.request([{ name: "Mailbox/get", args: { accountId: client.accountId, ids: null }, id: "m2" }]);

    // The refresh token without a proof is refused, and is not a success.
    expect((await refreshGrant(stored!.refreshToken, newAttemptId())).kind).not.toBe("ok");
  });
});
