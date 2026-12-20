---
urn: urn:mailroom:compose
stability: stable
revision: 2
---
# Compose extensions (`urn:mailroom:compose`)

Mailroom's additions around writing and sending mail: derived-alias properties
on `Email` (`deliveredTo`, `identityId`), extension properties and filters on
identities and submissions (for example the `inOutbox` filter of
`EmailSubmission/query`), and the outbound daily send meter. Of these, only the
meter is a method gated by this capability; the properties and filters ride on
RFC 8621 methods, which this page does not describe (the code names no property
list here).

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |
| 2 | 2.1.0 | Read receipts: `requestReceipt` on an `Email` create, and the read-only `Email` properties `receiptRequest` and `receipts`. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

It carries no other property.

```json
"urn:mailroom:compose": { "revision": 2, "stability": "stable" }
```

## Methods

### EmailSubmission/getSendQuota

Reports, for each connected mail account, how many messages were sent today against the daily outbound cap, and when the count resets. It is read-only. The day is a UTC day, and every entry shares the same reset instant (the next UTC midnight).

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's account id; another id fails with `accountNotFound`. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `list` | SendQuota[] | One entry per mail account of the user. |
| `resetAt` | UTCDate | The next UTC midnight, when the per-account counts roll over. |

**Errors:** `accountNotFound`, `invalidArguments` (malformed arguments), `serverFail`.

**Who may call it:** a person in a browser; an API key with scope `mail:send`; a first-party app device.

```json
["EmailSubmission/getSendQuota", { "accountId": "01J0EXAMPLEUSER000000000A" }, "q1"]
```
```json
["EmailSubmission/getSendQuota", { "accountId": "01J0EXAMPLEUSER000000000A",
  "list": [ { "id": "01J0EXAMPLEMAILACCT000001", "name": "Personal", "sent": 12, "limit": 200,
    "remaining": 188, "resetAt": "2030-01-02T00:00:00Z" } ],
  "resetAt": "2030-01-02T00:00:00Z" }, "q1"]
```

## Read receipts (revision 2)

Read receipts use the standard `urn:ietf:params:jmap:mdn` capability (RFC 9007:
`MDN/send`, `MDN/parse`). Three Mailroom additions sit on the `Email` object.
Mailroom never sends a receipt on its own: `MDN/send` is the only way one leaves,
and it runs only when a person asks.

### `requestReceipt` (Email create)

A Boolean on an `Email` create (a draft). `true` adds
`Disposition-Notification-To:` naming the From address (RFC 8098). Absent or
`false`, the default, leaves the header out.

### `receiptRequest` (Email, read-only, opt-in by name)

`null` when the message asked for nothing, or is one the user sent. Otherwise an
object: `address` (String|null), `name` (String|null), `answerable` (Boolean) and
`problem` (String|null). `answerable` is `false`, with a `problem`, when the
request fails RFC 8098's checks (`multipleAddresses`, `invalidAddress`,
`returnPathMismatch`, `isReport`) or the message is junk, in the trash, or
already answered or declined (`$mdnsent`): `junk`, `trashed`, `answered`.
Reading it sends nothing.

### `receipts` (Email, read-only, opt-in by name)

For a message the user sent, the answers that came back, newest first (an empty
list when there are none). Each has `recipient`, `type` (`displayed`, `deleted`,
`dispatched`, `processed`, `denied`, `failed`), `reportedAt`, `actionMode`,
`emailId` and `blobId` (the MDN message, possibly `null`), and **`verified`**.
`verified` is `true` only when the receipt came from an address that was
authenticated and is one the message was sent to. A receipt that is not verified
is somebody's claim, and a client must show it as one.

## Objects

### SendQuota

An entry of `list`. Despite the JMAP convention it is not a stored object and has no state.

| Property | Type | Description |
|---|---|---|
| `id` | Id | The mail account's id. |
| `name` | String | The mail account's display name. |
| `sent` | Int | Messages sent today (UTC). |
| `limit` | Int | The daily cap. `0` means the account cannot send. |
| `remaining` | Int | `max(0, limit - sent)`. |
| `resetAt` | UTCDate | The next UTC midnight (same as the response's `resetAt`). |

## Vocabularies

None.
