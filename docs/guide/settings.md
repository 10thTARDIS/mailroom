<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Settings map

Every section of Settings in one place, with where to read more. Open Settings from the sidebar. Settings is a place in the app, like your inbox or the in-tray: it opens in the main area with the sidebar still beside it, so you can click any folder, area or **Contacts** to leave. It has a list of sections down the left, grouped under **Sorting**, **Accounts**, **Privacy and security**, **Data** and **This device**, and the section you choose fills the rest of the width. Use **Find a setting** above the list to search by name or value. It narrows the list to the sections that match and opens the first one.

**Leaving Settings.** Choose **Back to mail** at the top of the page, click anything in the sidebar, or press Escape once.

**Nothing is hidden.** Every setting and its explanation is on the page. There are no "More" buttons, no collapsed rows and no tabs. A section's settings are laid out as panels in a grid, so a wide window shows several panels side by side and a narrow one shows them one under another. The layout is the same on a phone, a laptop, a 4K monitor and an ultrawide; only the number of columns changes.

On a phone, or any window narrower than about 900 pixels, the list of sections is the first screen. Choose a section to open it, and use **All settings** at the top to come back. Escape goes from a section to the list, and from the list out of Settings. Your usual top bar and bottom bar stay on screen, so leaving is one tap. Every section has its own link (for example `#/settings/areas`), so you can bookmark it.

Each section shows what it applies to: your whole **login**, one **account**, one **area**, or this **web** app.

## Sorting

| Section | What it is for | Guide |
|---|---|---|
| **Areas and drawers** | A table of your areas: what feeds each one, when its drawer clears, whether it is in the sidebar; the default drawer period; **Add area** and **Day-one setup**; the category tabs. Every area's **Fed by** checkboxes are on the page | [Desk and areas](desk-and-areas.md) |
| **The line** | Where the line is, with a preview of its effect | [Desk and areas](desk-and-areas.md#move-the-line) |
| **Learned sorting** | The switch for sorting new mail by learning from your moves, what it filed lately, and the senders it is not learning | [Sorting](sorting.md#learned-sorting) |
| **Rules and filters** | Two parts side by side. **Mailroom rules**: create, order, preview and apply rules. **Server filters**: your mail provider's own filters, one block per account | [Sorting](sorting.md#rules) and [Server filters](sorting.md#server-filters) |
| **Saved searches** | Edit or delete smart folders | [Search](search.md#saved-searches) |
| **In-tray** | How long before the tray nags; **Follow-up reminders** | [Desk and areas](desk-and-areas.md#the-in-tray) |

## Accounts

| Section | What it is for | Guide |
|---|---|---|
| **Accounts** | Add, pause, reconnect or remove a mail account; account health and colour; per-folder syncing; **Ingest only** mode | [Getting started](getting-started.md#add-a-mail-account) |
| **Identities and signatures** | Your sending addresses, signatures and templates | [Writing](writing.md#signatures-and-templates) |
| **Out of office** | Automatic reply, per account | [Contacts and calendar](contacts-and-calendar.md#out-of-office) |
| **Notifications** | Push on this device, what notifies you, **Quiet hours**, which accounts notify | [Getting started](getting-started.md#turn-on-notifications) |

## Privacy and security

| Section | What it is for | Guide |
|---|---|---|
| **Senders** | VIPs and blocked senders, and under **Reading and safety**, **Senders whose images load** | [Contacts](contacts-and-calendar.md#vips-and-blocking), [Reading safely](reading.md#remote-images) |
| **Search** | One switch, **Search inside attachments** (on by default, for every device), what is never searched, and a progress line such as "1,240 of 3,500 attachments searched so far" | [Search](search.md#searching-inside-attachments) |
| **Keys** | Your PGP keys and your correspondents' keys | [Encryption](encryption.md) |
| **AI tools** | API keys, connected apps and approvals, with a link to **Activity** | [AI assistants](ai-assistants.md) |
| **Activity** | What happened to your mail and access | [AI assistants](ai-assistants.md#see-what-happened) |
| **Signed-in devices** | Where you are signed in; **Sign out** a device or **Sign out all other devices** | Below |

## Data

| Section | What it is for | Guide |
|---|---|---|
| **Clean up** | Find senders to unsubscribe from, archive or block | [Sorting](sorting.md#clean-up-old-senders) |
| **Export and delete** | Export and deletion of everything in your login, and **Sign out** | Below |

## This device

| Section | What it is for | Guide |
|---|---|---|
| **Appearance and shortcuts** | **Theme**, **Density**, **Text size**, **Rows**, **Reading pane**, **Message opens**, and the **Keyboard shortcuts** button | [Getting started](getting-started.md#choose-a-theme), [Keyboard shortcuts](keyboard-shortcuts.md) |
| **Offline reading** | One switch, **Keep recently read mail on this device for offline reading** (on by default, for this browser only), and a line saying how many messages are stored and about how much space they take | [FAQ](faq.md#can-i-read-my-mail-without-a-connection) |

**Offline reading** keeps the last 200 messages you opened and up to 200 that arrived in the last 14 days, so a reload with no network still shows them. New mail is saved most important first: VIPs and mail that needs you before promotions. Encrypted messages are never saved readable, and attachments and remote images are never saved. Anyone who can open this browser profile can read what is saved. Turning the switch off removes it at once; signing out, or being signed out from **Signed-in devices**, removes it too.

Links from before this page was redesigned still work: **Reading and safety** is now inside **Senders**, and the old `remote-content`, `snippets` and `category-tabs` links open **Senders**, **Identities and signatures** and **Areas and drawers**.

## Signed-in devices

Lists each browser or app signed in to your login. If you see one you do not recognise, choose **Sign out**, and change your password with your sign-in provider too. Ending sessions at the provider does not sign Mailroom devices out.

## Export and delete

Exporting or deleting everything in your login is done by your operator, not from Settings.

## Account health

**Account health** is listed in the account switcher and under Settings → **Accounts**. When an account needs attention (it is failing, needs reconnecting, or is paused with changes waiting) the account switcher shows a status dot. Account health shows, per account, whether syncing is **Healthy**, **Needs attention** or **Not syncing**, plus delivery failures, stuck changes and **Sends today**.

## Related

- [Getting started](getting-started.md)
- [Frequently asked questions](faq.md)
