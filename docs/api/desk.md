---
urn: urn:mailroom:desk
stability: experimental
revision: 10
---
# Inbox (`urn:mailroom:desk`)

The Inbox is Mailroom's main view, and this capability (identified as `desk` in code) is its API: the
user's **areas** (named places that mail is filed into, each fed by a label of its own and
optionally by categories and further labels), a line that splits each area
into **Important** (above the line, worth reading now) and **Not important** mail in
**the drawer** (below it), learned sorting, follow-up reminders, Day-one setup, and display
preferences.

**This capability is `experimental`.** It is to be reworked in a later milestone,
so its methods, arguments and objects may change incompatibly in a MINOR
release, with a changelog entry. Do not build a long-lived integration on it
without reading the compatibility rules (`compatibility.md`).

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |
| 2 | 2.1.0 | `DeskPreferences.archiveMarksRead`. |
| 3 | 2.3.0 | `Area.presentation`, `Area.notify` and `Area.members` (bundles), and the same three in `Area/set`. |
| 4 | 2.3.0 | `Area/previewMemberMove` and `Area/moveMemberMail`: moving a bundle member's existing mail into the bundle, report first. |
| 5 | 2.3.0 | `DeskPreferences.readReceiptPolicy`: the incoming read-receipt setting, so the choice follows you to every device. |
| 6 | 2.3.0 | `DeskPreferences.language`: the language the web app and the server's own pages and emails use, so the choice follows you to every device. |
| 7 | 2.3.0 | `DeskPreferences.shortcuts`: the keyboard shortcuts the user changed, and the switch for single-character shortcuts. |
| 8 | 2.3.0 | `ClientPreferences.rowPhotos`: contact photos in the message list. |
| 9 | 2.6.0 | `LearnedSender.kind`: what the user files teaches its own kind of mail only, and the answer says which kind it is about. The verdict and reason `other_kind`. |
| 10 | 2.7.0 | Scheduled bundles: `Area.schedule` and `Area.nextDeliveryAt`, `schedule` in `Area/set`, `Area/deliverNow`, and `held` in a `SummaryRow`. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `clientFamilies` | String[] | The values `ClientPreferences.family` takes: `web`, `phone`, `desktop`. |
| `themes` | String[] | The values of `ClientPreferences.theme`: `system`, `light`, `dark`. |
| `densities` | String[] | The values of `ClientPreferences.density`: `compact`, `normal`, `relaxed`. |
| `messageOpens` | String[] | The values of `ClientPreferences.messageOpens`: `beside`, `focused`. |
| `textSizes` | String[] | The values of `ClientPreferences.textSize`, ordered smallest to largest: `xs`, `s`, `m`, `l`, `xl`. |
| `rowLayouts` | String[] | The values of `ClientPreferences.rowLayout`: `oneLine`, `multiLine`. |
| `getDesk` | Boolean | Always `true`: the server has `Area/getDesk`. A client that does not see it should fall back to `Area/getSummary` plus one `Email/query` per section. |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"experimental"`. |

```json
"urn:mailroom:desk": {
  "clientFamilies": ["web", "phone", "desktop"], "themes": ["system", "light", "dark"],
  "densities": ["compact", "normal", "relaxed"], "messageOpens": ["beside", "focused"],
  "textSizes": ["xs", "s", "m", "l", "xl"], "rowLayouts": ["oneLine", "multiLine"],
  "getDesk": true, "revision": 10, "stability": "experimental"
}
```

## Conventions for every method

- Every method takes the caller's `accountId` (or omits it); any other id fails with `accountNotFound`. Unless said otherwise, every method can also fail with `invalidArguments` (the arguments are not valid JSON for the method) and `serverFail`.
- **Who may call.** Unless a method says otherwise: a person in a browser may; a first-party app device may; an API key may **not** (it gets `forbidden`). The only methods an API key may call are `Area/get` (scope `mail:read`).
- `/get` methods return `accountId`, `state`, `list`, `notFound`. `/changes` methods take `sinceState` (required) and `maxChanges` (optional, positive) and return `accountId`, `oldState`, `newState`, `hasMoreChanges`, `created`, `updated`, `destroyed`; they fail with `cannotCalculateChanges` for a malformed or too-old `sinceState`, and with `invalidArguments` for a non-positive `maxChanges`.
- `/set` methods take `accountId`, `ifInState`, `create`, `update`, `destroy` and return `accountId`, `oldState`, `newState`, `created`, `updated` (values are always `null`), `destroyed`, `notCreated`, `notUpdated`, `notDestroyed`. A wrong `ifInState` fails the whole call with `stateMismatch`. A `#creationId` may name an object created earlier in the same call (Area/set only).

## Methods

### Area/get

Returns areas in Inbox order.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ids` | Id[] or null | no | The areas to return; `null` or absent means all. There is no `properties` argument. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `state` | String | The Area state. |
| `list` | Area[] | The areas found. |
| `notFound` | Id[] | Requested ids that are not areas. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; an API key with scope `mail:read` (a key restricted to certain accounts may call it); a first-party app device.

```json
["Area/get", { "accountId": "01J0EXAMPLEUSER000000000A", "ids": null }, "a1"]
```
```json
["Area/get", { "accountId": "01J0EXAMPLEUSER000000000A", "state": "s:30",
  "list": [ { "id": "01J0EXAMPLEAREA00000001", "name": "Family", "position": 0,
    "labelId": "01J0EXAMPLELABEL000000010", "tabs": [], "labelIds": [],
    "autoArchive": true, "autoArchiveDays": null, "hiddenFromRail": false,
    "presentation": "list", "notify": false, "members": [],
    "schedule": null, "nextDeliveryAt": null } ],
  "notFound": [] }, "a1"]
```

### Area/changes

The RFC 8620 section 5.2 changes method for areas. Arguments, response and errors: see Conventions.

**Who may call it:** a person in a browser; a first-party app device.

```json
["Area/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "sinceState": "s:29" }, "a2"]
```
```json
["Area/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:29", "newState": "s:30",
  "hasMoreChanges": false, "created": ["01J0EXAMPLEAREA00000001"], "updated": [], "destroyed": [] }, "a2"]
```

### Area/set

Creates, updates and destroys areas. Creating an area also creates its own label (unless an existing `labelId` is given), which is a second object change (`Label`). Per-object failures do not stop the others.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ifInState` | String | no | Fails the whole call with `stateMismatch` when it is not the current state. |
| `create` | Id[object] | no | Creation id to an area. `name` is required; `position` defaults to after the last area; `labelId` reuses an existing label as the area's own label (absent: a new one named like the area is made); `tabs` and `labelIds` give extra feeds; `autoArchive` defaults to `true`; `autoArchiveDays` positive or `null`; `hiddenFromRail` defaults to `false`; `presentation` is `"list"` (default) or `"bundle"`; `notify` defaults to `false`; `members` is an array of `{ kind, key }` and needs `presentation: "bundle"`; `schedule` defaults to `null` and needs a bundle too. |
| `update` | Id[PatchObject] | no | Area id to a patch of `name`, `position`, `tabs`, `labelIds`, `autoArchive`, `autoArchiveDays` (positive integer or `null`), `hiddenFromRail`, `presentation`, `notify`, `members`, `schedule`. `tabs` and `labelIds` replace the whole set of that kind; the other kind is kept when only one is sent. `members` replaces the whole member set too (the same rule, so a client holds the set from `Area/get`, and `ifInState` guards a lost update); sending the set it already has changes nothing. `schedule: null` turns the schedule off, and what waited comes in at once; so does making the bundle a list. `id` and `labelId` are immutable. |
| `destroy` | Id[] | no | Area ids to destroy. |

**Response:** the `/set` shape described in Conventions; `created` maps creation ids to Area objects.

**Errors.** Method errors: `accountNotFound`, `invalidArguments`, `stateMismatch`, `serverFail`. Set errors:

| Type | When |
|---|---|
| `invalidProperties` | A missing or empty `name`; a `name` over 64 characters or with disallowed characters, or already used (`properties: ["name"]`); a `labelId` that is not a valid id, names no label of the user (`properties: ["labelId"]`), or is already another area's own label; a `tabs` entry that is not a tab value (see Vocabularies); a `labelIds` entry that is invalid, unknown, or the area's own label; a tab or label already feeding another area (`properties` names `tabs` or `labelIds`); `autoArchiveDays` not a positive integer or `null`; a `presentation` that is neither `"list"` nor `"bundle"`, or a bundle that still holds members becoming a list (`properties: ["presentation"]`); a `members` value that is not an array of `{ kind, key }`, a `kind` other than `list` or `address`, a key that is empty, over 320 characters, contains whitespace, is not an address (kind `address`), more than 2000 members, members on an area whose `presentation` is not `"bundle"`, or a key already in another bundle (all `properties: ["members"]`); a `schedule` that names no usable time, or one on an area that is a list (`properties: ["schedule"]`); a value of the wrong type; an unknown property in a patch; `id` or `labelId` in a patch. |
| `invalidPatch` | A patch that is not a JSON object. |
| `notFound` | An update or destroy target that does not exist. |
| `forbidden` | The store refused for another reason; the description says why. The code does not enumerate these. |

**Who may call it:** a person in a browser; a first-party app device. An API key is refused (`forbidden`).

```json
["Area/set", { "accountId": "01J0EXAMPLEUSER000000000A",
  "create": { "k1": { "name": "Family", "tabs": ["social"] } },
  "update": { "01J0EXAMPLEAREA00000002": { "hiddenFromRail": true, "autoArchiveDays": null } } }, "a3"]
```
```json
["Area/set", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:30", "newState": "s:32",
  "created": { "k1": { "id": "01J0EXAMPLEAREA00000003", "name": "Family", "position": 2,
    "labelId": "01J0EXAMPLELABEL000000011", "tabs": ["social"], "labelIds": [],
    "autoArchive": true, "autoArchiveDays": null, "hiddenFromRail": false,
    "presentation": "list", "notify": false, "members": [],
    "schedule": null, "nextDeliveryAt": null } },
  "updated": { "01J0EXAMPLEAREA00000002": null }, "destroyed": [],
  "notCreated": {}, "notUpdated": {}, "notDestroyed": {} }, "a3"]
```

### Area/getSummary

The Important, drawer (Not important) and unscored counts of every area, plus a row for mail that is in no area ("Needs sorting"). Read-only.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `mailAccountId` | Id | no | Count only this connected mail account's messages. Not a valid id: `invalidArguments`. |
| `threshold` | Number | no | The line between Important and Not important, from 0 to 1. Absent: the user's `DeskPreferences.lineThreshold`. Out of range: `invalidArguments`. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `state` | String | The Area state the counts were taken at. |
| `threshold` | Number | The threshold used. |
| `list` | SummaryRow[] | One row per area in Inbox order, plus the Needs-sorting row (`areaId: null`). |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["Area/getSummary", { "accountId": "01J0EXAMPLEUSER000000000A" }, "a4"]
```
```json
["Area/getSummary", { "accountId": "01J0EXAMPLEUSER000000000A", "state": "s:30", "threshold": 0.7,
  "list": [ { "areaId": "01J0EXAMPLEAREA00000001", "surface": 3, "drawer": 12, "unscored": 0, "archivedByDrawer": 40, "held": 0 },
            { "areaId": null, "surface": 1, "drawer": 0, "unscored": 2, "archivedByDrawer": 0, "held": 0 } ] }, "a4"]
```

### Area/getDesk

The whole Inbox in one call: the summary counts plus the first page of message ids for each requested section, taken from one consistent view. The ids are then hydrated with `Email/get` (typically through a result reference to `/sections/*/ids`).

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `mailAccountId` | Id | no | Restrict to one connected mail account. |
| `threshold` | Number | no | The line between Important and Not important, 0 to 1; absent means the user's `lineThreshold`. |
| `sections` | Section[] | no | The sections to page, at most 100. Each is `{ "areaId": Id or null, "position": UnsignedInt, "limit": UnsignedInt }`. `areaId: null` means Needs sorting. `position` defaults to 0 (negative: `invalidArguments`); `limit` defaults to 50 and is capped at 500 (negative: `invalidArguments`). |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `state` | String | The Area state. |
| `queryState` | String | The Email state the section ids were taken at. |
| `threshold` | Number | The threshold used. |
| `mailAccountId` | Id | Echoed; present only when the request had one. |
| `list` | SummaryRow[] | As in `Area/getSummary`. |
| `sections` | SectionPage[] | One per requested section whose area exists, in request order. |
| `notFound` | Id[] | Requested `areaId`s that no longer exist (their sections are left out). |

A `SectionPage` is `{ "areaId": Id or null, "position": UnsignedInt, "total": UnsignedInt, "ids": Id[], "limit": UnsignedInt }`. `total` counts conversations (threads collapsed); `limit` is present only when the server clamped the request's limit.

**Errors:** `accountNotFound`; `invalidArguments` for a bad `mailAccountId`, `threshold`, `areaId`, `position` or `limit`, or more than 100 sections (`too many sections`); `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["Area/getDesk", { "accountId": "01J0EXAMPLEUSER000000000A",
  "sections": [ { "areaId": "01J0EXAMPLEAREA00000001", "limit": 20 }, { "areaId": null } ] }, "a5"]
```
```json
["Area/getDesk", { "accountId": "01J0EXAMPLEUSER000000000A", "state": "s:30", "queryState": "s:812", "threshold": 0.7,
  "list": [ { "areaId": "01J0EXAMPLEAREA00000001", "surface": 3, "drawer": 12, "unscored": 0, "archivedByDrawer": 40, "held": 0 } ],
  "sections": [ { "areaId": "01J0EXAMPLEAREA00000001", "position": 0, "total": 3, "ids": ["01J0EXAMPLEMSG000000000001"] },
                { "areaId": null, "position": 0, "total": 1, "ids": ["01J0EXAMPLEMSG000000000002"] } ],
  "notFound": [] }, "a5"]
```

### Area/ruleSuggestion

After the user files a message by hand, asks whether to offer "Always put mail from this sender in this area?". Read-only: it writes nothing.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `areaId` | Id | yes | The area the user filed into. Not a valid id: `invalidArguments`. |
| `address` | String | yes | The sender's address. Empty: `invalidArguments`. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `suggest` | Boolean | Whether to offer a rule. |
| `reason` | String | Why (see Vocabularies). |
| `address` | String | The address, trimmed and lower-cased. |
| `areaId` | Id | The area. |
| `filings` | Int | The user's recent own filings of this sender into the area (3 earns the offer; the window is 30 days). |
| `earlier` | Int | How many live messages from the sender are not in the area. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["Area/ruleSuggestion", { "accountId": "01J0EXAMPLEUSER000000000A", "areaId": "01J0EXAMPLEAREA00000001", "address": "shop@example.com" }, "a6"]
```
```json
["Area/ruleSuggestion", { "accountId": "01J0EXAMPLEUSER000000000A", "suggest": true, "reason": "elsewhere",
  "address": "shop@example.com", "areaId": "01J0EXAMPLEAREA00000001", "filings": 3, "earlier": 5 }, "a6"]
```

### Area/dismissRuleSuggestion

The "Not now" answer to `Area/ruleSuggestion`: the offer is not made again for this address and area for 30 days.

**Arguments:** `accountId`, `areaId` and `address`, as in `Area/ruleSuggestion`.

**Response:** `{ "accountId": Id }`.

**Errors:** `accountNotFound`; `invalidArguments` for a bad `areaId`, a missing `address`, or when the area does not exist or the address is not usable (`no such area, or the address is not usable`); `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["Area/dismissRuleSuggestion", { "accountId": "01J0EXAMPLEUSER000000000A", "areaId": "01J0EXAMPLEAREA00000001", "address": "shop@example.com" }, "a7"]
```
```json
["Area/dismissRuleSuggestion", { "accountId": "01J0EXAMPLEUSER000000000A" }, "a7"]
```

### Area/previewMemberMove

"If I add this sender or list to the bundle, how many messages already in the mailbox would move?" Read-only: it writes nothing, and the key does not have to be a member yet. The messages counted are the ones the clean-up assistant counts for that key (not in Trash or Junk, not drafts, not from you). An address leaves out mail whose list belongs to another bundle, because the list wins.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `areaId` | Id | yes | The bundle. An unknown area, or an area that is not a bundle: `invalidArguments`. |
| `member` | Object | yes | `{ "kind": "list" or "address", "key": String }`, as in `Area.members`. An invalid member: `invalidArguments`. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId`, `areaId` | Id | As asked. |
| `member` | Object | The member in stored form (an address lower-cased, a list key normalized). |
| `total` | Int | Every message the key matches. |
| `considered` | Int | How many the plan looked at: at most 1000, newest first. |
| `capped` | Boolean | `true` when `total` is larger than `considered`; the counts below are then a lower bound. |
| `move` | Int | Messages that would move into the bundle. |
| `alreadyThere` | Int | Messages already in the bundle. |
| `contestedByUser` | Int | Messages you filed in another area yourself. They stay there. |
| `contestedByRule` | Int | Messages a rule filed in another area. They stay there. |
| `contestedOther` | Int | Messages something else routes to another area (a label that feeds an area). They stay there. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["Area/previewMemberMove", { "accountId": "01J0EXAMPLEUSER000000000A", "areaId": "01J0EXAMPLEAREA00000001",
  "member": { "kind": "address", "key": "shop@example.com" } }, "a8"]
```
```json
["Area/previewMemberMove", { "accountId": "01J0EXAMPLEUSER000000000A", "areaId": "01J0EXAMPLEAREA00000001",
  "member": { "kind": "address", "key": "shop@example.com" }, "total": 40, "considered": 40, "capped": false,
  "move": 34, "alreadyThere": 0, "contestedByUser": 6, "contestedByRule": 0, "contestedOther": 0 }, "a8"]
```

### Area/moveMemberMail

Moves the member's existing mail into the bundle: the action behind "Move the 34 earlier messages too?". It runs the same plan as `Area/previewMemberMove` and takes the `move` count that report gave. If the plan no longer gives that count, nothing moves and the call fails with `stateMismatch`, so report again and ask again. Messages you or a rule filed in another area stay where they are. Each message that moves appends one Email change; a message already in the bundle appends none. No mail is moved on the mail server.

**Arguments:** as in `Area/previewMemberMove`, plus:

| Name | Type | Required | Description |
|---|---|---|---|
| `expectMove` | Int | yes | The `move` count the user was shown. Missing or negative: `invalidArguments`. |

The key must already be a member of the bundle; otherwise `invalidArguments`.

**Response:** the same properties as `Area/previewMemberMove` (the plan as it stood), plus `moved` (Int: messages that changed) and `alreadyDone` (Int: planned messages a no-op update found already in place). At most 1000 messages move per call; `capped` says more remain, and a second report and move continue.

**Errors:** `accountNotFound`, `invalidArguments`, `stateMismatch`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["Area/moveMemberMail", { "accountId": "01J0EXAMPLEUSER000000000A", "areaId": "01J0EXAMPLEAREA00000001",
  "member": { "kind": "address", "key": "shop@example.com" }, "expectMove": 34 }, "a9"]
```
```json
["Area/moveMemberMail", { "accountId": "01J0EXAMPLEUSER000000000A", "areaId": "01J0EXAMPLEAREA00000001",
  "member": { "kind": "address", "key": "shop@example.com" }, "total": 40, "considered": 40, "capped": false,
  "move": 34, "alreadyThere": 0, "contestedByUser": 6, "contestedByRule": 0, "contestedOther": 0,
  "moved": 34, "alreadyDone": 0 }, "a9"]
```

### Area/deliverNow

Brings the mail that waits in a scheduled bundle into the Inbox before its time. The schedule stays as it is. Nobody is notified.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `areaId` | Id | yes | The bundle. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `areaId` | Id | The bundle. |
| `delivered` | UnsignedInt | How many messages came in. |

**Errors:** `accountNotFound`; `invalidArguments` when `areaId` is not a valid id (`areaId is not a valid id`), names no area (`no such area`), or the area has no schedule (`this area has no schedule`); `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["Area/deliverNow", { "accountId": "01J0EXAMPLEUSER000000000A", "areaId": "01J0EXAMPLEAREA00000001" }, "a9"]
```
```json
["Area/deliverNow", { "accountId": "01J0EXAMPLEUSER000000000A", "areaId": "01J0EXAMPLEAREA00000001", "delivered": 12 }, "a9"]
```

### LearnedPlacement/getStatus

How learned placement (the server filing a sender's mail where the user keeps filing it) has been doing over the recent window, and the senders the user still files by hand. Read-only.

**Arguments:** `accountId` only.

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `enabled` | Boolean | Whether learned placement is on (`DeskPreferences.learnedPlacementEnabled`). When `false`, every other property is zero or empty. |
| `placed` | Int | Arrival placements decided in the window. |
| `corrected` | Int | Of those, the ones the user moved elsewhere. |
| `kept` | Int | The ones left alone long enough to count as kept. |
| `open` | Int | The ones still undecided. |
| `senders` | LearningSender[] | Senders the user keeps filing by hand: `{ address, areaId, reason, filings }`. `reason` is why learned placement is not doing it (see Vocabularies). |
| `moreSenders` | Int | Further senders beyond the list. |
| `sendersTruncated` | Boolean | When `true`, `moreSenders` is a lower bound. |

The length of the window is not stated in this response.

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["LearnedPlacement/getStatus", { "accountId": "01J0EXAMPLEUSER000000000A" }, "l1"]
```
```json
["LearnedPlacement/getStatus", { "accountId": "01J0EXAMPLEUSER000000000A", "enabled": true, "placed": 20, "corrected": 1,
  "kept": 15, "open": 4, "senders": [ { "address": "shop@example.com", "areaId": "01J0EXAMPLEAREA00000001", "reason": "thin", "filings": 2 } ],
  "moreSenders": 0, "sendersTruncated": false }, "l1"]
```

### AttachmentSearch/getStatus

The progress line of "Search inside attachments": how many Office and OpenDocument attachments have been read for search. Read-only.

**Arguments:** `accountId` only.

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `enabled` | Boolean | Whether the feature is on (`DeskPreferences.attachmentSearchEnabled`). |
| `total` | Int | Candidate attachments (by declared type or name). |
| `searched` | Int | Candidates visited so far (extracted, refused or failed). |
| `extracted` | Int | Candidates whose text was extracted. |
| `refused` | Int | Candidates refused. |
| `failed` | Int | Candidates that failed. |
| `pending` | Int | Candidates still to visit. |
| `refusedByReason` | Id[Int] | Refused count per reason code. The set of codes is not enumerated by the code reviewed here. |
| `estimatedMinutes` | Int | Time left at the current rate; `0` when nothing is pending. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail` (`cannot read attachment search progress`).

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["AttachmentSearch/getStatus", { "accountId": "01J0EXAMPLEUSER000000000A" }, "x1"]
```
```json
["AttachmentSearch/getStatus", { "accountId": "01J0EXAMPLEUSER000000000A", "enabled": true, "total": 120, "searched": 100,
  "extracted": 90, "refused": 6, "failed": 4, "pending": 20, "refusedByReason": { "tooLarge": 6 }, "estimatedMinutes": 2 }, "x1"]
```

### LearnedSender/get

What learned sorting knows about each sender address: whether it would file the sender's next message, and why not. Read-only.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `senders` | String[] | yes | 1 to 50 addresses (otherwise `invalidArguments`). Trimmed, lower-cased and de-duplicated. An address that cannot be keyed returns an empty entry rather than failing. |
| `messageId` | Id | no | A message from the sender. When given and readable, the answer also takes that message's authentication into account (`trustWouldHelp`, and `unauthenticated`/`failed` reasons), and is about that message's kind of mail (`kind`). An unreadable or unknown message is ignored silently. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `list` | LearnedSender[] | One entry per distinct address, in request order. |
| `notFound` | Id[] | Always empty. |

An entry's `kind` is `bulk` (newsletters and advertising), `code` (sign-in codes and links), `event` (receipts and other notices) or `person`, and null when it is about all of the sender's mail. The reason `other_kind` means that the user filed mail from the sender, but none of this kind. Since revision 9.

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["LearnedSender/get", { "accountId": "01J0EXAMPLEUSER000000000A", "senders": ["Shop@Example.com"] }, "l2"]
```
```json
["LearnedSender/get", { "accountId": "01J0EXAMPLEUSER000000000A", "list": [ { "sender": "shop@example.com",
  "address": { "areaId": "01J0EXAMPLEAREA00000001", "filings": 4, "verdict": "confident", "acting": true, "reason": null, "forgottenAt": null },
  "domain": { "areaId": null, "filings": 0, "verdict": "none", "acting": false, "reason": "address_decides", "domain": "example.com", "forgottenAt": null },
  "decidedBy": "address", "kind": null, "trusted": false, "trustUseful": true, "trustWouldHelp": false, "forgottenAt": null } ],
  "notFound": [] }, "l2"]
```

### LearnedSender/forget

Makes learned sorting forget what it learned about a sender, for the address alone or for its whole domain. It writes an audit record.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `sender` | String | yes | The sender address. Not usable as an address: `invalidArguments`. |
| `scope` | String | yes | `"address"` or `"domain"`; anything else: `invalidArguments`. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `forgotten` | LearnedSender | The sender's entry after forgetting. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["LearnedSender/forget", { "accountId": "01J0EXAMPLEUSER000000000A", "sender": "shop@example.com", "scope": "address" }, "l3"]
```
```json
["LearnedSender/forget", { "accountId": "01J0EXAMPLEUSER000000000A", "forgotten": { "sender": "shop@example.com",
  "address": { "areaId": null, "filings": 0, "verdict": "none", "acting": false, "reason": "none", "forgottenAt": "2030-01-05T10:00:00Z" },
  "domain": { "areaId": null, "filings": 0, "verdict": "none", "acting": false, "reason": "none", "domain": "example.com", "forgottenAt": null },
  "decidedBy": "none", "trusted": false, "trustUseful": true, "trustWouldHelp": false, "forgottenAt": "2030-01-05T10:00:00Z" } }, "l3"]
```

### LearnedSender/trust

Marks a sender address as trusted, or removes the mark. Trust lets learned sorting act on that address when authentication results are missing. A repeat that changes nothing is not audited.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `sender` | String | yes | The sender address; it must be plain ASCII. Otherwise `invalidArguments`. |
| `trusted` | Boolean | yes | `true` to trust, `false` to stop trusting. Absent: `invalidArguments`. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `updated` | LearnedSender | The sender's entry after the change. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["LearnedSender/trust", { "accountId": "01J0EXAMPLEUSER000000000A", "sender": "shop@example.com", "trusted": true }, "l4"]
```
```json
["LearnedSender/trust", { "accountId": "01J0EXAMPLEUSER000000000A", "updated": { "sender": "shop@example.com",
  "address": { "areaId": null, "filings": 0, "verdict": "none", "acting": false, "reason": "none", "forgottenAt": null },
  "domain": { "areaId": null, "filings": 0, "verdict": "none", "acting": false, "reason": "none", "domain": "example.com", "forgottenAt": null },
  "decidedBy": "none", "trusted": true, "trustUseful": true, "trustWouldHelp": false, "forgottenAt": null } }, "l4"]
```

### LearnedSorting/status

The measured quality of learned sorting: how many placements, how many the user corrected, and the precision with a lower bound. Read-only.

**Arguments:** `accountId` only.

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `enabled` | Boolean | Whether learned placement is on. |
| `windowDays` | Int | The length of the window the counts cover. |
| `placed` | Int | Arrival placements decided in the window. |
| `corrected` | Int | Of those, the ones the user corrected. |
| `precision` | Number or null | kept / (kept + corrected) over resolved placements, rounded to three places; `null` when none are resolved. |
| `lowerBound` | Number or null | The 95% lower confidence bound of `precision`; `null` when none are resolved. |
| `sendersLearned` | object | `{ "address": Int, "domain": Int }`: keys whose verdict is confident. |
| `heldBack` | Id[Int] | Arrivals the server did not place, counted by reason, every known reason present (zeros included). |
| `heldBackSince` | String or null | The first UTC day (`YYYY-MM-DD`) the held-back tally covers; counts before it were never recorded, so for a longer window `heldBack` is a lower bound. `null` when nothing was ever recorded. |
| `areas` | object[] | Per area: `{ areaId, placed, corrected, gate }`. `gate` is `acting`, `stopped` or `not_judged`. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["LearnedSorting/status", { "accountId": "01J0EXAMPLEUSER000000000A" }, "l5"]
```
```json
["LearnedSorting/status", { "accountId": "01J0EXAMPLEUSER000000000A", "enabled": true, "windowDays": 30, "placed": 20, "corrected": 1,
  "precision": 0.938, "lowerBound": 0.717, "sendersLearned": { "address": 4, "domain": 1 },
  "heldBack": { "mixed": 3, "thin": 5 }, "heldBackSince": "2030-01-01",
  "areas": [ { "areaId": "01J0EXAMPLEAREA00000001", "placed": 20, "corrected": 1, "gate": "acting" } ] }, "l5"]
```

### DeskPreferences/get

The Inbox's per-user settings: one record whose id is the account id.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ids` | Id[] or null | no | `null` or absent returns the record; otherwise only the account id is found, anything else is in `notFound`. There is no `properties` argument. |

**Response:** `accountId`, `state`, `list` (DeskPreferences, zero or one), `notFound`.

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["DeskPreferences/get", { "accountId": "01J0EXAMPLEUSER000000000A", "ids": null }, "d1"]
```
```json
["DeskPreferences/get", { "accountId": "01J0EXAMPLEUSER000000000A", "state": "s:8", "list": [ { "id": "01J0EXAMPLEUSER000000000A",
  "lineThreshold": 0.7, "drawerDefaultDays": 14, "trayNagDays": 7, "drawerSweepEnabled": false, "setupCompletedAt": null,
  "learnedPlacementEnabled": true, "attachmentSearchEnabled": true, "archiveMarksRead": true, "readReceiptPolicy": "never", "language": null,
  "shortcuts": { "singleKey": true, "keys": {} },
  "quietHours": { "enabled": false, "start": 1320, "end": 420, "days": [0,1,2,3,4,5,6], "timeZone": "Europe/London", "allowVip": true },
  "followUp": { "outbound": true, "inbound": false, "inboundDays": 3 } } ], "notFound": [] }, "d1"]
```

### DeskPreferences/changes

The RFC 8620 section 5.2 changes method for the preferences record. See Conventions.

**Who may call it:** a person in a browser; a first-party app device.

```json
["DeskPreferences/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "sinceState": "s:7" }, "d2"]
```
```json
["DeskPreferences/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:7", "newState": "s:8",
  "hasMoreChanges": false, "created": [], "updated": ["01J0EXAMPLEUSER000000000A"], "destroyed": [] }, "d2"]
```

### DeskPreferences/set

Updates the preferences record. It cannot be created or destroyed: those fail with `forbidden` per object. The only update id is the account id.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ifInState` | String | no | Fails with `stateMismatch` when not current. |
| `create` | Id[object] | no | Always rejected. |
| `update` | Id[PatchObject] | no | The account id to a patch of any of: `lineThreshold` (0 to 1), `drawerDefaultDays` (positive integer), `trayNagDays` (positive integer), `drawerSweepEnabled`, `learnedPlacementEnabled`, `attachmentSearchEnabled`, `archiveMarksRead` (Booleans), `readReceiptPolicy` (`"never"` or `"ask"`), `language` (a BCP 47 tag, `"pseudo"` or `null`), `setupCompletedAt` (UTCDate or `null`), `shortcuts`, `quietHours` and `followUp` (whole objects, every member required; see Objects). Patches are flat top-level properties. |
| `destroy` | Id[] | no | Always rejected. |

**Response:** the `/set` shape in Conventions.

**Errors.** Method errors: `accountNotFound`, `invalidArguments`, `stateMismatch`, `serverFail`. Set errors:

| Type | When |
|---|---|
| `invalidProperties` | A value of the wrong type or out of range (named in `properties`); an incomplete `quietHours` or `followUp`; `start` equal to `end`; a time zone that is not an IANA name; `inboundDays` outside 1 to 14; `id` or an unknown property in the patch; a value the database refuses. |
| `invalidPatch` | The patch is not a JSON object. |
| `notFound` | The update id is not the account id. |
| `forbidden` | Any create or destroy; or another store refusal. |

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["DeskPreferences/set", { "accountId": "01J0EXAMPLEUSER000000000A",
  "update": { "01J0EXAMPLEUSER000000000A": { "lineThreshold": 0.8, "followUp": { "outbound": true, "inbound": true, "inboundDays": 5 } } } }, "d3"]
```
```json
["DeskPreferences/set", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:8", "newState": "s:9",
  "created": {}, "updated": { "01J0EXAMPLEUSER000000000A": null }, "destroyed": [],
  "notCreated": {}, "notUpdated": {}, "notDestroyed": {} }, "d3"]
```

### FollowUp/get

The follow-up nudges that are due: mail the user sent that nobody answered (`outbound`), and, when switched on, mail the user has not replied to (`inbound`). Computed on each call. Read-only. When both kinds are off in `DeskPreferences.followUp`, the list is empty.

**Arguments:** `accountId` only.

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `list` | Nudge[] | Due nudges (see Objects). |
| `settings` | FollowUpSettings | The user's current nudge settings. |
| `truncated` | String[] | Names of the bounds that were hit while looking (`candidates`, `related`, `history`); empty when the answer is complete. |
| `unreadable` | Int | How many messages could not be read to check them. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail` (also when the server has no message source configured).

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["FollowUp/get", { "accountId": "01J0EXAMPLEUSER000000000A" }, "f1"]
```
```json
["FollowUp/get", { "accountId": "01J0EXAMPLEUSER000000000A", "list": [ { "emailId": "01J0EXAMPLEMSG000000000009",
  "threadId": "01J0EXAMPLETHREAD0000001", "kind": "outbound", "since": "2030-01-01T09:00:00Z", "dueAt": "2030-01-04T09:00:00Z",
  "subject": "Quote request", "who": { "name": "", "email": "sales@example.com" } } ],
  "settings": { "outbound": true, "inbound": false, "inboundDays": 3 }, "truncated": [], "unreadable": 0 }, "f1"]
```

### FollowUp/set

Dismisses nudges. Failures are per message; the method itself succeeds.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `dismiss` | Id[String] | no | Email id to the nudge kind to dismiss (`outbound` or `inbound`). At most 100 (otherwise `invalidArguments`). |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `dismissed` | Id[] | Email ids dismissed. |
| `notDismissed` | Id[SetError] or null | `null` when nothing failed. `notFound` for an id that is not a valid id or names no message; `invalidProperties` for a `kind` that is not `outbound` or `inbound`. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["FollowUp/set", { "accountId": "01J0EXAMPLEUSER000000000A", "dismiss": { "01J0EXAMPLEMSG000000000009": "outbound" } }, "f2"]
```
```json
["FollowUp/set", { "accountId": "01J0EXAMPLEUSER000000000A", "dismissed": ["01J0EXAMPLEMSG000000000009"], "notDismissed": null }, "f2"]
```

### ClientPreferences/get

Display preferences, one record per client family (`web`, `phone`, `desktop`), so each kind of client keeps its own. All three records always exist.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ids` | Id[] or null | no | `null` or absent returns all three. There is no `properties` argument. |

**Response:** `accountId`, `state`, `list` (ClientPreferences), `notFound`.

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["ClientPreferences/get", { "accountId": "01J0EXAMPLEUSER000000000A", "ids": null }, "p1"]
```
```json
["ClientPreferences/get", { "accountId": "01J0EXAMPLEUSER000000000A", "state": "s:3", "list": [ { "id": "01J0EXAMPLECPREF0000001",
  "family": "web", "theme": "system", "density": "normal", "messageOpens": "beside", "paneSplitPct": 50,
  "textSize": "m", "rowLayout": "oneLine", "rowPhotos": false } ], "notFound": [] }, "p1"]
```

### ClientPreferences/changes

The RFC 8620 section 5.2 changes method. See Conventions.

**Who may call it:** a person in a browser; a first-party app device.

```json
["ClientPreferences/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "sinceState": "s:2" }, "p2"]
```
```json
["ClientPreferences/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:2", "newState": "s:3",
  "hasMoreChanges": false, "created": [], "updated": ["01J0EXAMPLECPREF0000001"], "destroyed": [] }, "p2"]
```

### ClientPreferences/set

Updates a family's record. The records are a fixed set: create and destroy fail with `forbidden` per object.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ifInState` | String | no | Fails with `stateMismatch` when not current. |
| `create` | Id[object] | no | Always rejected. |
| `update` | Id[PatchObject] | no | Record id to a patch of `theme`, `density`, `messageOpens`, `textSize`, `rowLayout` (each from its vocabulary) `paneSplitPct` (integer, 20 to 80) and `rowPhotos` (Boolean). `id` and `family` are immutable. |
| `destroy` | Id[] | no | Always rejected. |

**Response:** the `/set` shape in Conventions.

**Errors.** Method errors: `accountNotFound`, `invalidArguments`, `stateMismatch`, `serverFail`. Set errors: `invalidProperties` (a value outside its vocabulary or range, `id`/`family` or an unknown property in the patch, or a value the database refuses), `invalidPatch` (not a JSON object), `notFound` (no such record), `forbidden` (any create or destroy, or another store refusal).

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["ClientPreferences/set", { "accountId": "01J0EXAMPLEUSER000000000A",
  "update": { "01J0EXAMPLECPREF0000001": { "theme": "dark", "paneSplitPct": 40 } } }, "p3"]
```
```json
["ClientPreferences/set", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:3", "newState": "s:4",
  "created": {}, "updated": { "01J0EXAMPLECPREF0000001": null }, "destroyed": [],
  "notCreated": {}, "notUpdated": {}, "notDestroyed": {} }, "p3"]
```

### Setup/census

Day-one setup, step one: describes each of the user's folders (how much mail, how old, who from) so the user can decide what to do with each. Read-only; nothing is changed.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `mailAccountId` | Id | no | Only this connected mail account's folders. Not a valid id: `invalidArguments`. |
| `windowDays` | Int | no | Mail newer than this many days is never touched by setup. Default 30; must be positive. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `windowDays` | Int | The window used. |
| `folders` | FolderCensus[] | One per folder (see Objects). Special-use folders (trash, junk, drafts, sent and so on) are not listed. |

**Errors:** `accountNotFound`, `invalidArguments` (bad `mailAccountId`, non-positive `windowDays`, an invalid plan), `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["Setup/census", { "accountId": "01J0EXAMPLEUSER000000000A", "windowDays": 30 }, "u1"]
```
```json
["Setup/census", { "accountId": "01J0EXAMPLEUSER000000000A", "windowDays": 30, "folders": [ {
  "mailboxId": "01J0EXAMPLEMBOX000000001", "accountId": "01J0EXAMPLEMAILACCT000001", "name": "Receipts", "role": "",
  "feedsDesk": false, "live": 240, "inWindow": 10, "older": 230, "unclassified": 0, "distinctSenders": 12,
  "distinctDomains": 9, "sendersFor90": 6, "bulkShare": 0.8, "shape": "bulk",
  "existingLabelId": null, "existingAreaId": null } ] }, "u1"]
```

### Setup/preview

Day-one setup, step two: counts what a plan would do, without doing it. Read-only. A client cannot reach `Setup/apply` without being able to see this first.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `plan` | SetupPlan | no | `{ "windowDays": Int, "folders": SetupFolderChoice[] }`. `windowDays` absent or 0 means 30; negative: `invalidArguments`. Each folder choice is `{ "mailboxId": Id, "action": String, "labelName": String, "areaId": Id or null, "areaName": String }`. `action` is `labelArchive`, `bringToDesk` or `leave`. Names are trimmed, and checked like area and label names. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `counts` | SetupCounts | What the plan would do (see Objects). |

**Errors:** `accountNotFound`; `invalidArguments` for an invalid plan (a bad id, an `action` outside the three, a bad name, or a plan the store refuses); `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["Setup/preview", { "accountId": "01J0EXAMPLEUSER000000000A", "plan": { "windowDays": 30,
  "folders": [ { "mailboxId": "01J0EXAMPLEMBOX000000001", "action": "labelArchive" } ] } }, "u2"]
```
```json
["Setup/preview", { "accountId": "01J0EXAMPLEUSER000000000A", "counts": { "labels": 230, "archived": 230, "moves": 0,
  "leave": 10, "unclassified": 0, "estimatedSeconds": 12,
  "perFolder": [ { "mailboxId": "01J0EXAMPLEMBOX000000001", "name": "Receipts", "action": "labelArchive",
    "older": 230, "labels": 230, "archived": 230, "moves": 0 } ] } }, "u2"]
```

### Setup/apply

Day-one setup, step three: queues the plan as a run, which then executes in the background. It recomputes the preview and stores the run with those counts. Watch the run with `Setup/get` or `Setup/changes`.

**Arguments:** `accountId` and `plan`, exactly as `Setup/preview`.

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `runId` | Id | The new SetupRun's id. |
| `counts` | SetupCounts | The preview counts the run was queued with. |

**Errors:** `accountNotFound`; `invalidArguments` (invalid plan); `setupRunBusy` (the store reports another run in progress; the code does not describe it further); `serverFail`; `browserRequired` (the caller is a first-party app device).

**Who may call it:** a person in a browser only. An API key is refused. A first-party app device gets `browserRequired`: day-one setup reorganises the whole mailbox.

```json
["Setup/apply", { "accountId": "01J0EXAMPLEUSER000000000A", "plan": { "windowDays": 30,
  "folders": [ { "mailboxId": "01J0EXAMPLEMBOX000000001", "action": "labelArchive", "labelName": "Receipts" } ] } }, "u3"]
```
```json
["Setup/apply", { "accountId": "01J0EXAMPLEUSER000000000A", "runId": "01J0EXAMPLERUN0000000001",
  "counts": { "labels": 230, "archived": 230, "moves": 0, "leave": 10, "unclassified": 0, "estimatedSeconds": 12, "perFolder": [] } }, "u3"]
```

### Setup/get

Returns setup runs.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ids` | Id[] or null | no | The runs to return; `null` or absent means all. There is no `properties` argument. |

**Response:** `accountId`, `state`, `list` (SetupRun), `notFound`.

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused.

```json
["Setup/get", { "accountId": "01J0EXAMPLEUSER000000000A", "ids": ["01J0EXAMPLERUN0000000001"] }, "u4"]
```
```json
["Setup/get", { "accountId": "01J0EXAMPLEUSER000000000A", "state": "s:15", "list": [ { "id": "01J0EXAMPLERUN0000000001",
  "kind": "import", "status": "done", "windowDays": 30,
  "plan": { "windowDays": 30, "folders": [ { "mailboxId": "01J0EXAMPLEMBOX000000001", "action": "labelArchive", "labelName": "Receipts", "areaId": null, "areaName": "" } ] },
  "plannedLabels": 230, "labelsWritten": 230, "plannedArchived": 230, "archived": 230, "plannedMoves": 0, "moved": 0,
  "leftForLater": 10, "unclassified": 0, "error": null, "createdAt": "2030-01-05T10:00:00Z",
  "startedAt": "2030-01-05T10:00:05Z", "finishedAt": "2030-01-05T10:00:20Z", "undoneAt": null } ], "notFound": [] }, "u4"]
```

### Setup/changes

The RFC 8620 section 5.2 changes method for setup runs. See Conventions.

**Who may call it:** a person in a browser; a first-party app device.

```json
["Setup/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "sinceState": "s:14" }, "u5"]
```
```json
["Setup/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:14", "newState": "s:15",
  "hasMoreChanges": false, "created": [], "updated": ["01J0EXAMPLERUN0000000001"], "destroyed": [] }, "u5"]
```

### Setup/undo

Starts undoing a finished setup run. The run's `status` becomes `undoing`, then `undone`; watch it with `Setup/get`.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `runId` | Id | yes | The run to undo. Not a valid id: `invalidArguments`. |

**Response:** `{ "accountId": Id, "runId": Id }`.

**Errors:** `accountNotFound`; `invalidArguments` (bad `runId`, or the run does not exist); `setupRunBusy` (the run cannot be undone in its current state); `serverFail`; `browserRequired` (the caller is a first-party app device). The code reaches `setupRunBusy` through the store; which states raise it is not described here.

**Who may call it:** a person in a browser only. An API key is refused. A first-party app device gets `browserRequired`.

```json
["Setup/undo", { "accountId": "01J0EXAMPLEUSER000000000A", "runId": "01J0EXAMPLERUN0000000001" }, "u6"]
```
```json
["Setup/undo", { "accountId": "01J0EXAMPLEUSER000000000A", "runId": "01J0EXAMPLERUN0000000001" }, "u6"]
```

## Objects

### Area

| Property | Type | Server-set | Description |
|---|---|---|---|
| `id` | Id | yes | The area id. |
| `name` | String | no | Display name, unique, at most 64 characters. |
| `position` | Int | no | Order in the Inbox (ascending). |
| `labelId` | Id | yes | The area's own label, which is its identity: mail carrying it is in the area. Immutable. |
| `tabs` | String[] | no | categories that also feed the area (see Vocabularies). Always present. |
| `labelIds` | Id[] | no | Further labels that feed the area, not counting `labelId`. Always present. |
| `autoArchive` | Boolean | no | Whether this area's drawer is swept at all. |
| `autoArchiveDays` | Int or null | no | The drawer's dwell period in days; `null` means the user's `drawerDefaultDays`. It is a period, never an off switch. |
| `hiddenFromRail` | Boolean | no | Whether the area is left out of the navigation rail. |
| `presentation` | String | no | How the area is shown: `"list"` (the default) or `"bundle"` (one row per member). Placement, counts and the resolved area are the same either way. A client that does not know a value shows the area as an ordinary one. |
| `notify` | Boolean | no | A bundle's own notification setting, `false` by default. Stored and returned for every area; only a bundle uses it. |
| `members` | AreaMember[] | no | The senders and lists a bundle holds, ordered by `kind` then `key`. Always present, empty unless `presentation` is `"bundle"`. |
| `schedule` | AreaSchedule or null | no | When a bundle's mail comes into the Inbox. `null` (the default): as it arrives. |
| `nextDeliveryAt` | UTCDate or null | server-set | The next time the schedule names. `null` without one. |

A tab or label feeds at most one area. A key (an `AreaMember`) is in at most one bundle.

### AreaSchedule

A local time on some days of the week. Mail that a bundle with a schedule takes in on arrival waits until then: it is not in the Inbox (`Email/query` with `onDesk: true`), not in its counts, and nobody is notified. Search, folders and every other query have it at once. Mail from a VIP never waits, nor does mail that somebody files in the bundle. When the time comes the Area changes, and no Email does.

| Property | Type | Description |
|---|---|---|
| `at` | UnsignedInt | Minutes after local midnight, 0 to 1439. |
| `days` | UnsignedInt[] | 0 (Sunday) to 6 (Saturday), at least one. |
| `timeZone` | String | An IANA time zone name such as `Europe/London`. The time follows the clock there, also across a daylight-saving change. |

### AreaMember

| Property | Type | Description |
|---|---|---|
| `kind` | String | `list` (a mailing list) or `address` (a From address). |
| `key` | String | For `list`, the list key: the id inside the last `<...>` of the List-Id header (or the whole value), lower-cased, `@` as `.`, with outer dots, angle brackets and `*` trimmed. For `address`, the lower-cased address. The server normalizes what it is sent and returns the normalized form, so `"<News.Example.com>"` is stored as `"news.example.com"`. This is the key the clean-up assistant ranks senders by. |

Adding or removing members changes the Area, so it appears in `Area/changes` as one `updated` entry however many members changed, and a patch that changes nothing appears as none.

### SummaryRow

| Property | Type | Description |
|---|---|---|
| `areaId` | Id or null | The area; `null` is the Needs-sorting row (mail in no area). |
| `surface` | Int | Messages above the line. |
| `drawer` | Int | Messages below the line. |
| `unscored` | Int | Messages with no score yet. |
| `archivedByDrawer` | Int | All-time count the drawer auto-archive archived from this area; always `0` for the Needs-sorting row. |
| `held` | Int | Messages that wait for a scheduled bundle's time. They are in none of the counts above. |

### LearnedSender

| Property | Type | Description |
|---|---|---|
| `sender` | String | The address, trimmed and lower-cased. |
| `address` | LearnedSenderSide | Evidence keyed on the exact address. |
| `domain` | LearnedSenderSide | Evidence keyed on the domain; also has `domain` (String), the domain name. |
| `decidedBy` | String | `address`, `domain` or `none`. |
| `trusted` | Boolean | Whether the user marked the address trusted. |
| `trustUseful` | Boolean | `false` when the address is at one of the user's own identity domains (trust cannot help there). |
| `trustWouldHelp` | Boolean | `true` only when a `messageId` was given and trusting is the only thing stopping learned sorting from acting. |
| `forgottenAt` | UTCDate or null | The newer of the address's and domain's Forget marks. |

`LearnedSenderSide`: `areaId` (Id or null), `filings` (Int, the user's filings counted as evidence after Forget), `verdict` (see Vocabularies), `acting` (Boolean: learned sorting would place this sender's next authenticated message from this key), `reason` (String or null: why not acting; `null` when acting), `forgottenAt` (UTCDate or null).

### DeskPreferences

| Property | Type | Server-set | Description |
|---|---|---|---|
| `id` | Id | yes | The account id (one record). |
| `lineThreshold` | Number | no | The line between Important and Not important, 0 to 1. |
| `drawerDefaultDays` | Int | no | The default drawer dwell period in days; positive. |
| `trayNagDays` | Int | no | The "Remind me after" period for starred messages, in days; positive. |
| `drawerSweepEnabled` | Boolean | no | The master switch of the drawer auto-archive: nothing is archived while it is `false`. |
| `setupCompletedAt` | UTCDate or null | no | When day-one setup finished; `null` means never (a client may open its setup wizard). |
| `learnedPlacementEnabled` | Boolean | no | Learned placement on or off. |
| `attachmentSearchEnabled` | Boolean | no | "Search inside attachments" on or off. |
| `archiveMarksRead` | Boolean | no | "Mark as read when archiving", default `true`. It is read by the Mailroom clients' Archive verb, which then also sets `$seen` in the same change. The server does not apply it: `Email/set` moving a message into Archive does exactly what it says and nothing more. |
| `readReceiptPolicy` | String | no | What the Mailroom clients do when an incoming message asks for a read receipt: `"never"` (default), which shows nothing and sends nothing, or `"ask"`, which shows a prompt with Send and Don't send. There is no always. The server only stores it: `MDN/send` is manual either way. Any other value is `invalidProperties`. |
| `language` | String\|null | no | The language the user chose, or `null` (the default) to follow the browser. It is a well-formed BCP 47 language tag, which the server stores in canonical form (`"pt-br"` is saved as `"pt-BR"`), or `"pseudo"`, a development language that is accented and lengthened so untranslated text shows. Any other value is `invalidProperties`. The web app reads it as the user's setting when it picks its language. The server reads it for the words it says itself: the sign-in, error and app-approval pages, and the emails Mailroom sends, falling back to the browser's `Accept-Language` and then to English, one phrase at a time. A language the server has no words for behaves as English. Changing it is one `DeskPreferences` change. |
| `shortcuts` | Object | no | The user's keyboard shortcuts: `singleKey` (Boolean, default `true`) and `keys` (String[String\|null], default empty). `keys` maps a command, two names joined by a dot such as `"mail.archive"`, to one printable character that is not a digit or a space, or to `null` for no key; at most 100 commands. A command that is absent has its default key. When `singleKey` is `false`, clients act on no single-character shortcut. The server stores the object and does not know the commands or whether two of them clash: a client refuses a clash before it writes, ignores a saved key it can't use, and keeps commands it does not know when it writes the object back. |
| `quietHours` | QuietHours | no | See below. |
| `followUp` | FollowUpSettings | no | See below. |

`QuietHours`: `enabled` (Boolean), `start` and `end` (Int, minutes after local midnight, 0 to 1439, different), `days` (Int[], 0 Sunday to 6 Saturday: the weekdays a quiet period starts on), `timeZone` (IANA name), `allowVip` (Boolean). A write must send all six.

`FollowUpSettings`: `outbound` (Boolean, nudge for mail nobody answered), `inbound` (Boolean, nudge for mail the user has not replied to), `inboundDays` (Int, 1 to 14). A write must send all three.

### Nudge

An entry of `FollowUp/get`'s `list`.

| Property | Type | Description |
|---|---|---|
| `emailId` | Id | The message the nudge is about. |
| `threadId` | Id or null | Its thread. |
| `kind` | String | `outbound` or `inbound`. |
| `since` | UTCDate | When the wait began. |
| `dueAt` | UTCDate | When the nudge became due. |
| `subject` | String | The message subject. |
| `who` | object | `{ "name": String, "email": String }`. For `inbound` the sender; for `outbound` an empty name and the first recipient who is not the user. |

### ClientPreferences

| Property | Type | Server-set | Description |
|---|---|---|---|
| `id` | Id | yes | The record id. |
| `family` | String | yes | `web`, `phone` or `desktop`. Immutable. |
| `theme` | String | no | See Vocabularies. |
| `density` | String | no | See Vocabularies. |
| `messageOpens` | String | no | Whether opening a message shows it beside the list or focused. |
| `paneSplitPct` | Int | no | List/reading pane split, 20 to 80. |
| `textSize` | String | no | See Vocabularies. |
| `rowLayout` | String | no | See Vocabularies. |
| `rowPhotos` | Boolean | no | Whether the message list shows the photos of contacts. `false` until it is turned on. Since revision 8. |

### FolderCensus

| Property | Type | Description |
|---|---|---|
| `mailboxId` | Id | The folder. |
| `accountId` | Id | The connected mail account that owns it. (Not the JMAP account id.) |
| `name` | String | Its display name, which day-one proposes as the label name. |
| `role` | String | `""` for a plain folder, `inbox` for the inbox. |
| `feedsDesk` | Boolean | Whether the folder already feeds the Inbox. |
| `live` | Int | Live messages in it (not junk, trashed, vanished or drafts). |
| `inWindow` | Int | Of `live`, those inside the window (never touched by setup). |
| `older` | Int | `live - inWindow`: what setup would act on. |
| `unclassified` | Int | Messages with no From address. |
| `distinctSenders`, `distinctDomains` | Int | Counts of distinct senders and domains. |
| `sendersFor90` | Int | The fewest senders covering at least 90% of `live`. |
| `bulkShare` | Number | Share of `live` carrying a List-Unsubscribe header, 0 to 1. |
| `shape` | String | A word for the folder's makeup (see Vocabularies). |
| `existingLabelId` | Id or null | A label already named like the folder, reused by setup. |
| `existingAreaId` | Id or null | The area already fed by the folder, if any. |

### SetupCounts

| Property | Type | Description |
|---|---|---|
| `labels` | Int | Messages that would be labeled. |
| `archived` | Int | Messages that would be archived. |
| `moves` | Int | Messages that would be moved to the inbox in your other mail apps (the provider's INBOX). |
| `leave` | Int | Messages left alone. |
| `unclassified` | Int | Messages with no From address. |
| `perFolder` | object[] | `{ mailboxId, name, action, older, labels, archived, moves }` per folder. |
| `estimatedSeconds` | Int | Estimated run time. |

The code reviewed does not define the exact meaning of each count beyond these names.

### SetupRun

| Property | Type | Description |
|---|---|---|
| `id` | Id | The run id. |
| `kind` | String | `import` at present. |
| `status` | String | `queued`, `running`, `done`, `failed`, `undoing` or `undone`. |
| `windowDays` | Int | The window. |
| `plan` | object | `{ windowDays, folders: [ { mailboxId, action, labelName, areaId, areaName } ] }`. |
| `plannedLabels`, `plannedArchived`, `plannedMoves` | Int | What the preview promised. |
| `labelsWritten`, `archived`, `moved` | Int | What the run did. |
| `leftForLater`, `unclassified` | Int | Messages left alone and messages without a sender. |
| `error` | String or null | The failure message when `status` is `failed`. |
| `createdAt` | UTCDate | When queued. |
| `startedAt`, `finishedAt`, `undoneAt` | UTCDate or null | Progress times. |

## Vocabularies

Clients must tolerate unknown values in every vocabulary below, except where marked closed.

- `tabs` (and `Label.tab`): `primary`, `social`, `promotions`, `updates`, `forums`. Writes refuse any other value.
- `ClientPreferences.family`: `web`, `phone`, `desktop`. Fixed set of three records.
- `theme`: `system`, `light`, `dark`. `density`: `compact`, `normal`, `relaxed`. `messageOpens`: `beside`, `focused`. `textSize`: `xs`, `s`, `m`, `l`, `xl`. `rowLayout`: `oneLine`, `multiLine`. Writes refuse other values. The capability object lists them, so a client can read them there.
- `SetupFolderChoice.action`: `labelArchive` (label and archive the folder's older mail, the default intent), `bringToDesk` (move it to the provider's INBOX so it joins the Inbox), `leave` (touch nothing). Writes refuse other values.
- `FolderCensus.shape`: `empty`, `oneDomain`, `fewSenders`, `bulk`, `mixed`.
- `SetupRun.status`: `queued`, `running`, `done`, `failed`, `undoing`, `undone`.
- `Nudge.kind`: `outbound`, `inbound`.
- `LearnedSenderSide.verdict`: `confident`, `none`, `thin`, `mixed`, `contradicted`, `nokey`, `blocked`, `unauthenticated`, `warned`, `ambiguous`. The set may grow.
- `LearnedSenderSide.reason`, `LearningSender.reason` and `Area/ruleSuggestion.reason` are open: they carry the verdict words above plus, among others, `off`, `gated`, `address_decides`, `failed`, `elsewhere`, `fewFilings`, `learned`, `covered`, `dismissed`, `unverified`, `noArea`, `noAddress`. Use `Area/ruleSuggestion.suggest`, not `reason`, to decide whether to offer a rule.
- `LearnedSorting/status` area `gate`: `acting`, `stopped`, `not_judged`.
