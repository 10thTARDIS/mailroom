---
urn: urn:mailroom:apikeys
stability: stable
revision: 1
---
# API keys and connected apps (`urn:mailroom:apikeys`)

Lets a person create, limit, suspend and revoke the API keys that scripts and AI
tools use, register OAuth apps by hand, end one device's connection to an
OAuth-connected app, read a key's activity log, and approve or deny the sends and
deletes a key has asked to make. Every method except `PendingAction/get` is
**session-only**: a person in a browser. A key can never create, widen, resume or
read keys, and a first-party app device cannot either.

A grant to a connected OAuth app is stored as a key of kind `oauth`, so it
appears in the same list as keys the person made by hand and is changed and
revoked with the same methods.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |

## Capability object

The server states the limits a key form needs rather than leaving the client to
assume them.

| Property | Type | Description |
|---|---|---|
| `scopes` | String[] | Every scope a key may hold (see Vocabularies), in display order. |
| `confirmableScopes` | String[] | Scopes that can wait for the person's approval: `mail:send`, `mail:delete`. |
| `defaultRatePerMinute` | UnsignedInt | A new key's rate limit (60). |
| `maxRatePerMinute` | UnsignedInt | The largest `ratePerMinute` (600). |
| `defaultDailyBudget` | UnsignedInt | A new key's daily budget (500). |
| `maxDailyBudget` | UnsignedInt | The largest `dailyBudget` (20000). |
| `approvalWindowSeconds` | UnsignedInt | How long a held request waits for an answer before it expires (86400). |
| `labelRestrictionSupported` | Boolean | `false`: restricting a key to labels is not supported; leave `labelIds` null. |
| `massDeleteThreshold` | UnsignedInt | Messages deleted within the window that count as a mass-delete anomaly (50). |
| `massDeleteWindowSeconds` | UnsignedInt | That window (600). |
| `massSendThreshold` | UnsignedInt | Messages sent within the window that count as a mass-send anomaly (10). |
| `massSendWindowSeconds` | UnsignedInt | That window (600). |
| `readUnitObjects` | UnsignedInt | How many objects of a read cost one unit of a key's rate and budget (50). |
| `defaultSuspendOnAnomaly` | Boolean | A new key's `suspendOnAnomaly` (true). |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

The values in parentheses are what a server of this release states; read the
capability object rather than hard-coding them.

```json
"urn:mailroom:apikeys": {
  "scopes": ["mail:read", "mail:send", "mail:draft", "mail:move", "mail:delete",
             "labels:read", "labels:write", "search:read", "contacts:read", "contacts:write"],
  "confirmableScopes": ["mail:send", "mail:delete"],
  "defaultRatePerMinute": 60, "maxRatePerMinute": 600,
  "defaultDailyBudget": 500, "maxDailyBudget": 20000,
  "approvalWindowSeconds": 86400, "labelRestrictionSupported": false,
  "massDeleteThreshold": 50, "massDeleteWindowSeconds": 600,
  "massSendThreshold": 10, "massSendWindowSeconds": 600,
  "readUnitObjects": 50, "defaultSuspendOnAnomaly": true,
  "revision": 1, "stability": "stable"
}
```

## Methods

Common to every method: `accountId` is optional and must be the caller's own
account id (any other value is `accountNotFound`); `invalidArguments` means the
arguments are not a valid object; `serverFail` means the store failed. A refused
caller gets `forbidden` (an API key, with the description "`<method>` is not
available to API keys: ..." or a session-only message) or `browserRequired`
(a first-party app device: do it in a browser).

None of these objects has a change feed: there is no `ApiKey/changes`, and the
`state`, `oldState` and `newState` strings are the constant `"0"` (see each
method). `ifInState` is accepted and ignored.

### ApiKey/get

Lists the caller's keys and OAuth grants, including revoked ones (`revokedAt`
is set), oldest first, with each key's current usage.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `ids` | String[]\|null | The keys to return; `null` or absent means all. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `state` | String | Always `"0"`. |
| `list` | ApiKey[] | The keys, each with `usedLastMinute` and `usedLast24h`, and for a grant to an OAuth app `oauthClient` and `families`. |
| `notFound` | String[] | Requested ids that name no key. |

**Errors**: method errors `invalidArguments`, `accountNotFound`, `serverFail`,
`forbidden` (API key), `browserRequired` (app device).

**Who may call it**: a browser session only.

```json
["ApiKey/get", { "accountId": "01J0EXAMPLEACCOUNT0000000", "ids": null }, "c0"]
```

```json
["ApiKey/get", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "state": "0",
  "list": [{
    "id": "01J0EXAMPLEKEY0000000001", "name": "Example script", "tokenHint": "mr_ab12cd",
    "kind": "key", "scopes": ["mail:read", "search:read"], "accountIds": null, "labelIds": null,
    "confirmScopes": [], "ratePerMinute": 60, "dailyBudget": 500, "suspendOnAnomaly": true,
    "createdAt": "2026-02-01T08:00:00Z", "lastUsedAt": "2026-03-01T09:00:00Z",
    "revokedAt": null, "suspendedAt": null, "suspendedReason": null,
    "usedLastMinute": 2, "usedLast24h": 120
  }],
  "notFound": []
}, "c0"]
```

### ApiKey/set

Creates, changes, suspends, resumes and revokes keys. The token appears exactly
once: in the `created` entry of the response. It is never stored in readable
form, logged or returned again.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `ifInState` | String\|null | Accepted and ignored. |
| `create` | Id[ApiKey settings] | Creation id to settings (below). |
| `update` | Id[PatchObject] | Key id to a patch of the same settings. |
| `destroy` | String[] | Key ids to **revoke**. A revoked key stays in the list with `revokedAt` set and cannot be changed again. |

The settings (a create or an update accepts only these; any other property is
`invalidProperties`):

| Property | Type | Description |
|---|---|---|
| `name` | String | 1 to 100 printable characters, unique among the person's keys. Required on create. |
| `scopes` | String[] | One or more scopes (duplicates are dropped). Required on create. |
| `accountIds` | String[]\|null | `null` means every account; otherwise the person's own account ids this key is restricted to. An empty list is refused. |
| `labelIds` | null | Must be `null` (or absent): label restriction is not supported. |
| `confirmScopes` | String[] | Which of `mail:send` and `mail:delete` the key holds must wait for approval. Absent: a destructive scope newly granted starts in confirm mode, and an existing setting is kept. |
| `ratePerMinute` | UnsignedInt | 1 to 600. Default 60. |
| `dailyBudget` | UnsignedInt | 1 to 20000. Default 500. |
| `suspendOnAnomaly` | Boolean | Whether an anomaly rule suspends the key. Default true. |
| `suspended` | Boolean | Update only: `true` suspends the key, `false` resumes it. A new key cannot start suspended. |
| `acknowledgeSendAndDelete` | Boolean | Required `true` in the request that newly gives a key both `mail:send` and `mail:delete`. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `oldState`, `newState` | String | Always `"0"`. |
| `created` | Id[ApiKey] | Each new key, with its one-time `token` (`mr_...`). |
| `updated` | Id[null] | Updated ids, each `null`. |
| `destroyed` | String[] | Revoked ids. |
| `notCreated`, `notUpdated`, `notDestroyed` | Id[SetError] | Per-object failures. |

**Errors**

Method errors: the common ones.

Set errors:

| Type | When |
|---|---|
| `invalidProperties` | Unknown property; a bad `name`, an unknown scope, no scopes, a bad `confirmScopes`, `ratePerMinute` or `dailyBudget` out of range, a non-null `labelIds`, an unknown or empty `accountIds`, a create with `suspended: true`, or send plus delete newly granted without `acknowledgeSendAndDelete`. `properties` names the field. |
| `alreadyExists` | Another of the person's keys has this `name`. |
| `forbidden` | Create: the person already has 20 active keys. Update: the key is revoked. |
| `notFound` | Update or destroy: the id is not valid or names no key of the caller. |

**Who may call it**: a browser session only.

```json
["ApiKey/set", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "create": { "k1": { "name": "Example script", "scopes": ["mail:read", "search:read"], "ratePerMinute": 30 } },
  "update": { "01J0EXAMPLEKEY0000000002": { "suspended": false } },
  "destroy": ["01J0EXAMPLEKEY0000000003"]
}, "c1"]
```

```json
["ApiKey/set", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "oldState": "0", "newState": "0",
  "created": { "k1": { "id": "01J0EXAMPLEKEY0000000001", "name": "Example script", "tokenHint": "mr_ab12cd",
    "kind": "key", "scopes": ["mail:read", "search:read"], "accountIds": null, "labelIds": null,
    "confirmScopes": [], "ratePerMinute": 30, "dailyBudget": 500, "suspendOnAnomaly": true,
    "createdAt": "2026-03-01T09:00:00Z", "lastUsedAt": null, "revokedAt": null,
    "suspendedAt": null, "suspendedReason": null, "token": "mr_..." } },
  "updated": { "01J0EXAMPLEKEY0000000002": null },
  "destroyed": ["01J0EXAMPLEKEY0000000003"],
  "notCreated": {}, "notUpdated": {}, "notDestroyed": {}
}, "c1"]
```

### ApiKey/getEvents

A key's activity log, newest first: each call it made that was recorded, with
its outcome and cost. Also returns the routine refusals that were counted per
minute rather than listed one by one.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `keyId` | String\|null | Limit to one key; `null` or absent means every key. An id that is not a valid id is `invalidArguments`. |
| `before` | String\|null | An event id: return events older than it (page backwards with the last `id` of the previous page). Not a valid id is `invalidArguments`. |
| `limit` | UnsignedInt\|null | 1 to 200. Default 50. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `list` | ApiKeyEvent[] | Recorded events, newest first. |
| `suppressedRefusals` | SuppressedRefusal[] | Refusals past a key's per-minute cap, counted per key, minute, method and reason (the same `limit` bounds it; it is not paged). |

There is no `next` cursor: page with `before`.

**Errors**: method errors `invalidArguments` (also `limit` out of range),
`accountNotFound`, `serverFail`, `forbidden` (API key), `browserRequired` (app
device).

**Who may call it**: a browser session only.

```json
["ApiKey/getEvents", { "accountId": "01J0EXAMPLEACCOUNT0000000", "keyId": "01J0EXAMPLEKEY0000000001", "limit": 20 }, "c2"]
```

```json
["ApiKey/getEvents", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "list": [{ "id": "01J0EXAMPLEEVENT00000001", "keyId": "01J0EXAMPLEKEY0000000001",
             "at": "2026-03-01T10:15:00Z", "method": "Email/set", "outcome": "denied",
             "cost": 0, "deletes": 0, "sends": 0, "summary": {}, "clientIp": "192.0.2.30",
             "pendingActionId": null, "errorType": "forbidden", "anomaly": null }],
  "suppressedRefusals": [{ "keyId": "01J0EXAMPLEKEY0000000001", "minute": "2026-03-01T10:15:00Z",
                           "outcome": "rate_limited", "method": "Email/query", "reason": "rate", "count": 12 }]
}, "c2"]
```

### OAuthClient/get

Lists the OAuth apps the person registered by hand (those that cannot publish
their own metadata).

**Arguments**: `accountId` only.

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `state` | String | Always `"0"`. |
| `list` | OAuthClient[] | The registered apps. |
| `notFound` | String[] | Always `[]`. |

**Errors**: the common method errors (`forbidden` for an API key,
`browserRequired` for an app device).

**Who may call it**: a browser session only.

```json
["OAuthClient/get", { "accountId": "01J0EXAMPLEACCOUNT0000000" }, "c3"]
```

```json
["OAuthClient/get", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "state": "0",
  "list": [{ "id": "example-client-id", "name": "Example tool",
             "redirectUris": ["https://tool.example.com/callback"], "createdAt": "2026-02-01T08:00:00Z" }],
  "notFound": []
}, "c3"]
```

### OAuthClient/set

Registers or removes a hand-registered OAuth app. An app cannot be edited:
delete it and register it again.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `ifInState` | String\|null | Accepted and ignored. |
| `create` | Id[object] | `{ "name": String (required), "redirectUris": String[] (required, 1 to 10) }`. Each URI must be `https`, or `http` to `localhost`, `127.0.0.1` or `[::1]`, with no fragment or user info. |
| `update` | Object | Every entry is refused. |
| `destroy` | String[] | Client ids to delete. |

**Response**: `accountId`, `oldState` and `newState` (always `"0"`), `created`
(Id[OAuthClient]), `updated` (`{}`), `destroyed`, and the three `not*` maps.

**Errors**

Method errors: the common ones.

| Set error | When |
|---|---|
| `invalidProperties` | Create: `name` empty, `redirectUris` empty, more than 10 or containing a URI that is not allowed (`properties` names the field); create object not valid. |
| `forbidden` | Create: the person already has 20 registered apps. Update: every update. |
| `notFound` | Destroy: no such client. |

**Who may call it**: a browser session only.

```json
["OAuthClient/set", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "create": { "c1": { "name": "Example tool", "redirectUris": ["https://tool.example.com/callback"] } }
}, "c4"]
```

```json
["OAuthClient/set", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "oldState": "0", "newState": "0",
  "created": { "c1": { "id": "example-client-id", "name": "Example tool",
                       "redirectUris": ["https://tool.example.com/callback"], "createdAt": "2026-03-01T09:00:00Z" } },
  "updated": {}, "destroyed": [], "notCreated": {}, "notUpdated": {}, "notDestroyed": {}
}, "c4"]
```

### OAuthFamily/set

Ends one device's connection to an OAuth-connected app without ending the
grant. A family is the chain of access and refresh tokens one authorization
produced; each is checked against its record on every request, so the
revocation takes effect on the next call. Families are listed on the grant
(`families` in `ApiKey/get`); there is no `OAuthFamily/get`.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `ifInState` | String\|null | Accepted and ignored. |
| `create`, `update` | Object | Every entry is refused. |
| `destroy` | String[] | Family ids to revoke. |

**Response**: `accountId`, `oldState` and `newState` (always `"0"`), `created`
and `updated` (`{}`), `destroyed`, and the three `not*` maps.

**Errors**

Method errors: the common ones.

| Set error | When |
|---|---|
| `forbidden` | In `notCreated` ("families are made by authorizing") and `notUpdated` ("families are only revoked"). |
| `notFound` | In `notDestroyed`: the id is not a valid id or names no family that is still live. |

**Who may call it**: a browser session only.

```json
["OAuthFamily/set", { "accountId": "01J0EXAMPLEACCOUNT0000000", "destroy": ["01J0EXAMPLEFAMILY00000001"] }, "c5"]
```

```json
["OAuthFamily/set", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "oldState": "0", "newState": "0",
  "created": {}, "updated": {}, "destroyed": ["01J0EXAMPLEFAMILY00000001"],
  "notCreated": {}, "notUpdated": {}, "notDestroyed": {}
}, "c5"]
```

### PendingAction/get

Lists the sends and deletes that keys asked to make and that were held for the
person's approval. Requests overdue for an answer are marked `expired` as the
list is read.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `ids` | String[]\|null | The requests to return; `null` or absent means all (at most 200). Ids that are valid but not found are in `notFound`. |
| `states` | String[]\|null | Only requests in these states. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `list` | PendingAction[] | The requests. |
| `notFound` | String[] | Requested ids that name no request the caller may see (including ids that are not valid). |

(There is no `state`.)

**Errors**: method errors `invalidArguments`, `accountNotFound`, `serverFail`.

**Who may call it**: a browser session sees every request of the person. An API
key may call it too, read-only, and sees **only the requests it made itself** (how
an agent polls a request it is waiting on); a key restricted to some accounts is
accepted. A first-party app device may call it. A key's results omit `keyName`.

```json
["PendingAction/get", { "accountId": "01J0EXAMPLEACCOUNT0000000", "states": ["pending"] }, "c6"]
```

```json
["PendingAction/get", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "list": [{ "id": "01J0EXAMPLEPENDING0000001", "accountId": "01J0EXAMPLEACCOUNT0000000",
             "keyId": "01J0EXAMPLEKEY0000000001", "keyName": "Example script", "kind": "send",
             "method": "EmailSubmission/set", "summary": "Send to you@example.com: draft \"Hello\"",
             "state": "pending", "createdAt": "2026-03-01T10:00:00Z", "expiresAt": "2026-03-02T10:00:00Z",
             "decidedAt": null, "detail": null, "emailIds": ["01J0EXAMPLEDRAFT00000001"],
             "attachments": null, "archive": null, "recipients": ["you@example.com"],
             "to": ["you@example.com"], "cc": [], "bcc": [], "subject": "Hello", "sendAt": null }],
  "notFound": []
}, "c6"]
```

### PendingAction/set

Approves or denies a held request. Approving runs the held call through the
same gate as the key's own calls, with the key as it is now, and reports the
result. The person never edits a request; they decide it.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `ifInState` | String\|null | Accepted and ignored. |
| `create` | Object | Every entry is refused. |
| `update` | Id[object] | Request id to `{ "state": "approved" }` or `{ "state": "denied" }`. |
| `destroy` | String[] | Every id is refused: a request is kept for the audit. |

**Response**

`accountId`; `oldState` and `newState` (both the empty string, there is no
state); `created` (`{}`); `updated`: for each decided request, an object, not
`null`: `{ "state": "denied" }`, or `{ "state": "approved", "result": <the held
method's response> }`, or `{ "state": "failed", "error": <method error> }` when
the request was approved but the run was refused; `destroyed` (`[]`); and the
three `not*` maps.

**Errors**

Method errors: `invalidArguments`, `accountNotFound`, `serverFail`, `forbidden`
(API key: "approving or denying a request is for a person, never a key"),
`browserRequired` (app device: a stolen phone must not release a held send or
delete).

| Set error | When |
|---|---|
| `forbidden` | In `notCreated` ("requests are made by API keys") and `notDestroyed`. |
| `invalidPatch` | The patch is not `{ "state": "approved" }` or `{ "state": "denied" }`. |
| `notFound` | No such request. |
| `notPending` | The request was already approved, denied, expired or failed, or was decided by someone else a moment ago. |
| `pendingExpired` | The request was not answered in time. |
| `keyNotActive` | The key that asked has been revoked or suspended since; nothing was done. |
| `draftChanged` | A held send whose draft was edited, discarded or replaced after the request; nothing was sent. |

**Who may call it**: a browser session only.

```json
["PendingAction/set", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "update": { "01J0EXAMPLEPENDING0000001": { "state": "denied" } }
}, "c7"]
```

```json
["PendingAction/set", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "oldState": "", "newState": "",
  "created": {}, "updated": { "01J0EXAMPLEPENDING0000001": { "state": "denied" } },
  "destroyed": [], "notCreated": {}, "notUpdated": {}, "notDestroyed": {}
}, "c7"]
```

## Objects

### ApiKey

| Property | Type | Description |
|---|---|---|
| `id` | String | The key id. |
| `name` | String | The key's name. |
| `tokenHint` | String\|null | `mr_` plus the first characters of the token, to recognise a key; `null` for a grant to an OAuth app, which has no token of its own. |
| `kind` | String | `key` (made by hand) or `oauth` (a grant to a connected app). |
| `scopes` | String[] | The scopes held, sorted. |
| `accountIds` | String[]\|null | The accounts the key is restricted to; `null` is every account. |
| `labelIds` | null | Always `null`. |
| `confirmScopes` | String[] | Held scopes that wait for approval. |
| `ratePerMinute` | UnsignedInt | The rate limit. |
| `dailyBudget` | UnsignedInt | The daily budget. |
| `suspendOnAnomaly` | Boolean | Whether an anomaly rule suspends it. |
| `createdAt` | UTCDate | |
| `lastUsedAt` | UTCDate\|null | |
| `revokedAt` | UTCDate\|null | Set when revoked. |
| `suspendedAt` | UTCDate\|null | Set while suspended. |
| `suspendedReason` | String\|null | Why: "suspended by you", or the anomaly that triggered it. |
| `usedLastMinute` | UnsignedInt | `ApiKey/get` only: cost drawn in the last minute. |
| `usedLast24h` | UnsignedInt | `ApiKey/get` only: cost drawn in the last 24 hours. |
| `oauthClient` | Object | `oauth` kind only: `{ "id", "name", "kind", "redirectHost" }`, where `kind` is `cimd`, `registered` or `manual`. |
| `families` | Object[] | `oauth` kind, `ApiKey/get` only: the live token families, `{ "id", "createdAt", "lastUsedAt", "expiresAt" }` (newest first, at most 200 across the list). |
| `token` | String | `ApiKey/set` `created` only, once: the secret, `mr_...`. |

### ApiKeyEvent

| Property | Type | Description |
|---|---|---|
| `id` | String | The event id. |
| `keyId` | String | The key. |
| `at` | UTCDate | |
| `method` | String | The JMAP method called (or an approval's held method). |
| `outcome` | String | See Vocabularies. |
| `cost` | UnsignedInt | What the call drew from the rate and budget. |
| `deletes`, `sends` | UnsignedInt | Messages deleted or sent. |
| `summary` | Object | Scope-level facts: counts and ids, never message content. Its keys are not specified here. |
| `clientIp` | String\|null | The caller's network address. |
| `pendingActionId` | String\|null | The held request this event concerns. |
| `errorType` | String\|null | The method error type of a refused call. |
| `anomaly` | String\|null | Which rule, for outcome `anomaly`. |

### SuppressedRefusal

`keyId`, `minute` (UTCDate), `outcome` (`denied`, `rate_limited` or
`over_budget`), `method` (a method name, or `unknown`), `reason` and `count`.

### OAuthClient

`id` (String), `name` (String), `redirectUris` (String[]), `createdAt` (UTCDate).

### PendingAction

| Property | Type | Description |
|---|---|---|
| `id` | String | |
| `accountId` | String | The caller's account id: where the held messages live. |
| `keyId` | String | The key that asked. |
| `keyName` | String | Session callers only; omitted when the name is empty or the caller is a key. |
| `kind` | String | `send` or `delete`. |
| `method` | String | The held method. |
| `summary` | String | A one-line description for the person deciding. |
| `state` | String | See Vocabularies. |
| `createdAt`, `expiresAt` | UTCDate | |
| `decidedAt` | UTCDate\|null | |
| `detail` | String\|null | Why a request failed or was denied ("denied by you", "the draft changed after the request", and so on). |
| `emailIds` | String[] | `delete`: the messages to delete. `send`: the draft. |
| `attachments`, `archive`, `recipients`, `to`, `cc`, `bcc`, `subject`, `sendAt` | | `send` only. `attachments` is `{ "count", "names", "totalSize" }` or `null`; `archive` is `{ "count", "subjects" }` or `null` (what approving also archives); `recipients`, `to`, `cc` and `bcc` are string lists; `sendAt` is a string or `null`. |

## Vocabularies

Clients must tolerate unknown values in every vocabulary below, except where
stated.

- **Scopes** (closed on write: an unknown scope is refused): `mail:read`,
  `mail:send`, `mail:draft`, `mail:move`, `mail:delete`, `labels:read`,
  `labels:write`, `search:read`, `contacts:read`, `contacts:write`.
- **`ApiKey.kind`**: `key`, `oauth`.
- **`oauthClient.kind`**: `cimd`, `registered`, `manual`.
- **`ApiKeyEvent.outcome`**: `ok`, `denied`, `rate_limited`, `over_budget`,
  `pending`, `approved`, `denied_by_user`, `expired`, `anomaly`.
- **`ApiKeyEvent.anomaly`**: `mass_delete`, `mass_send`, `off_hours`,
  `critical_refusals`, `refresh_reuse`, `code_replay`.
- **Refusal `reason`**: `method`, `session_only`, `restriction`, `arguments`,
  `scope`, `rate`, `budget`, `approval`, `mass_delete`, `mass_send`,
  `pending_cap`.
- **`PendingAction.kind`**: `send`, `delete`.
- **`PendingAction.state`**: `pending`, `approved`, `denied`, `expired`,
  `failed`.
