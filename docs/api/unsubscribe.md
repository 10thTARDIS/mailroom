---
urn: urn:mailroom:unsubscribe
stability: stable
revision: 1
---
# Unsubscribe detection (`urn:mailroom:unsubscribe`)

Adds the `unsubscribe` property to `Email`: the message's `List-Unsubscribe`
header (RFC 2369) parsed **on the server** into the two things a client can
offer, an https link for the person's own browser to open and a `mailto:`
address split into the parts a compose window needs. It is **surfacing only**:
Mailroom never sends an unsubscribe itself and does not implement RFC 8058
one-click, because a server-side request to a URL taken out of a message would
be an outbound fetch on behalf of a message. It gates no method.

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
"urn:mailroom:unsubscribe": { "revision": 1, "stability": "stable" }
```

## Methods

None. This capability is a conformance signal: a client that reads `unsubscribe`
declares it in `using` (RFC 8620 3.3). Declaring it does not release the
property and omitting it does not withhold it; the property is returned by
`Email/get` (urn:ietf:params:jmap:mail) when named in `properties`.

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

## Vocabularies

None.
