---
urn: urn:mailroom:push
stability: stable
revision: 2
---
# Web Push registration (`urn:mailroom:push`)

Lets a web browser register for Web Push notifications of new mail, choose
how chatty its notifications are, and unregister. The capability object carries
the server's VAPID public key, which the browser needs to subscribe. A
registration is device state read on demand: it is not a synced object, so
there is no `WebPushSubscription/changes`, no `state` and no `queryState`.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |
| 2 | 2.5.0 | `showMessage` on WebPushSubscription. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `vapidPublicKey` | String | The server's VAPID `applicationServerKey`, to pass to the browser's `pushManager.subscribe`. Empty string when push is not configured on this server. Live instance state, not a constant. |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

```json
"urn:mailroom:push": { "vapidPublicKey": "BExampleVapidKeyNotReal", "revision": 2, "stability": "stable" }
```

## Methods

Both methods are **session-only**. An API key is refused (`forbidden`, "push
devices are registered by a browser"). A first-party app device is refused with
`browserRequired` (an app registers for native push through its own method, not
this one). Only a browser session may call them.

### WebPushSubscription/get

Lists the caller's push registrations. Never returns the endpoint URL or the
encryption keys: those are write-only.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | Optional. Omitted or the caller's own account id; any other value is `accountNotFound`. |
| `ids` | String[]\|null | The registrations to fetch. `null` or absent means all of them. |
| `properties` | String[]\|null | Properties to return. `id` is always returned. `null` or absent means all. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `list` | WebPushSubscription[] | The registrations found. |
| `notFound` | String[] | Requested ids that do not exist, including ids that are not valid. |

(There is no `state` property.)

**Errors**: method errors `invalidArguments` (arguments are not a valid object),
`accountNotFound`, `serverFail`, `forbidden` (API key), `browserRequired` (app
device).

**Who may call it**: a browser session only.

```json
["WebPushSubscription/get", { "accountId": "01J0EXAMPLEACCOUNT0000000", "ids": null }, "c0"]
```

```json
["WebPushSubscription/get", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "list": [{ "id": "01J0EXAMPLEPUSHSUB0000000", "deviceName": "Laptop", "notifyMode": "all", "showMessage": false,
             "createdAt": "2026-03-01T09:30:00Z", "expiredAt": null }],
  "notFound": []
}, "c0"]
```

### WebPushSubscription/set

Registers, changes the notification mode of, or removes push registrations.
There is no `ifInState`, `oldState` or `newState`.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | As above. |
| `ifInState` | String\|null | Accepted and ignored: there is no state. |
| `create` | Id[WebPushSubscription create] | Creation id to object (below). |
| `update` | Id[PatchObject] | Registration id to patch. Only `notifyMode` and `showMessage` may be patched. |
| `destroy` | String[] | Registration ids to remove. |

A create object:

| Property | Type | Required | Description |
|---|---|---|---|
| `endpoint` | String | yes | The push service URL from the browser's subscription. Must be an `https` URL the server is willing to contact (loopback, private and metadata addresses are refused). |
| `keys` | Object | yes | `{ "p256dh": String, "auth": String }`, both required, from the browser's subscription. Write-only. |
| `deviceName` | String | no | A label for the device. |
| `notifyMode` | String | no | One of `all`, `above_line`, `vip`, `above_line_or_vip`. Absent: a new registration gets `all`, and a re-registration keeps its current mode. |
| `showMessage` | Boolean | no | Whether new-mail notifications name the sender and subject. Absent: a new registration gets `false`, and a re-registration keeps its current value. (Revision 2.) |

Creating an endpoint that is already registered upserts: the existing id is
returned and the keys are replaced. The registration is tied to the browser
session that made it, and signing that session out deletes it.

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `created` | Id[WebPushSubscription] | The new or upserted registration: `id`, `deviceName`, `notifyMode`, `showMessage`, `createdAt`, `expiredAt`. Never the endpoint or keys. |
| `updated` | Id[null] | Updated ids, each mapping to `null`. |
| `destroyed` | String[] | Removed ids. |
| `notCreated`, `notUpdated`, `notDestroyed` | Id[SetError] | Per-object failures. |

**Errors**

Method errors: `invalidArguments`, `accountNotFound`, `serverFail`, `forbidden`
(API key), `browserRequired` (app device).

Set errors:

| Type | When |
|---|---|
| `invalidProperties` | Create: `endpoint` missing or not a permitted URL, `keys.p256dh` or `keys.auth` missing, or `notifyMode` not one of the four modes (`properties` names the field). Update: a property other than `notifyMode` and `showMessage`, or an invalid value for one of them. A create that is not a JSON object also gets this type. |
| `invalidPatch` | Update: the patch is not a JSON object. |
| `notFound` | Update or destroy: the id is not a valid id or names no registration of the caller. |
| `forbidden` | Create: the store refused the registration (the description carries its reason). |

An empty patch is a successful no-op. The server does not say when a push
endpoint has gone stale; `expiredAt` is `null` unless the server has marked it
expired.

**Who may call it**: a browser session only.

```json
["WebPushSubscription/set", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "create": { "k1": {
    "endpoint": "https://push.example.net/send/abc123",
    "keys": { "p256dh": "BExampleP256dhNotReal", "auth": "ExampleAuthNotReal" },
    "deviceName": "Laptop", "notifyMode": "above_line" } },
  "update": { "01J0EXAMPLEPUSHSUB0000001": { "notifyMode": "vip", "showMessage": true } },
  "destroy": ["01J0EXAMPLEPUSHSUB0000002"]
}, "c1"]
```

```json
["WebPushSubscription/set", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "created": { "k1": { "id": "01J0EXAMPLEPUSHSUB0000003", "deviceName": "Laptop", "notifyMode": "above_line",
                       "showMessage": false, "createdAt": "2026-03-01T09:30:00Z", "expiredAt": null } },
  "updated": { "01J0EXAMPLEPUSHSUB0000001": null },
  "destroyed": ["01J0EXAMPLEPUSHSUB0000002"],
  "notCreated": {}, "notUpdated": {}, "notDestroyed": {}
}, "c1"]
```

## Objects

### WebPushSubscription

| Property | Type | Description |
|---|---|---|
| `id` | String | Registration id. |
| `deviceName` | String | The label given at registration (may be empty). |
| `notifyMode` | String | What the device is notified about (see Vocabularies). Settable. |
| `showMessage` | Boolean | Whether its new-mail notifications name the sender and the subject. Settable. (Revision 2.) |
| `createdAt` | UTCDate | When it was registered. |
| `expiredAt` | UTCDate\|null | When the server marked it expired, else `null`. |

`endpoint` and `keys` are write-only and never returned. Clients must tolerate
unknown properties.

## What a notification contains

The push is encrypted to the browser (RFC 8291) and its text is a JSON object.

| Property | Type | Description |
|---|---|---|
| `title`, `body` | String | What to show. |
| `url` | String | Where a press leads, a path on this server. |
| `tag` | String | Optional. A later notification with the same tag replaces the earlier one. |
| `ref` | String | Optional. The Email id, when the notification is about one message. |
| `actions` | Object[] | Optional. Buttons, each `{ "action": String, "title": String }`. The actions are `archive` and `reply`. |
| `said` | Object | Optional. What to show after a button: `handled` when the message is no longer in the Inbox, `failed` when it could not be archived. |

With `showMessage` off, new mail is one notification with the number of messages.
With it on, up to three messages that arrive together get one notification each:
`title` is the sender and `body` the subject, never any of the message's text.
More than three are one notification with the number. `showMessage` never changes
which messages notify.

A button carries no authority of its own. The client acts with its own sign-in,
through `Email/get` and `Email/set`.

## Vocabularies

`notifyMode` is a closed set on write: the server refuses anything else.

| Value | Meaning |
|---|---|
| `all` | Every new message (the default). |
| `above_line` | Only messages ranked above the importance line. |
| `vip` | Only messages from VIP senders. |
| `above_line_or_vip` | Either of the above. |

Clients must tolerate unknown values when reading `notifyMode`: a later revision
may add modes. Per-account push is a separate switch, `notifyPush` on the
Account object (see `urn:mailroom:accounts`).
