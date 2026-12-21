---
urn: urn:mailroom:categorytabs
stability: stable
revision: 1
---
# Categories (`urn:mailroom:categorytabs`)

Gmail-style categories (Gmail's own Social, Promotions and so on) for the inbox. The set of tabs is fixed (five of
them); a user may switch each tab on or off and reorder them. Mail from a
switched-off tab folds into `primary`. The identifiers (`primary`, `social`, `promotions`, `updates`, `forums`) do not change;
the app shows them as Personal, Social, Promotional, Notifications and Forums, so they do not share names with
the Inbox areas. Which labels feed which tab is a property
of the label (`Label.tab`, see `urn:mailroom:labels`). The tab rows are created
for a user the first time they are read.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `tabs` | String[] | Every tab value the server knows, in the server's default order: `primary`, `social`, `promotions`, `updates`, `forums`. A client may use it to draw its settings without hard-coding the list; sort on each tab's `position`, not on this order. |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

```json
"urn:mailroom:categorytabs": { "tabs": ["primary", "social", "promotions", "updates", "forums"], "revision": 1, "stability": "stable" }
```

## Methods

Every method takes the caller's `accountId` (or omits it); another account id fails with `accountNotFound`. Every method can also fail with `invalidArguments` (malformed arguments) and `serverFail`. No method is open to API keys (they get `forbidden`); a person in a browser and a first-party app device may call all of them.

### CategoryTab/get

Returns the tabs in strip order (by `position`).

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ids` | Id[] or null | no | The tabs to return; `null` or absent means all. There is no `properties` argument. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `state` | String | The CategoryTab state. |
| `list` | CategoryTab[] | The tabs found. |
| `notFound` | Id[] | Requested ids that do not exist. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device.

```json
["CategoryTab/get", { "accountId": "01J0EXAMPLEUSER000000000A", "ids": null }, "t1"]
```
```json
["CategoryTab/get", { "accountId": "01J0EXAMPLEUSER000000000A", "state": "s:5",
  "list": [ { "id": "01J0EXAMPLETAB0000000001", "tab": "primary", "enabled": true, "position": 0 },
            { "id": "01J0EXAMPLETAB0000000002", "tab": "social", "enabled": false, "position": 1 } ],
  "notFound": [] }, "t1"]
```

### CategoryTab/changes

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
["CategoryTab/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "sinceState": "s:4" }, "t2"]
```
```json
["CategoryTab/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:4", "newState": "s:5",
  "hasMoreChanges": false, "created": [], "updated": ["01J0EXAMPLETAB0000000002"], "destroyed": [] }, "t2"]
```

### CategoryTab/set

Updates a tab's `enabled` and `position`. Tabs cannot be created or destroyed: every `create` and `destroy` entry fails with `forbidden`.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ifInState` | String | no | If given and not the current state, the call fails with `stateMismatch`. |
| `create` | Id[object] | no | Always rejected. |
| `update` | Id[PatchObject] | no | Tab id to a patch of top-level `enabled` (Boolean) and/or `position` (integer). |
| `destroy` | Id[] | no | Always rejected. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `oldState`, `newState` | String | State before and after. |
| `created` | Id[CategoryTab] | Always empty. |
| `updated` | Id[null] | Updated ids; the value is always `null`. |
| `destroyed` | Id[] | Always empty. |
| `notCreated`, `notUpdated`, `notDestroyed` | Id[SetError] | Per-object failures. |

**Errors.** Method errors: `accountNotFound`, `invalidArguments`, `stateMismatch`, `serverFail`. Set errors:

| Type | When |
|---|---|
| `forbidden` | Any create or destroy (the tabs are a fixed set). |
| `invalidProperties` | `enabled` not a Boolean or `position` not an integer; `id` or `tab` in the patch (immutable); an unknown property; disabling `primary` (`properties: ["enabled"]`), because mail from a disabled tab appears in Primary. |
| `invalidPatch` | The patch is not a JSON object. |
| `notFound` | The id is not a valid id or names no tab. |

**Who may call it:** a person in a browser; a first-party app device.

```json
["CategoryTab/set", { "accountId": "01J0EXAMPLEUSER000000000A",
  "update": { "01J0EXAMPLETAB0000000002": { "enabled": true, "position": 3 } } }, "t3"]
```
```json
["CategoryTab/set", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:5", "newState": "s:6",
  "created": {}, "updated": { "01J0EXAMPLETAB0000000002": null }, "destroyed": [],
  "notCreated": {}, "notUpdated": {}, "notDestroyed": {} }, "t3"]
```

## Objects

### CategoryTab

| Property | Type | Server-set | Description |
|---|---|---|---|
| `id` | Id | yes | The tab row's id. |
| `tab` | String | yes | Which tab it is (see Vocabularies). Immutable. |
| `enabled` | Boolean | no | Whether the tab is shown. `primary` is always enabled. |
| `position` | Int | no | Sort position in the strip (ascending). |

## Vocabularies

`tab`: `primary`, `social`, `promotions`, `updates`, `forums`. The set is closed on the server (it is also the set `Label.tab` accepts), but clients must tolerate unknown values: a later revision may add one.
