---
urn: urn:mailroom:senderauth
stability: stable
revision: 1
---
# Sender authentication (`urn:mailroom:senderauth`)

What the reading pane can say about a message's **sender**. Two read-only,
opt-in properties on `Email`:

- `authResults`: the `Authentication-Results` header (RFC 8601) parsed per
  method into what SPF, DKIM and DMARC each said. Mailroom verifies nothing
  itself for this property: it relays what the servers that handled the message
  wrote down, as facts and not a verdict.
- `senderWarnings`: whether the sending **domain** imitates one the person
  knows, or claims to be the person's own. This is not a refinement of the
  first: a lookalike domain passes SPF and DKIM perfectly, because its owner
  configured them.

The capability gates no method.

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
"urn:mailroom:senderauth": { "revision": 1, "stability": "stable" }
```

## Methods

None. This capability is a conformance signal: a client that reads these
properties declares it in `using` (RFC 8620 3.3). Declaring it does not release
the properties and omitting it does not withhold them; they are returned by
`Email/get` (urn:ietf:params:jmap:mail) when named in `properties`.

## Objects

### Email.authResults

Opt-in. It has four shapes, and a client must not conflate them:

| Value | Meaning |
|---|---|
| `null` | Nothing to say, and a client shows no notice: no trusted authserv-id is configured on the server (a notice on every message would be furniture); or the message was written by Mailroom, or is in Sent or Drafts, and no trusted result exists (it crossed no authenticating hop, and "unauthenticated" on the person's own outbox would be wrong). |
| `{ "present": false, ... }` | The message arrived from outside and carried no trusted authentication: nobody vouched for it. Untrusted `Authentication-Results` headers (which a sender can write) do not change this. The method properties are `null`. |
| `{ "present": true, ... }` | The methods ran at a trusted server; read them. |
| `{ "present": true, "source": "mailroom", ... }` | No trusted header exists, but Mailroom's own DKIM check at ingest passed, aligned with the From domain. |

| Property | Type | Description |
|---|---|---|
| `present` | Boolean | Whether any method result was found (or, for the `mailroom` source, true). |
| `spf` | String[] or null | Every result keyword seen for SPF, lowercased, de-duplicated and sorted; `null` when the method did not appear. |
| `dkim` | String[] or null | As `spf`, for DKIM. One passing and one failing signature is ordinary, so several results are kept. |
| `dmarc` | String[] or null | As `spf`, for DMARC. |
| `source` | String | Present only with Mailroom's own check: `"mailroom"`. |
| `dkimDomain` | String | Present only with that check: the domain that signed. |

Only an explicit `fail` is a failure: the absence of a header, or a result of
`none`, `neutral`, `softfail`, `permerror`, `temperror` or `policy`, is not.
Only headers whose authserv-id the operator has listed as trusted are used, since
an `Authentication-Results` header is writable by the sender (RFC 8601 section 5).

```json
"authResults": { "present": true, "spf": ["pass"], "dkim": ["pass"], "dmarc": ["pass"] }
```

### Email.senderWarnings

Opt-in. `null` when there is nothing to warn about, otherwise a list:

| Property | Type | Description |
|---|---|---|
| `kind` | String | See Vocabularies. |
| `domain` | String | The sending domain exactly as the message presented it. |
| `resembles` | String | Present for `lookalikeDomain`: the known domain it collides with. |
| `unicode` | String | Present for `punycodeDomain` when the `xn--` label decodes: the Unicode form. |

A warning is not an accusation: internationalised domains are legitimate. The
text is for the client to word carefully.

```json
"senderWarnings": [{ "kind": "lookalikeDomain", "domain": "examp1e.net", "resembles": "example.net" }]
```

Example request:

```json
["Email/get", { "ids": ["01JEXAMPLEMESSAGE000000000"], "properties": ["from", "authResults", "senderWarnings"] }, "c1"]
```

Example response (`list` entry):

```json
{ "id": "01JEXAMPLEMESSAGE000000000", "from": [{ "name": "Pat", "email": "pat@example.net" }],
  "authResults": { "present": true, "spf": ["pass"], "dkim": ["pass"], "dmarc": ["pass"] },
  "senderWarnings": null }
```

## Vocabularies

Clients must tolerate unknown values.

- `senderWarnings[].kind`: `lookalikeDomain` (the sending domain renders like one
  the person knows, and is not that domain), `punycodeDomain` (the domain carries
  an `xn--` label), `selfSpoof` (the sender claims one of the person's own
  domains, the message was not written by Mailroom, and authentication did not
  affirmatively pass), `multipleFrom` (the message has more than one `From`
  header field, which RFC 5322 does not allow).
- `authResults` method result keywords (`pass`, `fail`, `none`, `neutral`,
  `softfail`, `permerror`, `temperror`, `policy` and others) are relayed as
  written, lowercased.
