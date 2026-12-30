<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Settings map

Every section of Settings on one page, with where to read more.

**Opening Settings.** Choose **Settings** in the sidebar. It opens in the main area with the sidebar still beside it, so you can click any folder, area or **Contacts** to leave. The sections are listed down the left, grouped under **Sorting**, **Accounts**, **Privacy and security**, **Data** and **This device**; the section you choose fills the rest of the width.

**Finding a setting.** Type in **Find a setting**, above the list, to search by name or value. It narrows the list to the matching sections and opens the first one.

**Leaving Settings.** Choose **Back to mail** at the top of the page, click anything in the sidebar, or press Escape.

**Nothing is hidden.** Every setting and its explanation is on the page: no "More" buttons, no collapsed rows and no tabs. A section's settings are panels in a grid, so a wide window shows several side by side and a narrow one stacks them. The layout is the same on a phone, a laptop, a 4K monitor and an ultrawide; only the number of columns changes.

**On a phone** (or any window narrower than about 900 pixels), the list of sections is the first screen.

- Choose a section to open it; **All settings** at the top brings you back.
- Escape goes from a section to the list, and from the list out of Settings.
- Your usual top and bottom bars stay on screen, so leaving is one tap.
- Every section has its own link (for example `#/settings/areas`) that you can bookmark.

**What a setting applies to.** Each section says whether it applies to **you** (every account and device), one **account**, one **area**, or this **web** app.

## Sorting

| Section | What it is for | Guide |
|---|---|---|
| **Areas and drawers** | A table of your areas: what feeds each one, when its drawer archives, whether it is in the sidebar. Also the default drawer period, **Add area**, **Day-one setup** and the categories. Every area's **Fed by** checkboxes are on the page. | [The Inbox and areas](desk-and-areas.md) |
| **The line** | Where the line is, with a preview of its effect | [The Inbox and areas](desk-and-areas.md#move-the-line) |
| **Learned sorting** | The switch for sorting new mail by learning from your moves, what it filed lately, and the senders it is not learning | [Sorting](sorting.md#learned-sorting) |
| **Rules** | Two parts side by side. **Mailroom rules**: create, order, preview and apply rules. **Mail server rules**: rules that run on your mail provider's server, one block per account. | [Rules](sorting.md#rules) and [Mail server rules](sorting.md#mail-server-rules) |
| **Saved searches** | Edit or delete smart folders | [Search](search.md#saved-searches) |
| **Starred** | When starred mail starts reminding you, and **Follow-up reminders** | [Starred](desk-and-areas.md#starred) |

## Accounts

| Section | What it is for | Guide |
|---|---|---|
| **Accounts** | Add, pause, reconnect or remove a mail account; account health and color; which folders sync; **Junk learning folders**; **Ingest only** | [Getting started](getting-started.md#add-a-mail-account) |
| **Address books** | Connect the address book your phone uses, choose what to sync, see changes that could not be sent, change its password or disconnect it | [Contacts](contacts-and-calendar.md#connect-an-address-book) |
| **Calendars** | Connect a calendar server or subscribe with a link, choose what to sync, change a password or link, disconnect | [Calendar](contacts-and-calendar.md#connect-a-calendar) |
| **Addresses and signatures** | The addresses you send from, signatures and templates | [Writing](writing.md#signatures-and-templates) |
| **Disposable addresses** | Make an address for one shop or site, turn it off, and connect the services that make them | [Disposable addresses](disposable-addresses.md) |
| **Out of office** | An automatic reply, per account | [Contacts and calendar](contacts-and-calendar.md#out-of-office) |
| **Notifications** | Push on this device, what notifies you, **Quiet hours**, which accounts notify | [Getting started](getting-started.md#turn-on-notifications) |

**Junk learning folders.** Some providers, Fastmail for one, learn what is junk only from folders you name for it, and ignore a move into or out of Junk. Open the account, then under **Junk learning folders** choose a **Folder for Mark as junk** and a **Folder for Not junk**, and **Save junk learning folders**. Once both are set, Mark as junk and Not junk also copy the message into the matching folder, and the message itself moves as usual. Create the two folders at your provider first; Mailroom never creates them. If a copy fails, it shows under **Stuck changes** with **Retry** and **Dismiss**. Mail moved by your rules, assistants or blocks is never copied. Set-up steps are in [Junk feedback to providers](../provider-junk-feedback.md#setting-it-up-learning-folders-414).

## Privacy and security

| Section | What it is for | Guide |
|---|---|---|
| **Senders** | VIPs and blocked senders | [Contacts](contacts-and-calendar.md#vips-and-blocking) |
| **Reading and safety** | Read receipts, and **Senders whose images load** | [Read receipts](reading.md#read-receipts), [Remote images](reading.md#remote-images) |
| **Search** | One switch, **Search inside attachments** (on by default, for every device); what is never searched; and progress, such as "1,240 of 3,500 attachments searched so far" | [Search](search.md#searching-inside-attachments) |
| **Keys** | Your PGP keys and your correspondents' keys | [Encryption](encryption.md) |
| **AI help** | Which language model you may ask about your mail, if any, and what is sent. There only if your server has one | [AI help](ai-help.md) |
| **AI tools** | API keys and their webhooks, connected apps and approvals, with a link to **Activity** | [AI assistants](ai-assistants.md), [Webhooks](../webhooks.md) |
| **Activity** | What happened to your mail and your access | [AI assistants](ai-assistants.md#see-what-happened) |
| **Signed-in devices** | Where you are signed in. **Sign out** one device, or **Sign out all other devices**. | [Below](#signed-in-devices) |

## Data

| Section | What it is for | Guide |
|---|---|---|
| **Clean up** | Find senders to unsubscribe from, archive or block | [Sorting](sorting.md#clean-up-old-senders) |
| **Export and delete** | Exporting and deleting all your mail and settings, and **Sign out** | [Below](#export-and-delete) |

## This device

| Section | What it is for | Guide |
|---|---|---|
| **Appearance** | **Theme**, **Density**, **Text size**, **Rows**, **Show photos in the message list**, **Reading pane** and **Message opens** | [Getting started](getting-started.md#choose-a-theme) |
| **Keyboard shortcuts** | Change, remove or reset the key for a command, or turn single-key shortcuts off. Your choices follow you to every device | [Keyboard shortcuts](keyboard-shortcuts.md#change-a-shortcut) |
| **Offline reading** | One switch, **Keep recently read mail on this device for offline reading** (on by default, for this browser only), and how many messages are stored and about how much space they take | [FAQ](faq.md#can-i-read-my-mail-without-a-connection) |

**What offline reading keeps:** the last 200 messages you opened, and up to 200 that arrived in the last 14 days, so a reload with no network still shows them.

- New mail is saved Important first: mail from VIPs and Important mail before promotional mail.
- Encrypted messages are never saved readable. Attachments and remote images are never saved.
- Anyone who can open this browser profile can read what is saved.
- Turning the switch off removes it at once. Signing out, or being signed out from **Signed-in devices**, removes it too.

**Old links still work.** The old `remote-content`, `snippets` and `category-tabs` links open **Reading and safety**, **Addresses and signatures** and **Areas and drawers**.

## Signed-in devices

Lists each browser and app signed in as you. If you see one you do not recognize, choose **Sign out**, and change your password with your sign-in provider too. Ending sessions at the provider does not sign Mailroom devices out.

## Export and delete

Exporting or deleting all your mail and settings is done by your server's operator, not from Settings.

## Account health

**Account health** is in the account switcher and in Settings → **Accounts**.

- When an account needs attention (it is failing, needs reconnecting, or is paused with changes waiting), the account switcher shows a status dot.
- For each account it shows whether syncing is **Healthy**, **Needs attention** or **Not syncing**, plus delivery failures, stuck changes and **Sends today**.

## Related

- [Getting started](getting-started.md)
- [Frequently asked questions](faq.md)
