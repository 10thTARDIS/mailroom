---
urn: urn:mailroom:triage
stability: stable
revision: 1
---
# Triage (`urn:mailroom:triage`)

The priority model's controls. Mailroom scores each message's importance (the
read-only `priorityScore`, `isImportant` and `explanation` properties of
`Email`, which ride on `Email/get` and are not described further here). This
capability adds the methods around that model: read which model version is
active, reset or roll it back, tell it that a message was important or not, and
tell it that a person opened a message.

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
"urn:mailroom:triage": { "revision": 1, "stability": "stable" }
```

## Methods

None of these methods reads `accountId`; the account is always the caller's. `Triage/get` and `Triage/set` ignore their arguments' `accountId` entirely. A method may also fail with `invalidArguments` (malformed arguments) and `serverFail`.

### Triage/get

Returns the priority model's versions and which one is active.

**Arguments:** none are read.

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The caller's account id. |
| `activeVersion` | Int | The active model version number; `0` when no version is active. |
| `versions` | TriageVersion[] | Every stored version (see Objects), in the registry's order. |

**Errors:** `serverFail` when the model registry is not configured (description `triage model registry is not configured`) or the registry fails.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused (`forbidden`).

```json
["Triage/get", {}, "g1"]
```
```json
["Triage/get", { "accountId": "01J0EXAMPLEUSER000000000A", "activeVersion": 2,
  "versions": [ { "version": 1, "active": false, "createdAt": "2030-01-01T09:00:00Z", "parentVersion": null },
                { "version": 2, "active": true, "createdAt": "2030-01-08T09:00:00Z", "parentVersion": 1 } ] }, "g1"]
```

### Triage/set

The safety valve: discard the learned priority model (reset), or make an earlier version active again (roll back). Exactly one of the two arguments is required.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `reset` | Boolean | one of the two | `true` resets the model to its starting point. |
| `rollbackTo` | Int | one of the two | The version number to make active. |

**Response:** the same object as `Triage/get`, after the change.

**Errors:** `invalidArguments` when both or neither of `reset: true` and `rollbackTo` is given, or when `rollbackTo` names no version (description `no such model version to roll back to`); `serverFail` (registry not configured, or a registry failure).

**Who may call it:** a person in a browser; a first-party app device. An API key is refused (`forbidden`: resetting or rolling back the model is a person's decision).

```json
["Triage/set", { "rollbackTo": 1 }, "s1"]
```
```json
["Triage/set", { "accountId": "01J0EXAMPLEUSER000000000A", "activeVersion": 1,
  "versions": [ { "version": 1, "active": true, "createdAt": "2030-01-01T09:00:00Z", "parentVersion": null } ] }, "s1"]
```

### Triage/correct

One-click importance correction: tells the model, and the user's desk, that messages are important or not. Each message gets a feedback event and is placed above (`important`) or below (`notImportant`) the desk's line. Failures are per message; the method itself succeeds.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `corrections` | Id[String] | no | Email id to `"important"` or `"notImportant"`. At most 1000 entries. An absent or empty map returns an empty result. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The caller's account id. |
| `corrected` | Id[] | Messages that were corrected. |
| `notCorrected` | Id[String] | Email id to a reason: `notFound` (not a valid id, or no such message), `invalidArguments` (an unknown correction value), `serverFail` (the feedback or placement write failed). |

**Errors:** `invalidArguments` when more than 1000 corrections are sent; `serverFail`. No `accountNotFound` check is made.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused (`forbidden`).

```json
["Triage/correct", { "corrections": { "01J0EXAMPLEMSG000000000001": "important", "01J0EXAMPLEMSG000000000002": "maybe" } }, "k1"]
```
```json
["Triage/correct", { "accountId": "01J0EXAMPLEUSER000000000A", "corrected": ["01J0EXAMPLEMSG000000000001"],
  "notCorrected": { "01J0EXAMPLEMSG000000000002": "invalidArguments" } }, "k1"]
```

### Triage/open

Records that a person opened these messages, as feedback for the model. It exists so that reading by a person trains the model while an agent's reads do not.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `emailIds` | Id[] | no | The messages opened. At most 50. Absent or empty returns an empty result. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The caller's account id. |
| `opened` | Id[] | Messages recorded. |
| `notOpened` | Id[String] | Email id to `notFound` (not a valid id, or no such message). |

**Errors:** `invalidArguments` when more than 50 ids are sent; `forbidden` for an API key; `serverFail`.

**Who may call it:** a person in a browser; a first-party app device. An API key is refused (`forbidden`).

```json
["Triage/open", { "emailIds": ["01J0EXAMPLEMSG000000000001"] }, "p1"]
```
```json
["Triage/open", { "accountId": "01J0EXAMPLEUSER000000000A", "opened": ["01J0EXAMPLEMSG000000000001"], "notOpened": {} }, "p1"]
```

## Objects

### TriageVersion

| Property | Type | Server-set | Description |
|---|---|---|---|
| `version` | Int | yes | The version number. |
| `active` | Boolean | yes | Whether this version is the one in use. |
| `createdAt` | UTCDate | yes | When the version was created. |
| `parentVersion` | Int or null | yes | The version number this one was derived from; `null` for a root, or when the parent is not in the list. |

## Vocabularies

`corrections` values: `important`, `notImportant`. Any other value is reported per message as `notCorrected` with `invalidArguments`. Clients must tolerate unknown values in `notCorrected` reasons.
