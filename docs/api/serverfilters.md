---
urn: urn:mailroom:serverfilters
stability: experimental
revision: 1
---
# Mail server rules (`urn:mailroom:serverfilters`)

Rules that run on the person's mail provider when mail is delivered (compiled
into a Sieve script), so they work even when Mailroom is not running. They move
mail to a folder, mark it read, flag it, or stop further rules. This
capability is **experimental**: it may change incompatibly in a MINOR release,
with a changelog entry.

There is **one ServerFilters object per mail account**, and its `id` is the
account's id (as for `urn:mailroom:outofoffice`). The object holds the account's
whole **ordered** rule list; `ServerFilters/set` replaces the list as a whole.
The rules share one Sieve script, named `mailroom`, with the out-of-office
reply. The object exists for every account: it can be updated, not created or
destroyed (update it with an empty list to remove every rule).

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |

## Capability object

The closed vocabularies and the bounds, so an editor need not hard-code them.

| Property | Type | Description |
|---|---|---|
| `fields` | String[] | The condition fields: `from`, `toCc`, `subject`, `listId`, `header`. |
| `operators` | String[] | The condition operators: `contains`, `is`, `endsWith`. |
| `matches` | String[] | How conditions combine: `all`, `any`. |
| `actions` | String[] | The action types: `move`, `markRead`, `flag`, `stop`. |
| `maxFilters` | UnsignedInt | Most rules per account (100). |
| `maxConditions` | UnsignedInt | Most conditions per rule (10). |
| `maxValueLen` | UnsignedInt | Most characters in one condition value (500). |
| `maxHeaderLen` | UnsignedInt | Most characters in a named header (100). |
| `maxNameLen` | UnsignedInt | Most characters in a rule's name (100). |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"experimental"`. |

```json
"urn:mailroom:serverfilters": {
  "fields": ["from", "toCc", "subject", "listId", "header"],
  "operators": ["contains", "is", "endsWith"],
  "matches": ["all", "any"],
  "actions": ["move", "markRead", "flag", "stop"],
  "maxFilters": 100, "maxConditions": 10, "maxValueLen": 500, "maxHeaderLen": 100, "maxNameLen": 100,
  "revision": 1, "stability": "experimental"
}
```

## Methods

All three answer `serverFail` ("server filters are not configured on this <!-- wording-ok: quotes the server's error text -->
server") when the server was started without the service.

### ServerFilters/get

Reads the stored rule lists (nothing is sent to the provider).

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's own account id; any other value is `accountNotFound`. |
| `ids` | Id[] or null | no | The mail account ids to read. `null` or absent returns every account's object. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `state` | String | The ServerFilters state string. |
| `list` | ServerFilters[] | The objects found. |
| `notFound` | String[] | Ids that are not one of the person's mail accounts (including ids that do not parse). |

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`, `forbidden`
(an API key).

**Who may call it.** A person and a first-party app device. An API key may not
(not opened to keys in this release).

Example request:

```json
["ServerFilters/get", { "ids": ["01JEXAMPLEMAILACCT00000000"] }, "c1"]
```

Example response:

```json
["ServerFilters/get", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "state": "s3",
  "list": [{
    "id": "01JEXAMPLEMAILACCT00000000",
    "accountName": "you@example.com",
    "filters": [{
      "id": "01JEXAMPLEFILTER000000000A",
      "name": "Newsletters",
      "isEnabled": true,
      "match": "all",
      "conditions": [{ "field": "from", "headerName": "", "op": "endsWith", "value": "@news.example.net" }],
      "actions": [{ "type": "move", "mailboxId": "01JEXAMPLEMAILBOX0000000A" }, { "type": "markRead" }],
      "needsFolder": false
    }],
    "isSupported": true,
    "serverState": "active",
    "serverDetail": "",
    "checkedAt": "2026-12-10T09:00:00Z",
    "legacyScriptKept": false,
    "script": "require [\"fileinto\"];\n..."
  }],
  "notFound": []
}, "c1"]
```

### ServerFilters/set

Replaces the rule list of one or more accounts. `create` and `destroy` are
refused. The server writes the script to the provider **first** and saves only
what the provider accepted, with one exception: when **another script is active**
on the provider, nothing is written there but the list **is** saved, and the
object comes back as an `updated` entry with `serverState` `"not_on_server"` and
`serverDetail` naming the script, so nothing the person typed is lost. Every
other failure is a `notUpdated` and saves nothing.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's own account id. |
| `ifInState` | String | no | If given and not the current state, the call fails with `stateMismatch`. |
| `create` | Map | no | Every entry is refused (`forbidden`). |
| `update` | Map of Id to patch | no | The patch is `{ "filters": FilterInput[] }`: the whole list, in order. `filters` is required. |
| `destroy` | Id[] | no | Every id is refused (`forbidden`). |

**FilterInput**

| Name | Type | Required | Description |
|---|---|---|---|
| `id` | Id | no | An existing rule's id; one that does not parse is treated as new. |
| `name` | String | no | The rule's name: at most `maxNameLen` characters, one line. |
| `isEnabled` | Boolean | yes | Every rule needs it. |
| `match` | String | yes | `"all"` or `"any"`; anything else (including absent) is `invalidProperties`. |
| `conditions` | Condition[] | yes | 1 to `maxConditions` entries: `field`, `headerName` (only for field `header`), `op`, `value`. |
| `actions` | Action[] | yes | At least one, no type twice: `type`, and `mailboxId` (required for `move`, refused for the others). |

The server validates names, counts and values itself and answers
`invalidProperties` with its own sentence; words it does not know (for example
`discard`, `redirect`, `reject`) are passed through so that sentence, not a
generic parse failure, is what the person reads. A `mailboxId` that is not an
id is `invalidProperties` ("mailboxId is not a mailbox id").

**Response**: the standard RFC 8620 `/set` response: `accountId`, `oldState`,
`newState`, `created` (always empty), `updated` (id to the full ServerFilters
object), `destroyed` (always empty), `notCreated`, `notUpdated`, `notDestroyed`.

**Method errors**: `invalidArguments`, `accountNotFound`, `stateMismatch`,
`serverFail`, `forbidden` (key), `browserRequired` (app device).

**Set errors**

| Type | When |
|---|---|
| `forbidden` | On `create`/`destroy`. On update: the provider has no ManageSieve service, lacks a Sieve extension the rules need, did not accept the change, or could not be reached. Nothing is saved. |
| `notFound` | The id does not parse or is not one of the person's mail accounts. |
| `invalidProperties` | The patch is not an object, `filters` is missing, a rule lacks `isEnabled`, or the rule list fails validation. |
| `overQuota` | The rules, or the combined script, are too large for the mail server's script limit. |

**Who may call it.** A person only. API keys may not (mail server rules run at
delivery on the mail server, outside Mailroom's safeguards; a person decides
them) and app devices may not (a standing rule would outlive the device); they
get `forbidden` and `browserRequired`.

Example request:

```json
["ServerFilters/set", {
  "update": {
    "01JEXAMPLEMAILACCT00000000": {
      "filters": [{
        "name": "Newsletters",
        "isEnabled": true,
        "match": "all",
        "conditions": [{ "field": "from", "op": "endsWith", "value": "@news.example.net" }],
        "actions": [{ "type": "move", "mailboxId": "01JEXAMPLEMAILBOX0000000A" }]
      }]
    }
  }
}, "c1"]
```

Example response:

```json
["ServerFilters/set", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "oldState": "s3",
  "newState": "s4",
  "created": {},
  "updated": { "01JEXAMPLEMAILACCT00000000": { "id": "01JEXAMPLEMAILACCT00000000", "serverState": "active" } },
  "destroyed": [],
  "notCreated": {},
  "notUpdated": {},
  "notDestroyed": {}
}, "c1"]
```

(`updated` shows the full object; abbreviated here.)

### ServerFilters/check

Asks each provider what it holds now and records it (drift: `displaced`,
`missing`, `modified`), as `OutOfOffice/check` does. Same arguments and response
as `ServerFilters/get`, except that **`ids` is required** (`invalidArguments`
otherwise). **Errors**: `invalidArguments`, `accountNotFound`, `serverFail`,
`forbidden`. **Who may call it.** A person and a first-party app device; an API
key may not.

Example request:

```json
["ServerFilters/check", { "ids": ["01JEXAMPLEMAILACCT00000000"] }, "c1"]
```

Example response:

```json
["ServerFilters/check", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "state": "s4",
  "list": [{ "id": "01JEXAMPLEMAILACCT00000000", "serverState": "modified", "serverDetail": "The script on the server was edited.", "checkedAt": "2026-12-10T09:05:00Z" }],
  "notFound": []
}, "c1"]
```

(The object is abbreviated here.)

## Objects

### ServerFilters

| Property | Type | Description |
|---|---|---|
| `id` | Id | The mail account's id. |
| `accountName` | String | The account's display name. |
| `filters` | Filter[] | The ordered list. |
| `isSupported` | Boolean | False when the provider has no ManageSieve service. |
| `unsupportedReason` | String | Present only when `isSupported` is false. |
| `serverState` | String | What the last look at the provider found (see Vocabularies). |
| `serverDetail` | String | A sentence about it. |
| `checkedAt` | UTCDate or null | When it was last looked at. |
| `legacyScriptKept` | Boolean | The old out-of-office script was edited outside Mailroom, so it was left on the server, inactive. |
| `script` | String | The Sieve the rules render to, read-only. The out-of-office reply's block, if any, goes before it in the real script. |

### Filter

| Property | Type | Description |
|---|---|---|
| `id` | Id | The rule's id. |
| `name` | String | Its name. |
| `isEnabled` | Boolean | Whether it is in the script. |
| `match` | String | `"all"` or `"any"`. |
| `conditions` | Condition[] | `field`, `headerName` (the named header for field `header`, else empty), `op`, `value`. |
| `actions` | Action[] | `type`, and `mailboxId` (Id) present only on `move`. |
| `needsFolder` | Boolean | The folder it moves mail to was deleted or renamed: the rule is kept but is not in the script until saved again with a folder. |

## Vocabularies

Clients must tolerate unknown values. The capability object lists the current
values of condition `field`, `op`, `match` and action `type`, which are closed
for this revision; read them from the session.

- `serverState`: `"off"`, `"active"`, `"displaced"`, `"missing"`,
  `"modified"`, `"error"`, `"not_on_server"` (the list is saved in Mailroom but
  the server refused it because another script is active).
