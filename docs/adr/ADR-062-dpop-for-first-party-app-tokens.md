# ADR-062: Sender-constrained app tokens (DPoP)

- **Status:** Accepted (2026-12-10; the operator accepted all five decisions, Q119).
- **Issue:** #94 (ADR-061 increment 4)
- **Builds on:** ADR-061 (first-party app sign-in), ADR-060 (client-core host
  interfaces), ADR-050 (the token endpoint)

## Context

ADR-061 gives each app install its own device with rotating refresh tokens,
reuse detection and per-request revocation. Its threat table names the gap it
leaves (§7): **a thief who copies a refresh token and uses it before the app
does, while the app stays offline, holds the device** until the user signs it
out or the app's next refresh trips reuse. Q114 decided that sender-constrained
tokens are **required before the first public app-store release, not for test
builds**. This ADR is how.

DPoP (RFC 9449) binds a token to a key pair the app holds. Every request that
presents the token also presents a short-lived proof (a JWT signed with the
private key, naming the HTTP method and URL), so a copied token is useless
without the key. If the key lives in the phone's secure hardware and cannot be
exported, a backup, a log or a malicious library that reads the token gets
nothing it can use.

## Decision

### 1. The key

- **One key pair per device**, generated on the device when the app signs in,
  in the platform's secure hardware where it exists (Secure Enclave on iOS,
  StrongBox or the hardware-backed Keystore on Android) and **non-exportable**.
  A platform without secure hardware keeps it in the OS keystore, still
  non-exportable.
- **ES256 (P-256) only.** It is what every platform's secure hardware signs
  with. The server refuses any other `alg`, and `none`.
- The key never leaves the device and is deleted by ADR-059's terminal wipe.
- **No key attestation is required, and none may be added without a new ADR.**
  The server checks only that requests are signed by the key the device was
  bound to. It never asks the phone to prove where that key lives (Android key
  attestation, Apple App Attest, Play Integrity). Attestation is checked against
  the platform vendor's certificate chain and verified-boot policy, so requiring
  it would refuse phones running a de-Googled Android distribution such as
  GrapheneOS, CalyxOS or LineageOS, and phones without Google Play services,
  for little gain on a self-hosted server. The binding works the same on all of
  them: they provide the same Android Keystore, and on Pixel hardware
  GrapheneOS backs it with the same secure element as stock Android.

### 2. Binding at sign-in

- The authorization request may carry `dpop_jkt` (RFC 9449 §10), the JWK
  thumbprint of the device's public key, so the code itself is bound.
- The code grant must carry a DPoP proof whose key thumbprint equals
  `dpop_jkt` when one was sent. The thumbprint is stored on the device's
  session row (`app.sessions.dpop_jkt`, a new nullable column in the next
  migration). From then on the device is **bound**: every token it holds needs
  proofs from that key.

### 3. What is bound

- **The refresh token** (the long-lived credential): every refresh grant needs a
  proof from the device's key.
- **The access tokens too**: every resource request needs a proof with `ath`
  (the hash of the access token). Without this, a copied access token is good
  for up to an hour. The cost is one ES256 signature per request, which secure
  hardware does in milliseconds. Access tokens issued to a bound device have
  `token_type: "DPoP"`, and requests use `Authorization: DPoP <token>`.

### 4. Verifying a proof (the server)

A proof is accepted only when all of these hold: `typ` is `dpop+jwt`; `alg` is
`ES256`; the header's `jwk` is a public P-256 key whose thumbprint is the
device's `dpop_jkt`; the signature verifies; `htm` and `htu` match the request
(the `htu` compared without query and fragment, against the server's public
origin); `iat` is within 60 seconds of the server's clock; `jti` has not been
seen for that key in the last 5 minutes; for a resource request, `ath` is the
access token's hash; and at the token endpoint, `nonce` is a current server
nonce.

- **Replay cache:** `(dpop_jkt, jti)` rows with a 5-minute expiry in a small
  table (several server processes share one database), swept with the device
  sweep.
- **Server nonce at the token endpoint** (RFC 9449 §8): the endpoint answers a
  proof without a fresh nonce with `use_dpop_nonce` and a `DPoP-Nonce` header,
  and the app retries once with it. That stops proofs signed in advance on a
  compromised phone from being used later. Resource requests do not need a nonce
  (`iat` and `jti` bound them already), to save a round trip per request.

### 5. A refresh token presented with the wrong key

That is a stolen refresh token by definition: the rightful app has the key. The
refresh is refused with `invalid_grant` **and the device is revoked**, with the
same audit row, Activity entry and alert as reuse (ADR-061 §5). The thief can
sign the device out, which they already could by causing reuse; they cannot sign
in.

### 6. Which apps must use it

- A first-party client entry gains a `dpop=required` flag (beside its pin in
  `MAILROOM_APP_CLIENTS`). For a required client, a code grant without a proof
  is `invalid_dpop_proof`, and the device is always bound.
- **Every published (app-store) build is listed `dpop=required`.** Development
  and test builds may omit it, as Q114 decided. A device created before its
  client became required has no `dpop_jkt`. On its next refresh it is refused
  with `invalid_grant` and signs in again, bound. There is no silent upgrade of
  an unbound token to a bound one.

### 7. Client-core

- A new host interface **`DpopSigner`**: `jwk(): JsonWebKey` (the public key) and
  `sign(header, payload): Promise<string>` (a compact JWS from the platform's
  secure key). The app implements it with the platform's crypto. The package
  never sees a private key.
- **`AuthProvider.headers(request)`** gains an optional `{ method, url }`
  argument, so a provider can sign a proof per request. That is additive
  (ADR-060 §3.4: a new optional parameter); `authorizedFetch` passes it, and
  `cookieAuth` ignores it.
- `createDeviceAuth` takes an optional `signer`. With one, it sends a proof
  (with `ath`) on every request and at the token endpoint, handles
  `use_dpop_nonce` with one retry, and uses `Authorization: DPoP`. Without one it
  behaves as today, which an unbound test build still needs.
- `fetchEventStream` already goes through `authorizedFetch`, so the event stream
  is covered.

### 8. Negative controls that must exist

Each of these must make a named test go red, and the test must be shown to fail
when the check is removed:
- a proof signed by another key;
- a reused `jti`;
- `iat` outside ±60 seconds;
- a wrong `htm` or `htu`;
- a missing or wrong `ath`;
- `alg: none`, or `HS256` with the public key as the secret;
- a token-endpoint proof without a current nonce;
- a refresh with the wrong key, which must also revoke the device;
- a bound access token sent as `Bearer` with no proof;
- a required client's code grant without a proof.

## Consequences

- A copied refresh token or access token is useless without the device's key, so
  ADR-061's residual risk for stolen tokens is closed for bound devices.
- One signature per request on the phone, and one extra round trip per refresh
  for the nonce.
- A small table and a new nullable column; no change for browsers, API keys or
  AI-tool tokens.
- Existing unbound devices of a client that becomes required must sign in again,
  once.
- Works on alternative Android distributions and on phones without Google Play
  services, because nothing here depends on Google's services or on
  attestation (section 1).

## Decisions for the operator (decided: Q119, 2026-12-10)

The operator accepted all five recommendations below as written.

1. **Bind access tokens as well as refresh tokens.** Recommendation: yes.
   Alternative: refresh tokens only. That is simpler and saves a signature per
   request, but leaves a copied access token usable for up to an hour.
2. **A refresh with the wrong key revokes the device.** Recommendation: yes, with
   the alert. Alternative: refuse it but keep the device. That is kinder to a
   confused app, but lets a thief probe without consequence.
3. **A server nonce at the token endpoint.** Recommendation: yes, at the token
   endpoint only. Alternative: everywhere (stronger against pre-signed proofs, at
   a round trip per request), or nowhere.
4. **Enforcement per client, required for every published build.**
   Recommendation: as section 6. Alternative: required for every first-party
   client, including test builds.
5. **ES256 only.** Recommendation: yes. Alternative: also EdDSA (Ed25519), which
   some platforms' secure hardware does not support.

## References

RFC 9449 (DPoP) · RFC 7638 (JWK thumbprint) · RFC 7515 (JWS) · ADR-061 §4, §7,
increment 4 · ADR-060 §2, §3.4 · Q114 decision 3.
