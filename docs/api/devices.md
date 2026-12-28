---
urn: urn:mailroom:devices
stability: stable
revision: 3
---
# Signed-in devices (`urn:mailroom:devices`)

Lists the places the person is signed in (their browsers and their first-party
Mailroom apps) and signs them out. Signing a device out ends its session and
deletes the Web Push registrations made from it. A device is operational data
read on demand: it is not a synced object, so there is no
`SignedInDevice/changes`. The capability object carries no properties of its own
beyond `revision` and `stability`.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |
| 2 | 2.3.0 | `browser`, `system` and `deviceUnnamed` on SignedInDevice: the facts behind `description`, so a client can say them in the reader's language. |
| 3 | 2.5.0 | `AppDevice/setPush`: an app registers the phone it runs on for notifications. `AppDevice/collect`: a phone that nothing can send to fetches them. `push` on SignedInDevice. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

```json
"urn:mailroom:devices": { "revision": 3, "stability": "stable" }
```

## Methods

### SignedInDevice/get

Lists every live session of the caller: browsers and app devices. An app
device whose newest refresh token has expired is still listed, with
`expired: true`, so the person can see and remove it.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | Optional. Omitted or the caller's own account id; any other value is `accountNotFound`. |
| `ids` | String[]\|null | Must be `null` or absent. Any other value is not supported: every requested id is returned in `notFound` and `list` is empty. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `state` | String | A digest of the listed ids (it starts with `d`). It changes when a device is added or removed. There is no `/changes`: re-fetch the list when it matters. |
| `list` | SignedInDevice[] | The live sessions. |
| `notFound` | String[] | The ids passed in `ids`, if any (see above). |

**Errors**: method errors `invalidArguments`, `accountNotFound`, `serverFail`,
`forbidden` (API key).

**Who may call it**: a browser session, and a first-party app device. An API key
is refused (`forbidden`: signed-in devices are a person's sessions; a key is not
one and must never end one).

```json
["SignedInDevice/get", { "accountId": "01J0EXAMPLEACCOUNT0000000", "ids": null }, "c0"]
```

```json
["SignedInDevice/get", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "state": "d0123456789ab",
  "list": [
    { "id": "01J0EXAMPLESESSION000001", "description": "Firefox on Linux",
      "createdAt": "2026-02-01T08:00:00Z", "lastSeenAt": "2026-03-01T09:30:00Z",
      "lastAddr": "192.0.2.10", "isCurrent": true, "kind": "browser", "expired": false,
      "browser": "Firefox", "system": "Linux", "push": null },
    { "id": "01J0EXAMPLESESSION000002", "description": "Example Mail App on Example phone",
      "createdAt": "2026-02-10T18:00:00Z", "lastSeenAt": "2026-03-01T07:00:00Z",
      "lastAddr": "192.0.2.20", "isCurrent": false, "kind": "app", "expired": false,
      "browser": null, "system": null, "push": null,
      "clientName": "Example Mail App", "clientHost": "app.example.com",
      "deviceName": "Example phone", "platform": "ios" }
  ],
  "notFound": []
}, "c0"]
```

### SignedInDevice/set

Signs devices out. Only `destroy` does anything.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | As above. |
| `ifInState` | String\|null | Accepted and ignored. |
| `create` | Object | Every entry is refused. |
| `update` | Object | Every entry is refused. |
| `destroy` | String[] | Session ids to sign out. The literal `"*others*"` signs out every session except the one making the request. |

Destroying the current session by its id is allowed and equals signing out here:
this request succeeds and the next one is a 401. The response does not clear the
browser's cookie.

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `created` | Object | Always `{}`. |
| `updated` | Object | Always `{}`. |
| `destroyed` | String[] | Ids of the sessions that were ended, including those ended by `"*others*"`, each once. |
| `notCreated`, `notUpdated`, `notDestroyed` | Id[SetError] | Per-object failures. |

(There is no `oldState` or `newState`.)

**Errors**

Method errors: `invalidArguments`, `accountNotFound`, `serverFail`, `forbidden`
(API key).

Set errors:

| Type | When |
|---|---|
| `forbidden` | In `notCreated`: devices are created by signing in. In `notUpdated`: a signed-in device cannot be changed. In `notDestroyed`: an app device asked to sign out any session other than its own (including `"*others*"`). |
| `notFound` | In `notDestroyed`: the id is not a valid id, is already signed out, is unknown, or is not the caller's. |

**Who may call it**: a browser session may sign out any of the person's
devices. A first-party app device may sign **itself** out and no other session;
anything else it asks is a `forbidden` set error. An API key is refused.

```json
["SignedInDevice/set", { "accountId": "01J0EXAMPLEACCOUNT0000000", "destroy": ["01J0EXAMPLESESSION000002"] }, "c1"]
```

```json
["SignedInDevice/set", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "created": {}, "updated": {},
  "destroyed": ["01J0EXAMPLESESSION000002"],
  "notCreated": {}, "notUpdated": {}, "notDestroyed": {}
}, "c1"]
```

### AppDevice/get

Describes the calling first-party app's own device. Only an app's device token
reaches it.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | Optional. Omitted or the caller's own account id; any other value is `accountNotFound`. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `device` | SignedInDevice | This device, with `isCurrent` true. |

**Errors**: method errors `invalidArguments`, `accountNotFound`, `serverFail`,
and `forbidden` when the caller is not a first-party app device ("available only
to the Mailroom app": a browser session, an API key or an OAuth agent token), or
when the device has been signed out in the meantime ("this device is no longer
signed in").

**Who may call it**: a first-party app device only.

```json
["AppDevice/get", { "accountId": "01J0EXAMPLEACCOUNT0000000" }, "c2"]
```

```json
["AppDevice/get", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "device": { "id": "01J0EXAMPLESESSION000002", "description": "Example Mail App on Example phone",
              "createdAt": "2026-02-10T18:00:00Z", "lastSeenAt": "2026-03-01T07:00:00Z",
              "lastAddr": "192.0.2.20", "isCurrent": true, "kind": "app", "expired": false,
              "browser": null, "system": null, "push": null,
              "clientName": "Example Mail App", "clientHost": "app.example.com",
              "deviceName": "Example phone", "platform": "ios" }
}, "c2"]
```

### AppDevice/setPush

Registers the phone the calling app runs on for notifications of new mail,
changes what it is told, or stops. It acts on the caller's own device and takes no
device id. A device has at most one registration.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | Optional. Omitted or the caller's own account id; any other value is `accountNotFound`. |
| `push` | Object\|null | Required. `null` stops notifications on this device. An object registers or changes, as below. |

Properties of `push`. An unknown one is refused.

| Property | Type | Description |
|---|---|---|
| `endpoint` | String | The Web Push endpoint, from the phone's distributor or from the publisher's relay. `https` only, at a public address. Together with `keys`; replaces what the device had. |
| `keys` | Object | `p256dh` (the P-256 public key) and `auth` (16 bytes), both base64url. Write-only. |
| `collect` | Boolean | `true`, instead of `endpoint` and `keys`: nothing can send to this phone, so it fetches its notifications with `AppDevice/collect`. Replaces what the device had. |
| `notifyMode` | String | `all`, `above_line`, `vip` or `above_line_or_vip`, as on [WebPushSubscription](push.md). |
| `showMessage` | Boolean | Whether notifications name the sender and the subject. |

- Without `endpoint` and `keys`, and without `collect`, only the choices given change.
- An absent `notifyMode` or `showMessage` keeps what the device had. A first
  registration gets `all` and `false`.
- Create the endpoint with the server's `vapidPublicKey`, from the
  [`urn:mailroom:push`](push.md) capability.

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `push` | DevicePush\|null | The registration as it now is. |

**Errors**: method errors `invalidArguments` (nothing is stored), `accountNotFound`,
`serverFail`, and `forbidden` when the caller is not a first-party app device, when
the device has been signed out in the meantime, or when notifications are not set up
on the server.

**When it ends**: signing the device out deletes the registration in the same
transaction. A device whose sign-in has lapsed (`expired`) gets no notifications.
When the push service says that the endpoint is gone, `expiredAt` is set and nothing
more is sent: register again.

**Who may call it**: a first-party app device only.

```json
["AppDevice/setPush", {
  "push": { "endpoint": "https://push.example.com/send/abc",
            "keys": { "p256dh": "BExampleKeyNotReal", "auth": "ExampleNotReal" },
            "showMessage": true }
}, "c3"]
```

```json
["AppDevice/setPush", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "push": { "id": "01J0EXAMPLEPUSH0000000001", "notifyMode": "all", "showMessage": true, "collects": false,
            "createdAt": "2026-03-01T07:00:00Z", "expiredAt": null }
}, "c3"]
```

### AppDevice/collect

Fetches the notifications that wait for a phone registered with `collect`. Which mail
notifies, and what each notification says, was decided when the mail came, as for every
other device.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | Optional, as above. |
| `shown` | String[] | Optional. The ids of notifications the phone has shown, or does not need to: they are removed. At most 100. An unknown id is ignored. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `push` | DevicePush\|null | The device's registration. `null` when it has none, for example because it was removed in a browser. |
| `list` | Object[] | What waits, oldest first: `id`, and `notification`, the same object that is pushed to other devices. |

- A notification stays until the phone says that it was shown. Show it, then send its id
  with the next call.
- At most 20 wait of each kind (mail, security alerts, other notices), for at most three days. One about a message that has been read is
  removed. New messages that are only counted become one notification with the sum.
- Signing the device out removes what waits.

**Errors**: `invalidArguments`, `accountNotFound`, `serverFail`, and `forbidden` when the
caller is not a first-party app device.

```json
["AppDevice/collect", { "shown": ["01J0EXAMPLENOTE0000000001"] }, "c4"]
```

```json
["AppDevice/collect", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "push": { "id": "01J0EXAMPLEPUSH0000000001", "notifyMode": "all", "showMessage": false, "collects": true,
            "createdAt": "2026-03-01T07:00:00Z", "expiredAt": null },
  "list": [{ "id": "01J0EXAMPLENOTE0000000002",
             "notification": { "title": "New mail", "body": "2 new messages in Work", "url": "/" } }]
}, "c4"]
```

## Objects

### DevicePush

| Property | Type | Description |
|---|---|---|
| `id` | String | The id of the registration. A browser finds the same one in `WebPushSubscription/get` and can change or remove it there. |
| `notifyMode` | String | What the device is told about. |
| `showMessage` | Boolean | Whether its notifications name the sender and the subject. |
| `collects` | Boolean | Whether the phone fetches its notifications (`AppDevice/collect`). |
| `createdAt` | UTCDate | When it was registered. |
| `expiredAt` | UTCDate\|null | When the push service said that the endpoint is gone. |

Never the endpoint and never the keys.

### SignedInDevice

| Property | Type | Description |
|---|---|---|
| `id` | String | The session id. |
| `description` | String | For a browser, "Browser on System" derived from its user agent, such as "Firefox on Linux" ("Unknown browser" when none is recognized); the raw user agent is never returned. For an app, "`clientName` on `deviceName`". Always English: a client that shows other languages composes its own words from the properties below. |
| `createdAt` | UTCDate | When the device signed in. |
| `lastSeenAt` | UTCDate | When it was last seen. |
| `lastAddr` | String | The last network address it was seen from (may be empty). |
| `isCurrent` | Boolean | True for the session making this request. |
| `kind` | String | `browser` or `app`. |
| `expired` | Boolean | True for an app whose newest refresh token has expired: listed, but refused if it calls. Always false for a browser. |
| `clientName` | String | App only: the app's name, as it supplied it (text, never markup). Absent for a browser. |
| `clientHost` | String | App only: the host of the app's published metadata document. Absent for a browser. |
| `deviceName` | String | App only: the device's name, as the app supplied it, or "Unnamed device" when it gave none (see `deviceUnnamed`). Absent for a browser. |
| `deviceUnnamed` | Boolean | App only: true when the app gave no device name. Absent otherwise. Added in revision 2. |
| `platform` | String | App only: the platform. Absent for a browser. |
| `browser` | String\|null | The browser's product name, such as "Firefox". `null` when none is recognized, and for an app. Added in revision 2. |
| `system` | String\|null | The system's product name, such as "Linux". `null` when it or the browser is not recognized, and for an app. Added in revision 2. |
| `push` | DevicePush\|null | What the device registered for notifications; `null` when nothing. Added in revision 3. |

## Vocabularies

Clients must tolerate unknown values in every vocabulary below, and unknown
properties on a SignedInDevice.

- `kind`: `browser`, `app`.
- `platform` (apps): `ios`, `android`, `macos`, `windows`, `linux`, `other`.
