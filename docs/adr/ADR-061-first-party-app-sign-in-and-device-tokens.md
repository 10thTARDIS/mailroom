# ADR-061: First-party app sign-in — a device is a session whose credential is a rotating token pair

**Status:** Accepted (v2.0; operator decision Q114, 2026-12-08:
every recommendation below accepted; #94). Prerequisite for the native apps (#5).
Security-critical: it adds the first bearer credential with a person's
authority. Builds on ADR-048 (server-side sessions, renewal, signed-in devices)
and ADR-050 (Mailroom's own OAuth authorization server), and widens neither
ADR-042's agent powers nor ADR-050's `/mcp`-only audience. Companion to ADR-060.
Push for native apps is #95 and server discovery and app signing are #97; this
ADR leaves room for both and decides neither. Revised after an independent
security review of the first draft; §1 step 4, §4's refresh and code
transactions, §6a's deny-by-default rule and §8's added controls are the
substantive changes it caused. The choices marked as the operator's are listed
at the end and are not decided here.

## Context

A native app has to call Mailroom's API as its user, offline-first, for months
at a time. None of today's three credentials fits.

- **Browser sessions** (ADR-048) are an HttpOnly cookie, `SameSite=Lax`, looked
  up per request by `app.session_for_token` (`db/schema.sql:4682-4695`) and
  renewed against the sign-in provider every 15 minutes of use. An app does not
  run in the browser that holds the cookie.
- **API keys** (ADR-042) are agent credentials. A request that presents one
  carries `apiKeyIDContextKey` (`internal/auth/bearer.go:125-133`, set at
  `:342`), and from there every request is an agent's: `keyPolicyGate` limits it
  to `POST /jmap`, `GET /jmap/session`, `GET /.well-known/jmap` and `/mcp`
  (`keyPathAllowed`, `internal/api/agent_gate.go:131-141`), the scope table
  refuses any method without a line, and downloads, uploads, previews, the image
  proxy and the event stream answer 403 (ADR-042 §2).
- **OAuth tokens for AI tools** (ADR-050) are an `api_keys` row of
  `kind = 'oauth'`; their access tokens (`mra_`) are accepted only on `/mcp`
  (`bearer.go:309-318`: `audienceOK = r.URL.Path == g.OAuthPath`). They are the
  same agent principal as a key.

The API's authority model today is **binary**. `principalFrom(ctx)` is either a
key's enforced policy or nil, and nil means "a session" with a person's full
authority: `invoke` runs the method directly (`agent_gate.go:200-210`),
`sessionOnlyGuard` passes (`internal/api/agent_keys.go:94-99`), `pendingSet`
passes (`internal/api/agent_pending.go:624-627`), and `keyPolicyGate` lets the
request through untouched (`agent_gate.go:145-151`). Any new credential that sets
a user id without setting a key id **inherits a browser session's whole authority
by default**, including every method ADR-042 marks session-only. That is the
central hazard this ADR closes deliberately.

More facts about the current code shape the design:

- Code that needs "the current session" reads `auth.SessionFromContext`: the
  devices list (`internal/api/devices.go:98`, where "no session" is taken to mean
  dev-auth), push registration (`internal/api/push.go:291`) and the event stream
  (`internal/api/eventsource.go:184-208`, which re-checks the session every
  `streamRecheckInterval`, 30 s, `devices.go:342`). Use is recorded by
  `SessionStore.Touch` from the cookie middleware only
  (`internal/auth/session.go:81-82`, `:316-318`).
- **The login callback always mints a new browser session**, and revokes the
  session the request presented as `replaced` (`internal/auth/callback.go:148-193`,
  the anti-fixation rule). A provider round trip routed through it would sign
  out the browser that is approving the app.
- **ADR-050's token endpoint consumes before it verifies.** `oauth_code_consume`
  stamps `used_at` on first presentation (`db/schema.sql:3307-3330`), and only
  afterwards does `codeGrant` compare the client, redirect URI and PKCE verifier
  (`internal/oauthserver/token.go:150-175`). `oauth_refresh_consume` stamps the
  refresh token used (`db/schema.sql:3339-3361`) in one transaction, and
  `refreshGrant` issues the next pair in a second one (`token.go:239-280`). A
  server fault between the two leaves a used token and no new pair, so the
  client's retry reads as reuse. These shapes are survivable for an agent grant
  (the grant outlives its family, ADR-050 §3) and fatal for a device (the family
  is the device). This ADR does not copy them (§4); ADR-050's own endpoint should
  get the same fixes, as a separate issue.
- ADR-050's `oauth_tokens_owner` and `oauth_codes_owner` policies are
  `FOR ALL TO mailroom_owner USING (true)` (`db/schema.sql:3038-3040`,
  `:3110-3112`), not the narrow `api_keys_token_lookup` pattern
  (`:2951-2953`). The device tables do not copy that either (§3).
- ADR-050's authorization server refuses private-use URI schemes
  (`internal/oauthserver/redirect.go:12-14`; `ValidateRedirectURI` also requires
  a host) and accepts only `resource = /mcp` (`authorize.go:106-108`,
  `token.go:147-148`). Its resolver `app.oauth_access_for_token`
  (`db/schema.sql:3174-3193`) does not read the token's `resource`; the audience
  is enforced only by the bearer gate's path check.
- The per-user rate limiter keys a key's requests on the key and everything else
  on the user (`internal/api/ratelimit.go:172-176`).
- ADR-048 §4: a session whose provider issued no refresh token lasts 12 hours
  from sign-in.

## Decision

### 1. The flow

Authorization code with PKCE (RFC 7636, `S256` only) in the system browser
(RFC 8252), through ADR-050's authorization server, using the deployment's
normal sign-in.

1. The app opens the system browser's authentication session (not an embedded
   web view) at `GET /oauth/authorize` with `response_type=code`, its
   `client_id` (a first-party client, §2), a `redirect_uri` it registered, a
   fresh `code_challenge`, `state`, `resource=<issuer>/jmap`, and optionally
   `device_name` and `platform`.
2. `/oauth/authorize` is session-gated as today. A signed-out browser goes
   through the normal OIDC sign-in and back to the same request
   (`auth.WithUnauthenticatedRedirect`, `internal/auth/middleware.go:43-80`).
   That ordinary sign-in creates the browser's session, as any sign-in does.
3. The handler resolves the client. **The client's class decides the branch
   before anything else is stored.** A first-party client takes the app branch;
   any other client takes ADR-050's agent branch, unchanged. The request is
   stored server-side (`app.oauth_requests`, user-bound, 10 minutes) with
   `client_class = 'app'`, the resource `<issuer>/jmap`, and
   `provider_checked_at = NULL`.
4. **A device-specific provider round trip, with its own flow state.** The
   handler sends the browser through the OIDC provider once more, using a
   **separate flow-state kind, `device`**, in the signed state cookie
   (`internal/auth/login.go` `flowState` gains a kind and the request id), with
   its own `state`, `nonce` and PKCE verifier. The callback recognises the kind
   and takes a **separate branch** that:
   - verifies `state`, the ID token (signature, `iss`, `aud`, expiry) and its
     `nonce`, as at login;
   - requires the ID token's `sub` to equal the subject of the user who owns the
     request row (and of the browser session presenting it);
   - seals the provider's refresh and ID tokens onto the request row under the
     user's key (ADR-048 §2's sealing, with the request id as associated data),
     and sets `provider_checked_at`;
   - **never creates, replaces, revokes or re-issues a browser session or its
     cookie**, and redirects back to the consent page for the request.

   With the provider's session open this round trip is silent. It gives the
   device its **own** provider refresh token, so the device renews and is
   re-checked exactly as a browser session is (§4), and it never shares a
   single-use provider token with the approving browser (ADR-048 §4).
5. The consent page (ADR-050 §5's rules: a same-origin POST behind `CSRFGuard`,
   `frame-ancestors 'none'`, a single-use request id bound to the signed-in
   user) shows the app's verified name and host, the device name marked "name
   given by the app", and: "This app will be signed in as you on this device,
   with access to your mail, until you sign it out." There is no scope choice.
   Consent is **always** shown, never skipped because the user approved the same
   app on another device. Every client-supplied string (client name, device
   name) is cleaned (control, directional and invisible format characters
   removed, ADR-050 §4) and rendered as text, here, in the devices list and in
   alerts.
6. **Approve refuses a request whose `provider_checked_at` is NULL** (the round
   trip did not complete). On success it marks the request approved, writes the
   audit row, and redirects to the app's `redirect_uri` with a single-use code
   (60 s, hashed, bound to the client, redirect URI, challenge, resource, request
   and user), `state` and `iss` (RFC 9207). **No device exists yet**: it is
   created when the code is redeemed (§3). Deny redirects with `access_denied`.
7. The app checks `state` and that `iss` is the issuer it started with (a
   multi-server app must, to defeat mix-up between servers), then calls
   `POST /oauth/token` with `grant_type=authorization_code`, the code, its
   `client_id`, the `redirect_uri` and the `code_verifier`. It receives a device
   access token and a device refresh token (§4).
8. **A request that is never redeemed** (denied, abandoned, or its code expired)
   has its sealed provider refresh token revoked at the provider (RFC 7009,
   through the same revoker ADR-048 §6 uses) and erased when the sweep removes
   the request, so no provider credential is left behind without a device.

### 2. Which apps qualify: the first-party client list

A client is first-party **only because the operator's configuration says so**.
Nothing a client says about itself can make it one.

- `MAILROOM_APP_CLIENTS` is a list of Client ID Metadata Document URLs (https,
  with a path). Each document is fetched as ADR-050 §4 fetches one: through
  `internal/egress`, SSRF-guarded, **with TLS certificate verification required
  (no override)**, 5 s, 16 KiB, `client_id` equal to the URL. A first-party
  document must also have `application_type: "native"`,
  `token_endpoint_auth_method` absent or `"none"`, a `client_name`, and
  `redirect_uris` that pass the rules below. A document that fails is refused on
  Mailroom's own error page.
- **Listing a URL is a standing delegation** to whoever controls that host, so:
  - first-party documents are re-fetched at least **hourly** (the cache is
    clamped to at most 1 hour, not ADR-050's 24);
  - a change to a listed document's `redirect_uris`, `client_name` or
    `application_type` is logged at WARN and recorded as an operator-visible
    Activity entry (ADR-053), with the old and new values;
  - an entry may carry a pin, `<url>#sha256=<hex>`, the SHA-256 of the
    document's sorted, newline-joined `redirect_uris`; a document whose redirect
    URIs no longer match the pin is refused until the operator updates it.
- **One document per platform build** (for example
  `https://apps.example.com/mailroom/ios.json` and `…/android.json`). No vendor
  is named in the code; the default value of the list is an operator decision.
- **A self-hoster's own build** publishes its own document on its own https
  host, with its own claimed-link association files and landing page (below),
  and the operator adds that URL to the list.
- **Redirect URIs for first-party clients** (ADR-050's agent rules stay as they
  are):
  - **Claimed https URLs** (iOS Universal Links, Android App Links) whose host is
    the document's host, matched exactly. This is the required form for a
    published build, subject to the platform floor (below).
    **The impersonation control is the operating system's link delivery, not the
    consent screen**: the OS delivers such a redirect only to the app the host's
    association file names. When it does not (the app is not installed, the
    association is not yet verified, the user opened the link elsewhere), the
    browser loads the URL from the document host itself, carrying the code. So
    the redirect path on that host **must** serve a static page with
    `Referrer-Policy: no-referrer`, no third-party script or resource, script
    that removes the query from the address bar on load, and server logging
    configured not to record the query string. The page says "Open this in the
    Mailroom app". This is stated in the app-publisher documentation (#97) and is
    a condition of listing a document.
  - **Private-use schemes** (RFC 8252 §7.1), accepted **only** for a client the
    operator opts in (`MAILROOM_APP_CLIENTS_ALLOW_CUSTOM_SCHEME=<client_id>,…`).
    The exact form: the scheme is the document host's labels reversed, exactly
    (`apps.example.com` → `com.example.apps`), lowercase; followed by `:/` and a
    path (a single slash, no authority, e.g. `com.example.apps:/oauth/callback`);
    no query, no fragment; matched exactly, byte for byte, with no loopback-style
    port leniency. `ValidateRedirectURI` keeps refusing these for agent clients;
    a separate validator applies to opted-in first-party clients only.
  - **Loopback** redirects are refused for first-party clients (a desktop client,
    spec §17's 3.x, decides its own rule later).
- **Platform floor.** On iOS, an `ASWebAuthenticationSession` that completes on a
  claimed https callback needs iOS 17.4 or later (as we understand the platform
  API; #5 confirms it). Earlier iOS versions can complete only on a custom scheme,
  which any app can claim. Whether published builds require iOS 17.4, or accept a
  custom scheme on older iOS with compensating controls, is an operator decision
  (below). Whether Android App Links impose a comparable floor for the versions
  #5 targets is to be confirmed in #5.
- **A client is in exactly one class.** A `client_id` on the list resolves only
  as first-party: it never reaches ADR-050's agent consent, and a manual or DCR
  registration can never be first-party (it has no document URL to list). If the
  operator lists a client that already holds agent grants, those keep their agent
  powers on `/mcp` only and gain nothing: device tokens come only from the device
  table (§3).
- The class is fixed when the request is stored, copied onto the code, and
  **re-checked at redemption**: a code whose client was removed from the list in
  the meantime is `invalid_grant`.

`MAILROOM_APP_SIGNIN=off` turns the app branch off (the routes answer as for an
unknown client; existing devices keep working until revoked, as ADR-050's switch
does for grants). The branch also needs ADR-050's surface to be on.

### 3. The device

**A device is a row in `app.sessions` with `kind = 'app'`.** A device is a
session whose credential is a token pair instead of a cookie, so the signed-in
devices list, sign-out, push cleanup, stream closing, the sweep and the renewal
of ADR-048 apply to it with no second implementation.

**Created at redemption, never at consent.** The successful code redemption (§4)
creates the session row, moves the sealed provider tokens from the request row to
it in the same transaction (`last_checked_at = provider_checked_at`), and inserts
the first token pair. An approved but unredeemed request produces no listed
device.

Expand migration (ADR-008):

- `app.sessions.kind text NOT NULL DEFAULT 'browser'` (`'browser' | 'app'`).
- `token_hash` becomes nullable, with
  `CHECK ((kind = 'browser') = (token_hash IS NOT NULL))`.
- `client_id`, `client_name`, `client_host`, `device_name` (cleaned, 100
  characters), `platform` (a closed set): NULL for browser rows, required for app
  rows (CHECK).
- `revoked_reason` gains `refresh_reuse` and `code_replay`.
- `app.session_for_token` gains `AND s.kind = 'browser'`.
- **"Expired" for an app row:** its newest refresh token is expired or revoked.
  The devices list shows such a row as expired, every request and refresh is
  refused (the definers check it), and the sweep removes it on ADR-048's
  schedule.

New table **`app.device_tokens`** (user_id-led, FORCE RLS, the usual isolation
policy for `mailroom_app`): `id`, `user_id`, `session_id` (FK, `ON DELETE
CASCADE`), `kind` (`access | refresh`), `token_hash` (SHA-256, unique),
`expires_at`, `used_at` (refresh only), `attempt_id` and `retry_ct` (refresh
only, §4), `revoked_at`, `created_at`. Tokens are opaque, 256 random bits,
lowercase base32, with their own prefixes: **`mrd_`** (device access) and
**`mrdr_`** (device refresh), distinct from `mr_`, `mra_` and `mrr_` and from each
other as prefixes. Hash only, shown once, never logged (ADR-042 §1).

**Resolution.** A SECURITY DEFINER **`app.device_access_for_token(hash)`**
returns `(user_id, session_id)` only for an access token that is unrevoked and
unexpired, whose session row has `kind = 'app'`, is unrevoked and not expired,
and whose user is neither disabled nor deleted.

**Owner policies are narrow** (the `api_keys_token_lookup` pattern, not
ADR-050's `USING (true)`):

- a `SELECT` policy for `mailroom_owner` on `app.device_tokens` that repeats
  `device_access_for_token`'s predicate on the token's own columns;
- for the refresh and code definers (§4): `SELECT` and `UPDATE` policies limited
  to `kind = 'refresh' AND revoked_at IS NULL`, and an `INSERT` policy for the
  new pair only for a session row of `kind = 'app'`;
- for revocation: an `UPDATE` policy limited to setting `revoked_at`;
- for the sweep: `SELECT` and `DELETE` policies mirroring its own predicate
  (ADR-048 §2: without the `SELECT` policy the `DELETE` silently matches nothing).

Each policy is in the required negative suite.

### 4. Lifetimes, rotation and renewal

- **Access token: 1 hour**, as ADR-050. Revocation does not depend on it (every
  request is looked up, §5). The first draft's 15 minutes tied the provider
  re-check to the access TTL; that coupling multiplied refreshes, and with them
  the chance of a lost refresh response, for no revocation benefit.
- **Provider re-check: on use, every 15 minutes, as for a browser.** A device
  request whose session's `last_checked_at` is older than 15 minutes runs
  ADR-048 §4 and §4a on the device row before it is served (single-flight,
  per-session advisory lock, three phases, the 12-hour outage allowance), on the
  access path exactly as the cookie middleware does. A provider refusal revokes
  the device (`refused`).
- **Refresh token: rotated on every use** (OAuth 2.1 §4.3.1). Each expires 30
  days after it was issued. No absolute cap; a device lasts until it is signed
  out, refused by the provider, or idle for 30 days.
- **One refresh, one transaction.** The refresh grant runs as one transaction
  that either completes or leaves everything as it was:
  1. `SELECT … FOR UPDATE` the refresh token row by hash, **without** stamping
     `used_at`. Unknown or revoked: `invalid_grant`. Already used: the retry rule
     below, else reuse. Expired, or the device revoked or expired:
     `invalid_grant`.
  2. If the device's `last_checked_at` is older than 15 minutes, ADR-048 §4
     phase A runs under the session's advisory lock. A provider **refusal**
     revokes the device and answers `invalid_grant`. A **transient** failure
     past the outage allowance commits nothing and answers
     `temporarily_unavailable` (503): **the refresh token stays unused and
     redeemable**. Within the allowance it proceeds.
  3. On success, in the same transaction: set `used_at` and `attempt_id` on the
     presented token, insert the new pair, stamp `last_checked_at` when the
     provider confirmed, and touch the device.
- **Idempotent retry instead of a grace window.** The app sends a random
  `attempt_id` with every refresh request and reuses it when it retries that
  request. The server keeps the new pair, sealed under the user's key, in
  `retry_ct` on the consumed token for 60 seconds. A used refresh token presented
  again **with the same `attempt_id` within 60 seconds, while the pair it
  produced is still unused**, gets the same pair back. Anything else is reuse.
  `retry_ct` is erased at 60 seconds by the sweep, and as soon as the new refresh
  token is used.
- **Reuse revokes the whole device.** In one transaction the session row is
  revoked (`refresh_reuse`) with every token of the device; then, as ADR-048 §6
  does for a sign-out, the device's provider refresh token is revoked, its push
  registrations are deleted and its streams close at the next re-check. An audit
  row, an Activity entry (ADR-053) and the security alert (§5) follow. The family
  is the device, so there is nothing above it to keep. The metric is split:
  reuse from the same client address within 60 seconds of the original use (most
  likely a client bug or a lost response) and every other reuse (likely theft).
  Both revoke; the split tells the operator which one is happening.
- **The client's side.** The client-core refreshes single-flight in-process
  (ADR-060 §2 `AuthProvider`). **App extensions never refresh**: a notification
  extension or widget uses the current access token from the shared secure
  store, and if it has expired it shows content-free text ("New mail") and leaves
  the refresh to the main app. iOS extensions run in separate processes and
  cannot share one in-process refresher.
- **Codes are verified before they are burned.** The code grant locks the code
  row `FOR UPDATE`, checks expiry, client, redirect URI, resource and the PKCE
  verifier (the definer compares `S256(verifier)` with the stored challenge), and
  only then stamps `used_at`, creates the device and issues the pair, all in one
  transaction. A failed check charges the token endpoint's failure limiter
  (ADR-050 §6) and **leaves the code live** for the rightful app. A replay is a
  second presentation **after a successful redemption**; it revokes the device
  that redemption created (`code_replay`).
- **What the app treats as "this device is signed out"** (§5) is exactly an
  `invalid_grant` from the refresh grant, or its own revoke. `invalid_grant` is
  returned for: an unknown, revoked or expired refresh token; reuse; a revoked or
  expired device; a disabled or deleted user; a provider refusal. A 401 from a
  resource route is not that signal (the bearer gate's 401 is uniform, and an
  expired access token gets one): the app refreshes, and only the refresh's
  answer decides. A 5xx, `temporarily_unavailable`, `rateLimited` or a network
  failure never signs the app out.
- `POST /oauth/revoke` accepts `mrd_` and `mrdr_` tokens; revoking a refresh
  token signs the device out (the app's own "Sign out").
- A provider that issues no refresh token gives a device that lasts 12 hours
  (ADR-048 §4's rule), and the startup log says app sign-in needs
  `offline_access`.

### 5. Signed-in devices and immediate revocation

- Each install is one row, so it appears under **Signed-in devices** with no new
  list. `SignedInDevice/get` gains properties (additive, ADR-060 §3.4): `kind`
  (`browser | app`), `expired`, and for apps `clientName`, `clientHost` (the
  verified document host), `deviceName` (shown as given by the app) and
  `platform`.
- **The device path records use.** The device branch calls `SessionStore.Touch`
  (at most once a minute, as the cookie path does, `session.go:316-318`), so
  `lastSeenAt` and `lastAddr` are true, and the request carries the device's
  `SessionRef` (`Kind = app`) so `isCurrent` works.
- **Ending a device** (`SignedInDevice/set destroy`) does what it does for a
  browser (ADR-048 §6) and also revokes the device's tokens. Under dev-auth,
  where ADR-048 makes `destroy` a no-op, destroying an **app** row works (§9).
- **"Immediately" is per-request introspection, not a revocation list.** Every
  request with a device token runs `app.device_access_for_token`, which refuses a
  revoked or expired device, so a device that was signed out is refused on its
  **very next request**, whatever its access token's expiry; the next refresh is
  `invalid_grant`. An open event stream closes at its next re-check (at most
  `streamRecheckInterval`, 30 s), the one place where "immediately" means
  "within 30 seconds", as it already does for browsers. Native push registrations
  (#95) are tied to the session row and deleted with it.
- **Wiping the device's local data.** The app performs ADR-059's terminal wipe
  only on the signal defined in §4 (`invalid_grant` from the refresh grant, or
  its own revoke), never on a 401 alone, a 5xx or a network failure. What the
  server cannot do is erase mail cached on a device that stays offline; that is a
  stated residual risk (§7).
- **Telling the user.** A new device, a refresh reuse and a provider refusal
  each produce an Activity entry and a push to the user's other devices. When the
  new or compromised device is the user's only one, a push reaches nobody, so an
  email to the user's own address is also recommended (operator decision 5).

### 6. Where device tokens are accepted, and the exact check

**Accepted** (the routes an app needs): `POST /jmap`, `GET /jmap/session`,
`GET /.well-known/jmap`, `GET /jmap/download/…`, `POST /jmap/upload/…`,
`GET /jmap/preview/…`, `GET /jmap/proxy/…` and `GET /jmap/eventsource/…`
(push registration is a JMAP method on `POST /jmap`).

**Never accepted:** `/mcp`, every browser route (including `/oauth/authorize`,
the consent POST and `/auth/logout`), the OAuth endpoints as a bearer
credential, and anything new unless added to the device route list on purpose.
A token in a query string (`access_token=`, RFC 6750 §2.3) is not read anywhere;
the event stream and downloads take the header like every other request
(ADR-060 §2 `fetchEventStream`). A request with a session cookie **and** a device
token is the uniform 401 (ADR-042 §2's rule, unchanged).

**How the server tells the three credentials apart.** One principal per request,
decided once, from the database, never from anything the client asserts:

1. **The prefix chooses the resolver; the resolver's table and predicate decide
   validity.** In `auth.BearerGate.Wrap`, `mr_` resolves through
   `app.api_key_for_token`, `mra_` through `app.oauth_access_for_token`, `mrd_`
   through `app.device_access_for_token`, and `mrr_`/`mrdr_` are refused as
   bearer credentials. A token whose hash is in one table is not in another, so a
   prefix that lies resolves nothing. Exactly one lookup runs for every presented
   credential, and every refusal is the gate's existing uniform 401.
2. **Each principal kind has its own route predicate in the gate.** Key: today's
   behaviour. OAuth agent token: `r.URL.Path == "/mcp"` (unchanged). Device:
   `devicePathAllowed(r)`, the accepted list above, which **does not contain
   `/mcp`**. A token on a route outside its kind's predicate is the uniform 401.
3. **The context carries a typed principal** set only by the gate:
   `auth.Principal{Kind: Session | APIKey | AppDevice, UserID, KeyID, SessionRef}`.
   An `AppDevice` principal has a `SessionRef` (`Kind = app`) and **never** a key
   id; a key principal never a session. `APIKeyIDFromContext` keeps meaning "this
   request is an agent's" (`bearer.go:127-133`).

**Where it is enforced** (each is a separate layer, each with a removal test):

| Layer | File | Check |
|---|---|---|
| Bearer gate | `internal/auth/bearer.go` | Prefix → resolver; the principal's route predicate (device: never `/mcp`); cookie plus bearer refused |
| Principal gate (new, outermost in the API handler) | `internal/api` | Refuses a context with both a key id and an app session, and a device principal on `/mcp`, with the uniform 401; fails closed on an unknown kind |
| Key policy gate | `internal/api/agent_gate.go:145` | Unchanged: keys and OAuth agent tokens reach only `keyPathAllowed`; a device is not a key and is not widened into one |
| MCP bridge | `internal/api/mcp_bridge.go:64-81` | `keyContext` and `Call` already refuse a request without a key policy (`errMCPNeedsKey`, `:78`, `:81`); gains an explicit device refusal so the reason is stated, not incidental |
| Dispatcher | `internal/api/agent_gate.go:200` (`invoke`) | Switches on the kind. Key: `runKeyCall` (unchanged). Device: the method's device decision (§6a), then the session path. Session: as today |
| Method-level guards | `internal/api/agent_keys.go:94` (`sessionOnlyGuard`), `agent_pending.go:624` (`pendingSet`), and every other handler-level `principalFrom` check | Read the principal kind and apply the same device decision, so a path that reaches a handler without `invoke` cannot skip it |
| Rate limiter | `internal/api/ratelimit.go:172` | A device's requests are limited per session id (its own bucket, sized as a session's), so one device cannot exhaust the allowance of the user's other devices |
| Authorization server | `internal/oauthserver` | Class from the operator's list, fixed on the request and the code, re-checked at redemption; a first-party client with `resource=/mcp`, or an agent client with `resource=<issuer>/jmap`, is `invalid_target`; `mrr_` with a first-party `client_id`, or `mrdr_` with any other, is `invalid_grant` |
| Database | `db/schema.sql` | Separate token tables and definers; `session_for_token` only for `kind = 'browser'`; `device_access_for_token` only for `kind = 'app'`; narrow owner policies (§3) |

A test greps `internal/api` for any registered method handler that calls another
registered method's function directly rather than through `invoke`. The one
existing case, the approved-hold path (`agent_pending.go:801-806`), runs under the
key's principal through `runKeyCall` and is the listed exception.

#### 6a. What a device may do: deny by default for everything ADR-042 keeps from agents

The scope table in `internal/api/agent_scopes.go` gains a device decision on
every line, and the walking test that requires every method to have a key line
(ADR-042 §3) also requires it:

- **Every `sessionOnly` line is `device: deny` unless it carries an explicit
  `deviceAllow(reason)`.** Every `notForKeys` line needs an explicit decision
  too. A method added without one is a red build.
- A denied method answers a typed method error, `browserRequired` ("Do this in
  Mailroom in a browser"), so the app can say so rather than fail obscurely.
- **The increment-1 allow list** (everything else on a `sessionOnly` line is
  denied):
  - reads the app needs: `Account/get`, `Account/query`, `Account/changes`,
    `Account/getHealth`, `PendingAction/get`, `Activity/list`, `UserKey/get`,
    and the `notForKeys` reads `ContactKey/get`, `ContactKey/history`,
    `RecipientKey/lookup`, `OutOfOffice/get`, `ServerFilters/get` and
    `Blob/previewText`;
  - `SignedInDevice/get`, and `SignedInDevice/set` **destroying only the current
    device** (a device signing itself out); destroying another session or
    `*others*` is denied;
  - `Mailbox/set`, `Rule/set`, `Rule/apply`, `Triage/set`, `Triage/open` and
    `Email/replyToInvite` (organising and replying to mail, which the app exists
    to do).
  - **Added 2026-12-12 (operator decision, Q122):** the account upkeep methods
    v1.108 added after this list was written: `Account/syncNow` (checking for
    new mail now, at most once a minute per account) and
    `Account/retryStuckChanges`, `Account/dismissStuckChanges`,
    `Account/retryImportFailures`, `Account/dismissImportFailures` (what the
    health panel offers). They act only on the user's own accounts, mint no
    credential and leave nothing behind the device's sign-out; dismissing
    gives up a pending change or stops retrying a message, and never deletes
    mail.
- **Denied in increment 1**, so a stolen phone cannot persist, exfiltrate or lock
  the owner out: `ApiKey/*`, `OAuthClient/*`, `OAuthFamily/set`,
  `PendingAction/set` (approving an agent's held send or delete), `UserKey/*`
  except `get`, `ContactKey/decide|import|set`, `Identity/set`, `Account/set`,
  `Account/oauthStart`, `Account/oauthDisconnect`, `OutOfOffice/set`,
  `ServerFilters/set` (a server-side forward or auto-reply would outlive the
  device), `Email/releaseAttachment` (quarantine bypass),
  `WebPushSubscription/*` (browser-only; native push is its own method),
  `Setup/apply`, `Setup/undo`, and signing out other devices.
- **App-only methods** (`deviceOnly`), the first being #95's native push
  registration, are refused to keys and OAuth agent tokens (no key line) and to
  browser sessions.
- Moving any method from deny to allow later is an operator decision and a
  one-line change with its reason.

### 7. Threats and mitigations

| Threat | Mitigation | Residual risk |
|---|---|---|
| **Stolen refresh token** | Rotation with reuse detection that revokes the whole device and alerts the user (§4, §5); hashed at rest; client requirement: platform secure storage excluded from backups; provider re-check every 15 minutes of use; 30-day idle expiry | A thief who uses it before the app does, while the app stays offline, holds the device until the user signs it out or the app's next refresh trips reuse. DPoP (RFC 9449) would close this; timing is an operator decision |
| **Malicious app impersonating the official one** | First-party only by the operator's list (§2); the OS's claimed-link delivery is the control (a look-alike app cannot receive the code); pins, hourly re-fetch and change alerts on listed documents; the static landing page when the OS does not deliver; consent always shown; new-device alerts | A custom-scheme build (development, or older iOS if the operator allows it) can be impersonated by any app that claims the scheme; the consent screen does not prevent that |
| **Token replay** | TLS only, certificate verification required on document fetches; opaque hashed tokens looked up per request; never in URLs or logs; cookie plus bearer refused; PKCE; codes single-use, 60 s, verified before burning | Replay of a live access token within its hour by someone who has it, until the device is signed out |
| **Confused deputy between agent and app tokens** | Separate prefixes, tables, definers and narrow owner policies; class from the operator's list only; per-kind route predicates; typed principal; `invoke` and every method-level guard apply the device decision; no token-exchange grant; a refresh yields only its own kind | None known; each layer has a removal test (§8) |
| **CSRF on the authorize step** | ADR-050 §5 unchanged (CSRF guard, `frame-ancestors 'none'`, single-use user-bound request id); the device round trip has its own state, nonce and PKCE and binds the provider `sub` to the request's user; approve requires it; the app accepts only its own `state` and its server's `iss` | A user tricked into approving consent for the real app on their own device has signed that app in, which is what consent means |
| **A lost device** | Signed out from any other device: next request refused, stream closed within 30 s, push registrations deleted, provider token revoked; disabling the user ends every device; the device deny list stops a thief creating keys, forwards or filters that would outlive the device | Mail cached on a device that stays offline remains readable to whoever unlocks it; the app wipes on its first `invalid_grant` |
| **Self-inflicted revocation** (lost responses, server faults, a leaked code with a wrong verifier) | One-transaction refresh; idempotent retry by `attempt_id`; codes verified before burning; extensions never refresh; the reuse metric split by cause | A client that retries without its `attempt_id`, or after 60 s, signs itself out |
| **Look-alike server phishing the sign-in** | Out of scope: #97 decides what the app verifies before it opens the authorize URL | Depends on #97 |

### 8. Negative controls that must exist

Each is shown to fail with its control removed (CLAUDE.md: probe your tests,
negative-control every safety assertion).

**Audience and class**
- A live `mrd_` token on `/mcp` is 401 from the bearer gate; with the gate's
  device route predicate removed the principal gate still refuses it; with both
  removed the MCP bridge still refuses it. One removal test per layer.
- An `mr_` key and an `mra_` token calling a `deviceOnly` method get `forbidden`
  and an audit refusal; both still get 403 or 401 on download, upload, preview,
  proxy and the event stream after the device routes are added; a browser session
  calling a `deviceOnly` method is refused.
- An `mrr_` refresh with a first-party `client_id` and an `mrdr_` refresh with an
  agent `client_id` are `invalid_grant`; an agent client asking for
  `resource=<issuer>/jmap` and a first-party client asking for `/mcp` are
  `invalid_target`; a first-party code yields only `mrd_`/`mrdr_`; a DCR, manual
  or unlisted CIMD client declaring `application_type: native` is still an agent
  client; a client removed from the list cannot redeem an earlier code.
- `mrdr_` and `mrr_` tokens as bearers are 401; a device session row cannot be
  presented as a cookie; a session cookie plus an `mrd_` token is 401; an
  `access_token` query parameter is ignored (the request is unauthenticated); an
  `mrd_` token on `/oauth/authorize`, the consent POST, `/auth/logout` and a
  browser route is not accepted as a session.

**Device authority**
- A method with no device decision fails the walking test.
- Each method denied to devices (§6a) is refused to an `mrd_` token with
  `browserRequired` and allowed to a browser session; the same denial holds when
  reached through `sessionOnlyGuard` and `pendingSet` directly (removing the check
  in `invoke` alone does not open it), and a device cannot reach a denied method
  through the MCP bridge or a held-action approval.
- `SignedInDevice/set` from a device destroying another session, or `*others*`,
  is refused; destroying itself works.
- The no-direct-call grep test fails when a handler calls another method's
  function directly.
- A device's requests spend its own rate-limit bucket, not another device's.

**Revocation and lifetime**
- After `SignedInDevice/set destroy`, the next request with a still-unexpired
  `mrd_` token is 401, a refresh is `invalid_grant`, an open stream closes within
  one re-check interval, and its push registrations are gone. The same for
  disabling the user, a provider refusal at renewal (on the access path and at
  refresh), and `/oauth/revoke`.
- An expired device (its newest refresh token expired) is listed `expired` and
  refused.
- An approved but unredeemed consent produces no listed device, and its provider
  refresh token is revoked at the provider when the request is swept.

**Refresh and code transactions**
- A refresh answered `temporarily_unavailable` (the provider down past the
  allowance) leaves the refresh token redeemable; the retry succeeds and records
  no `refresh_reuse`. Splitting the transaction turns this red.
- A refresh retried with the same `attempt_id` within 60 s after a lost response
  gets the same pair and no reuse; the same retry after 60 s, with another
  `attempt_id`, or after the new refresh token was used, is reuse.
- Presenting a used `mrdr_` token otherwise signs the device out, revokes every
  token (the newest access token included), records `refresh_reuse` in the right
  half of the split metric, and alerts.
- Two concurrent refreshes with the same token and different `attempt_id`s: one
  succeeds and the other is reuse, which revokes the device (the documented
  single-flight requirement); with the same `attempt_id`, both get the same pair.
- A code presented with a wrong verifier, client or redirect URI is refused, the
  limiter is charged, and the rightful redemption still succeeds with no
  `code_replay`; a second presentation after a successful redemption revokes the
  device.

**The flow**
- Approve without a completed device round trip (`provider_checked_at` NULL) is
  refused.
- After a device round trip and approval, the approving browser's session row,
  cookie and `last_checked_at` are unchanged (no new session row, nothing
  `replaced`).
- A device round trip whose `sub` differs from the request's user, or with a
  wrong `state` or `nonce`, is refused.
- PKCE missing, `plain`, or a wrong verifier; an unregistered or near-miss
  redirect; a private-use redirect for a client not opted in, or one not exactly
  in §2's form (double slash, an authority, a query, a different reversed host);
  a consent POST without CSRF, from another user, or replayed. Each is refused.
- A listed document whose `redirect_uris` change is refused while a pin no longer
  matches, and the change is logged and recorded when unpinned.
- A client or device name carrying markup, control or bidirectional characters is
  cleaned and rendered as text on the consent page, in the devices list and in
  alerts.

**Isolation**
- User B cannot list, sign out, refresh or redeem anything of A's device,
  request, code or tokens (FORCE RLS on `app.device_tokens`, the extended
  `app.sessions`, the request and code tables, in the required negative suite);
  A's device token naming B's `accountId` is `accountNotFound`; B's verifier
  cannot redeem A's code. Each owner policy in §3 has a test that its definer
  cannot read or change a row outside the policy.

**Dev-auth**
- Under dev-auth, a device's open stream closes within one re-check after the
  device is destroyed, and `SignedInDevice/set` destroying an app row (including
  the current one) works.

### 9. Dev-auth

Dev-auth has no provider and no browser sessions (ADR-048 §6). Under dev-auth
the app branch skips the provider round trip (approve does not require
`provider_checked_at`), creates the device row with no provider token and never
renews it. Everything else (tokens, rotation, reuse, the route and method
checks) is identical, and the devices list shows app rows and can destroy them,
so the app and ADR-060's compatibility job can be developed against a dev-auth
server. Dev-auth stays the documented insecure path it already is.

### 10. Increments

1. **Server core, as a beta, off unless `MAILROOM_APP_CLIENTS` is set.** The
   migration (`app.sessions.kind` and columns, `app.device_tokens`, the definers
   and narrow owner policies, `session_for_token`'s kind filter, the sweep), the
   first-party list with re-fetch, change logging, pins and redirect rules, the
   authorize branch, the `device` flow-state kind and callback branch, a minimal
   consent page, the one-transaction code and refresh grants with `attempt_id`,
   revoke, the bearer gate's device kind and route predicate, the typed
   principal, the principal gate, the device decisions in `invoke` and the
   method-level guards with the walking and grep tests, the device rate-limit
   bucket, and the devices list, push, stream and touch handling of app rows.
   Every §8 control. Integration tests drive the whole flow over HTTP, reading
   the code from the 303's `Location`, with a test document served on a private
   host (`MAILROOM_OAUTH_ALLOW_PRIVATE_CLIENT_HOSTS`, ADR-050 §4).
2. **Settings and alerts.** The devices list shows apps (§5), the full consent
   page with accessibility checks, the alerts and Activity entries, and the
   operator Activity entry for changed documents.
3. **Client-core bearer mode** (ADR-060 increment 2's `AuthProvider`, with
   `attempt_id` and the wipe rule), with the compatibility job switched to device
   tokens.
4. **Sender-constrained refresh tokens (DPoP)**, if and when the operator
   chooses.
5. **Live test with the first app build**, which the operator runs.

Separately, outside this ADR's increments: an issue to give ADR-050's token
endpoint the same verify-before-burn code grant and one-transaction refresh.

## Implementation notes (increment 1)

Where the first increment's code differs from, or settles, what the text above
leaves open. The behaviour the ADR decides is unchanged.

- **The device table is a separate map.** `devicePolicies` (`internal/api/device_policy.go`)
  holds one decision, with a reason, for every `sessionOnly` and `notForKeys`
  line, not a field on each scope-table line. A key-reachable line carries no
  device decision and is allowed to a device; a test pins that the methods with
  no entry are exactly the key-reachable and `deviceOnly` ones, so a method can
  never be allowed by omission. A `sessionOnly` or `notForKeys` method with no
  entry is denied. The `notForKeys` lines the allow list in section 6a does not
  name were decided explicitly: reads and the app's own organisation and
  preferences are allowed; `RemoteAllow/set` and `ContactKey/refresh` are
  denied. `Contact/set` stays allowed except for `isBlocked`, `blockDestination`
  and `isVip`, which are denied to a device as they are to a key (a block to
  Trash is a delete by proxy that would outlive the device).
- **Owner policies as built.** `mailroom_owner` owns the tables, so a column
  grant cannot narrow it; the narrowness is row policies, one per definer:
  the live-access lookup, the unrevoked refresh token (SELECT and UPDATE), and
  the sweep (SELECT and DELETE). There is no owner INSERT policy and no owner
  revocation policy: the application role inserts the pair under its own
  isolation policy (which requires one of its own `app` sessions) and revokes
  under it too, because every revocation runs inside the user's transaction. A
  definer that revokes (the sweep aside) does not exist. Three definers beyond
  the ones named in section 3 exist: `device_presented_user` (names the owner of
  a presented token), and `device_request_orphans` and `device_request_clear`
  (the unredeemed request's provider token).
- **A second enforcement layer per handler.** Every method denied to a device
  that changes state or reads a credential (identities, filters, auto-reply,
  keys, quarantine release, setup, push registration, correspondent keys,
  accounts) also calls `deviceGuard` in its own handler, so `invoke` is not the
  only layer. The grep test now also finds a handler used as a method value or
  reached through the methods map outside the reviewed places; the one place
  that runs a method as another principal, the approved-hold path, goes through
  `runKeyCall` under the key's own principal, which re-applies the key's whole
  policy.
- **The consent page is rendered in the callback response.** After the device's
  provider round trip the callback hands the verified tokens to the
  authorization server, which writes the consent page in that same response; it
  does not redirect, so the single-use request id never appears in a URL.
- **`attempt_id` is required** on a device refresh (16 to 128 URL-safe
  characters). Without one a retry could not be recognised, so the request is
  `invalid_request`.
- **Revoking an access token revokes that token only.** `POST /oauth/revoke`
  with an `mrd_` token revokes that one token (RFC 7009); with an `mrdr_` token
  it signs the device out.
- **A refresh does not touch the device.** `last_seen_at` records use of the API
  (the access path touches, at most once a minute). A refresh is the app keeping
  its credential alive, not use, and the 30-day refresh-token expiry is the
  idle limit, so a refresh writes only the new pair. This is a choice; touching
  on refresh would also make an app that only ever refreshes look in use.
- **A replayed code revokes the device (known and accepted).** A second
  presentation of a redeemed code revokes the device that redemption created
  whoever presents it and with whatever verifier, as OAuth 2.1 section 4.1.3
  and RFC 6749 section 4.1.2 direct for a code used twice. Someone who has seen
  the code can therefore sign the device out. They cannot sign it in, and the
  user signs in again; the alternative (ignore a replay) would let a stolen code
  stand.
- **Deadlock between a refusal and a refresh.** A refresh holds its token's row
  locked across the provider re-check, and a re-check that refuses the user
  revokes the device in another transaction. That revocation skips locked token
  rows (`FOR UPDATE SKIP LOCKED`): the session row is the authority and refuses
  its tokens, so a skipped row is dead already. Waiting for it would hold both
  transactions until the re-check's ceiling.
- **Change detection survives a restart.** The last document seen for a listed
  client is remembered in the document cache under `<client_id>#last` (a
  client_id never contains `#`) for 30 days, and the comparison is seeded from
  it, so a change made while a process was down is still reported.

## Implementation notes (increment 2)

- **The devices list and the consent page.** An app row is named by its
  verified app name and tagged App, with its device in the app's words (marked
  as such), its platform, the host that publishes it, and "Signed out" when it
  lapsed. The consent page lists the facts as a labelled list, says what signing
  in allows and never allows (worded from the device policy), and asks the
  person to go on only if they started this on their own device just now. Its
  output is a golden file the web lane runs axe over.
- **Activity entries** read the Device audit rows (kind `app_device`, in the
  session source): a sign-in, a sign-out, a reused refresh token, a replayed
  code and a provider refusal. An approval is not listed; the sign-in that
  follows it is. The entry names the app and device from the session row, and
  says "an app" once that row is gone.
- **The alert is a job queued with the audit row**, in the same transaction
  (`store.AuditDevice`, kind `device_alert`), for a sign-in, a reuse, a replay
  and a refusal, never for a sign-out the user made. The payload carries the
  session id, the action and the alert's id, nothing else; the worker re-reads
  the names under the user's identity. The after-the-fact `DeviceEvent` hook is
  a log line only.
- **The email** goes from the user's own address to itself: the default fixed
  identity of their first account (by name) that has one, through the ordinary
  draft and submission path, so it is in Sent too. The alert's id is the
  submission's idempotency key, and an existing submission for it is checked
  before drafting, so a retried job neither sends nor drafts twice (a probe
  without the check left a second draft). A user with no address that can send,
  or whose send is refused, gets the push and the Activity entry, and the log
  says so. The email is sent first and the push second, so a retry after a
  failed push cannot repeat the email.
- **The device name never reaches a subject or a push title.** It is chosen by
  whoever signed the device in; in the email body it is quoted and marked as
  the app's words. Subjects and titles name only the verified app.
- **The push** is urgent (it reaches the user in quiet hours) and opens
  Settings, Signed-in devices.
- **The operator's notice for a changed first-party document** is among the
  admin-only notices in account health (`appClientChanges`), not in a user's
  Activity list: it is about what the operator delegated, not any user's
  mail. The change is recorded in the document cache under
  `<client_id>#changed` for 30 days, so it outlives a restart; Settings shows
  admins the app, when, and what changed (name, where sign-ins return).

## Implementation notes (increment 3)

- **`createDeviceAuth`** (`@mailroom/client-core/host`, `deviceAuth.ts`) is the
  bearer-mode AuthProvider an app passes to JmapClient. It keeps the pair in a
  `DeviceTokenStore` the app supplies (the platform's secure store: synchronous,
  durable when `save` returns, since a lost rotation leaves the device holding
  a used refresh token).
- **Single-flight in-process**: every caller that needs a token while a refresh
  runs waits for that refresh. The access token is refreshed 60 seconds before
  it expires, and after any 401 from a resource.
- **One attempt id per refresh, reused on its retry**: a network failure is
  retried once with the same request body, so a lost response is recovered by
  the server's 60-second hand-back rather than read as reuse. The next refresh
  gets a new id.
- **Only `invalid_grant` signs the device out**: the tokens are cleared and the
  app's `onSignedOut` runs (ADR-059's terminal wipe). A 5xx,
  `temporarily_unavailable`, a rate limit, any other 400 or a network failure
  rejects the request with `DeviceRefreshUnavailable` and keeps the tokens.
- **The app's own sign-out** posts the refresh token to `/oauth/revoke` (best
  effort) and then wipes either way.
- **Token and revoke requests stay on the server's origin**, with the same check
  as every bearer request (ADR-060 increment 2).
- **The compatibility job** (ADR-060 increment 5, `client-core-compat`) runs the
  package against the real server with device tokens from its first version, so
  there is no dev-auth stage to switch over.

## Consequences

- A native app signs in once through the deployment's own sign-in and stays
  signed in like a browser does, re-checked with the provider on the same
  15-minute rhythm, and can be ended from the same devices list.
- Agents gain nothing. Keys and OAuth agent grants keep exactly their ADR-042 and
  ADR-050 powers and routes; `/mcp` accepts no device token.
- The API's authority model stops being binary: every method carries an explicit
  device decision, enforced by a walking test, and a device starts with less than
  a browser. Adding a method costs one more decision.
- `app.sessions` gains a kind and five columns, and the session code learns that
  a session is not always a cookie. Code that reads `SessionFromContext` checks
  `Kind` where the difference matters (cookie reissue, CSRF, renewal).
- The operator configures which app builds may sign in, and listing one is a
  standing delegation to that host. A self-hoster who builds the apps adds one
  URL and serves a landing page.

## Alternatives considered

- **API keys for apps, or an ADR-050 grant with every scope.** Rejected: they are
  agent principals by construction; widening them for apps would give agents a
  path to the same widening, which is the confusion #94 forbids.
- **The sign-in provider as the authorization server for apps.** Rejected for
  ADR-050's reasons and because each operator would have to register every app
  build with their provider.
- **A device row in a new table rather than `app.sessions`.** It would duplicate
  the devices list, sign-out, push cleanup, stream closing, the sweep and the
  renewal.
- **Routing the device's provider round trip through the login callback.**
  Rejected: the callback's anti-fixation rule replaces the approving browser's
  session.
- **A device that borrows the browser session's provider token, or has none.**
  The first makes two holders of a single-use token (ADR-048 §4); the second
  makes a device that expires after 12 hours or is never re-checked.
- **A grace window for refresh reuse.** Rejected in favour of the `attempt_id`
  retry: a window forgives any second presenter, including a thief; the attempt
  id forgives only the request that was lost.
- **15-minute access tokens with renewal at refresh** (the first draft).
  Rejected: four times the refreshes, and four times the chances of a lost
  response, for no revocation benefit.
- **Session authority for devices with a short deny list** (the first draft).
  Rejected: a deny list misses methods (the review found a dozen), and every new
  method would default to allowed.
- **Self-contained (JWT) access tokens.** Revocation would wait for expiry.
- **Platform attestation (App Attest, Play Integrity) to recognise official
  builds.** Rejected as the qualifying mechanism: it ties recognition to one
  vendor's signing identity, which a self-hoster's build cannot share.
- **Custom-scheme redirects for published builds by default.** Rejected: any app
  can claim the scheme and complete the flow as the official app.

## Decisions for the operator (decided: Q114, 2026-12-08)

The operator accepted all 6 recommendations below as written. Each item records the
choice made; the alternatives are kept for the record.

1. **The default first-party list, and whether self-hosters must register their
   own app builds.** Recommendation: ship the official apps' client metadata
   document URLs as the default value of `MAILROOM_APP_CLIENTS`, which an operator
   can replace or empty; a self-hoster's own build is added by URL. Alternatives:
   an empty default, so every operator opts in to every build (most explicit, more
   setup); or require every operator to build and register their own apps
   (simplest to trust, heavy for operators; ties to #95 and #97).
2. **Which session-only methods a device may also do.** Recommendation: the
   increment-1 allow list in §6a (reads, organising and replying to mail, rules,
   the Activity list, signing itself out), with everything else that ADR-042 keeps
   from agents denied, so a stolen phone cannot create keys, forwards, filters or
   identities, approve agent actions, manage private keys or sign out the owner's
   other devices. Alternatives: also allow `PendingAction/set`, so agent holds can
   be approved from a phone (useful, and an approval is a person's act, but a
   thief could then release an agent's held send or delete); or full session
   authority.
3. **Sender-constrained (DPoP) refresh tokens.** Recommendation: required before
   the first public store release, and not needed for test builds. Alternatives:
   ship bearer tokens with rotation only and revisit after the first release; or
   never.
4. **Custom-scheme redirects for development builds.** Recommendation: claimed
   https links only for published builds; custom schemes opt-in per client for
   development builds. Alternative: allow custom schemes for any listed client.
5. **How the user is told about a new device, a refresh reuse or a provider
   refusal.** Recommendation: an Activity entry, a push to the user's other
   devices, **and an email to the user's own address by default**, because when
   the new or compromised device is the user's only one a push reaches nobody.
   Alternative: Activity and push only, with email off by default.
6. **The iOS platform floor for published builds.** Recommendation: require iOS
   17.4 or later, so every published build completes sign-in on a claimed https
   link and a look-alike app can never receive the code. Alternative: allow a
   custom-scheme redirect for published builds on older iOS, with compensating
   controls: only for a listed client the operator opts in, the consent page
   naming the platform and warning that another app could intercept, DPoP-bound
   refresh tokens required for those devices, and those devices marked in the
   devices list.

## References

OAuth 2.1 (draft-ietf-oauth-v2-1-13) · RFC 6749, 6750, 7009, 7636, 8252, 8414,
8707, 9207, 9449 (DPoP) · draft-ietf-oauth-client-id-metadata-document-00 ·
spec §10, §11, §12, §13a · ADR-008, ADR-042, ADR-044, ADR-048, ADR-050, ADR-053,
ADR-059, ADR-060 · `internal/auth/bearer.go`, `callback.go`, `login.go`,
`middleware.go`, `session.go` · `internal/oauthserver/authorize.go`,
`redirect.go`, `token.go` · `internal/api/agent_gate.go`, `agent_keys.go`,
`agent_pending.go`, `agent_scopes.go`, `mcp_bridge.go`, `devices.go`, `push.go`,
`eventsource.go`, `ratelimit.go` · `cmd/mailroom/main.go` (`mountApp`, the bearer
gate at 1201-1229) · `db/schema.sql` (`app.sessions`, `app.session_for_token`,
`app.oauth_tokens` and its policies, `app.oauth_codes`,
`app.oauth_access_for_token`, `app.oauth_code_consume`,
`app.oauth_refresh_consume`, `api_keys_token_lookup`) · issues #94, #95, #97, #5
