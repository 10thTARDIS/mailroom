---
urn: urn:mailroom:compose
stability: stable
revision: 4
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
| 3 | 2.1.0 | Replies and forwards that keep the original exactly as it arrived: `quoteOf` on an `Email` create, and the read-only `Email` property `quoteOf`. |
| 4 | 2.5.0 | A draft that is made once: `idempotencyKey` on an `Email` create. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

It carries no other property.

```json
"urn:mailroom:compose": { "revision": 4, "stability": "stable" }
```

## Quoting the original: `quoteOf`

An `Email` create may name the message it replies to or forwards, and the **server** builds the quoted original into the body from that message's own stored bytes. The original never passes through the client.

| Property | Type | Description |
|---|---|---|
| `quoteOf.emailId` | Id | The message to quote. It must be the caller's own; another user's message is `notFound`. |
| `quoteOf.kind` | String | `"reply"` or `"forward"`. |
| `quoteOf.acceptPlain` | Boolean | Optional. The user's explicit choice to send the original as plain text when it could not be sent exactly as it arrived (see `quoteFallback` below). |
| `quoteOf.attribution` | String[] | Optional. The attribution line or lines (at most 8, 500 characters each), as plain text in the user's language. Without it the server writes an English one. |

The body the server stores and sends is, in order: the create's own HTML body (sanitized as for every draft), then a wrapper `<div data-mailroom-original="reply|forward">` holding the attribution and the original's HTML part (inside a `<blockquote>` for a reply). The original passes through the forwarded-original policy: the reader's element, attribute and CSS rules with remote pictures kept as written, and scripts, event handlers, `javascript:` and similar schemes, forms, frames, `<base>`, meta refresh and CSS expressions or `url()` removed. Pictures the original references with `cid:` are copied as inline parts, only when the part is a PNG, JPEG, GIF, WebP, AVIF or BMP whose bytes match its declared type (never SVG, never another type), and when several parts share a Content-ID the first in document order is the one copied. They are parts of the new message, with no client-side size cap. There is no cut of the original's text. The plain-text alternative is the create's text, then the original's own `text/plain` part (each line prefixed with `> ` for a reply), or the text rendering of its HTML when it has none.

The original sits in its own container, `<div class="mailroom-original-body" data-mailroom-body>`, after the attribution. The scope is the class (attribute selectors are unreliable in webmail); the sanitizers strip that class name from the user's HTML and from the original, and `data-mailroom-body` and `data-mailroom-original` are markers for resuming and checking only. Its `<style>` rules are rewritten so every selector (including those inside `@media` and `@supports`) starts at that container, and `html`, `body` and `:root` selectors become the container itself, so the original's styles cannot change the user's own text or the attribution.

The `data-mailroom-original` marker is written only by the server; it is removed from any HTML a client supplies. A client resumes a draft by splitting its HTML body at the marker.

Errors, as a per-object `notCreated` entry:

- `notFound`: the message does not exist or is not the caller's.
- `invalidProperties`: `kind` is not `reply` or `forward`, `emailId` is not an id, or the original is encrypted (the server never quotes an encrypted original).
- `tooLarge`: the original's HTML is over 2 MB, one of its stylesheets cannot be kept whole (over the filter's token limit, before or after its selectors are scoped), or the original, with its copied pictures and the create's own attachments, would exceed the maximum message size. The error text names Forward as attachment.
- `forbidden`: the caller is an API key. A key never quotes a message, whatever its scopes: the original's content would otherwise reach mail the key sends without the key being able to read it.

**Cost.** The prepared original is cached in memory, bounded by entries, bytes and age and keyed on the original's content, so the autosave of a draft being typed does not rebuild it.

**Verified before it is stored.** The server re-parses the assembled body the way a recipient's mail app will and checks that the original sits entirely inside its wrapper, after the user's own part. If the original's HTML does not pass, it is quoted as escaped plain text instead and the created object carries `quoteFallback: true`. The draft is saved, but `EmailSubmission/set` refuses to send it with `invalidEmail` ("The original can't be sent exactly as it arrived. Send it as an attachment instead, or send it as plain text.") unless the create carried `quoteOf.acceptPlain: true`. An assembly that cannot be verified at all is refused. The original's layout cannot leave its wrapper: negative margins, `position`, `transform`, `z-index` and `inset` are removed from its styles, and the wrapper clips its content.

**Reading it back.** `Email/get` on a draft returns the read-only property `quoteOf` (`{ "emailId", "kind" }`, or `null`) when asked for it. It is read from a stored header, `X-Mailroom-Quote-Of`, which the server removes from the bytes it transmits. A message attached whole (a blob id with no part) also has its `Bcc` header removed.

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

## A draft that is made once: `idempotencyKey` (revision 4)

A program that keeps drafts while it is offline can lose the answer to a create,
or end before it wrote down the new id. It then has to create the draft again. With
an `idempotencyKey` on the `Email` create, the repeat gets the draft that is already
there and makes no second one.

- The key is a String of 8 to 200 characters that the program makes up at random,
  once for each draft. A key outside that length is refused with
  `invalidProperties`. It is never returned.
- A create with a key this user has used before writes nothing. `created[cid]` is the
  message the first create made, with `alreadySaved: true`, also when it has been sent
  or moved to Trash since. What the repeat says is not compared with it.
- Each version of a draft needs a key of its own. A call that repeats a key and
  destroys the draft it belongs to is refused as a whole with `invalidArguments`.
- Once the message is deleted for good, its key is forgotten.
- An `EmailSubmission` has its own `idempotencyKey`. The two don't affect each other,
  so a program may use one value for a draft and for sending it.
- An API key may not use it. An identical draft from an API key is recognized
  without one.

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
