// SPDX-License-Identifier: AGPL-3.0-only

// Session/state-string cursor types for the Mailroom client-core (spec
// docs/mailroom-spec.md §13/§14). Mirrors the RFC 8620 §2 Session object as
// internal/api/session.go actually serves it.

import type { AccountId, StateString } from "./jmap/types";
import { CAP_CALENDARS, CAP_CORE, CAP_DESK, CAP_SAVED_SEARCHES } from "./jmap/types";
import { trimTrailingSlashes } from "./trimEnd";

/** A JMAP account entry within the Session object (RFC 8620 §2). */
export interface SessionAccount {
  name: string;
  isPersonal: boolean;
  isReadOnly: boolean;
  accountCapabilities: Record<string, unknown>;
}

/** The RFC 8620 §2 Session object. Same-origin, cookie-authenticated.
 *
 * `downloadUrl`, `uploadUrl` and `eventSourceUrl` are TEMPLATES, and (since #85)
 * every one of them is routed: attachments download, compose uploads, and change
 * detection subscribes to the EventSource stream instead of polling. They are
 * expanded in core/jmap/blobs.ts — no module hardcodes a Mailroom URL. */
export interface JmapSession {
  capabilities: Record<string, unknown>;
  accounts: Record<AccountId, SessionAccount>;
  primaryAccounts: Record<string, AccountId>;
  username: string;
  apiUrl: string;
  downloadUrl: string;
  uploadUrl: string;
  eventSourceUrl: string;
  /** Mailroom extension, not RFC 8620 (#131): the inline-rendering route for one
   * MIME part. Optional so an older server (or a fixture) yields no
   * preview affordance rather than a broken one. */
  previewUrl?: string;
  state: StateString;
}

const ORIGIN_PREFIX = /^[a-z][a-z0-9+.-]*:\/\/[^/?#]*/i;

/**
 * The session with its URLs made same-origin.
 *
 * The server hands out ABSOLUTE URLs (RFC 8620 §2; a stock client cannot use a
 * relative one). This client is served by that same server, so it keeps only
 * the path and query of each: a request goes to the origin the page was loaded
 * from, whatever scheme or host the server believed it was reached on (behind a
 * TLS-terminating proxy that is the difference between working and a blocked
 * mixed-content request). A relative URL, from an older server or a fixture, is
 * left as it is. Done with a prefix match rather than `new URL`, which would
 * percent-encode the `{template}` braces.
 */
export function sameOriginSession(session: JmapSession): JmapSession {
  const strip = (u: string | undefined): string | undefined => u?.replace(ORIGIN_PREFIX, "");
  return {
    ...session,
    apiUrl: strip(session.apiUrl) ?? session.apiUrl,
    downloadUrl: strip(session.downloadUrl) ?? session.downloadUrl,
    uploadUrl: strip(session.uploadUrl) ?? session.uploadUrl,
    eventSourceUrl: strip(session.eventSourceUrl) ?? session.eventSourceUrl,
    ...(session.previewUrl !== undefined ? { previewUrl: strip(session.previewUrl) } : {}),
  };
}

/** A session whose URLs name a different origin than the one the client was
 * configured for. Never adopted: see originBoundSession. */
export class SessionOriginError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "SessionOriginError";
  }
}

/**
 * The session with its URLs resolved against an explicit server origin
 * (bearer mode, where there is no page origin to fall back on).
 *
 * Same protection as sameOriginSession, stated explicitly: a session whose
 * apiUrl, downloadUrl, uploadUrl, eventSourceUrl or previewUrl names another
 * origin is REFUSED, because a bearer token would otherwise be sent wherever a
 * (possibly compromised or misconfigured) server pointed it. A relative URL is
 * resolved against `origin`. Prefix matching, not `new URL`, for the reason given
 * on sameOriginSession.
 */
export function originBoundSession(session: JmapSession, origin: string): JmapSession {
  const want = trimTrailingSlashes(origin.trim()).toLowerCase();
  if (want === "") throw new SessionOriginError("a server origin is required to resolve the session's URLs");
  // FAIL CLOSED: a URL is accepted only as a path with exactly one leading "/"
  // and no backslash (resolved against the origin), or as an absolute URL on
  // exactly the configured origin. Anything else (a scheme-relative "//host", a
  // backslash form a URL parser may read as one, "scheme:host" with no "//",
  // whitespace or control characters) is refused: passed through, it would let
  // a runtime's URL parser send the bearer token to another host.
  const bind = (name: string, u: string): string => {
    if (/[\\\s\u0000-\u001f\u007f]/.test(u)) {
      throw new SessionOriginError(`session ${name} is not a URL the client will send a token to`);
    }
    if (u.startsWith("/") && !u.startsWith("//")) return trimTrailingSlashes(origin.trim()) + u;
    const m = ORIGIN_PREFIX.exec(u);
    if (!m || m[0].toLowerCase() !== want || (u.length > m[0].length && u[m[0].length] !== "/")) {
      throw new SessionOriginError(`session ${name} points at another origin than the server's`);
    }
    return u;
  };
  return {
    ...session,
    apiUrl: bind("apiUrl", session.apiUrl),
    downloadUrl: bind("downloadUrl", session.downloadUrl),
    uploadUrl: bind("uploadUrl", session.uploadUrl),
    eventSourceUrl: bind("eventSourceUrl", session.eventSourceUrl),
    ...(session.previewUrl !== undefined ? { previewUrl: bind("previewUrl", session.previewUrl) } : {}),
  };
}

/** What to assume for `maxCallsInRequest` when the session does not advertise
 * it. Deliberately small: a batch OVER the server's limit is refused whole
 * (internal/api/service.go answers a request-level 400), so under-guessing
 * costs one extra round trip and over-guessing costs the entire operation. */
export const DEFAULT_MAX_CALLS_IN_REQUEST = 8;

/**
 * How many method calls this server takes in one request (RFC 8620 §2).
 *
 * Read rather than assumed by anything that builds a batch whose size depends
 * on the data — a desk with many areas, a bulk archive with many chunks. The
 * whole batch is refused when it is too long, so the count has to be bounded by
 * what the server said rather than by what looked reasonable.
 */
export function maxCallsInRequest(session: JmapSession | null): number {
  const core = session?.capabilities?.[CAP_CORE] as { maxCallsInRequest?: number } | undefined;
  const n = core?.maxCallsInRequest;
  return typeof n === "number" && n >= 1 ? Math.floor(n) : DEFAULT_MAX_CALLS_IN_REQUEST;
}

/** What to assume for `maxObjectsInGet` when the session does not advertise
 * it. Small for the reason DEFAULT_MAX_CALLS_IN_REQUEST is: under-guessing
 * costs one more Email/get, over-guessing asks for a refusal. */
export const DEFAULT_MAX_OBJECTS_IN_GET = 100;

/**
 * How many ids one `/get` may name on this server (RFC 8620 §2).
 *
 * Read by the desk (#665), whose single Email/get hydrates every section at
 * once: the sum of the sections' windows has to fit, or the ids are fetched in
 * chunks this size.
 */
export function maxObjectsInGet(session: JmapSession | null): number {
  const core = session?.capabilities?.[CAP_CORE] as { maxObjectsInGet?: number } | undefined;
  const n = core?.maxObjectsInGet;
  return typeof n === "number" && n >= 1 ? Math.floor(n) : DEFAULT_MAX_OBJECTS_IN_GET;
}

/**
 * Whether this server answers `Area/getDesk` (#665): the whole desk — the
 * counts and every section's page — from one resolution of every message's
 * area, instead of `Area/getSummary` plus an `Email/query` per section that
 * each resolve it again.
 *
 * Read from the `getDesk` flag of the `urn:mailroom:desk` capability object
 * (internal/api/session.go deskCapability), because an older server advertises
 * the same URN without the method; asking it would cost a failed call.
 */
export function hasDeskSnapshot(session: JmapSession | null): boolean {
  const desk = session?.capabilities?.[CAP_DESK] as { getDesk?: unknown } | undefined;
  return desk?.getDesk === true;
}

/** The JMAP object types Mailroom tracks a `/changes` cursor for.
 *
 * `Area` and `DeskPreferences` (#375, urn:mailroom:desk) are here for the same
 * reason as the rest: both append change_log rows and both serve `/changes`
 * (internal/api/service.go), and both decide what the desk DRAWS — an area
 * renamed or the line moved on another device changes which mail is on the
 * surface here.
 *
 * `ClientPreferences` (#375 increment 5) is here for the same reason and, since
 * #474, is pushed like the rest — see PUSH_TYPES below. */
export type ChangeType =
  | "Email"
  | "Mailbox"
  | "Thread"
  | "Label"
  | "Identity"
  | "EmailSubmission"
  | "Area"
  | "DeskPreferences"
  | "ClientPreferences"
  | "SavedSearch";

export const CHANGE_TYPES: readonly ChangeType[] = [
  "Email",
  "Mailbox",
  "Thread",
  "Label",
  "Identity",
  "EmailSubmission",
  "Area",
  "DeskPreferences",
  "ClientPreferences",
  "SavedSearch",
];

/**
 * The types the EVENT STREAM will accept in `?types=` — ALL of them, since
 * #474.
 *
 * ⚠ THIS IS NOT A TIDINESS ALIAS, AND GETTING IT WRONG BREAKS PUSH ENTIRELY.
 * `internal/api/eventsource.go` lists the pushable types in `eventSourceTypes`
 * and `parseEventTypes` answers an unknown name with a request-level 400 —
 * "this server does not push changes for …" — which is refused WHOLE. So a
 * name in here that the server does not know does not cost one type's
 * freshness, it costs the entire EventSource connection and drops the client
 * back to polling for everything. The two lists have to agree, and this
 * constant is the seam where that is asserted (core/sync.desk.test.ts).
 *
 * It was a strict subset until #474: `ClientPreferences` had its own /changes
 * method and its own change_log rows but had been left off the server's
 * list, so appearance changed on the desktop reached the laptop on the fallback
 * poll rather than instantly. `store.ObjectClientPreferences` is in
 * `eventSourceTypes` now, so the subset is the whole set — kept as its own name
 * rather than collapsed into CHANGE_TYPES because the two mean different
 * things: one is "what this client tracks a cursor for", the other is "what
 * this server will push", and the next type added could easily be in the first
 * and not yet the second.
 */
export const PUSH_TYPES: readonly ChangeType[] = CHANGE_TYPES;

/** Types that only say "ask again" to whoever shows them: calendars have no cursor here,
 * and their pages read what they need (store.ts `calendarsMoved`). */
export type SignalType = "Calendar" | "CalendarAccount";
export const CALENDAR_SIGNALS: readonly SignalType[] = ["Calendar", "CalendarAccount"];

/** PUSH_TYPES, less what THIS server does not push, and with the signals it has. Saved searches are pushed since
 * the release that can show them in the Inbox (ADR-069), and naming them to an older
 * server would cost the whole stream (above). */
export function pushTypesFor(session: JmapSession | null): readonly (ChangeType | SignalType)[] {
  const cap = session?.capabilities?.[CAP_SAVED_SEARCHES] as { maxInInbox?: unknown } | undefined;
  const types = typeof cap?.maxInInbox === "number" ? PUSH_TYPES : PUSH_TYPES.filter((t) => t !== "SavedSearch");
  return session?.capabilities?.[CAP_CALENDARS] === undefined ? types : [...types, ...CALENDAR_SIGNALS];
}

/**
 * SyncCursor holds the per-type state strings this client has synced to, so
 * `Foo/changes` calls know where to resume (spec §13's "opaque per-type state
 * strings with exactly-correct `/changes` deltas", backed by the change log,
 * spec §14). A null entry means "never synced this type" — the first fetch of
 * that type establishes the cursor from its `state`/`queryState`.
 */
export type SyncCursor = Record<ChangeType, StateString | null> & {
  accountId: AccountId;
};

/**
 * The RFC 8620 §7.3 StateChange object: what the EventSource stream pushes when
 * a type's state moves. It carries the NEW STATE, not the changes themselves —
 * the client answers it with `Foo/changes`, which is the only authority on what
 * actually moved (and the same call the polling fallback makes).
 */
export interface StateChange {
  "@type": "StateChange";
  changed: Record<AccountId, Partial<Record<ChangeType, StateString>>>;
}

export function emptySyncCursor(accountId: AccountId): SyncCursor {
  return {
    accountId,
    Email: null,
    Mailbox: null,
    Thread: null,
    Label: null,
    Identity: null,
    EmailSubmission: null,
    Area: null,
    DeskPreferences: null,
    ClientPreferences: null,
    SavedSearch: null,
  };
}

/**
 * One thing an app depends on (ADR-060 section 3.5): any of `urns`, which are a
 * capability and the successors of it the app knows (a breaking change is a new
 * URN, `urn:mailroom:desk:v2`), at `revision` or later when given.
 */
export interface CapabilityNeed {
  urns: readonly string[];
  revision?: number;
}

/** The sentence every app shows when the server no longer offers what it needs. */
export const SERVER_TOO_NEW = "This server is too new for this app. Update the app to keep using it.";

/** The sentence every app shows when the server is older than a feature needs. */
export const SERVER_TOO_OLD = "This server is too old for this feature. Ask whoever runs it to update it.";

/**
 * The ONE decision (ADR-060 section 3.5) of whether a server can serve an app:
 * for each need, is one of its URNs advertised, at the revision asked for? A
 * need none of whose URNs is advertised is `tooNew` when the server advertises a
 * Mailroom capability with the same base name the app does not know (it moved
 * on), and `tooOld` otherwise. A capability object with no `revision` reads as
 * revision 1 (a server from before versioned capabilities).
 */
export function serverCompatibility(
  session: Pick<JmapSession, "capabilities">,
  needs: readonly CapabilityNeed[],
): { ok: boolean; tooNew: CapabilityNeed[]; tooOld: CapabilityNeed[] } {
  const caps = session.capabilities as Record<string, unknown>;
  const revisionOf = (urn: string): number => {
    const r = (caps[urn] as { revision?: unknown } | null | undefined)?.revision;
    return typeof r === "number" ? r : 1;
  };
  const base = (urn: string): string => urn.replace(/:v\d+$/, "");
  const tooNew: CapabilityNeed[] = [];
  const tooOld: CapabilityNeed[] = [];
  for (const need of needs) {
    const met = need.urns.some((u) => u in caps && (need.revision === undefined || revisionOf(u) >= need.revision));
    if (met) continue;
    const known = new Set(need.urns);
    const moved = need.urns.some((u) => Object.keys(caps).some((c) => !known.has(c) && base(c) === base(u)));
    (moved ? tooNew : tooOld).push(need);
  }
  return { ok: tooNew.length === 0 && tooOld.length === 0, tooNew, tooOld };
}
