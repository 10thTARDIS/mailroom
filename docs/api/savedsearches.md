---
urn: urn:mailroom:savedsearches
stability: stable
revision: 2
---
# Saved searches (`urn:mailroom:savedsearches`)

Named search queries, which a client can pin to its sidebar as smart folders and show
as blocks above its Inbox list.
The query is the same search syntax the `urn:mailroom:search` capability
advertises. The set is small and read whole: there is no `/query`.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |
| 2 | 2.5.0 | `maxInInbox`; `showInInbox`, `inboxPosition` and `isInboxCollapsed` of SavedSearch; the event stream announces `SavedSearch`. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `maxInInbox` | UnsignedInt | How many saved searches can have `showInInbox`. |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

```json
"urn:mailroom:savedsearches": { "maxInInbox": 5, "revision": 2, "stability": "stable" }
```

## Methods

Every method takes the caller's `accountId` (or omits it); another account id fails with `accountNotFound`. Every method can also fail with `invalidArguments` (malformed arguments) and `serverFail`. No method is open to API keys (they get `forbidden`); a person in a browser and a first-party app device may call all of them.

### SavedSearch/get

Returns saved searches in sidebar order.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ids` | Id[] or null | no | The searches to return; `null` or absent means all. There is no `properties` argument. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `state` | String | The SavedSearch state. |
| `list` | SavedSearch[] | The searches found. |
| `notFound` | Id[] | Requested ids that do not exist. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device.

```json
["SavedSearch/get", { "accountId": "01J0EXAMPLEUSER000000000A", "ids": null }, "q1"]
```
```json
["SavedSearch/get", { "accountId": "01J0EXAMPLEUSER000000000A", "state": "s:3",
  "list": [ { "id": "01J0EXAMPLESRCH00000001", "name": "From the bank", "query": "from:bank@example.com",
    "inSidebar": true, "position": 0,
    "showInInbox": false, "inboxPosition": 0, "isInboxCollapsed": false } ], "notFound": [] }, "q1"]
```

### SavedSearch/changes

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

**Errors:** `accountNotFound`, `invalidArguments`, `cannotCalculateChanges`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device.

```json
["SavedSearch/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "sinceState": "s:2" }, "q2"]
```
```json
["SavedSearch/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:2", "newState": "s:3",
  "hasMoreChanges": false, "created": ["01J0EXAMPLESRCH00000001"], "updated": [], "destroyed": [] }, "q2"]
```

### SavedSearch/set

Creates, updates and destroys saved searches. **An update replaces the whole search**: it is read with the same properties as a create, so a property left out reverts to its default (`inSidebar` true, `position` 0, `name` and `query` empty, which then fails validation). Send every property on an update.

The three properties for the Inbox are the exception: **left out, they stay as they are**, so a client that does not know them never changes them. A search that is put in the Inbox without `inboxPosition` goes after the others there. Updates that take a search out of the Inbox are carried out before the others, so one call can replace one with another.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ifInState` | String | no | If given and not the current state, the call fails with `stateMismatch`. |
| `create` | Id[object] | no | Creation id to a search with `name` and `query` (both required in effect), `inSidebar` (default `true`), `position` (default `0`), `showInInbox` (default `false`), `inboxPosition`, `isInboxCollapsed` (default `false`). |
| `update` | Id[object] | no | Search id to a full replacement with the same properties. |
| `destroy` | Id[] | no | Search ids to destroy. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `oldState`, `newState` | String | State before and after. |
| `created` | Id[SavedSearch] | Creation id to the created search. |
| `updated` | Id[null] | Updated ids; the value is always `null`. |
| `destroyed` | Id[] | Destroyed ids. |
| `notCreated`, `notUpdated`, `notDestroyed` | Id[SetError] | Per-object failures. |

**Errors.** Method errors: `accountNotFound`, `invalidArguments`, `stateMismatch`, `serverFail`. Set errors:

| Type | When |
|---|---|
| `invalidProperties` | An empty (after trimming) `name` or `query`; a `name` over 120 characters or a `query` over 2000 characters; a `name` already used (`properties: ["name"]`); a property of the wrong type; an `inboxPosition` out of range. |
| `overQuota` | `showInInbox` for one more than `maxInInbox` (`properties: ["showInInbox"]`). |
| `notFound` | An update or destroy target that does not exist. |

The search syntax of `query` is not validated by this method.

**Who may call it:** a person in a browser; a first-party app device.

```json
["SavedSearch/set", { "accountId": "01J0EXAMPLEUSER000000000A",
  "create": { "a": { "name": "From the bank", "query": "from:bank@example.com", "position": 0 } } }, "q3"]
```
```json
["SavedSearch/set", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:2", "newState": "s:3",
  "created": { "a": { "id": "01J0EXAMPLESRCH00000001", "name": "From the bank", "query": "from:bank@example.com",
    "inSidebar": true, "position": 0,
    "showInInbox": false, "inboxPosition": 0, "isInboxCollapsed": false } },
  "updated": {}, "destroyed": [], "notCreated": {}, "notUpdated": {}, "notDestroyed": {} }, "q3"]
```

## Objects

### SavedSearch

| Property | Type | Server-set | Description |
|---|---|---|---|
| `id` | Id | yes | The search id. |
| `name` | String | no | The display name, unique per user, at most 120 characters. |
| `query` | String | no | The search text, at most 2000 characters. |
| `inSidebar` | Boolean | no | Whether the search is pinned to the sidebar. |
| `position` | Int | no | Sort position in the sidebar (ascending). |
| `showInInbox` | Boolean | no | Whether it is shown as a block above the Inbox list. A message in a block is still in its area too. |
| `inboxPosition` | Number | no | Sort position among the blocks (ascending), from -1000000 to 1000000. It can be a fraction: to move a block between two others, give it a number between theirs. |
| `isInboxCollapsed` | Boolean | no | Whether the block is folded to its heading. |

A client runs a block's `query` through `Email/query`, exactly as when somebody types it.

## Vocabularies

None.
