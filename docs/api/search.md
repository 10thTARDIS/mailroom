---
urn: urn:mailroom:search
stability: stable
revision: 5
---
# Search (`urn:mailroom:search`)

Mailroom's search extension to `Email/query`: the **operator syntax** a person
types in a search box (`from:alice is:unread invoice`) as a single `query`
filter condition, as-you-type matching, relevance ordering, and a way to ask for
more candidates when enumerating every match. The capability object advertises
the vocabulary and the limits. It gates no method: `Email/query` and
`SearchSnippet/get` are gated by `urn:ietf:params:jmap:mail`, and `SearchSnippet/get`
is the standard RFC 8621 method.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |
| 2 | 2.4.0 | The operator `about` (search by meaning) and `foundByMeaning` on `Email/query`. |
| 3 | 2.5.0 | `searchBehind` on `Email/query`. |
| 4 | 2.6.0 | `group:NAME` as the value of `from`, `to`, `cc` and `recipient`, `groupSearch`, and `unknownGroup` on the error. |
| 5 | 2.6.0 | The operator `like` (messages like another one), `comparedByMeaning` on `Email/query`, and `nothingToCompare` on the error. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `operators` | String[] | The operator names the parser accepts, without the colon: `from`, `to`, `cc`, `recipient`, `alias`, `deliveredto`, `subject`, `body`, `filename`, `attachment`, `label`, `account`, `area`, `list`, `is`, `has`, `in`, `keyword`, `after`, `since`, `before`, `until`, `on`, `date`, `newer_than`, `older_than`, `larger`, `smaller`. Read from the server's parser, so the session never advertises one it does not know or hides one it does. Also `about` and `like`, only on a server where search by meaning is on. |
| `maxSnippetsPerRequest` | UnsignedInt | The most `emailIds` one `SearchSnippet/get` takes (100). |
| `defaultSearchLimit` | UnsignedInt | How many hits the index may return as candidates for a text filter when `searchLimit` is absent (500). |
| `maxSearchLimit` | UnsignedInt | The largest `searchLimit` (5000). |
| `typoTolerance` | Boolean | Text terms match near-misses. Always `true`. |
| `prefixSearch` | Boolean | `queryPrefix` is supported. Always `true`. |
| `phraseSearch` | Boolean | Quoted phrases are supported. Always `true`. |
| `relevanceSort` | Boolean | `Email/query` accepts the sort property `relevance`. Always `true`. |
| `groupSearch` | Boolean | `from`, `to`, `cc` and `recipient` take a contact group, as below. Absent before revision 4. |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

```json
"urn:mailroom:search": {
  "operators": ["from", "to", "cc", "recipient", "alias", "deliveredto", "subject", "body", "filename", "attachment",
    "label", "account", "area", "list", "is", "has", "in", "keyword", "after", "since", "before", "until", "on", "date",
    "newer_than", "older_than", "larger", "smaller"],
  "maxSnippetsPerRequest": 100, "defaultSearchLimit": 500, "maxSearchLimit": 5000,
  "typoTolerance": true, "prefixSearch": true, "phraseSearch": true, "relevanceSort": true, "groupSearch": true,
  "revision": 5, "stability": "stable"
}
```

## Methods

None. This capability is a conformance signal: a client that sends `query` (or
the other additions below) declares it in `using` (RFC 8620 3.3). Declaring it
does not release them and omitting it does not withhold them. The additions ride
on `Email/query` and `SearchSnippet/get`.

## What the capability adds

### Email/query: `query` and `queryPrefix` filter conditions

| Name | Type | Description |
|---|---|---|
| `query` | String | The whole operator syntax in one string, exactly what a search box produces. At most 4096 bytes. Combined (AND) with the other filter conditions. A query that is too long or that the parser rejects is `invalidArguments`, with the parser's description. Only the words in `operators` act as operators; any other `word:` stays free text (so a URL or a message id is a searchable string). |
| `queryPrefix` | Boolean | Treat the final bare word of `query` as a prefix: the as-you-type mode, so "invo" already finds "invoice". `SearchSnippet/get` is handed the same filter and highlights what the query matched. |

Text conditions (`query`, `text`, `body`) need the search index. On a server with
no index they are refused with `unsupportedFilter` rather than ignored.

### Contact groups in `query`

`from:group:Family` matches mail from anyone in the user's contact group of that name, and
`to:`, `cc:` and `recipient:` do the same for To and Cc. The name is compared without case
and extra spaces. One with a space is quoted: `from:group:"Book club"`. The server looks up
the group each time the query runs (ADR-079).

- A group the user does not have is `invalidArguments`, and the error has the name in
  `unknownGroup` (String). It is not an empty result.
- A group with more than 1,000 addresses is `invalidArguments`.
- An API key gets `forbidden`, because the mail found would say who is in the group. A
  device may use it.

### Email/query: `searchLimit` argument

How many hits the index may return as candidates for a text filter. Absent means
`defaultSearchLimit`. It is clamped to `[defaultSearchLimit, maxSearchLimit]`; a
negative value is `invalidArguments`. A client enumerating every match for a bulk
action sends `maxSearchLimit`; ordinary list views leave it off.

### Email/query: `searchCapped` result property

Present (as the hit limit used) only when the index answered with as many hits as
it returns, so the matches it handed on may be incomplete: `total` and `ids` then
count only those. A client shows "at least" or "first N" rather than presenting
the number as every match.

### Email/query: `searchBehind` result property

Present, and `true`, when the search index had not yet taken in every change that
`queryState` counts. The index follows changes to mail by a few seconds, so the newest
messages can be missing from `ids` and `total`. Nothing announces the moment it has
caught up: a client that keeps a search on screen sends the same query again a little
later, waiting longer each time it is still behind. Absent when the filter did not need
the index.

### The operator `about`: search by meaning

`about:"money I lent to family"` finds messages by what they mean, also when they
use none of those words. It is there when `operators` lists it, which it does only
when the operator of the server has turned it on. Send it inside `query`, as part of the
person's own search.

- The other operators and conditions apply to everything it finds:
  `about:holiday from:alice after:2025-01-01`.
- It is used once in a query, and not with `OR` or a minus sign. Both are
  `invalidArguments`, with a description.
- It finds messages with all of its words, then up to 100 more messages by meaning,
  closest first, then those with nearly its words. The sort `relevance` gives them
  in that order.
- **There is always a closest message.** Those found by meaning are the nearest ones in
  the mailbox, and most of them are often not about the subject. Tell people so.
- It understands English. In other languages it finds mostly unrelated messages.
- When search by meaning is off, the query is refused with `unsupportedFilter`. While
  a mailbox is being prepared for it, the error is `serverUnavailable`, and
  `Account/getHealth` says how far it is in `searchByMeaning`.

### The operator `like`: messages like another one

`like:01J9ZK3V8N4T5W6X7Y8Z9A0B1C` finds the messages closest in meaning to one of the
user's own, by its id. `operators` lists it together with `about`, and what is said there
holds: other operators apply to everything it finds, it is used once and not with `OR` or
a minus sign, not beside `about`, and most of what is found can be about something else.

- The message itself comes first, unless another condition leaves it out. It is not in
  `foundByMeaning`. Up to 100 more follow, closest first with the sort `relevance`.
- A message that can't be compared (there is no such message, it is encrypted or has no
  text, or it came a moment ago) is `invalidArguments` with `nothingToCompare: true`.
- Nothing is changed by it. To act on the result, let the person check it first.

### Email/query: `comparedByMeaning` result property

How many messages an `about` or `like` compared, before the other conditions. Absent for
any other query.

### Email/query: `foundByMeaning` result property

Present when a message on this page was found only by meaning: the ids of those
messages, a part of `ids`. Such a message has nothing to highlight, so a client
says "matched by meaning" instead. `searchCapped` is 100 when the search found as many
messages by meaning as it can.

### Email/query: sort property `relevance`

`{ "property": "relevance" }` orders best match first, in the order the index
ranked its candidates, paged by position like any other sort. When the index
ranked nothing (a query of only store-side operators, such as `area:Work`), the
code falls back to an order this reference does not specify.

Example request:

```json
["Email/query", {
  "filter": { "query": "from:pat is:unread invo", "queryPrefix": true },
  "sort": [{ "property": "relevance" }],
  "limit": 20,
  "searchLimit": 5000
}, "c1"]
```

Example response:

```json
["Email/query", {
  "accountId": "01JEXAMPLEACCOUNT0000000000", "queryState": "s77", "canCalculateChanges": false,
  "position": 0, "total": 1, "ids": ["01JEXAMPLEMESSAGE000000000"]
}, "c1"]
```

## Objects

None added.

## Vocabularies

- `operators` is the list above; clients must tolerate unknown operator names
  appearing in it, and the value vocabularies of `is`, `has` and `in` are the
  parser's own and are not enumerated here.
