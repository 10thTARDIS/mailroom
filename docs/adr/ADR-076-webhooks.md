# ADR-076: Webhooks

- **Status:** Accepted on 2026-12-26, as proposed (Q171, Q172).
- **Issue:** #370 (parent #9). Carried out by #371, #372 and #373, and reviewed in #374.
- **Builds on:** ADR-042 (API keys and scopes), ADR-026 (the guarded outbound client), the change log (data model section 3).

## Context

A program with an API key learns of new mail only by asking again and again. A webhook turns this around: Mailroom sends a small HTTPS request to an address the user chose when something changed.

That is a new way for data to leave the server, and a way to make the server connect to an address someone typed in. Both have to be no stronger than what the user's API key already allows.

[Standard Webhooks](https://www.standardwebhooks.com/) 1.0.0 describes the headers, the signature and the retries. Libraries that check it exist for the common languages, so a receiver does not have to write that part.

## Decision

### 1. A webhook belongs to one API key

- It can send only what the key can read. No webhook without a key, and every mail event needs `mail:read`.
- The key's scopes and accounts are read again **for each delivery**, never copied into the webhook. Narrowing a key takes effect on the next one.
- Revoking the key deletes its webhooks in the same transaction, secrets included. Suspending it pauses them.
- Only a signed-in person creates, changes or tests a webhook. A key cannot: otherwise a stolen key could go on sending mail elsewhere after the thief lost it.
- A connected app (an OAuth grant) has none.
- At most 5 for each key and 10 for each user.

### 2. Events come from the change log

There is no second list of events. Each webhook has its own position in the change log, like the search index and every client.

| Event | When |
|---|---|
| `mail.received` | A message was added that is no more than two days old. Not drafts and not mail you sent |
| `mail.changed` | A message's folder, labels or flags changed, or an older message was added, as an import does |
| `mail.deleted` | A message was removed for good. Not sent for a key limited to some accounts: nothing is left that says which account it was in |
| `mail.resync` | Changes were missed (section 5). The receiver should ask for everything again |
| `webhook.test` | The user pressed **Send a test** |

- The user chooses the events. Only `mail.received` is checked at first.
- A receiver that changes mail when it hears `mail.changed` can go round in a circle. The page says so, and the key's daily budget ends it.
- Changes are collected: one delivery holds up to 100 message ids, and at least 5 seconds lie between two deliveries of one webhook. A thousand changes become ten requests.

### 3. What it says: ids, and sender and subject if you ask (Q171)

```json
{
  "type": "mail.received",
  "timestamp": "2026-12-26T09:30:00Z",
  "data": { "emailIds": ["01J...", "01J..."] }
}
```

- By default only ids. The receiver reads the messages with its key, where scopes, budget and Activity apply as always.
- **Include sender and subject** can be turned on for each webhook. Each message then also has `from`, `subject` and `receivedAt`. That counts as the key reading those messages, against its daily budget. It can take half of the budget at most: anyone who writes to the user causes deliveries, and must not be able to use up what the key's own calls need. Beyond that, only ids are sent.
- Never the text of a message, a preview, an attachment name or a recipient.

### 4. Signature

- The three headers of the standard: `webhook-id` (the same on every retry), `webhook-timestamp` (this attempt) and `webhook-signature` (`v1,` and the base64 of HMAC-SHA256 over `id.timestamp.body`).
- The secret is 32 random bytes, written `whsec_…`. It is shown once, stored encrypted with the server's master key like an account password, and never returned or logged.
- After **New secret**, deliveries carry a signature with the new and with the old one for 24 hours, so the receiver can be changed without losing any.
- Our documentation tells receivers to refuse a timestamp more than 5 minutes off, and to ignore an id they have seen.

### 5. Delivery

- **At least once, in order.** The next delivery of a webhook starts when the one before was accepted. The position moves only then, so a restart repeats a delivery rather than losing it.
- Any 2xx within 10 seconds is success. Everything else is a failure, redirects included: they are never followed.
- Tried again after 5 seconds, 5 minutes, 30 minutes, then 2, 5, 10, 14, 20 and 24 hours, each with a little chance added. `Retry-After` is followed up to a day. After the last, about three days in, the webhook is switched off, with an entry in Activity and a notice on its page. `410` switches it off at once.
- What waits meanwhile stays small, because it is a position in the change log and not a queue.
- A webhook that is switched on again starts from now and first sends `mail.resync`. So does one whose position the change log no longer reaches back to.
- A retry has the same id and the same messages. It can say less than the first attempt if the key was narrowed in between.
- One delivery at a time for each user, and 32 for the server. After a slow answer the webhook waits 5 times as long as the answer took, so a receiver that is always late holds one of the 32 for a fifth of the time at most. It takes about 160 users with such receivers to delay everyone.

### 6. Where it may connect (Q172)

- Every request goes through `internal/egress`: HTTPS only, and the address that was checked is the address that is connected to. Loopback, private, link-local and metadata addresses are refused, also when a name resolves to both a public and a private one.
- **The operator can list hosts on the server's own network**, by name, in `MAILROOM_WEBHOOK_PRIVATE_HOSTS`. It is empty by default. A self-hosted automation tool usually runs there. A host is listed with its port, or without one for 80 and 443: every user can send there, and could otherwise try its other services. A listed host may also use plain `http`, because such tools often have no certificate. Link-local addresses stay refused, and every user can send to a listed host. The setting for address books is a separate one.
- The operator can turn webhooks off for the whole server with `MAILROOM_WEBHOOKS_DISABLED`.
- A new webhook, or one with a new address, is off until a test was answered with a 2xx.
- The page shows the status number and one of a few fixed reasons, such as "The address is not allowed" or "No answer in 10 seconds". It never shows the receiver's answer or which address a name resolved to. A name that leads to a refused address looks like one that does not exist, so a webhook cannot be used to look around inside a network.
- The address may hold a secret in its path or query. It is stored encrypted like the signing secret, and logs and Activity name only the host.
- At most 10 tests a minute for each user: a test connects before anyone there agreed to it.
- A listed host gets plain `http` only while its name leads to a private address. If the name began to lead elsewhere, the request would cross the internet unencrypted.

## Threats

| Threat | What stops it |
|---|---|
| The server is made to call itself, its network or a metadata service | Section 6. The connection is made to the checked address, so a name that changes between check and use gains nothing. No redirects |
| A listed private host is used by someone it was not meant for | The operator lists it by name, and the documentation says every user can reach it |
| A webhook sends more than its key may read | Section 1: the key's scopes and accounts are read again for each delivery, after the wait for a free place. The accounts are checked by the code the key's own calls go through. The key's limit per minute does not apply; its daily budget does |
| Someone writes the user's own address as the sender, to keep a message from being announced | "Mail you sent" is decided by where the message is filed and what Mailroom sent, never by its sender |
| A key that was stolen makes a webhook | A key cannot |
| A revoked key goes on sending | The same transaction ends its webhooks. A request already on its way at that moment may still arrive |
| Someone forges or replays a delivery | Signature, timestamp and id. Receivers that do not check them are not protected |
| The secret leaks | Unique for each webhook, encrypted at rest, shown once, replaced without a gap |
| A slow or hostile receiver holds the server up | 10 seconds, one at a time for each user, at most 1 KB of the answer read and thrown away |
| Mailroom is used to flood someone else's server | A test must succeed first; 5 seconds between deliveries; retries thin out and stop |
| One user learns about another's webhook | Row-level security, with the usual negative tests |

## Rejected

| Alternative | Why |
|---|---|
| Our own headers and signature | Each receiver would need its own checking code, which is where mistakes happen |
| Webhooks without a key | A second set of permissions, next to the one we have |
| Whole messages in the request | The most private data to the least known place. The receiver can fetch what it needs |
| An event for each change | An import or "mark all as read" would send thousands |
| A queue of deliveries | Grows without limit while a receiver is down |
| Following redirects | The user agreed to one address |
| Any private address, behind one switch | One tool on the network needs one name, not all of it |

## Consequences

- #371 needs one table for webhooks and one for the last deliveries. The second is a log for the page (the last 50 for each webhook, at most 30 days), without subjects or senders.
- #372 needs its test receiver on each refused address, so that a test shows the request would have arrived without the guard.
- The change log says that a message changed, not how. `mail.changed` cannot be narrowed to "was starred" without more information there.
- The change log does not say whether a message came from an import, so the message's date decides. Mail that was held up for more than two days is announced as `mail.changed`, not as `mail.received`.
