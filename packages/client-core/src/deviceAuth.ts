// SPDX-License-Identifier: AGPL-3.0-only

// THE FIRST-PARTY APP'S SIGN-IN, ON THE DEVICE (ADR-061 section 4, increment 3).
//
// A bearer-mode AuthProvider (host.ts) over a device's tokens: an access token
// (1 hour) and a refresh token rotated on every use. It is what a Mailroom app
// passes to JmapClient. Four rules from the ADR, each enforced here:
//
//  1. SINGLE-FLIGHT. One refresh at a time in this process: every caller that
//     needs a fresh token while one refresh is running waits for that one. Two
//     refreshes with the same refresh token would be reuse, and reuse signs the
//     device out.
//  2. AN ATTEMPT ID PER REFRESH, REUSED ON ITS RETRY. Each refresh carries a
//     random attempt_id; a network failure is retried once with the SAME id, so
//     a response lost on the way back is recovered (the server hands the same
//     pair back to the same attempt within 60 seconds) instead of being read as
//     reuse.
//  3. ONLY invalid_grant SIGNS THE DEVICE OUT. A refresh answered invalid_grant,
//     or the app's own sign-out, is the one signal: the tokens are cleared and
//     the app's onSignedOut runs (ADR-059's terminal wipe of the device's mail).
//     A 401 from a resource, a 5xx, temporarily_unavailable, a rate limit or a
//     network failure never signs out: the request fails, and the next one
//     tries again.
//  4. THE TOKEN ENDPOINT IS ON THE SERVER'S ORIGIN, through authorizedFetch's
//     origin check, so a refresh token never leaves the configured server.
//
// With a DpopSigner (ADR-062) the device is bound to a key: every token request
// carries a proof (with the server's nonce, retried once when the server asks
// for a fresh one), and a bound access token goes out as "Authorization: DPoP"
// with a proof per request. Without one, everything is as above.
//
// App extensions (a notification extension, a widget) must not refresh: they
// read the current access token from the shared secure store and leave the
// refresh to the main app (ADR-061 section 4). That is the app's discipline;
// this module is for the main app's process.

import { createDpopProof } from "./dpop";
import {
  onOrigin,
  normalizeOrigin,
  type AuthProvider,
  type AuthRequest,
  type DpopSigner,
  type HttpTransport,
  type Random,
  type ServerOrigin,
} from "./host";

/** A device's tokens as the app keeps them in its secure store. */
export interface DeviceTokens {
  accessToken: string;
  /** Milliseconds since the epoch at which the access token expires. */
  accessExpiresAt: number;
  refreshToken: string;
  /** How the access token is presented: "DPoP" when the server bound it to the
   * device's key, "Bearer" (or absent, from before ADR-062) otherwise. */
  tokenType?: "Bearer" | "DPoP";
}

/**
 * Where the tokens live: the platform's secure store (Keychain, Keystore).
 * Synchronous, and durable when `save` returns, for the reason storage.ts gives:
 * a rotated refresh token that is lost in a crash would leave the device holding
 * a used one, and presenting it is reuse.
 */
export interface DeviceTokenStore {
  load(): DeviceTokens | null;
  save(tokens: DeviceTokens): void;
  clear(): void;
}

/** A refresh that failed for a reason that is NOT "signed out": the request
 * fails and a later one tries again. */
export class DeviceRefreshUnavailable extends Error {
  constructor(message: string) {
    super(message);
    this.name = "DeviceRefreshUnavailable";
  }
}

export interface DeviceAuthOptions {
  transport: HttpTransport;
  /** The server's origin, from sign-in. */
  origin: ServerOrigin;
  /** The app's client_id (its metadata document URL). */
  clientId: string;
  store: DeviceTokenStore;
  /** The device is signed out (invalid_grant, or the app's own sign-out): wipe
   * its local data (ADR-059). Runs after the tokens are cleared. */
  onSignedOut: () => Promise<void> | void;
  /** Randomness for attempt ids; the platform CSPRNG. */
  random?: Random;
  /** Refresh this long before the access token expires (default 60 s). */
  refreshMarginMs?: number;
  /** The clock (tests). */
  now?: () => number;
  /** The device's DPoP key (ADR-062). With it the device is bound at sign-in and
   * every request proves possession; without it the tokens are plain bearer
   * tokens. */
  signer?: DpopSigner;
}

/** A bearer AuthProvider over a device's tokens, plus the app's sign-out. */
export interface DeviceAuth extends AuthProvider {
  readonly mode: "bearer";
  /** Whether there are tokens at all (a signed-in device). */
  signedIn(): boolean;
  /** The app's own sign-out: revoke the refresh token (best effort), clear the
   * tokens and run onSignedOut. */
  signOut(): Promise<void>;
  /** Store the pair the authorization-code grant returned at sign-in. */
  adopt(response: TokenResponse): void;
  /** Sign-in's last step: redeem the authorization code at the token endpoint
   * (with a proof from the signer, when there is one, which binds the device) and
   * adopt the pair. Throws DeviceSignInRefused when the server refuses the code. */
  redeemCode(grant: CodeGrant): Promise<void>;
}

/** The authorization-code grant's fields, from the redirect back to the app. */
export interface CodeGrant {
  code: string;
  codeVerifier: string;
  redirectUri: string;
}

/** The token endpoint refused the authorization code: sign-in starts again. */
export class DeviceSignInRefused extends Error {
  readonly code: string;
  constructor(code: string, message: string) {
    super(message);
    this.name = "DeviceSignInRefused";
    this.code = code;
  }
}

/** The token endpoint's success body (RFC 6749 section 5.1). */
export interface TokenResponse {
  access_token: string;
  token_type: string;
  expires_in: number;
  refresh_token: string;
}

function attemptID(random?: Random): string {
  if (random) return random.uuid().replace(/[^A-Za-z0-9_-]/g, "");
  const c = (globalThis as { crypto?: { randomUUID?: () => string } }).crypto;
  if (typeof c?.randomUUID === "function") return c.randomUUID().replace(/-/g, "");
  throw new DeviceRefreshUnavailable("no source of randomness for the refresh attempt id");
}

/** Creates the device's AuthProvider. */
export function createDeviceAuth(opts: DeviceAuthOptions): DeviceAuth {
  const origin = normalizeOrigin(opts.origin);
  if (origin === "") throw new Error("device sign-in needs the server's origin");
  const tokenURL = origin + "/oauth/token";
  const revokeURL = origin + "/oauth/revoke";
  const now = opts.now ?? Date.now;
  const margin = opts.refreshMarginMs ?? 60_000;
  let inflight: Promise<"retry" | "signedOut"> | null = null;
  // The token endpoint's latest DPoP nonce (RFC 9449 section 8), from any of its
  // answers; in memory only, since a stale one costs a single retry.
  let nonce: string | undefined;

  const form = (fields: Record<string, string>): string =>
    Object.entries(fields)
      .map(([k, v]) => encodeURIComponent(k) + "=" + encodeURIComponent(v))
      .join("&");

  // The token endpoint takes no Authorization header: the refresh token is the
  // credential. It is posted only to the server's origin (onOrigin), and never
  // through a redirect.
  const post = async (url: string, body: string, headers: Record<string, string> = {}): Promise<Response> => {
    if (!onOrigin(url, origin)) throw new Error("refused: the token endpoint must be on the server's origin");
    // redirect: "error": a 307 or 308 would replay this body, refresh token
    // and all, to wherever the redirect points, past the origin check above.
    // The token endpoint never redirects, so any redirect is a failure.
    return opts.transport.fetch(url, {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded", Accept: "application/json", ...headers },
      body,
      redirect: "error",
    });
  };

  // A token request: with a signer, a fresh proof on every send (a proof id is
  // single-use), and one retry when the server answers use_dpop_nonce with a
  // nonce to use. The body is parsed here, once.
  const tokenRequest = async (body: string): Promise<{ status: number; ok: boolean; json: Record<string, unknown> | null }> => {
    const send = async () => {
      const extra: Record<string, string> = {};
      if (opts.signer) {
        extra.DPoP = await createDpopProof(opts.signer, { method: "POST", url: tokenURL, nonce, now: now(), random: opts.random });
      }
      const res = await post(tokenURL, body, extra);
      const given = res.headers.get("DPoP-Nonce");
      if (given) nonce = given;
      let json: Record<string, unknown> | null = null;
      try {
        json = (await res.json()) as Record<string, unknown>;
      } catch {
        json = null;
      }
      return { status: res.status, ok: res.ok, json, renewed: given !== null && given !== "" };
    };
    let out = await send();
    if (opts.signer && out.status === 400 && out.json?.error === "use_dpop_nonce" && out.renewed) {
      out = await send();
    }
    return out;
  };

  const signedOut = async (): Promise<"signedOut"> => {
    opts.store.clear();
    await opts.onSignedOut();
    return "signedOut";
  };

  const adopt = (r: TokenResponse): void => {
    if (!r.access_token || !r.refresh_token || !(r.expires_in > 0)) {
      throw new DeviceRefreshUnavailable("the token endpoint answered without a usable token pair");
    }
    // A bound pair is usable only with the key it is bound to.
    const bound = r.token_type?.toLowerCase() === "dpop";
    if (bound && !opts.signer) {
      throw new DeviceRefreshUnavailable("the server bound this device to a key, and no signer was given");
    }
    opts.store.save({
      accessToken: r.access_token,
      accessExpiresAt: now() + r.expires_in * 1000,
      refreshToken: r.refresh_token,
      tokenType: bound ? "DPoP" : "Bearer",
    });
  };

  const refreshOnce = async (): Promise<"retry" | "signedOut"> => {
    const tokens = opts.store.load();
    if (tokens === null) return signedOut();
    const body = form({
      grant_type: "refresh_token",
      refresh_token: tokens.refreshToken,
      client_id: opts.clientId,
      attempt_id: attemptID(opts.random),
    });
    let res: Awaited<ReturnType<typeof tokenRequest>> | null = null;
    // A network failure is retried once with the SAME body, attempt_id included
    // (and a new proof: a proof id is single-use).
    for (let tries = 0; tries < 2 && res === null; tries++) {
      try {
        res = await tokenRequest(body);
      } catch (err) {
        if (tries === 1) throw new DeviceRefreshUnavailable(`refresh failed: ${err instanceof Error ? err.message : String(err)}`);
      }
    }
    if (res === null) throw new DeviceRefreshUnavailable("refresh failed");
    if (res.ok) {
      adopt((res.json ?? {}) as unknown as TokenResponse);
      return "retry";
    }
    const code = String(res.json?.error ?? "");
    // invalid_grant, and only that, is the signal (ADR-061 section 4).
    if (res.status === 400 && code === "invalid_grant") return signedOut();
    throw new DeviceRefreshUnavailable(`refresh not possible now (HTTP ${res.status}${code ? ", " + code : ""})`);
  };

  const refresh = (): Promise<"retry" | "signedOut"> => {
    if (inflight === null) {
      inflight = refreshOnce().finally(() => {
        inflight = null;
      });
    }
    return inflight;
  };

  return {
    mode: "bearer",
    signedIn: () => opts.store.load() !== null,
    adopt,
    async headers(request?: AuthRequest): Promise<Record<string, string>> {
      let tokens = opts.store.load();
      if (tokens !== null && tokens.accessExpiresAt - margin <= now()) {
        if ((await refresh()) === "signedOut") return {};
        tokens = opts.store.load();
      }
      if (tokens === null) return {};
      if (tokens.tokenType !== "DPoP") return { Authorization: "Bearer " + tokens.accessToken };
      // A bound token is worthless without a proof for this very request, so a
      // caller that cannot say which request gets nothing rather than a token.
      if (!opts.signer || !request) {
        throw new Error("a key-bound token needs the signer and the request's method and URL");
      }
      const proof = await createDpopProof(opts.signer, {
        method: request.method,
        url: request.url,
        accessToken: tokens.accessToken,
        now: now(),
        random: opts.random,
      });
      return { Authorization: "DPoP " + tokens.accessToken, DPoP: proof };
    },
    async redeemCode(grant: CodeGrant): Promise<void> {
      const res = await tokenRequest(
        form({
          grant_type: "authorization_code",
          code: grant.code,
          code_verifier: grant.codeVerifier,
          client_id: opts.clientId,
          redirect_uri: grant.redirectUri,
        }),
      );
      if (res.ok) {
        adopt((res.json ?? {}) as unknown as TokenResponse);
        return;
      }
      const code = String(res.json?.error ?? "");
      if (res.status === 400 && code !== "") {
        throw new DeviceSignInRefused(code, `sign-in refused: ${code}${res.json?.error_description ? " (" + String(res.json.error_description) + ")" : ""}`);
      }
      throw new DeviceRefreshUnavailable(`sign-in not possible now (HTTP ${res.status}${code ? ", " + code : ""})`);
    },
    onUnauthorized: refresh,
    async signOut(): Promise<void> {
      const tokens = opts.store.load();
      if (tokens !== null) {
        try {
          await post(revokeURL, form({ token: tokens.refreshToken, token_type_hint: "refresh_token", client_id: opts.clientId }));
        } catch {
          // Best effort: the device is signed out locally either way, and the
          // refresh token expires unused in 30 days.
        }
      }
      await signedOut();
    },
  };
}
