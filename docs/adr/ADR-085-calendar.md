# ADR-085: The calendar a person already has, beside their mail

**Status:** Proposed (v2.8.0).

## Context

Mailroom shows invitations and answers them (ADR-033), and knows nothing about the calendar they are for. So it can't say whether somebody is free, and an accepted invitation has to be added by hand.

The harms to avoid are **a changed or lost event** in a calendar other people rely on, **a second answer** to an organizer, and **a calendar that looks complete and isn't**.

## Decision

### 1. The person's calendar stays the original

Mailroom connects to a CalDAV server, or reads a subscription link, and keeps a copy. A link can only be read. When an event changed on both sides, the server's version wins and the person is told. Nothing is added by itself: only an invitation they accept, or an event they add.

A subscription link is a password: whoever has it can read the calendar. It is sealed and never logged.

### 2. An agenda, a week grid and a month grid

The first draft had only the agenda. The grids were chosen as well. They show the same events from the same request, so the three can't disagree.

### 3. Repeating events are shown, and not edited

"Only this one" and "this and all later ones" are where calendar programs do the most damage. Mailroom shows every occurrence and says where to change it.

### 4. Occurrences are worked out in one place, with ceilings

`internal/calendar` turns an event into its occurrences in a window. `internal/ical`, which reads invitations from anybody, still expands nothing. That part of ADR-033 stays.

- All rules of one calendar object share one ceiling of work: the days they look at, and the times turned into instants, which cost more in a zone the file describes itself. Such a zone is read once, and an event has at most 1,000 occurrences in a window.
- Rules that repeat within a day, or by week number or day of the year, are not followed. The first occurrence is shown.
- Whatever a ceiling or an unknown rule leaves out makes the result **incomplete**, and that is passed on, never dropped.
- Occurrences follow the clock on the wall in the event's own zone. A time the clocks skip is read with the offset from before the change, and one that comes twice is the first (RFC 5545 section 3.3.5).

*Rejected:* a library for the rules. The one we looked at in ADR-033 has no ceiling on its work, and the rules people use are about 300 lines. The results are compared with another program's, for hundreds of rules.

Each calendar has its share of the ceilings of a window. One that needs more gets another turn with what the others left. A subscription that is far too large, by accident or on purpose, takes nothing from the person's own calendars, and the answer names the calendars that are not whole.

### 5. One client for calendars and address books

CalDAV is CardDAV with other names in it. So the client of ADR-066 does both, and where the password may go, what lies inside a collection and how much a server may send are decided once. A list of tasks is a calendar to a server, and is left out. A calendar has at most 20,000 entries.

### 6. A copy that follows, and removes nothing by itself

- The copy is three tables: accounts, calendars and calendar objects. An object is one event with its changed occurrences, sealed. In the clear beside it is only what is needed to find it: its identifier, and when it can happen at the earliest and at the latest, so that a window reads few objects.
- An event has no type of its own in the change log. It is part of its calendar, and a sync appends one row for the calendar for each batch it stores. A client asks for its window again. One row for each event would be thousands for a first sync.
- A listing alone never removes an event. The event is asked for by itself first, since a server that is being restored lists little.
- An event that can't be read is kept and counted, and the person is told. Tasks and notes in a calendar are not counted.
- An event the server names and then doesn't give is asked for once more at the next sync. After that it counts as one that can't be read. Otherwise one broken event would keep the calendar at its old place for ever, and nobody would know.
- Switching a calendar off removes its copy, and each copy has a number. A sync that began with an earlier copy can't add to the next one.
- Badly made feeds give two events the same identifier. Both are stored. Inside one object of a server only the first is shown, and the calendar is said to be incomplete.
- A server is asked every 15 minutes and a link every hour. After a refused password nothing is tried until the person signs in again. Repeated failures wait longer, up to six hours, and are shown from the third.
- A subscription link has the whole calendar in one file, which is taken apart into events. Only those that changed are stored. A file without its end, or a web page in its place, changes nothing.
- Servers with a private address use the list of ADR-066, because the same server often has both.

*Rejected:* asking the server each time a calendar is opened. It is slow, it fails when the server does, and an invitation could not say whether it conflicts with something.

### 7. Not in this version

Google Calendar, event reminders, tasks, inviting guests, booking pages, shared calendars with permissions, and finding a time that suits everybody.

## Consequences

- What each service does is tested against servers in containers. Until somebody has used a real account, the guide says so.
- Reading, writing and the one answer to an invitation get their own sections here as they are built.
