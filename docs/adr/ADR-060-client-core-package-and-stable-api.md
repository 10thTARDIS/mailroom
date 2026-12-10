# ADR-060: client-core becomes a package, and the API it speaks becomes a stable, versioned contract

**Status:** Accepted (v2.0; operator decision Q113, 2026-12-08:
every recommendation below accepted; #96). Prerequisite for the native apps (#5).
Companion to ADR-061 (how an app signs in). Builds on ADR-002 (RFC 8620/8621
semantics, extensions as capability URNs) and ADR-012 (client state lives in the
DOM-free client-core). The choices marked as the operator's are listed at the
end, under "Decisions for the operator", and are not decided here.

## Context

Spec §12 plans native iOS and Android apps "in their own repo(s), consuming the
published client-core + documented API", and spec §13 promises an API that is
"fully documented, versioned, machine-readable". Neither is true yet in the form
an app in another repository needs.

**Where the client-core is today.**

- It is a directory of the web app, `web/src/core`, with no package of its own.
  `web/package.json` describes one private package, `mailroom-web`, holding
  "Mailroom web app (PWA) + shared TS client-core".
- It is self-contained. No module in `web/src/core` imports an npm package or
  anything outside `core/` (checked: no bare-specifier imports and no `../`
  imports in non-test files). Nothing in it imports `routes`, `oauth` or
  `dragDrop`, so those can stay behind without breaking the rest.
- Its barrel, `web/src/core/index.ts`, exports nine modules: `jmap/types`,
  `jmap/client`, `session`, `storage`, `store`, `queue`, `sync`, `actions` and
  `views`. The web app ignores it and imports deep paths: 49 non-test modules
  live in `core/` (46 at the top level, three in `jmap/`), and `web/src/app`
  imports 45 distinct ones by path, for example
  `core/jmap/types` 226 times, `core/store` 72, `core/routes` 64 and
  `core/userKeys` 38 (counted with grep over `web/src`).
- `web/src/core/tokens`, `supplyChain` and `bundle` are build checks for the web
  app (`web/package.json` `check:tokens`, `check:bundle`), not client code.
- `web/tsconfig.json` compiles `core/` with `"lib": ["ES2022", "DOM",
  "DOM.Iterable"]`. "DOM-free" is a convention stated in comments
  (`index.ts:4-7`, `storage.ts:3-8`, `routes.ts:17-19`). The compiler does not
  enforce it.

**What in it assumes a browser.** Every dependency on a browser or DOM API found
in non-test files of `web/src/core`:

| Dependency | Where | Today |
|---|---|---|
| Synchronous key-value storage (`localStorage`) | `storage.ts:10-14` (`KeyValueStorage`), used by `store`, `queue`, `offlineMirror` and others | Injected. **But the interface is synchronous**, and the comment at `storage.ts:6` says a React Native shell "passes AsyncStorage behind the same three methods". It cannot: AsyncStorage (and Capacitor Preferences) return promises. |
| `localStorage` read directly | `keyWarnings.ts:79-86` | Falls back to the global `localStorage` when no storage is passed. |
| IndexedDB | `offlineCache.ts:165-180` | Injected as an `IDBFactory` (or null to disable, ADR-059 fails open). The type is IndexedDB's own. |
| `fetch` | `jmap/client.ts:297` | Injected through `JmapClientConfig.fetch`, defaulting to `globalThis.fetch`. |
| Cookie authentication | `jmap/client.ts:21-23`, and `credentials: "include"` at seven call sites (e.g. `:337`) | Hard-wired. No way to attach a bearer token. |
| Same-origin, relative URLs | `jmap/client.ts:202` (`DEFAULT_SESSION_URL = "/jmap/session"`), `session.ts:54-64` (`sameOriginSession` strips any origin from the session's URLs) | Hard-wired to the page's origin. |
| `EventSource` | `sync.ts:184-195` (`defaultPushFactory`) | Injected through `PushFactory`. A browser `EventSource` cannot send an `Authorization` header, so the default cannot work with a token. |
| `navigator.onLine`, `saveData`, page visibility | `offlineMirror.ts:74-93` (`MirrorEnv`) | Injected, with neutral defaults. |
| Timers | `sync.ts:278-279`, `offlineMirror.ts:91-92` | Injected; `actions.ts:1486` and `:3486` call `setTimeout` directly (available on every target runtime). |
| `crypto.randomUUID` / `getRandomValues` | `sendQueue.ts:104-113` | Feature-tested with a weaker fallback. |
| `document`, `Blob`, `URL.createObjectURL` | `userKeys.ts:308-320` (`downloadArmoredKey`) | A browser file download. UI, not client logic. |
| `Blob` | `jmap/client.ts:2173`, `:2248`, `:2272`; `jmap/blobs.ts` | Used as the download result type. Present in Node 18+ and in React Native's runtime, but not part of ECMAScript. |
| `TextEncoder`, `AbortController` | `offlineCache.ts:269`, `sync.ts:801` | Globals on current browsers and Node; on a mobile JS engine they may need a polyfill (not verified here). |

No module uses `window`, `location`, a service worker, `Notification`,
`BroadcastChannel` or the Cache API; the matches for "window" and "document" in
`desk.ts`, `store.ts`, `jmap/types.ts`, `searchForm.ts` and `searchSuggest.ts` are
words in comments and string values.

**What the API is today.**

- Twenty-four `urn:mailroom:*` capabilities are advertised from one table,
  `capabilityObjects()` in `internal/api/capability.go:25-51` (plus RFC 8620
  core, RFC 8621 mail and submission). Most capability objects are empty
  (`map[string]any{}`). **None carries a version.**
- The server **rejects the whole request** when `using` names a URN it does not
  advertise (`validateUsing`, `capability.go:313-326`, `unknownCapability`,
  HTTP 400), and answers `unknownMethod` for a method whose capability was not
  declared (`mayCall`).
- The web client sends a static `using` list, `MAILROOM_USING`
  (`web/src/core/jmap/types.ts:674`), adding the optional capabilities only when
  the session advertises them (`jmap/client.ts:1867` and the comments at
  `:1003`, `:1200`, `:1267`, `:1319`, `:1353`). This is safe while the web client
  and the server ship together. A native app pinned to a newer client-core that
  adds a URN to the static list would have **every** request refused by an older
  server.
- `internal/api/client_contract_test.go` checks, across the language boundary,
  that every method `client.ts` puts on the wire has its capability in
  `MAILROOM_USING`. It reads `../../web/src/core/jmap/types.ts` and `client.ts` by
  path (`:32-35`).
- `docs/openapi.yaml` (OpenAPI 3.1, hand-authored, `info.version: "1.0"`)
  describes the HTTP surface and carries each capability's methods as prose in
  its schema descriptions (for example `urn:mailroom:devices` at line 891). It is
  linted by the non-required `openapi-lint` job (`.github/workflows/ci.yml:289-303`).
  Its description still says every endpoint "requires an authenticated session"
  from the cookie, although `security` already lists `apiKey`.
- The `jmap-client` job drives a third-party client library over real HTTP with
  an API key (`ci.yml:402-427`, `internal/api/testdata/jmapclient-known-gaps.txt`).
  Nothing runs **our own** client-core against a real server.

**What the project says a MAJOR is.** Spec §16: "1.x = additive features in the
v1 line; 2.x, 3.x = later majors", and §17 places the native apps in 2.x.
`CHANGELOG.md:3-8`: "MINOR bumps carry additive features, PATCH bumps carry
fixes, and a MAJOR bump is reserved for a breaking change." These two disagree
about what 2.0 needs, and the spec is authoritative (CLAUDE.md). This ADR flags
the conflict and proposes how to resolve it (§4); the choice is the operator's.

## Decision

### 1. Where client-core lives and how it is published

**An npm workspace package in this repository, `packages/client-core`**, named
`@mailroom/client-core` as a working name (the published name and scope are an
operator decision, below). The repository root gains a `package.json` that
declares two workspaces, `packages/client-core` and `web`, and one lockfile.

- **Why this repository.** Spec §12 wants atomic protocol and client changes: a
  server change and the client code that uses it land in one pull request, and
  `client_contract_test.go`-style checks keep working across the boundary. A
  separate repository would turn every protocol change into two coordinated
  releases.
- **Why a real package, not a path.** The package boundary is what lets the
  compiler enforce what is now a convention:
  - `packages/client-core/tsconfig.json` compiles with `"lib": ["ES2022"]` and
    **no `DOM`**. Any browser global becomes a type error. The few web-platform
    types the core genuinely needs (`fetch`'s request and response shape, a byte
    blob, an abort signal) are declared once, as the package's own minimal
    interfaces in `host.ts` (§2), and the app supplies implementations.
  - `package.json` `exports` names the public entry points. A deep import of
    anything else fails to resolve, for the web app and for an app alike.
  - The web app imports `@mailroom/client-core` like any consumer, so it cannot
    use anything an app could not.
- **Licence.** AGPL-3.0-only, as the rest (ADR-011): `"license":
  "AGPL-3.0-only"`, the SPDX header on every file, `LICENSE` copied into the
  package tarball. An app that bundles client-core is a combined work under the
  AGPL; that is the licence's intended effect and needs no exception.
- **How it reaches an app repository.** Every release builds the package with
  `npm pack` and attaches the tarball (`mailroom-client-core-X.Y.Z.tgz`) and its
  SHA-512 integrity to the forge release. An app pins the tarball URL with its
  integrity in its lockfile. This needs no registry account and is exactly as
  reproducible as a registry. Publishing to the public npm registry as well is
  an operator decision (below).
  - npm cannot install a subdirectory of a git repository, so "pin by git tag"
    would mean the app clones the whole monorepo and builds the package itself.
    The release tarball gives the same pinning without that.
- **Version.** The package version is the release version, in lockstep: the
  tag `v2.0.0` builds `@mailroom/client-core@2.0.0`. One tag, one changelog, one
  release process, and "the tag plus the changelog say exactly what a version
  contains" (CLAUDE.md) holds for the package too. The cost is that a server-only
  release also publishes an unchanged package under a new version; that is
  harmless, and the changelog says when the package changed.
- **What moves.** Everything in `web/src/core` except the web-only modules moves
  to `packages/client-core/src` with its tests: `routes.ts` (hash routing, the
  web app's navigation), `oauth.ts` (the shape of the web callback's query
  string), `dragDrop.ts` (web drag gestures), `tokens/`, `supplyChain/` and
  `bundle/` (web build checks), and `userKeys.ts`'s `downloadArmoredKey` stay in
  `web/`. The move is `git mv` plus import rewrites, so history follows.

### 2. The public surface

The package exports these entry points (each a `package.json` `exports` path).
Anything not listed is internal and may change in any release.

| Entry point | Modules | What an app gets |
|---|---|---|
| `@mailroom/client-core` | `index.ts` (re-exports the four below) | The common case |
| `…/jmap` | `jmap/types`, `jmap/client`, `jmap/blobs` | Wire types, the JMAP transport (batches, result references, typed errors), blob and download helpers |
| `…/sync` | `session`, `sync`, `store`, `queue`, `actions`, `undo`, `sendQueue`, `views` | Session and `/changes` cursors, the sync engine, the normalised store with the optimistic overlay, the durable action queue, every mutation with reconcile and rollback, Undo, the send queue, the view model |
| `…/host` | `host` (new), `storage`, `offlineCache`, `offlineMirror` | The interfaces an app implements (below), the in-memory defaults, and the offline reading cache (ADR-059) |
| `…/mail` | `hostileText`, `senderAuth`, `senderWarnings`, `remoteAllows`, `pgpSignature`, `encryption`, `keyLifecycle`, `keyWarnings`, `keyImport`, `userKeys` (minus the download), `contacts`, `draftLineage`, `flowed`, `markdown`, `snippets`, `messageSource`, `headerState`, `junk`, `refile`, `snooze`, `needsCategory`, `categoryTabs`, `folderGroups`, `desk`, `ruleIdentity`, `ruleFromMessage`, `searchQuery`, `searchForm`, `searchSuggest`, `prefsLedger`, `writebackBanner` | The DOM-free product rules the web app already shares between screens: how hostile sender text is shown, what a signature state means, how search is parsed, what the desk shows |

The `…/mail` modules are exported because an app that reimplements "how a
spoofed sender is shown" or "what `keyChanged` means" would drift from the web
app on exactly the rules that protect users (spec §11). Their TypeScript
signatures are in the package's compatibility promise (§3.4) only where the
module's header says `@public`; the rest of `…/mail` is exported as
`@experimental` for v2.0 and may change in a MINOR release. Which `…/mail`
modules are `@public` at 2.0.0 is settled in increment 1 by what the first app
actually calls, not guessed now.

**Host interfaces** (`host.ts`). Each browser dependency in the Context table is
isolated behind one interface that an app implements. The web app passes the
browser implementation, which is what it does today in most cases.

| Interface | Replaces | Web implementation | Native implementation (illustrative; #5 chooses) |
|---|---|---|---|
| `KeyValueStorage` (unchanged: synchronous `getItem`/`setItem`/`removeItem`) | `localStorage`, and the direct read in `keyWarnings.ts` (which now takes the storage like every other module) | `window.localStorage` | A **synchronous and durable** store, such as an mmap-backed key-value store. See the note below. |
| `HttpTransport` (`fetch(url, init) → response`, the minimal subset the core uses) | `globalThis.fetch` | `fetch` | The platform's `fetch` |
| `AuthProvider` (new): `mode: "cookie" \| "bearer"`, `headers(): Promise<Record<string,string>>`, `onUnauthorized(): Promise<"retry" \| "signedOut">` | Hard-wired `credentials: "include"` | Cookie mode: `credentials: "include"`, no headers, `onUnauthorized` → signed out (today's behaviour, `JmapAuthError`) | Bearer mode: the ADR-061 access token; on a 401, refresh once (single-flight, ADR-061 §4) and retry the request once |
| `ServerOrigin` (new): the absolute origin every URL is resolved against | `DEFAULT_SESSION_URL` and `sameOriginSession` | The page origin (relative URLs, as today) | The user's server, from sign-in (#97) |
| `PushFactory` (unchanged signature) | `defaultPushFactory`'s `EventSource` | `EventSource` (cookie mode only) | A streaming-`fetch` or native SSE reader that sends the `AuthProvider`'s headers. The package ships `fetchEventStream(transport, auth)` for runtimes whose `fetch` can stream a response body. |
| `OfflineCacheBackend` = `IDBFactory \| null` (unchanged for v2.0) | IndexedDB | `window.indexedDB` | An IndexedDB-compatible implementation, or `null` to turn the reading cache off (ADR-059 already fails open) |
| `MirrorEnv` (unchanged) | `navigator.onLine`, `saveData`, visibility | `navigator`, `document.visibilityState` | Network and app-state APIs |
| `Random` (new, optional): `uuid(): string` | `globalThis.crypto` in `sendQueue.ts` | `crypto.randomUUID` | The platform CSPRNG. Without it the package falls back as today, and logs once that idempotency keys are weaker. |
| `BlobLike` (type only) | `Blob` as a return type | `Blob` | The runtime's `Blob`, or the bytes |

Two of these are deliberate limits, not finished designs:

- **Storage stays synchronous.** The store, the queue and the action layer
  (`store.ts`, 1,788 lines; `actions.ts`, 3,526; `sync.ts`, 2,230) read and write
  storage synchronously inside state transitions. Making the interface async
  would change their ordering guarantees, and the queue's durability is the
  property that stops an offline send from being lost (`sendQueue.ts:95-103`).
  So v2.0 keeps it synchronous and states the requirement: **a write must be
  durable when `setItem` returns.** An adapter that loads an async store into
  memory and writes behind does **not** meet it (a crash loses the last writes,
  which may be a queued send) and must not be used for the queue's keys. This is
  a constraint on #5's choice of stack, and the comment at `storage.ts:6` is
  corrected.
- **The reading cache stays IndexedDB-typed.** `offlineCache.ts` is built on
  IndexedDB transactions (its wipe-wins-every-race generation counter,
  `offlineCache.ts:168-170`). An abstract backend would be a rewrite of the part
  ADR-059 just made safe. An app either supplies an IndexedDB implementation or
  passes `null`. A storage-neutral backend is a separate decision once #5 has
  chosen its stack.

**`using` is computed, never static.** The client-core sends
`using = (the capabilities this client-core knows) ∩ (the session's advertised
capabilities)`, and a feature whose capability is absent is reported unavailable
through a typed `supports(urn, revision?)` call rather than failing at call time.
This is what lets a newer app talk to an older server (§3.5). The web build keeps
its own static list for the contract test (`client_contract_test.go` moves its
paths to `packages/client-core/src/jmap/`).

### 3. What "the stable API" is, and how it is versioned

#### 3.1 The contract

The stable API is:

1. **JMAP core and mail as Mailroom implements them**: the RFC 8620 and RFC 8621
   subset spec §13 lists, with its documented gaps
   (`internal/api/testdata/jmapclient-known-gaps.txt`). The RFCs are the contract
   for their semantics; Mailroom's deviations are listed in the extensions
   reference (§5) and are themselves part of the contract until fixed.
2. **Every `urn:mailroom:*` capability marked `stable`** (§3.3): its capability
   object, its methods, their arguments, results, errors and object properties.
3. **The HTTP surface**: the routes in `api.JMAPPaths()`
   (`internal/api/service.go:827-838`), their authentication (the cookie,
   ADR-048; API keys, ADR-042; first-party app tokens, ADR-061; `/mcp` is
   ADR-044's own contract and not part of this one) and status codes.
4. **The package's TypeScript surface**: the entry points in §2 and every symbol
   marked `@public`.

Not part of it: the web app's UI, any `@experimental` or `@internal` symbol, any
capability marked `experimental`, admin CLIs, and the database.

#### 3.2 Versioning: three layers, each with one job

- **The URN carries the incompatible version.** A breaking change to a
  capability is a **new URN**: `urn:mailroom:desk:v2`. The unsuffixed URN is v1.
  This is how JMAP itself versions capabilities (a capability's semantics are
  fixed by its URI), and it is the only scheme that lets one server serve old
  and new clients at once: each client declares in `using` which semantics it
  speaks, and the server can advertise both during the deprecation window.
  Discipline from spec §13 is unchanged: an extension never changes the meaning
  of a core method.
- **The capability object carries an additive revision.** Every Mailroom
  capability object gains `"revision": <integer>`, starting at 1 for each
  capability at 2.0.0, and incremented by every additive change (a new method,
  a new optional argument, a new property, a new enum value a client must
  tolerate). The extensions reference lists what each revision added. A client
  that needs a later addition checks `revision >= n`, which is why
  `supports(urn, revision?)` exists. JMAP has no method discovery, and calling a
  method to see whether it answers `unknownMethod` is not a design.
- **The package carries semver**, in lockstep with the release (§1). The
  package's own TypeScript surface follows the rules in §3.4.

A server-wide `urn:mailroom:server` capability with `{"version": "2.3.0"}` is
also advertised, for display and bug reports only. Clients must not branch on
it; the extensions reference says so.

#### 3.3 Stability tiers

Every Mailroom capability object gains `"stability": "stable" | "experimental"`.

- `stable`: the rules in §3.4 apply.
- `experimental`: may change incompatibly in a MINOR release, with a changelog
  entry. A client that uses one accepts that. A capability graduates to `stable`
  in a MINOR release, never back.

Increment 1 proposes the initial classification of all twenty-four capabilities
for the operator to confirm. The proposal's default is `stable` for everything
the web app has relied on for at least one MINOR release, and `experimental` for
anything still changing shape in the current release line.

#### 3.4 Compatibility rules

**Additive (MINOR, `revision` + 1):**

- a new capability, method, optional argument, result property or object
  property;
- a new value in an enum or a closed vocabulary that the reference marks
  "clients must tolerate unknown values" (every Mailroom vocabulary is marked so
  at 2.0.0, unless it says otherwise);
- a new set error type on an existing method, when the method already documents
  that unknown error types are treated as a generic failure;
- a looser limit (a larger maximum, a new accepted format);
- for the package: a new export, a new optional parameter, a new optional
  interface member with a default.

**Breaking (a new URN; removing the old one only in a MAJOR):**

- removing or renaming a method, argument, property or capability;
- changing a property's type, meaning, default or nullability;
- making an optional argument required;
- a stricter limit or validation that refuses requests that used to succeed;
- changing what an existing error means, or which state string a write advances;
- anything that makes `/changes` deltas differ for the same history (spec §13's
  hard invariant);
- for the package: removing or changing the type of a `@public` symbol, or
  adding a required member to a host interface.

Security fixes are the stated exception: a change that closes a vulnerability
may refuse requests that used to succeed, in any release, with the changelog
saying so.

**Deprecation.** A capability or method that is to be removed is first marked
in its capability object, `"deprecated": {"successor": "urn:mailroom:desk:v2",
"notBefore": "2027-09-01"}`, and in the reference and the changelog. It keeps
working, unchanged, until at least `notBefore` and is removed only in a MAJOR
release after that date. The proposed minimum window is six months and at least
one MINOR release in which the successor and the deprecated form are both
advertised; the length is an operator decision (below).

#### 3.5 How a client learns what the server supports

1. `GET /.well-known/jmap` or `/jmap/session`: the `capabilities` map is the
   complete list, each with `revision`, `stability` and any `deprecated`.
2. The client-core intersects it with what it knows (§2) and sends only that in
   `using`, so neither an older server nor a newer one refuses the request.
3. A newer client-core facing an older server sees a capability missing or a
   lower `revision`, and hides the feature. An older client-core facing a newer
   server ignores unknown capabilities and properties (it never declares them).
4. When a server stops advertising a URN that a client depends on and no
   successor it knows is advertised, `supports()` is false and the app says
   "this server is too new for this app; update the app". The package exports
   one function that makes this decision, so every app says it the same way.

### 4. What makes this v2.0.0

**Nothing in this ADR or ADR-061 breaks a client.** Every change is additive:

- the capability objects gain `revision`, `stability` and (later) `deprecated`
  properties, which RFC 8620 clients ignore;
- `urn:mailroom:server` is a new capability;
- first-party app tokens (ADR-061) are a new credential on existing routes;
  cookies and API keys behave as today;
- `SignedInDevice` gains properties (ADR-061 §5);
- the package is new; the web app's behaviour does not change.

A survey of the API found nothing marked deprecated to remove
(`grep -i deprecat internal/api/*.go` finds none).

**Is a MAJOR bump still justified?** Under strict semver a MAJOR is required
for an incompatible change and is merely permitted otherwise. The project's two
documents answer differently (Context): spec §16-17 make 2.x the line that
brings native apps, while `CHANGELOG.md:5-7` reserves a MAJOR for a breaking
change. The spec wins unless an ADR changes it, so this ADR presents both
readings and recommends one; the choice is listed for the operator.

- **For 2.0.0 (recommended).** 2.0 is the point at which the extensions acquire
  a compatibility promise. Before it, the twenty-four capabilities carried no
  versions and no rules, and the web client shipped with the server, so
  "breaking" had no outside consumer to break. From 2.0.0 the API has outside
  consumers (an app pinned to a client-core release, in another repository, on
  users' phones for months). That is the same boundary semver draws at 1.0.0:
  the moment a public API is declared. It is also what the spec's roadmap already
  says 2.x is, and the operator has already cut `release/v2.0`. The rule going
  forward is "a breaking change requires a MAJOR", not "a MAJOR requires a
  breaking change", and the `CHANGELOG.md` header sentence is reworded to say
  so. The release notes say plainly that nothing breaks.
- **Against (the alternative, argued).** The compatibility rules this ADR
  introduces use the MAJOR number as the signal that something broke. Spending
  that signal on a release where nothing broke weakens it on its first use, and
  any tool or person reading "2.0" will look for breaks that do not exist. On
  this reading the work ships as 1.108, 1.109 and so on, the spec's roadmap line
  for 2.x is amended by an ADR to "native apps arrive in the 1.x line", and 2.0
  is kept for the first real breaking change.

### 5. Documentation and tests

**Documentation.**

- `docs/openapi.yaml` keeps describing the HTTP surface: it gains the bearer
  scheme for first-party app tokens (ADR-061), corrects its description (the
  identity comes from the cookie, an API key or an app token), sets
  `info.version` to the release, and documents `revision`, `stability`,
  `deprecated` and `urn:mailroom:server` in the session schema. OpenAPI cannot
  describe JMAP methods (they all share `POST /jmap`), so it does not try to
  beyond what it already carries.
- **A JMAP extensions reference**, `docs/api/`, one page per capability: its
  URN, stability, current revision and a revision history, every method with
  its arguments, results, errors and an example request and response, every
  object property, and the closed vocabularies. Plus one page each for Mailroom's
  deviations from RFC 8620/8621, the compatibility rules (§3.4), and how to
  authenticate (cookie, API key, app token). The method schemas are JSON Schema
  files beside the pages (`docs/api/schema/<capability>.json`), so they are
  machine-readable as spec §13 promises.
- **Generated, then checked.** The reference is written by hand, but a test
  keeps it honest, in the style of `client_contract_test.go`: every method in the
  dispatcher's table must have a page entry and a schema, every capability in
  `capabilityObjects()` a page, and the `revision` on each page must equal the
  server's. A method added without documentation is a red build. That test is
  required (it guards the contract), unlike `openapi-lint`, which stays
  non-required and also lints the JSON Schemas.
- The package's own README documents the entry points and host interfaces, and
  `npm pack` includes the generated `.d.ts` files with their doc comments.

**The compatibility test (a new required job, `client-core-compat`).**

1. Build the package and `npm pack` it.
2. Install **the tarball** (not the workspace) into a fresh Node project in
   `packages/client-core/compat/`. Only the published entry points resolve, so
   the test sees exactly what an app sees. A negative control imports an
   internal path and asserts it fails to resolve.
3. Start the real server against the integration script's throwaway PostgreSQL
   (`scripts/integration-test.sh`), with synthetic mail, as the `jmap-client` job
   does.
4. Run a scenario suite with Node's `fetch`, `MemoryStorage` and the package's
   `fetchEventStream` push factory, in bearer mode once ADR-061's increment 1
   has landed (until then, the dev-auth path): connect, initial sync, a view
   query, read a thread, label, archive, move, an offline queue replayed after a
   simulated outage, a draft and a send that the test's SMTP sink receives,
   `/changes` after a change made by a second client, an event-stream state
   change, a blob upload and download, and `cannotCalculateChanges` recovery.
5. **The previous releases too.** The same suite runs the last released package
   of the previous MINOR and, once there is one, the last of the previous MAJOR,
   against the current server. That is the test of the promise that matters to
   an app on a phone: old clients keep working. A failure here is a breaking
   change, which either gets a new URN or is reverted.
6. Probe it (CLAUDE.md): remove a property the suite reads from the server's
   response, and confirm the job goes red; advertise an extra unknown capability
   from the server and confirm the old package still passes.

### 6. Increments

Each ships on its own and leaves the web app working.

1. **Workspace and move.** Root workspace, `packages/client-core` with its no-DOM
   `tsconfig`, the `git mv`, the web app importing the package, `exports` with
   the entry points, `keyWarnings.ts` taking its storage, `downloadArmoredKey`
   moved to `web/`, `client_contract_test.go` paths updated, the `web` CI job,
   the Dockerfile's web stage, the audit gate and the dependency-update config
   pointed at the root lockfile. The proposed stability classification and the
   list of `@public` `…/mail` modules go to the operator. No behaviour change;
   the web tests and the build are the check.
2. **Host interfaces.** `HttpTransport`, `AuthProvider` (cookie mode is the web
   default), `ServerOrigin`, `Random`, `fetchEventStream`, computed `using` and
   `supports()`. The web app passes the browser implementations; its behaviour is
   unchanged, and a test proves cookie mode sends no `Authorization` header.
3. **Versioned capabilities.** `revision`, `stability`, `urn:mailroom:server`
   in `capabilityObjects()`; the session schema in `openapi.yaml`; the
   `CHANGELOG.md` header reworded (or not, per the operator's decision on §4).
4. **Extensions reference** with the documentation test.
5. **`client-core-compat`** job, then the release tarball on every release
   (and the registry publish, if the operator chooses it).

## Implementation notes (increment 2)

- **A bearer token never leaves the configured origin.** Two layers, both
  fail closed. The session's URLs are accepted only as a path with exactly one
  leading "/" and no backslash, or as an absolute URL on exactly the configured
  origin; a scheme-relative `//host`, backslash forms, `scheme:host` with no
  `//`, a userinfo or look-alike host, whitespace and control characters are
  refused (an automated review found the first draft passed such URLs through).
  And `authorizedFetch` refuses, in bearer mode, any request whose URL is not on
  the origin, before the transport sees it, so the session check is not the only
  guard.
- **The pre-request refusal covers only unambiguous prefixes.** The client maps
  a method to its capability by the object before the slash only for groups
  where the server's table (`internal/api/capability.go`) maps every method of
  that prefix to one capability; each entry was checked against it. `Email/*`,
  `Contact/*`, `Area/*` and `Thread/*` span several capabilities and are left to
  the server. A standing capability the server does not advertise is dropped
  from `using` by the intersection.
- **A capability object with no `revision` reads as revision 1** until
  increment 3 adds the field.
- **`fetchEventStream`** reconnects after `retryMs` (3 s by default, as
  EventSource does), reads only `state` events, and needs the origin in bearer
  mode. It is exported from `…/sync` beside `defaultPushFactory`.
- **Headers in bearer mode** are normalised from a record, a list of pairs or a
  `Headers` object before the provider's headers are added.

## Implementation notes (increment 3)

- **The stability classification as built** (the rule decided in Q113: stable
  for what the web app has relied on for at least one MINOR release,
  experimental for what is still changing shape). Twenty-two capabilities are
  `stable`; every one shipped in releases from v0.6.0 to v1.102.0 and has
  changed only additively since. Two are `experimental`:
  `urn:mailroom:serverfilters` (v1.105.0, two releases old and still growing)
  and `urn:mailroom:desk` (the v2.5 milestone reworks it; stable now would push
  that rework onto a new URN). `urn:mailroom:server` is `stable`. The operator
  confirmed this classification (Q118, 2026-12-10). The table is
  `capabilityStability` in `internal/api/capability.go`, and a test refuses a
  `urn:mailroom:*` capability that is not in it.
- **Every Mailroom capability is at revision 1** at 2.0.0
  (`capabilityRevision` lists the exceptions; there are none yet).
  `revision` and `stability` are added after the session builder fills in the
  live objects (push, remote content, pgp, accounts), in both maps. The IETF
  capabilities carry neither.
- **`urn:mailroom:server`** reports `{"version"}` from the build
  (`main.version`), at the top level only, and gates no method.
- **The "too new / too old" decision** is `serverCompatibility(session,
  needs)` in `…/sync` (session.ts), with the two sentences every app shows
  (`SERVER_TOO_NEW`, `SERVER_TOO_OLD`). A need lists a capability and the
  successors the app knows; it is "too new" when the server advertises another
  version of the same capability, and "too old" when it advertises none or a
  lower revision.

## Implementation notes (increment 4)

- **The reference is `docs/api/`**: an index, the compatibility rules, how to
  authenticate, the deviations from the RFCs, and one page per
  `urn:mailroom:*` capability (25 with `urn:mailroom:server`), each with a JSON
  Schema file in `docs/api/schema/`.
- **`TestExtensionsReferenceMatchesServer`** holds it to the code both ways:
  every capability has a page whose stability and revision are the server's;
  every method a Mailroom capability gates has a section and an argument and
  response schema; nothing documents a method or capability the server lacks.
  Probes: removing one method's section, and changing a page's stability, each
  turn it red. It runs in the ordinary api unit tests, so it is required.
- **What writing it found**: `Thread/set` accepts `ifInState` and ignores it,
  and `ContactKey/set` has no state (issue #241, on the deviations page until
  fixed); `urn:mailroom:compose`'s capability object is empty although a
  comment says it carries the daily cap (the page follows the code).
- **Merging the v1.108 line in** will turn the test red for the methods that
  line adds (stuck changes, messages not imported) until their sections are
  written: that is the test working.

## Consequences

- An app in another repository gets the web client's sync engine, optimistic
  overlay, action queue and product rules, unmodified, with the compiler
  guaranteeing they touch no browser global.
- The web app and every app import the same package from the same release, so
  they cannot drift.
- The repository gains a root `package.json` and moves its lockfile. Every
  workflow, script and the Dockerfile stage that assumes `web/package-lock.json`
  changes once, in increment 1.
- Every Mailroom API change now answers two questions in review: is it additive,
  and is it documented. The documentation test and the compatibility job make
  both mechanical.
- The synchronous storage requirement constrains #5's choice of stack. It is
  stated now so that the choice is made knowingly.
- Old URNs may accumulate during deprecation windows. That cost is the price of
  not breaking phones that have not updated.

## Alternatives considered

- **A separate repository for client-core.** Rejected: protocol and client
  changes would stop being atomic, and the cross-language contract test would
  have to fetch another repository.
- **Keep the files in `web/src/core` and add a `package.json` there.** Least
  churn, but the web app's own `tsconfig` (with `DOM`) would still compile those
  files, so DOM-freedom would stay unenforced, and the deep imports would keep
  working.
- **`web/` as the workspace root, with `web/packages/client-core`.** Keeps the
  lockfile where it is. Rejected because it files the shared core under one of
  its consumers, which is the structure this ADR exists to undo.
- **Version only in the capability object** (`"version": 2`, no new URN). A
  property cannot let one server serve old and new semantics at once: the server
  would have to guess which a client wants. Kept only for additive revisions.
- **Version the whole API in the URL** (`/v2/jmap`). Not how JMAP works:
  capabilities are versioned independently, and a client declares the ones it
  speaks.
- **Independent semver for the package.** More precise for the TypeScript
  surface, but a second version line, second tag and second changelog in a
  project whose rule is that the tag says what a release contains.
- **An async `KeyValueStorage`.** The honest fix for AsyncStorage-style stores,
  but it changes the ordering guarantees of the store and queue across about
  7,500 lines. Deferred until #5 shows it is needed.

## Decisions for the operator (decided: Q113, 2026-12-08)

The operator accepted all 5 recommendations below as written. Each item records the
choice made; the alternatives are kept for the record.

1. **Is 2.0 a MAJOR bump?** Recommendation: yes, 2.0.0, as the release that
   declares the API stable and versioned and brings first-party app sign-in;
   reword `CHANGELOG.md`'s header to "a breaking change requires a MAJOR bump"
   (§4). Alternative: no; ship this work as 1.x minors, amend spec §17 by ADR so
   native apps belong to the 1.x line, and keep 2.0 for the first breaking
   change.
2. **Publish client-core to the public npm registry, or not.** Recommendation:
   not at 2.0.0; attach the `npm pack` tarball with its integrity to every
   release, which apps pin, and revisit once the first app ships. Alternatives:
   publish publicly to npm from 2.0.0 (easiest for third-party app authors; needs
   a registry account and a scope name, which must not identify the operator);
   or a private registry (only useful if the apps' repository is private).
3. **The package name and scope.** Recommendation: a neutral project scope,
   such as `@mailroom/client-core`, if it is available on whichever registry is
   chosen. Alternative: unscoped `mailroom-client-core`.
4. **The deprecation window.** Recommendation: at least six months and at least
   one MINOR release with both forms advertised, removal only in a MAJOR.
   Alternatives: twelve months (kinder to rarely updated phones, more old URNs to
   carry); or "until the next MAJOR", however long that is.
5. **The initial stability classification.** Recommendation: confirm the
   list proposed in increment 1, using the default in §3.3. Alternative: mark
   everything `stable` at 2.0.0, which is simpler and makes every later change
   to a young capability a new URN.

## References

Spec §10, §12, §13, §16, §17 · RFC 8620 (§2 Session, §3.3 `using`, §3.6.1
`unknownCapability`, §7.3 EventSource), RFC 8621 · Semantic Versioning 2.0.0 ·
ADR-002, ADR-011, ADR-012, ADR-042, ADR-048, ADR-059, ADR-061 ·
`web/src/core/index.ts`, `storage.ts`, `keyWarnings.ts`, `offlineCache.ts`,
`offlineMirror.ts`, `sendQueue.ts`, `sync.ts`, `session.ts`, `userKeys.ts`,
`jmap/client.ts`, `jmap/types.ts` · `web/package.json`, `web/tsconfig.json` ·
`internal/api/capability.go`, `internal/api/service.go`,
`internal/api/client_contract_test.go`,
`internal/api/testdata/jmapclient-known-gaps.txt` · `docs/openapi.yaml`,
`.github/workflows/ci.yml` (`web`, `openapi-lint`, `jmap-client`) ·
`CHANGELOG.md` · issues #96, #5
