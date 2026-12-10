---
urn: urn:mailroom:composesnippets
stability: stable
revision: 1
---
# Compose snippets (`urn:mailroom:composesnippets`)

Saved signatures and templates. A **signature** is appended to a message and
may be tied to one identity; a **template** seeds a whole body and is never tied
to an identity. The whole set is a handful of rows that a compose window reads
at once: there is no `/query`.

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
"urn:mailroom:composesnippets": { "revision": 1, "stability": "stable" }
```

## Methods

Every method takes the caller's `accountId` (or omits it); another account id fails with `accountNotFound`. Every method can also fail with `invalidArguments` (malformed arguments) and `serverFail`. No method is open to API keys (they get `forbidden`); a person in a browser and a first-party app device may call all of them.

### ComposeSnippet/get

Returns snippets, signatures first and then templates, each by name.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ids` | Id[] or null | no | The snippets to return; `null` or absent means all. There is no `properties` argument. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `state` | String | The ComposeSnippet state. |
| `list` | ComposeSnippet[] | The snippets found. |
| `notFound` | Id[] | Requested ids that do not exist. |

**Errors:** `accountNotFound`, `invalidArguments`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device.

```json
["ComposeSnippet/get", { "accountId": "01J0EXAMPLEUSER000000000A", "ids": null }, "n1"]
```
```json
["ComposeSnippet/get", { "accountId": "01J0EXAMPLEUSER000000000A", "state": "s:12",
  "list": [ { "id": "01J0EXAMPLESNIP00000001", "kind": "signature", "identityId": null, "name": "Work",
    "bodyHtml": "<p>Alex Example</p>", "bodyText": "Alex Example", "isDefault": true } ],
  "notFound": [] }, "n1"]
```

### ComposeSnippet/changes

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

Making a snippet the default clears the default flag on another snippet, which then appears in `updated` as well.

**Errors:** `accountNotFound`, `invalidArguments`, `cannotCalculateChanges`, `serverFail`.

**Who may call it:** a person in a browser; a first-party app device.

```json
["ComposeSnippet/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "sinceState": "s:11" }, "n2"]
```
```json
["ComposeSnippet/changes", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:11", "newState": "s:12",
  "hasMoreChanges": false, "created": ["01J0EXAMPLESNIP00000001"], "updated": [], "destroyed": [] }, "n2"]
```

### ComposeSnippet/set

Creates, updates and destroys snippets. **An update replaces the whole snippet**: it takes the same properties as a create (so `kind` is required again, and any property left out reverts to empty or `false`), not a partial patch.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id. |
| `ifInState` | String | no | If given and not the current state, the call fails with `stateMismatch`. |
| `create` | Id[object] | no | Creation id to a snippet with `kind` (required), `name` (required in effect), `bodyHtml`, `bodyText`, `identityId`, `isDefault`. |
| `update` | Id[object] | no | Snippet id to a full replacement with the same properties. |
| `destroy` | Id[] | no | Snippet ids to destroy. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `oldState`, `newState` | String | State before and after. |
| `created` | Id[ComposeSnippet] | Creation id to the created snippet. |
| `updated` | Id[null] | Updated ids; the value is always `null`. |
| `destroyed` | Id[] | Destroyed ids. |
| `notCreated`, `notUpdated`, `notDestroyed` | Id[SetError] | Per-object failures. |

`bodyHtml` is sanitised on write and on read. `isDefault: true` makes this snippet the one default of its slot (same `kind` and same `identityId`) and clears the previous default, which is a second change in the same call.

**Errors.** Method errors: `accountNotFound`, `invalidArguments`, `stateMismatch`, `serverFail`. Set errors:

| Type | When |
|---|---|
| `invalidProperties` | `kind` missing or not `signature`/`template`; `identityId` not a valid id; a template with an `identityId`; an empty (after trimming) `name`, or one over 120 characters; both bodies empty; a body over 65536 bytes; a `name` already used by another snippet of the same kind (`properties: ["name"]`); a property of the wrong type. |
| `notFound` | An update or destroy target that does not exist. |

The code checks only the form of `identityId`, not that it names an existing identity; what happens for an unknown identity is decided by the database and is not specified here. Any other store refusal is also reported as `invalidProperties` with the store's message.

**Who may call it:** a person in a browser; a first-party app device.

```json
["ComposeSnippet/set", { "accountId": "01J0EXAMPLEUSER000000000A",
  "create": { "s1": { "kind": "signature", "name": "Work", "bodyText": "Alex Example", "isDefault": true } } }, "n3"]
```
```json
["ComposeSnippet/set", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:11", "newState": "s:12",
  "created": { "s1": { "id": "01J0EXAMPLESNIP00000001", "kind": "signature", "identityId": null, "name": "Work",
    "bodyHtml": "", "bodyText": "Alex Example", "isDefault": true } },
  "updated": {}, "destroyed": [], "notCreated": {}, "notUpdated": {}, "notDestroyed": {} }, "n3"]
```

## Objects

### ComposeSnippet

| Property | Type | Server-set | Description |
|---|---|---|---|
| `id` | Id | yes | The snippet id. |
| `kind` | String | no | `"signature"` or `"template"`. |
| `identityId` | Id or null | no | The identity a signature is offered for; `null` means any identity. Always `null` for a template. |
| `name` | String | no | A menu label, unique per kind. |
| `bodyHtml` | String | no | The HTML body (sanitised). May be empty when `bodyText` is set. |
| `bodyText` | String | no | The plain-text body. May be empty when `bodyHtml` is set. |
| `isDefault` | Boolean | no | Whether this is the default for its slot (see `ComposeSnippet/set`). |

## Vocabularies

`kind`: `signature`, `template`. The server refuses any other value on write; clients must tolerate unknown values when reading.
