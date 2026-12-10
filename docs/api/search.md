---
urn: urn:mailroom:search
stability: stable
revision: 1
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

## Capability object

| Property | Type | Description |
|---|---|---|
| `operators` | String[] | The operator names the parser accepts, without the colon: `from`, `to`, `cc`, `recipient`, `alias`, `deliveredto`, `subject`, `body`, `filename`, `attachment`, `label`, `account`, `area`, `list`, `is`, `has`, `in`, `keyword`, `after`, `since`, `before`, `until`, `on`, `date`, `newer_than`, `older_than`, `larger`, `smaller`. Read from the server's parser, so the session never advertises one it does not know or hides one it does. |
| `maxSnippetsPerRequest` | UnsignedInt | The most `emailIds` one `SearchSnippet/get` takes (100). |
| `defaultSearchLimit` | UnsignedInt | How many hits the index may return as candidates for a text filter when `searchLimit` is absent (500). |
| `maxSearchLimit` | UnsignedInt | The largest `searchLimit` (5000). |
| `typoTolerance` | Boolean | Text terms match near-misses. Always `true`. |
| `prefixSearch` | Boolean | `queryPrefix` is supported. Always `true`. |
| `phraseSearch` | Boolean | Quoted phrases are supported. Always `true`. |
| `relevanceSort` | Boolean | `Email/query` accepts the sort property `relevance`. Always `true`. |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

```json
"urn:mailroom:search": {
  "operators": ["from", "to", "cc", "recipient", "alias", "deliveredto", "subject", "body", "filename", "attachment",
    "label", "account", "area", "list", "is", "has", "in", "keyword", "after", "since", "before", "until", "on", "date",
    "newer_than", "older_than", "larger", "smaller"],
  "maxSnippetsPerRequest": 100, "defaultSearchLimit": 500, "maxSearchLimit": 5000,
  "typoTolerance": true, "prefixSearch": true, "phraseSearch": true, "relevanceSort": true,
  "revision": 1, "stability": "stable"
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
