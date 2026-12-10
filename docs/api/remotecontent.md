---
urn: urn:mailroom:remotecontent
stability: stable
revision: 1
---
# Remote content (`urn:mailroom:remotecontent`)

Controls whether a message's remote images and other external content load.
Two things are covered. A **remembered allow** (`RemoteAllow`) says "always load
remote content for this sender address or this domain"; it is listed, kept
until revoked, and synchronised like any other object. A **one-off request**
(`RemoteContent/request`) says "load it for this one message, now" and is
deliberately not remembered: the server holds it in memory for a short time and
forgets it on restart.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

It carries no other property.

```json
"urn:mailroom:remotecontent": { "revision": 1, "stability": "stable" }
```

## Methods

Every method takes the caller's `accountId` (or omits it); another account id fails with `accountNotFound`. Every method can also fail with `invalidArguments` (malformed arguments) and `serverFail`. No method is open to API keys; first-party app devices may call all of them except `RemoteAllow/set`.

### RemoteAllow/get

Returns remembered allows, newest first when `ids` is omitted.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ids` | Id[] or null | no | The allows to return; `null` or absent means all. There is no `properties` argument. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `state` | String | The RemoteAllow state. |
| `list` | RemoteAllow[] | The allows found. |
| `notFound` | Id[] | Requested ids that do not exist. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused (`forbidden`).

```json
["RemoteAllow/get", { "accountId": "01J0EXAMPLEUSER000000000A", "ids": null }, "r1"]
```
```json
["RemoteAllow/get", { "accountId": "01J0EXAMPLEUSER000000000A", "state": "s:7",
  "list": [ { "id": "01J0EXAMPLEALLOW00000001", "kind": "domain", "value": "news.example.com" } ],
  "notFound": [] }, "r1"]
```

### RemoteAllow/changes

The RFC 8620 section 5.2 changes method.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `sinceState` | String | yes | A `state` from an earlier call. |
| `maxChanges` | UnsignedInt | no | Must be positive, otherwise `invalidArguments`. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `oldState`, `newState` | String | The state range covered. |
| `hasMoreChanges` | Boolean | `true` when `maxChanges` cut the list short. |
| `created`, `updated`, `destroyed` | Id[] | The changed ids. |

**Errors:** `accountNotFound`, `invalidArguments`, `cannotCalculateChanges` (malformed or too-old `sinceState`), `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["RemoteAllow/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "sinceState": "s:6" }, "r2"]
```
```json
["RemoteAllow/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:6", "newState": "s:7",
  "hasMoreChanges": false, "created": ["01J0EXAMPLEALLOW00000001"], "updated": [], "destroyed": [] }, "r2"]
```

### RemoteAllow/set

Creates and destroys allows. An allow cannot be edited: every `update` entry fails; destroy it and create the one wanted.

Creating an allow that already exists is not an error: the existing allow is returned and no change is recorded. The value is trimmed and lower-cased before it is stored.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ifInState` | String | no | If given and not the current state, the call fails with `stateMismatch`. |
| `create` | Id[object] | no | Each object has `kind` (`"address"` or `"domain"`, required) and `value` (required). |
| `update` | Id[object] | no | Always rejected (see errors). |
| `destroy` | Id[] | no | Allow ids to revoke. A `#creationId` of an allow created in the same call is accepted. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `oldState`, `newState` | String | State before and after. |
| `created` | Id[RemoteAllow] | Creation id to the created (or already existing) allow. |
| `updated` | Id[null] | Always empty. |
| `destroyed` | Id[] | Revoked ids. |
| `notCreated`, `notUpdated`, `notDestroyed` | Id[SetError] | Per-object failures. |

**Errors.** Method errors: `accountNotFound`, `invalidArguments`, `stateMismatch`, `browserRequired` (the caller is a first-party app device: loosening remote-content protection is for a person in a browser), `serverFail`. Set errors:

| Type | When |
|---|---|
| `invalidProperties` | `kind` missing or not `address`/`domain`; `value` missing; a value that is not a plain address (exactly one `@`, text on both sides) or domain (contains a dot, no `@`, no leading or trailing dot); a value containing whitespace or any of `* ? / \ , ;`. Every update attempt also gets this type. |
| `notFound` | A destroy of an id that does not exist. |

**Who may call it:** a person in a browser only. An API key is refused (`forbidden`). A first-party app device gets the method error `browserRequired`.

```json
["RemoteAllow/set", { "accountId": "01J0EXAMPLEUSER000000000A",
  "create": { "a": { "kind": "domain", "value": "News.Example.com" } } }, "r3"]
```
```json
["RemoteAllow/set", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:6", "newState": "s:7",
  "created": { "a": { "id": "01J0EXAMPLEALLOW00000001", "kind": "domain", "value": "news.example.com" } },
  "updated": {}, "destroyed": [], "notCreated": {}, "notUpdated": {}, "notDestroyed": {} }, "r3"]
```

### RemoteContent/request

Records, in memory and for a limited time, that the user asked to see remote content for one message. The server's image proxy then agrees to fetch for that message. It is not a grant: nothing is stored, a restart forgets it, and it appears in no list.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `messageId` | Id | yes | The message (Email id). |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `requested` | Boolean | `true` when the request was noted; `false` when the server has no request tracking configured (nothing was recorded). |
| `expiresIn` | UnsignedInt | Seconds the request lasts (1800 at present). Present only when `requested` is `true`. |

The server keeps at most 512 outstanding requests per user and drops the oldest first.

**Errors:** `accountNotFound`; `invalidArguments` when `messageId` is missing or not a valid id, or when no such message exists for the caller (description `no such message`); `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["RemoteContent/request", { "accountId": "01J0EXAMPLEUSER000000000A", "messageId": "01J0EXAMPLEMSG000000000001" }, "r4"]
```
```json
["RemoteContent/request", { "accountId": "01J0EXAMPLEUSER000000000A", "requested": true, "expiresIn": 1800 }, "r4"]
```

## Objects

### RemoteAllow

| Property | Type | Server-set | Description |
|---|---|---|---|
| `id` | Id | yes | The allow id. |
| `kind` | String | no | `"address"` or `"domain"`. Fixed at creation. |
| `value` | String | no | The sender address or domain, lower-case. Fixed at creation. |

## Vocabularies

`kind`: `address`, `domain`. The server refuses any other value on write; clients must tolerate unknown values when reading.
