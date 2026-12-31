---
urn: urn:mailroom:contacts
stability: stable
revision: 4
---
# Contacts (`urn:mailroom:contacts`)

Most contacts are created from the person's mail: every sender and recipient
Mailroom sees becomes (part of) a contact, with the addresses it has been seen at, mail
counts, and any correspondent encryption keys held. The person's own state on a
contact is a small set of markers: whether it is saved, a name of their own,
notes, details such as phones and postal addresses, VIP, and blocked. This capability reads contacts, edits those markers,
merges two contacts the person says are one (and separates them again), and
ranks senders for the clean-up view (`SenderStats/*`).

A person can also write a contact themselves (`Contact/set` `create`). Contacts
cannot be destroyed by a client.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |
| 2 | 2.3.0 | `details` on Contact, readable and settable: phones, postal addresses, links, birthday and more. `detailsMoved` in the responses of `Contact/merge` and `Contact/separate`. `create` in `Contact/set`. Contacts with no address, `mergedNoAddress` on Contact, `isMerged` on ContactAddress, and `mergedContactIds` and `mergedContacts` in `Contact/separate`. `inGroup` and `hasPhoto` in the filter of `Contact/query`. `photo`, settable, and `photoIsLink` on Contact. The AddressBookAccount, AddressBook and ContactGroup objects and their methods. |
| 3 | 2.6.0 | `googleContacts`, and `mailAccountId` on AddressBookAccount: Google contacts through a connected Gmail account. |
| 4 | 2.9.0 | `ContactFile/preview` and `ContactFile/import`: contacts from a file. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `googleContacts` | Boolean | Whether an address book can sign in with a connected Google mail account. Live instance configuration. Since revision 3. |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

```json
"urn:mailroom:contacts": { "googleContacts": false, "revision": 4, "stability": "stable" }
```

## Methods

Every method takes an optional `accountId` that must be the caller's own;
anything else is `accountNotFound`. An API key restricted to some accounts is
refused the contact methods it may otherwise call, because contacts are derived
from every account's mail.

### Contact/get

Standard `/get` for Contact objects.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `ids` | Id[] or null | no | `null` or absent returns every contact. |
| `properties` | String[] or null | no | The Contact properties to return; `id` is always returned. `null` returns all. |

**Response**: `accountId`, `state`, `list` (Contact[]), `notFound` (String[]).

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`.

**Who may call it**: a person; an API key with scope `contacts:read`; an app
device.

Example request:

```json
["Contact/get", { "ids": ["01JEXAMPLECONTACT0000000A"], "properties": ["name", "isVip", "addresses"] }, "c1"]
```

Example response:

```json
["Contact/get", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "state": "s90",
  "list": [{
    "id": "01JEXAMPLECONTACT0000000A", "name": "Pat Example", "isVip": false,
    "addresses": [{ "id": "01JEXAMPLEADDR000000000A", "address": "pat@example.net", "reachedMeAt": null }]
  }],
  "notFound": []
}, "c1"]
```

### Contact/query

Finds contacts. The default order is the autocomplete order.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `filter` | Object | no | See below. |
| `sort` | Object[] | no | At most one: `{ "property": "name" or "lastMailAt", "isAscending": Boolean (default true) }`. More than one entry, or another property, is `unsupportedSort`. |
| `position` | Int | no | Start offset; a negative value counts back from the end (RFC 8620 5.5). Default 0. |
| `limit` | UnsignedInt | no | Page size; negative is `invalidArguments`. The server's maximum is 100 (a larger request is clamped and the answer carries `limit`). |
| `calculateTotal` | Boolean | no | Accepted; `total` is always returned. |

Filter conditions (all optional, combined with AND): `text` (substring of an
address, the contact's learned name or the person's own name for it), `hasKey`
(Boolean: at least one correspondent key held, or none), `address` (one exact
address, case-insensitive), `isVip`, `isBlocked`, `isSaved` (Boolean each),
`onlyCoRecipient` (Boolean: true means contacts whose addresses were only ever
seen on other people's mail, never as a sender and never written to), `inGroup`
(Id of a ContactGroup, since revision 2: the contacts in it, saved or not; an API
key can't use it), `hasPhoto` (Boolean, since revision 2: the contacts whose `photo`
is not null, or the others; an API key can't use it).

**Response**: `accountId`, `queryState`, `canCalculateChanges` (always
`false`), `position`, `total`, `ids`, and `limit` when the server used a limit
other than the one requested.

**Errors**: `invalidArguments`, `accountNotFound`, `unsupportedSort`,
`forbidden` (an API key used `inGroup` or `hasPhoto`), `serverFail`.

**Who may call it**: a person; an API key with `contacts:read` (its query always
runs with a limit: 50 when none is sent, and never more than 100; the limit is
echoed whenever it differs from the request); an app device.

Example request:

```json
["Contact/query", { "filter": { "isSaved": true }, "sort": [{ "property": "name" }], "limit": 20 }, "c1"]
```

Example response:

```json
["Contact/query", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "queryState": "s90", "canCalculateChanges": false,
  "position": 0, "total": 1, "ids": ["01JEXAMPLECONTACT0000000A"]
}, "c1"]
```

### Contact/changes

Standard RFC 8620 `/changes` for Contact objects.

**Arguments**: `accountId` (optional), `sinceState`, `maxChanges` (positive
integer, optional; a key's call always runs with a bound).

**Response**: `accountId`, `oldState`, `newState`, `hasMoreChanges`, `created`,
`updated`, `destroyed` (Id[] each).

**Errors**: `invalidArguments`, `accountNotFound`, `cannotCalculateChanges`,
`serverFail`.

**Who may call it**: a person; an API key with `contacts:read`; an app device.

Example request:

```json
["Contact/changes", { "sinceState": "s89" }, "c1"]
```

Example response:

```json
["Contact/changes", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "oldState": "s89", "newState": "s90", "hasMoreChanges": false,
  "created": [], "updated": ["01JEXAMPLECONTACT0000000A"], "destroyed": []
}, "c1"]
```

### Contact/set

Edits the person's own markers on a contact, or creates one they write.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `ifInState` | String | no | Mismatch is `stateMismatch`. |
| `create` | Map of creation id to object | no | Since revision 2; before it every entry is `forbidden`. See below. |
| `update` | Map of Id to patch | no | Patch properties: `isSaved` (Boolean), `userName` (String or null; at most 200 characters), `notes` (String; at most 4000 characters), `details` (ContactDetail[], the whole list; see below), `photo` (Id or null: the `blobId` of an upload, or `null` to show none; see below), `isVip` (Boolean), `isBlocked` (Boolean), `blockDestination` (`"junk"` or `"trash"`). Any other property is `invalidProperties`. |
| `destroy` | Id[] | no | Every id is refused (`forbidden`). |

**Response**: `accountId`, `oldState`, `newState`, `created` (map of
creation id to the whole new Contact), `updated` (map of id to `null`), `destroyed` (always empty), `notCreated`,
`notUpdated`, `notDestroyed`.

**Method errors**: `invalidArguments`, `accountNotFound`, `stateMismatch`,
`serverFail`.

**Set errors**

| Type | When |
|---|---|
| `forbidden` | On `destroy`. An API key setting `photo`. An API key setting `isVip`, `isBlocked` or `blockDestination`, or an app device doing so (a block decides whose mail is blocked; a VIP decides whose mail wakes the person; set these in a browser). `properties` names the property. |
| `notFound` | The id does not parse or is not one of the person's contacts. |
| `alreadyExists` | On `create`: another contact has one of the addresses. `existingId` names it; save or edit that contact instead. |
| `invalidPatch` | The patch is not an object. |
| `invalidProperties` | A wrong type, an unsupported property, `blockDestination` not `junk` or `trash`, `userName` or `notes` too long, a detail that cannot be stored (the description says which and why), a `photo` that is no upload or no picture the server reads, or `isVip` together with removing the contact from contacts in one change (`isVip`, `isSaved`). |

**Creating a contact** takes `addresses` (a list of `{"address": "..."}`, at most
50) and any property an update takes. It needs a name, an address or a detail,
and is always saved: `isSaved: false` is refused. An address that is malformed,
given twice, or one of the person's own is `invalidProperties` naming
`addresses`. An address no mail has used yet adds nothing to the counts, and
`firstMailAt` and `lastMailAt` stay `null` until mail arrives.

**Setting `photo`**: upload the picture first (a JPEG, PNG or GIF of at most 10 MB
and 24 megapixels, or 12 for a progressive JPEG), then name its `blobId`. The
server makes a JPEG of its own from it and deletes the upload. A client that can
show other formats converts them first. One call sets at most 10 photos. `null`
makes the contact show none, also when an address book has one.

**A contact from an address book**: a new `userName`, changed `details` and a
`photo` chosen or removed are sent to its card within about a minute, unless the card or the address book is
read-only. A field that was changed there too keeps the address book's version,
and the contact then changes back to it. Taking `userName` away (null) is not
sent. `notes`, `isVip` and `isBlocked` never are.

**Setting `details`** replaces the whole list, in the order given; `[]` removes
every detail. Send back the entries you read, changed as needed: an entry that
carries its `id` is edited in place, and one without an `id` is new. An `id`
the contact no longer has is refused, so read the contact again and retry. A
property ContactDetail does not list is refused rather than dropped.

**Who may call it**: a person; an API key with `contacts:write` (but not for
`isVip`, `isBlocked`, `blockDestination`); an app device (same exclusion).

Example request:

```json
["Contact/set", { "update": { "01JEXAMPLECONTACT0000000A": { "isSaved": true, "notes": "Met at the conference." } } }, "c1"]
```

Example response:

```json
["Contact/set", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "oldState": "s90", "newState": "s91",
  "created": {}, "updated": { "01JEXAMPLECONTACT0000000A": null }, "destroyed": [],
  "notCreated": {}, "notUpdated": {}, "notDestroyed": {}
}, "c1"]
```

### Contact/merge

Merges contact `from` into contact `into`: the addresses, held keys and
details of `from` move to `into`, and `from` is destroyed. Two details alike
stay two. Reversible with
`Contact/separate`.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `into` | Id | yes | The contact that survives. |
| `from` | Id | yes | The contact merged away. |
| `ifInState` | String | no | Mismatch is `stateMismatch`. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | |
| `oldState`, `newState` | String | The Contact state before and after. |
| `id` | Id | `into`. |
| `destroyedId` | Id | `from`. |
| `addressesMoved` | UnsignedInt | |
| `keysMoved` | UnsignedInt | |
| `detailsMoved` | UnsignedInt | Since revision 2. |
| `keysCombined` | UnsignedInt | Held keys that were the same key on both contacts and became one. |

**Errors**: `invalidArguments` (malformed id; `into` equals `from`),
`notFound` ("no such contact": one that does not exist, was merged away, or is
not the person's), `stateMismatch`, `notesTooLong` (the joined notes would pass
4000 characters; the merge is refused rather than cutting the text),
`accountNotFound`, `serverFail`.

**Who may call it**: a person only. API keys: `forbidden` (not opened to keys).
App devices: `browserRequired` (a merge can carry a block or VIP marker to
another address).

Example request:

```json
["Contact/merge", { "into": "01JEXAMPLECONTACT0000000A", "from": "01JEXAMPLECONTACT0000000B" }, "c1"]
```

Example response:

```json
["Contact/merge", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "oldState": "s91", "newState": "s92",
  "id": "01JEXAMPLECONTACT0000000A", "destroyedId": "01JEXAMPLECONTACT0000000B",
  "addressesMoved": 1, "keysMoved": 0, "keysCombined": 0, "detailsMoved": 0
}, "c1"]
```

### Contact/separate

Moves addresses, or contacts merged in without one, out of a contact into new
contacts of their own.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `id` | Id | yes | The contact to separate addresses from. |
| `addressIds` | Id[] | no | The contact's address ids (`Contact.addresses[].id`). Not every one, unless all are `isMerged` and the contact has a `userName` or a detail of its own. |
| `mergedContactIds` | Id[] | no | Ids from `Contact.mergedNoAddress`. Since revision 2. At least one id is needed across the two lists. |
| `ifInState` | String | no | Mismatch is `stateMismatch`. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | |
| `oldState`, `newState` | String | |
| `id` | Id | The contact separated from. |
| `created` | Id[] | The contacts created. |
| `addressContacts` | Map of address id to contact id | Where each named address went. |
| `mergedContacts` | Map of Id to Id | Where each id in `mergedContactIds` went: a new contact. Since revision 2. |
| `keysMoved` | UnsignedInt | |
| `detailsMoved` | UnsignedInt | Since revision 2. |
| `restored` | Boolean | The separate took back every address of each merge the named addresses came in by, so those merges were undone on `id`: each field the merge wrote is back to its pre-merge value. A partial separate restores nothing and says `false`. |
| `keptFields` | String[] | Fields a merge wrote that were changed after it, and were therefore kept (for example `displayName`, `userName`, `notes`, `isVip`, `isSaved`, `isBlocked`). Empty unless `restored`. |

**Errors**: `invalidArguments` (malformed id; nothing named; an address or a
merged contact that is not one of the contact's; every address named when the
contact would have nothing of its own left), `notFound`, `stateMismatch`,
`accountNotFound`, `serverFail`.

**Who may call it**: a person only; `forbidden` for API keys,
`browserRequired` for app devices.

Example request:

```json
["Contact/separate", { "id": "01JEXAMPLECONTACT0000000A", "addressIds": ["01JEXAMPLEADDR000000000B"] }, "c1"]
```

Example response:

```json
["Contact/separate", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "oldState": "s92", "newState": "s93",
  "id": "01JEXAMPLECONTACT0000000A", "created": ["01JEXAMPLECONTACT0000000B"],
  "addressContacts": { "01JEXAMPLEADDR000000000B": "01JEXAMPLECONTACT0000000B" },
  "mergedContacts": {},
  "keysMoved": 0, "detailsMoved": 0, "restored": true, "keptFields": []
}, "c1"]
```

### ContactGroup/get

The person's contact groups, such as "Family". Since revision 2, like the other
ContactGroup methods. A standard `/get` (RFC 8620 section 5.1); `ids` `null`
returns them all, by name.

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`.

**Who may call it**: a person, or their app on a device.

### ContactGroup/query

The ids of the groups, by name.

**Arguments**: `accountId` and `filter` (Object or null) with `hasMember` (Id of a
contact, optional). There are no pages: a person has at most 1,000 groups.

**Response**: `accountId`, `queryState`, `canCalculateChanges` (`false`),
`position` (0), `ids` and `total`.

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`.

**Who may call it**: a person, or their app on a device.

### ContactGroup/changes

A standard `/changes` (RFC 8620 section 5.2). A group is `updated` when its name,
its members or its address books change.

**Errors**: `invalidArguments`, `accountNotFound`, `cannotCalculateChanges`,
`serverFail`.

**Who may call it**: a person, or their app on a device.

### ContactGroup/set

Makes, changes and deletes groups. A change goes to the address books that have
the group within about a minute: to its card there, or to its members' cards. What
does not get there is in `AddressBook/lostEdits`.

**Arguments**: `accountId`, `ifInState`, `create`, `update` and `destroy`, as in
RFC 8620 section 5.3.

**Create** takes `name` (String, required) and `memberIds`. The group is in
Mailroom only until `AddressBook/addGroup`.

**Update** takes `name`, `memberIds` as a whole, or `memberIds/` and a contact id,
`true` to add and `null` to remove. Someone with no card in an address book that
has the group is in it in Mailroom only. Nobody gets a card because of a group.

**Destroy** deletes the group in Mailroom and in its address books. The people in it
and their cards stay. Ask first, and say how many people are in it.

**Set errors**: `invalidProperties`; `alreadyExists` (another group has the name;
case and extra spaces don't count); `overQuota` (at most 1,000 groups, and 5,000
people in one); `notFound`; and `forbidden`: an address book that has the group
can't be changed, and the change would have to be made there.

**Errors**: `invalidArguments`, `accountNotFound`, `stateMismatch`, `forbidden`,
`serverFail`.

**Who may call it**: a person.

Example request:

```json
["ContactGroup/set", { "update": { "01JEXAMPLEGROUP0000000000A": { "memberIds/01JEXAMPLECONTACT00000000A": true } } }, "c1"]
```

Example response:

```json
["ContactGroup/set", {
  "accountId": "01JEXAMPLEUSER0000000000000", "oldState": "4", "newState": "5",
  "created": {}, "updated": { "01JEXAMPLEGROUP0000000000A": null }, "destroyed": [],
  "notCreated": {}, "notUpdated": {}, "notDestroyed": {}
}, "c1"]
```

### SenderStats/get

The clean-up ranking: the person's senders (or their domains, or their mailing
lists) by volume or by neglect, in a window. Computed on demand and read-only:
it has no state and writes nothing.

Counted messages are the person's own, not deleted, not junk (by the rules a
search applies by default), not drafts, with a From address, and not from the
person themselves. A message is **neglected** when it is unread now, or when
Mailroom recorded that the person archived it before reading it.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `groupBy` | String | no | `"address"` (default), `"domain"` or `"list"`. |
| `sort` | String | no | `"volume"` (default) or `"neglect"` (neglected count first, then share). |
| `sinceDays` | UnsignedInt or null | no | A positive whole number of days, at most 36500; `null` is all time. |
| `position` | UnsignedInt | no | Offset into the ranking. |
| `limit` | UnsignedInt | no | 1 to 200. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | |
| `groupBy`, `sort` | String | What was used. |
| `sinceDays` | UnsignedInt or null | Echoed. |
| `since` | UTCDate or null | The window's start, to pass back to `SenderStats/emailIds` so an action enumerates the window the row was counted in. |
| `position` | UnsignedInt | |
| `total` | UnsignedInt | The number of groups in the window. |
| `list` | SenderStat[] | |

**Errors**: `invalidArguments` (bad `groupBy`, `sort`, `sinceDays`,
`position` or `limit`), `accountNotFound`, `serverFail`.

**Who may call it**: a person and an app device. API keys: `forbidden` (not
opened to keys).

Example request:

```json
["SenderStats/get", { "groupBy": "domain", "sort": "neglect", "sinceDays": 90, "limit": 20 }, "c1"]
```

Example response:

```json
["SenderStats/get", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "groupBy": "domain", "sort": "neglect", "sinceDays": 90, "since": "2026-09-11T09:00:00Z",
  "position": 0, "total": 1,
  "list": [{
    "key": "news.example.net", "displayName": "Example News", "total": 40, "unread": 38, "neglected": 38,
    "neglectShare": 0.95, "lastReceivedAt": "2026-12-09T08:00:00Z", "addressCount": 1,
    "addresses": [{ "address": "hello@news.example.net", "contactId": "01JEXAMPLECONTACT0000000C", "name": "Example News",
      "isVip": false, "isBlocked": false, "correspondent": false }],
    "unsubscribeEmailId": "01JEXAMPLEMESSAGE000000000", "actionable": true
  }]
}, "c1"]
```

### SenderStats/emailIds

Lists the messages one ranking row counted, newest first, so a clean-up action
(archive, move, block) acts on exactly that row's messages.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `groupBy` | String | no | `"address"` (default), `"domain"` or `"list"`. |
| `key` | String | yes | The row's `key`; it must be `actionable` (exactly one address, domain or list). |
| `since` | UTCDate or null | no | The ranking's `since`. |
| `position` | UnsignedInt | no | Offset. |
| `limit` | UnsignedInt | no | 1 to 1000 (default 1000). |

**Response**: `accountId`, `position`, `total` (messages in the row), `ids`
(Id[]).

**Errors**: `invalidArguments` (bad `groupBy`; a `key` that does not name
exactly one address, domain or list; bad `since`, `position` or `limit`),
`accountNotFound`, `serverFail`.

**Who may call it**: a person and an app device. API keys: `forbidden`.

Example request:

```json
["SenderStats/emailIds", { "groupBy": "domain", "key": "news.example.net", "since": "2026-09-11T09:00:00Z" }, "c1"]
```

Example response:

```json
["SenderStats/emailIds", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "position": 0, "total": 40,
  "ids": ["01JEXAMPLEMESSAGE000000000"]
}, "c1"]
```

### AddressBookAccount/get

Standard `/get` for AddressBookAccount objects: the address book (CardDAV)
servers the person signs in to. Since revision 2, like every method below.

**Arguments**: `accountId` (Id, optional); `ids` (Id[] or null; `null` or absent
returns every one).

**Response**: `accountId`, `state`, `list` (AddressBookAccount[]), `notFound`
(String[]).

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`.

**Who may call it**: a person. Not an API key, and not an app device.

### AddressBookAccount/changes

Standard `/changes` (RFC 8620 section 5.2) for AddressBookAccount.

**Arguments**, **response** and **errors**: as `Contact/changes`.

**Who may call it**: a person.

### AddressBookAccount/set

Connects to an address book server, changes the connection, or disconnects.

**Arguments**: `accountId`, `ifInState`, `create`, `update` and `destroy`, as in
RFC 8620 section 5.3. At most 10 creates and updates in one call.

**Create** signs in to the server first and lists the address books there. The
account is stored only if that worked, with its address books and with none of
them syncing.

| Property | Type | Required | Description |
|---|---|---|---|
| `serverUrl` | String | yes | A host name or an `https://` address. Mailroom finds the address books from either (RFC 6764). |
| `username` | String | yes | |
| `password` | String | yes | Write-only: it is stored encrypted and never returned. Use an app password where the provider offers one. |
| `name` | String | no | What to call it, at most 200 characters. The server's name when left out. |
| `allowedHosts` | String[] | no | Other hosts the person agreed to sign in to; see `host` below. |

**Google contacts** (since revision 3, where `googleContacts` is `true`): send
`mailAccountId`, the Id of one of the person's Google mail accounts, in place of
`serverUrl`, `username`, `password` and `allowedHosts`. Mailroom uses that account's
sign-in. The reason `permission` means that it does not cover the contacts yet: send
the person to Google with `Account/oauthStart` and `contacts`, then repeat the call.
All of Google's address books are read-only.

**Update** takes `name`, `password` and `allowedHosts`. A new password or a new
list of hosts signs in again and refreshes the address books; if the sign-in
fails, nothing changes. A host that is not on the list yet needs `password` in
the same update, unless the account's `state` is `needsHost` and `stateDetail`
names that host. `serverUrl` and `username` can't be changed: connect again. For
Google contacts it takes `name` and `mailAccountId`, which signs in again with that
mail account; it has to be the same Google account.

**Destroy** removes the account, its password and its address books from
Mailroom. Nothing is deleted on the server. The contacts stay, with what was
imported into them. With the argument `removeImported` (Boolean) set to `true`,
the phones and other details that came from the account's cards are removed, and
the contacts that only the import had saved are no longer saved. Their names,
addresses, mail and the person's notes stay.

**Set errors**: `invalidProperties`; `alreadyExists` (this server and user name
are connected already; `existingId` names the account); `overQuota` (at most 10
accounts); `notFound`; and `validationFailed` when the sign-in failed, with a
`reason`:

| `reason` | Meaning |
|---|---|
| `password` | The server refused the user name or password. |
| `permission` | Google does not let Mailroom read the contacts: the person has not allowed it, or the operator has not turned it on at Google. Since revision 3. |
| `host` | The server sends the person to another host, named in `host`. Nothing was sent there. Ask the person, then repeat the call with that host in `allowedHosts`. |
| `notFound` | No address books were found at that address. |
| `privateAddress` | The server has a private network address. An administrator can allow its name in `MAILROOM_PRIVATE_ADDRESS_BOOK_HOSTS`. |
| `authMethod` | The server does not accept a password sign-in. |
| `insecure` | The server redirected to an address that is not `https`. |
| `unreachable` | The server did not answer, or its answer could not be read. |

**Errors**: `invalidArguments`, `accountNotFound`, `stateMismatch`,
`requestTooLarge`, `serverFail`.

**Who may call it**: a person.

Example request:

```json
["AddressBookAccount/set", { "create": { "a": { "serverUrl": "dav.example.com", "username": "pat", "password": "app-password" } } }, "c1"]
```

Example response, when the server sends the person to another host:

```json
["AddressBookAccount/set", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "oldState": "s4", "newState": "s4",
  "created": {}, "updated": {}, "destroyed": [], "notUpdated": {}, "notDestroyed": {},
  "notCreated": { "a": { "type": "validationFailed", "reason": "host", "host": "books.example.net",
    "description": "the server sends you to another host, books.example.net; agree to it to sign in there" } }
}, "c1"]
```

### AddressBook/get

Standard `/get` for AddressBook objects: the address books found on those
servers.

**Arguments**, **response** and **errors**: as `AddressBookAccount/get`, with
AddressBook objects in `list`.

**Who may call it**: a person.

### AddressBook/changes

Standard `/changes` for AddressBook. Connecting, reconnecting and disconnecting
an account change its address books too.

**Arguments**, **response** and **errors**: as `Contact/changes`.

**Who may call it**: a person.

### AddressBook/set

Turns the sync of single address books on and off, and answers for a paused one.

**Arguments**: `accountId`, `ifInState` and `update`. A patch holds one of these.
Address books are made and removed on
their own server, so every `create` and `destroy` is refused with `forbidden`.

| Property | Type | Description |
|---|---|---|
| `syncEnabled` | Boolean | `true` imports the address book within about a minute, and then syncs it every 15 minutes. A client shows `AddressBook/preview` first and lets the person decide. |
| `removeMissing` | UnsignedInt | The person's yes to removing the cards that are missing from a `paused` address book. It must be the number in `missingCards`, or 0 to remove nothing and look again. If more are missing by the time of the next sync, it pauses again. |

**Set errors**: `invalidProperties`, `notFound`, `forbidden`, `overQuota` (at
most 20 address books sync).

**Errors**: `invalidArguments`, `accountNotFound`, `stateMismatch`, `serverFail`.

**Who may call it**: a person.

### AddressBook/preview

What importing an address book would do. It reads every card on the server and
changes nothing, there or in Mailroom. That can take minutes, so the first call
starts it and answers `running`; call again every few seconds until it is `done`
or `failed`. The same answer is given for 15 minutes.

**Arguments**: `accountId`, `addressBookId` (Id) and `refresh` (Boolean: look
again although there is an answer).

**Response**: `accountId`, `addressBookId`, `status` (`running`, `done` or
`failed`), `reason` (String or null) and `report` (AddressBookReport or null).

When it `failed`, `reason` is one of those in `AddressBookAccount/set`, or
`tooManyCards` (over 10,000), `busy` (another preview is running; try again
later) or `unavailable`. For `password` and `host`, the account waits for the
person.

**Errors**: `invalidArguments` (also when there is no such address book),
`accountNotFound`, `serverFail`.

**Who may call it**: a person.

### AddressBook/questions

The cards of an address book that wait for the person's answer, because their
email addresses could belong to more than one person. They are linked to nothing
until then. Whom a card may belong to is worked out at each call. The number of
waiting cards is not part of the AddressBook object, so `AddressBook/changes`
does not report it.

**Arguments**: `accountId`, `addressBookId` (Id) and `limit` (UnsignedInt, 20 by
default and at most 50).

**Response**: `accountId`, `addressBookId`, `list` (AddressBookQuestion[], the
first ones; answered cards leave the list) and `total` (UnsignedInt: all that
wait).

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`. An address book
that does not exist has no questions.

**Who may call it**: a person.

### AddressBook/answer

Links one waiting card. Nothing is sent to the address book's server.

**Arguments**: `accountId`, `cardId` (Id) and `contactIds` (Id[], required):

- one of the card's `contactIds`: the card belongs to that contact;
- several of them: they are one person, so they are merged into the first, as
  `Contact/merge` does, and the card belongs to it;
- an empty list: it is someone else, who becomes a new contact.

An address that a contact not named has stays with that contact.

**Response**: `accountId`, `cardId` and `contactId` (Id: the card's contact).

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`, and:

- `notFound`: the card is not waiting for an answer (any more), or its address
  book is not syncing.
- `stateMismatch`: a contact is not, or no longer, one of the card's. Call
  `AddressBook/questions` again.
- `notesTooLong`: the merged contacts' notes would be too long together.

**Who may call it**: a person.

### AddressBook/addContact

Adds a contact to an address book. The card is written to the server within about
a minute, with the contact's name, its details and the addresses named here. From
then on, changes to the contact go there too. The person's notes and markers never
do. A detail that a card can't hold stays in Mailroom only.

**Arguments**: `accountId`, `addressBookId` (Id), `contactId` (Id) and `addresses`
(String[], required: those of the contact's email addresses to send. Some may have
been learned from mail, so show them to the person first).

**Response**: `accountId`, `addressBookId` and `contactId`.

**Errors**: `invalidArguments` (also when an address is not the contact's, or when
it has no name and no address is named), `accountNotFound`, `serverFail`, and:

- `notFound`: there is no such contact.
- `stateMismatch`: the contact is in the address book or on its way there, or the
  address book is read-only, not syncing or not there.

**Who may call it**: a person.

### AddressBook/addGroup

Puts a contact group in an address book too, within about a minute. It takes the
form that address book uses: a card of its own, or a category on its members' cards.
Members with no card there stay in it in Mailroom only.

**Arguments**: `accountId`, `addressBookId` (Id, required) and `contactGroupId`
(Id, required).

**Response**: `accountId`, `addressBookId` and `contactGroupId`.

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden`, `serverFail`,
`notFound` (there is no such group), and `stateMismatch`: the address book is
read-only or not syncing, or has the group already.

**Who may call it**: a person.

### AddressBook/deleteCard

Deletes a contact's card from its address book, on the server and so on every
device that uses it, within about a minute. The contact stays as it is, details
included. A card that was changed there since the person saw it is not deleted:
it appears in `AddressBook/lostEdits` with `op` `delete`, and
`AddressBook/applyLostEdit` then deletes the version Mailroom has by now.

**Arguments**: `accountId` and `cardId` (Id: an `id` in the contact's `cards`).

**Response**: `accountId` and `cardId`.

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`, and
`stateMismatch`: the card is gone or on its way out, or its address book is
read-only or not syncing.

**Who may call it**: a person.

### AddressBook/missingAddresses

The email addresses of a contact that one of its cards doesn't have, such as those
Mailroom learned from mail. They are not sent there by themselves.

**Arguments**: `accountId` and `contactId` (Id, required).

**Response**: `accountId`, `contactId` and `list`: for each card that lacks some
and can be written to, `cardId` (Id), `addressBookId` (Id) and `addresses`
(String[]). Those already on their way to it are left out.

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`.

**Who may call it**: a person.

### AddressBook/addAddresses

Adds email addresses of a contact to its card on the server, within about a
minute. When that fails, `AddressBook/lostEdits` lists them as details with the
kind `email`.

**Arguments**: `accountId`, `cardId` (Id, required) and `addresses` (String[],
required: some that `AddressBook/missingAddresses` gives for the card).

**Response**: `accountId` and `cardId`.

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`, and
`stateMismatch`: the card can't be written to (any more), it has one of them, or
the contact doesn't.

**Who may call it**: a person.

### AddressBook/detachCard

Takes a card from a contact it does not belong to, and makes a new contact for
it, saved and with the card's name and details. From the first contact goes what
came from the card: its details, its name, and its email addresses unless there
is mail with them. Nothing is sent to the server. `Contact/merge` then joins the
new contact with the right one, if there is one.

**Arguments**: `accountId` and `cardId` (Id: an `id` in the contact's `cards`).

**Response**: `accountId`, `cardId` and `contactId` (Id: the new contact).

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`, and
`stateMismatch`: the card is gone or its address book is not syncing, a change is
still on its way to it, or the contact would have neither an address nor another
card left.

**Who may call it**: a person.

### AddressBook/deletedCards

The cards deleted from any of the person's address books, on a device or with
`AddressBook/deleteCard`, newest first. Mailroom keeps them for 30 days.

**Arguments**: `accountId` and `limit` (UnsignedInt, 20 by default and at most
50).

**Response**: `accountId`, `list` (DeletedCard[]) and `total` (UnsignedInt: all
there are).

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`.

**Who may call it**: a person.

### AddressBook/putBackCard

Writes a deleted card to its address book again, exactly as it was, within about a
minute. It goes back to the contact it was linked to. When that contact is gone or
has another card there by now, the card is matched as a new one is. When the
server doesn't take it, it stays in the list, and `AddressBook/lostEdits` says why
with `op` `putBack`.

**Arguments**: `accountId` and `cardId` (Id, required).

**Response**: `accountId` and `cardId`.

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`, and
`stateMismatch`: `canPutBack` is false by now, or the card is no longer kept.

**Who may call it**: a person.

### AddressBook/lostEdits

The edits of contacts that did not reach their address book card, newest first.
They are kept for 30 days, until they are applied again or dismissed.

**Arguments**: `accountId`, `contactId` (Id, optional: only this contact's) and
`limit` (UnsignedInt, 20 by default and at most 50).

**Response**: `accountId`, `list` (LostEdit[]) and `total` (UnsignedInt: all
there are).

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`.

**Who may call it**: a person.

### AddressBook/applyLostEdit

Makes a lost edit again: the contact shows it, and it is queued for the card. A
name replaces the one the card has now. A detail that was changed in the address
book is not replaced: the lost one is added next to it. A birthday is replaced,
because there is only one. The edit leaves the list. When it does not reach the
card again, a new one appears.

**Arguments**: `accountId` and `id` (Id, required).

**Response**: `accountId` and `id`.

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`, and:

- `notFound`: there is no such lost edit (any more).
- `stateMismatch`: `canApply` is false by now.

**Who may call it**: a person.

### AddressBook/dismissLostEdit

Takes a lost edit off the list. The contact and the card stay as they are.

**Arguments**: `accountId` and `id` (Id, required).

**Response**: `accountId` and `id`.

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`, and `notFound`
when there is no such lost edit (any more).

**Who may call it**: a person.

### ContactFile/preview

What importing a file of contacts would do. The file is one that another program
exported: vCards, or a table (CSV) with the English column names of Google Contacts,
Outlook or Thunderbird. Upload it first, and name the upload here. What it holds
decides how it is read, not its name or type.

Nothing is changed. A large file takes a while, so the first call starts it and
answers `running`; call again every second or so until it is `done` or `failed`. The
same answer is given for 15 minutes, or until another file is asked about.

**Arguments**: `accountId`, `blobId` (Id, required: an upload of this account) and
`refresh` (Boolean: look again although there is an answer. Leave it out while asking
for the answer).

**Response**: `accountId`, `blobId`, `status` (`running`, `done` or `failed`),
`reason` (String or null) and `report` (ContactFileReport or null).

When it `failed`, `reason` is one of:

| Reason | Meaning |
|---|---|
| `notContacts` | The file is neither vCards nor a table with contacts. |
| `columns` | It is a table, and none of its columns that name a person is known. |
| `tooLarge` | It is over 50 MB. |
| `tooMany` | It has over 10,000 entries. |
| `busy` | Another file of this account is being read, or too many of others are. Try again later. |
| `unavailable` | This server can't import contacts. |
| `failed` | Something went wrong in Mailroom. |

**Errors**: `invalidArguments` (also when there is no such upload), `accountNotFound`,
`serverFail`.

**Who may call it**: a person.

### ContactFile/import

Adds the people in the file to the contacts and saves them. It is asked for like
`ContactFile/preview`, whose report says what it does:

- An entry belongs to the contact that has one of its email addresses, and never to one
  that only has the same name. The contact gets what it doesn't have yet. What it has
  stays, the name the person gave it included.
- Without such a contact, the entry becomes a new one.
- An entry whose addresses belong to several contacts is left out, unless `onePerson`
  says that they are one person.
- An address that another entry with another name had first stays with that one.
- An entry that has nothing new changes nothing, so a file can be imported again.
- Nothing is sent to an address book. A group that an address book has gets nobody from
  the file, and a contact with a card there keeps its photo or lack of one.

If it fails halfway, what it added stays, and importing again goes on from there. The
upload is deleted after an import that left no question open.

**Arguments**: as `ContactFile/preview`, and `onePerson` (Id[][Id], by the `entry` of a
question: all of its `contactIds`. They are merged into the first one it lists, as
`Contact/merge` does, and the entry belongs to it). It counts only in the call that
starts the import.

**Response** and **errors**: as `ContactFile/preview`. `report` is what was done.

**Who may call it**: a person.

## Objects

### Contact

| Property | Type | Description |
|---|---|---|
| `id` | Id | |
| `displayName` | String | The name learned from mail (may be empty). |
| `name` | String | The name to show: the person's own `userName` when set, else `displayName`. |
| `userName` | String or null | The person's own name for the contact. |
| `notes` | String | The person's notes. |
| `details` | ContactDetail[] | Phones, postal addresses and so on, in the person's order. Since revision 2. |
| `cards` | ContactCard[] | Its cards in address books. Since revision 2. |
| `isSaved` | Boolean | Listed on the Contacts page. Set by sending to the contact, by `isSaved` or by `isVip`. |
| `savedAt` | UTCDate or null | |
| `inboundCount` | UnsignedInt | Sightings other than the person's own sent mail (mail from them, or mail they were a co-recipient of). Statistics, not synced state. |
| `outboundCount` | UnsignedInt | Messages the person sent to them. |
| `firstMailAt` | UTCDate or null | The earliest sighting across the contact's addresses. |
| `lastMailAt` | UTCDate or null | The latest sighting. |
| `addresses` | ContactAddress[] | May be empty. |
| `photo` | ContactPhoto or null | The photo the contact shows: the one chosen in Mailroom, else the one of its card linked first. Since revision 2. Not for API keys. |
| `photoIsLink` | Boolean | It shows none, and an address book has the web address of one. Mailroom does not open it, and neither should a client. Since revision 2. Not for API keys. |
| `mergedNoAddress` | MergedContact[] | The contacts merged into this one that brought no address, each `{id, name}`; `name` may be empty. Since revision 2. |
| `keys` | ContactKeySummary[] | Correspondent public keys held. |
| `isVip` | Boolean | The person's marker. |
| `isBlocked` | Boolean | New mail from a blocked contact's addresses goes to `blockDestination`; stored mail is not moved. |
| `blockDestination` | String | `"junk"` or `"trash"`. |
| `blockedAt` | UTCDate or null | |

**ContactPhoto**: `blobId` (Id, for the download URL; another picture has another
one) and `source` (`"mailroom"`: the person chose it; `"addressBook"`: it is a
card's. More may be added). The download is always a JPEG of at most 512 pixels a
side that the server made itself, without the metadata of the original. The `blobId`
can't be attached to a message.

**ContactAddress**: `id` (Id, what `Contact/separate` names), `address`,
`reachedMeAt` (String or null: the person's own address the correspondent
reached them at, when known), `isMerged` (Boolean: it came with a contact merged
into this one; since revision 2).

**ContactDetail** (since revision 2; at most 100 on a contact):

| Property | Type | Description |
|---|---|---|
| `id` | Id | Leave it out for a new detail. |
| `kind` | String | `phone`, `address`, `url`, `organization`, `title`, `birthday`, `nickname` or `note`. |
| `label` | String | The person's label, such as `work`; may be empty. At most 60 characters. |
| `value` | String | What to show. At most 1000 characters (4000 for a `note`). A `birthday` is `YYYY-MM-DD`, or `--MM-DD` when the year is not known. A `url` starts with `https://` or `http://`. For an `address` the server makes it from `address` and ignores what is sent. |
| `address` | PostalAddress or null | For the kind `address` only: `poBox`, `extended`, `street`, `locality`, `region`, `postalCode` and `country`, each a String. |

**ContactCard** (since revision 2): `id` (Id or null: `null` while the card is on
its way to the server), `addressBookId` (Id), `isReadOnly` (Boolean: changes
to the contact are not sent to it) and `isDeleting` (Boolean: it is about to be
deleted there).

**ContactKeySummary**: `fingerprint` (String), `kind` (see Vocabularies),
`source` (String), `refused` (Boolean: the person chose to keep an older key
rather than this one, so it is never encrypted to), `fetchedAt` (UTCDate: when
the key was last seen). Public facts only.

### ContactGroup

Since revision 2. Two groups never have the same name: "Family" in two address books
is one group.

| Property | Type | Description |
|---|---|---|
| `id` | Id | |
| `name` | String | At most 200 characters. |
| `memberIds` | Id[Boolean] | The contacts in it, each `true`. |
| `onlyInMailroom` | Id[] | Those of them that no address book has in the group. |
| `addressBooks` | Object[] | Where the group is kept; empty for one that is in Mailroom only. Each has `addressBookId` (Id), `form` (String: `card` or `category`), `unknownMembers` (UnsignedInt: how many in it there are nobody Mailroom has), `isReadOnly` (Boolean) and `isPending` (Boolean: it is on its way there). |

### AddressBookAccount

Since revision 2.

| Property | Type | Description |
|---|---|---|
| `id` | Id | |
| `name` | String | |
| `serverUrl` | String | The address as typed, in `https://` form. |
| `username` | String | |
| `allowedHosts` | String[] | Hosts besides the server's own domain that the person agreed to sign in to. |
| `state` | String | `new`, `ok`, `needsPassword`, `needsHost` or `error`. |
| `stateDetail` | String | Why, for people. For `needsHost`, the host to agree to. |
| `checkedAt` | UTCDate or null | When the last sign-in worked. |
| `mailAccountId` | Id or null | The Google mail account whose sign-in it uses. `null` for one with a password, and once that mail account is deleted. Since revision 3. |

### AddressBook

Since revision 2.

| Property | Type | Description |
|---|---|---|
| `id` | Id | |
| `addressBookAccountId` | Id | The AddressBookAccount it belongs to. |
| `name` | String | May be empty. |
| `url` | String | |
| `syncEnabled` | Boolean | Off until the person turns it on. |
| `isReadOnly` | Boolean | The server lets the person read it but not change it. |
| `state` | String | `idle` (not synced yet), `ok`, `paused` (waiting for the person) or `error`. |
| `stateDetail` | String | Why, for people. |
| `missingCards` | UnsignedInt | When `paused`: how many cards Mailroom has that disappeared from the server at once. Nothing is synced until the person answers (`removeMissing`). Otherwise 0. |
| `lastSyncedAt` | UTCDate or null | |

### AddressBookQuestion

| Property | Type | Description |
|---|---|---|
| `cardId` | Id | |
| `name` | String | The card's name; may be empty. |
| `addresses` | String[] | The card's email addresses, without the person's own. |
| `contactIds` | Id[] | The contacts that have one of them. It can be empty when they changed since. |
| `hasOtherCard` | Boolean | There is one such contact, and another card of this address book is already linked to it. |

### DeletedCard

Since revision 2.

| Property | Type | Description |
|---|---|---|
| `cardId` | Id | |
| `addressBookId` | Id | |
| `name` | String | The card's name; may be empty. |
| `addresses` | String[] | The card's email addresses. |
| `deletedAt` | UTCDate | When Mailroom learned that it was deleted. |
| `canPutBack` | Boolean | Its address book syncs and can be written to, and the card isn't on its way back yet. |
| `isOnItsWay` | Boolean | It is on its way back. |

### LostEdit

| Property | Type | Description |
|---|---|---|
| `id` | Id | |
| `op` | String | `update`: an edit of a card. `add`: the contact was not added to the address book; `name` is `null` and `details` is empty. `delete`: the card is still there; likewise. `putBack`: a deleted card is not back; likewise. |
| `addressBookId` | Id | |
| `contactId` | Id\|null | `null` when the contact is gone. |
| `reason` | String | Why: `changedThere` (the address book had changed the same thing, and that version stayed), `deletedThere` (the card is gone), `refused` (the server did not allow it), `readOnly` (the card can't be changed safely), `cantHold` (a card can't hold the value) or `trouble` (the server failed five times). More may be added. |
| `at` | UTCDate | When Mailroom gave up. |
| `name` | Object\|null | The name that did not get there: `was` and `now` (String). |
| `details` | Object[] | The details that did not: `was` and `now`, each `null` or an object with `kind`, `label` and `value` as on Contact, or with the kind `email` for an email address. A detail without `was` was added, one without `now` removed. |
| `photo` | String\|null | `chosen` or `removed`, when the photo is what did not get there. |
| `group` | Object\|null | For an edit about a contact group: its `name` (String), and how many people or groups the edit `adds` and `removes` (UnsignedInt) on that card. With `op` `add`, the group that was not added to the address book; with `delete`, the one that is still there. |
| `canApply` | Boolean | Whether `AddressBook/applyLostEdit` can work: the card is there and can be written to, its address book syncs, and the reason is not `cantHold`. |

### AddressBookReport

Since revision 2. Each card is counted in exactly one of the rows from
`newContacts` to `notFetched`, except one that is deleted during the preview. Every property is an UnsignedInt.

| Property | Description |
|---|---|
| `cards` | Cards on the server. |
| `newContacts` | Become a new contact. |
| `newWithoutAddress` | Become a new contact with no email address. |
| `linked` | Link to the one contact that has their addresses. |
| `askSeveral` | Their addresses belong to several contacts. Nothing is linked or merged. |
| `askSecond` | Their contact has another card in this address book. Nothing is linked. |
| `groups` | Groups, which are not people. |
| `unreadable` | Can't be read. |
| `alreadyHere` | Mailroom has them from an earlier sync. |
| `notFetched` | The server would not give them. |
| `saved` | Contacts that become saved, new ones included. |
| `keepsName` | Linked contacts that keep the name the person gave them, where the card has another. |
| `readOnly` | Cards that Mailroom would show and never change. |
| `ownAddresses` | Addresses left out because they are the person's own. |
| `badAddresses` | Addresses left out because they can't be used. |
| `leftOut` | Other values that a contact can't hold. |

### ContactFileReport

Since revision 4. Each entry of the file is counted in exactly one of `newContacts`,
`updated`, `alreadyHere`, `ask`, `self` and `unreadable`. Properties without a type are
UnsignedInts.

| Property | Description |
|---|---|
| `entries` | Entries in the file. A group's own card is none. |
| `newContacts` | Become a new contact. |
| `updated` | Add something to a contact, or save it. |
| `alreadyHere` | Have nothing that isn't there already. |
| `ask` | Have addresses of several contacts, and are left out. |
| `questions` | Object[]. The first 200 of those: `entry` (UnsignedInt: its place in the file, from 0), `name`, `addresses` (String[]) and `contactIds` (Id[]). |
| `self` | Have only addresses of the person's own, and are left out. |
| `unreadable` | Can't be read, or say nothing to tell a person by. |
| `joined` | Contacts merged into another because `onePerson` said so. |
| `keepsName` | Contacts that keep the name the person gave them, where the file has another. |
| `photos` | Contacts that get a photo. |
| `groups` | String[]. The groups that people are added to. Those that don't exist are made. |
| `groupsInBook` | String[]. Groups of the file that an address book has, which are left as they are. |
| `ownAddresses` | Addresses left out because they are the person's own. |
| `sharedAddresses` | Addresses that stay with someone else in the file. |
| `badAddresses` | Addresses left out because they can't be used. |
| `leftOut` | Other values that a contact can't hold, or has one of already, such as a birthday. |
| `columnsNotUsed` | String[]. Columns that hold something Mailroom has no place for or does not know, as the file names them: the first 50, and a long name is cut. |
| `unclearBirthdays` | Birthdays left out because they could be two dates, or are no date that is known. |

### SenderStat

| Property | Type | Description |
|---|---|---|
| `key` | String | The address, domain or list id the row groups by. |
| `displayName` | String | |
| `total` | UnsignedInt | Counted messages. |
| `unread` | UnsignedInt | |
| `neglected` | UnsignedInt | See `SenderStats/get`. |
| `neglectShare` | Number | `neglected / total`, rounded to 3 places. |
| `lastReceivedAt` | UTCDate | |
| `addressCount` | UnsignedInt | Distinct From addresses in the group. |
| `addresses` | SenderAddress[] | At most 20, newest first. |
| `unsubscribeEmailId` | Id or null | The newest message in the group carrying a List-Unsubscribe header. |
| `actionable` | Boolean | The key can be searched for as exactly this row. A client offers no action on a row that is not. |

**SenderAddress**: `address`, `contactId` (Id or null), `name` (String; empty
when unknown), `isVip`, `isBlocked`, `correspondent` (Boolean: the person has
written to this address).

## Vocabularies

Clients must tolerate unknown values.

- `Contact.blockDestination`: `"junk"`, `"trash"`.
- `ContactKeySummary.kind`: `"pgp"` (the only kind the server holds today).
- `ContactKeySummary.source`: `"autocrypt"`, `"wkd"`, `"manual"`, `"keyserver"`.
- `SenderStats` `groupBy`: `"address"`, `"domain"`, `"list"`; `sort`:
  `"volume"`, `"neglect"`. These are closed for the arguments (anything else is
  `invalidArguments`).
- `Contact/query` sort property: `"name"`, `"lastMailAt"` (closed; others are
  `unsupportedSort`).
- `Contact/separate` `keptFields` names Contact properties.
