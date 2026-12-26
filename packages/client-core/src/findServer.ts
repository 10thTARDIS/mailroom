// SPDX-License-Identifier: AGPL-3.0-only

// FROM WHAT A PERSON TYPED TO A SERVER AN APP MAY SEND THEM TO (ADR-078, #287).
//
// What comes out of here is where someone enters their password, so everything that is
// not exactly right is refused, and each refusal has a name the app can explain. None of
// them has a "continue anyway".
//
// What no check here can know is which server the person MEANT. That is why the result
// carries the host in full, and whether it lies outside the domain they typed: the app
// shows both before it opens the browser.

import { normalizeOrigin, onOrigin } from "./host";
import type { HttpTransport } from "./host";
import { refuseRedirected } from "./hostChecks";
import { asciiHost, unicodeHost } from "./punycode";

/** Why no server was found.
 *
 * - `notAnAddress`: what was typed is neither a server nor an email address.
 * - `insecure`: it, or what the mail domain points to, is not https.
 * - `unreachable`: no answer, or no certificate this device trusts.
 * - `noServer`: the domain of the email address does not say where its mail is. Ask for
 *   the server's address.
 * - `notMailroom`: something answers there, and it is not a Mailroom server that this app
 *   can sign in to. App sign-in may be off, or the server older than 2.5.
 * - `wrongServer`: the server names another one as itself, or as its sign-in page. */
export type ServerRefusal = "notAnAddress" | "insecure" | "unreachable" | "noServer" | "notMailroom" | "wrongServer";

export class ServerNotFound extends Error {
  readonly reason: ServerRefusal;
  /** The host that the reason is about, when there is one. */
  readonly host: string | null;
  constructor(reason: ServerRefusal, host: string | null, message: string) {
    super(message);
    this.name = "ServerNotFound";
    this.reason = reason;
    this.host = host;
  }
}

/** A server that passed every check. Nothing in it needs checking again. */
export interface FoundServer {
  /** For `createDeviceAuth` and `JmapClient`, and the `iss` to expect after sign-in. */
  origin: string;
  /** The host, and the port when it is not the usual one, as it is asked for. Show it by
   * itself and in full. */
  host: string;
  /** The same host as people write it, when that differs: show both. */
  hostAsWritten: string | null;
  /** The domain of the email address that was typed. Null for a server's address. */
  mailDomain: string | null;
  /** The server is outside `mailDomain`: say so ("example.com says its mail is at
   * mail.example.net"). */
  outsideMailDomain: boolean;
  /** Where the browser goes to sign in. */
  authorizationEndpoint: string;
}

/** `host[:port]` as an https origin, or null. */
function originOf(authority: string): string | null {
  const m = /^(.*?)(?::(\d{1,5}))?$/.exec(authority);
  const name = m?.[1] ?? "";
  const port = m?.[2] === undefined ? 443 : Number(m[2]);
  if (port < 1 || port > 65535) return null;
  // An IPv6 address in brackets; anything else has to be a name (or an IPv4 address,
  // which has the form of one).
  const host = /^\[[0-9a-fA-F:.]+\]$/.test(name) ? name.toLowerCase() : asciiHost(name);
  return host === null ? null : `https://${host}${port === 443 ? "" : `:${port}`}`;
}

/** The origin of an absolute URL, by the parts that decide where a request goes. A user
 * name in it is refused: it is only ever there to be taken for the host. */
function originOfURL(url: string): string | "insecure" | null {
  const m = /^([a-zA-Z][a-zA-Z0-9+.-]*):\/\/([^/?#]*)/.exec(url);
  if (!m) return null;
  if ((m[1] as string).toLowerCase() !== "https") return "insecure";
  return originOf(m[2] as string);
}

const hostOf = (origin: string): string => origin.slice("https://".length);

/**
 * Finds the server for `typed`: a server's address, or an email address.
 *
 * Of an email address only the domain is used. The part before the @ is sent to nobody.
 *
 * `transport` must be able to SHOW a redirect: with `redirect: "manual"` it returns the
 * 3xx answer with its `Location` header and does not follow it. A browser hides it, so
 * this is for apps.
 *
 * Throws ServerNotFound.
 */
export async function findServer(typed: string, transport: HttpTransport): Promise<FoundServer> {
  const text = typed.trim();
  const nonsense = (): ServerNotFound => new ServerNotFound("notAnAddress", null, "neither a server nor an email address");

  let origin: string;
  let mailDomain: string | null = null;
  if (/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(text)) {
    // Copied from a browser's address bar, path and all.
    const o = originOfURL(text);
    if (o === "insecure") throw new ServerNotFound("insecure", null, "only https addresses are used");
    if (o === null) throw nonsense();
    origin = o;
  } else if (text.includes("@")) {
    const domain = asciiHost(text.slice(text.lastIndexOf("@") + 1));
    if (domain === null || !domain.includes(".") || /\s/.test(text)) throw nonsense();
    mailDomain = domain;
    origin = await serverOfDomain(domain, transport);
  } else {
    const o = originOf(text.replace(/[/?#].*$/, ""));
    if (o === null) throw nonsense();
    origin = o;
  }

  let authorizationEndpoint: string;
  try {
    authorizationEndpoint = await checkServer(origin, transport);
  } catch (err) {
    // The domain's website answered, as most do, and it is only a website.
    if (mailDomain !== null && err instanceof ServerNotFound && err.reason === "notMailroom") {
      throw new ServerNotFound("noServer", mailDomain, `${mailDomain} does not say where its mail server is`);
    }
    throw err;
  }
  const host = hostOf(origin);
  const name = host.replace(/:\d+$/, "");
  const written = unicodeHost(name);
  return {
    origin,
    host,
    hostAsWritten: written === null ? null : written + host.slice(name.length),
    mailDomain,
    outsideMailDomain: mailDomain !== null && name !== mailDomain && !name.endsWith("." + mailDomain),
    authorizationEndpoint,
  };
}

/** Where a mail domain says its server is (RFC 8620 section 2.2). */
async function serverOfDomain(domain: string, transport: HttpTransport): Promise<string> {
  const own = `https://${domain}`;
  const res = await ask(transport, own, "/.well-known/jmap", "manual");
  if (res.type === "opaqueredirect") throw new Error("findServer needs a transport that shows where a redirect leads");
  const noServer = new ServerNotFound("noServer", domain, `${domain} does not say where its mail server is`);
  // 401 is what a JMAP server says to someone who has not signed in.
  if (res.ok || res.status === 401) return own;
  if (res.status >= 500) throw new ServerNotFound("unreachable", domain, `${domain} answered ${res.status}`);
  if (res.status < 300 || res.status >= 400) throw noServer;

  const to = (res.headers.get("Location") ?? "").trim();
  if (to === "") throw noServer;
  // Elsewhere on the same host: the domain is its own server.
  if (!/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(to) && !to.startsWith("//")) return own;
  const o = originOfURL(to.startsWith("//") ? "https:" + to : to);
  if (o === "insecure") throw new ServerNotFound("insecure", domain, `${domain} points to an address that is not https`);
  if (o === null) throw noServer;
  return o;
}

/** Checks that `origin` is a Mailroom server that signs in apps, and returns its sign-in
 * address (RFC 8414 section 3.3, ADR-078 section 2). */
async function checkServer(origin: string, transport: HttpTransport): Promise<string> {
  const host = hostOf(origin);
  const not = new ServerNotFound("notMailroom", host, `${host} is not a Mailroom server that signs in apps`);
  const res = await ask(transport, origin, "/.well-known/oauth-authorization-server", "error");
  if (res.status >= 500) throw new ServerNotFound("unreachable", host, `${host} answered ${res.status}`);
  if (!res.ok) throw not;
  let doc: Record<string, unknown>;
  try {
    doc = (await res.json()) as Record<string, unknown>;
  } catch {
    throw not;
  }
  if (doc === null || typeof doc !== "object" || typeof doc.issuer !== "string") throw not;
  const wrong = new ServerNotFound("wrongServer", host, `${host} names another server`);
  if (doc.issuer !== origin) throw wrong;
  for (const [key, value] of Object.entries(doc)) {
    if (/_(endpoint|uri)$/.test(key) && (typeof value !== "string" || !onOrigin(value, origin))) throw wrong;
  }
  if (doc.mailroom_app_sign_in !== true || typeof doc.authorization_endpoint !== "string") throw not;
  return doc.authorization_endpoint;
}

/** One request that says nothing about who asks. */
async function ask(transport: HttpTransport, origin: string, path: string, redirect: "manual" | "error"): Promise<Response> {
  try {
    const res = await transport.fetch(origin + path, {
      headers: { Accept: "application/json" },
      credentials: "omit",
      redirect,
    });
    return refuseRedirected(res, normalizeOrigin(origin));
  } catch (err) {
    const why = err instanceof Error ? err.message : String(err);
    throw new ServerNotFound("unreachable", hostOf(origin), `no answer from ${hostOf(origin)}: ${why}`);
  }
}
