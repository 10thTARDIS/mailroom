---
urn: urn:mailroom:calendar
stability: stable
revision: 1
---
# Calendar invitations (`urn:mailroom:calendar`)

Mailroom reads the calendar invitation, cancellation or reply that a message
carries, on the server, and shows it on `Email.calendarInvite` (a body property
that costs a list view nothing unless asked for). It also lets the person
answer an invitation (Accept, Maybe, Decline) with `Email/replyToInvite`, which
builds the reply, saves it as a draft and submits it through the same path as
`EmailSubmission/set`, so the send checks and Undo Send apply. Nothing here ever
answers an invitation on its own, and nothing fetches a URL the calendar names.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `maxCalendarSize` | UnsignedInt | The largest calendar, in bytes, that the server reads at all. A larger one yields `calendarInvite` of `{"problem": "tooLarge"}`. |
| `maxAttendees` | UnsignedInt | The most attendees kept per invitation. Attendees beyond it are dropped and `attendeesOmitted` reports how many. |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

```json
"urn:mailroom:calendar": { "maxCalendarSize": 262144, "maxAttendees": 100, "revision": 1, "stability": "stable" }
```

## Methods

### Email/replyToInvite

Answers one invitation. The server builds an iTIP REPLY as an iMIP message,
sent **from** the address the invitation was delivered to (which must be one of
the person's verified identities) and **to** the organiser. It saves the reply
as a draft, submits it (Undo Send applies), and records the answer so that
`calendarInvite.response` shows it afterwards. The draft, the submission and
the record are one transaction: an answer is never recorded for a refused send.

Errors are reported by the whole call; the method has no per-object results.

**Arguments**

| Name | Type | Required | Description |
|---|---|---|---|
| `accountId` | Id | no | The caller's own account id. Absent or empty means the caller's account; any other value is `accountNotFound`. |
| `emailId` | Id | yes | The message carrying the invitation. |
| `partstat` | String | yes | `"accepted"`, `"tentative"` or `"declined"` (any case). |
| `sendAt` | UTCDate or null | no | Passed to the submission as `EmailSubmission/set`'s `sendAt`. Absent means the ordinary send: now plus the server's Undo Send window. |

**Response**

| Name | Type | Description |
|---|---|---|
| `accountId` | Id | The account id. |
| `emailId` | Id | The id of the reply **draft** that was created (not the invitation's). |
| `partstat` | String | The answer, upper-cased: `"ACCEPTED"`, `"TENTATIVE"` or `"DECLINED"`. |
| `submission` | Object | The `EmailSubmission` object created for the reply, as `EmailSubmission/set` create returns it (urn:ietf:params:jmap:submission). |
| `newState` | String | The Email state after the reply draft was created. |

**Errors**

| Type | When |
|---|---|
| `invalidArguments` | The arguments do not parse; `emailId` is not an id; `partstat` is not one of the three values; or no such email. |
| `accountNotFound` | `accountId` is not the caller's. |
| `cannotReply` | An extension method error. The message carries no invitation; it is not an invitation (a cancellation or a reply); the event is cancelled (by its own method or status, or by a verified later cancellation); the organiser is missing or invalid; the invitation has no UID; it was not delivered to an address the person can send from; or saving the draft or creating the submission was refused (the description then carries the underlying reason). The description is written for the person. |
| `serverFail` | The server is not configured to send mail, the message's bytes could not be read, or a store error. |
| `forbidden` | An API key called it (see below). |
| `browserRequired` | Not returned: app devices may call this method. |

**Who may call it.** A person in the browser session and a first-party app
device. An API key may not (session-only: it sends mail outside
`EmailSubmission/set`, where the send limits and approvals live) and gets
`forbidden`.

Example request:

```json
["Email/replyToInvite", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "emailId": "01JEXAMPLEINVITE00000000000",
  "partstat": "accepted"
}, "c1"]
```

Example response:

```json
["Email/replyToInvite", {
  "accountId": "01JEXAMPLEACCOUNT0000000000",
  "emailId": "01JEXAMPLEDRAFT000000000000",
  "partstat": "ACCEPTED",
  "submission": { "id": "01JEXAMPLESUBMISSION00000000", "emailId": "01JEXAMPLEDRAFT000000000000" },
  "newState": "s42"
}, "c1"]
```

## Objects

### Email.calendarInvite

A property of `Email`, returned by `Email/get` only when asked for by name. It
is `null` when the message carries no calendar (and also for a published
calendar or a task, which is not an invitation). When a calendar was present but
could not be read it is `{"problem": "tooLarge"}` or `{"problem": "unreadable"}`
and nothing else. Otherwise:

| Property | Type | Description |
|---|---|---|
| `problem` | null | Always `null` when the invitation was read. |
| `method` | String | The iTIP method: `"REQUEST"` (an invitation), `"CANCEL"` or `"REPLY"`. |
| `uid` | String or null | The event identifier. |
| `sequence` | UnsignedInt | The revision number of the event. |
| `status` | String or null | The event's status (for example `"CANCELLED"`). |
| `summary` | String | The title. |
| `location` | String or null | Where. |
| `start` | EventTime or null | When it starts. |
| `end` | EventTime or null | When it ends. |
| `organizer` | EventAddress or null | The organiser. |
| `attendees` | EventAttendee[] | Up to `maxAttendees` attendees. |
| `attendeesOmitted` | UnsignedInt | How many attendees were dropped for the bound. |
| `recurrence` | Recurrence or null | A summary of the repeat rule. The server never generates occurrences. |
| `recurrenceId` | EventTime or null | Which instance of a repeating event this message is about. |
| `cancelled` | Boolean | The message is a cancellation, the status is cancelled, or a verified later cancellation names the event. |
| `verified` | Boolean | Whether this message is authenticated as coming from the person it speaks for (the organiser; for a REPLY, the attendee). An unverified message still shows its own card, and changes no other. |
| `cancelledByEmailId` | Id or null | The verified message that cancels this invitation. |
| `newerEmailId` | Id or null | A verified later version of the event (higher sequence). |
| `updatesEmailId` | Id or null | The earlier invitation this message updates. |
| `response` | Object or null | The person's own recorded answer (never for a REPLY): `partstat` (`"ACCEPTED"`, `"TENTATIVE"` or `"DECLINED"`), `sequence`, `respondedAt` (UTCDate), `submissionId` (Id or null), `emailId` (Id or null). |
| `canReply` | Boolean | Whether `Email/replyToInvite` can answer it now. |
| `cannotReplyReason` | String or null | Why not, when `canReply` is false. |

Only a **verified** other version can cancel or supersede an invitation
(`cancelledByEmailId`, `newerEmailId`); an unverified earlier request can still
be named in `updatesEmailId`.

**EventTime**: `kind` (`"utc"`, `"date"` or `"floating"`), `utc` (UTCDate, when
kind is `utc`), `date` (`YYYY-MM-DD`, when `date`, an all-day event), `local`
(`YYYY-MM-DDTHH:MM:SS`, when `floating`), `timeZone` (String or null); the
fields not for the kind are `null`.

**EventAddress**: `name` (String or null), `email` (String).

**EventAttendee**: `name`, `email`, `partstat` (the attendee's participation
status as sent, for example `"ACCEPTED"`, `"NEEDS-ACTION"`), `role`.

**Recurrence**: `freq` (String or null, for example `"WEEKLY"`), `interval`,
`count` (UnsignedInt or null), `until` (EventTime or null), `byDay` (String[]),
`text` (String; a readable form of the rule, as written by the server; the code
does not fix its wording).

## Vocabularies

Clients must tolerate unknown values in each.

- `cannotReplyReason` and the corresponding `cannotReply` error condition:
  `"notAnInvitation"`, `"cancelled"`, `"noOrganizer"`, `"noUid"`,
  `"notAddressedToYou"`.
- `calendarInvite.problem`: `"tooLarge"`, `"unreadable"`.
- `calendarInvite.method`: `"REQUEST"`, `"CANCEL"`, `"REPLY"`.
- `EventAttendee.role`: `"CHAIR"`, `"REQ-PARTICIPANT"`, `"OPT-PARTICIPANT"`,
  `"NON-PARTICIPANT"` (an unrecognised role is reported as `"REQ-PARTICIPANT"`).
- `EventTime.kind`: `"utc"`, `"date"`, `"floating"`.
