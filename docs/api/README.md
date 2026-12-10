# Mailroom JMAP extensions reference

Mailroom speaks JMAP: RFC 8620 (core) and a subset of RFC 8621 (mail), with
Mailroom's own features as `urn:mailroom:*` capabilities. This reference is
what an app builds against. It is checked against the server by a test
(`internal/api/extensions_reference_test.go`): every capability the server
advertises has a page whose stability and revision are the server's, every
method has a section and a JSON Schema, and nothing is documented that the
server does not have.

- [How to authenticate](authentication.md): the browser cookie, API keys, and
  first-party app tokens.
- [Compatibility rules](compatibility.md): what "stable" promises, what a
  revision means, and how something is deprecated.
- [Deviations from the RFCs](deviations.md): where Mailroom's JMAP differs from
  RFC 8620 and RFC 8621.

## Capabilities

One page per capability, and a JSON Schema file per capability in
[`schema/`](schema/). Each page starts with front matter:

```
---
urn: urn:mailroom:labels
stability: stable
revision: 1
---
```

then its revision history, its capability object, every method (arguments,
response, errors, an example request and response), its objects' properties,
and its closed vocabularies. Unless a page says otherwise, **clients must
tolerate unknown values** in every vocabulary and unknown properties on every
object.

Each schema file has this shape:

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "capability": "urn:mailroom:labels",
  "methods": {
    "Label/get": { "arguments": { "type": "object", ... }, "response": { "type": "object", ... } }
  }
}
```

## How a client learns what a server supports

Read the session (`GET /jmap/session` or `/.well-known/jmap`). Its
`capabilities` map is the complete list; each Mailroom capability object
carries `revision` and `stability`. Send in `using` only the capabilities you
know that the server advertises. A feature that needs a later addition checks
`revision >= n`. The client package does all of this for you
(`JmapClient.supports`, `serverCompatibility`). `urn:mailroom:server` states
the server's version for display and bug reports; never branch on it.
