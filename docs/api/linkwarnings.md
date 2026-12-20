---
urn: urn:mailroom:linkwarnings
stability: experimental
revision: 1
---
# Link warnings (`urn:mailroom:linkwarnings`)

What Mailroom can say about the links in a message. Every http and https link in
a message's `text/html` and `text/plain` body parts gets zero or more
**findings**: named signals about the link, such as "the address has a user
name in front of the host" or "the host looks like a domain you know". The
findings are computed when the message is read, from the message's own bytes and
the account's known domains. Nothing is fetched, resolved or looked up to judge a
link, and nothing is stored.

Each signal has a **strength**. `annotate` is data only: the link is left as it
is. `warn` means a client that asks for it (`guardLinks`, below) gets the link
rewritten to a Mailroom warning page. Every signal starts as `annotate`; the
operator promotes a signal to `warn` in the server configuration after
reviewing it. A server with no signal set to `warn` returns exactly the same
HTML with or without `guardLinks`.

This capability is **experimental**: it may change incompatibly in a MINOR
release until a signal has been promoted and the shape has held for a release.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.1.0 | The capability: the `linkFindings` Email property, `Email/linkFindings`, and the `guardLinks` argument of `Email/get`. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `signals` | String[] | Every signal name the server can report, in display order. |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"experimental"`. |

```json
"urn:mailroom:linkwarnings": {
  "signals": ["userinfo", "lookalikeKnown", "textMismatch", "confusableHost",
              "punycode", "ipLiteral", "insecure"],
  "revision": 1, "stability": "experimental"
}
```

## Signals

| Signal | Fires when |
|---|---|
| `userinfo` | The URL has a user name or password before the host. |
| `lookalikeKnown` | The host's registrable domain looks like a domain the account knows, and is not that domain. |
| `textMismatch` | The link's visible text is itself an address on one domain, and the link goes to another. |
| `confusableHost` | A host label mixes scripts or uses characters that imitate letters of another script. |
| `punycode` | The host has an `xn--` label (shown decoded in `host`). Internationalised domains are legitimate; this does not accuse. |
| `ipLiteral` | The host is an IP address, in any form a browser accepts. |
| `insecure` | The scheme is `http`. |

Clients must tolerate signal names they do not know. `mailto:` and `tel:` links
carry no findings and are not listed.

## Objects

### LinkEntry

| Property | Type | Description |
|---|---|---|
| `partId` | String | The body part the link is in. |
| `type` | String | `text/html` or `text/plain`. |
| `index` | UnsignedInt | The link's position among the http(s) links of that part, in document order, from 0. In HTML, only anchors with an http(s) `href` count. In plain text, each URL in the text counts. The same number appears in a rewritten link's `/go/` address. |
| `href` | String | The real destination, always. For an HTML part, the address as the sanitised body carries it. |
| `host` | String | The host as a reader sees it, `xn--` labels decoded. |
| `domain` | String | The host's registrable domain by the public suffix list (its private section included, so `evil.github.io` is its own domain), in ASCII form; empty for an IP literal. A client shows this as the destination's domain and must not derive it from `host`. |
| `findings` | LinkFinding[] | The signals that fired; empty for an ordinary link. |

### LinkFinding

| Property | Type | Description |
|---|---|---|
| `signal` | String | One of the signal names above. |
| `strength` | String | `warn` or `annotate`. |

## Email property: linkFindings

`Email/get` accepts `linkFindings` in `properties`. The value is a `LinkEntry[]`
for the message's text body parts: an empty array for a message with no links,
and `null` for a message whose stored bytes could not be read (see
`bodyUnavailable`). It reads the body like `bodyValues` does, so it needs the
same permissions, and for an encrypted message it is computed on the decrypted
body at read time and never stored.

## Email/get argument: guardLinks

`guardLinks: true` on `Email/get` asks for each anchor in the returned HTML body
values that carries a `warn` finding to have its `href` replaced by
`/go/<emailId>/<partId>/<index>`, a page of the Mailroom web client. The
replacement carries no part of the destination. Every other anchor, and every
other byte of the body, is returned as without the argument. Off by default.

`guardLinks` has no effect for an API key (an AI tool or script): a key always
receives the real `href`s, plus findings through `linkFindings`. It is for a
person's session or a first-party app that shows its own warning.

## Methods

### Email/linkFindings

The findings for the given messages, and nothing else: `Email/get` with
`properties: ["id", "linkFindings"]`, with the same reading rules, account
restriction and `notFound` behaviour.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | Optional. Omitted or the caller's own account id; any other value is `accountNotFound`. |
| `ids` | Id[] | The messages. Required; at most 500. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `state` | String | The Email state, as `Email/get`. |
| `list` | Object[] | One `{ "id": String, "linkFindings": LinkEntry[] }` per found message. |
| `notFound` | Id[] | Ids that are not messages the caller can see. |

**Errors**

| Type | When |
|---|---|
| `invalidArguments` | Arguments are not a valid object, or `ids` is missing or `null`. |
| `requestTooLarge` | More than 500 ids. |
| `accountNotFound` | `accountId` is not the caller's own. |
| `serverFail` | The store failed. |

**Who may call it**: anyone who may call `Email/get`: a browser session, a
first-party app device, and an API key with mail read scope (an AI tool sees the
real links with their findings, never a `/go/` address).

```json
["Email/linkFindings", { "accountId": "01J0EXAMPLEACCOUNT0000000", "ids": ["01J0EXAMPLEEMAIL00000001"] }, "c0"]
```

```json
["Email/linkFindings", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "state": "42",
  "list": [{
    "id": "01J0EXAMPLEEMAIL00000001",
    "linkFindings": [
      { "partId": "1.2", "type": "text/html", "index": 0,
        "href": "https://bank.example@login.example.net/", "host": "login.example.net",
        "findings": [{ "signal": "userinfo", "strength": "annotate" }] },
      { "partId": "1.2", "type": "text/html", "index": 1,
        "href": "https://www.example.com/news", "host": "www.example.com", "findings": [] }
    ]
  }],
  "notFound": []
}, "c0"]
```
