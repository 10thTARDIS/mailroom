# ADR-083: Scheduled bundles

- **Status:** Accepted (2026-12-29, maintainer decision to build it).
- **Issue:** #336 (parent #7)
- **Amends:** ADR-065 section 5, which left this for later.
- **Builds on:** ADR-065 (bundles), ADR-049 (the stored resolved area), ADR-016 (notifications).

## Context

Some people want their newsletters once a day. ADR-065 left it out because it changes what the Inbox's counts mean, and because of time zones. It also asked how a waiting message shows in search and in other apps.

The harm to avoid is still **wanted mail hidden**: mail that waits for ever, or mail somebody is looking for and can't find.

## Decision

### 1. One time, on chosen days

A bundle can have a `schedule`: a local time, days of the week and a time zone, the form quiet hours have. The time follows the clock on the wall. A time that the clock skips happens right after the gap, and one that comes twice happens once.

### 2. Waiting is only about the Inbox

A waiting message is out of the Inbox, its counts and the notifications. It is everywhere else: search, folders, the conversation, the API, webhooks, and other mail apps, because nothing changes at the mail provider. The bundle says how many messages wait and until when, also when it has nothing else to show, and **Show now** brings them in.

### 3. What never waits

- **Mail from a VIP**, which also always notifies.
- **Mail a person files in the bundle.** They just put it there.
- **Mail that leaves the bundle** while it waits. The wait belongs to the bundle.
- **Mail that was in the Inbox** before the schedule was turned on.

### 4. Waiting is worked out, not written

A message waits when three things hold: a bundle with a schedule took it in on arrival (`messages.held_on_arrival`), it is still in that bundle, and it came in after the bundle's `delivered_through`. Delivering moves that one time forward and appends one Area change row. No message changes, so there is nothing to append for one.

*Rejected:* snoozing each message until the time. It would write two changes for every newsletter, put them all in the Snoozed list, and mix up what the person snoozed with what the bundle did.

### 5. A missed time is made up for once

What is due is worked out from the last delivery, not kept in the job. A time that passes while the server is down is delivered at the next start, once. If a schedule's time zone is one the server doesn't know any more, its mail comes in at once.

### 6. One notification

If the bundle has **Notify me** on, its delivery is one notification with the count and the bundle's name. Each device's own choice, the mail account's switch and quiet hours hold as for new mail. With **Notify me** off, the mail just appears.

### 7. Auto-archive waits as well

An area's auto-archive counts from a message's arrival. A bundle that archives after three days and comes in once a week would archive mail as it shows it. So a message that waited gets a week more, which is the longest a schedule can make it wait.

## Consequences

- `Area` gets `schedule` and `nextDeliveryAt`, the summary rows get `held`, and `Area/deliverNow` is new (`urn:mailroom:desk` revision 10).
- The rule is in the one definition of "in the Inbox" (`deskLiveSQL`), so the list, the counts and auto-archive can't disagree about it.
- An app that doesn't know about schedules shows the bundle without the waiting mail, and without saying so. The mail comes in at its time.
