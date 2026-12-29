---
urn: urn:mailroom:accounts
stability: stable
revision: 4
---
# Mail accounts (`urn:mailroom:accounts`)

Lets a person connect, edit and remove the mail accounts Mailroom syncs, read
how healthy each one is (sync, delivery, writeback, sign-in, Gmail import), and
connect a mailbox by signing in at its provider instead of typing a password.
An Account is a synced JMAP object: `Account/set` appends a change record in the
same transaction, so `Account/changes` works like any other `/changes`.

Credentials are write-only. The IMAP/SMTP password and username are accepted on
create or when the connection changes, sealed on the server, and never returned
or logged.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |
| 2 | 2.3.0 | `Account.learnAsJunkMailboxId`, `learnAsNotJunkMailboxId`, `junkFeedbackEnabled` and `learnFolderSuggestions`: junk feedback through learning folders. |
| 3 | 2.4.0 | `searchByMeaning` in `Account/getHealth`. |
| 4 | 2.6.0 | `contacts` in `Account/oauthStart`. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `oauthProviders` | String[] | The providers a mailbox can be connected through by signing in there, such as `google` and `microsoft`. `[]` when none is configured: the client then offers no Connect button. Live instance configuration, present in both the top-level and the per-account capability maps. |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

```json
"urn:mailroom:accounts": { "oauthProviders": ["google", "microsoft"], "revision": 2, "stability": "stable" }
```

## Methods

Common to every method: `accountId` is optional and must be the caller's own
JMAP account id (any other value is `accountNotFound`; the Mailroom accounts
described here are mail accounts inside it, with their own ids); `invalidArguments`
means the arguments are not a valid object; `serverFail` means the store failed.

**Who may call them.** These are all **session-only** for API keys: a key is
refused with `forbidden` ("accounts and their credentials are session-only"; for
`Account/oauthStart`, "connecting a mailbox grants this server full control of
it"). A first-party app device may call the four reads (`Account/get`,
`Account/query`, `Account/changes`, `Account/getHealth`), `Account/syncNow` and
the four retry and dismiss methods, and is refused the rest with
`browserRequired` ("Do this in Mailroom in a browser"). A browser session may
call all of them.

### Account/get

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `ids` | String[]\|null | The accounts to fetch; `null` or absent means all. |
| `properties` | String[]\|null | Properties to return; `id` is always returned. `null` or absent means all. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `state` | String | The Account state, for `Account/changes`. |
| `list` | Account[] | The accounts found. |
| `notFound` | String[] | Requested ids that name no account, including invalid ids. |

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`, `forbidden`
(API key).

```json
["Account/get", { "accountId": "01J0EXAMPLEACCOUNT0000000", "ids": null, "properties": ["name", "syncEnabled", "authState"] }, "c0"]
```

```json
["Account/get", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "state": "12",
  "list": [{ "id": "01J0EXAMPLEMAILACCT000001", "name": "Work", "syncEnabled": true, "authState": null }],
  "notFound": []
}, "c0"]
```

### Account/query

Returns every account id in the store's stable name order. There are no filters
or sorts (the set is a handful); the arguments other than `accountId` are
ignored.

**Arguments**: `accountId` only.

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `queryState` | String | The Account state. |
| `canCalculateChanges` | Boolean | Always `false`: use `Account/changes` with `Account/get` instead. |
| `position` | UnsignedInt | Always `0`. |
| `total` | UnsignedInt | The number of ids. |
| `ids` | String[] | The account ids. |

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`, `forbidden`
(API key).

```json
["Account/query", { "accountId": "01J0EXAMPLEACCOUNT0000000" }, "c1"]
```

```json
["Account/query", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "queryState": "12", "canCalculateChanges": false,
  "position": 0, "total": 1, "ids": ["01J0EXAMPLEMAILACCT000001"]
}, "c1"]
```

### Account/changes

RFC 8620 section 5.2 over the Account type.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `sinceState` | String | A state from `Account/get`, `Account/query` or `Account/set`. Required: an absent or malformed value is `cannotCalculateChanges`. |
| `maxChanges` | UnsignedInt\|null | If given, a positive integer. |

**Response**: `accountId`, `oldState`, `newState`, `hasMoreChanges`, `created`,
`updated`, `destroyed` (string lists), as in RFC 8620.

**Errors**: `invalidArguments` (including `maxChanges` not positive),
`cannotCalculateChanges` (the state is malformed or too old: re-fetch with
`Account/get`), `accountNotFound`, `serverFail`, `forbidden` (API key).

```json
["Account/changes", { "accountId": "01J0EXAMPLEACCOUNT0000000", "sinceState": "10" }, "c2"]
```

```json
["Account/changes", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "oldState": "10", "newState": "12", "hasMoreChanges": false,
  "created": [], "updated": ["01J0EXAMPLEMAILACCT000001"], "destroyed": []
}, "c2"]
```

### Account/set

Creates, edits and removes mail accounts. A create or a connection change first
validates the account by dialling its IMAP server (this can take seconds, and
private-network hosts are refused unless the operator allowed them). The call is one transaction: a
per-object failure is reported in its `not*` map while the successful objects
commit, and a `stateMismatch` aborts the whole call.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `ifInState` | String\|null | If given and not the current Account state: `stateMismatch`, nothing changed. |
| `create` | Id[Account create] | Below. Unknown properties on a create are ignored. |
| `update` | Id[PatchObject] | Account id (or a creation id from this call) to patch. |
| `destroy` | String[] | Account ids to remove. |

A create object:

| Property | Type | Required | Description |
|---|---|---|---|
| `name` | String | yes | A unique, non-empty label. |
| `imapHost`, `smtpHost` | String | yes | Server hostnames. |
| `username` | String | yes | The username (write-only). When it contains `@`, a fixed send-as identity for that address is created too. |
| `password` | String | yes | The password (write-only). |
| `providerProfile` | String | no | Empty means detect from the hosts; otherwise a profile name such as `gmail`, `microsoft` or `generic`. The code does not enumerate the profiles. |
| `imapPort`, `smtpPort` | UnsignedInt | no | 0 to 65535; default 993 and 465 (implicit TLS is the only transport). |
| `syncEnabled` | Boolean | no | Default `true`. |
| `writebackEnabled` | Boolean | no | Default `true`. |
| `color` | String | no | `#RRGGBB`. |

A patch may contain: `name`, `syncEnabled`, `writebackEnabled`, `notifyPush`,
`learnAsJunkMailboxId`, `learnAsNotJunkMailboxId` (each `null` clears it),
`color` (`null` clears it), all editable without a network call; and the
connection properties `providerProfile`, `imapHost`, `imapPort`, `smtpHost`,
`smtpPort`, `username`, `password`. A patch that touches any connection property
must re-supply `name`, `imapHost`, `smtpHost`, `username` and `password` in full
(the server never keeps the old plaintext), and is re-validated. `id`,
`authKind`, `authState`, `authProvider`, `authAddress`, `writebackEffective`,
`writebackHeldBy`, `junkFeedbackEnabled`, `learnFolderSuggestions` and
`outboundDailyQuota` are read-only. Switching writeback off
suppresses the account's outstanding queued writeback in the same transaction.
Destroying an account removes the messages that lived only in it, and revokes an
OAuth account's grant at the provider (best effort, after the commit).

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `oldState`, `newState` | String | The Account state before and after. |
| `created` | Id[Account] | The new accounts, with server-applied defaults. |
| `updated` | Id[null] | Updated ids, each `null`. |
| `destroyed` | String[] | Removed ids. |
| `notCreated`, `notUpdated`, `notDestroyed` | Id[SetError] | Per-object failures. |

**Errors**

Method errors: the common ones, `stateMismatch`, `forbidden` (API key),
`browserRequired` (app device).

| Set error | When |
|---|---|
| `invalidProperties` | A required create property is missing; a port is out of range; `color` is not `#RRGGBB`; `name` empty or already used by another account; a patch property that is unknown, read-only or `id`; a wrong type; a connection change on an OAuth account (its servers and sign-in cannot be edited: disconnect and connect another); `syncEnabled: true` while the server holds sync off for the account (the description names the hold code); `writebackEnabled: true` while writeback is disabled instance-wide or held for the provider. `properties` names the field where one applies. |
| `invalidPatch` | The patch is not a JSON object. |
| `validationFailed` | The IMAP server could not be reached or logged in to with what was supplied (the description never carries the password). |
| `notImplemented` | Account management is not enabled on this server. |
| `forbidden` | The credentials could not be sealed, or an account's writeback hold could not be checked. |
| `notFound` | Update or destroy: no such account. |

```json
["Account/set", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "create": { "a1": { "name": "Work", "imapHost": "imap.example.com", "smtpHost": "smtp.example.com",
                      "username": "you@example.com", "password": "example-password-not-real", "color": "#3366cc" } },
  "update": { "01J0EXAMPLEMAILACCT000002": { "syncEnabled": false } },
  "destroy": ["01J0EXAMPLEMAILACCT000003"]
}, "c3"]
```

```json
["Account/set", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "oldState": "12", "newState": "15",
  "created": { "a1": { "id": "01J0EXAMPLEMAILACCT000001", "name": "Work", "providerProfile": "generic",
    "imapHost": "imap.example.com", "imapPort": 993, "smtpHost": "smtp.example.com", "smtpPort": 465,
    "syncEnabled": true, "writebackEnabled": true, "writebackEffective": true, "writebackHeldBy": null,
    "notifyPush": true, "outboundDailyQuota": 500, "color": "#3366cc",
    "authKind": "password", "authState": null, "authProvider": null, "authAddress": null } },
  "updated": { "01J0EXAMPLEMAILACCT000002": null }, "destroyed": ["01J0EXAMPLEMAILACCT000003"],
  "notCreated": {}, "notUpdated": {}, "notDestroyed": {}
}, "c3"]
```

### Account/getHealth

The read-only account-health panel: operational telemetry computed on demand.
It writes nothing and appends no change record, and has no `state`. It reports
only the caller's own accounts.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `ids` | String[]\|null | The mail accounts to report on; `null` or absent means all. Ids that are not valid or not found are silently left out: there is no `notFound`. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `list` | AccountHealth[] | One entry per mail account (see Objects). |
| `searchStalenessSeconds` | Number | Present only when the server has a search backend and could read it: how many seconds the person's search index is behind their mail changes (the age of the oldest un-indexed change). Per person, not per account. |
| `searchByMeaning` | Object | Present only when search by meaning is on (see [search](search.md)): `ready` (Boolean; `false` while this person's mail is being prepared, when `about:` is refused), `prepared` (UnsignedInt; how many messages can be found by meaning, or while it is not ready, how many are done so far) and `messages` (UnsignedInt; how many the search index has). |
| `attachmentScanner` | Object | Present only when an attachment scanner is configured; see below. |
| `operatorNotices` | Object[] | **Administrators only**, and only when the server reports provider issues; absent otherwise. Providers refusing this server's OAuth client registration (an instance-wide condition only the operator can fix). Each: `provider`, `code` (the provider's or the server's error code, never provider prose), `since`, `lastSeenAt` (UTCDates) and `accounts` (how many accounts of every user hit it since the server started; an aggregate, never which users). |
| `appClientChanges` | Object[] | **Administrators only**, and only when the server reports them; absent otherwise. First-party apps whose published document changed, for the operator to review. Each: `clientId`, `changedAt`, `oldName`, `newName`, `oldRedirectUris`, `newRedirectUris`. |

`attachmentScanner`: `reachable` (Boolean; a live version check with a short
timeout), `engineVersion` (String, omitted when unreachable), `databaseVersion`
(Integer, omitted when unreachable), `databaseAgeSeconds` (Number or `null`),
`stale` (Boolean; also true when unreachable), `oldestVerdictAgeSeconds` (Number
or `null`: the age of the oldest scan verdict held for this person) and
`byState` (Object: this person's attachment counts per scan status, such as
`clean`, `flagged`, `unknown`, `unscanned`).

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`, `forbidden`
(API key).

```json
["Account/getHealth", { "accountId": "01J0EXAMPLEACCOUNT0000000", "ids": null }, "c4"]
```

```json
["Account/getHealth", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "list": [{
    "id": "01J0EXAMPLEMAILACCT000001", "name": "Work",
    "syncStatus": { "lastSuccessAt": "2026-03-01T09:59:00Z", "lastAttemptAt": "2026-03-01T09:59:00Z",
                    "lagSeconds": 60, "lastError": null, "lastErrorAt": null, "consecutiveFailures": 0 },
    "deliveryFailures": { "count": 0, "recent": [] },
    "deadLetters": { "count": 0, "reasons": [] },
    "sendQuota": { "sent": 3, "limit": 500 },
    "writeback": { "enabled": true, "suppressedIntents": 0 },
    "pendingIntentCount": 0,
    "auth": { "kind": "password", "provider": null, "state": null, "reason": null,
              "stateChangedAt": null, "lastRefreshAt": null }
  }],
  "searchStalenessSeconds": 0
}, "c4"]
```

### Account/syncNow

Checks the person's mail accounts with their providers now, instead of at the
next scheduled pass. Each check runs through the account's own sync gate, so it
never overlaps a scheduled pass; a request while one is running becomes its one
follow-up. Each account takes at most one requested check a minute: a request
inside that gap starts nothing and reports when the next is allowed. The call
returns at once; the check's results arrive as ordinary state changes.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `mailAccountId` | String | Optional: one mail account. Absent means every account whose sync is on. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `started` | String[] | Mail accounts whose check started (or was queued behind a running pass). |
| `notBefore` | String[UTCDate] | Mail account id to the earliest time a requested check is allowed again, for each account checked less than a minute ago. |
| `notSyncable` | String[] | Accounts of the caller's whose sync is off or disabled. |
| `notFound` | String[] | The `mailAccountId` given, when it is not one of the caller's accounts. |

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden` (API key),
`serverFail` (also when the server has no sync runner).

```json
["Account/syncNow", { "accountId": "01J0EXAMPLEACCOUNT0000000" }, "c9"]
```

```json
["Account/syncNow", { "accountId": "01J0EXAMPLEACCOUNT0000000", "started": ["01J0EXAMPLEMAILACCT000001"],
  "notBefore": { "01J0EXAMPLEMAILACCT000002": "2026-03-01T10:01:00Z" }, "notSyncable": [], "notFound": [] }, "c9"]
```

### Account/retryStuckChanges

Retries changes that could not be applied to one mail account's server (the
`deadLetters.items` of `Account/getHealth`). Each is checked first: a change
whose message is gone, or that no longer makes sense (a move to the folder the
message is already in), is resolved instead of retried, and one that cannot be
retried says why. A retry never overrides a switch that stops Mailroom writing
to the server.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `mailAccountId` | String | The mail account. |
| `ids` | String[] | The stuck changes, by id. Give `ids` or `all`, not both. |
| `all` | Boolean | `true`: every stuck change of the account. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `results` | Object[] | One per change: `id`, `outcome` (`requeued`, `resolved`, `refused`, `notFound`) and, where there is one, `reason` (always for `refused`). |
| `requeued`, `resolved`, `refused`, `dismissed`, `notFound` | Integer | How many changes had each outcome. |

An id that is not the caller's, or not stuck, is `notFound`.

**Errors**: `invalidArguments` (no mail account id, or neither or both of `ids`
and `all`), `accountNotFound`, `forbidden` (API key), `serverFail`.

```json
["Account/retryStuckChanges", { "accountId": "01J0EXAMPLEACCOUNT0000000",
  "mailAccountId": "01J0EXAMPLEMAILACCT000001", "all": true }, "c10"]
```

### Account/dismissStuckChanges

Gives up on stuck changes for good: they are no longer tried or listed. The
arguments and response are those of `Account/retryStuckChanges`; the outcomes
are `dismissed` and `notFound`.

**Errors**: as `Account/retryStuckChanges`.

```json
["Account/dismissStuckChanges", { "accountId": "01J0EXAMPLEACCOUNT0000000",
  "mailAccountId": "01J0EXAMPLEMAILACCT000001", "ids": ["01J0EXAMPLESTUCKCHANGE0001"] }, "c11"]
```

### Account/retryImportFailures

Tries messages that could not be imported (the `importFailures.items` of
`Account/getHealth`) again on the account's next sync. The message stays on the
mail server whatever happens.

**Arguments**: as `Account/retryStuckChanges`, with `ids` naming messages not
imported. Their ids have the form `<mailboxId>.<uidValidity>.<uid>`; an id not
of that form is `invalidArguments`.

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `changed` | Integer | How many messages will be tried again. Ids that are not the caller's, or not listed, change nothing. |

**Errors**: as `Account/retryStuckChanges`.

```json
["Account/retryImportFailures", { "accountId": "01J0EXAMPLEACCOUNT0000000",
  "mailAccountId": "01J0EXAMPLEMAILACCT000001", "all": true }, "c12"]
```

### Account/dismissImportFailures

Stops trying to import the given messages; they are no longer listed. The
messages stay on the mail server. Arguments and response as
`Account/retryImportFailures` (`changed` counts the dismissed ones).

**Errors**: as `Account/retryStuckChanges`.

```json
["Account/dismissImportFailures", { "accountId": "01J0EXAMPLEACCOUNT0000000",
  "mailAccountId": "01J0EXAMPLEMAILACCT000001", "ids": ["01J0EXAMPLEMAILBOX0000001.7.41"] }, "c13"]
```

### Account/oauthStart

Begins connecting a mailbox by signing in at its provider, or signing in again
for an existing OAuth account. Nothing visible is created: the server records
the pending flow and returns the provider's authorization URL; the browser then
returns through `/oauth/callback/<provider>`, and the account appears (with its
change record) only if that succeeds.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `provider` | String | One of the session's `oauthProviders`. |
| `id` | String\|null | An existing OAuth Account to re-authenticate or reconnect (same provider); absent for a new account. |
| `contacts` | Boolean | Ask Google for the person's contacts too, for `AddressBookAccount/set` with `mailAccountId`. Needs `id`, and a server whose `googleContacts` is `true`. Since revision 4. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `provider` | String | As requested. |
| `authorizationUrl` | String | Where to send the browser. |
| `expiresAt` | UTCDate | When the pending flow lapses. |

**Errors**

| Type | When |
|---|---|
| `notImplemented` | No provider is configured, or that one is not. |
| `invalidArguments` | `id` is not an Account id; no such account; the account signs in with a password; the account belongs to another provider; `contacts` without `id`, or on a server that does not read Google contacts. |
| `forbidden` | The caller is an API key ("connecting a mailbox is for a person"). |
| `browserRequired` | The caller is an app device. |
| `accountNotFound`, `serverFail` | As above. |

```json
["Account/oauthStart", { "accountId": "01J0EXAMPLEACCOUNT0000000", "provider": "google" }, "c5"]
```

```json
["Account/oauthStart", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "provider": "google",
  "authorizationUrl": "https://accounts.example.net/authorize?state=example",
  "expiresAt": "2026-03-01T10:10:00Z"
}, "c5"]
```

### Account/oauthDisconnect

Ends an OAuth account's grant but keeps the account and its mail. The account
then reports `authState: "disconnected"` and can be reconnected through
`Account/oauthStart` with its `id`.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | See above. |
| `id` | String | The OAuth Account to disconnect. Required. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `id` | String | The account. |
| `provider` | String | Its provider. |
| `revocation` | String | `revoked` (the provider confirmed), `failed` (the provider could not be reached or refused), `unsupported` (the provider has no programmatic revocation) or `not_configured` (the provider is no longer configured here). Anything but `revoked` means access may still exist at the provider and the person should remove it there. |

**Errors**: `notImplemented` (no provider configured); `invalidArguments` (`id`
not an Account id, no such account, the account signs in with a password, or it
is already disconnected); `forbidden` (API key) or `browserRequired` (app
device); `accountNotFound`; `serverFail`.

```json
["Account/oauthDisconnect", { "accountId": "01J0EXAMPLEACCOUNT0000000", "id": "01J0EXAMPLEMAILACCT000001" }, "c6"]
```

```json
["Account/oauthDisconnect", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "id": "01J0EXAMPLEMAILACCT000001",
  "provider": "google", "revocation": "revoked"
}, "c6"]
```

## Objects

### Account

| Property | Type | Description |
|---|---|---|
| `id` | String | The mail account's id. |
| `name` | String | Its label. Settable. |
| `providerProfile` | String | The provider profile. Connection property. |
| `imapHost`, `smtpHost` | String | Server hostnames. Connection properties. |
| `imapPort`, `smtpPort` | UnsignedInt | Server ports. Connection properties. |
| `syncEnabled` | Boolean | Whether mail is synced. Settable. |
| `writebackEnabled` | Boolean | The account's own writeback switch. Settable. |
| `writebackEffective` | Boolean | Read-only: whether writeback happens (the switch, the instance-wide switch and provider holds combined). |
| `writebackHeldBy` | String\|null | Read-only: when `writebackEffective` is false, which switch holds it: `account`, `instance` or `provider`; `null` when effective. |
| `notifyPush` | Boolean | Whether new mail here sends Web Push. Settable. |
| `learnAsJunkMailboxId`, `learnAsNotJunkMailboxId` | String\|null | The two learning folders of junk feedback (see below): the folder a message is also copied into on Mark as junk, and on Not junk. Settable, each `null` when unset. Each must be a folder of this account that is not its Inbox, Junk or Trash, and the two must differ; otherwise the update is refused with `invalidProperties` naming the property. |
| `junkFeedbackEnabled` | Boolean | Read-only: `true` when both learning folders are set. |
| `learnFolderSuggestions` | Object | Read-only: `{asJunk, asNotJunk}`, each a list of lower-case folder names this provider's documentation gives for its learning folders (empty for a provider without them). A client may offer an existing folder of that name as the starting choice; the server never creates a folder. |
| `outboundDailyQuota` | UnsignedInt | Read-only: the provider's per-account daily send cap. The live meter is `EmailSubmission/getSendQuota`. |
| `color` | String\|null | `#RRGGBB` or `null`. Settable. |
| `authKind` | String | Read-only: `password` or `oauth2`. |
| `authState` | String\|null | Read-only. `null` for a password account; for an OAuth one `active`, `needs_reauth` (sign in at the provider again), `operator_error` (the provider refused this server; only its operator can fix it) or `disconnected` (no grant). |
| `authProvider` | String\|null | Read-only: `google` or `microsoft` for an OAuth account, else `null`. |
| `authAddress` | String\|null | Read-only: the address the provider vouched for; `null` without a grant. |

The username and password are never returned.

**Junk feedback through learning folders.** Some providers train their junk
filter only from folders the user names for it, never from a move or a keyword.
When both learning folders are set, the user's own Mark as junk copies the
message into the first and Not junk into the second, alongside the ordinary move
(a copy, never a move: the message's own place does not change). The copy is
written back to the provider like any other change and shows as a stuck change,
with Retry and Dismiss, if it fails. Moves made by rules, assistants, blocks or
the provider never copy. The copy is provider-side only: it creates no object and
no change of its own, and the next sync recognizes the copy as the same message.
Changing the folders is an ordinary Account change.

### AccountHealth (an entry of `Account/getHealth`.`list`)

| Property | Type | Description |
|---|---|---|
| `id`, `name` | String | The mail account. |
| `syncStatus` | Object | Always present. `lastSuccessAt`, `lastAttemptAt` (UTCDate or `null`), `lagSeconds` (seconds since the last success, or `null` if none), `lastError`, `lastErrorAt` (or `null`), `consecutiveFailures` (Integer). |
| `deliveryFailures` | Object | Always present. `count` (all recent failed or bounced deliveries) and `recent`: up to 10 of `{ "recipient", "statusCode", "diagnostic", "at" }`. |
| `deadLetters` | Object | Always present. Writeback changes that gave up: `count`, `reasons` (up to 10 distinct reason strings) and `items`, up to 50 of `{ "id", "op", "reason", "failedAt", "attempts" }`, for `Account/retryStuckChanges` and `Account/dismissStuckChanges`. `op` is the change's kind (`move`, `+flag`, `-flag`, `+kw`, `-kw`, `append`, `expunge`, `label-rename`, `label-delete`). |
| `importFailures` | Object | Always present. Messages that could not be imported: `setAside` (need a person: Retry or Dismiss), `retrying` (still retried by sync on its own) and `items`, up to 50, set-aside first, of `{ "id", "mailbox", "state" (`set_aside` or `retrying`), "attempts", "error", "firstFailedAt", "lastFailedAt" }`. `error` is why, as the import reported it, never the message's content. |
| `sendQuota` | Object | Always present. `{ "sent", "limit" }`: today's outbound count against the provider cap. |
| `writeback` | Object | Always present. `enabled` is the effective state (not the column) and `suppressedIntents` counts changes deliberately not written back while the account was shadowed. These are not failures and are not counted in `deadLetters`. |
| `pendingIntentCount` | Integer | Always present. Changes still waiting to be applied to the mailbox (pending or in flight); suppressed, applied, dead and discarded ones are not counted. |
| `syncHold` | Object | Omitted when there is no hold. `{ "code", "message" }`: sync is held off by the server and cannot be switched on yet. The only code is `gmail_sync_pending`. |
| `auth` | Object | Always present. `kind` (`password` or `oauth2`); for an OAuth account also `provider`, `state` (as `authState`), `reason` (a short stable code behind a non-active state, or `null`), `stateChangedAt` and `lastRefreshAt` (UTCDate or `null`). For a password account every field but `kind` is `null`. Never a token. |
| `gmailImport` | Object | Present only for a Gmail OAuth account. `messagesOnServer` (Integer or `null` before the first poll), `messagesImported`, `bytesImported`, `historyComplete` (Boolean), `bytesDownloadedLast24h`, `dailyBudgetBytes`, `remainingEstimateBytes` and `etaDays` (estimates; `null` until there is an average to estimate from, `0` once history is complete); `census` (`null` until taken: `messages`, `estimatedBytes`, `sampled`, `dailyBudgetBytes`, `daysAtBudget`, `takenAt`, the size check made before the first download); `pausedForBudget` (Boolean: the day's download budget is used up) and `resumesAt` (UTCDate or `null`: roughly when it carries on). |
| `gmailSetup` | Object[] | Omitted when there is nothing to fix. Gmail "Show in IMAP" problems from the last check: each `{ "code", "blocking", "message", "checkedAt" }`. `blocking` is true when sync cannot run until it is fixed (All Mail hidden); a hidden Trash or Spam only warns. <!-- wording-ok: Gmail's own label name --> |
| `sendBlocked` | Object | Present only when the account is receive-only because its provider refuses mail from it: `{ "code", "message", "since" }`. The only code is `smtp_auth_disabled`. |

## Vocabularies

Clients must tolerate unknown values in every vocabulary below.

- `authKind`: `password`, `oauth2`.
- `authState` (and `auth.state`): `active`, `needs_reauth`, `operator_error`,
  `disconnected`.
- `authProvider`: `google`, `microsoft`.
- `writebackHeldBy`: `account`, `instance`, `provider`.
- `revocation`: `revoked`, `failed`, `unsupported`, `not_configured`.
- `syncHold.code`: `gmail_sync_pending`. `sendBlocked.code`: `smtp_auth_disabled`.
- Set error types specific to this capability: `validationFailed`. The
  `auth.reason` codes are OAuth error codes reduced to lowercase letters, digits
  and underscores (for example `invalid_grant`); the set is not closed.
