---
urn: urn:mailroom:outofoffice
stability: stable
revision: 1
---
# Out-of-office reply (`urn:mailroom:outofoffice`)

An automatic reply, run by the person's mail provider (as a Sieve script) so it
keeps working when Mailroom is not running. There is **one OutOfOffice object
per mail account**, and its `id` is the account's id. This is not RFC 8621's
VacationResponse, which is one per JMAP account: a login can hold several mail
accounts, and each provider runs its own reply.

`OutOfOffice/set` writes to the provider first and saves only what the provider
accepted. The object exists for every account, so it can be updated but neither
created nor destroyed.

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
"urn:mailroom:outofoffice": { "revision": 1, "stability": "stable" }
```

## Methods

All three answer `serverFail` ("out of office is not configured on this
server") when the server was started without the out-of-office service.

### OutOfOffice/get

Reads the stored out-of-office objects (nothing is sent to the provider).

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's own account id; any other value is `accountNotFound`. |
| `ids` | Id[] or null | no | The mail account ids to read. `null` or absent returns every account's object. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `state` | String | The OutOfOffice state string. |
| `list` | OutOfOffice[] | The objects found. |
| `notFound` | String[] | Ids that are not one of the person's mail accounts (including ids that do not parse). |

**Errors**: `invalidArguments` (arguments do not parse), `accountNotFound`,
`serverFail`, `forbidden` (see below).

**Who may call it.** A person, and a first-party app device. An API key may not
(not opened to keys in this release): `forbidden`.

Example request:

```json
["OutOfOffice/get", { "ids": null }, "c1"]
```

Example response:

```json
["OutOfOffice/get", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "state": "s7",
  "list": [{
    "id": "01JEXAMPLEMAILACCT00000000",
    "accountName": "you@example.com",
    "isEnabled": false,
    "fromDate": null,
    "toDate": null,
    "subject": "Out of office",
    "textBody": "",
    "replyDays": 7,
    "fromAddress": "you@example.com",
    "contactsOnly": false,
    "addresses": ["you@example.com"],
    "isSupported": true,
    "serverState": "off",
    "serverDetail": "",
    "checkedAt": null,
    "contactsIncluded": null,
    "contactsTotal": null,
    "maxContacts": 2000
  }],
  "notFound": []
}, "c1"]
```

### OutOfOffice/set

Updates the reply for one or more accounts. `create` and `destroy` are refused.
Each update is the **whole form**: all of `isEnabled`, `subject`, `textBody`,
`replyDays`, `fromAddress` and `contactsOnly` are required, plus `fromDate` and
`toDate` (UTCDate or `null`; the code treats an absent date as `null`). The
server writes the provider's script first, and saves only what the provider
accepted. Turning the reply on while another Sieve script is active on the
provider is refused with a sentence naming the script.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's own account id. |
| `ifInState` | String | no | If given and not the current state, the call fails with `stateMismatch`. |
| `create` | Map | no | Every entry is refused (`forbidden`). |
| `update` | Map of Id to patch | no | The patch properties are listed above. A reply interval of `0` is treated as 7. |
| `destroy` | Id[] | no | Every id is refused (`forbidden`). |

**Response**: the standard RFC 8620 `/set` response: `accountId`, `oldState`,
`newState`, `created` (always empty), `updated` (id to the full OutOfOffice
object), `destroyed` (always empty), `notCreated`, `notUpdated`,
`notDestroyed`.

**Method errors**: `invalidArguments`, `accountNotFound`, `stateMismatch`,
`serverFail`, `forbidden` (key), `browserRequired` (app device).

**Set errors**

| Type | When |
|---|---|
| `forbidden` | On `create`/`destroy` (the object always exists; turn it off instead). On update: another Sieve script is active on the provider, the provider has no ManageSieve service or did not accept the change, or could not be reached. Nothing is saved. The description says which. |
| `notFound` | The id does not parse or is not one of the person's mail accounts. |
| `invalidProperties` | The patch is not an object, a required property is missing or has the wrong type, a date is not a UTCDate or null, the reply interval is outside 1 to 30 days, `fromDate` is not before `toDate`, the subject is longer than 998 bytes, `fromAddress` is not one of the account's addresses, the reply is switched on with an empty body or with a last day already passed, or contacts-only is on with nobody to reply to. |
| `overQuota` | The reply is too large for the mail server's script limit. |

**Who may call it.** A person only. API keys may not (it sends mail outside
`EmailSubmission/set`, where the send limits and approvals live) and app devices
may not (it would outlive the device); they get `forbidden` and
`browserRequired`.

Example request:

```json
["OutOfOffice/set", {
  "update": {
    "01JEXAMPLEMAILACCT00000000": {
      "isEnabled": true,
      "fromDate": "2026-12-20T00:00:00Z",
      "toDate": "2027-01-03T00:00:00Z",
      "subject": "Out of office",
      "textBody": "I am away until the new year.",
      "replyDays": 7,
      "fromAddress": "you@example.com",
      "contactsOnly": false
    }
  }
}, "c1"]
```

Example response:

```json
["OutOfOffice/set", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "oldState": "s7",
  "newState": "s8",
  "created": {},
  "updated": { "01JEXAMPLEMAILACCT00000000": { "id": "01JEXAMPLEMAILACCT00000000", "isEnabled": true, "serverState": "active" } },
  "destroyed": [],
  "notCreated": {},
  "notUpdated": {},
  "notDestroyed": {}
}, "c1"]
```

(`updated` shows the full object; abbreviated here.)

### OutOfOffice/check

Asks each provider what it holds now and records it, which is how drift is
shown. Same arguments and response as `OutOfOffice/get`, except that **`ids` is
required**: asking every provider is not a side effect a client gets by leaving
`ids` out (`invalidArguments` otherwise). The returned objects carry the fresh
`serverState`, `serverDetail` and `checkedAt`.

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`, `forbidden`.

**Who may call it.** A person and a first-party app device; an API key may not.

Example request:

```json
["OutOfOffice/check", { "ids": ["01JEXAMPLEMAILACCT00000000"] }, "c1"]
```

Example response:

```json
["OutOfOffice/check", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "state": "s8",
  "list": [{ "id": "01JEXAMPLEMAILACCT00000000", "serverState": "active", "serverDetail": "", "checkedAt": "2026-12-10T09:00:00Z" }],
  "notFound": []
}, "c1"]
```

(The object is abbreviated here.)

## Objects

### OutOfOffice

| Property | Type | Description |
|---|---|---|
| `id` | Id | The mail account's id. |
| `accountName` | String | The account's display name. |
| `isEnabled` | Boolean | Whether the reply is on. |
| `fromDate` | UTCDate or null | First day. |
| `toDate` | UTCDate or null | The last day; the reply stops then. |
| `subject` | String | The reply's subject. |
| `textBody` | String | The reply's text. |
| `replyDays` | UnsignedInt | How often the same sender gets the reply again, in days (1 to 30). |
| `fromAddress` | String | The address the reply comes from; one of `addresses`. |
| `contactsOnly` | Boolean | Reply only to people the person has written to. |
| `addresses` | String[] | The account's own fixed addresses. The reply goes only to mail that names one of them in To or Cc. |
| `isSupported` | Boolean | False when the provider has no ManageSieve service, so a reply cannot be set there. |
| `unsupportedReason` | String | Present only when `isSupported` is false. |
| `serverState` | String | What the last look at the provider found. |
| `serverDetail` | String | A sentence about it (empty when nothing to say). |
| `checkedAt` | UTCDate or null | When it was last looked at. |
| `contactsIncluded` | UnsignedInt or null | With contacts-only on: how many contacts the script names. Null otherwise. |
| `contactsTotal` | UnsignedInt or null | Of how many contacts in all. |
| `maxContacts` | UnsignedInt | The bound on a contacts-only list. |

## Vocabularies

Clients must tolerate unknown values.

- `serverState`: `"off"` (nothing of ours installed; expected when disabled),
  `"active"`, `"displaced"` (ours is installed but another script is active),
  `"missing"` (installed by us and now gone or inactive), `"modified"` (ours is
  active but its body is not what we installed), `"error"` (the provider could
  not be asked). The code's comment lists these six for this object.
