---
urn: urn:mailroom:organize
stability: stable
revision: 1
---
# Organize (`urn:mailroom:organize`)

Local-first organisation: pinning and snoozing messages (the `isPinned`,
`pinnedAt`, `isSnoozed` and `snoozedUntil` properties of `Email`, and an
`isSnoozed` filter on `Email/query`), and muting a thread (the `isMuted`
property of `Thread`). RFC 8621 defines no `Thread/set`, so the one method this
capability gates is `Thread/set`, which sets the mute. The `Email` properties
ride on `Email/get` and `Email/set`, which the mail capability gates; this page
does not describe them further because the code names no property list for them
here.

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
"urn:mailroom:organize": { "revision": 1, "stability": "stable" }
```

## Methods

### Thread/set

Mutes or unmutes threads. Update only: threads are derived from their messages, so `create` and `destroy` are refused per object. The only settable property is `isMuted`. A mismatched `ifInState` refuses the whole call with `stateMismatch`, before anything changes.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id; another id fails with `accountNotFound`. |
| `ifInState` | String | no | The Thread state the client last saw. A mismatch is `stateMismatch`, and nothing is applied. |
| `create` | Id[object] | no | Always rejected. |
| `update` | Id[PatchObject] | no | Thread id to a patch of exactly `{ "isMuted": <Boolean> }`. |
| `destroy` | Id[] | no | Always rejected. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `oldState`, `newState` | String | The Thread state before and after. |
| `created` | Id[object] | Always empty. |
| `updated` | Id[null] | Updated thread ids; the value is always `null`. |
| `destroyed` | Id[] | Always empty. |
| `notCreated`, `notUpdated`, `notDestroyed` | Id[SetError] | Per-object failures. |

**Errors.** Method errors: `accountNotFound`, `invalidArguments` (malformed arguments), `serverFail`. Set errors:

| Type | When |
|---|---|
| `forbidden` | Any create or destroy. |
| `notFound` | The id is not a valid id, or names no thread of the caller. |
| `invalidProperties` | The patch has a property other than `isMuted`, or `isMuted` is not a Boolean. |
| `invalidPatch` | The patch is not a JSON object, or has no `isMuted`. |

**Who may call it:** a person in a browser; a first-party app device. An API key is refused (`forbidden`).

```json
["Thread/set", { "accountId": "01J0EXAMPLEUSER000000000A",
  "update": { "01J0EXAMPLETHREAD0000001": { "isMuted": true } } }, "o1"]
```
```json
["Thread/set", { "accountId": "01J0EXAMPLEUSER000000000A", "oldState": "s:90", "newState": "s:91",
  "created": {}, "updated": { "01J0EXAMPLETHREAD0000001": null }, "destroyed": [],
  "notCreated": {}, "notUpdated": {}, "notDestroyed": {} }, "o1"]
```

## Objects

### Thread (extension property)

`Thread/get` itself belongs to the mail capability; it returns this extra property on every thread.

| Property | Type | Server-set | Description |
|---|---|---|---|
| `isMuted` | Boolean | no | Whether the user asked to stop surfacing the thread. Set with `Thread/set`. |

## Vocabularies

None.
