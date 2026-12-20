---
urn: urn:mailroom:labels
stability: stable
revision: 1
---
# Labels (`urn:mailroom:labels`)

Labels are the user's own vocabulary for organizing mail: a name, an optional
color, optional nesting under a parent label, and an optional mapping onto a
Gmail category. A message carries its labels in `Email.labelIds`; this capability
exposes the labels themselves. Color, nesting and the tab mapping are kept
only in Mailroom; just the keyword atom of a label that mirrors to IMAP is
visible to other mail clients.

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
"urn:mailroom:labels": { "revision": 1, "stability": "stable" }
```

## Methods

All four methods take the caller's `accountId` (or omit it); any other account id fails with `accountNotFound`. Every method can also fail with `invalidArguments` (the arguments are not valid JSON for the method) and `serverFail`.

### Label/get

Returns labels. With `ids` omitted or `null` it returns every label.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ids` | Id[] or null | no | The labels to return; `null` or absent means all. |
| `properties` | String[] or null | no | The properties to return; `id` is always returned. Absent or `null` means all. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `state` | String | The Label state, for `Label/changes`. |
| `list` | Label[] | The labels found (see Objects). |
| `notFound` | Id[] | Requested ids that are not labels (an id that is not a valid id is also listed here). |

**Errors:** method errors `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; an API key with scope `labels:read` (a key restricted to certain accounts may call it); a first-party app device.

```json
["Label/get", { "accountId": "01J0EXAMPLEUSER000000000A", "ids": null, "properties": ["name", "color"] }, "c1"]
```
```json
["Label/get", { "accountId": "01J0EXAMPLEUSER000000000A", "state": "s:41",
  "list": [ { "id": "01J0EXAMPLELABEL000000001", "name": "Receipts", "color": "#3b82f6" } ],
  "notFound": [] }, "c1"]
```

### Label/query

Returns the id of every label in a stable, name-based order. It takes no filter and no sort, and `canCalculateChanges` is always `false`; use `Label/get` with `ids: null` and `Label/changes` instead.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `position` | Int | no | Only used for an API key: the first id to return. A session or app device always gets every id. |
| `limit` | UnsignedInt | no | Only used for an API key (negative values fail with `invalidArguments`): the page size. Ignored otherwise. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `queryState` | String | The Label state. |
| `canCalculateChanges` | Boolean | Always `false`. |
| `position` | UnsignedInt | `0` (or the page start for an API key). |
| `total` | UnsignedInt | The number of labels. |
| `ids` | Id[] | The label ids. |
| `limit` | UnsignedInt | Present only for an API key, when the server's page limit differs from the request. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; an API key with scope `labels:read`; a first-party app device.

```json
["Label/query", { "accountId": "01J0EXAMPLEUSER000000000A" }, "c2"]
```
```json
["Label/query", { "accountId": "01J0EXAMPLEUSER000000000A", "queryState": "s:41", "canCalculateChanges": false,
  "position": 0, "total": 2, "ids": ["01J0EXAMPLELABEL000000001", "01J0EXAMPLELABEL000000002"] }, "c2"]
```

### Label/changes

The RFC 8620 section 5.2 changes method for labels.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `sinceState` | String | yes | A `state` from an earlier `Label/get`/`Label/set`. |
| `maxChanges` | UnsignedInt | no | Must be positive, otherwise `invalidArguments`. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `oldState` | String | The state the changes start from. |
| `newState` | String | The state after these changes. |
| `hasMoreChanges` | Boolean | `true` when `maxChanges` cut the list short. |
| `created`, `updated`, `destroyed` | Id[] | The changed label ids. |

**Errors:** `accountNotFound`, `invalidArguments` (`maxChanges` not positive), `cannotCalculateChanges` (a malformed or too-old `sinceState`: refetch with `Label/get`), `serverFail`.

**Who may call it:** a person in a browser; an API key with scope `labels:read`; a first-party app device. A key's `maxChanges` is always bounded by the server.

```json
["Label/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "sinceState": "s:40" }, "c3"]
```
```json
["Label/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:40", "newState": "s:41",
  "hasMoreChanges": false, "created": ["01J0EXAMPLELABEL000000002"], "updated": [], "destroyed": [] }, "c3"]
```

### Label/set

Creates, updates and destroys labels (RFC 8620 section 5.3). A create or update may reference a label created earlier in the same call as `#creationId`. Per-object failures do not stop the others.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ifInState` | String | no | If given and not the current Label state, the whole call fails with `stateMismatch`. |
| `create` | Id[Label] | no | Creation id to a Label to create. `name` is required; `mirrorToImap` defaults to `true`. |
| `update` | Id[PatchObject] | no | Label id to a patch. Settable: `name`, `color`, `parentId`, `mirrorToImap`, `tab`. `color`, `parentId` and `tab` accept `null` to clear. A patch is a flat object of top-level properties. |
| `destroy` | Id[] | no | Label ids to destroy. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `oldState`, `newState` | String | Label state before and after. |
| `created` | Id[Label] | Creation id to the created label, including its server-set `id` and `keyword`. |
| `updated` | Id[null] | Updated ids; the value is always `null`. |
| `destroyed` | Id[] | Destroyed ids. |
| `notCreated`, `notUpdated`, `notDestroyed` | Id[SetError] | Per-object failures. |

**Errors.** Method errors: `accountNotFound`, `invalidArguments`, `stateMismatch`, `serverFail`. Set errors:

| Type | When |
|---|---|
| `invalidProperties` | A create without a `name`, or a name that is empty, over-long or contains disallowed characters; a `name` already used by another label (`properties: ["name"]`); an unparseable `parentId`; a `tab` that is not one of the tab values (see Vocabularies); a wrong value type; an unknown property in an update patch; `id` or `keyword` in an update patch (they are immutable). |
| `invalidPatch` | An update patch that is not a JSON object. |
| `notFound` | An update or destroy target that does not exist, or a `#creationId` that was not created. |
| `forbidden` | The store refused for another reason (for example a `parentId` that does not exist); the description says why. The code does not enumerate these cases. |

**Who may call it:** a person in a browser; an API key with scope `labels:write` (a key restricted to certain accounts may not); a first-party app device.

```json
["Label/set", { "accountId": "01J0EXAMPLEUSER000000000A",
  "create": { "k1": { "name": "Receipts", "color": "#3b82f6", "tab": "updates" } },
  "update": { "01J0EXAMPLELABEL000000002": { "color": null } },
  "destroy": ["01J0EXAMPLELABEL000000003"] }, "c4"]
```
```json
["Label/set", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:41", "newState": "s:44",
  "created": { "k1": { "id": "01J0EXAMPLELABEL000000004", "name": "Receipts", "color": "#3b82f6",
    "parentId": null, "mirrorToImap": true, "keyword": "Receipts", "tab": "updates" } },
  "updated": { "01J0EXAMPLELABEL000000002": null }, "destroyed": ["01J0EXAMPLELABEL000000003"],
  "notCreated": {}, "notUpdated": {}, "notDestroyed": {} }, "c4"]
```

## Objects

### Label

| Property | Type | Server-set | Description |
|---|---|---|---|
| `id` | Id | yes | The label id. Immutable. |
| `name` | String | no | The label's name, unique per user. |
| `color` | String or null | no | A color string chosen by the client (the server stores it as given); `null` when unset. |
| `parentId` | Id or null | no | The parent label, for nesting; `null` for a top-level label. |
| `mirrorToImap` | Boolean | no | Whether the label is mirrored to an IMAP keyword on the mail server. |
| `keyword` | String or null | yes | The IMAP keyword atom the server assigned; `null` for a local-only label. Immutable. |
| `tab` | String or null | no | The Gmail category this label's mail feeds (see Vocabularies), or `null` when unmapped. See also `urn:mailroom:categorytabs`. |

## Vocabularies

`tab`: `primary`, `social`, `promotions`, `updates`, `forums`. The server refuses any other value on write, but clients must tolerate unknown values when reading.
