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

/** The bytes of a download or upload. A `Blob` in a browser; the runtime's own
 * Blob in another host. */
export type BlobLike = Blob;

/** The minimal subset of `fetch` the core uses. The `url` is absolute, or (web,
 * cookie mode) relative to the page's own origin. */
export interface HttpTransport {
  fetch(url: string, init?: RequestInit): Promise<Response>;
}

/** The default transport: `globalThis.fetch`, looked up at call time so a runtime
 * (or a test) that installs its own after start-up is honoured. `impl` wraps a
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
  headers(): Promise<Record<string, string>>;
  onUnauthorized(): Promise<"retry" | "signedOut">;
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

/** Normalises a ServerOrigin: trims whitespace and trailing slashes. */
export function normalizeOrigin(origin: ServerOrigin): string {
  return origin.trim().replace(/\/+$/, "");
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
 */
export async function authorizedFetch(
  transport: HttpTransport,
  auth: AuthProvider,
  url: string,
  init: RequestInit = {},
): Promise<Response> {
  const { credentials: _ignored, ...rest } = init;
  void _ignored;
  for (let attempt = 0; ; attempt++) {
    let sent: RequestInit;
    if (auth.mode === "bearer") {
      const extra = await auth.headers();
      sent = { ...rest, headers: { ...(rest.headers ?? {}), ...extra } };
    } else {
      sent = { ...rest, credentials: "include" };
    }
    const res = await transport.fetch(url, sent);
    if (res.status === 401 && auth.mode === "bearer" && attempt === 0) {
      if ((await auth.onUnauthorized()) === "retry") continue;
    }
    return res;
  }
}
