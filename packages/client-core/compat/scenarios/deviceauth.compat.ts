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
import { newAttemptId, refreshGrant, signIn } from "./signin";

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
