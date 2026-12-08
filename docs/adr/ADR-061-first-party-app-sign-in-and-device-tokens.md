# ADR-061: First-party app sign-in — a device is a session whose credential is a rotating token pair

**Status:** Proposed (v2.0; #94). Prerequisite for the native apps (#5).
Security-critical: it adds the first bearer credential with a person's full
authority. Builds on ADR-048 (server-side sessions, renewal, signed-in devices)
and ADR-050 (Mailroom's own OAuth authorization server), and widens neither
ADR-042's agent powers nor ADR-050's `/mcp`-only audience. Companion to ADR-060.
Push for native apps is #95 and server discovery and app signing are #97; this
ADR leaves room for both and decides neither. The choices marked as the
operator's are listed at the end and are not decided here.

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
  to `POST /jmap`, the session resource and `/mcp` (`keyPathAllowed`,
  `internal/api/agent_gate.go:131-141`), the scope table refuses any method
  without a line, and downloads, uploads, previews, the image proxy and the event
  stream answer 403 (ADR-042 §2).
- **OAuth tokens for AI tools** (ADR-050) are an `api_keys` row of
  `kind = 'oauth'`; their access tokens (`mra_`) are accepted only on `/mcp`
  (`bearer.go:309-318`: `audienceOK = r.URL.Path == g.OAuthPath`). They are the
  same agent principal as a key.

The API's authority model today is **binary**. `principalFrom(ctx)` is either a
key's enforced policy or nil, and nil means "a session" with a person's full
authority: `invoke` runs the method directly (`agent_gate.go:200-210`),
`sessionOnlyGuard` passes (`internal/api/agent_keys.go:94-99`), and
`keyPolicyGate` lets the request through untouched (`agent_gate.go:145-151`).
Any new credential that sets a user id without setting a key id **inherits a
browser session's whole authority by default**, including methods such as
`ApiKey/set` that ADR-042 marks session-only. That is the central hazard this
ADR has to close deliberately rather than by accident.

Three more facts about the current code shape the design:

- Code that needs "the current session" reads `auth.SessionFromContext`: the
  devices list (`internal/api/devices.go:98`, where "no session" is taken to mean
  dev-auth), push registration (`internal/api/push.go:291`, which ties a
  subscription to its session so a device sign-out deletes it) and the event
  stream (`internal/api/eventsource.go:184-208`, which re-checks the session every
  `streamRecheckInterval`, 30 s, `devices.go:342`, and otherwise only re-checks
  that the user is enabled).
- ADR-050's authorization server refuses private-use URI schemes
  (`internal/oauthserver/redirect.go:12-14`) and accepts only `resource = /mcp`
  (`authorize.go:106-108`, `token.go:147-148`). Its token resolver
  `app.oauth_access_for_token` (`db/schema.sql:3174-3193`) does not look at the
  token's `resource` column; the audience is enforced only by the bearer gate's
  path check.
- ADR-048 §4: a session whose provider issued no refresh token lasts 12 hours
  from sign-in. A device that rested on the browser session's provider token, or
  on none, would therefore sign out twice a day.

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
3. The handler resolves the client. **The client's class decides the branch
   before anything else is stored.** A first-party client takes the app branch;
   any other client takes ADR-050's agent branch, unchanged. The request is
   stored server-side (`app.oauth_requests`, user-bound, 10 minutes) with
   `client_class = 'app'` and the resource `<issuer>/jmap`.
4. **A device-specific provider round trip.** The handler sends the browser
   through the OIDC provider once more, with the stored request id in the signed
   login state. With the provider's session already open this is a silent
   redirect. The callback verifies the ID token as at login, requires its `sub`
   to be the browser session user's subject, and seals the provider's refresh and
   ID tokens onto the request row, under the user's key, as ADR-048 §2 seals a
   session's. This gives the device its **own** provider refresh token, so it
   renews and is re-checked exactly as a browser session is (§4), and it never
   shares a single-use provider token with the browser session that approved it
   (ADR-048 §4: two holders of one single-use token would revoke each other).
5. The consent page (ADR-050 §5's page and rules: a same-origin POST behind
   `CSRFGuard`, `frame-ancestors 'none'`, a single-use request id bound to the
   signed-in user) shows the app's verified name and host, the device name
   marked "name given by the app", and one sentence: "This app will have full
   access to your mail on this device, until you sign it out." There is no scope
   choice: a first-party app is the user. Consent is **always** shown, never
   skipped because the user approved the same app on another device.
6. Approve creates the device (§3), writes the audit row, and redirects to the
   app's `redirect_uri` with a single-use code (60 s, hashed, bound to the client,
   redirect URI, challenge, resource, device and user), `state` and `iss`
   (RFC 9207). Deny redirects with `access_denied`.
7. The app checks `state` and that `iss` is the issuer it started with (a
   multi-server app must, to defeat mix-up between servers), then calls
   `POST /oauth/token` with `grant_type=authorization_code`, the code, its
   `client_id`, the `redirect_uri` and the `code_verifier`. It receives a device
   access token and a device refresh token.

### 2. Which apps qualify: the first-party client list

A client is first-party **only because the operator's configuration says so**.
Nothing a client says about itself can make it one.

- `MAILROOM_APP_CLIENTS` is a list of Client ID Metadata Document URLs (https,
  with a path). Each document is fetched as ADR-050 §4 fetches one: through
  `internal/egress`, SSRF-guarded, 5 s, 16 KiB, `client_id` equal to the URL,
  cached 5 minutes to 24 hours. A first-party document must also have
  `application_type: "native"` and `token_endpoint_auth_method: "none"` (or
  none given), a `client_name`, and `redirect_uris` that pass the rules below. A
  document that fails is refused on Mailroom's own error page.
- **One document per platform build** (for example
  `https://apps.example.com/mailroom/ios.json` and `…/android.json`). No vendor
  is named in the code; the default value of the list is an operator decision
  (below).
- **A self-hoster's own build** publishes its own document on its own https
  host, with its own claimed-link association files, and the operator adds that
  URL to the list. Nothing else changes.
- **Redirect URIs for first-party clients** (the rules differ from ADR-050's
  agent rules, which stay as they are):
  - **Claimed https URLs** (iOS Universal Links, Android App Links) whose host is
    the `client_id` document's host. The operating system delivers such a
    redirect only to the app whose signature the host's association file names,
    so a look-alike app cannot receive the code. This is the required form for a
    published build.
  - **Private-use schemes** in reverse-domain form of the document's host
    (RFC 8252 §7.1, e.g. `com.example.apps.mailroom:/oauth`), accepted **only**
    when the operator opts that client in
    (`MAILROOM_APP_CLIENTS_ALLOW_CUSTOM_SCHEME=<client_id>,…`), for development
    builds. Any app on the device can claim such a scheme (§7, threat 2).
  - **Loopback** redirects are refused for first-party clients in this ADR (a
    desktop client, spec §17's 3.x, decides its own rule later).
  - Exact matching, as ADR-050 §4.
- **A client is in exactly one class.** A `client_id` on the list resolves only
  as first-party: it never reaches ADR-050's agent consent, and a manual or DCR
  registration can never be first-party (those have no document URL to list).
  If the operator lists a client that already holds agent grants, those grants
  keep their agent powers on `/mcp` only and gain nothing: device tokens come
  only from the device table (§3).
- The class is fixed when the request is stored, copied onto the code, and
  **re-checked at redemption**: a code whose client was removed from the list
  in the meantime is `invalid_grant`.

`MAILROOM_APP_SIGNIN=off` turns the app branch off (the routes answer as for an
unknown client; existing devices keep working until revoked, as ADR-050's switch
does for grants). The branch also needs ADR-050's surface to be on.

### 3. The device

**A device is a row in `app.sessions` with `kind = 'app'`.** A device is a
session whose credential is a token pair instead of a cookie, so the signed-in
devices list, sign-out, push cleanup, stream closing, the sweep and the renewal
of ADR-048 apply to it with no second implementation.

Expand migration (ADR-008):

- `app.sessions.kind text NOT NULL DEFAULT 'browser'` (`'browser' | 'app'`).
- `token_hash` becomes nullable, with
  `CHECK ((kind = 'browser') = (token_hash IS NOT NULL))`: an app row has no
  cookie secret.
- `client_id`, `client_name`, `client_host`, `device_name` (cleaned like DCR
  client names, ADR-050 §4, 100 characters), `platform` (a closed set), all NULL
  for browser rows, with a CHECK that they are set for app rows.
- `revoked_reason` gains `refresh_reuse` and `code_replay`.
- `app.session_for_token` gains `AND s.kind = 'browser'`, so an app row can never
  be presented as a cookie (defence in depth: its `token_hash` is NULL anyway).

New table **`app.device_tokens`** (user_id-led, FORCE RLS, the usual isolation
policy): `id`, `user_id`, `session_id` (FK, `ON DELETE CASCADE`), `kind`
(`access | refresh`), `token_hash` (SHA-256, unique), `expires_at`, `used_at`
(refresh only), `revoked_at`, `created_at`. Tokens are opaque, 256 random bits,
lowercase base32, with their own prefixes: **`mrd_`** (device access) and
**`mrdr_`** (device refresh), distinct from `mr_`, `mra_` and `mrr_` and from
each other as prefixes. Hash only, shown once, never logged (ADR-042 §1).

**Resolution.** A new SECURITY DEFINER **`app.device_access_for_token(hash)`**
returns `(user_id, session_id)` only for an access token that is unrevoked and
unexpired, whose session row has `kind = 'app'` and is unrevoked, and whose user
is neither disabled nor deleted. An owner policy repeats the predicate (the
`api_keys_token_lookup` pattern). Nothing else can turn a device token into a
user.

### 4. Lifetimes, rotation and renewal

- **Access token: 15 minutes.** Revocation does not depend on it (every request
  is looked up, §5); the TTL bounds what a leaked access token is worth before
  anyone notices, and sets the cadence at which the device is re-checked with the
  provider (below). One refresh per 15 minutes of use is cheap.
- **Refresh token: rotated on every use** (OAuth 2.1 §4.3.1). Each expires 30
  days after it was issued, so a device in use stays signed in and one unused for
  30 days signs in again. That is the provider's idle limit too (ADR-048 §1).
  There is no absolute cap; like a browser session, a device lasts until it is
  signed out, refused by the provider, or idle.
- **Renewal rides on refresh.** A refresh whose device's `last_checked_at` is
  older than 15 minutes runs ADR-048 §4 and §4a on the device row before issuing:
  the provider refresh (single-flight, advisory lock, three phases), the ID token
  `sub` check and the login resolver. A provider refusal revokes the device
  (`refused`) and the refresh is `invalid_grant`. A provider outage is served
  within ADR-048's 12-hour allowance; past it the refresh answers
  `temporarily_unavailable` (503) rather than `invalid_grant`, so the app retries
  instead of discarding the device. A provider that issues no refresh token
  gives a device that lasts 12 hours (ADR-048 §4's rule), and the startup log
  says app sign-in needs `offline_access`.
- **Reuse detection revokes the whole device.** Presenting a refresh token that
  was already used, in one transaction: revokes the session row
  (`refresh_reuse`) and every token of the device, then, as ADR-048 §6 does for a
  sign-out, revokes the device's provider refresh token, deletes its push
  registrations and lets its streams close at the next re-check. It writes an
  audit row and an Activity entry (ADR-053) and pushes a security alert to the
  user's other devices. Unlike ADR-050 §3 (where the grant survives a family's
  revocation), there is nothing above the family to keep: **the family is the
  device**. The app signs in again.
- **No grace window.** A retried refresh whose response was lost is a reuse, and
  signs the device out. This fails closed; the cost is an occasional sign-in. The
  client-core refreshes single-flight in-process (ADR-060 §2 `AuthProvider`), and
  an app with extensions (a notification extension, a widget) must refresh only
  from one process. The rate of `refresh_reuse` revocations is counted, so if
  the cost turns out to be real it is measured before anyone loosens this.
- **Code replay** (a code redeemed twice) revokes the device it produced
  (`code_replay`), as ADR-050 §6 does for a family.
- `POST /oauth/revoke` accepts `mrd_` and `mrdr_` tokens; revoking a refresh
  token signs the device out (the app's own "Sign out").

### 5. Signed-in devices and immediate revocation

- Each install is one row, so it appears under **Signed-in devices** with no new
  list. `SignedInDevice/get` gains properties (additive, ADR-060 §3.4): `kind`
  (`browser | app`), and for apps `clientName`, `clientHost` (the verified
  document host), `deviceName` (shown as given by the app) and `platform`.
  `isCurrent` works for an app request, because the device's request carries its
  session (§6).
- **Ending a device** (`SignedInDevice/set destroy`, per device or `*others*`)
  does what it does for a browser (ADR-048 §6) and also revokes the device's
  tokens.
- **"Immediately" is per-request introspection, not a revocation list.** Every
  request with a device token runs `app.device_access_for_token`, which refuses a
  revoked session row, so a device that was signed out is refused on its **very
  next request**, whatever its access token's expiry. A refresh after that is
  `invalid_grant`. An open event stream is closed at its next re-check (at most
  `streamRecheckInterval`, 30 s, `devices.go:342`); this is the one place where
  "immediately" means "within 30 seconds", as it already does for browsers. Native
  push registrations (#95) are tied to the session row, as web push
  subscriptions already are, and are deleted with it, so nothing more is sent to
  the device.
- What the server cannot do: erase mail already cached on a device that stays
  offline. The app wipes its local data (ADR-059's terminal wipe) on the first
  `401` or `invalid_grant` that says the device is gone. That is stated as a
  residual risk (§7).

### 6. Where device tokens are accepted, and the exact check

**Accepted** (the routes an app needs): `POST /jmap`, `GET /jmap/session`,
`GET /.well-known/jmap`, `GET /jmap/download/…`, `POST /jmap/upload/…`,
`GET /jmap/preview/…`, `GET /jmap/proxy/…` and `GET /jmap/eventsource/…`
(push registration is a JMAP method on `POST /jmap`).

**Never accepted:** `/mcp`, every browser route, the OAuth endpoints as a bearer
credential, and anything new unless added to the device route list on purpose.
A device token in a query string (`access_token=`, RFC 6750 §2.3) is not read
anywhere; the event stream and downloads take the header like every other
request (ADR-060 §2 `fetchEventStream`).

**How the server tells the three credentials apart.** One principal per request,
decided once, from the database, never from anything the client asserts:

1. **The prefix chooses the resolver; the resolver's table and predicate decide
   validity.** In `auth.BearerGate.Wrap`, `mr_` resolves through
   `app.api_key_for_token`, `mra_` through `app.oauth_access_for_token`, `mrd_`
   through `app.device_access_for_token`, and `mrr_`/`mrdr_` are refused as bearer
   credentials. A token whose hash is in one table is not in another, so a
   prefix that lies resolves nothing. Exactly one lookup runs for every presented
   credential, and every refusal is the gate's existing uniform 401, as today.
2. **Each principal kind has its own route predicate in the gate.** Key: today's
   behaviour. OAuth agent token: `r.URL.Path == "/mcp"` (unchanged). Device:
   `devicePathAllowed(r)`, the accepted list above, which **does not contain
   `/mcp`**. A token on a route outside its kind's predicate is the uniform 401.
3. **The context carries a typed principal** set only by the gate:
   `auth.Principal{Kind: Session | APIKey | AppDevice, UserID, KeyID, SessionRef}`,
   where an `AppDevice` principal has a `SessionRef` (with `Kind = app`) and
   **never** a key id, and a key principal never a session. `APIKeyIDFromContext`
   keeps meaning "this request is an agent's" (`bearer.go:127-133`).

**Where it is enforced** (each is a separate layer, and each has a test that
removes it):

| Layer | File | Check |
|---|---|---|
| Bearer gate | `internal/auth/bearer.go` | Prefix → resolver; the principal's route predicate (device: never `/mcp`); cookie plus bearer refused as today |
| Principal gate (new, outermost in the API handler) | `internal/api` | Refuses a context with both a key id and an app session, and a device principal on `/mcp`, with the uniform 401. Fails closed on an unknown principal kind |
| Key policy gate | `internal/api/agent_gate.go:145` | Unchanged: keys and OAuth agent tokens still reach only `keyPathAllowed`; a device is not a key and is not widened into one |
| MCP bridge | `internal/api/mcp_bridge.go:67` | Already refuses any request without a key policy; gains an explicit device refusal so the reason is stated, not incidental |
| Dispatcher | `internal/api/agent_gate.go:200` (`invoke`) | Switches on the principal kind. Key: `runKeyCall` (unchanged). Device: the session path, except methods whose policy line marks them **not for app devices** (§6a). Session: as today |
| Authorization server | `internal/oauthserver` | Class from the operator's list, fixed on the request and the code and re-checked at redemption; a first-party client with `resource=/mcp`, or an agent client with `resource=<issuer>/jmap`, is `invalid_target`; `mrr_` with a first-party `client_id`, or `mrdr_` with any other, is `invalid_grant` |
| Database | `db/schema.sql` | Separate token tables and definers; `session_for_token` only for `kind = 'browser'`; `device_access_for_token` only for `kind = 'app'` |

#### 6a. What a device may do

A device has the person's authority, with one table deciding the exceptions.
The scope table in `internal/api/agent_scopes.go` gains a second decision on
every method line, `device: allow | deny(reason)`, and the walking test that
already requires every method to have a key line (ADR-042 §3) also requires a
device decision. A method added without one is a red build, so "inherits session
authority by accident" cannot happen again.

- **App-only methods** (`deviceOnly`): the first is #95's native push
  registration. They are refused to keys and OAuth agent tokens (no key line,
  ADR-042 §3's deny by default) and to browser sessions.
- **Which session-only methods a device is denied** is an operator decision
  (below). The recommendation is to deny the ones that mint or export long-lived
  secrets, so that a stolen phone cannot outlive its own sign-out: creating or
  widening an API key (`ApiKey/set` create and update; revoke stays allowed),
  `OAuthClient/set`, and `UserKey/export` and `UserKey/import`.
- `WebPushSubscription/*` stays browser-only; native push is its own method.
- `SignedInDevice/get` and `/set` are allowed: a person must be able to sign out
  a lost laptop from their phone.

### 7. Threats and mitigations

| Threat | Mitigation | Residual risk |
|---|---|---|
| **Stolen refresh token** (from a backup, a compromised device, a log) | Rotation on every use with reuse detection that signs the whole device out and alerts the user (§4); stored only hashed on the server; client requirement: platform secure storage, excluded from backups (Keychain "this device only", Android Keystore); every refresh re-checks the user with the provider at most 15 minutes apart, and an idle device expires after 30 days | A thief who uses the token before the app does, while the app stays offline, holds the device until the user signs it out or the app's next refresh trips reuse. Sender-constrained tokens (DPoP, RFC 9449) would close this; when to require them is an operator decision |
| **Malicious app impersonating the official one** | First-party only by the operator's list (§2); published builds redirect only to claimed https links the OS delivers to the signed app; the consent page names the verified host and says "full access"; consent is always shown; a new-device alert and the devices list show every install | A development build using a custom scheme can be impersonated by any app that claims the scheme; that is why it is opt-in per client and not for published builds |
| **Token replay** | TLS only (HSTS where served over TLS); 15-minute access tokens; opaque hashed tokens looked up on every request; never in URLs or logs; cookie plus bearer refused (ADR-042 §2); PKCE makes an intercepted code useless; codes single-use, 60 s, replay revokes the device | Replay of a live access token within its 15 minutes by someone who has it, until the device is signed out |
| **Confused deputy between agent and app tokens** | Separate prefixes, tables and definers; the class comes from the operator's list, never from a client; per-kind route predicates (a device token is refused on `/mcp`, an agent token on the device-only routes); `invoke` switches on the principal kind; no token-exchange grant exists; a refresh yields only its own kind; device methods denied by an explicit table with a walking test (§6) | None known; each layer has a removal test (§8) |
| **CSRF on the authorize step** | ADR-050 §5 unchanged: consent is a same-origin POST behind `CSRFGuard`, `frame-ancestors 'none'`, a single-use request id bound to the user who opened it; the app accepts only a response whose `state` it created and whose `iss` is its server; the device-specific provider round trip binds the provider `sub` to the session user | A user who is tricked into approving consent for the real app on their own device has signed that app in, which is what consent means |
| **A lost device** | The user signs it out from any other device; the next request is refused, the stream closes within 30 s, push registrations are deleted, the provider token is revoked (§5); disabling the user ends every device at once (the definer checks the user) | Mail already cached on a device that stays offline remains readable to whoever unlocks it; the app wipes on its first refused request; the OS lock is the protection until then |
| **Look-alike server phishing the sign-in** | Out of scope here: #97 decides what the app verifies before it opens the authorize URL | Depends on #97 |

### 8. Negative controls that must exist

Each is shown to fail with its control removed (CLAUDE.md: probe your tests,
negative-control every safety assertion).

- **App tokens are refused on `/mcp`:** a live `mrd_` token on `/mcp` is 401
  from the bearer gate; with the gate's device route predicate removed, the
  principal gate still refuses it; with both removed, the MCP bridge still
  refuses it. Three removal tests, one per layer.
- **Agent tokens and API keys are refused on app-only routes:** an `mr_` key and
  an `mra_` token calling a `deviceOnly` method get `forbidden` and an audit
  refusal; both still get 403 or 401 on download, upload, preview, proxy and the
  event stream after the device routes are added (a shared route list would
  have widened them); a browser session calling a `deviceOnly` method is refused.
- **Credentials do not cross classes:** an `mrr_` refresh with a first-party
  `client_id` and an `mrdr_` refresh with an agent `client_id` are
  `invalid_grant`; an agent client asking for `resource=<issuer>/jmap` and a
  first-party client asking for `/mcp` are `invalid_target`; a code issued to a
  first-party client yields only `mrd_`/`mrdr_`; a DCR, manual or unlisted CIMD
  client declaring `application_type: native` is still an agent client; a client
  removed from the list cannot redeem a code issued before the removal; an
  `mrdr_` or `mrr_` token as a bearer is 401; a device session row cannot be
  presented as a cookie.
- **A revoked device stops at once:** after `SignedInDevice/set destroy`, the
  next request with a still-unexpired `mrd_` token is 401, a refresh is
  `invalid_grant`, an open event stream closes within one re-check interval, and
  its push registrations are gone. The same for disabling the user, for a
  provider refusal at renewal, and for `/oauth/revoke`.
- **Refresh reuse revokes the family:** presenting a used `mrdr_` token signs
  the device out, revokes every token it held (the newest access token included),
  records `refresh_reuse`, and pushes the alert; a second redemption of a code
  revokes the device it produced.
- **Cross-user isolation:** user B cannot list, sign out, refresh or redeem
  anything of A's device, request, code or tokens (FORCE RLS on
  `app.device_tokens`, the extended `app.sessions` and the request and code
  tables, in the required negative suite); A's device token naming B's
  `accountId` is `accountNotFound`; B's verifier cannot redeem A's code.
- **Device authority is a decision, not a default:** a method with no device
  decision fails the walking test; each method denied to devices (§6a) is
  refused to an `mrd_` token and allowed to a browser session.
- **The flow's own rules:** PKCE missing, `plain`, or a wrong verifier; an
  unregistered, near-miss or private-use redirect for a client not opted in; a
  consent POST without CSRF, from another user, or replayed; a provider round
  trip whose `sub` differs from the session user's. Each is refused.

### 9. Dev-auth

Dev-auth has no provider and no sessions today (ADR-048 §6). Under dev-auth the
app branch skips the provider round trip, creates the device row with no
provider token and never renews it; everything else (tokens, rotation, reuse,
revocation, the route and method checks) is identical, so the app and ADR-060's
compatibility job can be developed against a dev-auth server. Dev-auth stays the
documented insecure path it already is.

### 10. Increments

1. **Server core, as a beta, off unless `MAILROOM_APP_CLIENTS` is set.** The
   migration (`app.sessions.kind` and columns, `app.device_tokens`, the definer
   and owner policies, `session_for_token`'s kind filter, the sweep), the
   first-party list and redirect rules, the authorize branch with the provider
   round trip and a minimal consent page, the token and revoke grants, the bearer
   gate's device kind and route predicate, the typed principal, the principal
   gate, `invoke`'s switch with the device decisions and walking test, and the
   devices list, push and stream handling of app rows. Every §8 control.
   Integration tests drive the whole flow over HTTP, reading the code from the
   303's `Location`, with a test document served on a private host
   (`MAILROOM_OAUTH_ALLOW_PRIVATE_CLIENT_HOSTS`, ADR-050 §4).
2. **Settings and alerts.** The devices list shows apps (§5), the full consent
   page with accessibility checks, the new-device alert and Activity entries.
3. **Client-core bearer mode** (ADR-060 increment 2's `AuthProvider`), with the
   compatibility job switched to device tokens.
4. **Sender-constrained refresh tokens (DPoP)**, if and when the operator
   chooses (below).
5. **Live test with the first app build**, which the operator runs.

## Consequences

- A native app signs in once through the deployment's own sign-in and stays
  signed in like a browser does, re-checked with the provider on the same
  15-minute rhythm, and appears in, and can be ended from, the same devices list.
- Agents gain nothing. Keys and OAuth agent grants keep exactly their ADR-042 and
  ADR-050 powers and routes; `/mcp` accepts no device token.
- The API's authority model stops being binary: every method now carries an
  explicit decision for devices, enforced by a walking test. Adding a method
  costs one more decision.
- `app.sessions` gains a kind and five columns, and the session code learns that
  a session is not always a cookie. Code that reads `SessionFromContext` must
  check `Kind` where the difference matters (cookie reissue, CSRF); the places
  are few and listed in increment 1's review.
- The operator configures which app builds may sign in. A self-hoster who builds
  the apps adds one URL.

## Alternatives considered

- **API keys for apps, or an ADR-050 grant with every scope.** Rejected: they are
  agent principals by construction (rate limits, budgets, soft deletes, holds,
  `keyPathAllowed`); widening them for apps would give agents a path to the same
  widening, which is the confusion #94 forbids.
- **The sign-in provider as the authorization server for apps.** Rejected for
  ADR-050's reasons (no revocation from Mailroom's devices list, varying
  provider support) and because each operator would have to register every app
  build with their provider.
- **A device row in a new table rather than `app.sessions`.** Cleaner
  separation, but it would duplicate the devices list, sign-out, push cleanup,
  stream closing, the sweep and the renewal, which is the second implementation
  ADR-048 avoided.
- **A device that borrows the browser session's provider token, or has none.**
  The first makes two holders of a single-use token (ADR-048 §4); the second
  makes a device that expires after 12 hours or is never re-checked with the
  provider.
- **Self-contained (JWT) access tokens.** Rejected: revocation would wait for
  expiry, which defeats "immediately".
- **Platform attestation (App Attest, Play Integrity) to recognise official
  builds.** Rejected as the qualifying mechanism: it ties recognition to one
  vendor's signing identity, which a self-hoster's build cannot share. It may be
  added later as an extra signal.
- **Accepting custom-scheme redirects for published builds.** Rejected: any app
  can claim the scheme and complete the flow as the official app (§7).

## Decisions for the operator

1. **The default first-party list, and whether self-hosters must register their
   own app builds.** Recommendation: ship the official apps' client metadata
   document URLs as the default value of `MAILROOM_APP_CLIENTS`, which an
   operator can replace or empty; a self-hoster's own build is added by URL.
   Alternatives: an empty default, so every operator opts in to every build
   (most explicit, more setup); or require every operator to build and register
   their own apps (simplest to trust, heavy for operators; ties to #95 and #97).
2. **What a device may not do.** Recommendation: a device has full mail
   authority but cannot create or widen API keys, manage OAuth clients, or export
   or import private keys (§6a); those stay in a browser. Alternative: full
   session authority, everything a browser can do.
3. **Sender-constrained (DPoP) refresh tokens.** Recommendation: required
   before the first public store release, and not needed for test builds.
   Alternatives: ship bearer tokens with rotation only and revisit after the first
   release; or never.
4. **Custom-scheme redirects.** Recommendation: claimed https links only for
   published builds; custom schemes opt-in per client for development builds.
   Alternative: allow custom schemes for any listed client.
5. **How the user is told about a new device.** Recommendation: a push to the
   user's other devices and an Activity entry. Alternative: also an email to the
   user's own address.

## References

OAuth 2.1 (draft-ietf-oauth-v2-1-13) · RFC 6749, 6750, 7009, 7636, 8252, 8414,
8707, 9207, 9449 (DPoP) · draft-ietf-oauth-client-id-metadata-document-00 ·
spec §10, §11, §12, §13a · ADR-008, ADR-042, ADR-044, ADR-048, ADR-050, ADR-053,
ADR-059, ADR-060 · `internal/auth/bearer.go`, `internal/auth/middleware.go`,
`internal/auth/session.go`, `internal/oauthserver/authorize.go`, `redirect.go`,
`token.go`, `internal/api/agent_gate.go`, `agent_keys.go`, `agent_scopes.go`,
`mcp_bridge.go`, `devices.go`, `push.go`, `eventsource.go`,
`cmd/mailroom/main.go` (`mountApp`, the bearer gate at 1201-1229),
`db/schema.sql` (`app.sessions`, `app.session_for_token`, `app.oauth_tokens`,
`app.oauth_access_for_token`) · issues #94, #95, #97, #5
