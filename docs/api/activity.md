---
urn: urn:mailroom:activity
stability: stable
revision: 5
---
# Activity (`urn:mailroom:activity`)

One merged, newest-first list of what happened to the person's mail and
access: what AI tools and API keys did (refusals, writes, deletes, sends),
decryptions, permanent deletions, browser and app sign-ins and sign-outs, and
bulk actions (rule applies, placement moves, learned-sorting changes), and
one-click unsubscribe requests, edits of contacts that did not reach their
address book, and calls to a language model. It is read from records the server already keeps, writes nothing, and is not a synced
object: there is no `Activity/changes` and no `state`. No entry carries message
content.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |
| 2 | 2.2.0 | `deviceKind`, `browser`, `system`, `deviceName` and `senderMissing` on ActivityEntry: the facts behind `device` and `keyName`, so a client can say them in the reader's language. |
| 3 | 2.2.0 | The `unsubscribe` source and kind: one-click unsubscribe requests. |
| 4 | 2.3.0 | The source `address_book` with the kind `lost_edit`, and the `object.type` `Contact`. |
| 5 | 2.4.0 | The source and kind `ai_help`: calls to a language model. `tokens` on ActivityEntry. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `sources` | String[] | The filter groups `Activity/list` accepts in `sources`, in display order: `ai_tool`, `decryption`, `purge`, `session`, `bulk`, `unsubscribe`, `address_book`, `ai_help`. |
| `defaultLimit` | UnsignedInt | The page size when `limit` is absent (50). |
| `maxLimit` | UnsignedInt | The largest `limit` accepted (100). |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

```json
"urn:mailroom:activity": {
  "sources": ["ai_tool", "decryption", "purge", "session", "bulk", "unsubscribe", "address_book", "ai_help"],
  "defaultLimit": 50, "maxLimit": 100, "revision": 5, "stability": "stable"
}
```

## Methods

### Activity/list

Returns one page of the merged list, newest first. Page backwards in time by
passing the previous response's `next` as `before`. Entries that share a
timestamp are neither skipped nor repeated across pages.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | Optional. Omitted or the caller's own account id; any other value is `accountNotFound`. |
| `sources` | String[]\|null | Limit the list to these groups. Absent, `null` or empty means all. An unknown value is `invalidArguments`. |
| `since` | UTCDate\|null | Inclusive lower bound on the entry time (RFC 3339). |
| `until` | UTCDate\|null | Exclusive upper bound on the entry time. Must be after `since` when both are given. |
| `before` | String\|null | An opaque cursor: the `next` of a previous response. Anything else is `invalidArguments`. |
| `limit` | UnsignedInt\|null | 1 to 100. Absent means 50. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `list` | ActivityEntry[] | The page, newest first. |
| `next` | String\|null | Cursor for the following page; `null` at the end. |
| `limit` | UnsignedInt | The page size applied. |
| `covers` | Object | For each selected source, the time (UTCDate) of the oldest record that source holds for this user, or `null` when it holds none. It says how far back the list can go; short-retention sources such as sessions matter most. |

**Errors**

| Type | When |
|---|---|
| `invalidArguments` | Arguments are not a valid object; `limit` outside 1 to 100; `since` or `until` not an RFC 3339 date; `before` not a cursor from this list; an unknown `sources` value; `since` not before `until`. |
| `accountNotFound` | `accountId` is not the caller's own. |
| `serverFail` | The store failed. |
| `forbidden` | The caller is an API key (see below). |

**Who may call it**: a browser session, and a first-party app device. An API
key is refused (`forbidden`: the list records what keys and other sessions did,
including refusals and anomalies, and a key must not read the record of its own
detection). A refused key call is itself audited.

```json
["Activity/list", { "accountId": "01J0EXAMPLEACCOUNT0000000", "sources": ["ai_tool", "session"], "limit": 2 }, "c0"]
```

```json
["Activity/list", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "list": [
    { "id": "ai_tool:01J0EXAMPLEEVENT00000001", "kind": "ai_tool", "source": "ai_tool",
      "at": "2026-03-01T10:15:00Z", "outcome": "denied", "keyName": "Example script",
      "method": "Email/set", "reason": "scope", "purpose": null, "fingerprint": null,
      "device": null, "deviceKind": null, "browser": null, "system": null,
      "deviceName": null, "senderMissing": false, "count": null, "tokens": null,
      "object": { "type": "ApiKey", "id": "01J0EXAMPLEKEY0000000001", "exists": true } },
    { "id": "sign_in:01J0EXAMPLESESSION000001", "kind": "sign_in", "source": "session",
      "at": "2026-03-01T09:00:00Z", "outcome": null, "keyName": null, "method": null,
      "reason": null, "purpose": null, "fingerprint": null, "device": "Firefox on Linux",
      "deviceKind": "browser", "browser": "Firefox", "system": "Linux",
      "deviceName": null, "senderMissing": false,
      "count": null, "object": null }
  ],
  "next": "ZXhhbXBsZS1jdXJzb3I",
  "limit": 2,
  "covers": { "ai_tool": "2026-01-10T08:00:00Z", "session": "2026-02-20T12:00:00Z" }
}, "c0"]
```

## Objects

### ActivityEntry

| Property | Type | Description |
|---|---|---|
| `id` | String | `"<kind>:<id>"`, unique in the list. |
| `kind` | String | The branch the entry came from (see Vocabularies). |
| `source` | String | The filter group of the kind. Empty for an unknown kind. |
| `at` | UTCDate | When it happened. |
| `outcome` | String\|null | What happened; its values depend on `kind`. |
| `keyName` | String\|null | The AI key's name; for `app_device` the app's name; for `learned_sender` the sender, or the English words "a sender" when gone (see `senderMissing`); for `rule_apply` the rule's name; for `unsubscribe` the sender's address; for `lost_edit` the address book's name, which can be empty; for `ai_help` the language model's name. `null` when the key or rule no longer exists. |
| `method` | String\|null | For `ai_tool` the JMAP method called; for `ai_key` the audit action; for `app_device` the platform; for `learned_sender` the scope; for `unsubscribe` the host the request went to; for `ai_help` what it was for. |
| `reason` | String\|null | For a refused `ai_tool` call, why, from the server's fixed list (see Vocabularies). For `lost_edit`, why the edit did not get there: a [LostEdit](contacts.md#lostedit) `reason`. Always `null` for `app_device`. |
| `purpose` | String\|null | For `decryption`: `body` or `attachment`. For `ai_help`: `outside` when the text went to an outside company, or `local`. |
| `fingerprint` | String\|null | For `decryption`: the decrypting key's primary fingerprint. |
| `device` | String\|null | For sessions, a description such as "Firefox on Linux" (the raw user agent is never returned); for `app_device` "App on Device" in the app's own words, or "an app" when its session is gone. Always English: a client that shows other languages composes its own words from the next four properties and `keyName`. |
| `deviceKind` | String\|null | `browser` for `sign_in` and `sign_out`, `app` for `app_device`, else `null`. Added in revision 2. |
| `browser` | String\|null | For a browser, its product name, such as "Firefox"; `null` when none is recognized. Added in revision 2. |
| `system` | String\|null | For a browser, its system's product name, such as "Linux"; `null` when it or the browser is not recognized. Added in revision 2. |
| `deviceName` | String\|null | For an app, the name it gave the device; `null` when it gave none, or when its session is gone (`keyName` is then `null` too). Added in revision 2. |
| `senderMissing` | Boolean | True for a `learned_sender` entry whose sender is no longer on record. Added in revision 2. |
| `count` | Number\|null | How many things a bulk action touched; `null` when not recorded. For `ai_help`, how many messages' text was sent. |
| `tokens` | Number\|null | For `ai_help`: the tokens the call used, or could have used when the language model did not say. Added in revision 5. |
| `object` | Object\|null | What the entry concerns: `{ "type": String, "id": String, "exists": Boolean }`. `exists` is true only when the object is still there to link to. `null` when nothing. |

## Vocabularies

Clients must tolerate unknown values in every vocabulary below.

**Sources** (filter groups): `ai_tool`, `decryption`, `purge`, `session`,
`bulk`, `unsubscribe`, `address_book`, `ai_help`. The `sources` argument is closed: an
unknown source is `invalidArguments`. The list is in the capability object.

**Kinds**, with their source and what `outcome` means:

| Kind | Source | Meaning | `outcome` |
|---|---|---|---|
| `ai_tool` | `ai_tool` | A call by an API key or connected app that was refused, was not plainly ok, wrote, deleted or sent (routine reads are not listed). | `denied`, `rate_limited`, `over_budget`, `pending`, `approved`, `denied_by_user`, `expired`, `anomaly`, `ok` |
| `ai_key` | `ai_tool` | A key's lifecycle (created, updated, revoked, suspended, reactivated, and so on). | `null`; the audit action is in `method`, such as `api_key.create` |
| `decryption` | `decryption` | A message body or attachment was decrypted. | `decrypted`, `failed` |
| `purge` | `purge` | A message was permanently deleted. | `null` |
| `sign_in` | `session` | A browser signed in. | `null` |
| `sign_out` | `session` | A browser session ended (a session replaced by a new sign-in is not listed). | The reason: `signed_out`, `signed_out_elsewhere`, `refused`, `expired`, `refresh_reuse`, `code_replay` |
| `app_device` | `session` | A first-party app device signed in, signed out, had a refresh token reused or a code replayed, or was refused by the identity provider. | `device.sign_in`, `device.sign_out`, `device.refresh_reuse`, `device.code_replay`, `device.provider_refused` |
| `placement` | `bulk` | A learned-placement backfill or its undo, one entry per batch and direction. | `placement.backfill.move`, `placement.backfill.undo` |
| `rule_apply` | `bulk` | A rule applied to existing mail, or undone. | `rule.apply`, `rule.apply_undo` |
| `learned_sender` | `bulk` | Forget, trust or untrust of a sender for learned sorting. | `learned_sender.forget`, `learned_sender.trust`, `learned_sender.untrust` |
| `unsubscribe` | `unsubscribe` | A one-click unsubscribe request ([unsubscribe](unsubscribe.md)). The address it went to is not recorded, only the host. | `accepted`, `refused`, `unreachable`, or `pending` when no answer was recorded |
| `lost_edit` | `address_book` | An edit of a contact did not reach its address book card. What was edited is not in the entry: `AddressBook/lostEdits` has it. The entry goes when the edit is applied again or dismissed, or after 30 days. | `null` |
| `ai_help` | `ai_help` | A question sent to a language model ([assist](assist.md)). What was asked and answered is not recorded. | `ok`, `failed`, `cancelled`, or `pending` when it did not end in the ordinary way |

**`reason`** of a refused `ai_tool` call: `method`, `session_only`,
`restriction`, `arguments`, `scope`, `rate`, `budget`, `approval`,
`mass_delete`, `mass_send`, `pending_cap`.

**`object.type`**: `ApiKey`, `Email`, `Rule`, `SignedInDevice`, `Contact`.
The code does not state a closed set here; treat it as open.
