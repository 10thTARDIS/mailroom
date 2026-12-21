---
urn: urn:mailroom:pgp
stability: stable
revision: 2
---
# OpenPGP keys (`urn:mailroom:pgp`)

Signing outgoing mail, encrypting to correspondents, and the keys behind both.
The person's **own keys** (`UserKey`) are held by a separate crypto process: the
application never holds a private key it could use. The methods here report
facts about those keys (never the key material), generate, import, extend,
revoke, retire, bind and publish them, and replace one with a new key. The keys
of **correspondents** (`ContactKey`) are public keys the server has learned
(from Autocrypt headers, WKD, a keyserver, or the person's own import) and holds
to encrypt to.

Most write methods are for a person in a browser: API keys and first-party app
devices may not call them.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |
| 2 | 2.2.0 | The `smime` Email property: which S/MIME form a message shows. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `signing` | Boolean | Whether this server can sign outgoing mail at all (a crypto process is wired). Server-wide: a client needs this **and** a non-null `Identity.signingKeyId` before it says "Will sign". |
| `encrypt` | Boolean | Whether this server can encrypt outgoing mail at all. Per identity it still needs `Identity.signingKeyId`. |
| `keyManagement` | Boolean | Whether the own-key methods that need custody (`UserKey/generate`, `/import`, `/extend`, `/revoke`, `/export`, `/replace`) can be called. When false they answer `keyManagementUnavailable`. |
| `keyExpiryWarningDays` | UnsignedInt | The one threshold (30) the server's `expiringSoon` flags use, so a client's own wording ("expires in 12 days") agrees with them. |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

The three booleans are **instance state, filled in live** by the session
builder in both the top-level `capabilities` and the per-account
`accountCapabilities`. A `false` is the fail-safe: a server that cannot sign
under-promises rather than promising a signature it cannot produce.

```json
"urn:mailroom:pgp": { "signing": true, "encrypt": true, "keyManagement": true, "keyExpiryWarningDays": 30, "revision": 2, "stability": "stable" }
```

## Email property: smime

`Email/get` accepts `smime` in `properties`. It says which S/MIME form the message
shows, so an app can say the same thing the web app does. Like the other body
properties it is read from the stored message when a body property is asked for.
Nothing is fetched, checked or opened.

| Value | Meaning |
|---|---|
| `null` | The message shows no S/MIME form. |
| `{ "form": "signed", "signaturePartId": "2" }` | `multipart/signed` with `protocol=application/pkcs7-signature`. The body is readable. `signaturePartId` is the `partId` of the signature part (`smime.p7s`), so an app can list it as the signature. It is still an entry of `attachments`. It is `null` when the container has no signature part. |
| `{ "form": "encrypted", "signaturePartId": null }` | `application/pkcs7-mime` with `smime-type=enveloped-data`, no `smime-type`, or the name `smime.p7m`. Mailroom cannot open it. The `smime.p7m` part stays downloadable, and the message has no preview and no search text. |
| `{ "form": "opaqueSigned", "signaturePartId": null }` | `application/pkcs7-mime` with `smime-type=signed-data`. Mailroom cannot open it. The `smime.p7m` part stays downloadable. |

**The value is the sender's label, never a verdict.** Mailroom does not check
S/MIME signatures and does not open S/MIME mail, so the property has no
`verified`, signer or trust field, and an app must not show one. The
`smime-type` parameter is written by the sender. Where one message has several
forms, the outermost one is reported. Other `smime-type` values (for example
`certs-only`) give `null`.

Suggested wording, the same as the web app:

| Form | Text |
|---|---|
| `signed` | Signed with S/MIME. Mailroom doesn't check S/MIME signatures. |
| `encrypted` | Encrypted with S/MIME. Mailroom can't open it. Open it in a mail app that has your S/MIME certificate. |
| `opaqueSigned` | Signed with S/MIME in a form Mailroom can't open. |

An AI assistant that reads a message through `read_message` gets the same
wording in its `smime` field, with `signatureChecked: false`.

Operators can count the forms in their own mail with `mailroom-admin smime-report`.

## Methods

Every method takes an optional `accountId` that must be the caller's own;
anything else is `accountNotFound`. API keys can call **none** of these methods
(all are session-only or not opened to keys: `forbidden`). For first-party app
devices, each section says which are allowed; a denied call is
`browserRequired`. Methods that call the crypto process answer `serverFail` when
it cannot be reached, and `rateLimited` when it refuses.

Common method errors on the own-key write methods: `keyManagementUnavailable`
(no crypto process wired), `rateLimited` (generate, import, export and replace
share a per-person limit of a burst of 5, then one per minute; extend is cheap
and revoke is never limited, on purpose), `notFound` ("no such key"),
`invalidArguments`.

### UserKey/get

The person's own keys: **public facts only**, never private or public key bytes.
There is no `UserKey/changes`: `state` is a hash of the rows and of the
clock-derived flags, good for "did anything change since I last asked", not a
change cursor.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `ids` | Id[] or null | no | `null` or absent returns every key. |
| `properties` | String[] or null | no | UserKey properties to return; `id` is always returned. |

**Response**: `accountId`, `state`, `list` (UserKey[]), `notFound` (String[]),
and the instance's WKD facts: `wkdConfigured` (Boolean: whether this server
publishes keys over WKD) and `wkdDomain` (String or null: the mail domain it
publishes for).

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`.

**Who may call it**: a person and an app device.

Example request:

```json
["UserKey/get", { "ids": null, "properties": ["fingerprint", "usable", "canSign", "expiresAt"] }, "c1"]
```

Example response:

```json
["UserKey/get", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "state": "9f2c4a7b1d3e5f60",
  "list": [{ "id": "01JEXAMPLEKEY00000000000A", "fingerprint": "0000000000000000000000000000000000000000",
    "usable": true, "canSign": true, "expiresAt": "2028-12-10T00:00:00Z" }],
  "notFound": [],
  "wkdConfigured": true,
  "wkdDomain": "example.com"
}, "c1"]
```

### UserKey/generate

Makes a new key for one of the person's **fixed** identities. The name and
address on the key come from the identity, never from free text. The key is
generated and held by the crypto process.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `identityId` | Id | yes | A fixed (single-address) identity. |
| `expiresDays` | UnsignedInt or null | no | Days until expiry, 0 to 3650; 0 means never. Absent or null is the server default (two years). Not with `expiresAt`. |
| `expiresAt` | String | no | An exact expiry: a date `YYYY-MM-DD` (the end of that day, UTC) or a date-time. At least one day and at most 3650 days ahead. Not with `expiresDays`. |
| `bind` | Boolean | no | Also make the new key the identity's signing key, in a second step after the key exists. |

**Response**: `accountId`, `id` (the new key's id), `fingerprint`, `boundTo`
(identity id when `bind` was true, else `null`), `key` (UserKey).

**Errors**: `invalidArguments` (bad identity id, both expiry arguments, expiry out of range, or the crypto process refused the request), `notFound`
(no such identity or key), `wildcardIdentity` (a domain wildcard has no single
address), `keyManagementUnavailable`, `rateLimited`, `serverFail`. If `bind`
fails after the key was made, the key exists unbound and the error is reported.

**Who may call it**: a person only (`browserRequired` for an app device).

Example request:

```json
["UserKey/generate", { "identityId": "01JEXAMPLEIDENTITY000000000", "expiresDays": 730, "bind": true }, "c1"]
```

Example response:

```json
["UserKey/generate", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "id": "01JEXAMPLEKEY00000000000B",
  "fingerprint": "0000000000000000000000000000000000000000",
  "boundTo": "01JEXAMPLEIDENTITY000000000",
  "key": { "id": "01JEXAMPLEKEY00000000000B", "kind": "pgp", "usable": true, "canSign": true }
}, "c1"]
```

(`key` is the full UserKey object; abbreviated here.)

### UserKey/import

Hands the person's own **private** key to the crypto process, which keeps it.
The private key travels **in** on this call and is never logged, echoed or
stored by the API layer.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `privateKey` | String | yes | An ASCII-armored private key block, or the base64 of a binary secret key. At most 512 KiB of text. A public key block is refused. |
| `passphrase` | String | no | Unlocks a protected key. Never logged, echoed or stored. |

**Response**: `accountId`, `id`, `fingerprint`, `alreadyStored` (Boolean: that
fingerprint was already held; `id` names the existing key), `key` (UserKey).

**Errors**: `invalidArguments` (not valid JSON for the method; `privateKey`
missing), `tooLarge`, `publicKeyRefused` (a public key was given), `invalidKey`
(unreadable, or the crypto process refused it), `keyManagementUnavailable`,
`rateLimited`, `serverFail`.

**Who may call it**: a person only.

Example request:

```json
["UserKey/import", { "privateKey": "-----BEGIN PGP PRIVATE KEY BLOCK-----\n...\n-----END PGP PRIVATE KEY BLOCK-----", "passphrase": "example-passphrase" }, "c1"]
```

Example response:

```json
["UserKey/import", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "id": "01JEXAMPLEKEY00000000000C",
  "fingerprint": "0000000000000000000000000000000000000000", "alreadyStored": false,
  "key": { "id": "01JEXAMPLEKEY00000000000C", "kind": "pgp", "origin": "imported" }
}, "c1"]
```

### UserKey/set

Changes the **store-only** facts of a key: which identity it is bound to (its
signing key), whether it is published over WKD, and whether it is retired.
Keys are made by `UserKey/generate` and `/import` and are never destroyed.

Each update changes **one** of `identityId`, `wkdPublished`, `decryptOnly` (the
one exception: `decryptOnly: true` together with `identityId: null` retires and
unbinds in one step). An empty patch is a no-op.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `ifInState` | String | no | A mismatch is `stateMismatch`. |
| `create` | Map | no | Every entry is refused (`forbidden`). |
| `update` | Map of Id to patch | no | Patch: `identityId` (Id binds the key as that identity's signing key; `null` unbinds), `wkdPublished` (Boolean), `decryptOnly` (`true` retires the key: it still decrypts, it no longer signs or is advertised; `false` is a no-op unless the key is retired, which is refused). |
| `destroy` | Id[] | no | Every id is refused (`forbidden`). |

**Response**: `accountId`, `oldState`, `newState`, and the maps `updated`,
`notUpdated`, `notCreated`, `notDestroyed`. A map with no entries is `null`;
`created` and `destroyed` are always `null` (not `{}` and `[]`). `updated[id]`
is `null`, except after a bind to a fixed identity, where it is
`{ "boundAddressListed": Boolean, "warning": "addressNotInKey" }` (`warning`
only when `boundAddressListed` is false): the binding was made, but the key does
not name the address it signs for, and correspondents' clients may refuse or
flag it.

**Method errors**: `invalidArguments`, `accountNotFound`, `stateMismatch`,
`serverFail`.

**Set errors**

| Type | When |
|---|---|
| `forbidden` | On `create` or `destroy`. |
| `notFound` | The id does not parse or is not one of the person's keys. |
| `invalidPatch` | The patch is not an object. |
| `invalidProperties` | An unsupported or mistyped property; `identityId` not an id or no such identity. |
| `oneChangeAtATime` | More than one of the three properties changed in one update (other than retire and unbind). |
| `keyIsDefault` | Retiring a key that is an identity's signing key without unbinding it. |
| `keyIsPublished` | Unbinding a key that is published in WKD; unpublish it first. |
| `keyRetired` | Binding a retired or revoked key. |
| `retireIsPermanent` | `decryptOnly: false` on a retired key. |
| `wkdNotConfigured` | Publishing while the server does not publish keys over WKD. |
| `notPublishable` | Publishing a key that is not bound, is bound to a wildcard, is bound to an address at another domain than the one the server publishes for, or that the store refuses. |

**Who may call it**: a person only.

Example request:

```json
["UserKey/set", { "update": { "01JEXAMPLEKEY00000000000B": { "wkdPublished": true } } }, "c1"]
```

Example response:

```json
["UserKey/set", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "oldState": "9f2c4a7b1d3e5f60", "newState": "1a2b3c4d5e6f7081",
  "created": null, "updated": { "01JEXAMPLEKEY00000000000B": null }, "destroyed": null,
  "notCreated": null, "notUpdated": null, "notDestroyed": null
}, "c1"]
```

### UserKey/extend

Moves a key's expiry later (the crypto process re-signs it).

**Arguments**: `accountId` (optional), `id` (Id, required), and exactly one of
`days` (1 to 3650, from now) or `expiresAt` (as in `UserKey/generate`).

**Response**: `accountId`, `id`, `expiresAt` (UTCDate or null), `key` (UserKey).

**Errors**: `invalidArguments` (neither or both of `days` and `expiresAt`, a
value out of range, or the crypto process refused), `notFound`,
`keyManagementUnavailable`, `rateLimited`, `serverFail`.

**Who may call it**: a person only.

Example request:

```json
["UserKey/extend", { "id": "01JEXAMPLEKEY00000000000B", "days": 365 }, "c1"]
```

Example response:

```json
["UserKey/extend", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "id": "01JEXAMPLEKEY00000000000B",
  "expiresAt": "2027-12-10T00:00:00Z", "key": { "id": "01JEXAMPLEKEY00000000000B", "expiresAt": "2027-12-10T00:00:00Z" }
}, "c1"]
```

### UserKey/revoke

Revokes a key with a revocation certificate (permanent).

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `id` | Id | yes | |
| `reason` | String | yes | `"compromised"`, `"superseded"` or `"retired"`. |
| `confirm` | String | yes | The last 8 hex digits of the key's fingerprint; the crypto process checks it against the key it resolved. |

**Response**: `accountId`, `id`, `revokedAt` (UTCDate or null), `key` (UserKey).

**Errors**: `invalidArguments` (bad reason or confirm, or the crypto process
refused, for example a wrong `confirm`), `notFound`,
`keyManagementUnavailable`, `serverFail`. Revoke is never rate limited.

**Who may call it**: a person only.

Example request:

```json
["UserKey/revoke", { "id": "01JEXAMPLEKEY00000000000B", "reason": "superseded", "confirm": "00000000" }, "c1"]
```

Example response:

```json
["UserKey/revoke", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "id": "01JEXAMPLEKEY00000000000B",
  "revokedAt": "2026-12-10T09:00:00Z", "key": { "id": "01JEXAMPLEKEY00000000000B", "revokedAt": "2026-12-10T09:00:00Z", "usable": false }
}, "c1"]
```

### UserKey/export

Returns the person's own key, **including its private part**, so they can keep a
backup or move it to another program. The private packets are **encrypted under
a passphrase the person supplies in the request** (at least 12 characters, which
the crypto process uses to wrap the key); the wrapped key comes back inline in
the response as `armoredKey`, and nothing is written to a blob. The passphrase is
never logged or stored. Anyone who obtains both the response and the passphrase
holds the key, so treat the response as a secret and do not log it.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `id` | Id | yes | |
| `passphrase` | String | yes | At least 12 characters. |

**Response**: `accountId`, `id`, `fingerprint`, `armoredKey` (String: the key
armored, with its secret packets encrypted under `passphrase`), `fileName`
(String: a suggested name, `mailroom-key-<last 8 fingerprint hex>.asc`).

**Errors**: `invalidArguments` (not valid JSON for the method; passphrase too
short; or the crypto process refused), `notFound`, `keyManagementUnavailable`,
`rateLimited`, `serverFail`.

**Who may call it**: a person only.

Example request:

```json
["UserKey/export", { "id": "01JEXAMPLEKEY00000000000B", "passphrase": "example-passphrase-1234" }, "c1"]
```

Example response:

```json
["UserKey/export", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "id": "01JEXAMPLEKEY00000000000B",
  "fingerprint": "0000000000000000000000000000000000000000",
  "armoredKey": "-----BEGIN PGP PRIVATE KEY BLOCK-----\n...\n-----END PGP PRIVATE KEY BLOCK-----",
  "fileName": "mailroom-key-00000000.asc"
}, "c1"]
```

### UserKey/replace

Makes a new key for a bound key's address, puts it in the old key's place
(binds it, publishes it if the old key was published and this server serves the
address), and retires the old key, in one step. By default the old key
**certifies** the new one (signs the new key's user ID), so correspondents'
Mailroom shows a vouched-for rotation; the link between the two fingerprints is
then public and permanent.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `id` | Id | yes | The old key. It must be bound, not retired, not revoked, and be its address's signing key. |
| `expiresDays` / `expiresAt` | | no | As in `UserKey/generate`. |
| `certify` | Boolean | no | Default true. `false` opts out of certifying the new key with the old one. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | |
| `id` | Id | The new key. |
| `replacedId` | Id | The old key. |
| `fingerprint` | String | The new key's fingerprint. |
| `published` | Boolean | Whether the new key was published over WKD. |
| `boundTo` | Id | The identity the new key is bound to. |
| `key`, `oldKey` | UserKey | Both keys, after the change. |
| `certified` | Boolean | Whether the old key certified the new one. |
| `certifyReason` | String or null | Why not, when a certifier was named and did not certify: `"oldKeyExpired"`, `"oldKeyRevoked"`, `"oldKeyRetired"`, `"oldKeyUnusable"`. |

An old key that has lapsed never refuses the replacement; it just cannot
certify.

**Errors**: `keyRevoked`, `keyRetired`, `keyNotBound` (including "another key is
bound there" and "unbound meanwhile"), `wildcardIdentity`, `notFound`,
`invalidArguments`, `keyManagementUnavailable`, `rateLimited`, `serverFail`.
These refusals come before anything is generated. If the final store step fails
after generation, the new key exists unbound, the old key is unchanged, and the
description names the new key.

**Who may call it**: a person only.

Example request:

```json
["UserKey/replace", { "id": "01JEXAMPLEKEY00000000000B", "expiresDays": 730 }, "c1"]
```

Example response:

```json
["UserKey/replace", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "id": "01JEXAMPLEKEY00000000000D", "replacedId": "01JEXAMPLEKEY00000000000B",
  "fingerprint": "0000000000000000000000000000000000000000", "published": true, "boundTo": "01JEXAMPLEIDENTITY000000000",
  "key": { "id": "01JEXAMPLEKEY00000000000D", "usable": true }, "oldKey": { "id": "01JEXAMPLEKEY00000000000B", "decryptOnly": true },
  "certified": true, "certifyReason": null
}, "c1"]
```

### RecipientKey/lookup

"Can I encrypt to these addresses, and with what?" A computed read that a
compose window asks before it offers an Encrypt switch. It returns facts and
**never the key**. For an address with no usable stored key, and with `wkd` true
(the default), the server looks the key up over WKD (bounded in time and
number); a key found is stored with source `wkd` and is what a later send
encrypts to. Sending itself never touches the network.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `addresses` | String[] | yes | 1 to 50 plain email addresses (duplicates are folded). More than 50 is `requestTooLarge`. |
| `wkd` | Boolean | no | Default true. `false` consults only stored keys. |

**Response**: `accountId`, `list` (RecipientKey[], one per distinct address, in
request order).

**Errors**: `invalidArguments` (no addresses, or one is not a plain address),
`requestTooLarge`, `accountNotFound`, `serverFail`.

**Who may call it**: a person and an app device.

Example request:

```json
["RecipientKey/lookup", { "addresses": ["pat@example.net"] }, "c1"]
```

Example response:

```json
["RecipientKey/lookup", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "list": [{
    "address": "pat@example.net", "usable": true, "fingerprint": "0000000000000000000000000000000000000000",
    "source": "wkd", "wkd": "found", "keyChanged": false, "pinnedFingerprint": null,
    "expiresAt": "2028-01-01T00:00:00Z", "expiringSoon": false, "reason": null, "expiredAt": null
  }]
}, "c1"]
```

### ContactKey/get

The correspondent keys the server holds, with what their packets say. Public
facts only.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `contactIds` | Id[] or null | no | The contacts whose keys to list; `null` or absent lists every key. |
| `includeRemoved` | Boolean | no | Also list keys the person removed (they carry `removedAt`). |

**Response**: `accountId`, `state` (a hash of the list), `list` (ContactKey[]),
`notFound` (String[]: contact ids that do not parse or do not exist).

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`.

**Who may call it**: a person and an app device.

Example request:

```json
["ContactKey/get", { "contactIds": ["01JEXAMPLECONTACT0000000A"] }, "c1"]
```

Example response:

```json
["ContactKey/get", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "state": "0123456789abcdef",
  "list": [{ "id": "01JEXAMPLECKEY0000000000A", "contactId": "01JEXAMPLECONTACT0000000A",
    "fingerprint": "0000000000000000000000000000000000000000", "kind": "pgp", "source": "autocrypt",
    "authenticated": true, "refused": false, "pinned": true, "pinnedFor": ["pat@example.net"],
    "addresses": ["pat@example.net"], "createdAt": "2025-01-01T00:00:00Z", "fetchedAt": "2026-12-01T00:00:00Z",
    "expiresAt": null, "expired": false, "revoked": false, "usable": true, "expiringSoon": false,
    "hasEncryptionKey": true, "removedAt": null,
    "userIds": [{ "name": "Pat Example", "email": "pat@example.net", "revoked": false, "primary": true }] }],
  "notFound": []
}, "c1"]
```

### ContactKey/set

Removes a correspondent key (soft delete, recorded in its history). Create and
update are refused: add a key with `ContactKey/import`, and trust or refuse one
with `ContactKey/decide`.

**Arguments**: `accountId` (optional), `create` (refused: `forbidden`),
`update` (refused: `forbidden`), `destroy` (Id[] of ContactKey ids),
`ifInState` (optional: the `state` from `ContactKey/get`; a mismatch is
`stateMismatch`, and nothing is removed).

**Response**: `accountId`, `oldState`, `newState` (the same hash as
`ContactKey/get`'s `state`), `destroyed` (String[]; `null` when none),
`notCreated`, `notUpdated`, `notDestroyed` (maps; `null` when none), and
`created` and `updated` always `null`.

**Method errors**: `invalidArguments`, `accountNotFound`, `serverFail`.
**Set errors**: `forbidden` (create, update), `notFound` ("no such key").

**Who may call it**: a person only (`browserRequired` for an app device).

Example request:

```json
["ContactKey/set", { "destroy": ["01JEXAMPLECKEY0000000000A"] }, "c1"]
```

Example response:

```json
["ContactKey/set", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "oldState": "0123456789abcdef", "newState": "fedcba9876543210",
  "created": null, "updated": null, "destroyed": ["01JEXAMPLECKEY0000000000A"],
  "notCreated": null, "notUpdated": null, "notDestroyed": null
}, "c1"]
```

### ContactKey/history

A held key's history: when it was first seen, renewed, updated, revoked,
pinned, refused or removed.

**Arguments**: `accountId` (optional), `id` (Id, required: a ContactKey id).

**Response**: `accountId`, `id`, `list` (ContactKeyEvent[]).

**Errors**: `invalidArguments` (bad id), `notFound` ("no such key"),
`accountNotFound`, `serverFail`.

**Who may call it**: a person and an app device.

Example request:

```json
["ContactKey/history", { "id": "01JEXAMPLECKEY0000000000A" }, "c1"]
```

Example response:

```json
["ContactKey/history", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "id": "01JEXAMPLECKEY0000000000A",
  "list": [{ "kind": "first_seen", "source": "autocrypt", "at": "2025-01-01T00:00:00Z", "expiresAt": null }]
}, "c1"]
```

### ContactKey/import

The person imports a correspondent's **public** key for an address, which also
pins it for that address. A key that carries secret material is refused and not
stored.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `address` | String | yes | A plain email address the key must name. |
| `publicKey` | String | yes | An ASCII-armored public key block, or the base64 of a binary key. The text may be at most 512 KiB; the key itself at most 256 KiB. |
| `dryRun` | Boolean | no | Validate and report the fingerprint and user ID; store nothing. |

**Response**: `accountId`, `address` (normalized), `fingerprint`, `userId`
(String: the user ID naming the address), `pinnedFingerprint` (String or null;
always `null` with `dryRun`), and `dryRun: true` when it was a dry run.

**Errors**

| Type | When |
|---|---|
| `invalidArguments` | Not a plain address; `publicKey` missing. |
| `tooLarge` | The key is over the size cap. |
| `secretKeyRefused` | The input carries secret-key material; nothing is stored. |
| `keyDoesNotNameAddress` | No valid, non-revoked user ID has this email. |
| `noEncryptionSubkey` | Nothing in the key can be encrypted to. |
| `keyExpiredOrRevoked` | The key, or its only encryption subkey, is expired or revoked. |
| `invalidKey` | Unreadable, not base64, or more than one key in the input. |
| `ownAddress` | The address is one the person sends as; a key for it belongs in their own keys. |
| `accountNotFound`, `serverFail` | |

**Who may call it**: a person only (trusting a correspondent's key is a person's
decision).

Example request:

```json
["ContactKey/import", { "address": "pat@example.net", "publicKey": "-----BEGIN PGP PUBLIC KEY BLOCK-----\n...\n-----END PGP PUBLIC KEY BLOCK-----", "dryRun": true }, "c1"]
```

Example response:

```json
["ContactKey/import", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "address": "pat@example.net",
  "fingerprint": "0000000000000000000000000000000000000000", "userId": "Pat Example <pat@example.net>",
  "dryRun": true, "pinnedFingerprint": null
}, "c1"]
```

### ContactKey/decide

The person's answer to "this sender's key is not the one I had" (a key changed).
It only decides about a key the server **already holds** for the address.

- `trust`: the key becomes the pin for the address and an eligible key of
  source `manual`; a refusal is cleared. Encryption then proceeds to the new
  key. The key must name the address.
- `keep`: the key is recorded as refused and never encrypted to. The pin is
  untouched, so encryption keeps using the old key.

Deciding again is idempotent; `trust` after `keep` reverses it.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `address` | String | yes | A plain email address. |
| `fingerprint` | String | yes | A key held under the contact that owns `address`. |
| `decision` | String | yes | `"trust"` or `"keep"`. |

**Response**: `accountId`, `address`, `fingerprint` (upper-cased), `decision`,
`pinnedFingerprint` (String or null).

**Errors**: `invalidArguments` (bad address, missing fingerprint, or decision not
`trust` or `keep`), `notFound` (no key held for that address, or no such
fingerprint), `keyDoesNotNameAddress` (`trust` only), `accountNotFound`,
`serverFail`.

**Who may call it**: a person only.

Example request:

```json
["ContactKey/decide", { "address": "pat@example.net", "fingerprint": "0000000000000000000000000000000000000000", "decision": "trust" }, "c1"]
```

Example response:

```json
["ContactKey/decide", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "address": "pat@example.net",
  "fingerprint": "0000000000000000000000000000000000000000", "decision": "trust",
  "pinnedFingerprint": "0000000000000000000000000000000000000000"
}, "c1"]
```

### ContactKey/refresh

"Check for an updated key": re-fetches a held correspondent key over WKD and
merges any renewal. A different key served for the address is stored but is
**never chosen for encryption silently**: when no pin exists, the held key is
pinned first, so the new key surfaces as `keyChanged` and waits for
`ContactKey/decide`.

Limits: per person (a burst of 10, then one every 30 seconds), per domain across
all people (a burst of 10, then one every 6 seconds), and per key (not sooner
than 15 minutes after the last check). A refusal is `rateLimited` and touches
nothing. It looks up at most 3 addresses, those the key names that are also the
contact's, else the contact's own.

**Arguments**: `accountId` (optional), `id` (Id, required: a ContactKey id).

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId`, `id` | Id | |
| `result` | String | See Vocabularies. |
| `checkedAt` | UTCDate | |
| `key` | ContactKey | The held key after the check. |
| `addresses` | Object[] | `{address, outcome}` per address looked up; `outcome` is a WKD outcome (see Vocabularies). |
| `newFingerprint` | String | Present only when `result` is `differentKey`. |
| `newKeyId` | Id | Present only when that new key was stored. |

**Errors**: `invalidArguments` (bad id, or the key names no address WKD could be
asked about), `notFound`, `wkdUnavailable` (no WKD fetcher wired), `rateLimited`,
`accountNotFound`, `serverFail`.

**Who may call it**: a person only (`browserRequired` for an app device).

Example request:

```json
["ContactKey/refresh", { "id": "01JEXAMPLECKEY0000000000A" }, "c1"]
```

Example response:

```json
["ContactKey/refresh", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "id": "01JEXAMPLECKEY0000000000A",
  "result": "unchanged", "checkedAt": "2026-12-10T09:00:00Z",
  "key": { "id": "01JEXAMPLECKEY0000000000A", "usable": true },
  "addresses": [{ "address": "pat@example.net", "outcome": "found" }]
}, "c1"]
```

## Objects

### UserKey

| Property | Type | Description |
|---|---|---|
| `id` | Id | |
| `identityId` | Id or null | The identity this key is bound to (its signing key), if any. |
| `kind` | String | `"pgp"`. |
| `fingerprint` | String | |
| `wkdPublished` | Boolean | Published over WKD at its bound address. |
| `decryptOnly` | Boolean | Retired: it still decrypts, but no longer signs or is advertised. Permanent. |
| `createdAt` | UTCDate | |
| `revokedAt` | UTCDate or null | |
| `expiresAt` | UTCDate or null | When the key stops being usable; `null` for never. |
| `expired` | Boolean | Computed from the key's packets at the time of the call. |
| `usable` | Boolean | Not retired, not revoked, and fit to advertise in an outgoing Autocrypt header. |
| `expiringSoon` | Boolean | Usable and within `keyExpiryWarningDays` of expiry. |
| `canSign` | Boolean | Compose will sign with it (usable, signing-capable, with its private part held). |
| `origin` | String or null | `"generated"` or `"imported"`; `null` when not recorded (a key retired before this was kept). |
| `wkdUrl` | String or null | Where a correspondent's client looks the key up (the direct WKD form), when bound to a fixed address. |
| `wkdServable` | Boolean | Whether this server answers for that address (only for its WKD domain). |
| `retiredAt` | UTCDate or null | When the key stopped being used; `null` while in use or not recorded. |
| `replacedBy` | Id or null | The key that replaced it. |
| `userIds` | UserId[] | The key's own user IDs, primary first (untrusted text). |
| `boundAddressListed` | Boolean or null | Whether the key validly names the address of the identity it is bound to; `null` when unbound or bound to a wildcard. |

`expiresAt`, `expired`, `usable`, `expiringSoon` and `canSign` move with the
clock without any stored change. Private key material and public key bytes are
never part of the object.

### UserId

`name`, `email` (String), `revoked`, `primary` (Boolean). Control and format
characters are removed and the length capped, but the text is still untrusted.

### ContactKey

| Property | Type | Description |
|---|---|---|
| `id` | Id | |
| `contactId` | Id | |
| `fingerprint` | String | |
| `kind` | String | `"pgp"`. |
| `source` | String | How the key reached the server (see Vocabularies). |
| `authenticated` | Boolean | Meaningful for `autocrypt` keys: the header was authenticated (for example an aligned DKIM pass). |
| `refused` | Boolean | The person chose to keep the old key; this one is never encrypted to. |
| `pinned` | Boolean | Pinned for at least one address. |
| `pinnedFor` | String[] | The addresses it is pinned for, sorted. |
| `addresses` | String[] | The addresses its user IDs name, sorted. |
| `createdAt` | UTCDate or null | `null` when the key cannot be read. |
| `fetchedAt` | UTCDate | When the key was last (re)discovered. |
| `expiresAt` | UTCDate or null | |
| `expired`, `revoked`, `usable`, `expiringSoon` | Boolean | Read from the key's packets now (false when unreadable). |
| `hasEncryptionKey` | Boolean | |
| `removedAt` | UTCDate or null | Set only for removed keys listed with `includeRemoved`. |
| `userIds` | UserId[] | |

### RecipientKey (an entry of `RecipientKey/lookup`)

| Property | Type | Description |
|---|---|---|
| `address` | String | Normalized. |
| `usable` | Boolean | A usable key is held and no key change awaits a decision. |
| `fingerprint` | String or null | The key in use, or (when `keyChanged`) the new key. |
| `source` | String or null | How it reached the server. |
| `wkd` | String | What happened on the WKD side (see Vocabularies). |
| `keyChanged` | Boolean | The address's key is not the one pinned; the person must decide (`ContactKey/decide`). |
| `pinnedFingerprint` | String or null | The pinned key, when `keyChanged`. |
| `expiresAt` | UTCDate or null | Set when `usable` or `keyChanged`. |
| `expiringSoon` | Boolean | Usable and within the warning window of expiry. |
| `reason` | String or null | Why it is not usable (see Vocabularies); `null` when usable. |
| `expiredAt` | UTCDate or null | When it expired, for reason `expired`. |
| `vouchedBy` | String | Present only when `keyChanged` and the pinned key vouches for the new one. |
| `previousKeyCompromised` | Boolean | Present (true) only when `keyChanged` and the previous key was reported compromised. |
| `pinVouchedByRevoked`, `pinVouchedByCompromised` | Boolean | Present (true) only when usable and the key that vouched for the pin was revoked (or compromised). |

### ContactKeyEvent

`kind` (see Vocabularies), `source` (String: a key route, or `"user"` when the
person made the change; a `vouched:` prefix is also used), `at` (UTCDate),
`expiresAt` (UTCDate or null).

## Vocabularies

Clients must tolerate unknown values in each.

- `ContactKey.source`: `autocrypt`, `wkd`, `manual`, `keyserver`.
- `RecipientKey.wkd`: `notAsked` (the call passed `wkd: false`), `unavailable`
  (no fetcher wired), `skipped` (a stored key was usable, or the per-call limit
  of 10 lookups was reached), `found` (a usable key was fetched and stored),
  `none` (not published), `unusable` (served but cannot be encrypted to),
  `failed` (the fetch failed).
- `RecipientKey.reason`: `noKey`, `keyChanged`, `expired`, `revoked`.
- `ContactKeyEvent.kind`: `first_seen`, `renewed`, `updated`, `revoked_seen`,
  `pinned`, `refused`, `removed`.
- `ContactKey/refresh` `result`: `renewed` (a copy of this key was served and
  moved its end of usability later), `revoked` (a revocation the held copy
  lacked), `updated` (a new user ID or subkey), `unchanged`, `differentKey`,
  `notFound` (every address answered no key, or nothing usable), `unreachable`
  (no lookup got an answer). The per-address `outcome` uses the `wkd` values
  `found`, `none`, `unusable`, `failed`.
- `UserKey/revoke` `reason`: `compromised`, `superseded`, `retired` (closed for
  the argument).
- `UserKey/replace` `certifyReason`: `oldKeyExpired`, `oldKeyRevoked`,
  `oldKeyRetired`, `oldKeyUnusable`.
- `ContactKey/decide` `decision`: `trust`, `keep` (closed for the argument).
