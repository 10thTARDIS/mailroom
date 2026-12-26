<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Getting started

Sign in, find your way around, add your mail accounts and install Mailroom as an app.

**On this page:** [Sign in](#sign-in) · [The screen](#the-screen) · [Add a mail account](#add-a-mail-account) · [Install as an app](#install-as-an-app) · [Notifications](#turn-on-notifications) · [Themes](#choose-a-theme)

> In this guide, whoever runs your Mailroom server is the **operator**. It might be you.

## Sign in

1. Open your Mailroom address in a browser.
2. Choose **Sign in**. Mailroom sends you to your identity provider (the service you sign in with), then straight back.
3. To sign out, go to Settings → **Data** → **Export and delete** → **Sign out**.

If you see "That account cannot use this Mailroom", ask your operator to enable it.

## The screen

| Part | What it is |
|---|---|
| Sidebar (on a phone, the bottom bar) | Goes to **Inbox**, **Drafts**, **Sent** and **All mail**, then your **Smart folders** (saved searches), **Labels** and **Folders** (including **Archive**, **Junk** and **Trash**). It also has **Starred**, **Outbox**, **Contacts** and **Settings**. |
| Account switcher | Shows **All accounts** or one account. `g` then `g` opens it. |
| Search box | Searches all your mail. Press `/` to jump to it. |
| Message list | Your messages. The **Inbox** opens first: see [The Inbox and areas](desk-and-areas.md). |
| Reading pane | The open message, beside the list or below it. |

**More views.** The sidebar's **Views** group holds **Unread**, **Starred** and **Snoozed**. It starts folded; open it once and Mailroom remembers that on this device.

- **Important** is not in the sidebar. Open it from the command palette (**Ctrl/⌘+K**).
- `g` then `s`, `b` or `p` opens **Starred**, **Snoozed** or **Important**.
- Press `?` anywhere for the [list of shortcuts](keyboard-shortcuts.md), grouped as **Moving around**, **Acting on mail**, **Writing** and **The Inbox**.

## Add a mail account

You add your own accounts. Mailroom connects to the mail you already have and keeps an in-sync copy; your mail stays with your provider.

1. Go to Settings → **Accounts**.
2. Choose **Add mail account…**.
3. For Gmail or Outlook, if your operator has set them up, choose **Connect Gmail** or **Connect Outlook**. You sign in at the provider, so Mailroom never sees your password.
4. Otherwise, enter an **Account name**, **Username** and **Password**. If the **IMAP server** and **SMTP server** are not filled in, open **Server settings** to enter them. Use an app password if your provider offers one.
5. Choose **Add account**. Your mail appears as it downloads.

**Gmail needs one setting.** Mailroom reads Gmail's All Mail. In Gmail on the web, go to Settings → See all settings → Labels → System labels, and check **Show in IMAP** for All Mail, Sent, Drafts, Spam and Trash. <!-- wording-ok: Gmail's own label name -->

- If All Mail is hidden, Mailroom imports nothing and says so in Settings → **Accounts**. It starts by itself once the setting is on.
- A new Gmail account is checked first, so Settings shows how many messages it holds and how long the import will take. The newest mail arrives first, and older mail follows over the next days, within Google's daily download limit.
- With **Ingest only** off, what you do in Mailroom reaches Gmail: labels, archiving, Trash, Junk, stars and read state. With **Ingest only** on, Mailroom never writes to the account.

To pause an account, change its password or remove it, open it in Settings → **Accounts**.

> **Removing an account deletes the mail that exists only in it.** Mail your provider also holds is not affected.

## Install as an app

Mailroom installs from your browser. There is nothing to download from an app store.

- **Android phone:** open the browser menu and choose **Install app** or **Add to Home screen**.
- **iPhone or iPad:** in Safari, choose Share, then **Add to Home Screen**.
- **Computer:** in Chrome or Edge, use the install icon at the right of the address bar.

## Turn on notifications

Notifications are set per device.

1. On the device, go to Settings → **Accounts** → **Notifications**.
2. Choose **Enable notifications**, and allow them when the browser asks.
3. Under **This device notifies you about**, choose **Every new message**, **Important mail**, **Mail from VIPs** or **Important mail or mail from VIPs**.
4. If you like, check **Show who wrote and the subject**. You then get a notification for each message, with **Archive** and **Reply** on it. Anyone who can see the device can read them, also while it is locked. The text of the message is never shown. When more than three messages arrive together, you see only how many.
5. If you like, turn on **Quiet hours**. During quiet hours, only mail from VIPs notifies you.

On iPhone, notifications have no buttons: press one to open the message. They work only after Mailroom is installed to the Home Screen. If you see "This server doesn't offer push notifications", your operator has not turned them on.

## Choose a theme

Go to Settings → **This device** → **Appearance**. **Theme** offers **Match system**, **Light** and **Dark**. The same section sets **Density**, **Text size**, **Rows** and the **Reading pane** layout.

## Related

- [The Inbox and areas](desk-and-areas.md)
- [Settings map](settings.md)
- [Frequently asked questions](faq.md)
