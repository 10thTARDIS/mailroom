// SPDX-License-Identifier: AGPL-3.0-only

// JmapClient — the real JMAP transport for Mailroom (spec §13).
//
// Framework-agnostic / DOM-free by construction: no `document`/`window` here.
// `fetch` is a runtime Web API (browsers, Node 18+, Deno, React Native,
// Tauri's webview), not a UI framework, so a native shell can import this
// module unmodified (spec §12).
//
// Design notes that matter:
//
//   - ONE batched POST per logical operation. RFC 8620 §3.2's request object
//     takes a list of method calls and §3.7's result references let a later
//     call consume an earlier one's output, so "list the inbox" is a SINGLE
//     round trip: Email/query then Email/get with `#ids` pointing at it. The
//     client exposes `request()` (raw batch) and thin typed helpers over it.
//   - Errors are typed, not thrown as strings. `JmapAuthError` (401/403) is
//     what the shell turns into a login redirect; `JmapMethodError` carries the
//     RFC 8620 §3.6.2 method error; `JmapTransportError` is a network/HTTP
//     failure, which is what makes an action queue retry instead of roll back.
//   - Authentication is the host's AuthProvider (ADR-060). The web default is
//     cookie mode: every request goes out with `credentials: "include"` and no
//     Authorization header. Bearer mode sends the provider's headers instead,
//     and retries once after a refresh on a 401.

import type {
  Account,
  StuckChangesResponse,
  SyncNowResponse,
  ImportFailuresResponse,
  ApiKey,
  ApiKeyEvent,
  ApiKeySettings,
  OAuthClient,
  ApiKeysCapability,
  AIHelp,
  AIProvider,
  AIQuestions,
  AIRefusal,
  AIReply,
  ActivityPage,
  ActivitySource,
  SignedInDevice,
  AddressBook,
  AddressBookAccount,
  ContactFileAnswer,
  RuleFileAnswer,
  AddressBookPreview,
  AddressBookQuestion,
  DeletedCard,
  LostEdit,
  ContactGroup,
  AddressBookSignIn,
  UnsubscribeCheck,
  UnsubscribeSendResult,
  PendingAction,
  SuppressedRefusal,
  Area,
  BlobId,
  ChangesArgs,
  ChangesResult,
  ComposeSnippet,
  CategoryTabState,
  SavedSearch,
  Contact,
  SenderGroupBy,
  SenderSortBy,
  SenderStatsResult,
  FollowUpItem,
  FollowUpResult,
  Email,
  EmailSubmission,
  EmailSubmissionFilter,
  GetArgs,
  GetResult,
  Id,
  Identity,
  Invocation,
  JmapRequest,
  JmapResponse,
  Label,
  Mailbox,
  MethodErrorArgs,
  PgpCapability,
  PushCapability,
  QueryArgs,
  ContactKeyDecision,
  ContactKeyImportResult,
  RecipientKeyInfo,
  QueryResult,
  RemoteAllow,
  Rule,
  RemovedAreaLabel,
  RuleApplyResult,
  RuleCondition,
  RuleInduceResult,
  AreaMember,
  AreaMemberMovePreview,
  AreaMemberMoveResult,
  AreaDeliverResult,
  AreaRuleSuggestion,
  LearnedSender,
  LearnedSortingStatus,
  AttachmentSearchStatus,
  LearningStatus,
  RulePreview,
  RuleTightenResult,
  SearchSnippet,
  SendQuotaResult,
  AccountHealthResult,
  SetArgs,
  SetResult,
  SetupApplyResult,
  SetupCensusResult,
  SetupGetResult,
  SetupPlan,
  SetupPreviewResult,
  Thread,
  UserKey,
  DevicePush,
  CollectedPush,
  DevicePushInput,
  WebPushSubscription,
  WebPushSubscriptionGetResult,
  Calendar,
  CalendarAccount,
  CalendarSignIn,
  CalendarEventDetails,
  CalendarEventDraft,
  CalendarWindow,
  InviteOutcome,
  CalendarsCapability,
  DisposableAddress,
  DisposableCapability,
  DisposableService,
  DisposableServiceSettings,
  Webhook,
  WebhookAttempt,
  WebhookSettings,
  WebhooksCapability,
} from "./types";
import { CAP_ACCOUNTS, CAP_ACTIVITY, CAP_APIKEYS, CAP_ASSIST, CAP_CALENDARS, CAP_CATEGORY_TABS, CAP_COMPOSE_SNIPPETS, CAP_CONTACTS, CAP_DEVICES, CAP_DISPOSABLE, CAP_LABELS, CAP_OUT_OF_OFFICE, CAP_PGP, CAP_PUSH, CAP_REMOTE_CONTENT, CAP_RULES, CAP_SAVED_SEARCHES, CAP_SEARCH, CAP_SERVER_FILTERS, CAP_TRIAGE, CAP_UNSUBSCRIBE, CAP_WEBHOOKS, MAILROOM_USING } from "./types";
import { ABOUT } from "../searchQuery";
import type { OutOfOffice, OutOfOfficeUpdate, ServerFilter, ServerFilters, ServerFiltersCapability } from "./types";
import type {
  ContactMergeResult,
  ContactSeparateResult,
  ContactKeyEvent,
  ContactKeyRefreshResult,
  HeldContactKey,
  KeyExpiryArg,
  SetError,
  UserKeyReplaceResult,
  UserKeysResult,
  UserKeyUpdated,
} from "./types";
import type { UploadResult } from "./blobs";
import {
  blockedFromResponse,
  downloadUrl,
  eventSourceUrl,
  previewUrl,
  uploadBlob,
  uploadUrl,
} from "./blobs";
import type { BlobBlocked, BlobFetch, BlobPreviewText, BlobProbe } from "./blobs";
import { sameOriginSession, originBoundSession, type JmapSession } from "../session";
import {
  authorizedFetch,
  cookieAuth,
  fetchTransport,
  resolveAgainst,
  type AuthProvider,
  type HttpTransport,
  type ServerOrigin,
} from "../host";

/** The session was rejected: the caller must re-authenticate (401/403). */
/**
 * A redirect where Mailroom itself never redirects: the session resource and the
 * API answer directly, and an expired Mailroom session is a 401. A redirect on
 * these requests therefore comes from a sign-in gate IN FRONT of Mailroom (a
 * reverse proxy with forward authentication) whose own session has expired.
 *
 * With the default `redirect: "follow"`, the browser follows it to the gate's
 * sign-in page on another origin, CORS refuses the response, and fetch rejects
 * exactly as it does when the network is down: the app said "Offline" and
 * Retry could never succeed. With `redirect: "manual"` the redirect arrives as
 * an opaque response instead, so it can be read as what it is: signed out.
 * The usual signed-out path (a full page load to sign in) then passes through
 * the gate, which renews itself.
 */
function isGateRedirect(res: Response): boolean {
  return res.type === "opaqueredirect" || (res.status >= 300 && res.status < 400);
}

export class JmapAuthError extends Error {
  readonly status: number;
  constructor(status: number) {
    super(`jmap: unauthenticated (HTTP ${status})`);
    this.name = "JmapAuthError";
    this.status = status;
  }
}

/** The request never produced a JMAP response (network down, 5xx, bad JSON).
 * Retryable by definition — the mutation may or may not have been applied, so
 * every mutation this client sends must be idempotent. */
export class JmapTransportError extends Error {
  readonly status: number | null;
  constructor(message: string, status: number | null = null) {
    super(`jmap: ${message}`);
    this.name = "JmapTransportError";
    this.status = status;
  }
}

/** A method-level error (RFC 8620 §3.6.2): the server understood us and said no. */
export class JmapMethodError extends Error {
  readonly type: string;
  readonly description: string | undefined;
  readonly unknownGroup: string | null;
  readonly nothingToCompare: boolean;
  readonly callId: string;
  constructor(callId: string, args: MethodErrorArgs) {
    super(`jmap: ${args.type}${args.description ? `: ${args.description}` : ""}`);
    this.name = "JmapMethodError";
    this.type = args.type;
    this.description = args.description;
    this.unknownGroup = args.unknownGroup ?? null;
    this.nothingToCompare = args.nothingToCompare ?? false;
    this.callId = callId;
  }
}

/** The server's words for a question that was not answered (docs/api/assist.md). */
const AI_REFUSALS: ReadonlyMap<string, AIRefusal> = new Map([
  ["assistOff", "off"],
  ["assistAskAgain", "askAgain"],
  ["assistBusy", "busy"],
  ["assistNothingToRead", "nothingToRead"],
  ["overQuota", "overLimit"],
  ["requestTooLarge", "tooLong"],
]);

export interface JmapClientConfig {
  /** The JMAP session resource. Same-origin: `/jmap/session` (the server also
   * serves the RFC 8620 well-known alias `/.well-known/jmap`). */
  sessionUrl?: string;
  /** Injectable fetch (tests). Shorthand for `transport: fetchTransport(fetch)`;
   * `transport` wins when both are given. */
  fetch?: typeof fetch;
  /** Every request goes through this (ADR-060). Default: `globalThis.fetch`. */
  transport?: HttpTransport;
  /** How requests authenticate. Default: cookie mode (`credentials: "include"`,
   * no Authorization header), which is what the web app has always done. */
  auth?: AuthProvider;
  /** The absolute origin URLs resolve against. Default `""`: the page's own
   * origin, relative URLs, as always. Required in bearer mode, where a session
   * naming any other origin is refused. */
  origin?: ServerOrigin;
}

/** A method (or capability) this server does not advertise, refused BEFORE any
 * request is made rather than failing at call time on the server. */
export class JmapUnsupportedError extends Error {
  readonly urn: string;
  readonly method: string | null;
  constructor(urn: string, method: string | null = null) {
    super(
      method !== null
        ? `${method} needs ${urn}, which this server does not advertise`
        : `${urn} is not advertised by this server`,
    );
    this.name = "JmapUnsupportedError";
    this.urn = urn;
    this.method = method;
  }
}

/** The capability a method needs, by the object type before the slash, for the
 * groups whose capability is unambiguous from the prefix (internal/api
 * capability.go `methodCapabilities`). Everything else is left to the server:
 * `Email/*` alone spans several capabilities, so it is not guessed at here. */
const METHOD_PREFIX_CAPABILITY: ReadonlyMap<string, string> = new Map([
  ["Label", CAP_LABELS],
  ["Rule", CAP_RULES],
  ["RemoteAllow", CAP_REMOTE_CONTENT],
  ["RemoteContent", CAP_REMOTE_CONTENT],
  ["ComposeSnippet", CAP_COMPOSE_SNIPPETS],
  ["SavedSearch", CAP_SAVED_SEARCHES],
  ["CategoryTab", CAP_CATEGORY_TABS],
  ["Triage", CAP_TRIAGE],
  ["Account", CAP_ACCOUNTS],
  ["SenderStats", CAP_CONTACTS],
  ["AddressBookAccount", CAP_CONTACTS],
  ["AddressBook", CAP_CONTACTS],
  ["WebPushSubscription", CAP_PUSH],
  ["UserKey", CAP_PGP],
  ["RecipientKey", CAP_PGP],
  ["ContactKey", CAP_PGP],
  ["OutOfOffice", CAP_OUT_OF_OFFICE],
  ["ServerFilters", CAP_SERVER_FILTERS],
  ["ApiKey", CAP_APIKEYS],
  ["PendingAction", CAP_APIKEYS],
  ["OAuthClient", CAP_APIKEYS],
  ["OAuthFamily", CAP_APIKEYS],
  ["Webhook", CAP_WEBHOOKS],
  ["CalendarAccount", CAP_CALENDARS],
  ["Calendar", CAP_CALENDARS],
  ["CalendarEvent", CAP_CALENDARS],
  ["DisposableService", CAP_DISPOSABLE],
  ["DisposableAddress", CAP_DISPOSABLE],
  ["SignedInDevice", CAP_DEVICES],
  ["AppDevice", CAP_DEVICES],
  ["Activity", CAP_ACTIVITY],
  ["Assist", CAP_ASSIST],
]);

/** A method call the caller wants dispatched, before it is turned into an
 * RFC 8620 Invocation triple. */
export interface Call {
  name: string;
  args: Record<string, unknown>;
  id: string;
}

/** One method response, already sorted into "worked" / "the server said no". */
export interface CallResult<T = Record<string, unknown>> {
  id: string;
  name: string;
  value: T | null;
  error: JmapMethodError | null;
}

export const DEFAULT_SESSION_URL = "/jmap/session";

/**
 * One page of the OUTBOX, as the pair of calls that fetches it (#653):
 * `EmailSubmission/query {filter: {inOutbox: true}}` and the
 * `EmailSubmission/get` that hydrates its ids through an RFC 8620 §3.7 `#ids`
 * back-reference — one round trip, the shape every list in this client uses.
 *
 * WHY THE OUTBOX NEEDS ITS OWN BOOTSTRAP: submissions used to reach the store
 * only from this tab's own sends and from `/changes`, and a reload has neither
 * — so the Outbox was empty after every reload, and a failed send or a Send
 * Later vanished without the user doing anything. `EmailSubmission/get` with
 * `ids: null` is no substitute: it answers the 100 most recent and does not
 * say so.
 *
 * Built here rather than in sync.ts so the method names sit in the one file
 * internal/api/client_contract_test.go scans for "every method the client can
 * put on the wire has its capability in MAILROOM_USING".
 *
 * `calculateTotal` is always on: the caller pages while `position + ids` is
 * short of `total`, which is what makes the server's cap (it reports `limit`)
 * impossible to hit silently.
 */
export function outboxPageCalls(accountId: string, position: number, tag: string): Call[] {
  return [
    {
      name: "EmailSubmission/query",
      args: {
        accountId,
        filter: { inOutbox: true } satisfies EmailSubmissionFilter,
        position,
        calculateTotal: true,
      },
      id: `${tag}q`,
    },
    {
      name: "EmailSubmission/get",
      args: {
        accountId,
        "#ids": { resultOf: `${tag}q`, name: "EmailSubmission/query", path: "/ids" },
      },
      id: `${tag}g`,
    },
  ];
}

/** The `using` set for WebPushSubscription calls (ADR-016): the base Mailroom
 * set plus `urn:mailroom:push`. Scoped to the push helpers so ordinary mail
 * requests never declare a capability the server might not advertise — the push
 * methods are only ever invoked when the session advertises push in the first
 * place (JmapClient.vapidPublicKey() gates it). */
const PUSH_USING: readonly string[] = [...MAILROOM_USING, CAP_PUSH];

/** The shape of an image-proxy path (internal/api/proxy.go): two ULIDs and a
 * 32-hex token. */
const PROXY_PATH = /^\/jmap\/proxy\/[0-9A-Za-z]{26}\/[0-9A-Za-z]{26}\/[0-9a-f]{32}$/;

/** The raster types the image proxy re-serves (proxy.go's
 * proxyImageContentType) and so the only ones a proxied image is accepted as.
 * No SVG, for the reason given there. */
const PROXIED_IMAGE_TYPES = new Set([
  "image/png",
  "image/jpeg",
  "image/gif",
  "image/webp",
  "image/avif",
  "image/bmp",
  "image/x-icon",
  "image/vnd.microsoft.icon",
]);

/** The media types a `cid:` part may be rendered inline as (Forgejo #99). It is
 * the raster subset of blob.go's own download allowlist, and it deliberately
 * OMITS image/svg+xml (a scripting context) — the download endpoint already
 * refuses to serve SVG as image/svg+xml (it becomes application/octet-stream),
 * and this refuses to render anything that is not a real raster image. */
const INLINE_IMAGE_TYPES = new Set([
  "image/png",
  "image/jpeg",
  "image/gif",
  "image/webp",
  "image/bmp",
  "image/avif",
  "image/tiff",
  "image/heic",
]);

/** Errors of Unsubscribe/send that come before the request is made. */
const UNSUBSCRIBE_NOT_SENT = new Set(["notFound", "invalidArguments", "accountNotFound", "forbidden", "unknownMethod"]);

export class JmapClient {
  private readonly sessionUrl: string;
  /** Every request leaves through here: resolved against the origin, authorized
   * by the AuthProvider, sent by the transport (see authorizedFetch). */
  private readonly doFetch: (url: string, init?: RequestInit) => Promise<Response>;
  private readonly auth: AuthProvider;
  private readonly origin: ServerOrigin;
  private session: JmapSession | null = null;

  constructor(config: JmapClientConfig = {}) {
    this.auth = config.auth ?? cookieAuth;
    this.origin = config.origin ?? "";
    if (this.auth.mode === "bearer" && this.origin.trim() === "") {
      throw new Error("bearer auth needs an explicit server origin");
    }
    this.sessionUrl = resolveAgainst(this.origin, config.sessionUrl ?? DEFAULT_SESSION_URL);
    const transport = config.transport ?? fetchTransport(config.fetch);
    this.doFetch = (url, init) =>
      authorizedFetch(transport, this.auth, resolveAgainst(this.origin, url), init, this.origin);
  }

  /** Binds a server-supplied session to this client's origin policy: cookie mode
   * keeps only the path (the page's own origin), bearer mode requires the
   * server's explicit origin and refuses any other. */
  private bindSession(session: JmapSession): JmapSession {
    return this.auth.mode === "bearer" ? originBoundSession(session, this.origin) : sameOriginSession(session);
  }

  /**
   * Whether this server advertises `urn`, and (when `revision` is given) at that
   * revision or later, read from the session. The capability object's `revision`
   * is absent on a server that predates versioned capabilities: that reads as
   * revision 1. False before `connect()`.
   */
  supports(urn: string, revision?: number): boolean {
    if (!this.hasCapability(urn)) return false;
    if (revision === undefined) return true;
    const cap = this.session?.capabilities[urn] as { revision?: unknown } | null | undefined;
    const have = typeof cap?.revision === "number" ? cap.revision : 1;
    return have >= revision;
  }

  /** The session fetched by `connect()`, or null before it. */
  get currentSession(): JmapSession | null {
    return this.session;
  }

  /** The primary account id (Mailroom has exactly one account per user, whose
   * id IS the user's ULID — internal/api/service.go `resolveAccount`). */
  get accountId(): string {
    const s = this.session;
    if (!s) throw new JmapTransportError("not connected: call connect() first");
    const primary = s.primaryAccounts[
      "urn:ietf:params:jmap:mail"
    ] as string | undefined;
    const id = primary ?? Object.keys(s.accounts)[0];
    if (!id) throw new JmapTransportError("session has no accounts");
    return id;
  }

  /**
   * Adopts a session saved on this device (the offline reading cache, ADR-059)
   * when the server could not be reached on load, and ONLY then: it never
   * replaces a session `connect()` fetched. It makes the client answer the
   * questions the UI asks of it (`accountId`, `hasCapability`, URL templates)
   * while the requests themselves still fail with a transport error until
   * `connect()` succeeds. Without it, restored state with an account id would
   * send the UI's effects into "not connected" and unmount the whole app.
   */
  adoptSession(session: JmapSession): void {
    if (this.session !== null) return;
    try {
      this.session = this.bindSession(session);
    } catch {
      // A cached session naming another origin is not adopted.
    }
  }

  /** Fetches (and caches) the RFC 8620 §2 Session resource. */
  async connect(): Promise<JmapSession> {
    let res: Response;
    try {
      res = await this.doFetch(this.sessionUrl, {
        method: "GET",
        redirect: "manual",
        headers: { Accept: "application/json" },
      });
    } catch (err) {
      throw new JmapTransportError(`session fetch failed: ${String(err)}`);
    }
    if (isGateRedirect(res)) throw new JmapAuthError(0);
    if (res.status === 401 || res.status === 403) throw new JmapAuthError(res.status);
    if (!res.ok) throw new JmapTransportError(`session: HTTP ${res.status}`, res.status);
    let session: JmapSession;
    try {
      session = (await res.json()) as JmapSession;
    } catch (err) {
      throw new JmapTransportError(`session: malformed JSON: ${String(err)}`);
    }
    try {
      session = this.bindSession(session);
    } catch (err) {
      throw new JmapTransportError(`session refused: ${err instanceof Error ? err.message : String(err)}`);
    }
    this.session = session;
    return session;
  }

  /**
   * Dispatches a batch of method calls in one POST and returns one CallResult
   * per call, in request order. A method-level error does NOT throw: the batch
   * is partially successful by design (RFC 8620 §3.2), and the caller decides
   * which failures matter. Transport and auth failures DO throw — nothing in
   * the batch ran.
   */
  async request(
    calls: Call[],
    using: readonly string[] = MAILROOM_USING,
    signal?: AbortSignal,
  ): Promise<CallResult[]> {
    const s = this.session;
    if (!s) throw new JmapTransportError("not connected: call connect() first");

    // USING IS COMPUTED (ADR-060 section 2): what the caller names, intersected
    // with what the session advertises, so a newer client talks to an older
    // server without a request-level 400. A method whose capability the server
    // does not advertise fails here, typed, before anything is sent.
    for (const c of calls) {
      const urn = METHOD_PREFIX_CAPABILITY.get(c.name.slice(0, Math.max(0, c.name.indexOf("/"))));
      if (urn !== undefined && !this.hasCapability(urn)) throw new JmapUnsupportedError(urn, c.name);
    }
    const advertised = using.filter((u) => this.hasCapability(u));

    const body: JmapRequest = {
      using: advertised,
      methodCalls: calls.map((c): Invocation => [c.name, c.args, c.id]),
    };

    let res: Response;
    try {
      res = await this.doFetch(s.apiUrl, {
        method: "POST",
        redirect: "manual",
        headers: { "Content-Type": "application/json", Accept: "application/json" },
        body: JSON.stringify(body),
        ...(signal ? { signal } : {}),
      });
    } catch (err) {
      // A caller that aborted asked for this and is not owed a "transport
      // failure": hand back the abort itself so it can be told from a dropped
      // connection.
      if (signal?.aborted) throw err;
      throw new JmapTransportError(`request failed: ${String(err)}`);
    }
    if (isGateRedirect(res)) throw new JmapAuthError(0);
    if (res.status === 401 || res.status === 403) throw new JmapAuthError(res.status);
    if (!res.ok) throw new JmapTransportError(`request: HTTP ${res.status}`, res.status);

    let parsed: JmapResponse;
    try {
      parsed = (await res.json()) as JmapResponse;
    } catch (err) {
      throw new JmapTransportError(`response: malformed JSON: ${String(err)}`);
    }

    const byCallId = new Map<string, Invocation>();
    for (const inv of parsed.methodResponses ?? []) {
      // A callId is unique per batch (we generate them), so first-wins is safe.
      if (!byCallId.has(inv[2])) byCallId.set(inv[2], inv);
    }

    return calls.map((c): CallResult => {
      const inv = byCallId.get(c.id);
      if (!inv) {
        return {
          id: c.id,
          name: c.name,
          value: null,
          error: new JmapMethodError(c.id, {
            type: "serverFail",
            description: "no response for this method call",
          }),
        };
      }
      if (inv[0] === "error") {
        return {
          id: c.id,
          name: c.name,
          value: null,
          error: new JmapMethodError(c.id, inv[1] as unknown as MethodErrorArgs),
        };
      }
      return { id: c.id, name: c.name, value: inv[1], error: null };
    });
  }

  /** Dispatches a single call and throws on a method error — the ergonomic form
   * for the many places where a failure has no partial-success story. */
  async call<T>(
    name: string,
    args: Record<string, unknown>,
    using: readonly string[] = MAILROOM_USING,
  ): Promise<T> {
    const [result] = await this.request([{ name, args, id: "c0" }], using);
    if (!result) throw new JmapTransportError(`no result for ${name}`);
    if (result.error) throw result.error;
    return result.value as T;
  }

  // -- Typed helpers ---------------------------------------------------------
  // Thin sugar over call(); anything that wants batching uses request() with
  // result references directly (see core/sync.ts).

  emailGet(args: GetArgs): Promise<GetResult<Email>> {
    return this.call("Email/get", args as unknown as Record<string, unknown>);
  }
  emailQuery(args: QueryArgs): Promise<QueryResult> {
    return this.call("Email/query", args as unknown as Record<string, unknown>);
  }
  emailChanges(args: ChangesArgs): Promise<ChangesResult> {
    return this.call("Email/changes", args as unknown as Record<string, unknown>);
  }
  emailSet(args: SetArgs): Promise<SetResult<Email>> {
    return this.call("Email/set", args as unknown as Record<string, unknown>);
  }
  mailboxGet(args: GetArgs): Promise<GetResult<Mailbox>> {
    return this.call("Mailbox/get", args as unknown as Record<string, unknown>);
  }
  mailboxChanges(args: ChangesArgs): Promise<ChangesResult> {
    return this.call("Mailbox/changes", args as unknown as Record<string, unknown>);
  }
  /**
   * `Mailbox/set` accepts exactly ONE property: `syncScope` (#62). Creating,
   * renaming and destroying mailboxes are refused server-side, and a patch that
   * mentions any other property is refused WHOLE — so this is not a general
   * mailbox editor and must not be used as one.
   */
  mailboxSet(args: SetArgs): Promise<SetResult<Mailbox>> {
    return this.call("Mailbox/set", args as unknown as Record<string, unknown>);
  }
  threadGet(args: GetArgs): Promise<GetResult<Thread>> {
    return this.call("Thread/get", args as unknown as Record<string, unknown>);
  }
  labelGet(args: GetArgs): Promise<GetResult<Label>> {
    return this.call("Label/get", args as unknown as Record<string, unknown>);
  }
  labelSet(args: SetArgs): Promise<SetResult<Label>> {
    return this.call("Label/set", args as unknown as Record<string, unknown>);
  }
  /** urn:mailroom:rules (#155). Rule/query returns ids in EVALUATION order
   * (priority, lower first) — not an arbitrary order the client may re-sort,
   * because the order IS the semantics: `stop` halts everything after it. */
  ruleQuery(args: { accountId: string }): Promise<QueryResult> {
    return this.call("Rule/query", args as unknown as Record<string, unknown>);
  }
  ruleGet(args: GetArgs): Promise<GetResult<Rule>> {
    return this.call("Rule/get", args as unknown as Record<string, unknown>);
  }
  ruleSet(args: SetArgs): Promise<SetResult<Rule>> {
    return this.call("Rule/set", args as unknown as Record<string, unknown>);
  }
  /** urn:mailroom:remotecontent (#202): the remembered per-sender "load this
   * sender's images" decisions.
   *
   * Reading the whole list is the ordinary call — there is no /query, because the
   * client has to match every sender it renders against every grant, so it wants
   * all of them anyway. Writing goes through remoteAllowSet: creates take
   * `{kind, value}` and there is deliberately no update form, since changing a
   * grant is revoking one decision and making another. */
  /** urn:mailroom:composesnippets (#56): saved signatures and templates. Read whole
   * — a compose window needs the signatures for the identity it is sending as AND
   * the templates, and both are a handful of rows. */
  composeSnippetGet(args: GetArgs): Promise<GetResult<ComposeSnippet>> {
    return this.call("ComposeSnippet/get", args as unknown as Record<string, unknown>);
  }
  composeSnippetSet(args: SetArgs): Promise<SetResult<ComposeSnippet>> {
    return this.call("ComposeSnippet/set", args as unknown as Record<string, unknown>);
  }

  /** urn:mailroom:categorytabs (#228): the five Gmail-style tabs and their
   * per-user state — which are switched on, and in what order.
   *
   * Read whole. There are five rows, the strip needs all the enabled ones to
   * render, and a settings panel needs the disabled ones too, so filtering
   * server-side would be two calls to save nothing. Sort on each row's own
   * `position`, NOT on the capability's advertised order — that order is only
   * the default a fresh account starts from, and the user rearranges it. */
  categoryTabGet(args: GetArgs): Promise<GetResult<CategoryTabState>> {
    return this.call("CategoryTab/get", args as unknown as Record<string, unknown>);
  }
  /** Enable, disable or reorder a tab. There is no create or destroy: the
   * vocabulary is fixed, and Primary cannot be disabled — the server refuses it
   * with `invalidProperties`, so a UI should not offer the control at all
   * rather than offer one that always fails. */
  categoryTabSet(args: SetArgs): Promise<SetResult<CategoryTabState>> {
    return this.call("CategoryTab/set", args as unknown as Record<string, unknown>);
  }

  savedSearchGet(args: GetArgs): Promise<GetResult<SavedSearch>> {
    return this.call("SavedSearch/get", args as unknown as Record<string, unknown>);
  }
  savedSearchSet(args: SetArgs): Promise<SetResult<SavedSearch>> {
    return this.call("SavedSearch/set", args as unknown as Record<string, unknown>);
  }

  remoteAllowGet(args: GetArgs): Promise<GetResult<RemoteAllow>> {
    return this.call("RemoteAllow/get", args as unknown as Record<string, unknown>);
  }
  remoteAllowSet(args: SetArgs): Promise<SetResult<RemoteAllow>> {
    return this.call("RemoteAllow/set", args as unknown as Record<string, unknown>);
  }

  /** urn:mailroom:remotecontent (ADR-026 §3c): "the user clicked Show remote
   * content on THIS message". Not a stored object and not a grant — a
   * short-lived, in-memory note the image proxy honors, so a one-off click
   * loads images without remembering the sender. */
  remoteContentRequest(args: {
    accountId: string;
    messageId: string;
  }): Promise<{ requested?: boolean; expiresIn?: number }> {
    return this.call("RemoteContent/request", args as unknown as Record<string, unknown>);
  }
  /** urn:mailroom:rules (#155): what a rule WOULD have matched, before it
   * exists. Takes a bare condition tree — no rule id, nothing saved — and
   * writes nothing. `limit` is clamped server-side; the result reports the scan
   * it actually performed, which the caller must surface rather than presenting
   * a bounded count as a total. */
  rulePreview(args: {
    accountId: string;
    conditions: RuleCondition;
    /** The label this rule would apply. Supplying it is what turns the blast
     * radius into a conflict report ("…and 3 of them you called Shopping"). */
    targetLabelId?: string;
    limit?: number;
  }): Promise<RulePreview> {
    return this.call(
      "Rule/preview",
      args as unknown as Record<string, unknown>,
    ) as Promise<RulePreview>;
  }
  /**
   * urn:mailroom:rules (#168): propose a rule from what the user has labeled —
   * or, since #446, from what the PROVIDER sorted into a folder.
   *
   * Writes nothing; the client saves an accepted candidate with Rule/set.
   *
   * ⚠ EXACTLY ONE OF `labelId` AND `mailboxId`, which is why the argument is a
   * union rather than two optional fields. Both set means "positive" would mean
   * two different things in one call, and the server answers that with
   * `invalidArguments` rather than a silent precedence rule the caller cannot
   * see; neither set is the same error. The union makes the server's rule a
   * compile error here instead of a runtime one.
   */
  ruleInduce(args: {
    accountId: string;
    limit?: number;
  } & ({ labelId: string } | { mailboxId: string })): Promise<RuleInduceResult> {
    return this.call(
      "Rule/induce",
      args as unknown as Record<string, unknown>,
    ) as Promise<RuleInduceResult>;
  }
  /** urn:mailroom:rules (#191): run a saved rule over the mail already in the
   * mailbox. THE ONE Rule/* METHOD THAT WRITES — every other one proposes.
   *
   * Additive actions only, never re-applying a label the user corrected, and
   * idempotent. `undo` with the message ids the apply returned reverses it
   * without recording corrections against the rule. */
  ruleApply(args: {
    accountId: string;
    ruleId: string;
    limit?: number;
    undo?: boolean;
    messageIds?: string[];
    /** An area-filing apply's `removedAreaLabels`, handed back on undo (#708). */
    restoreAreaLabels?: Record<string, RemovedAreaLabel[]>;
  }): Promise<RuleApplyResult> {
    return this.call(
      "Rule/apply",
      args as unknown as Record<string, unknown>,
    ) as Promise<RuleApplyResult>;
  }
  /** urn:mailroom:rules (#170): a narrower form of an EXISTING rule, built from
   * the messages the user took its label back off.
   *
   * Writes nothing, and does not consume the corrections — saving the fix is
   * what retires them, because until then the rule is still misfiling. */
  ruleTighten(args: {
    accountId: string;
    ruleId: string;
    limit?: number;
  }): Promise<RuleTightenResult> {
    return this.call(
      "Rule/tighten",
      args as unknown as Record<string, unknown>,
    ) as Promise<RuleTightenResult>;
  }
  /** urn:mailroom:rules (#176): close a message's open questions without filing
   * it — the needs-a-category queue's "none of these".
   *
   * It records NOTHING about the label being wrong. A user clearing a first-run
   * backlog is saying "not now" at least as often as "not this", and training on
   * a guess about which is how a corpus acquires labels nobody meant. */
  dismissCategory(args: {
    accountId: string;
    ids: string[];
    /** Reverse a dismissal instead of making one: the messages go back in the
     * queue. It cannot restore suggestions the dismissal deleted. */
    undo?: boolean;
  }): Promise<{ dismissed?: string[]; notFound?: string[] }> {
    return this.call("Email/dismissCategory", args as unknown as Record<string, unknown>) as Promise<{
      dismissed?: string[];
      notFound?: string[];
    }>;
  }
  /** urn:mailroom:attachmentscan (#396/#412, ADR-027 §8): lift — or restore —
   * the malware scanner's quarantine on ONE projected part.
   *
   * ⚠ KEYED ON THE PART'S CONTENT DIGEST SERVER-SIDE, not on this one message,
   * so `affectedEmailIds` can name more than `id`: every copy of those exact
   * bytes anywhere in the mailbox is covered by the one decision
   * (internal/api/attachment_scan.go's own comment). A caller that only
   * refreshes `id` after this call is refreshing an undercount. */
  /** Answer a calendar invitation (urn:mailroom:calendar, #725). The server
   * builds the iTIP REPLY, saves it as a draft and submits it through the same
   * path EmailSubmission/set create runs, so the returned submission is an
   * ordinary one — `sendAt` is the Undo Send deadline and
   * `EmailSubmission/set {undoStatus: "canceled"}` takes the answer back. */
  emailReplyToInvite(args: {
    accountId: string;
    emailId: string;
    partstat: "accepted" | "tentative" | "declined";
    sendAt?: string;
  }): Promise<{
    accountId: string;
    emailId: string;
    partstat: string;
    submission: EmailSubmission | null;
    newState: string;
  }> {
    return this.call("Email/replyToInvite", args as unknown as Record<string, unknown>) as Promise<{
      accountId: string;
      emailId: string;
      partstat: string;
      submission: EmailSubmission | null;
      newState: string;
    }>;
  }

  /** Send a read receipt (RFC 9007 MDN/send). Only ever called because a person
   * pressed Send: the server refuses an automatic disposition outright. */
  mdnSend(args: {
    accountId: string;
    send: Record<
      string,
      {
        forEmailId: string;
        disposition: { actionMode: "manual-action"; sendingMode: "MDN-sent-manually"; type: "displayed" };
      }
    >;
  }): Promise<{
    accountId: string;
    sent: Record<string, unknown> | null;
    notSent: Record<string, { type: string; description?: string }> | null;
  }> {
    return this.call("MDN/send", args as unknown as Record<string, unknown>) as Promise<{
      accountId: string;
      sent: Record<string, unknown> | null;
      notSent: Record<string, { type: string; description?: string }> | null;
    }>;
  }

  emailReleaseAttachment(args: {
    accountId: string;
    id: string;
    partId: string;
    /** Undo a release, re-arming the gate, instead of making one. */
    revoke?: boolean;
  }): Promise<{
    accountId: string;
    newState: string;
    released: boolean;
    affectedEmailIds: string[];
  }> {
    return this.call(
      "Email/releaseAttachment",
      args as unknown as Record<string, unknown>,
    ) as Promise<{
      accountId: string;
      newState: string;
      released: boolean;
      affectedEmailIds: string[];
    }>;
  }
  /** The text of an Office or OpenDocument attachment, extracted by the server
   * (ADR-058). The answer is DATA the server built, never the attachment's bytes:
   * either `available` with `text`, or a `refusal` with a reason code and a
   * plain-English sentence. A refusal is a normal result; a rejection (not yours,
   * not found) throws like any method error. */
  blobPreviewText(blobId: string): Promise<BlobPreviewText> {
    return this.call("Blob/previewText", {
      accountId: this.accountId,
      blobId,
    }) as Promise<BlobPreviewText>;
  }
  /** urn:mailroom:organize (#51). Update-only — threads are derived from message
   * membership, so the server refuses create/destroy. */
  threadSet(args: SetArgs): Promise<SetResult<Thread>> {
    return this.call("Thread/set", args as unknown as Record<string, unknown>);
  }
  /** urn:mailroom:triage (#154). One-click importance correction: a map of
   * message id → "important" | "notImportant". It records a feedback event the
   * trainer consumes, so the answer is not a patched property but a re-scored
   * model on the next pass. */
  triageCorrect(args: {
    accountId: string;
    corrections: Record<string, "important" | "notImportant">;
  }): Promise<{ corrected?: string[]; notCorrected?: Record<string, string> }> {
    return this.call("Triage/correct", args as unknown as Record<string, unknown>) as Promise<{
      corrected?: string[];
      notCorrected?: Record<string, string>;
    }>;
  }
  /** urn:mailroom:triage (#842). The explicit open signal: these messages were
   * shown in the reading pane for the open dwell (ui/useOpenDwell.ts). The
   * server records an `open` engagement event once per message. Session-only:
   * an API key has no reading pane. */
  triageOpen(args: { accountId: string; emailIds: string[] }): Promise<{
    opened?: string[];
    notOpened?: Record<string, string>;
  }> {
    return this.call("Triage/open", args as unknown as Record<string, unknown>) as Promise<{
      opened?: string[];
      notOpened?: Record<string, string>;
    }>;
  }
  accountGet(args: GetArgs): Promise<GetResult<Account>> {
    return this.call("Account/get", args as unknown as Record<string, unknown>);
  }
  accountSet(args: SetArgs): Promise<SetResult<Account>> {
    return this.call("Account/set", args as unknown as Record<string, unknown>);
  }
  /**
   * The sign-in providers this server can connect mail accounts through (#52):
   * `oauthProviders` of the urn:mailroom:accounts capability. Empty when none
   * is configured — or the server predates them — and then no Connect button
   * is offered at all.
   */
  oauthProviders(): string[] {
    const cap = this.session?.capabilities?.[CAP_ACCOUNTS] as { oauthProviders?: unknown } | undefined;
    const list = cap?.oauthProviders;
    return Array.isArray(list) ? list.filter((p): p is string => typeof p === "string") : [];
  }
  /** `Account/oauthStart` (#52): records a pending sign-in and returns the
   * provider's authorization URL. `id` names an existing account to reconnect;
   * `contacts` asks for its Google contacts as well (see hasGoogleContacts). */
  accountOAuthStart(provider: string, id?: Id, contacts = false): Promise<{ authorizationUrl: string; expiresAt: string }> {
    const args: Record<string, unknown> = { accountId: this.accountId, provider };
    if (id) args["id"] = id;
    if (contacts) args["contacts"] = true;
    return this.call("Account/oauthStart", args);
  }
  /** `Account/syncNow` (#251): ask the server to check the provider now, for
   * every mail account or the one named. Each account takes at most one such
   * check a minute; a request inside that gap comes back in `notBefore`. */
  accountSyncNow(mailAccountId?: Id): Promise<SyncNowResponse> {
    const args: Record<string, unknown> = { accountId: this.accountId };
    if (mailAccountId) args["mailAccountId"] = mailAccountId;
    return this.call("Account/syncNow", args);
  }
  /** `Account/retryStuckChanges` (#216): re-check and re-queue stuck changes of
   * one mail account. `ids` names changes; "all" names every one. A refusal is a
   * normal result carrying its reason, not a thrown error. */
  accountRetryStuckChanges(mailAccountId: Id, ids: Id[] | "all"): Promise<StuckChangesResponse> {
    return this.call("Account/retryStuckChanges", {
      accountId: this.accountId,
      mailAccountId,
      ...(ids === "all" ? { all: true } : { ids }),
    });
  }
  /** `Account/dismissStuckChanges` (#216): give up on stuck changes for good. */
  accountDismissStuckChanges(mailAccountId: Id, ids: Id[] | "all"): Promise<StuckChangesResponse> {
    return this.call("Account/dismissStuckChanges", {
      accountId: this.accountId,
      mailAccountId,
      ...(ids === "all" ? { all: true } : { ids }),
    });
  }
  /** `Account/retryImportFailures` (#228): try set-aside messages again on the next sync. */
  accountRetryImportFailures(mailAccountId: Id, ids: string[] | "all"): Promise<ImportFailuresResponse> {
    return this.call("Account/retryImportFailures", {
      accountId: this.accountId,
      mailAccountId,
      ...(ids === "all" ? { all: true } : { ids }),
    });
  }
  /** `Account/dismissImportFailures` (#228): stop asking for those messages. */
  accountDismissImportFailures(mailAccountId: Id, ids: string[] | "all"): Promise<ImportFailuresResponse> {
    return this.call("Account/dismissImportFailures", {
      accountId: this.accountId,
      mailAccountId,
      ...(ids === "all" ? { all: true } : { ids }),
    });
  }
  /** `Account/oauthDisconnect` (#52): ends the grant and keeps the mail.
   * `revocation` other than "revoked" means the provider may still list the
   * access, and the user should remove it there. */
  accountOAuthDisconnect(id: Id): Promise<{ id: Id; provider: string; revocation: string }> {
    return this.call("Account/oauthDisconnect", { accountId: this.accountId, id });
  }
  /**
   * urn:mailroom:desk (#442): the desk's areas.
   *
   * ⚠ `tabs` AND `labelIds` ARE REPLACE-ALL when either appears in an update
   * patch (internal/api/area.go), so an editor that means to add one feed must
   * send the whole array — see ui/settings/areaFeeds.ts, which is the only place
   * that builds them. `id` and `labelId` are immutable: an area's own label IS its
   * identity, and a destroy LEAVES that label on every message that carries it.
   */
  areaSet(args: SetArgs): Promise<SetResult<Area>> {
    return this.call("Area/set", args as unknown as Record<string, unknown>);
  }
  areaGet(args: GetArgs): Promise<GetResult<Area>> {
    return this.call("Area/get", args as unknown as Record<string, unknown>);
  }
  /** urn:mailroom:desk: should a rule be offered for this sender -> area? Read-only. */
  areaRuleSuggestion(args: {
    accountId: string;
    areaId: string;
    address: string;
  }): Promise<AreaRuleSuggestion> {
    return this.call("Area/ruleSuggestion", args as unknown as Record<string, unknown>) as Promise<AreaRuleSuggestion>;
  }
  /** urn:mailroom:desk: how many earlier messages adding this member would move into the bundle. Read-only. */
  areaPreviewMemberMove(args: {
    accountId: string;
    areaId: string;
    member: AreaMember;
  }): Promise<AreaMemberMovePreview> {
    return this.call("Area/previewMemberMove", args as unknown as Record<string, unknown>) as Promise<AreaMemberMovePreview>;
  }
  /** urn:mailroom:desk: moves the member's earlier mail into the bundle; `expectMove` is the count the user was shown. */
  areaMoveMemberMail(args: {
    accountId: string;
    areaId: string;
    member: AreaMember;
    expectMove: number;
  }): Promise<AreaMemberMoveResult> {
    return this.call("Area/moveMemberMail", args as unknown as Record<string, unknown>) as Promise<AreaMemberMoveResult>;
  }
  /** urn:mailroom:desk: brings a scheduled bundle's waiting mail in before its time. */
  areaDeliverNow(args: { accountId: string; areaId: string }): Promise<AreaDeliverResult> {
    return this.call("Area/deliverNow", args as unknown as Record<string, unknown>) as Promise<AreaDeliverResult>;
  }
  /** urn:mailroom:desk: learned placement's 30-day status and unlearned senders. Read-only. */
  learnedPlacementGetStatus(args: { accountId: string }): Promise<LearningStatus> {
    return this.call("LearnedPlacement/getStatus", args as unknown as Record<string, unknown>) as Promise<LearningStatus>;
  }
  /** urn:mailroom:desk: how far search inside attachments has got. Read-only, counts only. */
  attachmentSearchGetStatus(args: { accountId: string }): Promise<AttachmentSearchStatus> {
    return this.call("AttachmentSearch/getStatus", args as unknown as Record<string, unknown>) as Promise<AttachmentSearchStatus>;
  }
  /** urn:mailroom:desk: what learned sorting knows about each sender (1 to 50 addresses). Read-only. */
  learnedSenderGet(args: { accountId: string; senders: string[]; messageId?: string }): Promise<{ list: LearnedSender[]; notFound: string[] }> {
    return this.call("LearnedSender/get", args as unknown as Record<string, unknown>);
  }
  /** urn:mailroom:desk: stop counting filings made before now for this address or domain. */
  learnedSenderForget(args: {
    accountId: string;
    sender: string;
    scope: "address" | "domain";
  }): Promise<{ forgotten: LearnedSender }> {
    return this.call("LearnedSender/forget", args as unknown as Record<string, unknown>);
  }
  /** urn:mailroom:desk: let learned sorting act on this exact address without a trusted DMARC pass. */
  learnedSenderTrust(args: {
    accountId: string;
    sender: string;
    trusted: boolean;
  }): Promise<{ updated: LearnedSender }> {
    return this.call("LearnedSender/trust", args as unknown as Record<string, unknown>);
  }
  /** urn:mailroom:desk: learned sorting's 30-day numbers, per area and per held-back reason. Read-only. */
  learnedSortingStatus(args: { accountId: string }): Promise<LearnedSortingStatus> {
    return this.call("LearnedSorting/status", args as unknown as Record<string, unknown>);
  }
  /** urn:mailroom:desk: "Not now" for a rule offer; remembered for 30 days. */
  areaDismissRuleSuggestion(args: { accountId: string; areaId: string; address: string }): Promise<unknown> {
    return this.call("Area/dismissRuleSuggestion", args as unknown as Record<string, unknown>);
  }

  // -- day-one setup (urn:mailroom:desk, #446) --------------------------------
  //
  // THE ORDER OF THESE FIVE IS THE FEATURE. census → preview → apply, with the
  // first two writing nothing, is "build the report before the fix" (CLAUDE.md)
  // expressed as an API: the wizard shows the folders and their counts, then the
  // exact per-folder consequence of the plan, and only then offers the write.
  //
  // `accountId` is the LOGIN on every one of them, as everywhere else in this
  // client. The MAIL account is `mailAccountId`, and only the census takes one.

  /** Every folder day-one can act on, with the numbers a decision needs. Writes
   * nothing — not even the default areas, which is why it does not go through
   * Area/getSummary (internal/store/setup_census.go says more).
   *
   * `windowDays` is cheap to vary: step 2's window radios re-ask rather than
   * re-deriving `inWindow` client-side, because the server's counts are the
   * truth and a client-side split of a count it did not compute is a guess. */
  setupCensus(args: {
    accountId: string;
    /** Narrow to ONE mail account — the same shape Area/getSummary takes. */
    mailAccountId?: string;
    windowDays?: number;
  }): Promise<SetupCensusResult> {
    return this.call(
      "Setup/census",
      args as unknown as Record<string, unknown>,
    ) as Promise<SetupCensusResult>;
  }

  /** What applying this plan WOULD write, per folder and in total. Writes
   * nothing. */
  setupPreview(args: { accountId: string; plan: SetupPlan }): Promise<SetupPreviewResult> {
    return this.call(
      "Setup/preview",
      args as unknown as Record<string, unknown>,
    ) as Promise<SetupPreviewResult>;
  }

  /** THE ONE DOOR THAT WRITES: creates the run, mints the labels and areas the
   * plan needs, and enqueues the chunked import job.
   *
   * Throws `JmapMethodError` with type `setupRunBusy` while a run is queued,
   * running or undoing — a well-formed request that would be valid later, which
   * is why it is not `invalidArguments`. The caller shows the run that is already
   * going. */
  setupApply(args: { accountId: string; plan: SetupPlan }): Promise<SetupApplyResult> {
    return this.call(
      "Setup/apply",
      args as unknown as Record<string, unknown>,
    ) as Promise<SetupApplyResult>;
  }

  /** The runs and their progress. `ids: null` (or omitted) is every run, newest
   * decided by the server's own order. */
  setupGet(args: { accountId: string; ids?: string[] | null }): Promise<SetupGetResult> {
    return this.call(
      "Setup/get",
      args as unknown as Record<string, unknown>,
    ) as Promise<SetupGetResult>;
  }

  /** Reverse a whole run from its per-message journal: only what the run itself
   * did, so a label the user has re-applied by hand survives.
   *
   * Refused with `setupRunBusy` until the run has FINISHED — the server making
   * "Undo is disabled until it is done" a rule rather than a convention. */
  setupUndo(args: { accountId: string; runId: string }): Promise<{
    accountId: string;
    runId: string;
  }> {
    return this.call("Setup/undo", args as unknown as Record<string, unknown>) as Promise<{
      accountId: string;
      runId: string;
    }>;
  }
  identityGet(args: GetArgs): Promise<GetResult<Identity>> {
    return this.call("Identity/get", args as unknown as Record<string, unknown>);
  }
  submissionGet(args: GetArgs): Promise<GetResult<EmailSubmission>> {
    return this.call(
      "EmailSubmission/get",
      args as unknown as Record<string, unknown>,
    );
  }
  submissionSet(args: SetArgs): Promise<SetResult<EmailSubmission>> {
    return this.call(
      "EmailSubmission/set",
      args as unknown as Record<string, unknown>,
    );
  }
  /** The user-visible send-quota meter (Mailroom extension, urn:mailroom:compose):
   * "N of M sends today, resets at midnight UTC" per mail account. Read-only —
   * enforcement lives server-side in the send path (internal/store ReserveOutbound);
   * this only surfaces the same ledger. RLS scopes it to the caller's own accounts. */
  sendQuotaGet(accountId: string): Promise<SendQuotaResult> {
    return this.call("EmailSubmission/getSendQuota", { accountId });
  }
  /** The account-health panel read (Mailroom extension, urn:mailroom:accounts):
   * per mail account, its sync status (with lag), recent delivery failures,
   * dead-lettered writeback intents, and today's send quota. Read-only and
   * computed on demand — account health is operational telemetry, not a synced
   * object. RLS scopes it to the caller's own accounts. Passing no ids returns
   * every account. */
  accountHealthGet(accountId: string): Promise<AccountHealthResult> {
    return this.call("Account/getHealth", { accountId });
  }
  /** Recipient autocomplete over the auto-derived contacts (urn:mailroom:contacts).
   * One batched round trip (RFC 8620 §3.7): Contact/query matches the typed text
   * (address or display name, most-corresponded-with first), and a back-referenced
   * Contact/get materializes the objects. The query's id order is authoritative —
   * Contact/get's list order is unspecified — so we re-sort the objects by it. A
   * server that does not advertise the capability, or any method error, yields an
   * empty list: autocomplete is a convenience, never a blocker on typing. */
  async contactAutocomplete(text: string, limit = 8): Promise<Contact[]> {
    const accountId = this.accountId;
    const results = await this.request([
      {
        name: "Contact/query",
        args: { accountId, filter: { text }, limit },
        id: "q",
      },
      {
        name: "Contact/get",
        args: {
          accountId,
          "#ids": { resultOf: "q", name: "Contact/query", path: "/ids" },
        },
        id: "g",
      },
    ]);
    const query = results.find((r) => r.id === "q");
    const get = results.find((r) => r.id === "g");
    if (!get || get.error || !get.value) return [];
    const ids = (query?.value as unknown as QueryResult | undefined)?.ids ?? [];
    const list = (get.value as unknown as GetResult<Contact>).list ?? [];
    const byId = new Map(list.map((c) => [c.id, c]));
    return ids
      .map((id) => byId.get(id))
      .filter((c): c is Contact => Boolean(c));
  }

  // -- OpenPGP keys (urn:mailroom:pgp, #374) ---------------------------------
  //
  // BOTH OF THESE FAIL SOFT, AND THAT IS THEIR POINT. The Keys row states three
  // facts about a feature this server may not have at all, and the row has to be
  // able to say "keys are not available on this server" rather than a guess — so
  // every failure here funnels into ONE value, `null`, which the row renders as
  // that sentence. A thrown error would take the whole settings page down over a
  // capability that was never promised.
  //
  // ⚠ NULL IS NOT ZERO AND NOT EMPTY, in both directions:
  //   * `userKeysGet()` → null means "could not ask"; `[]` means "asked, and you
  //     have no key" — which the row prints as "no key".
  //   * `contactKeyCount()` → null means "could not ask"; `0` means "asked, and
  //     nobody you correspond with has published one".
  // Collapsing either pair is the #176 mistake: a zero row is a finding, an
  // unaskable question is not a zero.

  /** True when the SESSION advertises a capability. The only safe pre-flight for
   * an optional URN: naming an unadvertised one in `using` is a request-level
   * 400 that refuses the entire batch (see CAP_PGP in types.ts). */
  hasCapability(urn: string): boolean {
    const caps = this.session?.capabilities;
    return caps !== undefined && caps !== null && Object.hasOwn(caps, urn);
  }

  /** Whether this server searches by meaning (`about:`, ADR-067). */
  findsByMeaning(): boolean {
    if (!this.hasCapability(CAP_SEARCH)) return false;
    const cap = this.session?.capabilities[CAP_SEARCH] as { operators?: unknown } | null | undefined;
    return Array.isArray(cap?.operators) && cap.operators.includes(ABOUT);
  }

  /** Whether this server searches by contact group (`from:group:NAME`, ADR-079). */
  searchesGroups(): boolean {
    if (!this.hasCapability(CAP_SEARCH)) return false;
    return (this.session?.capabilities[CAP_SEARCH] as { groupSearch?: unknown } | null | undefined)?.groupSearch === true;
  }

  /** How many saved searches the Inbox can show (ADR-069), or 0 on a server that
   * cannot show any. */
  maxInInbox(): number {
    if (!this.hasCapability(CAP_SAVED_SEARCHES)) return 0;
    const cap = this.session?.capabilities[CAP_SAVED_SEARCHES] as { maxInInbox?: unknown } | null | undefined;
    return typeof cap?.maxInInbox === "number" ? cap.maxInInbox : 0;
  }

  /**
   * Whether THIS SERVER can sign outbound mail AT ALL (#492), read from the
   * `signing` property of the session's `urn:mailroom:pgp` capability object
   * (internal/api/session.go `pgpCapability`).
   *
   * `null` when the capability is ABSENT altogether — an older server that
   * predates #492 — which is a different fact from "present and false"
   * (#176: a server that cannot be asked has not said no). The compose send
   * line's `willSign` combines this INSTANCE-wide fact with the per-identity
   * `Identity.signingKeyId`; neither one alone is enough for a "Will sign"
   * claim.
   */
  pgpSigning(): boolean | null {
    if (!this.hasCapability(CAP_PGP)) return null;
    const cap = this.session?.capabilities[CAP_PGP] as PgpCapability | undefined;
    return typeof cap?.signing === "boolean" ? cap.signing : null;
  }

  /**
   * Whether THIS SERVER can encrypt outbound mail at all (#47, ADR-038): the
   * `encrypt` property of the `urn:mailroom:pgp` capability. `null` when the
   * capability or the property is absent (an older server), which is "cannot
   * ask", not "no" (#176).
   */
  pgpEncrypt(): boolean | null {
    if (!this.hasCapability(CAP_PGP)) return null;
    const cap = this.session?.capabilities[CAP_PGP] as PgpCapability | undefined;
    return typeof cap?.encrypt === "boolean" ? cap.encrypt : null;
  }

  /**
   * Whether this server can generate, import, extend, revoke and back up keys
   * (#796): the `keyManagement` property of `urn:mailroom:pgp`. `null` when the
   * capability or the property is absent (a server before #796), which is
   * "cannot ask", not "no" (#176).
   */
  pgpKeyManagement(): boolean | null {
    if (!this.hasCapability(CAP_PGP)) return null;
    const cap = this.session?.capabilities[CAP_PGP] as PgpCapability | undefined;
    return typeof cap?.keyManagement === "boolean" ? cap.keyManagement : null;
  }

  /**
   * The server's expiry-warning threshold in days (#795), `null` when it does
   * not say. Read from the session, never assumed: the server's `expiringSoon`
   * flags use this one number, and a client that hard-coded its own would
   * disagree with them the day the server's changed.
   */
  pgpKeyExpiryWarningDays(): number | null {
    if (!this.hasCapability(CAP_PGP)) return null;
    const cap = this.session?.capabilities[CAP_PGP] as PgpCapability | undefined;
    const d = cap?.keyExpiryWarningDays;
    return typeof d === "number" && Number.isFinite(d) && d >= 0 ? d : null;
  }

  /**
   * `RecipientKey/lookup`: which of these addresses can be encrypted to. May make
   * the server fetch a key over WKD (bounded), so callers debounce it. `null`
   * when it cannot be asked (no capability, or the call failed) — never an empty
   * list standing in for "nobody has a key".
   */
  async recipientKeyLookup(addresses: string[]): Promise<RecipientKeyInfo[] | null> {
    if (!this.hasCapability(CAP_PGP) || addresses.length === 0) return null;
    try {
      const [r] = await this.request(
        [
          {
            name: "RecipientKey/lookup",
            args: { accountId: this.accountId, addresses },
            id: "rk",
          },
        ],
        [...MAILROOM_USING, CAP_PGP],
      );
      if (!r || r.error || !r.value) return null;
      const list = (r.value as unknown as { list?: RecipientKeyInfo[] }).list;
      return Array.isArray(list) ? list : null;
    } catch {
      return null;
    }
  }

  /**
   * `ContactKey/decide` (#47, ADR-039): the user's answer to "this sender's key is
   * not the one I had". `trust` makes the key the pin and an eligible imported
   * key (and lets encryption to that address proceed); `keep` records it as
   * refused. Throws the method error, so a caller can say what went wrong.
   */
  contactKeyDecide(
    address: string,
    fingerprint: string,
    decision: "trust" | "keep",
  ): Promise<ContactKeyDecision> {
    // Like the key helpers: naming an unadvertised URN is a request-level 400, and
    // a server without the keys API has no decision to take.
    if (!this.hasCapability(CAP_PGP)) {
      return Promise.reject(new JmapTransportError("this server does not support key decisions"));
    }
    return this.call(
      "ContactKey/decide",
      { accountId: this.accountId, address, fingerprint, decision },
      [...MAILROOM_USING, CAP_PGP],
    );
  }

  /**
   * `ContactKey/import` (#47, ADR-038): the user hands over a correspondent's
   * public key (armored text, or the base64 of a binary key). `dryRun` runs every
   * check and returns the fingerprint and user ID without storing anything, so
   * the dialog can show the key BEFORE the user confirms. Throws the method
   * error (its `type` says which rule refused the key).
   */
  contactKeyImport(
    address: string,
    publicKey: string,
    opts: { dryRun?: boolean } = {},
  ): Promise<ContactKeyImportResult> {
    if (!this.hasCapability(CAP_PGP)) {
      return Promise.reject(new JmapTransportError("this server does not support key import"));
    }
    return this.call(
      "ContactKey/import",
      {
        accountId: this.accountId,
        address,
        publicKey,
        ...(opts.dryRun ? { dryRun: true } : {}),
      },
      [...MAILROOM_USING, CAP_PGP],
    );
  }

  // -- Out of office (#50) ---------------------------------------------------

  /** Every account's out-of-office object, or null when this server has no
   * out-of-office API or the call failed ("not available", never "off"). */
  async outOfOfficeGet(): Promise<OutOfOffice[] | null> {
    if (!this.hasCapability(CAP_OUT_OF_OFFICE)) return null;
    try {
      const [r] = await this.request(
        [{ name: "OutOfOffice/get", args: { accountId: this.accountId, ids: null }, id: "o" }],
        [...MAILROOM_USING, CAP_OUT_OF_OFFICE],
      );
      if (!r || r.error || !r.value) return null;
      return ((r.value as unknown as GetResult<OutOfOffice>).list ?? []) as OutOfOffice[];
    } catch {
      return null;
    }
  }

  /** Ask the provider what it holds for this account now (drift), or null. */
  async outOfOfficeCheck(id: Id): Promise<OutOfOffice | null> {
    if (!this.hasCapability(CAP_OUT_OF_OFFICE)) return null;
    try {
      const [r] = await this.request(
        [{ name: "OutOfOffice/check", args: { accountId: this.accountId, ids: [id] }, id: "c" }],
        [...MAILROOM_USING, CAP_OUT_OF_OFFICE],
      );
      if (!r || r.error || !r.value) return null;
      return (((r.value as unknown as GetResult<OutOfOffice>).list ?? [])[0] as OutOfOffice | undefined) ?? null;
    } catch {
      return null;
    }
  }

  /** Save one account's form. The server works on the provider FIRST and saves
   * only what it accepted, so a refusal comes back as `{ ok: false, error }`
   * with the server's own sentence (for example, naming an active script). */
  async outOfOfficeSet(
    id: Id,
    update: OutOfOfficeUpdate,
  ): Promise<{ ok: true; value: OutOfOffice } | { ok: false; error: string }> {
    if (!this.hasCapability(CAP_OUT_OF_OFFICE)) return { ok: false, error: "" };
    const [r] = await this.request(
      [{ name: "OutOfOffice/set", args: { accountId: this.accountId, update: { [id]: update } }, id: "s" }],
      [...MAILROOM_USING, CAP_OUT_OF_OFFICE],
    );
    if (!r || r.error || !r.value) return { ok: false, error: "" };
    const v = r.value as unknown as {
      updated?: Record<Id, OutOfOffice | null> | null;
      notUpdated?: Record<Id, { description?: string }> | null;
    };
    const updated = v.updated?.[id];
    if (updated) return { ok: true, value: updated };
    return { ok: false, error: v.notUpdated?.[id]?.description ?? "" };
  }

  // -- Server filters (#29, ADR-057) -----------------------------------------
  //
  // Same shape as the out-of-office helpers: the capability is named in
  // `using` only when the session advertises it, and nothing here throws.

  /** The capability's vocabularies and bounds, or null when not advertised. */
  serverFiltersCapability(): ServerFiltersCapability | null {
    if (!this.hasCapability(CAP_SERVER_FILTERS)) return null;
    return (this.session?.capabilities[CAP_SERVER_FILTERS] as ServerFiltersCapability | undefined) ?? {};
  }

  /** Every account's filters, or null when this server has none or the call failed. */
  async serverFiltersGet(): Promise<ServerFilters[] | null> {
    if (!this.hasCapability(CAP_SERVER_FILTERS)) return null;
    try {
      const [r] = await this.request(
        [{ name: "ServerFilters/get", args: { accountId: this.accountId, ids: null }, id: "f" }],
        [...MAILROOM_USING, CAP_SERVER_FILTERS],
      );
      if (!r || r.error || !r.value) return null;
      return ((r.value as unknown as GetResult<ServerFilters>).list ?? []) as ServerFilters[];
    } catch {
      return null;
    }
  }

  /** Ask the provider what it holds for this account now (drift), or null. */
  async serverFiltersCheck(id: Id): Promise<ServerFilters | null> {
    if (!this.hasCapability(CAP_SERVER_FILTERS)) return null;
    try {
      const [r] = await this.request(
        [{ name: "ServerFilters/check", args: { accountId: this.accountId, ids: [id] }, id: "k" }],
        [...MAILROOM_USING, CAP_SERVER_FILTERS],
      );
      if (!r || r.error || !r.value) return null;
      return (((r.value as unknown as GetResult<ServerFilters>).list ?? [])[0] as ServerFilters | undefined) ?? null;
    } catch {
      return null;
    }
  }

  /** Save one account's WHOLE ordered list. A refusal comes back as
   * `{ ok: false, error }` with the server's own sentence; nothing was saved. */
  async serverFiltersSet(
    id: Id,
    filters: ServerFilter[],
  ): Promise<{ ok: true; value: ServerFilters } | { ok: false; error: string }> {
    if (!this.hasCapability(CAP_SERVER_FILTERS)) return { ok: false, error: "" };
    try {
      const [r] = await this.request(
        [{ name: "ServerFilters/set", args: { accountId: this.accountId, update: { [id]: { filters } } }, id: "t" }],
        [...MAILROOM_USING, CAP_SERVER_FILTERS],
      );
      if (!r || r.error || !r.value) return { ok: false, error: r?.error?.description ?? "" };
      const v = r.value as unknown as {
        updated?: Record<Id, ServerFilters | null> | null;
        notUpdated?: Record<Id, { description?: string }> | null;
      };
      const updated = v.updated?.[id];
      if (updated) return { ok: true, value: updated };
      return { ok: false, error: v.notUpdated?.[id]?.description ?? "" };
    } catch {
      return { ok: false, error: "" };
    }
  }

  // -- Signed-in devices (#937, ADR-048 §6) ------------------------------------
  //
  // Sessions are not JMAP-synced objects: the list is read when the row opens
  // and again after every sign-out. SESSION ONLY on the server (a key is
  // refused). Both helpers add CAP_DEVICES to their own `using`, only when the
  // session advertises it, and never throw.

  /** True when the session advertises `urn:mailroom:devices`; null otherwise. */
  devicesCapability(): Record<string, unknown> | null {
    if (!this.hasCapability(CAP_DEVICES)) return null;
    return (this.session?.capabilities[CAP_DEVICES] as Record<string, unknown> | undefined) ?? {};
  }

  /** The live sessions, or null when they cannot be asked. An empty list is a
   * real answer (a server with no sessions: dev-auth). Never throws. */
  async signedInDevices(): Promise<SignedInDevice[] | null> {
    if (!this.hasCapability(CAP_DEVICES)) return null;
    try {
      const [r] = await this.request(
        [{ name: "SignedInDevice/get", args: { accountId: this.accountId, ids: null }, id: "d" }],
        [...MAILROOM_USING, CAP_DEVICES],
      );
      if (!r || r.error || !r.value) return null;
      return ((r.value as unknown as GetResult<SignedInDevice>).list ?? []) as SignedInDevice[];
    } catch {
      return null;
    }
  }

  /** Signs out the given sessions, or every session but this one (`"others"`
   * sends `["*others*"]`). null when the call could not be made or failed as a
   * whole. Never throws. */
  async signOutDevices(ids: string[] | "others"): Promise<{ destroyed: string[]; notDestroyed: string[] } | null> {
    if (!this.hasCapability(CAP_DEVICES)) return null;
    try {
      const [r] = await this.request(
        [
          {
            name: "SignedInDevice/set",
            args: { accountId: this.accountId, destroy: ids === "others" ? ["*others*"] : ids },
            id: "d",
          },
        ],
        [...MAILROOM_USING, CAP_DEVICES],
      );
      if (!r || r.error || !r.value) return null;
      const v = r.value as unknown as { destroyed?: string[] | null; notDestroyed?: Record<string, unknown> | null };
      return { destroyed: v.destroyed ?? [], notDestroyed: Object.keys(v.notDestroyed ?? {}) };
    } catch {
      return null;
    }
  }

  // -- Address books on other servers (#339, ADR-066) --------------------------
  //
  // SESSION ONLY on the server. None of these throws; a password goes into the
  // call and nowhere else.

  /** True when the server can connect to address books (contacts revision 2). */
  hasAddressBooks(): boolean {
    const cap = this.session?.capabilities[CAP_CONTACTS] as { revision?: number } | undefined;
    return (cap?.revision ?? 0) >= 2;
  }

  /** Every connected server and its address books, or null when they cannot be read. */
  async addressBooks(): Promise<{ accounts: AddressBookAccount[]; books: AddressBook[] } | null> {
    if (!this.hasAddressBooks()) return null;
    try {
      const args = { accountId: this.accountId, ids: null };
      const [a, b] = await this.request(
        [
          { name: "AddressBookAccount/get", args, id: "a" },
          { name: "AddressBook/get", args, id: "b" },
        ],
        MAILROOM_USING,
      );
      if (!a?.value || a.error || !b?.value || b.error) return null;
      return {
        accounts: (a.value as unknown as GetResult<AddressBookAccount>).list ?? [],
        books: (b.value as unknown as GetResult<AddressBook>).list ?? [],
      };
    } catch {
      return null;
    }
  }

  /** One change through a /set method: null when it was made, else why not. */
  private async addressBookChange(
    method: "AddressBookAccount/set" | "AddressBook/set",
    kind: "create" | "update" | "destroy",
    id: string,
    value?: object,
    more: object = {},
  ): Promise<SetError | null> {
    const failed: SetError = { type: "serverFail" };
    try {
      const res = await this.call<SetResult<unknown>>(method, {
        accountId: this.accountId,
        [kind]: kind === "destroy" ? [id] : { [id]: value },
        ...more,
      });
      const no = { create: res.notCreated, update: res.notUpdated, destroy: res.notDestroyed }[kind];
      const done = { create: res.created, update: res.updated, destroy: res.destroyed }[kind];
      if (no?.[id]) return no[id];
      return (Array.isArray(done) ? done.includes(id) : done !== null && done !== undefined && id in done) ? null : failed;
    } catch {
      return failed;
    }
  }

  /** Signs in to a server and stores it with its address books. */
  connectAddressBooks(signIn: AddressBookSignIn): Promise<SetError | null> {
    return this.addressBookChange("AddressBookAccount/set", "create", "n", signIn);
  }

  /** True when an address book can sign in with a connected Google mail account
   * (contacts revision 3, and switched on by the operator). */
  hasGoogleContacts(): boolean {
    const cap = this.session?.capabilities[CAP_CONTACTS] as { googleContacts?: unknown } | undefined;
    return cap?.googleContacts === true;
  }

  /** Adds the contacts of a connected Google mail account, or signs the ones that
   * are already here in again. The reasons `permission` and `password` mean that the
   * person has to allow it at Google first: accountOAuthStart with `contacts`. */
  async connectGoogleContacts(mailAccountId: Id): Promise<SetError | null> {
    const no = await this.addressBookChange("AddressBookAccount/set", "create", "n", { mailAccountId });
    return no?.type === "alreadyExists" && no.existingId
      ? this.addressBookChange("AddressBookAccount/set", "update", no.existingId, { mailAccountId })
      : no;
  }

  /** Signs in again, with a new password or one more agreed host. */
  updateAddressBookAccount(id: Id, patch: { name?: string; password?: string; allowedHosts?: string[] }): Promise<SetError | null> {
    return this.addressBookChange("AddressBookAccount/set", "update", id, patch);
  }

  /** Removes a server from Mailroom, and what was imported if asked. Nothing
   * changes on the server itself. */
  disconnectAddressBooks(id: Id, removeImported = false): Promise<SetError | null> {
    return this.addressBookChange("AddressBookAccount/set", "destroy", id, undefined, removeImported ? { removeImported } : {});
  }

  setAddressBookSync(id: Id, syncEnabled: boolean): Promise<SetError | null> {
    return this.addressBookChange("AddressBook/set", "update", id, { syncEnabled });
  }

  /** The answer for a paused address book: the number shown, or 0 to look again. */
  removeMissingCards(id: Id, removeMissing: number): Promise<SetError | null> {
    return this.addressBookChange("AddressBook/set", "update", id, { removeMissing });
  }

  /** What importing would do. The first call starts it; null when unreachable. */
  async previewAddressBook(id: Id, refresh = false): Promise<AddressBookPreview | null> {
    try {
      return await this.call<AddressBookPreview>("AddressBook/preview", { accountId: this.accountId, addressBookId: id, refresh });
    } catch {
      return null;
    }
  }

  /** What a file of contacts would do, or with `import` does. `start` begins, and
   * without it the call asks how it went. Null when unreachable. */
  async contactFile(what: "preview" | "import", blobId: Id, start: boolean, onePerson: Record<number, Id[]> = {}): Promise<ContactFileAnswer | null> {
    try {
      return await this.call<ContactFileAnswer>(`ContactFile/${what}`, {
        accountId: this.accountId,
        blobId,
        ...(start ? { refresh: true } : {}),
        ...(start && what === "import" ? { onePerson } : {}),
      });
    } catch {
      return null;
    }
  }

  /** What the filters of a Gmail export would become, or with `import` become. Null
   * when unreachable, or when the upload is gone. */
  async ruleFile(what: "preview" | "import", blobId: Id): Promise<RuleFileAnswer | null> {
    try {
      return await this.call<RuleFileAnswer>(`RuleFile/${what}`, { accountId: this.accountId, blobId });
    } catch {
      return null;
    }
  }

  /** The first cards that wait for the user, and how many do; null when that
   * can't be read. A contact deleted in between is left out. */
  async addressBookQuestions(id: Id, limit = 20): Promise<{ questions: AddressBookQuestion[]; total: number } | null> {
    const accountId = this.accountId;
    type Wire = Omit<AddressBookQuestion, "contacts"> & { contactIds: Id[] };
    try {
      const { list, total } = await this.call<{ list: Wire[]; total: number }>("AddressBook/questions", { accountId, addressBookId: id, limit });
      const ids = [...new Set(list.flatMap((q) => q.contactIds))];
      const contacts = ids.length === 0 ? [] : (await this.call<GetResult<Contact>>("Contact/get", { accountId, ids })).list;
      const byId = new Map(contacts.map((c) => [c.id, c]));
      return {
        questions: list.map(({ contactIds, ...q }) => ({ ...q, contacts: contactIds.map((c) => byId.get(c)).filter((c): c is Contact => Boolean(c)) })),
        total,
      };
    } catch {
      return null;
    }
  }

  /** Says whose a card is: one contact, several who are one person and are
   * merged, or none of them (a new contact). Null when done, else the error type. */
  async answerAddressBookQuestion(cardId: Id, contactIds: Id[]): Promise<string | null> {
    try {
      await this.call("AddressBook/answer", { accountId: this.accountId, cardId, contactIds });
      return null;
    } catch (e) {
      return e instanceof JmapMethodError ? e.type : "serverFail";
    }
  }

  /** The newest edits that did not reach an address book, of one contact or of
   * all, each with its contact, and how many there are; null when that can't be
   * read. */
  async lostEdits(contactId: Id | null, limit = 20): Promise<{ edits: (LostEdit & { contact: Contact | null })[]; total: number } | null> {
    if (!this.hasAddressBooks()) return null;
    const accountId = this.accountId;
    try {
      const { list, total } = await this.call<{ list: LostEdit[]; total: number }>("AddressBook/lostEdits", { accountId, ...(contactId === null ? {} : { contactId }), limit });
      const ids = [...new Set(list.map((e) => e.contactId).filter((id): id is Id => id !== null))];
      const contacts = contactId !== null || ids.length === 0 ? [] : (await this.call<GetResult<Contact>>("Contact/get", { accountId, ids })).list;
      return { edits: list.map((e) => ({ ...e, contact: contacts.find((c) => c.id === e.contactId) ?? null })), total };
    } catch {
      return null;
    }
  }

  /** The user's contact groups by name, or only those with these ids. Null when
   * they can't be read, or the server has none to give (contacts revision 2). */
  async contactGroups(ids: Id[] | null = null): Promise<ContactGroup[] | null> {
    if (!this.hasAddressBooks()) return null;
    try {
      return (await this.call<GetResult<ContactGroup>>("ContactGroup/get", { accountId: this.accountId, ids })).list;
    } catch {
      return null;
    }
  }

  /** Makes a group, in Mailroom only. The new group's id, or why not. */
  async createContactGroup(name: string, memberIds: Id[] = []): Promise<{ id: Id } | SetError> {
    const members = Object.fromEntries(memberIds.map((id) => [id, true]));
    try {
      const res = await this.call<SetResult<{ id: Id }>>("ContactGroup/set", { accountId: this.accountId, create: { g: { name, memberIds: members } } });
      const made = res.created?.["g"];
      return made ? { id: made.id } : (res.notCreated?.["g"] ?? { type: "serverFail" });
    } catch {
      return { type: "serverFail" };
    }
  }

  /** Renames a group, or puts people in it and takes them out. Null when done. */
  async updateContactGroup(id: Id, change: { name?: string; add?: Id[]; remove?: Id[] }): Promise<SetError | null> {
    const patch: Record<string, unknown> = change.name === undefined ? {} : { name: change.name };
    for (const c of change.add ?? []) patch[`memberIds/${c}`] = true;
    for (const c of change.remove ?? []) patch[`memberIds/${c}`] = null;
    return this.contactGroupSet({ update: { [id]: patch } }, id);
  }

  /** Deletes a group, in its address books too. The people in it stay. */
  deleteContactGroup(id: Id): Promise<SetError | null> {
    return this.contactGroupSet({ destroy: [id] }, id);
  }

  private async contactGroupSet(change: object, id: Id): Promise<SetError | null> {
    try {
      const res = await this.call<SetResult<unknown>>("ContactGroup/set", { accountId: this.accountId, ...change });
      if ((res.updated && id in res.updated) || res.destroyed?.includes(id)) return null;
      return res.notUpdated?.[id] ?? res.notDestroyed?.[id] ?? { type: "serverFail" };
    } catch {
      return { type: "serverFail" };
    }
  }

  /** Puts a group in an address book too. Null when done, else the error type. */
  async addGroupToAddressBook(addressBookId: Id, contactGroupId: Id): Promise<string | null> {
    try {
      await this.call("AddressBook/addGroup", { accountId: this.accountId, addressBookId, contactGroupId });
      return null;
    } catch (e) {
      return e instanceof JmapMethodError ? e.type : "serverFail";
    }
  }

  /** Who is in a group now, for addressing a message: read at the moment it is
   * chosen, since a list from earlier may name someone who has left. In no
   * particular order. Null when that can't be read, or the group is gone. */
  async contactGroupMembers(groupId: Id): Promise<Contact[] | null> {
    const group = (await this.contactGroups([groupId]))?.[0];
    if (!group) return null;
    const ids = Object.keys(group.memberIds);
    const out: Contact[] = [];
    // With their keys, which the chips show.
    const using = this.hasCapability(CAP_PGP) ? [...MAILROOM_USING, CAP_PGP] : MAILROOM_USING;
    try {
      for (let i = 0; i < ids.length; i += 200) {
        out.push(...(await this.call<GetResult<Contact>>("Contact/get", { accountId: this.accountId, ids: ids.slice(i, i + 200) }, using)).list);
      }
    } catch {
      return null; // some of them would look like all of them
    }
    return out;
  }

  /** Queues a card for the contact, with these of its addresses. Null when done,
   * else the error type. */
  async addToAddressBook(addressBookId: Id, contactId: Id, addresses: string[]): Promise<string | null> {
    try {
      await this.call("AddressBook/addContact", { accountId: this.accountId, addressBookId, contactId, addresses });
      return null;
    } catch (e) {
      return e instanceof JmapMethodError ? e.type : "serverFail";
    }
  }

  /** Queues the deletion of a card on its server. The contact stays. Null when
   * done, else the error type. */
  async deleteCard(cardId: Id): Promise<string | null> {
    try {
      await this.call("AddressBook/deleteCard", { accountId: this.accountId, cardId });
      return null;
    } catch (e) {
      return e instanceof JmapMethodError ? e.type : "serverFail";
    }
  }

  /** The cards of a contact that lack an email address of its, and can be given
   * it. Empty when that can't be read. */
  async missingAddresses(contactId: Id): Promise<{ cardId: Id; addressBookId: Id; addresses: string[] }[]> {
    if (!this.hasAddressBooks()) return [];
    try {
      return (await this.call<{ list: { cardId: Id; addressBookId: Id; addresses: string[] }[] }>("AddressBook/missingAddresses", { accountId: this.accountId, contactId })).list;
    } catch {
      return [];
    }
  }

  /** Queues addresses of a contact for its card. Null when done, else the error
   * type. */
  async addCardAddresses(cardId: Id, addresses: string[]): Promise<string | null> {
    try {
      await this.call("AddressBook/addAddresses", { accountId: this.accountId, cardId, addresses });
      return null;
    } catch (e) {
      return e instanceof JmapMethodError ? e.type : "serverFail";
    }
  }

  /** Takes a card from a contact it does not belong to. Returns the new contact
   * made for it, else the error type. */
  async detachCard(cardId: Id): Promise<{ contactId: Id } | { error: string }> {
    try {
      const { contactId } = await this.call<{ contactId: Id }>("AddressBook/detachCard", { accountId: this.accountId, cardId });
      return { contactId };
    } catch (e) {
      return { error: e instanceof JmapMethodError ? e.type : "serverFail" };
    }
  }

  /** The cards deleted last from any address book, and how many are kept; null
   * when that can't be read. */
  async deletedCards(limit = 20): Promise<{ cards: DeletedCard[]; total: number } | null> {
    if (!this.hasAddressBooks()) return null;
    try {
      const { list, total } = await this.call<{ list: DeletedCard[]; total: number }>("AddressBook/deletedCards", { accountId: this.accountId, limit });
      return { cards: list, total };
    } catch {
      return null;
    }
  }

  /** Queues a deleted card to be written to its server again. Null when done,
   * else the error type. */
  async putBackCard(cardId: Id): Promise<string | null> {
    try {
      await this.call("AddressBook/putBackCard", { accountId: this.accountId, cardId });
      return null;
    } catch (e) {
      return e instanceof JmapMethodError ? e.type : "serverFail";
    }
  }

  /** Makes a lost edit again. Null when done, else the error type. */
  applyLostEdit(id: Id): Promise<string | null> {
    return this.lostEdit("AddressBook/applyLostEdit", id);
  }

  /** Takes a lost edit off the list. Null when done, else the error type. */
  dismissLostEdit(id: Id): Promise<string | null> {
    return this.lostEdit("AddressBook/dismissLostEdit", id);
  }

  private async lostEdit(method: string, id: Id): Promise<string | null> {
    try {
      await this.call(method, { accountId: this.accountId, id });
      return null;
    } catch (e) {
      return e instanceof JmapMethodError ? e.type : "serverFail";
    }
  }

  // -- Activity (ADR-053) -------------------------------------------------------
  //
  // One merged, newest-first, keyset-paged list. SESSION ONLY on the server.
  // Adds CAP_ACTIVITY to its own `using`, only when the session advertises it,
  // and never throws.

  /** The `urn:mailroom:activity` session object, or null when not advertised. */
  activityCapability(): Record<string, unknown> | null {
    if (!this.hasCapability(CAP_ACTIVITY)) return null;
    return (this.session?.capabilities[CAP_ACTIVITY] as Record<string, unknown> | undefined) ?? {};
  }

  /** One page of the list, or null when it cannot be asked or failed. */
  async activityList(args: {
    sources?: ActivitySource[];
    since?: string;
    until?: string;
    before?: string;
    limit?: number;
  }): Promise<ActivityPage | null> {
    if (!this.hasCapability(CAP_ACTIVITY)) return null;
    try {
      const [r] = await this.request(
        [{ name: "Activity/list", args: { accountId: this.accountId, ...args }, id: "a" }],
        [...MAILROOM_USING, CAP_ACTIVITY],
      );
      if (!r || r.error || !r.value) return null;
      const v = r.value as unknown as Partial<ActivityPage>;
      return { list: v.list ?? [], next: v.next ?? null, limit: v.limit ?? 0, covers: v.covers ?? {} };
    } catch {
      return null;
    }
  }

  // -- AI help (ADR-068) --------------------------------------------------------

  /** The language models to choose from, or null when this server has no AI help:
   * the app then shows nothing about it. */
  aiProviders(): AIProvider[] | null {
    if (!this.hasCapability(CAP_ASSIST)) return null;
    const cap = this.session?.capabilities[CAP_ASSIST] as { providers?: AIProvider[] } | null | undefined;
    return cap?.providers ?? [];
  }

  /** Where the person stands, or null when it could not be asked. */
  aiHelp(): Promise<AIHelp | null> {
    return this.assist("Assist/get");
  }

  /** Records that the person agrees to this language model, as it was shown to them.
   * Null when nothing was recorded. */
  aiHelpOn(p: AIProvider): Promise<AIHelp | null> {
    return this.assist("Assist/turnOn", { name: p.name, host: p.host, model: p.model });
  }

  aiHelpOff(): Promise<AIHelp | null> {
    return this.assist("Assist/turnOff");
  }

  /** Asks the language model one question. Aborting `signal` stops it on the server
   * too, and rejects; every other way of not getting an answer is a refusal. */
  async aiAsk<M extends keyof AIQuestions>(
    method: M,
    args: AIQuestions[M][0],
    signal?: AbortSignal,
  ): Promise<AIReply<AIQuestions[M][1]>> {
    if (!this.hasCapability(CAP_ASSIST)) return { ok: false, why: "off" };
    try {
      const [r] = await this.request(
        [{ name: method, args: { accountId: this.accountId, ...args }, id: "q" }],
        [...MAILROOM_USING, CAP_ASSIST],
        signal,
      );
      if (r?.value) return { ok: true, answer: r.value as unknown as AIQuestions[M][1] };
      return { ok: false, why: AI_REFUSALS.get(r?.error?.type ?? "") ?? "failed" };
    } catch (err) {
      if (signal?.aborted) throw err;
      return { ok: false, why: "failed" };
    }
  }

  private async assist(name: string, args: Record<string, unknown> = {}): Promise<AIHelp | null> {
    if (!this.hasCapability(CAP_ASSIST)) return null;
    try {
      const [r] = await this.request([{ name, args: { accountId: this.accountId, ...args }, id: "h" }], [...MAILROOM_USING, CAP_ASSIST]);
      return !r || r.error || !r.value ? null : (r.value as unknown as AIHelp);
    } catch {
      return null;
    }
  }

  // -- One-click unsubscribe (ADR-070) ------------------------------------------
  //
  // CAP_UNSUBSCRIBE is in MAILROOM_USING; the methods came with its revision 2.

  private unsubscribeRevision(): number {
    const cap = this.session?.capabilities[CAP_UNSUBSCRIBE] as { revision?: number } | undefined;
    return cap?.revision ?? 0;
  }

  /** Whether one-click can be offered for a message. Null when it can't be asked. */
  async unsubscribeCheck(emailId: Id): Promise<UnsubscribeCheck | null> {
    if (this.unsubscribeRevision() < 2) return null;
    try {
      const [r] = await this.request([
        { name: "Unsubscribe/check", args: { accountId: this.accountId, emailId }, id: "u" },
      ]);
      if (!r || r.error || !r.value) return null;
      return r.value as unknown as UnsubscribeCheck;
    } catch {
      return null;
    }
  }

  /**
   * Sends the one request. Call it only after the person confirmed the sender and
   * `host`. `lastRequestId` is the earlier request they were told about, to send
   * again within a day. Null means it is NOT KNOWN whether a request was made: the
   * answer to the call was lost, so a caller must not say that nothing was sent.
   */
  async unsubscribeSend(emailId: Id, host: string, lastRequestId?: Id): Promise<UnsubscribeSendResult | null> {
    try {
      const [r] = await this.request([
        {
          name: "Unsubscribe/send",
          args: { accountId: this.accountId, emailId, host, ...(lastRequestId ? { lastRequestId } : {}) },
          id: "u",
        },
      ]);
      // Refused before anything could be sent.
      if (r?.error && UNSUBSCRIBE_NOT_SENT.has(r.error.type)) return { sent: false, reason: r.error.type, request: null };
      if (!r || r.error || !r.value) return null;
      return r.value as unknown as UnsubscribeSendResult;
    } catch {
      return null;
    }
  }

  // -- API keys and approvals (#49, ADR-042) ----------------------------------
  //
  // SESSION ONLY on the server, and every helper here adds CAP_APIKEYS to its
  // own `using` and asks only when the session advertises it (CAP_PGP's reason).
  //
  // ⚠ THE TOKEN. ApiKey/set's `created` entry is the one response that ever
  // carries a key's token. apiKeyCreate hands it to its caller and keeps no
  // copy: nothing here caches responses, logs them, or writes them anywhere.

  /** The `urn:mailroom:apikeys` capability object, or null when absent. */
  apiKeysCapability(): ApiKeysCapability | null {
    if (!this.hasCapability(CAP_APIKEYS)) return null;
    return (this.session?.capabilities[CAP_APIKEYS] as ApiKeysCapability | undefined) ?? {};
  }

  private async apiKeysCall(name: string, args: Record<string, unknown>): Promise<CallResult | null> {
    if (!this.hasCapability(CAP_APIKEYS)) return null;
    const [r] = await this.request(
      [{ name, args: { accountId: this.accountId, ...args }, id: "k" }],
      [...MAILROOM_USING, CAP_APIKEYS],
    );
    return r ?? null;
  }

  /** The `urn:mailroom:calendars` capability object, or null when this server has none. */
  calendarsCapability(): CalendarsCapability | null {
    if (!this.hasCapability(CAP_CALENDARS)) return null;
    return (this.session?.capabilities[CAP_CALENDARS] as CalendarsCapability | undefined) ?? {};
  }

  /** The connected servers and links and their calendars, or null when they cannot be asked for. */
  async calendars(): Promise<{ accounts: CalendarAccount[]; calendars: Calendar[] } | null> {
    const [a, c] = await Promise.all([
      this.callUnder<GetResult<CalendarAccount>>(CAP_CALENDARS, "CalendarAccount/get", { ids: null }),
      this.callUnder<GetResult<Calendar>>(CAP_CALENDARS, "Calendar/get", { ids: null }),
    ]);
    return a.ok && c.ok ? { accounts: a.value.list, calendars: c.value.list } : null;
  }

  /** The server signs in, or reads the link, before it saves it. */
  connectCalendars(signIn: CalendarSignIn): Promise<SetError | null> {
    return this.changeUnder(CAP_CALENDARS, "CalendarAccount/set", { create: { n: signIn } }, "created", "n");
  }

  updateCalendarAccount(id: Id, patch: { name?: string; password?: string; link?: string; allowedHosts?: string[] }): Promise<SetError | null> {
    return this.changeUnder(CAP_CALENDARS, "CalendarAccount/set", { update: { [id]: patch } }, "updated", id);
  }

  disconnectCalendars(id: Id): Promise<SetError | null> {
    return this.changeUnder(CAP_CALENDARS, "CalendarAccount/set", { destroy: [id] }, "destroyed", id);
  }

  updateCalendar(id: Id, patch: { syncEnabled?: boolean; isShown?: boolean }): Promise<SetError | null> {
    return this.changeUnder(CAP_CALENDARS, "Calendar/set", { update: { [id]: patch } }, "updated", id);
  }

  /** What happens from `after` to `before` in every calendar Mailroom has a copy of, shown
   * or not. `timeZone` is for events that name none. Null when it can't be asked for. */
  async calendarEvents(after: string, before: string, timeZone: string): Promise<CalendarWindow | null> {
    const r = await this.callUnder<CalendarWindow>(CAP_CALENDARS, "CalendarEvent/between", { after, before, timeZone });
    return r.ok ? r.value : null;
  }

  /** One event with its notes and guests, or null when there is none or it can't be asked for. */
  async calendarEvent(id: string, timeZone: string): Promise<CalendarEventDetails | null> {
    const r = await this.callUnder<GetResult<CalendarEventDetails>>(CAP_CALENDARS, "CalendarEvent/get", { ids: [id], timeZone });
    return r.ok ? (r.value.list[0] ?? null) : null;
  }

  /** `key` names the form: sent again after an answer that was lost, it makes no second event. */
  addCalendarEvent(calendarId: Id, key: string, draft: CalendarEventDraft): Promise<SetError | null> {
    return this.changeUnder(CAP_CALENDARS, "CalendarEvent/set", { create: { n: { calendarId, key, ...draft } } }, "created", "n");
  }

  changeCalendarEvent(id: string, version: string, patch: Partial<CalendarEventDraft>, timeZone: string): Promise<SetError | null> {
    return this.changeUnder(CAP_CALENDARS, "CalendarEvent/set", { timeZone, update: { [id]: { version, ...patch } } }, "updated", id);
  }

  /** Deletes an event, and one that repeats on all of its days: `id` may be that of any day. */
  removeCalendarEvent(id: string): Promise<SetError | null> {
    const whole = id.split(".")[0]!;
    return this.changeUnder(CAP_CALENDARS, "CalendarEvent/set", { destroy: [whole] }, "destroyed", whole);
  }

  /** Puts the invitation in a message into a calendar. It sends nothing. */
  addInviteToCalendar(emailId: Id, calendarId: Id, partstat: "accepted" | "tentative"): Promise<{ ok: true; value: { eventId: string | null; outcome: InviteOutcome } } | { ok: false; error: SetError }> {
    return this.callUnder(CAP_CALENDARS, "CalendarEvent/addInvite", { emailId, calendarId, partstat });
  }

  /** The `urn:mailroom:disposableaddresses` capability object, or null when this server has none. */
  disposableCapability(): DisposableCapability | null {
    if (!this.hasCapability(CAP_DISPOSABLE)) return null;
    return (this.session?.capabilities[CAP_DISPOSABLE] as DisposableCapability | undefined) ?? {};
  }

  /** One call under a capability that not every server has: its answer, or why there is
   * none. Never throws. */
  private async callUnder<T>(capability: string, name: string, args: Record<string, unknown>): Promise<{ ok: true; value: T } | { ok: false; error: SetError }> {
    if (!this.hasCapability(capability)) return { ok: false, error: { type: "unavailable" } };
    try {
      const [r] = await this.request([{ name, args: { accountId: this.accountId, ...args }, id: "d" }], [...MAILROOM_USING, capability]);
      if (!r) return { ok: false, error: { type: "serverFail" } };
      if (r.error) return { ok: false, error: { type: r.error.type, description: r.error.description ?? "" } };
      return { ok: true, value: r.value as unknown as T };
    } catch (err) {
      return { ok: false, error: { type: "transport", description: String(err) } };
    }
  }

  private disposableCall<T>(name: string, args: Record<string, unknown>): Promise<{ ok: true; value: T } | { ok: false; error: SetError }> {
    return this.callUnder<T>(CAP_DISPOSABLE, name, args);
  }

  /** The connected services and the addresses, or null when they cannot be asked for. */
  async disposables(): Promise<{ services: DisposableService[]; addresses: DisposableAddress[] } | null> {
    const [s, a] = await Promise.all([
      this.disposableCall<GetResult<DisposableService>>("DisposableService/get", { ids: null }),
      this.disposableCall<GetResult<DisposableAddress>>("DisposableAddress/get", { ids: null }),
    ]);
    return s.ok && a.ok ? { services: s.value.list, addresses: a.value.list } : null;
  }

  private disposableChange(name: string, args: Record<string, unknown>, done: "created" | "updated" | "destroyed", id: Id): Promise<SetError | null> {
    return this.changeUnder(CAP_DISPOSABLE, name, args, done, id);
  }

  /** One change of one object; null when it worked. */
  private async changeUnder(capability: string, name: string, args: Record<string, unknown>, done: "created" | "updated" | "destroyed", id: Id): Promise<SetError | null> {
    const r = await this.callUnder<Record<string, unknown>>(capability, name, args);
    if (!r.ok) return r.error;
    const got = r.value[done];
    if (Array.isArray(got) ? got.includes(id) : got !== null && typeof got === "object" && id in got) return null;
    const no = { created: "notCreated", updated: "notUpdated", destroyed: "notDestroyed" }[done];
    return (r.value[no] as Record<string, SetError> | null | undefined)?.[id] ?? { type: "serverFail" };
  }

  /** The server signs in to the service before it saves it. */
  connectDisposableService(settings: DisposableServiceSettings): Promise<SetError | null> {
    return this.disposableChange("DisposableService/set", { create: { s: settings } }, "created", "s");
  }

  updateDisposableService(id: Id, settings: DisposableServiceSettings): Promise<SetError | null> {
    return this.disposableChange("DisposableService/set", { update: { [id]: settings } }, "updated", id);
  }

  disconnectDisposableService(id: Id): Promise<SetError | null> {
    return this.disposableChange("DisposableService/set", { destroy: [id] }, "destroyed", id);
  }

  /** Makes an address: at a service, or with one of the person's own addresses or domains. */
  async makeDisposableAddress(where: { serviceId: Id } | { identityId: Id }, note: string): Promise<{ ok: true; address: DisposableAddress } | { ok: false; error: SetError }> {
    const r = await this.disposableCall<{ created?: Record<string, DisposableAddress> | null; notCreated?: Record<string, SetError> | null }>(
      "DisposableAddress/set",
      { create: { a: { ...where, note } } },
    );
    if (!r.ok) return r;
    const address = r.value.created?.["a"];
    return address ? { ok: true, address } : { ok: false, error: r.value.notCreated?.["a"] ?? { type: "serverFail" } };
  }

  updateDisposableAddress(id: Id, patch: { note?: string; enabled?: boolean }): Promise<SetError | null> {
    return this.disposableChange("DisposableAddress/set", { update: { [id]: patch } }, "updated", id);
  }

  deleteDisposableAddress(id: Id): Promise<SetError | null> {
    return this.disposableChange("DisposableAddress/set", { destroy: [id] }, "destroyed", id);
  }

  /** The address to write to, so that `recipient` gets the message from the disposable one. */
  async disposableRelay(id: Id, recipient: string): Promise<{ ok: true; address: string } | { ok: false; error: SetError }> {
    const r = await this.disposableCall<{ address: string }>("DisposableAddress/relay", { id, recipient });
    return r.ok ? { ok: true, address: r.value.address } : r;
  }

  /** The `urn:mailroom:webhooks` capability object, or null when this server has none. */
  webhooksCapability(): WebhooksCapability | null {
    if (!this.hasCapability(CAP_WEBHOOKS)) return null;
    return (this.session?.capabilities[CAP_WEBHOOKS] as WebhooksCapability | undefined) ?? {};
  }

  /** One webhook call: its answer, or why there is none. Never throws. */
  private async webhookCall<T>(name: string, args: Record<string, unknown>): Promise<{ ok: true; value: T } | { ok: false; error: SetError }> {
    if (!this.hasCapability(CAP_WEBHOOKS)) return { ok: false, error: { type: "unavailable" } };
    try {
      const [r] = await this.request(
        [{ name, args: { accountId: this.accountId, ...args }, id: "w" }],
        [...MAILROOM_USING, CAP_WEBHOOKS],
      );
      if (!r) return { ok: false, error: { type: "serverFail" } };
      if (r.error) return { ok: false, error: { type: r.error.type, description: r.error.description ?? "" } };
      return { ok: true, value: r.value as unknown as T };
    } catch (err) {
      return { ok: false, error: { type: "transport", description: String(err) } };
    }
  }

  /** The person's webhooks, or null when they cannot be asked for. */
  async webhooksGet(): Promise<Webhook[] | null> {
    const r = await this.webhookCall<GetResult<Webhook>>("Webhook/get", { ids: null });
    return r.ok ? r.value.list : null;
  }

  /** Makes a webhook. Its signing secret is in the answer exactly once. */
  async webhookCreate(settings: WebhookSettings): Promise<{ ok: true; webhook: Webhook; secret: string } | { ok: false; error: SetError }> {
    const r = await this.webhookCall<{
      created?: Record<string, Webhook & { secret: string }> | null;
      notCreated?: Record<string, SetError> | null;
    }>("Webhook/set", { create: { w: settings } });
    if (!r.ok) return r;
    const made = r.value.created?.["w"];
    if (!made) return { ok: false, error: r.value.notCreated?.["w"] ?? { type: "serverFail" } };
    const { secret, ...webhook } = made;
    return { ok: true, webhook, secret };
  }

  /** Changes a webhook. `secret` is the new signing secret when one was asked for. */
  async webhookUpdate(id: Id, patch: WebhookSettings): Promise<{ ok: true; secret: string | null } | { ok: false; error: SetError }> {
    const r = await this.webhookCall<{
      updated?: Record<string, { secret?: string } | null> | null;
      notUpdated?: Record<string, SetError> | null;
    }>("Webhook/set", { update: { [id]: patch } });
    if (!r.ok) return r;
    if (r.value.updated && id in r.value.updated) return { ok: true, secret: r.value.updated[id]?.secret ?? null };
    return { ok: false, error: r.value.notUpdated?.[id] ?? { type: "serverFail" } };
  }

  async webhookDelete(id: Id): Promise<{ ok: true } | { ok: false; error: SetError }> {
    const r = await this.webhookCall<{ destroyed?: Id[] | null; notDestroyed?: Record<string, SetError> | null }>(
      "Webhook/set",
      { destroy: [id] },
    );
    if (!r.ok) return r;
    if (r.value.destroyed?.includes(id)) return { ok: true };
    return { ok: false, error: r.value.notDestroyed?.[id] ?? { type: "serverFail" } };
  }

  /** Sends a test and waits for it. A receiver that did not accept it is an ordinary answer. */
  async webhookTest(id: Id): Promise<{ ok: true; attempt: WebhookAttempt; state: string } | { ok: false; error: SetError }> {
    const r = await this.webhookCall<{ attempt: WebhookAttempt; state: string }>("Webhook/test", { id });
    return r.ok ? { ok: true, attempt: r.value.attempt, state: r.value.state } : r;
  }

  /** The last requests of a webhook, newest first, or null when they cannot be asked for. */
  async webhookAttempts(id: Id): Promise<WebhookAttempt[] | null> {
    const r = await this.webhookCall<{ list: WebhookAttempt[] }>("Webhook/getAttempts", { id });
    return r.ok ? r.value.list : null;
  }

  /** Every key (revoked ones included), or null when it cannot be asked. Never throws. */
  async apiKeysGet(): Promise<ApiKey[] | null> {
    try {
      const r = await this.apiKeysCall("ApiKey/get", { ids: null });
      if (!r || r.error || !r.value) return null;
      return ((r.value as unknown as GetResult<ApiKey>).list ?? []) as ApiKey[];
    } catch {
      return null;
    }
  }

  /** ApiKey/set create. The token is in the answer exactly once. Never throws. */
  async apiKeyCreate(
    settings: ApiKeySettings,
  ): Promise<{ ok: true; key: ApiKey; token: string } | { ok: false; error: SetError }> {
    try {
      const r = await this.apiKeysCall("ApiKey/set", { create: { k: settings } });
      if (!r) return { ok: false, error: { type: "unavailable" } };
      if (r.error) return { ok: false, error: { type: r.error.type, description: r.error.description ?? "" } };
      const v = r.value as unknown as {
        created?: Record<string, (ApiKey & { token?: string }) | null> | null;
        notCreated?: Record<string, SetError> | null;
      };
      const created = v.created?.["k"];
      if (created && typeof created.token === "string") {
        const { token, ...key } = created;
        return { ok: true, key: key as ApiKey, token };
      }
      return { ok: false, error: v.notCreated?.["k"] ?? { type: "serverFail" } };
    } catch (err) {
      return { ok: false, error: { type: "transport", description: String(err) } };
    }
  }

  /** ApiKey/set update (name, limits, confirm scopes, `suspended`, ...). Never throws. */
  async apiKeyUpdate(id: Id, patch: ApiKeySettings): Promise<{ ok: true } | { ok: false; error: SetError }> {
    return this.apiKeySetOne({ update: { [id]: patch } }, id, "updated", "notUpdated");
  }

  /** ApiKey/set destroy: REVOKES the key (permanent). Never throws. */
  async apiKeyRevoke(id: Id): Promise<{ ok: true } | { ok: false; error: SetError }> {
    return this.apiKeySetOne({ destroy: [id] }, id, "destroyed", "notDestroyed");
  }

  private async apiKeySetOne(
    args: Record<string, unknown>,
    id: Id,
    done: "updated" | "destroyed",
    refused: "notUpdated" | "notDestroyed",
  ): Promise<{ ok: true } | { ok: false; error: SetError }> {
    try {
      const r = await this.apiKeysCall("ApiKey/set", args);
      if (!r) return { ok: false, error: { type: "unavailable" } };
      if (r.error) return { ok: false, error: { type: r.error.type, description: r.error.description ?? "" } };
      const v = r.value as unknown as Record<string, unknown>;
      const ok =
        done === "destroyed"
          ? Array.isArray(v["destroyed"]) && (v["destroyed"] as string[]).includes(id)
          : typeof v["updated"] === "object" && v["updated"] !== null && id in (v["updated"] as object);
      if (ok) return { ok: true };
      const refusals = v[refused] as Record<string, SetError> | null | undefined;
      return { ok: false, error: refusals?.[id] ?? { type: "serverFail" } };
    } catch (err) {
      return { ok: false, error: { type: "transport", description: String(err) } };
    }
  }

  // -- Apps the user registers (ADR-050 section 4) and connections ----------
  //
  // The same capability and the same session-only rule as the keys above. An
  // app's client id is NOT a secret, so unlike a key's token it may be kept.

  /** OAuthClient/get: the apps registered by hand, or null when it cannot be asked. Never throws. */
  async oauthClientsGet(): Promise<OAuthClient[] | null> {
    try {
      const r = await this.apiKeysCall("OAuthClient/get", {});
      if (!r || r.error || !r.value) return null;
      return ((r.value as unknown as GetResult<OAuthClient>).list ?? []) as OAuthClient[];
    } catch {
      return null;
    }
  }

  /** OAuthClient/set create. Never throws. */
  async oauthClientCreate(
    name: string,
    redirectUris: readonly string[],
  ): Promise<{ ok: true; client: OAuthClient } | { ok: false; error: SetError }> {
    try {
      const r = await this.apiKeysCall("OAuthClient/set", { create: { c: { name, redirectUris: [...redirectUris] } } });
      if (!r) return { ok: false, error: { type: "unavailable" } };
      if (r.error) return { ok: false, error: { type: r.error.type, description: r.error.description ?? "" } };
      const v = r.value as unknown as {
        created?: Record<string, OAuthClient | null> | null;
        notCreated?: Record<string, SetError> | null;
      };
      const created = v.created?.["c"];
      if (created && typeof created.id === "string") return { ok: true, client: created };
      return { ok: false, error: v.notCreated?.["c"] ?? { type: "serverFail" } };
    } catch (err) {
      return { ok: false, error: { type: "transport", description: String(err) } };
    }
  }

  /** OAuthClient/set destroy. Never throws. */
  async oauthClientDelete(id: string): Promise<{ ok: true } | { ok: false; error: SetError }> {
    return this.oauthDestroy("OAuthClient/set", id);
  }

  /** OAuthFamily/set destroy: ends one connection of an app, leaving the app. Never throws. */
  async oauthFamilyEnd(id: Id): Promise<{ ok: true } | { ok: false; error: SetError }> {
    return this.oauthDestroy("OAuthFamily/set", id);
  }

  private async oauthDestroy(method: string, id: string): Promise<{ ok: true } | { ok: false; error: SetError }> {
    try {
      const r = await this.apiKeysCall(method, { destroy: [id] });
      if (!r) return { ok: false, error: { type: "unavailable" } };
      if (r.error) return { ok: false, error: { type: r.error.type, description: r.error.description ?? "" } };
      const v = r.value as unknown as { destroyed?: string[] | null; notDestroyed?: Record<string, SetError> | null };
      if (Array.isArray(v.destroyed) && v.destroyed.includes(id)) return { ok: true };
      return { ok: false, error: v.notDestroyed?.[id] ?? { type: "serverFail" } };
    } catch (err) {
      return { ok: false, error: { type: "transport", description: String(err) } };
    }
  }

  /** ApiKey/getEvents for one key, newest first, or null. Never throws. */
  async apiKeyEvents(
    keyId: Id,
    limit = 50,
  ): Promise<{ list: ApiKeyEvent[]; suppressedRefusals: SuppressedRefusal[] } | null> {
    try {
      const r = await this.apiKeysCall("ApiKey/getEvents", { keyId, limit });
      if (!r || r.error || !r.value) return null;
      const v = r.value as unknown as { list?: ApiKeyEvent[]; suppressedRefusals?: SuppressedRefusal[] };
      return { list: v.list ?? [], suppressedRefusals: v.suppressedRefusals ?? [] };
    } catch {
      return null;
    }
  }

  /** PendingAction/get, optionally by state, or null when it cannot be asked. Never throws. */
  async pendingActionsGet(states?: readonly string[]): Promise<PendingAction[] | null> {
    try {
      const r = await this.apiKeysCall("PendingAction/get", { ids: null, ...(states ? { states } : {}) });
      if (!r || r.error || !r.value) return null;
      return ((r.value as unknown as GetResult<PendingAction>).list ?? []) as PendingAction[];
    } catch {
      return null;
    }
  }

  /**
   * PendingAction/set: approve or deny one request. `decided` is the server's
   * answer for an accepted decision — for an approval that was refused when it
   * ran, `state: "failed"` and the method error. A refused decision (expired,
   * already decided, key no longer active, draft changed) is `{ok: false}`
   * with the SetError. Never throws.
   */
  async pendingActionDecide(
    id: Id,
    state: "approved" | "denied",
  ): Promise<
    { ok: true; state: string; error: MethodErrorArgs | null } | { ok: false; error: SetError }
  > {
    try {
      const r = await this.apiKeysCall("PendingAction/set", { update: { [id]: { state } } });
      if (!r) return { ok: false, error: { type: "unavailable" } };
      if (r.error) return { ok: false, error: { type: r.error.type, description: r.error.description ?? "" } };
      const v = r.value as unknown as {
        updated?: Record<string, { state?: string; error?: MethodErrorArgs } | null> | null;
        notUpdated?: Record<string, SetError> | null;
      };
      const u = v.updated?.[id];
      if (u) return { ok: true, state: u.state ?? state, error: u.error ?? null };
      return { ok: false, error: v.notUpdated?.[id] ?? { type: "serverFail" } };
    } catch (err) {
      return { ok: false, error: { type: "transport", description: String(err) } };
    }
  }

  /** The user's own OpenPGP key(s), or null when this server has no keys API /
   * the call failed. Never throws. */
  async userKeysGet(): Promise<UserKey[] | null> {
    if (!this.hasCapability(CAP_PGP)) return null;
    try {
      const [r] = await this.request(
        [{ name: "UserKey/get", args: { accountId: this.accountId, ids: null }, id: "k" }],
        [...MAILROOM_USING, CAP_PGP],
      );
      if (!r || r.error || !r.value) return null;
      return (r.value as unknown as GetResult<UserKey>).list ?? [];
    } catch {
      return null;
    }
  }

  // -- Own-key management (#796, urn:mailroom:pgp) ---------------------------
  //
  // The reads fail soft into null, like userKeysGet. The WRITES THROW the
  // method error (JmapMethodError, whose `type` the Keys page maps to a plain
  // sentence in core/userKeys.ts) or a transport error, so the dialog that
  // asked can say what went wrong where the user is looking.
  //
  // ⚠ PASSPHRASES AND PRIVATE KEYS pass through these as arguments and are
  // never kept, logged or put in an error message here.

  /** `UserKey/get` with the instance's WKD facts, or null when it cannot be
   * asked. Never throws. */
  async userKeysRead(): Promise<UserKeysResult | null> {
    if (!this.hasCapability(CAP_PGP)) return null;
    try {
      const [r] = await this.request(
        [{ name: "UserKey/get", args: { accountId: this.accountId, ids: null }, id: "k" }],
        [...MAILROOM_USING, CAP_PGP],
      );
      if (!r || r.error || !r.value) return null;
      const v = r.value as unknown as GetResult<UserKey> & { wkdConfigured?: unknown; wkdDomain?: unknown };
      return {
        keys: v.list ?? [],
        wkdConfigured: typeof v.wkdConfigured === "boolean" ? v.wkdConfigured : null,
        wkdDomain: typeof v.wkdDomain === "string" ? v.wkdDomain : null,
      };
    } catch {
      return null;
    }
  }

  private pgpCall<T>(name: string, args: Record<string, unknown>): Promise<T> {
    if (!this.hasCapability(CAP_PGP)) {
      return Promise.reject(new JmapTransportError("this server does not support key management"));
    }
    return this.call<T>(name, { accountId: this.accountId, ...args }, [...MAILROOM_USING, CAP_PGP]);
  }

  /** `UserKey/generate` for one of the user's fixed identities. `expiresDays`
   * undefined is the server's default (two years), 0 is never. `expiresAt`
   * (#813) is a calendar date the server reads as the end of that day in UTC;
   * the server refuses both at once, so at most one is sent. */
  userKeyGenerate(
    identityId: Id,
    opts: { expiresDays?: number; expiresAt?: string; bind?: boolean } = {},
  ): Promise<{ id: Id; fingerprint: string; boundTo: Id | null; key: UserKey }> {
    return this.pgpCall("UserKey/generate", {
      identityId,
      ...(opts.expiresAt !== undefined
        ? { expiresAt: opts.expiresAt }
        : opts.expiresDays !== undefined
          ? { expiresDays: opts.expiresDays }
          : {}),
      ...(opts.bind ? { bind: true } : {}),
    });
  }

  /** `UserKey/replace` (#817): a new key for the address of `id`, bound and
   * (when the old one was) published, with the old key retired, in one step. */
  userKeyReplace(id: Id, expiry: KeyExpiryArg): Promise<UserKeyReplaceResult> {
    return this.pgpCall("UserKey/replace", { id, ...expiry });
  }

  /** `UserKey/import`: an armored private key (or the base64 of a binary one)
   * and its passphrase, if protected. */
  userKeyImport(
    privateKey: string,
    passphrase: string,
  ): Promise<{ id: Id; fingerprint: string; alreadyStored: boolean; key: UserKey }> {
    return this.pgpCall("UserKey/import", {
      privateKey,
      ...(passphrase !== "" ? { passphrase } : {}),
    });
  }

  /**
   * `UserKey/set` for ONE key and ONE change (the server refuses two at once,
   * except retire-and-unbind). Resolves to the SetError when the server refused
   * that update, null when it was applied; throws a method error.
   */
  async userKeyUpdate(
    id: Id,
    patch: { identityId?: Id | null; wkdPublished?: boolean; decryptOnly?: true },
  ): Promise<SetError | null> {
    const r = await this.userKeySet(id, patch);
    return r.ok ? null : r.refused;
  }

  /**
   * The same `UserKey/set`, keeping what a successful update said back: a
   * bind answers `{boundAddressListed}` and, when the key does not name the
   * address, `warning: "addressNotInKey"` (#812). The bind is made either way.
   */
  async userKeySet(
    id: Id,
    patch: { identityId?: Id | null; wkdPublished?: boolean; decryptOnly?: true },
  ): Promise<{ ok: true; updated: UserKeyUpdated } | { ok: false; refused: SetError }> {
    const res = await this.pgpCall<{
      updated?: Record<Id, unknown> | null;
      notUpdated?: Record<Id, SetError> | null;
    }>("UserKey/set", { update: { [id]: patch } });
    const refused = res.notUpdated?.[id];
    if (refused) return { ok: false, refused };
    if (res.updated && Object.hasOwn(res.updated, id)) {
      const v = res.updated[id];
      const o = v && typeof v === "object" ? (v as Record<string, unknown>) : {};
      return {
        ok: true,
        updated: {
          ...(typeof o["boundAddressListed"] === "boolean" ? { boundAddressListed: o["boundAddressListed"] } : {}),
          ...(typeof o["warning"] === "string" ? { warning: o["warning"] } : {}),
        },
      };
    }
    // Neither: the server said nothing about this id, which is not a success.
    return { ok: false, refused: { type: "serverFail" } };
  }

  /** `UserKey/extend`: the key's expiry becomes now + days, or (#813) the end
   * of the given calendar day in UTC. Exactly one of the two is sent. */
  userKeyExtend(
    id: Id,
    to: number | { expiresAt: string },
  ): Promise<{ id: Id; expiresAt: string | null; key: UserKey }> {
    return this.pgpCall("UserKey/extend", typeof to === "number" ? { id, days: to } : { id, expiresAt: to.expiresAt });
  }

  /** `UserKey/revoke`: irreversible. `confirm` is the last 8 hex digits of
   * the fingerprint, which the crypto process checks against the key. */
  userKeyRevoke(
    id: Id,
    reason: "compromised" | "superseded" | "retired",
    confirm: string,
  ): Promise<{ id: Id; revokedAt: string | null; key: UserKey }> {
    return this.pgpCall("UserKey/revoke", { id, reason, confirm });
  }

  /** `UserKey/export`: the key wrapped under `passphrase`, returned once in
   * this response and stored nowhere. */
  userKeyExport(
    id: Id,
    passphrase: string,
  ): Promise<{ id: Id; fingerprint: string; armoredKey: string; fileName: string }> {
    return this.pgpCall("UserKey/export", { id, passphrase });
  }

  /**
   * Every correspondent key the server holds (`ContactKey/get`, #796), with the
   * contacts they belong to (a back-referenced `Contact/get` in the same
   * batch), or null when it cannot be asked. Never throws.
   */
  async contactKeysRead(
    opts: { includeRemoved?: boolean } = {},
  ): Promise<{ keys: HeldContactKey[]; contacts: Contact[] } | null> {
    if (!this.hasCapability(CAP_PGP)) return null;
    const accountId = this.accountId;
    try {
      const results = await this.request(
        [
          {
            name: "ContactKey/get",
            // #815: removed keys too, each with removedAt, for the History list.
            args: opts.includeRemoved ? { accountId, includeRemoved: true } : { accountId },
            id: "ck",
          },
          {
            name: "Contact/get",
            args: {
              accountId,
              "#ids": { resultOf: "ck", name: "ContactKey/get", path: "/list/*/contactId" },
              properties: ["displayName", "addresses"],
            },
            id: "cg",
          },
        ],
        [...MAILROOM_USING, CAP_PGP],
      );
      const ck = results.find((r) => r.id === "ck");
      if (!ck || ck.error || !ck.value) return null;
      const keys = ((ck.value as unknown as { list?: HeldContactKey[] }).list ?? []) as HeldContactKey[];
      const cg = results.find((r) => r.id === "cg");
      // The names are a nicety: without them each key still lists the
      // addresses its own user IDs name.
      const contacts =
        cg && !cg.error && cg.value ? ((cg.value as unknown as GetResult<Contact>).list ?? []) : [];
      return { keys, contacts };
    } catch {
      return null;
    }
  }

  /** `ContactKey/history` (#815): what happened to one held or removed key,
   * oldest first. Throws the method error. */
  async contactKeyHistory(id: Id): Promise<ContactKeyEvent[]> {
    const r = await this.pgpCall<{ list?: ContactKeyEvent[] | null }>("ContactKey/history", { id });
    return r.list ?? [];
  }

  /** `ContactKey/refresh` (#818): look the key up again over WKD and merge a
   * renewal. Throws the method error (rateLimited, wkdUnavailable, notFound). */
  contactKeyRefresh(id: Id): Promise<ContactKeyRefreshResult> {
    return this.pgpCall("ContactKey/refresh", { id });
  }

  /** `ContactKey/set {destroy}` for one key: removes it (a soft delete since
   * #815: it is kept in history, and comes back if it is seen again), and the
   * pin when it was the pin. Resolves to the SetError when refused, null when
   * removed. */
  async contactKeyDestroy(id: Id): Promise<SetError | null> {
    const res = await this.pgpCall<{
      destroyed?: Id[] | null;
      notDestroyed?: Record<Id, SetError> | null;
    }>("ContactKey/set", { destroy: [id] });
    const refused = res.notDestroyed?.[id];
    if (refused) return refused;
    if (res.destroyed?.includes(id)) return null;
    return { type: "serverFail" };
  }

  /**
   * How many correspondents this server holds a key for, or null when it cannot
   * be asked.
   *
   * `limit: 0` + `calculateTotal: true` is the count WITHOUT the ids: the row
   * prints a number, so fetching a page of contacts to measure its length would
   * be both a bigger answer than the question and a WRONG one — a page's length
   * is bounded by the page, which is the #155 "a lower bound reads as a total"
   * failure. The total is read from the server's own `total`, and a response
   * that omits it yields null rather than 0.
   */
  async contactKeyCount(): Promise<number | null> {
    if (!this.hasCapability(CAP_PGP)) return null;
    try {
      const [r] = await this.request(
        [
          {
            name: "Contact/query",
            args: {
              accountId: this.accountId,
              filter: { hasKey: true },
              limit: 0,
              calculateTotal: true,
            },
            id: "q",
          },
        ],
        [...MAILROOM_USING, CAP_PGP],
      );
      if (!r || r.error || !r.value) return null;
      // Read as `unknown` rather than through QueryResult: the type declares
      // `total` required, but `calculateTotal` is what makes a server send it,
      // and trusting the declaration would turn an absent field into `NaN`
      // arithmetic or a blank in the state line instead of the honest null.
      const total = (r.value as { total?: unknown }).total;
      return typeof total === "number" ? total : null;
    } catch {
      return null;
    }
  }

  /**
   * THE CONTACT BEHIND ONE TYPED ADDRESS, with its keys (#448).
   *
   * The composer's recipient chips print `⚿ key held` / `no key` per recipient,
   * and this is the lookup behind a chip the user TYPED rather than picked (a pick
   * already has the Contact in hand). One address, one batched round trip:
   * `Contact/query {text}` then a back-referenced `Contact/get`, exactly as
   * `contactAutocomplete` does.
   *
   * ⚠ THREE RETURN VALUES, NOT TWO, and collapsing any pair is the #176 mistake:
   *   * a Contact  — this address is known, and its `keys` says the rest;
   *   * `null`     — the server ANSWERED and holds no contact for this address,
   *                  which is also the answer "no key is held for them";
   *   * `undefined` — the question could not be asked (no contacts capability, a
   *                  method error, a dead connection). The chip then prints
   *                  NOTHING, because "no key" would be a claim nobody made.
   *
   * ⚠ CAP_PGP RIDES ALONG ONLY WHEN THE SESSION ADVERTISES IT, exactly as
   * `userKeysGet` and `contactKeyCount` do. `Contact/get` itself is gated on
   * `urn:mailroom:contacts` (which IS in MAILROOM_USING), so this method works
   * without the keys capability — it comes back with no `keys` property,
   * which reads as "unknown" and is the truth. Naming an unadvertised URN in the
   * standing set would 400 the whole batch on every screen (see CAP_PGP in
   * types.ts), which is why it is added per call and never to MAILROOM_USING.
   *
   * ⚠ `properties` IS NOT SENT. The server serves `keys` for a null properties
   * list and filters to the named set otherwise (internal/api/contact.go
   * contactObject), so asking for a subset would be one more place that has to
   * remember to name `keys` — and forgetting it would read as "no key held" for
   * every recipient, silently.
   */
  async contactForAddress(address: string): Promise<Contact | null | undefined> {
    const text = address.trim();
    if (text === "") return undefined;
    const accountId = this.accountId;
    const using = this.hasCapability(CAP_PGP) ? [...MAILROOM_USING, CAP_PGP] : MAILROOM_USING;
    try {
      const results = await this.request(
        [
          {
            name: "Contact/query",
            // Bounded at a handful rather than 1: `filter.text` is a SUBSTRING
            // match over addresses and display names (internal/api/contact.go),
            // so the exact address wanted is not guaranteed to be the first hit —
            // `ada@example.com` also matches `ada@example.com.au`. The exact
            // match is picked out below.
            args: { accountId, filter: { text }, limit: 8 },
            id: "q",
          },
          {
            name: "Contact/get",
            args: {
              accountId,
              "#ids": { resultOf: "q", name: "Contact/query", path: "/ids" },
            },
            id: "g",
          },
        ],
        using,
      );
      const get = results.find((r) => r.id === "g");
      if (!get || get.error || !get.value) return undefined;
      const list = (get.value as unknown as GetResult<Contact>).list ?? [];
      const wanted = text.toLowerCase();
      const match = list.find((c) =>
        c.addresses.some((a) => a.address.toLowerCase() === wanted),
      );
      // A server that answered with no exact match holds no contact for this
      // address: `null`, which the chip reads as "no key". Distinct from the
      // `undefined` above, which is "could not ask".
      return match ?? null;
    } catch {
      return undefined;
    }
  }

  /** The clean-up ranking (#53, `SenderStats/get`): computed on demand, read
   * only. */
  senderStatsGet(args: {
    groupBy: SenderGroupBy;
    sort: SenderSortBy;
    sinceDays: number | null;
    position?: number;
    limit?: number;
  }): Promise<SenderStatsResult> {
    return this.call("SenderStats/get", { accountId: this.accountId, ...args });
  }

  /** Follow-up nudges due now (#58, `FollowUp/get`): computed on read. */
  followUpGet(): Promise<FollowUpResult> {
    return this.call("FollowUp/get", { accountId: this.accountId });
  }

  /** The user's Done on one nudge (#58, `FollowUp/set` dismiss). Resolves to
   * whether the server recorded it; a dismissal never resurfaces. */
  async followUpDismiss(emailId: Id, kind: FollowUpItem["kind"]): Promise<boolean> {
    const r = await this.call<{ dismissed: Id[] }>("FollowUp/set", {
      accountId: this.accountId,
      dismiss: { [emailId]: kind },
    });
    return r.dismissed.includes(emailId);
  }

  /** The messages ONE clean-up row counted (#53, `SenderStats/emailIds`):
   * at most 1,000 ids from `position`, newest first, and the row's total. */
  senderStatsEmailIds(args: {
    groupBy: SenderGroupBy;
    key: string;
    since: string | null;
    position: number;
    limit: number;
  }): Promise<{ ids: Id[]; total: number }> {
    return this.call("SenderStats/emailIds", { accountId: this.accountId, ...args });
  }

  /** Contact/set (#59): the user's markers only — isVip, isBlocked,
   * blockDestination. */
  contactSet(args: SetArgs): Promise<SetResult<Contact>> {
    return this.call<SetResult<Contact>>("Contact/set", args as unknown as Record<string, unknown>).then((res) => {
      for (const fn of this.contactListeners) {
        try {
          fn();
        } catch {
          /* a listener must not fail the write */
        }
      }
      return res;
    });
  }

  private readonly contactListeners = new Set<() => void>();

  /** Called after every successful Contact/set: the offline cache re-reads the
   * VIP list so its ranking follows a change made on the Contacts page. */
  onContactsChanged(fn: () => void): void {
    this.contactListeners.add(fn);
  }

  /**
   * The contacts carrying a marker (#59) — Settings' VIP and blocked lists —
   * in one batched round trip, like `contactAutocomplete`. `total` is the
   * server's count; when it exceeds the list (the server pages at 100) the
   * caller says so rather than presenting the list as all of them.
   */
  async contactsMarked(
    filter: { isVip?: boolean; isBlocked?: boolean },
    limit = 100,
  ): Promise<{ list: Contact[]; total: number }> {
    const accountId = this.accountId;
    const results = await this.request([
      { name: "Contact/query", args: { accountId, filter, limit }, id: "q" },
      {
        name: "Contact/get",
        args: { accountId, "#ids": { resultOf: "q", name: "Contact/query", path: "/ids" } },
        id: "g",
      },
    ]);
    const query = results.find((r) => r.id === "q");
    const get = results.find((r) => r.id === "g");
    if (!query || query.error || !get || get.error || !get.value) {
      throw new Error("could not read contacts");
    }
    const q = query.value as unknown as QueryResult;
    const list = (get.value as unknown as GetResult<Contact>).list ?? [];
    const byId = new Map(list.map((c) => [c.id, c]));
    return {
      list: (q.ids ?? []).map((id) => byId.get(id)).filter((c): c is Contact => Boolean(c)),
      total: typeof q.total === "number" ? q.total : list.length,
    };
  }

  /**
   * THE CONTACTS PAGE'S QUERY (#816): `Contact/query` with the page's filter,
   * sort and window, and a back-referenced `Contact/get`, in one round trip. The
   * query's id order is authoritative (Contact/get's list order is not), and
   * `total` is the server's own count, never the page's length (#155).
   *
   * CAP_PGP rides along when the session advertises it, so `keys` comes back
   * for the "key" chip; without it the property is absent ("cannot say").
   * Throws the method error (`JmapMethodError`) or the transport error.
   */
  async contactsQuery(args: {
    filter: Record<string, unknown>;
    sort?: { property: string; isAscending: boolean }[];
    position?: number;
    limit?: number;
  }): Promise<{ list: Contact[]; ids: Id[]; total: number; position: number }> {
    const accountId = this.accountId;
    const using = this.hasCapability(CAP_PGP) ? [...MAILROOM_USING, CAP_PGP] : MAILROOM_USING;
    const results = await this.request(
      [
        {
          name: "Contact/query",
          args: {
            accountId,
            filter: args.filter,
            ...(args.sort ? { sort: args.sort } : {}),
            ...(args.position !== undefined ? { position: args.position } : {}),
            ...(args.limit !== undefined ? { limit: args.limit } : {}),
            calculateTotal: true,
          },
          id: "q",
        },
        {
          name: "Contact/get",
          args: { accountId, "#ids": { resultOf: "q", name: "Contact/query", path: "/ids" } },
          id: "g",
        },
      ],
      using,
    );
    const query = results.find((r) => r.id === "q");
    const get = results.find((r) => r.id === "g");
    if (!query) throw new JmapTransportError("no result for Contact/query");
    if (query.error) throw query.error;
    if (!get) throw new JmapTransportError("no result for Contact/get");
    if (get.error) throw get.error;
    const q = query.value as unknown as QueryResult;
    const list = (get.value as unknown as GetResult<Contact>).list ?? [];
    const byId = new Map(list.map((c) => [c.id, c]));
    const ids = q.ids ?? [];
    return {
      ids,
      list: ids.map((id) => byId.get(id)).filter((c): c is Contact => Boolean(c)),
      total: typeof q.total === "number" ? q.total : list.length,
      position: typeof q.position === "number" ? q.position : (args.position ?? 0),
    };
  }

  /** One contact, read fresh (#816: its statistics are not synced, so the
   * page re-reads it when it opens). Null when the server says it has no such
   * contact (merged away, or never). Throws the method error. */
  async contactGetOne(id: Id): Promise<Contact | null> {
    const using = this.hasCapability(CAP_PGP) ? [...MAILROOM_USING, CAP_PGP] : MAILROOM_USING;
    const r = await this.call<GetResult<Contact>>("Contact/get", { accountId: this.accountId, ids: [id] }, using);
    return (r.list ?? []).find((c) => c.id === id) ?? null;
  }

  /** Which photo belongs to which address (#343), for the message list: the blobId
   * by lowercase address. At most 2,000 contacts. A server that has no photos
   * answers with none. Throws what the query throws. */
  async contactPhotos(): Promise<Map<string, BlobId>> {
    const out = new Map<string, BlobId>();
    for (let position = 0; position < 2000; ) {
      const page = await this.contactsQuery({ filter: { hasPhoto: true }, position, limit: 100 });
      for (const c of page.list) if (c.photo) for (const a of c.addresses) out.set(a.address.toLowerCase(), c.photo.blobId);
      position += page.ids.length;
      // A server that doesn't know the filter answers with everyone.
      if (page.ids.length === 0 || position >= page.total || !page.list.some((c) => c.photo)) break;
    }
    return out;
  }

  /** `Contact/merge` (#816): `from` into `into`. Throws the method error
   * (invalidArguments, notFound, stateMismatch, notesTooLong). */
  contactMerge(into: Id, from: Id): Promise<ContactMergeResult> {
    return this.call("Contact/merge", { accountId: this.accountId, into, from });
  }

  /** `Contact/separate` (#816): split the named addresses off into new
   * contacts. Throws the method error (invalidArguments, notFound,
   * stateMismatch). */
  contactSeparate(id: Id, addressIds: Id[], mergedContactIds: Id[] = []): Promise<ContactSeparateResult> {
    return this.call("Contact/separate", {
      accountId: this.accountId,
      id,
      addressIds,
      // Left out unless used: a server before contacts revision 2 has no such argument.
      ...(mergedContactIds.length > 0 ? { mergedContactIds } : {}),
    });
  }

  searchSnippetGet(args: {
    accountId: string;
    filter: Record<string, unknown>;
    emailIds: Id[];
  }): Promise<{ list: SearchSnippet[]; notFound: Id[] }> {
    return this.call(
      "SearchSnippet/get",
      args as unknown as Record<string, unknown>,
    );
  }

  // -- Blobs and push (RFC 8620 §6, §7.3) ------------------------------------
  // The URLs come from the SESSION, never from a constant here: the server owns
  // its own routes and says what they are (core/jmap/blobs.ts expands them).

  /** The URL that serves one blob — a whole message, or one MIME part of it
   * (`Email.attachments[].blobId`). Safe to use as an `<a href>` or `<img src>`:
   * the server serves every blob as an attachment with a type from its own
   * allowlist, so a hostile part cannot render as HTML on our origin. */
  blobUrl(blobId: BlobId, name: string, type?: string | null): string {
    return downloadUrl(this.requireSession(), this.accountId, blobId, name, type);
  }

  /** The URL that serves one part for INLINE rendering (#131) — a different door
   * from blobUrl, with different rules.
   *
   * Safe as an `<iframe src>` and safe ONLY there: that route serves a one-entry
   * allowlist (application/pdf) and answers 415 for everything else, and the bytes
   * come back with `Content-Security-Policy: default-src 'none'; sandbox`, which
   * makes the document's origin OPAQUE however it is embedded. The iframe needs no
   * `sandbox` attribute — and must not have one, because a sandboxed frame is an
   * opaque origin to the server too and the response's
   * `Cross-Origin-Resource-Policy: same-origin` then refuses it.
   *
   * The template comes from the session, like every other URL here — the server
   * owns its routes. */
  previewUrl(blobId: BlobId, name: string): string | null {
    return previewUrl(this.requireSession(), this.accountId, blobId, name);
  }

  /** Asks the server whether a download or preview URL would be served, BEFORE
   * the browser navigates to it (a HEAD, same cookie as the real request).
   *
   * Navigating to a refused URL lands the user on the browser's bare "403
   * Forbidden" page with no way back into the app and no reason given. The
   * refusal carries its reason in headers (see blockedFromResponse), and a
   * fetch can read them where a navigation cannot. The caller shows the
   * message in-app and navigates only on `ok`.
   *
   * Use it for STORED parts only (their verdict is a database read). For a part
   * of a decrypted message a probe plus the real request is two decryptions, two
   * scans and two audit rows (#804): use fetchBlobOnce, or navigate straight to
   * the URL and let the server's own refusal page explain (#805).
   * `url` must be one of this client's own download/preview URLs. */
  async probeBlob(url: string): Promise<BlobProbe> {
    let res: Response;
    try {
      res = await this.doFetch(url, { method: "HEAD" });
    } catch {
      return { kind: "failed" };
    }
    if (res.ok) return { kind: "ok" };
    const blocked = blockedFromResponse(res);
    return blocked ? { kind: "blocked", blocked } : { kind: "failed" };
  }

  /** Fetches a download URL ONCE and returns the bytes, for a part of a
   * decrypted message (#804): one request, so one decryption, one scan and one
   * audit row, where a probe followed by a navigation made two of each. A refusal
   * is read from the same response's headers, as probeBlob reads it.
   *
   * THE BLOB IS TYPED application/octet-stream, whatever the server said. It is
   * only ever saved: a blob: URL is same-origin, so giving it a renderable type
   * would let a browser display attacker bytes on our origin, which the
   * `attachment` disposition on the real route exists to prevent. Bounded by the
   * server's decrypted-output cap. `url` must be one of this client's own
   * download URLs. */
  async fetchBlobOnce(url: string): Promise<BlobFetch> {
    let res: Response;
    try {
      res = await this.doFetch(url, { method: "GET" });
    } catch {
      return { kind: "failed" };
    }
    if (!res.ok) {
      const blocked = blockedFromResponse(res);
      return blocked ? { kind: "blocked", blocked } : { kind: "failed" };
    }
    try {
      const buf = await res.arrayBuffer();
      return { kind: "ok", blob: new Blob([buf], { type: "application/octet-stream" }) };
    } catch {
      return { kind: "failed" };
    }
  }

  /** Fetches one inline (Content-ID) message part for rendering INSIDE the
   * message sandbox, as a Blob whose type is the server's own allowlisted image
   * type — or null if the part is not a raster image.
   *
   * Inline images are NOT remote content: the bytes are attached to the message
   * and this fetch goes to OUR OWN download endpoint (same origin, session
   * cookie), so it reveals nothing to the sender and makes no external request.
   * The caller turns the Blob into a `data:` URL (ui/inlineImages.ts), which is
   * why the message CSP can keep `img-src data:` and never admit a remote source.
   *
   * The type gate is the client half of blob.go's allowlist: that endpoint maps
   * text/html and image/svg+xml (the scripting contexts) to
   * application/octet-stream, and we render only what comes back as a real raster
   * image — so a hostile "image" part cannot become an active document here. */
  async fetchInlineImage(blobId: BlobId): Promise<Blob | null> {
    return this.fetchPart(blobId, INLINE_IMAGE_TYPES, "inline");
  }

  /** Fetches one message part for PREVIEW (Forgejo #131), returning the bytes only
   * when the server served them as one of `allowed` — otherwise null.
   *
   * THIS OPENS NO NEW DOOR, and that is the whole design. docs/hostile-content.md
   * §2.4 says there are exactly two: rendering is sanitized, downloading is inert.
   * A preview is not a third one, because `Content-Disposition: attachment`
   * constrains NAVIGATION and not `fetch()` — so this is the ordinary, inert
   * download door, unchanged, and the decision to render what came back is made
   * here on the client. The server has no preview mode, no inline disposition and
   * no new route; if it ever needs one, the third door is being opened.
   *
   * `allowed` IS THE CONTROL, and it is deliberately the caller's to state rather
   * than a default here: a caller must name the types it is prepared to render, so
   * adding a renderer cannot silently widen what any other renderer accepts. The
   * type compared is the one the SERVER chose from blob.go's allowlist, never the
   * part's own declared type — that endpoint maps text/html, image/svg+xml and the
   * XML family to application/octet-stream, so those fail this gate and the caller
   * falls back to a download.
   *
   * Bounded by `maxBytes` when given: the Content-Length is refused before any body
   * is read, so an oversized part costs nothing. It is a bound on what we will feed
   * a renderer, not a statement about the attachment. */
  async fetchPart(
    blobId: BlobId,
    allowed: ReadonlySet<string>,
    name = "part",
    maxBytes?: number,
    onBlocked?: (blocked: BlobBlocked) => void,
  ): Promise<Blob | null> {
    const res = await this.doFetch(this.blobUrl(blobId, name), {
      method: "GET",
    });
    if (!res.ok) {
      // A scan refusal is reported, not swallowed: the caller can say WHY there
      // is nothing to show. Still null, so a caller that passes no callback
      // behaves exactly as before.
      const blocked = blockedFromResponse(res);
      if (blocked) onBlocked?.(blocked);
      return null;
    }
    const ct = (res.headers.get("Content-Type") ?? "").split(";")[0]?.trim().toLowerCase() ?? "";
    if (!allowed.has(ct)) return null;
    if (maxBytes !== undefined) {
      const declared = Number(res.headers.get("Content-Length") ?? "");
      if (Number.isFinite(declared) && declared > maxBytes) return null;
    }
    const buf = await res.arrayBuffer();
    // Checked again on the bytes actually received: Content-Length is a claim, and
    // a chunked response need not send one at all.
    if (maxBytes !== undefined && buf.byteLength > maxBytes) return null;
    return new Blob([buf], { type: ct });
  }

  /** Fetches one image through the server's image proxy (ADR-026), returning the
   * bytes only when the server served them as one of the raster types the proxy
   * re-serves — otherwise null (#667).
   *
   * The APP makes this request, same-origin and with the session cookie. The
   * message frame cannot: it is an opaque origin, and the cookie is withheld
   * from it. `path` is the `/jmap/proxy/…` path the server parked in the body;
   * anything of another shape is refused here, so this can never be pointed at
   * a different route or another host. */
  async fetchProxiedImage(path: string, maxBytes?: number): Promise<Blob | null> {
    if (!PROXY_PATH.test(path)) return null;
    const res = await this.doFetch(path, { method: "GET" });
    if (!res.ok) return null;
    const ct = (res.headers.get("Content-Type") ?? "").split(";")[0]?.trim().toLowerCase() ?? "";
    if (!PROXIED_IMAGE_TYPES.has(ct)) return null;
    if (maxBytes !== undefined) {
      const declared = Number(res.headers.get("Content-Length") ?? "");
      if (Number.isFinite(declared) && declared > maxBytes) return null;
    }
    const buf = await res.arrayBuffer();
    if (maxBytes !== undefined && buf.byteLength > maxBytes) return null;
    return new Blob([buf], { type: ct });
  }

  /** Uploads a file and returns the blobId that names it — what `Email/set
   * create` puts in `attachments[].blobId`. */
  async upload(file: Blob): Promise<UploadResult> {
    const session = this.requireSession();
    return uploadBlob(this.doFetch, uploadUrl(session, this.accountId), file);
  }

  /** The EventSource URL for the push channel (core/sync.ts subscribes). */
  pushUrl(opts: { types?: readonly string[]; ping?: number } = {}): string {
    return eventSourceUrl(this.requireSession(), opts);
  }

  // -- Web Push (Forgejo #42, ADR-016) ---------------------------------------
  // DISTINCT from pushUrl() above: that is RFC 8620 §7.3 in-app SSE for /changes
  // (live while a tab is open). These manage RFC 8030 WebPush subscriptions —
  // OS-level notifications the server can deliver while no tab is open. The
  // browser-side subscribe/permission flow lives in src/app/push.ts (it needs
  // DOM/ServiceWorker APIs this DOM-free module must not touch); these three are
  // only the JMAP wire.

  /** The server's VAPID application public key from the `urn:mailroom:push`
   * session capability (ADR-016) — a base64url (unpadded) uncompressed P-256
   * point — or null when this server does not offer Web Push. Its presence is
   * the single feature gate the UI checks before offering to enable push. */
  vapidPublicKey(): string | null {
    const cap = this.session?.capabilities[CAP_PUSH] as PushCapability | undefined;
    const key = cap?.vapidPublicKey;
    return typeof key === "string" && key.length > 0 ? key : null;
  }

  /** Whether this server fetches remote images itself instead of letting the
   * browser fetch them (ADR-026), from the `urn:mailroom:remotecontent` session
   * capability.
   *
   * ⚠ IT CHANGES WHAT "Show remote content" MEANS, which is why the reading pane
   * asks. Without the proxy, loading images hands the sender your address and
   * your browser. With it, your own server fetches them and the sender sees the
   * server instead. Both still tell the sender the message was opened — only a
   * cache changes that — so neither banner may claim more than it does.
   *
   * Defaults to FALSE when the server says nothing, which is the older, weaker
   * behavior: assuming the stronger one would overstate the protection to the
   * user on exactly the servers that do not have it. */
  imageProxyEnabled(): boolean {
    const cap = this.session?.capabilities[CAP_REMOTE_CONTENT] as
      | { imageProxy?: unknown }
      | undefined;
    return cap?.imageProxy === true;
  }

  /** Registers/destroys a browser PushSubscription with the server. `create`'s
   * values carry `{ endpoint, keys: { p256dh, auth }, deviceName?, notifyMode? }`;
   * `update` may change one device's `notifyMode` (#59); `destroy` carries
   * stored subscription ids. Push-scoped `using` (see PUSH_USING). */
  webPushSubscriptionSet(args: SetArgs): Promise<SetResult<WebPushSubscription>> {
    return this.call(
      "WebPushSubscription/set",
      args as unknown as Record<string, unknown>,
      PUSH_USING,
    );
  }

  /** For an app signed in as a device (devices revision 3): registers the phone it runs
   * on for notifications, changes what it is told, or stops with null. Resolves to the
   * registration as it now is. Rejects when the server refuses: a person asked for this,
   * so a failure must be shown. */
  async setDevicePush(push: DevicePushInput | null): Promise<DevicePush | null> {
    const r = await this.call<{ push: DevicePush | null }>(
      "AppDevice/setPush",
      { accountId: this.accountId, push },
      [...MAILROOM_USING, CAP_DEVICES],
    );
    return r.push;
  }

  /** For a phone registered with `collect`: what waits for it. `shown` are the ids it has
   * shown since the last call. They are removed, and the others come again. */
  async collectPush(shown: string[] = []): Promise<CollectedPush> {
    return this.call<CollectedPush>(
      "AppDevice/collect",
      { accountId: this.accountId, shown },
      [...MAILROOM_USING, CAP_DEVICES],
    );
  }

  /** Lists this user's stored Web Push subscriptions (no keys — write-only). */
  webPushSubscriptionGet(accountId: string): Promise<WebPushSubscriptionGetResult> {
    return this.call("WebPushSubscription/get", { accountId }, PUSH_USING);
  }

  private requireSession(): JmapSession {
    const s = this.session;
    if (!s) throw new JmapTransportError("not connected: call connect() first");
    return s;
  }
}
