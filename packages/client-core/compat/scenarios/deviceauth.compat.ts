// SPDX-License-Identifier: AGPL-3.0-only

// THE PACKAGE'S OWN DEVICE SIGN-IN AGAINST THE REAL SERVER (ADR-061 increment 3).
//
// On a previous release the other scenarios sign in through BearerDevice
// (signin.ts), written out in the suite because an older package has no
// createDeviceAuth; on the current package they use createDeviceAuth too
// (device.ts). This file tests createDeviceAuth in particular, and is skipped, by
// name, ONLY for a previous release that lacks it (CLIENT_CORE_COMPAT_KIND=previous).
// On the current package a missing export is a failure. A stale access token is refreshed against the real token
// endpoint and the client keeps working; the app's own sign-out revokes the
// device on the server and wipes; after it, the server refuses the refresh
// token.

import { describe, expect, it } from "vitest";

import * as host from "@mailroom/client-core/host";
import { JmapClient } from "@mailroom/client-core/jmap";
import { env } from "./env";
import { skipOnPrevious, webCryptoSigner } from "./device";
import { authorizeCode, newAttemptId, refreshGrant, signIn } from "./signin";

const hasDpop = typeof (host as unknown as { createDpopProof?: unknown }).createDpopProof === "function";
type Stored = { accessToken: string; accessExpiresAt: number; refreshToken: string } | null;
type DeviceAuthModule = {
  createDeviceAuth?: (opts: Record<string, unknown>) => {
    adopt(r: Record<string, unknown>): void;
    signOut(): Promise<void>;
  } & host.AuthProvider;
};
const createDeviceAuth = (host as unknown as DeviceAuthModule).createDeviceAuth;

const noDeviceAuth = skipOnPrevious("the package's createDeviceAuth, against the real server", typeof createDeviceAuth !== "function");
const noDpop = skipOnPrevious("the package's DPoP binding, against the real server", typeof createDeviceAuth !== "function" || !hasDpop);

describe.skipIf(noDeviceAuth)("the package's createDeviceAuth, against the real server", () => {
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

describe.skipIf(noDpop)("the package's DPoP binding, against the real server", () => {
  it("binds the device at sign-in, proves every request, refreshes with a proof, and the token alone is refused", async () => {
    const signer = await webCryptoSigner();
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
