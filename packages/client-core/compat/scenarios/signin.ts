// SPDX-License-Identifier: AGPL-3.0-only
// First-party app sign-in over real HTTP (ADR-061 section 1) under dev-auth, the
// way an app and its system browser do it: authorize, the consent page, the
// approve POST, the code read from the redirect, then /oauth/token with PKCE.
// Also the bearer AuthProvider an app builds on the device tokens (sections 4, 5).
import { createHash, randomBytes } from "node:crypto";
import { MemoryStorage, type AuthProvider } from "@mailroom/client-core/host";
import { env } from "./env";

const b64url = (b: Buffer): string => b.toString("base64url");

export interface Tokens {
  access: string;
  refresh: string;
  /** Seconds the server said the access token lives. */
  expiresIn: number;
}

export function pkcePair(): { verifier: string; challenge: string } {
  const verifier = b64url(randomBytes(32));
  return { verifier, challenge: b64url(createHash("sha256").update(verifier).digest()) };
}

/** A random value of the shape the refresh grant demands (16 to 128 URL-safe characters). */
export function newAttemptId(): string {
  return b64url(randomBytes(24));
}

export async function signIn(deviceName: string): Promise<Tokens> {
  const { code, verifier } = await authorizeCode(deviceName);
  return redeem(code, verifier);
}

/** The browser half of sign-in: authorize, consent, and the code from the
 * redirect, with the PKCE verifier that redeems it. */
export async function authorizeCode(deviceName: string): Promise<{ code: string; verifier: string }> {
  const { verifier, challenge } = pkcePair();
  const authorize = new URL("/oauth/authorize", env.origin);
  for (const [k, v] of Object.entries({
    response_type: "code",
    client_id: env.clientId,
    redirect_uri: env.redirectUri,
    code_challenge: challenge,
    code_challenge_method: "S256",
    state: "compat-state",
    resource: `${env.origin}/jmap`,
    device_name: deviceName,
    platform: "ios",
  })) {
    authorize.searchParams.set(k, v);
  }
  const page = await fetch(authorize, { redirect: "manual" });
  const html = await page.text();
  if (page.status !== 200) throw new Error(`authorize: HTTP ${page.status}: ${html.slice(0, 300)}`);
  const requestId = /name="request" value="([^"]+)"/.exec(html)?.[1];
  if (!requestId) throw new Error(`authorize: no consent request id in the page: ${html.slice(0, 300)}`);

  // The approve POST is what a browser sends: a form post from the server's own origin.
  const approve = await fetch(new URL("/oauth/consent", env.origin), {
    method: "POST",
    redirect: "manual",
    headers: {
      "Content-Type": "application/x-www-form-urlencoded",
      Origin: env.origin,
      "Sec-Fetch-Site": "same-origin",
    },
    body: new URLSearchParams({ request: requestId, action: "approve" }),
  });
  if (approve.status !== 303) throw new Error(`consent: HTTP ${approve.status}: ${(await approve.text()).slice(0, 300)}`);
  const loc = new URL(approve.headers.get("location") ?? "", env.redirectUri);
  const code = loc.searchParams.get("code");
  if (!code) throw new Error(`consent redirected to ${loc.toString()}, which has no code`);
  if (loc.searchParams.get("state") !== "compat-state") throw new Error("the redirect lost the state parameter");
  if (loc.searchParams.get("iss") !== env.origin) throw new Error(`the redirect names issuer ${loc.searchParams.get("iss")}`);
  return { code, verifier };
}

async function redeem(code: string, verifier: string): Promise<Tokens> {
  const res = await fetch(new URL("/oauth/token", env.origin), {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({
      grant_type: "authorization_code",
      code,
      code_verifier: verifier,
      client_id: env.clientId,
      redirect_uri: env.redirectUri,
    }),
  });
  const body = (await res.json()) as Record<string, unknown>;
  if (res.status !== 200) throw new Error(`token: HTTP ${res.status}: ${JSON.stringify(body)}`);
  return tokensFrom(body);
}

export function tokensFrom(body: Record<string, unknown>): Tokens {
  const access = body.access_token;
  const refresh = body.refresh_token;
  if (typeof access !== "string" || typeof refresh !== "string") {
    throw new Error(`token response lacks a token pair: ${Object.keys(body).join(",")}`);
  }
  return { access, refresh, expiresIn: typeof body.expires_in === "number" ? body.expires_in : 0 };
}

export type RefreshOutcome =
  | { kind: "ok"; tokens: Tokens }
  | { kind: "invalid_grant" }
  | { kind: "unavailable"; status: number | null };

/** One refresh request. `attemptId` is reused by the caller when it retries it. */
/** `proof`, when given, makes the request a DPoP-bound one: it is asked for the
 * header value (with the server's nonce, once it has given one) and the request is
 * retried once when the server answers use_dpop_nonce. */
export async function refreshGrant(
  refreshToken: string,
  attemptId: string | null,
  proof?: (nonce: string | undefined) => Promise<string>,
): Promise<RefreshOutcome & { status: number | null }> {
  const form = new URLSearchParams({ grant_type: "refresh_token", refresh_token: refreshToken, client_id: env.clientId });
  if (attemptId !== null) form.set("attempt_id", attemptId);
  let res: Response;
  const send = async (nonce: string | undefined): Promise<Response> =>
    fetch(new URL("/oauth/token", env.origin), {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded", ...(proof ? { DPoP: await proof(nonce) } : {}) },
      body: form,
    });
  try {
    res = await send(undefined);
    const given = res.headers.get("DPoP-Nonce");
    if (proof && res.status === 400 && given) {
      const peek = (await res.clone().json().catch(() => ({}))) as Record<string, unknown>;
      if (peek.error === "use_dpop_nonce") res = await send(given);
    }
  } catch {
    return { kind: "unavailable", status: null };
  }
  let body: Record<string, unknown> = {};
  try {
    body = (await res.json()) as Record<string, unknown>;
  } catch {
    /* a non-JSON answer is an outage, below */
  }
  if (res.status === 200) return { kind: "ok", tokens: tokensFrom(body), status: 200 };
  if (res.status === 400 && body.error === "invalid_grant") return { kind: "invalid_grant", status: 400 };
  return { kind: "unavailable", status: res.status };
}

/**
 * The bearer AuthProvider an app builds over device tokens (ADR-061 section 4,
 * ADR-060 section 2): `headers()` reads the current access token; on a 401
 * `onUnauthorized()` refreshes ONCE (single-flight, with an attempt_id that is
 * reused if that same refresh is retried after a lost response) and says "retry".
 * Only an `invalid_grant` signs the device out (clears the tokens); a 5xx, a
 * 503 `temporarily_unavailable`, a rate limit or a network failure never does.
 *
 * Written out here because the package's own device-auth helper is not in the
 * versions this suite must also run against; the rules are the ADR's, not the
 * package's. It is used ONLY when the package under test is a previous release
 * (CLIENT_CORE_COMPAT_KIND=previous): on the current package device.ts signs in
 * through createDeviceAuth, so the code an app ships is what the scenarios run.
 */
export class BearerDevice implements AuthProvider {
  readonly mode = "bearer" as const;
  readonly kind = "handwritten" as const;
  readonly scheme = "Bearer" as const;
  readonly storage = new MemoryStorage();
  /** How many refresh requests this provider has sent, and with what attempt ids. */
  readonly refreshes: { attemptId: string; outcome: string }[] = [];
  private inflight: Promise<"retry" | "signedOut"> | null = null;
  private pendingAttempt: string | null = null;

  constructor(tokens: Tokens) {
    this.storage.setItem("access", tokens.access);
    this.storage.setItem("refresh", tokens.refresh);
  }

  /** One raw refresh request against the token endpoint (the suite's probes). */
  rawRefresh(refreshToken: string, attemptId: string | null): ReturnType<typeof refreshGrant> {
    return refreshGrant(refreshToken, attemptId);
  }
  get access(): string | null {
    return this.storage.getItem("access");
  }
  get refresh(): string | null {
    return this.storage.getItem("refresh");
  }
  /** Replaces the stored access token (the suite uses it to make one go stale). */
  setAccess(token: string): void {
    this.storage.setItem("access", token);
  }

  async headers(): Promise<Record<string, string>> {
    const a = this.access;
    return a ? { Authorization: `Bearer ${a}` } : {};
  }

  onUnauthorized(): Promise<"retry" | "signedOut"> {
    this.inflight ??= this.refreshOnce().finally(() => {
      this.inflight = null;
    });
    return this.inflight;
  }

  private async refreshOnce(): Promise<"retry" | "signedOut"> {
    const token = this.refresh;
    if (!token) return "signedOut";
    // The same attempt id for the retry of one refresh; a fresh one for the next.
    const attempt = (this.pendingAttempt ??= newAttemptId());
    const out = await refreshGrant(token, attempt);
    this.refreshes.push({ attemptId: attempt, outcome: out.kind });
    if (out.kind === "ok") {
      this.pendingAttempt = null;
      this.storage.setItem("access", out.tokens.access);
      this.storage.setItem("refresh", out.tokens.refresh);
      return "retry";
    }
    if (out.kind === "invalid_grant") {
      this.pendingAttempt = null;
      this.storage.removeItem("access");
      this.storage.removeItem("refresh");
    }
    return "signedOut";
  }
}
