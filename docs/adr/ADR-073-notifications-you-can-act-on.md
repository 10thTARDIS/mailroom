# ADR-073: Notifications for each message, with Archive and Reply

- **Status:** Accepted on 2026-12-26 (Q168: yes, off until it is turned on for a device).
- **Issue:** #364 (parent #9). Carried out by #365 and #366.
- **Builds on:** ADR-016 (Web Push), ADR-048 (sessions), `internal/notify` (modes and quiet hours).

## Context

A new-mail notification says how many messages arrived and nothing else. It names no message, so there is nothing to archive or reply to. Doing either from the notification needs one notification for each message, and that raises two questions: what a locked screen may show, and with what authority the button acts.

The text travels encrypted to the browser (RFC 8291). The push service sees that something was sent and when, but not what. Anyone who can see the screen can read it.

## Decision

### 1. A choice for each device, off by default (Q168)

- Settings → **Notifications** gets **Show who wrote and the subject**, for this device. A phone that lies on a desk and a computer at home can differ.
- Off, a notification stays the count it is today.
- It changes what a notification *says*, never *which* mail notifies. The device's mode, quiet hours, VIPs, muted conversations, bundles and accounts decide that first, as now.

### 2. What it says

- Title: the sender. Text: the subject. Never any of the message's body.
- The sender follows the rule of the message list: when a name could be taken for someone else, the address is shown with it. Characters that change the direction of text are removed. Both are cut, the sender at 80 characters and the subject at 200, so that the whole stays far below the push service's 4,096 bytes.
- The id of the message, so that the button knows which. An id opens nothing without the user's sign-in.
- At most **three** messages from one pass of the sync. Four or more become one notification with the count: a phone that has been off should not buzz forty times.

### 3. The button acts with the browser's own sign-in

#364 suggested a single-use token for each action. This ADR decides against it.

- The service worker belongs to the same site as the app, so its requests carry the session cookie whether we want that or not. A token would not take any authority away from it.
- A token would be a second way to change mail without a session. It would need its own table, expiry, replay protection and revocation, each of which can be wrong.
- With the session, everything that holds for the app holds here: the CSRF guard, row-level security, the change log, writeback, and Activity.

Archive asks for the message's mailboxes first and moves it only when it is still in the Inbox. Reply opens the app with a reply to that message. It sends nothing by itself.

A native app (#95) uses its own device token (ADR-061) for the same two calls, so nothing here is only for browsers.

### 4. When it cannot

| Case | What happens |
|---|---|
| Pressed twice, or replayed | The second finds the message out of the Inbox and says "Already handled" |
| Moved or deleted since | The same |
| Signed out, or the session ended or was revoked | The server refuses it. The app opens to sign in, and nothing is moved |
| Another person signed in to this browser since | The message is not theirs, so the server says there is no such message. The notification closes without saying more |
| No connection | "Not archived. Open Mailroom to try again." It is not queued: an archive that happens hours later would surprise |
| The browser shows no buttons, as on an iPhone | Pressing the notification opens the message |
| An old payload, or an action the worker does not know | The app opens |

Signing out already deletes the registration, so no new notification follows. Ones already on the screen are closed by the app as it signs out.

## Rejected

| Alternative | Why |
|---|---|
| A single-use token for each action | Section 3 |
| On by default | Senders and subjects would appear on locked screens the day of the upgrade, without anyone asking for it |
| One setting for all devices | The risk is the place the screen is in, which differs |
| The first lines of the message | More on a locked screen, and codes and links are there |
| Delete as a button | A slip on a locked phone should be easy to take back. Archive is |

## Consequences

- #365 becomes smaller: the setting, the payload and the limit of three, but no token and no new endpoint. Its token tests are replaced by the cases in section 4.
- Counting messages for a mode is no longer enough. The notifier needs to know which ones a device is told about.
