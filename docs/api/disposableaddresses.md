---
urn: urn:mailroom:disposableaddresses
stability: experimental
revision: 1
---
# Disposable addresses (`urn:mailroom:disposableaddresses`)

A disposable address is one a person gives to a single shop or site and turns off when it
is misused. Mailroom makes them at a service the person connected, or at their own domain
without one (ADR-084).

**Mailroom lists only what it made.** Addresses that were at the service before are not in
`DisposableAddress/get`.

The session of an API key never has this capability. Both objects are read on demand and
are not synced: there is no `/changes`, and `state` is always `"0"`. An address the person
can send from is also an [Identity](https://www.rfc-editor.org/rfc/rfc8621), and that one is
synced.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.7.0 | The capability. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `services` | String[] | The kinds of service this server knows: `simplelogin`, `addy`, `fastmail`, `migadu`. |
| `selfHosted` | String[] | Those that can also be the person's own server, with `url`. |
| `maxServices` | UnsignedInt | Services one person can connect (5). |
| `maxAddresses` | UnsignedInt | Addresses one person can have (1000). |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"experimental"`. |

```json
"urn:mailroom:disposableaddresses": {
  "services": ["simplelogin", "addy", "fastmail", "migadu"], "selfHosted": ["simplelogin", "addy"],
  "maxServices": 5, "maxAddresses": 1000, "revision": 1, "stability": "experimental"
}
```

## Methods

Every method is **session-only**: a person in a browser. An API key is refused with
`forbidden` and a first-party app device with `browserRequired`.

Common to every method: `accountId` is optional and must be the caller's own account id
(any other value is `accountNotFound`).

Each object of a `/set` stands on its own. Calls to services are limited to 30 a minute for
each person.

**When a service says no**, the SetError has one of these types. The description is
Mailroom's own; what the service answered is never repeated.

| Type | Meaning |
|---|---|
| `serviceKey` | It did not accept the API key. |
| `servicePlan` | The person's plan there does not allow it, or a limit is reached. |
| `serviceBusy` | It asks to wait, or this server's limit is reached. |
| `serviceRefused` | It refused the request. |
| `serviceGone` | It does not have this address any more. |
| `serviceUnreachable` | It could not be reached, or gave an answer Mailroom does not know. |

### DisposableService/get

**Arguments**: `accountId`, and `ids` (String[] or null for all).

**Response**: `accountId`, `state`, `list` (oldest first) and `notFound`. Each service has:

| Property | Type | Description |
|---|---|---|
| `id` | Id | |
| `kind` | String | One of the capability's `services`. |
| `url` | String or null | Where a self-hosted one is. |
| `username` | String or null | The name the API key belongs to (Migadu). |
| `mailbox` | String or null | The address its mail goes to. |
| `mailAccountId` | Id | The mail account of that address. |
| `createdAt` | UTCDate | |

The API key is never returned.

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden`, `serverFail`.

```json
["DisposableService/get", { "ids": null }, "c0"]
```

### DisposableService/set

**Arguments**: `accountId`, `create`, `update` and `destroy`, as in RFC 8620 section 5.3.
An unknown property is refused.

| Property | Type | In | Description |
|---|---|---|---|
| `kind` | String | create | Required. |
| `url` | String | create | `https` address of a self-hosted SimpleLogin or addy.io. Left out: the hosted one. |
| `username` | String | both | Required for Migadu. |
| `key` | String | both | The API key or token. Required in both. |
| `identityId` | Id | create | Required. An address of the person, not a whole domain: where mail to the new addresses goes. |

- Mailroom signs in with what was given, and saves it only when that worked.
- **`destroy`** forgets the service, its key and its addresses, and takes back the identities
  made for them. At the service the addresses stay, and go on working.

**SetErrors**: `invalidProperties`, `forbidden` (too many services), `notFound`, and those of
a service.

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden`, `serverFail`.

```json
["DisposableService/set", { "create": { "s": {
  "kind": "simplelogin", "key": "…", "identityId": "01J0EXAMPLEIDENTITY000001" } } }, "c1"]
```

### DisposableAddress/get

**Arguments**: `accountId`, and `ids` (String[] or null for all).

**Response**: `accountId`, `state`, `list` (newest first) and `notFound`. Each address has:

| Property | Type | Description |
|---|---|---|
| `id` | Id | |
| `email` | String | |
| `note` | String | What it is for. |
| `enabled` | Boolean | New mail to one that is off is refused by the service, or goes to Trash in Mailroom. |
| `serviceId` | Id or null | null: at the person's own domain. |
| `mailAccountId` | Id | The mail account its mail comes in to. |
| `writeFrom` | String | `itself`: use it as From. `relay`: ask `DisposableAddress/relay` for the address to write to. `no`: it only receives, for example one from Fastmail or Migadu when the mail account sends through another provider. |
| `createdAt` | UTCDate | |

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden`, `serverFail`.

```json
["DisposableAddress/get", { "ids": null }, "c2"]
```

### DisposableAddress/set

**Arguments**: `accountId`, `create`, `update` and `destroy`, as in RFC 8620 section 5.3.
An unknown property is refused.

| Property | Type | In | Description |
|---|---|---|---|
| `serviceId` | Id | create | The service that makes it. Either this or `identityId`. |
| `identityId` | Id | create | For an address without a service. A whole domain (`*@example.com`) gives `name@example.com`; one address gives `you+name@example.com`. |
| `note` | String | both | At most 100 characters. The service keeps it too. |
| `enabled` | Boolean | update | |

- The server chooses the name: from the note, with eight random characters after it. Some
  services choose for themselves.
- **Turned off** at the person's own domain, new mail to it goes to Trash. A message that was
  also written, in To or Cc, to another address of theirs stays in the Inbox.
- **`destroy`** deletes it at the service. At the person's own domain, Mailroom only forgets
  it, and new mail to it comes in again.

**SetErrors**: `invalidProperties`, `forbidden` (too many addresses), `notFound`, and those of
a service.

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden`, `serverFail`.

```json
["DisposableAddress/set", { "create": { "a": {
  "serviceId": "01J0EXAMPLESERVICE0000001", "note": "Garden shop" } } }, "c3"]
```

### DisposableAddress/relay

The address to write to, so that the recipient gets the message from the disposable
address. For an address whose `writeFrom` is `relay`. Answers to mail that came in need
nothing: the service has put such an address there.

**Arguments**: `accountId`, `id`, and `recipient` (one email address).

**Response**: `accountId`, `id`, `recipient`, and `address`, which goes into To.

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden` (this one has no relay), the
types of a service above, `serverFail`.

```json
["DisposableAddress/relay", { "id": "01J0EXAMPLEADDRESS0000001", "recipient": "hello@example.com" }, "c4"]
```
