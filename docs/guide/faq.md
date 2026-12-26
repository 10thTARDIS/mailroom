<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Frequently asked questions

Short answers to the questions new users ask most.

**Questions:** [Where is my mail?](#where-is-my-mail-stored) · [Can I use my phone's mail app?](#can-i-still-use-my-phones-mail-app) · [If Mailroom is down?](#what-happens-if-mailroom-is-down) · [Images blocked](#why-are-images-blocked) · [Attachment withheld](#why-was-an-attachment-withheld) · [Why this area?](#why-did-a-message-land-in-this-area) · [Undo](#how-do-i-undo-something) · [Learned sorting](#how-do-i-stop-mailroom-learning-where-i-file-things) · [AI](#does-it-send-my-mail-to-an-ai) · [Operator](#can-the-person-who-runs-mailroom-read-my-mail) · [Missing mail](#why-is-mail-missing-or-late) · [Says offline](#why-does-mailroom-say-offline-when-my-connection-is-fine) · [Offline reading](#can-i-read-my-mail-without-a-connection) · [Notifications](#why-am-i-not-getting-notifications) · [Delete my data](#how-do-i-export-or-delete-my-data)

## Where is my mail stored?

With your mail provider, as always. Mailroom keeps an in-sync copy on its server, stored encrypted, and writes your changes back to the provider. Mailroom is never a mail server itself.

## Can I still use my phone's mail app?

Yes. Your provider still holds your mail, so any mail app works alongside Mailroom.

- **Sync both ways:** read and unread, stars, and archiving.
- **Mailroom only:** areas, muting, and labels marked "stays in Mailroom".

## What happens if Mailroom is down?

Your mail is safe at your provider, and your other mail apps keep working. Your provider sends any out-of-office reply, so that keeps working too. In Mailroom, changes you make while it cannot reach its server are queued ("Offline — changes are queued") and sent when it is back.

## Why are images blocked?

Pictures in email can tell the sender you opened it. Choose **Show remote content** for one message, or **Always allow this sender**. See [Reading mail safely](reading.md#remote-images).

## Why was an attachment withheld?

The virus scanner flagged it, or could not check it (often because it is password-protected). A withheld file cannot be opened or forwarded unless you **Release** it. See [Attachments](reading.md#attachments).

## Why did a message land in this area?

Every placement explains itself. Open the sender's card and look at **Why it is here**: it says whether you placed it, a rule did, or Mailroom learned it from your moves. See [The Inbox and areas](desk-and-areas.md#areas).

## How do I undo something?

Most actions show a notice with **Undo** for a few seconds; `Ctrl/⌘+Z` does the same. Sending has **Undo send**. Applying a rule to existing mail can be undone, and so can a Day-one setup step.

## How do I stop Mailroom learning where I file things?

To correct one message, move it to the right area. To turn learning off, clear **Sort new mail into areas by learning from your moves** in Settings → **Sorting** → **Learned sorting**. See [Learned sorting](sorting.md#learned-sorting).

## Does it send my mail to an AI?

Only if you decide so. **AI help** is off until you turn it on, and then sends a message only when you press a button for it; its settings page says where the model runs. An AI assistant gets in only if you connect it yourself. See [AI help](ai-help.md) and [AI assistants](ai-assistants.md).

## Can the person who runs Mailroom read my mail?

Technically, yes. Whoever runs the server holds the stored copy and the keys that protect it. Mailroom limits and records what its own software does, but this is a matter of trust: connect an account only if you trust them.

## Why is mail missing or late?

Open **Account health** from the account switcher, or Settings → **Accounts**. A dot beside the account switcher means an account needs attention.

- Account health shows whether each account is syncing, and any stuck changes.
- A paused account receives no new mail until you choose **Resume sync**.
- If an account **needs reconnecting**, choose **Reconnect**. Nothing is lost in the meantime.

## Why does Mailroom say "Offline" when my connection is fine?

It could not reach its server. If **Retry** does not help, reload the page. If you then have to sign in again, your sign-in had expired; Mailroom takes you there by itself when it can tell.

## Can I read my mail without a connection?

Yes: the mail Mailroom saved on this device. It keeps your last 200 opened messages and up to 200 that arrived in the last 14 days, Important first (mail from VIPs and Important mail before promotional mail).

- With no network, you can reload the page, read those messages and queue actions on them. The page says "Offline: showing mail saved on this device".
- Encrypted messages are never saved readable. Attachments and remote images are never saved.
- Anyone who can open your browser profile can read what is saved. To remove it at once, turn it off in Settings → **This device** → **Offline reading**, or sign out.

See [Settings](settings.md#this-device).

## Why am I not getting notifications?

Notifications are per device: turn them on in Settings → **Accounts** → **Notifications** on each device. Then check:

- the choice under **This device notifies you about**;
- any **Quiet hours**;
- that the account is checked under **Accounts that notify**.

On iPhone, install Mailroom to the Home Screen first.

## How do I export or delete my data?

Your server's operator does this for you. See Settings → **Data** → **Export and delete**.

## Related

- [Getting started](getting-started.md)
- [Settings map](settings.md)
- [Guide home](README.md)
