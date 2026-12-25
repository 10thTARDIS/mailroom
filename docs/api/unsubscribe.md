---
urn: urn:mailroom:unsubscribe
stability: stable
revision: 2
---
# Unsubscribe (`urn:mailroom:unsubscribe`)

Adds the `unsubscribe` property to `Email`: the message's `List-Unsubscribe`
header (RFC 2369) parsed **on the server** into the two things a client can
offer, an https link for the person's own browser to open and a `mailto:`
address split into the parts a compose window needs. Reading it sends nothing.

It also adds one-click unsubscribe (RFC 8058): one request from the server to the
sender, when a person confirms it.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |
| 2 | 2.2.0 | `Unsubscribe/check` and `Unsubscribe/send`: one-click unsubscribe. |

## Capability object

No capability-specific properties.

| Property | Type | Description |
|---|---|---|
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

```json
"urn:mailroom:unsubscribe": { "revision": 2, "stability": "stable" }
```

## Methods

A client that reads the `unsubscribe` property declares this capability in `using`
(RFC 8620 3.3). Declaring it does not release the property and omitting it does
not withhold it; the property is returned by `Email/get`
(urn:ietf:params:jmap:mail) when named in `properties`.

**Who may call them**: a browser session, and a first-party app device. An API
key is refused (`forbidden`): an unsubscribe tells the sender that the address is
in use, so it is for a person to confirm. A client must ask before every
`Unsubscribe/send`, and name the sender and the host when it does. The sender's
address is a stranger's text: show it apart from the question's own words.

### Unsubscribe/check

Whether one-click can be offered for a message. It uses no network. It reads the
message's headers and what the receiving server said about its signature, so
`oneClick: true` means it can be offered, not that `Unsubscribe/send` will find
the signature valid.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | Optional. Omitted or the caller's own account id. |
| `emailId` | Id | The message. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `emailId` | Id | The message. |
| `oneClick` | Boolean | True when one-click can be offered. |
| `host` | String\|null | The host the request would go to, for the question to name. The address itself is never returned here. |
| `signer` | String\|null | The domain whose signature vouches for the address, when it is not the sender's own. The question must name it. It can be the sender's mailing service, or someone who changed the message. |
| `reason` | String\|null | Why not, when `oneClick` is false (see Vocabularies). |
| `lastRequest` | UnsubscribeRequest\|null | The newest request to the same sender and host in the last 24 hours, from this or another message. |

**Errors**

| Type | When |
|---|---|
| `invalidArguments` | The arguments are not a valid object. |
| `accountNotFound` | `accountId` is not the caller's own. |
| `notFound` | No such message. |
| `forbidden` | The caller is an API key. |
| `serverFail` | The message could not be read, or the store failed. |

```json
["Unsubscribe/check", { "emailId": "01JEXAMPLEMESSAGE000000000" }, "c0"]
```

```json
["Unsubscribe/check", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "emailId": "01JEXAMPLEMESSAGE000000000",
  "oneClick": true, "host": "news.example.net", "signer": null, "reason": null, "lastRequest": null
}, "c0"]
```

### Unsubscribe/send

Checks the message's DKIM signature, and sends one `POST` to the address it
covers. Redirects are not followed and nothing is retried. It can take up to 20
seconds. The request is recorded before it is sent, and finished even if the
client goes away.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | Optional. Omitted or the caller's own account id. |
| `emailId` | Id | The message. |
| `host` | String | The `host` the person was asked about, from `Unsubscribe/check`. |
| `lastRequestId` | Id\|null | To send again within 24 hours: the `id` of the earlier request the person was told about. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `emailId` | Id | The message. |
| `sent` | Boolean | True when a request was made, whatever its outcome. |
| `reason` | String\|null | Why not, when `sent` is false. |
| `request` | UnsubscribeRequest\|null | The request just made; for `alreadySent`, the earlier one. |

**Errors**: those of `Unsubscribe/check`, and `invalidArguments` when `host` is
not the one the message names or `lastRequestId` is not an id.

```json
["Unsubscribe/send", { "emailId": "01JEXAMPLEMESSAGE000000000", "host": "news.example.net" }, "c0"]
```

```json
["Unsubscribe/send", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "emailId": "01JEXAMPLEMESSAGE000000000",
  "sent": true, "reason": null,
  "request": { "id": "01JEXAMPLEREQUEST000000000", "at": "2026-03-01T10:15:00Z", "outcome": "accepted" }
}, "c0"]
```

## Objects

### Email.unsubscribe

Opt-in: it is returned only when named in `Email/get`'s `properties`. It is
`null` when the message carries no `List-Unsubscribe` header or nothing usable
in it; a header the server cannot understand is the same as no header (a
message never fails to load because of one). Otherwise:

| Property | Type | Description |
|---|---|---|
| `url` | String | An `https:` link for the person's own browser to open. Never fetched by the server. An empty string when the header offered no usable https link (for example only a `mailto:`). |
| `email` | Unsubscribe mailto or null | A `mailto:` unsubscribe, to be sent through the person's own identity by the ordinary submission path. `null` when the header offered none. |

At least one of `url` and `email` is present.

**Unsubscribe mailto**

| Property | Type | Description |
|---|---|---|
| `to` | String | The recipient address. When the header lists several, only the first is kept. |
| `subject` | String | The `subject` parameter, trimmed. Senders key the unsubscribe on it, so a client must use it. May be empty. |
| `body` | String | The `body` parameter, trimmed. May be empty. |

What the parser accepts: entries in angle brackets (RFC 2369), a bare URL with
no brackets (some senders write these), and values that arrived as RFC 2047
encoded words. The header is read only up to 8 KiB. For links, only `https:` is
accepted, and only a URL with a host and no embedded credentials; the **first**
usable https entry wins. Plain `http:` and every other scheme (`javascript:`,
`data:`, `ftp:`, anything) are ignored, so a message offering only an `http:`
link reports no link (its `mailto:`, if any, is still offered).

```json
"unsubscribe": {
  "url": "https://news.example.net/unsubscribe?u=abc123",
  "email": { "to": "unsubscribe@news.example.net", "subject": "unsubscribe", "body": "" }
}
```

Example request:

```json
["Email/get", { "ids": ["01JEXAMPLEMESSAGE000000000"], "properties": ["subject", "unsubscribe"] }, "c1"]
```

Example response (`list` entry):

```json
{ "id": "01JEXAMPLEMESSAGE000000000", "subject": "Our newsletter",
  "unsubscribe": { "url": "https://news.example.net/unsubscribe?u=abc123", "email": null } }
```

### UnsubscribeRequest

| Property | Type | Description |
|---|---|---|
| `id` | Id | The request's id. |
| `at` | UTCDate | When it was made. |
| `outcome` | String | What came of it (see Vocabularies). |

## Vocabularies

Clients must tolerate unknown values in both.

**`outcome`**: `accepted` (the sender's server answered 2xx), `refused` (it
answered anything else), `unreachable` (no answer), `pending` (no answer is
recorded: it is still being sent, or the server stopped).

**`reason`**:

| Value | Meaning |
|---|---|
| `notOffered` | The message has no one-click headers. |
| `ambiguous` | It has more than one of either header, or more than one https address. |
| `unusableAddress` | The address has no plain host name, carries a user name, or names a port other than 443. |
| `notSigned` | No DKIM signature covers both headers. |
| `notVerified` | A signature does, but it is not valid or could not be checked. |
| `alreadySent` | `Unsubscribe/send` only: a request to the same sender and host was made in the last 24 hours, and `lastRequestId` does not name it. |
| `unavailable` | This server has no way to send the request. |
