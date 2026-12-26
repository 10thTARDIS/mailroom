// SPDX-License-Identifier: AGPL-3.0-only

// THE HOST INTERFACES (ADR-060 section 2): everything the client-core needs from
// the runtime it is embedded in, other than key-value storage (storage.ts), the
// offline reading cache (offlineCache.ts) and the mirror environment
// (offlineMirror.ts), which have their own modules and are re-exported with these
// from the `host` entry point.
//
// The web app passes the browser implementations (the defaults below are exactly
// those). A native app passes its own: a bearer-token AuthProvider, the platform's
// fetch, the server's origin from sign-in, the platform CSPRNG.

import { refuseRedirected } from "./hostChecks";
import { trimTrailingSlashes } from "./trimEnd";

/** The bytes of a download or upload. A `Blob` in a browser; the runtime's own
 * Blob in another host. */
export type BlobLike = Blob;

/**
 * The minimal subset of `fetch` the core uses. The `url` is absolute, or (web,
 * cookie mode) relative to the page's own origin.
 *
 * An app's transport must do three things that `fetch` does not do
 * everywhere (ADR-077 has what was measured):
 *
 * - `redirect: "error"` FAILS on a redirect. React Native's fetch and Capacitor's
 *   HTTP bridge ignore it and follow, which sends the request on to a server nobody
 *   chose: with a sign-in request, the refresh token in its body.
 * - `redirect: "manual"` RETURNS the 3xx answer with its `Location` header, and does not
 *   follow it. Only `findServer` asks for this.
 * - the answer to an event stream has a `body` that can be read as it arrives.
 */
export interface HttpTransport {
  fetch(url: string, init?: RequestInit): Promise<Response>;
}

/** The default transport: `globalThis.fetch`, looked up at call time so a runtime
 * (or a test) that installs its own after start-up is honored. `impl` wraps a
 * specific fetch instead. */
export function fetchTransport(impl?: (url: string, init?: RequestInit) => Promise<Response>): HttpTransport {
  if (impl) {
    // Bound: an unbound browser `fetch` throws "Illegal invocation".
    const bound = impl.bind(globalThis) as (url: string, init?: RequestInit) => Promise<Response>;
    return { fetch: (url, init) => bound(url, init) };
  }
  return { fetch: (url, init) => globalThis.fetch(url, init) };
}

/**
 * How requests prove who is asking.
 *
 * - `cookie`: the browser's own session cookie. Requests go out with
 *   `credentials: "include"` and NO `Authorization` header; `headers()` is not
 *   consulted. A 401 means signed out.
 * - `bearer`: an access token. Requests carry `headers()` and NO credentials. On a
 *   401 the core calls `onUnauthorized()` once; `"retry"` (the provider refreshed
 *   the token) retries that request exactly once, `"signedOut"` surfaces the 401.
 */
export interface AuthProvider {
  readonly mode: "cookie" | "bearer";
  /** The headers for one request. `request` is the request's method and absolute
   * URL, which authorizedFetch always passes (ADR-062 section 7) so a provider can
   * sign a proof per request; a provider that does not need it ignores it. */
  headers(request?: AuthRequest): Promise<Record<string, string>>;
  onUnauthorized(): Promise<"retry" | "signedOut">;
}

/** The request a provider's headers are for: its method (upper case) and its
 * absolute URL. */
export interface AuthRequest {
  readonly method: string;
  readonly url: string;
}

/** The public half of a device's DPoP key, as a JWK (RFC 7517). */
export interface DpopPublicJwk {
  kty: string;
  crv: string;
  x: string;
  y: string;
}

/**
 * The device's DPoP key (ADR-062 section 7): an ES256 (P-256) key pair the app
 * keeps in the platform's secure hardware, non-exportable where the platform
 * allows. The package never sees the private key.
 *
 * - `jwk()`: the public key. Only `kty`, `crv`, `x` and `y` are used; anything
 *   else it returns is left out of the proof.
 * - `sign(header, payload)`: the compact JWS (`header.payload.signature`, each
 *   base64url, the signature in the 64-byte JOSE form, not DER) over the two
 *   objects, JSON-encoded.
 * - `sha256(data)`, optional: for a runtime without WebCrypto, where the access
 *   token's hash cannot otherwise be taken.
 *
 * No attestation is asked for: any key the app can hold will do.
 */
export interface DpopSigner {
  jwk(): DpopPublicJwk;
  sign(header: Record<string, unknown>, payload: Record<string, unknown>): Promise<string>;
  sha256?(data: Uint8Array): Promise<Uint8Array>;
}

/** The web default: cookie mode, no headers, a 401 is "signed out". */
export const cookieAuth: AuthProvider = {
  mode: "cookie",
  headers: async () => ({}),
  onUnauthorized: async () => "signedOut",
};

/** The absolute origin every URL is resolved against, as `scheme://host[:port]`
 * with no path. The empty string (the web default) means the page's own origin:
 * URLs stay relative, as they always were. */
export type ServerOrigin = string;

/** Randomness for idempotency keys. Optional: without it the core falls back to
 * `globalThis.crypto` and then to a weaker generator (see sendQueue.ts). */
export interface Random {
  uuid(): string;
}

/** Normalizes a ServerOrigin: trims whitespace and trailing slashes. */
export function normalizeOrigin(origin: ServerOrigin): string {
  return trimTrailingSlashes(origin.trim());
}

/** Resolves a relative (`/path`) URL against `origin`; absolute URLs and an empty
 * origin are returned untouched. Prefix concatenation rather than `new URL`, which
 * would percent-encode `{template}` braces. */
export function resolveAgainst(origin: ServerOrigin, url: string): string {
  const o = normalizeOrigin(origin);
  return o !== "" && url.startsWith("/") && !url.startsWith("//") ? o + url : url;
}

/**
 * Sends one request through `transport`, authenticated by `auth`, and applies the
 * 401 policy: cookie mode sends credentials and never an Authorization header;
 * bearer mode sends `auth.headers()` and never credentials, and on a 401 asks
 * `auth.onUnauthorized()` once and retries the request exactly once if told to.
 * The second 401 is returned to the caller like any response.
 *
 * In bearer mode the request must go to `origin` (an absolute URL on exactly that
 * origin): anything else is refused before the transport sees it, so no request
 * carrying the token can leave the configured server, whatever URL reached here.
 */
export async function authorizedFetch(
  transport: HttpTransport,
  auth: AuthProvider,
  url: string,
  init: RequestInit = {},
  origin: ServerOrigin = "",
): Promise<Response> {
  if (auth.mode === "bearer" && !onOrigin(url, origin)) {
    throw new Error("refused: a request carrying a bearer token must go to the configured server origin");
  }
  const { credentials: _ignored, ...rest } = init;
  void _ignored;
  for (let attempt = 0; ; attempt++) {
    let sent: RequestInit;
    if (auth.mode === "bearer") {
      const extra = await auth.headers({ method: (rest.method ?? "GET").toUpperCase(), url });
      // No redirects in bearer mode: the origin check covers the URL asked for,
      // and a followed redirect would carry the request (and a 307/308 its
      // body) somewhere else. The server's own routes never redirect.
      sent = { ...rest, headers: { ...headerRecord(rest.headers), ...extra }, redirect: "error" };
    } else {
      sent = { ...rest, credentials: "include" };
    }
    const res = await transport.fetch(url, sent);
    if (auth.mode === "bearer") refuseRedirected(res, origin);
    if (res.status === 401 && auth.mode === "bearer" && attempt === 0) {
      if ((await auth.onUnauthorized()) === "retry") continue;
    }
    return res;
  }
}

/** A request's headers as a plain record, whatever form they came in: a record,
 * a list of pairs, or a Headers object. Spreading a Headers object yields {},
 * which would silently drop every header in bearer mode. */
function headerRecord(h: RequestInit["headers"]): Record<string, string> {
  if (h === undefined || h === null) return {};
  if (Array.isArray(h)) return Object.fromEntries(h as [string, string][]);
  const forEach = (h as { forEach?: unknown }).forEach;
  if (typeof forEach === "function") {
    const out: Record<string, string> = {};
    (h as unknown as { forEach(cb: (value: string, key: string) => void): void }).forEach((v, k) => {
      out[k] = v;
    });
    return out;
  }
  return { ...(h as Record<string, string>) };
}

/** Whether `url` is an absolute URL on exactly `origin` (case-insensitive scheme
 * and host, followed by nothing, "/", "?" or "#"), with no backslash, whitespace
 * or control character anywhere. False for an empty origin. */
export function onOrigin(url: string, origin: ServerOrigin): boolean {
  const o = normalizeOrigin(origin).toLowerCase();
  if (o === "" || /[\\\s\u0000-\u001f\u007f]/.test(url)) return false;
  if (url.slice(0, o.length).toLowerCase() !== o) return false;
  const next = url.charAt(o.length);
  return next === "" || next === "/" || next === "?" || next === "#";
}
