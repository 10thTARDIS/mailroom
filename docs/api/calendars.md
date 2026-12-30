---
urn: urn:mailroom:calendars
stability: experimental
revision: 1
---
# Calendars (`urn:mailroom:calendars`)

The calendars a person already has, beside their mail (ADR-085). They stay where they are:
Mailroom signs in to a CalDAV server, or reads a subscription link, and keeps a copy.
Invitations in a message are [another capability](calendar.md).

The session of an API key never has this capability.

`CalendarAccount` and `Calendar` are synced like other objects, with `/changes` and push. An
event is part of its calendar: when one is added, changed or removed, its `Calendar` is
reported as updated, and a client that shows events asks for them again.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.8.0 | The capability. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `maxAccounts` | UnsignedInt | Servers and links one person can connect (10). |
| `maxSyncedCalendars` | UnsignedInt | Calendars Mailroom keeps a copy of for one person (30). |
| `maxDays` | UnsignedInt | The longest stretch of time of one `CalendarEvent/between` (100). |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"experimental"`. |

```json
"urn:mailroom:calendars": {
  "maxAccounts": 10, "maxSyncedCalendars": 30, "maxDays": 100, "revision": 1, "stability": "experimental"
}
```

## Methods

Every method is **session-only**: a person in a browser. An API key is refused with
`forbidden` and a first-party app device with `browserRequired`.

Common to every method: `accountId` is optional and must be the caller's own account id
(any other value is `accountNotFound`).

### CalendarAccount/get

**Arguments**: `accountId`, and `ids` (String[] or null for all).

**Response**: `accountId`, `state`, `list` (by name) and `notFound`. Each account has:

| Property | Type | Description |
|---|---|---|
| `id` | Id | |
| `kind` | String | `server` or `link`. |
| `name` | String | |
| `serverUrl` | String | Of a link, only its host. |
| `username` | String | `""` for a link. |
| `allowedHosts` | String[] | Other hosts the person agreed to sign in to. |
| `state` | String | `ok`, `needsPassword`, `needsHost` or `error`. Nothing is synced while it needs something. |
| `stateDetail` | String | Why. For `needsHost`, the host. |
| `checkedAt` | UTCDate or null | |

The password and the link are never returned. Whoever has a link can read the calendar.

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden`, `serverFail`.

```json
["CalendarAccount/get", { "ids": null }, "c0"]
```

### CalendarAccount/changes

As in RFC 8620 section 5.2.

```json
["CalendarAccount/changes", { "sinceState": "s:4" }, "c1"]
```

### CalendarAccount/set

**Arguments**: `accountId`, `ifInState`, `create`, `update` and `destroy`, as in RFC 8620
section 5.3. An unknown property is refused.

| Property | Type | In | Description |
|---|---|---|---|
| `name` | String | both | 1 to 200 characters. Left out of a create: the calendar's own name for a link, or the host. |
| `serverUrl` | String | create | A host name or an `https` address. |
| `username` | String | create | |
| `password` | String | both | |
| `allowedHosts` | String[] | both | |
| `link` | String | both | A subscription link, `https://` or `webcal://`, in place of the four above. |

- Mailroom signs in, or reads the link, and saves the account only when that worked.
- A link's calendar syncs from the start. For a server, the person chooses with `Calendar/set`.
- A server's address and user name can't be changed: a stored password never goes to a server
  it was not typed for.
- **`destroy`** removes the account and Mailroom's copies. Nothing is sent to the server.

**SetErrors**: `invalidProperties`, `alreadyExists` (with `existingId`), `overQuota`, `notFound`,
and `validationFailed` with a `reason`:

| Reason | Meaning |
|---|---|
| `host` | The server sends you to another host, in `host`. Agree to it with `allowedHosts`. |
| `password` | The server refused the user name or password. |
| `authMethod` | The server does not accept a password. |
| `privateAddress` | The server has a private network address. An administrator can allow its name in `MAILROOM_PRIVATE_ADDRESS_BOOK_HOSTS`. |
| `insecure` | The server redirected to an address that is not `https`. |
| `notFound` | No calendars were found there. |
| `link` | The server does not know the link. |
| `notACalendar` | The link leads to something else. |
| `tooLarge` | The calendar is larger than Mailroom can keep. |
| `unreachable` | The server could not be reached, or its answer could not be read. |

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden`, `stateMismatch`,
`requestTooLarge`, `serverFail`.

```json
["CalendarAccount/set", { "create": {
  "a": { "serverUrl": "dav.example.com", "username": "ada", "password": "…" },
  "b": { "link": "webcal://calendar.example.com/holidays.ics" } } }, "c2"]
```

### Calendar/get

**Arguments**: `accountId`, and `ids` (String[] or null for all).

**Response**: `accountId`, `state`, `list` and `notFound`. Each calendar has:

| Property | Type | Description |
|---|---|---|
| `id` | Id | |
| `calendarAccountId` | Id | |
| `name` | String | `""` when it has none. |
| `color` | String or null | `#rrggbb`, as set at the server. |
| `syncEnabled` | Boolean | Mailroom keeps a copy of it. |
| `isShown` | Boolean | A client draws its events. |
| `isReadOnly` | Boolean | |
| `state` | String | `idle` (never synced), `ok` or `error`. |
| `stateDetail` | String | Why. |
| `unreadableEvents` | UnsignedInt | Events in it that can't be shown. Tell the person when it isn't 0. |
| `lastSyncedAt` | UTCDate or null | |

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden`, `serverFail`.

```json
["Calendar/get", { "ids": null }, "c3"]
```

### Calendar/changes

As in RFC 8620 section 5.2. An updated calendar can mean updated events.

```json
["Calendar/changes", { "sinceState": "s:17" }, "c4"]
```

### Calendar/set

**Arguments**: `accountId`, `ifInState` and `update`. Only `syncEnabled` and `isShown` can be
set, each to true or false. Switching `syncEnabled` off removes Mailroom's copy of the events.
Calendars are made and removed on their own server, so `create` and `destroy` are `forbidden`.

**SetErrors**: `invalidProperties`, `invalidPatch`, `overQuota`, `notFound`, `forbidden`.

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden`, `stateMismatch`, `serverFail`.

```json
["Calendar/set", { "update": { "01J0EXAMPLECALENDAR000001": { "syncEnabled": true } } }, "c5"]
```

### CalendarEvent/between

What happens in a stretch of time, with each day of a repeating event by itself.

**Arguments**

| Argument | Type | Description |
|---|---|---|
| `accountId` | Id | |
| `after` | UTCDate | Required. |
| `before` | UTCDate | Required. At most `maxDays` later. |
| `timeZone` | String | The person's time zone, such as `Europe/Berlin`, for events that name none. Left out: UTC. |
| `calendarIds` | Id[] or null | Only these. Left out or null: every calendar Mailroom has a copy of, shown or not. |

**Response**: `accountId`, `calendarState` (the state of `Calendar` it belongs to), `list` (by
start) and `incompleteCalendarIds`.

**`incompleteCalendarIds`** are the calendars of which something is missing, or may be: there is too
much in one, or an event repeats in a way Mailroom doesn't follow. Such an event is there once, at
its start. Tell the person which calendars they are. The others are whole: a calendar with too much
in it takes nothing from them.

| Property | Type | Description |
|---|---|---|
| `id` | String | Names this day of this event, for as long as it isn't changed. |
| `calendarId` | Id | |
| `uid` | String | The event's identifier in its calendar. An invitation to it has the same one. |
| `title`, `location` | String | Plain text from whoever made the event. |
| `start`, `end` | UTCDate or Date | `end` is the first moment after the event. |
| `isAllDay` | Boolean | `start` and `end` are dates, `2026-03-02`, the same in every time zone. |
| `isRecurring` | Boolean | It is one day of an event that repeats. |
| `isFree` | Boolean | It doesn't make the person busy. |

An all-day event is compared as if its days were in UTC. A client in another zone asks for a
day more on both sides.

**Errors**: `invalidArguments`, `accountNotFound`, `forbidden`, `requestTooLarge`, `serverFail`.

```json
["CalendarEvent/between", { "after": "2026-03-01T00:00:00Z", "before": "2026-04-01T00:00:00Z",
  "timeZone": "Europe/Berlin", "calendarIds": null }, "c6"]
```
