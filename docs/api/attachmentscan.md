---
urn: urn:mailroom:attachmentscan
stability: stable
revision: 1
---
# Attachment quarantine (`urn:mailroom:attachmentscan`)

When the operator has configured a virus scanner, the server records a verdict
for every attachment part and refuses to serve a part that is flagged, or that
could not be checked, until the person releases it. This capability adds the
`attachmentScan` property to `Email` (the verdict and the release, per part) and
the method that releases a quarantined attachment, or takes the release back.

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
"urn:mailroom:attachmentscan": { "revision": 1, "stability": "stable" }
```

## Methods

### Email/releaseAttachment

Releases an attachment from quarantine, or (with `revoke`) revokes an earlier
release and puts the gate back. **The decision is about the part's content, not
one row:** it covers every copy of those bytes the person holds, including
copies that arrive later. The response lists every message it touched, which may
be more than the one named.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's own account id; absent or empty means the same. Any other value is `accountNotFound`. |
| `id` | Id | yes | The Email holding the part. |
| `partId` | String | yes | The part to release, as in `attachmentScan.parts`. |
| `revoke` | Boolean | no | When true, undoes a release instead of making one. Default false. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `newState` | String | The Email state after the change. |
| `released` | Boolean | `true` after a release, `false` after a revoke. |
| `affectedEmailIds` | Id[] | Every message the decision changed. |

**Errors**

| Type | When |
|---|---|
| `invalidArguments` | The arguments do not parse; `id` is not an id; `partId` is empty; no projected attachment at `partId`; the part has no recorded content (revoke), or has not been scanned so its content cannot be released. |
| `accountNotFound` | `accountId` is not the caller's. |
| `serverFail` | A store error. |
| `forbidden` | An API key called it. |
| `browserRequired` | An app device called it. |

**Who may call it.** A person in the browser session only. API keys may not
(session-only: releasing a quarantined attachment is a person's decision) and
first-party app devices may not (it bypasses a safeguard).

Example request:

```json
["Email/releaseAttachment", {
  "id": "01JEXAMPLEMESSAGE000000000",
  "partId": "2"
}, "c1"]
```

Example response:

```json
["Email/releaseAttachment", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "newState": "s43",
  "released": true,
  "affectedEmailIds": ["01JEXAMPLEMESSAGE000000000", "01JEXAMPLEOTHERCOPY0000000"]
}, "c1"]
```

## Objects

### Email.attachmentScan

A property of `Email`, read through `Email/get` by name (it comes from the
database, so a list view can carry it without reading any message). It is
`null` when nothing is projected for the message (no attachment parts, or a
message ingested before scanning existed). **`null` is not an all-clear.**

| Property | Type | Description |
|---|---|---|
| `parts` | Map of String to AttachmentScanPart | Keyed by `partId`, for every attachment part, including inline images. |
| `quarantined` | String[] | The `partId`s the server **will refuse to serve**. The same rule the download gate uses, so a client can rely on it. |

**AttachmentScanPart**

| Property | Type | Description |
|---|---|---|
| `state` | String | The stored verdict (see Vocabularies). |
| `released` | Boolean | The person released this content. Reported even when the verdict is `clean`. |
| `releasedAt` | UTCDate or null | When the person released it; changes only on a release or revoke, never on a re-scan. |

Verdict age and signature-database version are deliberately not part of the
object; the account-health report carries them. A client should never present
`clean` as a reassurance by itself.

## Vocabularies

Clients must tolerate unknown values.

- `state`: `"unscanned"` (no scanner configured, or none has reached the part;
  does not block), `"clean"`, `"flagged"` (blocks), `"unknown"` (the part could
  not be checked, for example too large, encrypted or the scanner unavailable;
  blocks exactly as `flagged` does). A part is blocked when its state is
  `flagged` or `unknown` and it is not released.
