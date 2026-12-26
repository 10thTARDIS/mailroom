---
urn: urn:mailroom:webhooks
stability: experimental
revision: 1
---
# Webhooks (`urn:mailroom:webhooks`)

A webhook has Mailroom send a small signed request to an address of the person's
choice when mail arrives or changes, so that a program does not have to ask again and
again. It belongs to an API key and never says more than that key may read.

This page has the methods to manage webhooks. What a request holds, how to check its
signature and when it is sent again are in [Webhooks](../webhooks.md).

**The capability is there only on a server with webhooks turned on.** Without it, a
request that declares it is refused (`unknownCapability`). The session of an API key
never has it.

A webhook is operational data read on demand: it is not a synced object, so there is
no `Webhook/changes`, and `state` is always `"0"`.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.7.0 | The capability. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `events` | String[] | The events a webhook can ask for, in display order. |
| `maxPerKey` | UnsignedInt | Webhooks one API key can have (5). |
| `maxPerUser` | UnsignedInt | Webhooks one person can have (10). |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"experimental"`. |

```json
"urn:mailroom:webhooks": {
  "events": ["mail.received", "mail.changed", "mail.deleted"],
  "maxPerKey": 5, "maxPerUser": 10, "revision": 1, "stability": "experimental"
}
```

## Methods

Every method is **session-only**: a person in a browser. An API key is refused with
`forbidden` and a first-party app device with `browserRequired`. If a key could make a
webhook, whoever stole it could go on receiving after its owner took it back.

Common to every method: `accountId` is optional and must be the caller's own account id
(any other value is `accountNotFound`).

### Webhook/get

**Arguments**: `accountId`, and `ids` (String[] or null for all).

**Response**: `accountId`, `state`, `list` (Webhook[], oldest first) and `notFound`.

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden`, `serverFail`.

```json
["Webhook/get", { "ids": null }, "c0"]
```

```json
["Webhook/get", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "state": "0", "notFound": [],
  "list": [{ "id": "01J0EXAMPLEHOOK0000000001", "apiKeyId": "01J0EXAMPLEKEY00000000001",
             "name": "Automation", "url": "https://hooks.example.com/mail?key=abc", "host": "hooks.example.com",
             "events": ["mail.received"], "includeDetails": false,
             "state": "on", "offReason": null, "paused": false,
             "lastAttempt": { "deliveryId": "01J0EXAMPLEDELIVERY000001", "at": "2026-03-01T07:00:00Z",
                              "event": "webhook.test", "messages": 0, "accepted": true,
                              "reason": null, "status": 204 },
             "createdAt": "2026-03-01T06:59:00Z" }]
}, "c0"]
```

### Webhook/set

**Arguments**: `accountId`, `create`, `update` and `destroy`, as in RFC 8620 section 5.3.
An unknown property is refused.

Properties of a `create` (the first four are required) and an `update`:

| Property | Type | In | Description |
|---|---|---|---|
| `apiKeyId` | String | create | A key of kind `key` that is not revoked. It cannot be changed. |
| `name` | String | both | 1 to 100 characters, not used by another webhook. |
| `url` | String | both | `https`, at a public address, with no user name, password or fragment. A host and port that the server's operator listed can also be on the server's own network and use `http`. A new address turns the webhook to `new`. |
| `events` | String[] | both | At least one. The key needs `mail:read`. A key limited to some accounts cannot ask for `mail.deleted`. |
| `includeDetails` | Boolean | both | Also send the sender, the subject and the time of each message, within the key's daily budget. `false` when absent. |
| `enabled` | Boolean | update | Turns the webhook off, or on again. One that is `new` needs `Webhook/test` instead. |
| `newSecret` | Boolean | update | `true` makes a new signing secret. The one before keeps signing for 24 hours. |

- **`created`** holds the whole Webhook and `secret`, the signing secret
  (`whsec_…`). It is shown this once.
- **`updated`** is `null` for each id, or an object with what the server decided: `secret`
  after `newSecret`, and `state` and `offReason` when the state changed.
- A webhook that is turned on again starts from now. What happened before is not sent; the
  first request then says `mail.resync`.

**SetErrors**: `invalidProperties` (with `properties` and a reason for the person),
`alreadyExists` (the name), `forbidden` (too many webhooks), `notFound`.

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden`, `serverFail`.

```json
["Webhook/set", { "create": { "w": {
  "apiKeyId": "01J0EXAMPLEKEY00000000001", "name": "Automation",
  "url": "https://hooks.example.com/mail?key=abc", "events": ["mail.received"] } } }, "c1"]
```

### Webhook/test

Sends one request with the event `webhook.test`, and waits for the answer for at most 10
seconds. The first test that is accepted turns a `new` webhook on.

**Arguments**: `accountId` and `id`.

**Response**: `accountId`, `id`, `attempt` (WebhookAttempt) and `state`, the state after it.
A receiver that did not accept is an ordinary answer, not an error.

**Errors**: `invalidArguments` (also for an unknown id), `accountNotFound`, `serverFail`,
and `forbidden`, also after 10 tests in a minute.

### Webhook/getAttempts

The last requests of one webhook, newest first: at most 50, and none older than 30 days.

**Arguments**: `accountId` and `id`.

**Response**: `accountId`, `id`, `list` (WebhookAttempt[]) and `kept`, how many are kept at
most.

**Errors**: `invalidArguments` (also for an unknown id), `accountNotFound`, `forbidden`,
`serverFail`.

## Objects

### Webhook

| Property | Type | Description |
|---|---|---|
| `id` | String | The webhook's id. |
| `apiKeyId` | String | The key it belongs to. Revoking the key deletes the webhook. |
| `name` | String | What the person called it. |
| `url` | String | The address it sends to. Often holds a password: do not show it where others can see it. |
| `host` | String | The host of `url`, which is what lists and logs show. |
| `events` | String[] | The events it asks for. |
| `includeDetails` | Boolean | Whether it sends the sender and the subject. |
| `state` | String | `new`, `on` or `off`. |
| `offReason` | String\|null | Why it is off. |
| `paused` | Boolean | The key is suspended: nothing is sent until it is resumed. |
| `lastAttempt` | WebhookAttempt\|null | The newest request. |
| `createdAt` | UTCDate | When it was made. |

Never the signing secret.

### WebhookAttempt

| Property | Type | Description |
|---|---|---|
| `deliveryId` | String | The `webhook-id` header. The same on every attempt of one delivery. |
| `at` | UTCDate | When the request was sent. |
| `event` | String | What it was about. |
| `messages` | UnsignedInt | How many messages it named. |
| `accepted` | Boolean | The answer was a 2xx. |
| `reason` | String\|null | Why it was not accepted. |
| `status` | UnsignedInt\|null | The number of the answer, when there was one. |

It never holds what the receiver answered or which address a name led to.

## Vocabularies

Clients must tolerate unknown values.

- `events`: `mail.received` (a message arrived), `mail.changed` (a message's folder,
  labels or flags changed, or an older message was added), `mail.deleted` (a message was
  removed for good).
- `event` of an attempt: those, `mail.resync` (changes were missed: ask for everything
  again) and `webhook.test`.
- `state`: `new` (no test was accepted at this address yet), `on`, `off`.
- `offReason`: `user`, `failures` (nothing was accepted for about three days), `gone` (the
  receiver answered 410).
- `reason`: `status` (an answer that is not a 2xx), `gone` (410), `redirect` (never
  followed), `notAllowed` (this server does not connect to the address as it is written), `timeout`,
  `certificate` (not valid for the host), `noConnection` (also when the name leads to an
  address this server does not connect to).
