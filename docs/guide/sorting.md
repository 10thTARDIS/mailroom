<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Sorting your mail

How to file mail in areas, let Mailroom learn from you, write rules, and set mail aside until later.

**On this page:** [Move to area](#move-mail-to-an-area) · [Learned sorting](#learned-sorting) · [Rules](#rules) · [Suggested rules](#suggested-rules) · [Snooze, pin, mute](#snooze-pin-and-mute) · [Labels and folders](#labels-and-folders) · [Clean up](#clean-up-old-senders)

## Move mail to an area

1. Select one or more messages.
2. Choose **Move to area** and pick an area. On the desk the button is **Re-file**; the keys `1`–`9` file into the first nine areas.
3. A message appears: "Moved 1 message to Updates." Choose **Undo** to take it back (also `Ctrl/⌘+Z`).

To move everything from one sender, open the sender card and choose **More** (**⋯**) → **Move all from … to…**. Mailroom counts the messages and asks first ("Move all 14 messages from … to Updates?").

## Learned sorting

Once you have moved a sender's mail to an area, Mailroom files that sender's next mail there too. There is nothing to set up. It acts on:

- **One move.** After you move a sender's mail to an area **once**, and never anywhere else, new mail from that exact address goes there. If you then correct it (move a learned message elsewhere), that sender stays unsorted until you have moved **two more** of its messages to the same place.
- **A recent run.** A sender whose older mail you filed in more than one area is sorted by your **latest** habit: when your three most recent moves of that sender all went to the same area, with none elsewhere in between, new mail goes there. Two moves are not enough.
- **A whole company, carefully.** Mail from an address you have never moved follows its domain only when you have filed at least two different addresses at that domain the same way. This is never done for shared providers such as Gmail or Outlook, or for your own domains.

Learned mail is marked **Learned sorting** on the message and its sender card, so you can always tell it from a rule or from your own move.

It is deliberately careful:

- **Your rules always win.**
- **Only genuine senders.** A message is sorted this way only if its sender is confirmed as genuine. Mail that cannot be authenticated, or that carries a [sender warning](reading.md#sender-warnings), is never sorted by learning, unless you trust the sender (below), and even then a sender warning still stops it.
- **Not for shared providers.** Learning never spreads from one Gmail or Outlook address to every address at that provider.
- **It backs off when you correct it.** If you move a learned message elsewhere, the sender is no longer sorted automatically, and an area where it was corrected often is paused.

### See and change what it learned

Open a sender's card to see what learned sorting has learned about that sender (see [The sender card](reading.md#the-sender-card)): which area it files them in, how many of your moves it is based on, and whether it will act on their next message. From there you can:

- **Forget this sender.** Learned sorting ignores everything you did with that sender before now (it deletes nothing, and your messages stay where they are). Moves you make afterwards count again. You can forget just the address, or the whole domain.
- **Trust this sender.** Some senders can never be confirmed as genuine, for example automatic mail from a server of your own. For one exact address you can tell learned sorting to sort it without that confirmation. It does not turn off sender warnings, and it does not apply to a message whose check clearly failed. A whole domain cannot be trusted. To see the switch, open a message from that sender and open the sender's card: it appears there only when the sender's mail can't be verified (so trusting would change what happens), and it stays available while the sender is trusted so you can turn it off.
  - **Trust only senders you know**, such as your own servers, whose mail no one else could plausibly fake. A sender whose domain publishes no mail policy can be faked in a way that looks identical to the real one, and trust is exactly what lets such mail through.
  - **It does not help for your own addresses' domains.** Mail claiming to be from the domain of one of your own addresses is always checked, so trust can't help there; the sender card hides the switch for those. Trust is for automatic senders at a different domain.

Forget, trust and stop-trusting each leave a line in **Activity**.

To undo or correct a learned message, simply move it to the right area. To turn learned sorting off, go to Settings → **Sorting** → **Learned sorting** and switch off **Sort new mail into areas by learning from your moves**. That section also shows how many messages learned sorting filed in the last 30 days and how many you moved again, and lists **Senders you keep moving by hand** with a **Make a rule** button for each.

## Rules

A rule files, labels or flags mail as it arrives.

1. Open a message, then choose **More** → **Create a rule from this message…** (the message's own **More** menu, or **More** (**⋯**) on the sender card), and pick the basis: **From this sender**, **From anyone at** the domain, **With this subject** or **From this mailing list**. Or go to Settings → **Sorting** → **Rules and filters** → **Mailroom rules** → **New rule**.
2. Under **Only for messages that are**, optionally limit the rule to one kind of message: **Personal mail**, **Receipts and account mail**, **Promotions**, **Notifications**, **Mailing lists and newsletters**, **Other automatic mail**, or leave **Any kind of message**.
3. Under **When a message matches**, add conditions (for example **Sender** **is** an address, or **Subject** **contains** a word) joined by **all of** or **any of**.
4. Under **Do this**, add actions: **Apply label**, **Mark important**, **Put it in the in-tray**, **Skip the inbox**, **Archive it**, or **Stop processing further rules**.
5. Choose **Check what this matches** to see how many of your messages the rule would catch, with examples.
6. Choose **Save rule**.

Rules run in order, lowest **Order** number first. To apply a saved rule to mail you already have, choose **Apply to existing mail**, review the count, then **Undo** is available afterwards. Rules limited to one kind of message apply to new mail only.

If you take a rule's label off messages, the rule shows "misfiled" with **Narrow it** to propose a tighter version.

## Server filters

Server filters are your mail provider's own filters, set from Mailroom. They run on the provider's server as each message arrives, so they keep working in any other mail program and while Mailroom is not running. Mailroom's own rules (above) only run while Mailroom is syncing.

Go to Settings → **Rules and filters**. **Server filters** is the part beside **Mailroom rules**; each mail account has its own block, headed with the account's name. An account whose provider cannot take filters says why instead.

For each filter you set, all on screen at once:

- **Name** and **On**, to switch it off without losing it.
- Whether a message matches when **all** or **any** of its conditions are true.
- One or more **conditions**: look at **From**, **To or Cc**, **Subject**, **List-Id** or **Another header** (then type the header's name), and compare with **contains**, **is exactly** or **ends with**. **Add condition** adds another.
- What to do: **Move to folder** (pick one of that account's folders), **Mark as read**, **Flag**, and **Stop**, which keeps later filters from running on that message. A new **Move to folder** also ticks **Stop**, so a message goes to one folder only. Untick it if you want later filters to see the message too.
- **Up**, **Down** and **Delete** to order or remove the filter. Filters run from the top down.

**Add filter** adds a new one. Nothing changes on your mail server until you choose **Save filters**; a line says when you have changes that are not saved yet. **Check the server** asks the provider what it holds now, without changing anything.

Filters cannot delete or forward mail. Moving to Trash is only a move, and can be undone.

Things to know:

- The out-of-office reply always runs first, so no filter can stop it.
- If two filters both move the same message, a copy goes into each folder, unless the first one also stops.
- A filter that only marks read or flags, placed after a filter that moved the message without stopping, has no effect on the moved copy. Mark as read and Flag work on the same filter that moves.
- A filter whose folder was deleted or renamed says **Needs a folder** and does not run until you choose one and save.
- The status line says whether the filters are on your mail server. If another filter script is already active there, Mailroom does not replace it: it keeps your list, says so, and tells you to turn the other filters off in your provider's own settings and save again. A filter script changed outside Mailroom is reported the same way.
- **What runs on your mail server** shows the script Mailroom wrote for the account, read-only.
- Server filters run first, at delivery. A message they move never reaches the inbox, so Mailroom's own rules and learned sorting see it in its folder and do not file it again.

## Suggested rules

After you move the same sender's mail by hand, Mailroom offers "Always put mail from … in …?" with **Make a rule** and **Not now**. Once made, it can also move the earlier messages from that sender. In Settings → **Sorting** → **Rules and filters**, a count of suggested rules is shown.

## Snooze, pin and mute

| Action | What it does | Key |
|---|---|---|
| **Snooze** | Hides a message until a time you choose (**Later today**, **Tomorrow**, **Next week**, or **Pick a date and time**), then brings it back. Open **Snoozed** to see them; **Bring it back now** returns one early. | `b` |
| **Pin** | Marks a message or conversation as pinned so it stands out; `is:pinned` finds them. | `p` |
| **Mute conversation** | New replies go straight to Archive, unread, with no notification. This happens in Mailroom only; other apps still show them in the inbox. | `m` |

## Labels and folders

A **label** describes what mail is about and a message can have several. Press `l` to apply one, or `l` then `1`–`9` for your first nine. Create one with **New label…** in the sidebar. A label marked "stays in Mailroom" is not visible to other mail apps.

**Folders** are your provider's own folders. Drag a message onto a folder or label in the sidebar to file it.

**Needs sorting** is the one queue for mail nothing has placed yet: it is in the sidebar under your areas, and `g` then `n` opens it. It holds mail no area claims and the mail Mailroom could not categorise, so you can sort both in one place. Where Mailroom has a question about a group of messages it asks it there; **Label all** files a group at once, and `-` marks a message as not needing sorting.

## Clean up old senders

Settings → **Data** → **Clean up** ranks senders, domains or mailing lists by **Most mail** or **Most ignored**, with **Unsubscribe…**, **Archive all**, **Move all to…** and **Block…** for each.

## Related

- [The desk and areas](desk-and-areas.md)
- [Search](search.md)
- [Contacts, VIPs and blocking](contacts-and-calendar.md)
