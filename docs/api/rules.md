---
urn: urn:mailroom:rules
stability: stable
revision: 1
---
# Rules (`urn:mailroom:rules`)

Rules are the person's own deterministic filters: a tree of conditions on a
message's sender, subject, list headers and so on, and a list of actions
(add a label, suggest a label, flag, mark important, keep it out of the inbox,
stop evaluating). A rule is evaluated on new mail as it arrives. A rule can add
labels or flags and keep mail out of the inbox, but it can never drop or lose
mail. This capability also carries the read-only helpers around rules (what a
rule would match, what rule the person's own filing implies, how to narrow a
rule that keeps being corrected), running a saved rule over existing mail, and
closing a message's open "which category?" questions
(`Email/dismissCategory`, which belongs here because suggestions live with
`Email.suggestedLabels` under this capability).

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |

## Capability object

No capability-specific properties.

| Property | Type | Description |
|---|---|---|
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

```json
"urn:mailroom:rules": { "revision": 1, "stability": "stable" }
```

## Methods

Every method takes an optional `accountId` that must be the caller's own;
anything else is `accountNotFound`. Who may call each method, in short: **API
keys may call none of them** (`Rule/set` and `Rule/apply` are session-only
because a rule acts on mail without asking and a person writes it; the others
are not opened to keys in this release). A key gets `forbidden`. **First-party
app devices may call every method** in this capability.

### Rule/get

Standard `/get` for Rule objects.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's own account id. |
| `ids` | Id[] or null | no | The rules to fetch; `null` or absent returns every rule. |
| `properties` | String[] or null | no | The Rule properties to return; `id` is always returned. `null` returns all. |

**Response**: `accountId`, `state`, `list` (Rule[]), `notFound` (String[]; ids
that do not exist or do not parse).

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`.

Example request:

```json
["Rule/get", { "ids": null, "properties": ["name", "enabled", "corrections"] }, "c1"]
```

Example response:

```json
["Rule/get", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "state": "s12",
  "list": [{ "id": "01JEXAMPLERULE00000000000A", "name": "Shop receipts", "enabled": true, "corrections": 0 }],
  "notFound": []
}, "c1"]
```

### Rule/query

Returns every rule's id in the server's stable priority order. No filter or
sort is offered (the set is small); other arguments are ignored.

**Arguments**: `accountId` (optional).

**Response**: `accountId`, `queryState`, `canCalculateChanges` (always
`false`), `position` (always 0), `total`, `ids`.

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`.

Example request:

```json
["Rule/query", {}, "c1"]
```

Example response:

```json
["Rule/query", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "queryState": "s12",
  "canCalculateChanges": false,
  "position": 0,
  "total": 1,
  "ids": ["01JEXAMPLERULE00000000000A"]
}, "c1"]
```

### Rule/changes

Standard RFC 8620 `/changes` for Rule objects.

**Arguments**: `accountId` (optional), `sinceState` (String), `maxChanges`
(positive integer, optional).

**Response**: `accountId`, `oldState`, `newState`, `hasMoreChanges`,
`created`, `updated`, `destroyed` (Id[] each).

**Errors**: `invalidArguments` (`maxChanges` not positive), `accountNotFound`,
`cannotCalculateChanges` (unreadable or too old `sinceState`; refetch),
`serverFail`.

Example request:

```json
["Rule/changes", { "sinceState": "s11", "maxChanges": 50 }, "c1"]
```

Example response:

```json
["Rule/changes", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "oldState": "s11", "newState": "s12", "hasMoreChanges": false,
  "created": ["01JEXAMPLERULE00000000000A"], "updated": [], "destroyed": []
}, "c1"]
```

### Rule/set

Standard `/set` for rules, applied in one transaction.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's own account id. |
| `ifInState` | String | no | If given and not the current state, the call fails with `stateMismatch`. |
| `create` | Map of creation id to object | no | Properties: `name` (required), `conditions` (required), `actions` (required), `priority` (default 100), `enabled` (default true), `systemSuggested` (default false), `kind` (optional; null or absent means any kind). |
| `update` | Map of Id (or `#creationId`) to patch | no | Any of `name`, `priority`, `conditions`, `actions`, `enabled`, `systemSuggested`, `kind` (null clears the binding). `id` and `corrections` cannot be set. |
| `destroy` | Id[] | no | Rules to delete. |

Changing a rule's `conditions` to something different clears its recorded
corrections (the record described the old conditions). Renaming,
re-prioritising or disabling does not.

**Response**: `accountId`, `oldState`, `newState`, `created` (map of creation
id to the full Rule object), `updated` (map of id to `null`; the server
changes nothing the client did not send), `destroyed`, `notCreated`,
`notUpdated`, `notDestroyed`.

**Method errors**: `invalidArguments`, `accountNotFound`, `stateMismatch`,
`serverFail`.

**Set errors**

| Type | When |
|---|---|
| `invalidProperties` | `name` missing, empty or unacceptable; `conditions` or `actions` missing or invalid (unknown field or operator, a header condition without a header name, a missing value, a regex that does not compile or exceeds 512 bytes, an unknown action, an addLabel or suggestLabel without a label, an empty action list, or the not-yet-supported `moveToMailbox` and `junk`); unknown `kind`; a wrong type; an immutable or server-set property (`id`, `corrections`); an unsupported property; a name already used by another rule. `properties` names the culprit (a failed save validation names `conditions` and `actions`). |
| `invalidPatch` | The update is not an object. |
| `notFound` | An unknown or unparseable id, or an unresolved `#creationId`. |
| `forbidden` | A store failure not otherwise classified (the description carries it). |

Example request:

```json
["Rule/set", {
  "create": {
    "r1": {
      "name": "Shop receipts",
      "conditions": { "all": [
        { "field": "fromDomain", "op": "equals", "value": "shop.example.com" },
        { "field": "subject", "op": "contains", "value": "receipt" }
      ] },
      "actions": [{ "type": "addLabel", "label": "01JEXAMPLELABEL00000000000" }, { "type": "skipInbox" }]
    }
  }
}, "c1"]
```

Example response:

```json
["Rule/set", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "oldState": "s12", "newState": "s13",
  "created": { "r1": { "id": "01JEXAMPLERULE00000000000B", "name": "Shop receipts", "priority": 100, "enabled": true,
    "systemSuggested": false, "kind": null, "corrections": 0,
    "conditions": { "all": [
      { "field": "fromDomain", "op": "equals", "value": "shop.example.com" },
      { "field": "subject", "op": "contains", "value": "receipt" } ] },
    "actions": [{ "type": "addLabel", "label": "01JEXAMPLELABEL00000000000" }, { "type": "skipInbox" }] } },
  "updated": {}, "destroyed": [], "notCreated": {}, "notUpdated": {}, "notDestroyed": {}
}, "c1"]
```

Session-only for API keys (`forbidden`); app devices may call it.

### Rule/preview

What a rule would match, **before** it is saved. It takes a rule literal and
writes nothing. It evaluates through the same matcher ingest uses.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's own account id. |
| `conditions` | Condition | yes | The condition tree, validated as `Rule/set` would. |
| `targetLabelId` | Id | no | The label the rule would apply. Only used to report conflicts and, when it is an area's own label, `areaFiling`. |
| `limit` | UnsignedInt | no | Caps the scan. Omitted or 0 takes the default; larger than the maximum is clamped. A rule answerable from message-row facts scans up to 100000 messages; one testing `to` or a named header opens message bytes and scans at most 1000 (default 200). |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | |
| `matched` | UnsignedInt | How many scanned messages match. |
| `scanned` | UnsignedInt | How many were examined. |
| `total` | UnsignedInt | How many could have been. |
| `complete` | Boolean | `scanned >= total`: `matched` is exact. When false it is a lower bound over the most recent messages. |
| `readBodies` | Boolean | The scan had to open message bytes (the conditions test `to` or a header). |
| `conflicts` | UnsignedInt | Matched messages the person already filed under a different label by hand. Zero unless `targetLabelId` was given. |
| `conflictLabels` | String[] | The names of those labels. |
| `samples` | PreviewSample[] | Up to 20 matched messages: `id`, `subject`, `from`, `receivedAt`. |
| `areaFiling` | AreaFiling or null | Set when `targetLabelId` is an area's label. |

**Errors**: `invalidArguments` (arguments do not parse, `conditions` missing or
invalid), `accountNotFound`, `serverFail` (also when the server holds no
message bytes and the rule tests recipients or headers).

Example request:

```json
["Rule/preview", { "conditions": { "field": "fromDomain", "op": "equals", "value": "shop.example.com" } }, "c1"]
```

Example response:

```json
["Rule/preview", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "matched": 2, "scanned": 120, "total": 120, "complete": true, "readBodies": false,
  "conflicts": 0, "conflictLabels": [],
  "samples": [{ "id": "01JEXAMPLEMESSAGE000000000", "subject": "Your receipt", "from": "orders@shop.example.com", "receivedAt": "2026-12-01T10:00:00Z" }],
  "areaFiling": null
}, "c1"]
```

### Rule/induce

Proposes rules from the person's own filing. Creates nothing: the client
saves an accepted proposal with `Rule/set`. The evidence is the person's
hand-applied labels (or, with `mailboxId`, the mail in that folder), never an
automation's own output. At least 2 examples are needed. Candidates come per
cluster of related senders, best first, at most 3.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `labelId` | Id | one of | The label to learn. |
| `mailboxId` | Id | one of | The folder to learn. Exactly one of `labelId` and `mailboxId` must be given. |
| `limit` | UnsignedInt | no | The scan bound; default 500, at most 5000. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | |
| `mailboxId` | Id | Echoed only when `mailboxId` was given. |
| `examples` | UnsignedInt | How many positive examples were found. |
| `required` | UnsignedInt | How many are needed (2). `examples < required` means "label one more", not "nothing found". |
| `scanned`, `total`, `complete` | | The window, as in `Rule/preview`. |
| `candidates` | InducedRule[] | Best first; empty is a real answer. Each has `conditions` (Condition), `matched`, `covers` (labelled examples it includes), `collateral` (unlabelled mail it would newly label), `conflicts`, `conflictLabels`, and `samples` (up to 8 unlabelled messages it would newly match). |

**Errors**: `invalidArguments` (not exactly one of `labelId`/`mailboxId`, or an
id that does not parse), `accountNotFound`, `serverFail`.

Example request:

```json
["Rule/induce", { "labelId": "01JEXAMPLELABEL00000000000" }, "c1"]
```

Example response:

```json
["Rule/induce", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "examples": 6, "required": 2, "scanned": 120, "total": 120, "complete": true,
  "candidates": [{
    "conditions": { "field": "fromDomain", "op": "equals", "value": "shop.example.com" },
    "matched": 8, "covers": 6, "collateral": 2, "conflicts": 0, "conflictLabels": [],
    "samples": [{ "id": "01JEXAMPLEMESSAGE000000000", "subject": "Your receipt", "from": "orders@shop.example.com", "receivedAt": "2026-12-01T10:00:00Z" }]
  }]
}, "c1"]
```

### Rule/tighten

For a rule the person keeps correcting (taking its label back off), proposes
narrower conditions that no longer match the corrected mail. Creates nothing.

**Arguments**: `accountId` (optional), `ruleId` (Id, required), `limit` (scan
bound; default 500, at most 5000).

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId`, `ruleId` | Id | |
| `corrections` | UnsignedInt | How many messages the person took the rule's label off, in total. |
| `correctionsInWindow` | UnsignedInt | How many of those the scan could see. When 0, no proposal can be verified: say the mail the rule got wrong is older than the window. |
| `current` | RuleScope | The rule as it stands, over the same window. |
| `scanned`, `total`, `complete` | | The window, as in `Rule/preview`. |
| `proposals` | TightenedRule[] | At most 3, best first; empty is a real answer. Each has `conditions`, the RuleScope fields, `fixes` (corrected messages no longer matched), `conflicts`, `conflictLabels` and `samples` (up to 8 correctly labelled messages the form would stop matching, i.e. what the person loses). |

**RuleScope**: `matched`, `keeps` (matched mail still carrying the label),
`drops` (correctly labelled mail a proposal would stop matching), `misfires`
(matched mail the person corrected; a proposal's is always 0) and `collateral`
(matched mail nobody has judged).

**Errors**: `invalidArguments` (`ruleId` does not parse or "no such rule"),
`accountNotFound`, `serverFail` (also when the server holds no message bytes
and the rule tests recipients or headers).

Example request:

```json
["Rule/tighten", { "ruleId": "01JEXAMPLERULE00000000000B" }, "c1"]
```

Example response:

```json
["Rule/tighten", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "ruleId": "01JEXAMPLERULE00000000000B",
  "corrections": 3, "correctionsInWindow": 3,
  "current": { "matched": 40, "keeps": 30, "drops": 0, "misfires": 3, "collateral": 7 },
  "scanned": 120, "total": 120, "complete": true,
  "proposals": []
}, "c1"]
```

### Rule/apply

Runs a saved, enabled rule over the mail already in the mailbox, or undoes
such a run. Only the additive actions are applied (labels, flags, important):
`skipInbox` and `archive` describe where mail lands on arrival and are not
applied to history, and `skippedActions` names them. It never
re-applies a label the person corrected, never downgrades a hand-applied
label, and running it twice changes nothing the second time. At most 1000
messages are changed per call. A rule that files into an area also removes the
other areas' desk and setup placement labels (never a person's or another
rule's), and reports what it did in `areaFiling`.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `ruleId` | Id | yes | The rule. It must exist, be enabled, and not be bound to a `kind` (such a rule applies to new mail only). |
| `limit` | UnsignedInt | no | Lowers the scan bound; as in `Rule/preview`. |
| `undo` | Boolean | no | Removes the labels this rule applied to `messageIds`, recording no corrections. |
| `messageIds` | Id[] | with `undo` | The messages to undo, as returned by the apply. |
| `restoreAreaLabels` | Map of message id to `{labelId, appliedBy}[]` | no | With `undo`: the `removedAreaLabels` of the apply being undone, put back. Only labels that are some area's own with a desk or setup attribution are restored; anything else is ignored. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId`, `ruleId` | Id | |
| `matched` | UnsignedInt | Scanned messages the conditions match. |
| `changed` | UnsignedInt | Messages actually altered. |
| `alreadyDone` | UnsignedInt | Matched messages the rule would change nothing about. |
| `skippedCorrected` | UnsignedInt | Matched messages the person corrected; left alone. |
| `skippedActions` | String[] | The rule's actions a backfill does not perform. |
| `messageIds` | Id[] | The messages this call changed; the argument to an undo. |
| `truncated` | Boolean | More mail matched than one call changes. |
| `remaining` | UnsignedInt | How many were left. |
| `scanned`, `total`, `complete` | | The window, as in `Rule/preview`. |
| `undone` | UnsignedInt | With `undo`: messages labels were taken off. |
| `areaFiling` | AreaFiling or null | For an area-filing rule. |
| `removedAreaLabels` | Map of message id to `{labelId, appliedBy}[]` | The area labels taken off, for `restoreAreaLabels`. |

**Errors**: `invalidArguments` (`ruleId` does not parse; no such rule; the rule
is turned off; the rule is bound to a kind), `accountNotFound`, `serverFail`
(also when the server holds no message bytes and the rule tests recipients or
headers). With `undo` and no `messageIds` it returns zero counts.

Example request:

```json
["Rule/apply", { "ruleId": "01JEXAMPLERULE00000000000B" }, "c1"]
```

Example response:

```json
["Rule/apply", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "ruleId": "01JEXAMPLERULE00000000000B",
  "matched": 8, "changed": 8, "alreadyDone": 0, "skippedCorrected": 0,
  "skippedActions": ["skipInbox"], "messageIds": ["01JEXAMPLEMESSAGE000000000"],
  "truncated": false, "remaining": 0, "scanned": 120, "total": 120, "complete": true,
  "undone": 0, "areaFiling": null, "removedAreaLabels": {}
}, "c1"]
```

Session-only for API keys (`forbidden`); app devices may call it.

### Email/dismissCategory

Closes a message's open "which category?" questions without filing it: removes
its open label suggestions and records that the message is not to be asked
about again. It is **not** a rejection signal for any label. With `undo` the
dismissal is reversed and the message returns to the queue (suggestions the
dismissal deleted are not restored).

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | |
| `ids` | Id[] | yes | The messages, at most 500 (more is `requestTooLarge`). |
| `undo` | Boolean | no | Reverse a dismissal instead of making one. |

**Response**: `accountId`, `dismissed` (Id[]: the messages something actually
changed for, or under `undo`, restored; a message already dismissed is not an
error and is not listed), `notFound` (String[]: ids that do not parse or are not
the person's messages).

**Errors**: `invalidArguments`, `accountNotFound`, `requestTooLarge`
(more than 500 ids), `serverFail`.

Example request:

```json
["Email/dismissCategory", { "ids": ["01JEXAMPLEMESSAGE000000000"] }, "c1"]
```

Example response:

```json
["Email/dismissCategory", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "dismissed": ["01JEXAMPLEMESSAGE000000000"],
  "notFound": []
}, "c1"]
```

## Objects

### Rule

| Property | Type | Description |
|---|---|---|
| `id` | Id | |
| `name` | String | Unique per person. |
| `priority` | Integer | Evaluation order; default 100 on create. |
| `conditions` | Condition | The condition tree. |
| `actions` | Action[] | What a match does. |
| `enabled` | Boolean | |
| `systemSuggested` | Boolean | The rule came from a suggestion rather than being typed. |
| `kind` | String or null | The message kind the rule is bound to; `null` means any. |
| `corrections` | UnsignedInt | How many messages the person took this rule's label off. Server-set, read-only. |

### Condition

A node is **either** a group with exactly one of `all` or `any` (each a
Condition[], nestable), **or** a leaf with `field`, `op`, and (per operator)
`value` and `header`:

| Property | Type | Description |
|---|---|---|
| `all` / `any` | Condition[] | A group: all, or any, of the children match. Not both, and not mixed with a leaf. |
| `field` | String | See Vocabularies. |
| `op` | String | See Vocabularies. |
| `value` | String | Required for `equals`, `contains` and `matches`. A `matches` pattern is a Go (RE2) regular expression of at most 512 bytes. |
| `header` | String | The header name; required when `field` is `header`. |

### Action

| Property | Type | Description |
|---|---|---|
| `type` | String | See Vocabularies. |
| `label` | String | The label id (or keyword atom): required for `addLabel` and `suggestLabel`. |
| `evidence` | UnsignedInt | `suggestLabel` only: how many of the person's own filings backed it when induced. Advisory and not validated. |

(An `Action` also has a `mailbox` property, reserved for the unsupported
`moveToMailbox`.)

### AreaFiling

Counts per outcome of filing the processed mail into an area; the counts sum to
the matched total. `areaId`, `labelId`, `move` (would be, or was, moved),
`alreadyThere`, `contestedByUser` (left where the person filed it),
`contestedByRule` (another rule filed it elsewhere), `contestedOther` (something
else routes it elsewhere).

## Vocabularies

Clients must tolerate unknown values.

- Condition `field`: `from`, `fromDomain`, `to` (any To or Cc address),
  `subject`, `alias` (the address the message was delivered to), `listId`,
  `listUnsubscribe`, `header`.
- Condition `op`: `equals` (case-insensitive), `contains` (case-insensitive),
  `matches` (RE2 regular expression), `exists`.
- Action `type` accepted on save: `addLabel`, `suggestLabel`, `markPriority`
  (sets `$important`), `flag`, `skipInbox`, `archive` (a synonym of
  `skipInbox`), `stop`. `moveToMailbox` and `junk` are recognised but refused on
  save.
- `kind`: `personal`, `transactional`, `promotional`, `notification`, `list`,
  `automated`, `unknown`.
