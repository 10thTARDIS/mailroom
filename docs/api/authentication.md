# How to authenticate

Every request to `/jmap`, `/jmap/upload`, `/jmap/download`, `/jmap/preview` and
`/jmap/eventsource` names a user in one of three ways. The identity always comes
from the credential, never from an argument: an `accountId` that is not the
caller's own is `accountNotFound`.

## The browser session (the web app)

A session cookie, set when the person signs in through the server's identity
provider (ADR-048). Requests go out with `credentials: "include"` and no
`Authorization` header. The cookie is `HttpOnly`, `Secure` and `SameSite`; a
write also needs the same-origin checks the server applies to cookie requests.
Signed-in browsers are listed, and can be signed out, through
`urn:mailroom:devices`.

## API keys (AI tools and scripts)

`Authorization: Bearer mr_…` (ADR-042). A key is created by a person, carries
scopes, and may be restricted to some accounts; its rate limit and daily budget
are enforced. Some methods are never available to a key (each method's section
says so), and a key cannot reach `/jmap/download`. AI tools that sign in through
OAuth receive `mra_` access tokens for the MCP endpoint only (ADR-050); those are
not accepted on `/jmap`.

## First-party app tokens (Mailroom's own apps)

An app signs in through the browser with the person's normal sign-in (ADR-061):
the authorization-code flow with PKCE, with a first-party `client_id` (the URL of
the app's published metadata document) that the server's operator has listed.

- `POST /oauth/token` with `grant_type=authorization_code` gives an access token
  (`mrd_…`, 1 hour) and a refresh token (`mrdr_…`, rotated on every use, each
  valid for 30 days unused).
- `Authorization: Bearer mrd_…` on every request.
- `POST /oauth/token` with `grant_type=refresh_token`, the refresh token,
  `client_id`, and an `attempt_id` (a random value of 16 to 128 URL-safe
  characters, reused when that refresh request is retried). A used refresh token
  presented again is reuse and signs the device out, except the same
  `attempt_id` within 60 seconds, which gets the same new pair back.
- Only an `invalid_grant` from the refresh grant means the device is signed out.
  A 401 from a resource route means "refresh"; a 5xx,
  `temporarily_unavailable` or a network failure means "try again later".
- `POST /oauth/revoke` with the refresh token signs the device out.

### Finding the server

An app asks for a server's address or an email address (ADR-078). The client
package's `findServer` does the following.

1. For an email address it asks `https://<domain>/.well-known/jmap`. The domain is
   its own server when that answers, or it redirects to the server (RFC 8620
   section 2.2). The part before the @ is not sent.
2. It reads `https://<server>/.well-known/oauth-authorization-server` (RFC 8414).
   `issuer` must be exactly the address it asked, and every address in the document
   must be on that server.
3. The document must have `"mailroom_app_sign_in": true`. Mailroom adds this member
   while app sign-in is on (from 2.5.0).

Only https is used, and a redirect in step 2 is refused. `findServer` throws
`ServerNotFound` with a `reason`: `notAnAddress`, `insecure`, `unreachable`,
`noServer`, `notMailroom` or `wrongServer`. Before it opens the browser, an app shows
the host it found by itself and in full. When `outsideMailDomain` is true, it also says
which domain named that host.

A device is listed under `urn:mailroom:devices` with `kind: "app"`, and some
methods are not available to a device (each method's section says so). The
client package's `createDeviceAuth` implements all of the above.
