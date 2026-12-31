<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Sorting your mail

File mail in areas, let Mailroom learn from you, write rules, and set mail aside until later.

**On this page:** [Move to area](#move-mail-to-an-area) · [Learned sorting](#learned-sorting) · [Rules](#rules) · [Mail server rules](#mail-server-rules) · [Suggested rules](#suggested-rules) · [Snooze, pin, mute](#snooze-pin-and-mute) · [Labels and folders](#labels-and-folders) · [Clean up](#clean-up-old-senders)

## Move mail to an area

1. Select one or more messages.
2. Choose **Move to area** and pick an area. In the Inbox the button is **Re-file**; the keys `1`–`9` file into the first nine areas.
3. A notice confirms it: "Moved 1 message to Updates." Choose **Undo** (or press `Ctrl/⌘+Z`) to take it back.

**To move everything from one sender**, open the sender card and choose **More** (**⋯**) → **Move all from … to…**. Mailroom counts the messages and asks first ("Move all 14 messages from … to Updates?").

## Learned sorting

When you move a sender's mail to an area, Mailroom files that sender's next mail there too. There is nothing to set up. It acts on:

- **One move.** Move a sender's mail to an area **once**, and never anywhere else, and new mail from that exact address goes there. If you then correct it (move a learned message elsewhere), the sender stays unsorted until you have moved **two more** of its messages to the same place.
- **Each kind of mail by itself.** One address can send a newsletter and your sign-in codes. Moving the newsletter to News says nothing about the codes, and the other way round. Mailroom tells four kinds apart: newsletters and advertising, sign-in codes, notices such as receipts, and mail a person wrote. When it can't tell, all your moves of that sender count.
- **A recent run.** For a sender you have filed in more than one area, your **latest** habit wins: when your three most recent moves of that sender all went to the same area, with none elsewhere in between, new mail goes there. Two moves are not enough.
- **A whole company, carefully.** Mail from an address you have never moved follows its domain only when you have filed at least two different addresses at that domain the same way. This never happens for shared providers such as Gmail or Outlook, or for your own domains.

A message it filed is marked **Learned sorting**, on the message and on its sender card, so you can tell it from a rule or your own move.

It is careful on purpose:

- **Your rules always win.**
- **Only genuine senders.** A message is sorted this way only when its sender is confirmed as genuine. Mail that cannot be authenticated, or that carries a [sender warning](reading.md#sender-warnings), is never sorted by learning. Trusting the sender (below) lifts the first condition, never the second.
- **Not for shared providers.** Learning never spreads from one Gmail or Outlook address to every address at that provider.
- **It backs off when you correct it.** If you move a learned message elsewhere, that sender's mail of the same kind is no longer sorted by learning, and an area where corrections are frequent is paused.

### Sign-in codes

Sign-in codes, sign-in links and password resets go to Updates and are marked **Important**, whoever sends them. You don't have to teach Mailroom this.

- **Your choices win.** A rule decides first. If you move a sender's code to another area, its next codes go there. If you mark one as Not important, its next codes are ranked like other mail.
- **Only from confirmed senders.** A code is not marked Important when Mailroom can't confirm its sender, or when it carries a [sender warning](reading.md#sender-warnings). A message with only a link, and no code to be seen, also has to come from an address that wrote to you before.
- **Only when it's new.** Codes stop working quickly, so mail that was already more than a day old when it reached Mailroom isn't marked.
- **Languages.** Mailroom recognizes codes in English, and the most common wordings in German, French and Spanish.

### See and change what it learned

Open a sender's card to see what learned sorting knows about them (see [The sender card](reading.md#the-sender-card)): the area it files them in, how many of your moves that is based on, and whether it will act on their next message. From there:

- **Forget this sender.** Learned sorting ignores everything you did with that sender until now. It deletes nothing, and your messages stay where they are. Moves you make afterwards count again. You can forget the address or the whole domain.
- **Trust this sender.** Some senders can never be confirmed as genuine, for example automatic mail from a server of your own. For one exact address, you can let learned sorting sort it without that confirmation.
  - Trust does not turn off sender warnings, and does not apply to a message whose check clearly failed. A whole domain cannot be trusted.
  - The switch appears on the sender card only when the sender's mail can't be verified, so trust would change something. It stays while the sender is trusted, so you can turn it off.
  - **Trust only senders you know**, such as your own servers, whose mail no one else could plausibly fake. A sender whose domain publishes no mail policy can be faked so that it looks identical to the real one, and trust is what lets such mail through.
  - **It does not help for your own addresses' domains.** Mail claiming to come from the domain of one of your own addresses is always checked, so the sender card hides the switch for those. Trust is for automatic senders at a different domain.

Forget, trust and stop trusting each leave a line in **Activity**.

**To correct a learned message**, move it to the right area. **To turn learned sorting off**, go to Settings → **Sorting** → **Learned sorting** and switch off **Sort new mail into areas by learning from your moves**. The same section shows how many messages learned sorting filed in the last 30 days and how many you moved again, and lists **Senders you keep moving by hand**, each with **Make a rule**.

## Rules

A rule labels, stars or files mail as it arrives. Rules run in Mailroom.

1. Start a rule in one of two ways:
   - From a message: **More** → **Create a rule from this message…** (in the message's **More** menu, or **More** (**⋯**) on the sender card). Pick the basis: **From this sender**, **From anyone at** the domain, **With this subject** or **From this mailing list**.
   - From Settings: **Sorting** → **Rules** → **Mailroom rules** → **New rule**.
2. Under **Only for messages that are**, you can limit the rule to one kind of message: **Personal mail**, **Receipts and account mail**, **Promotions**, **Notifications**, **Mailing lists and newsletters** or **Other automatic mail**. Or leave **Any kind of message**.
3. Under **When a message matches**, add conditions (for example **Sender** **is** an address, or **Subject** **contains** a word), joined by **all of** or **any of**.
4. Under **Do this**, add actions: **Apply label**, **Mark important**, **Star it**, **Skip the Inbox**, **Archive it** or **Stop processing further rules**.
5. Choose **Check what this matches** to see how many of your messages the rule would catch, with examples.
6. Choose **Save rule**.

Rules run in order, lowest **Order** number first.

- **To apply a saved rule to mail you already have**, choose **Apply to existing mail** and review the count. You can **Undo** it afterwards.
- A rule limited to one kind of message applies to new mail only.
- If you take a rule's label off messages, the rule shows "misfiled", with **Narrow it** to propose a tighter version.

### Bring your filters from Gmail

1. In Gmail, open **Settings** → **Filters and Blocked Addresses**, select your filters and choose **Export**. You get a file called `mailFilters.xml`.
2. In Mailroom, open Settings → **Sorting** → **Rules**, choose **Add filters from Gmail…** and pick the file.
3. Mailroom shows which filters become rules, what each rule does, and which filters can't be rules and why.
4. Choose **Add … rules**.

| In Gmail | In Mailroom |
|---|---|
| From, To, Subject | The same. Words are found as whole words. |
| Has the words, with `from:`, `to:`, `cc:`, `subject:`, `list:` or `deliveredto:` | The same |
| Skip the Inbox, Star it, Apply the label, Always mark it as important | The same. A label you don't have yet is made. |
| Mark as read, Delete it, Forward it, Never send it to Spam, Never mark it as important, Categorize as | Left out of the rule. The rest of the filter is taken over, and Mailroom tells you. <!-- wording-ok: Gmail's own name --> |
| Doesn't have, Has attachment, Size, and words in the message's text | The filter can't be a rule, because a rule without that part would act on more of your mail. |

The rules work on new mail. For mail you already have, choose **Apply to existing mail** on a rule. You can add the same file again: you get no rule twice, and a rule you changed stays as it is. If you changed a rule's name as well as what it does, it is added once more.

Your filters in Gmail keep running until you delete them there.

## Mail server rules

Mail server rules run on your mail provider's server as each message arrives, so they keep working in your other mail apps and while Mailroom is not running. You set them up in Mailroom. Mailroom's own [rules](#rules) run only while Mailroom is syncing.

Go to Settings → **Sorting** → **Rules** → **Mail server rules**. Each account has its own block, headed with its name. An account whose provider cannot take rules says why instead.

For each mail server rule, on screen at once:

- **Name**, and **On** to switch it off without losing it.
- Whether a message matches when **all** or **any** of the conditions are true.
- One or more **conditions**: look at **From**, **To or Cc**, **Subject**, **List-Id** or **Another header** (then type the header's name), and compare with **contains**, **is exactly** or **ends with**. **Add condition** adds another.
- What to do: **Move to folder** (one of that account's folders), **Mark as read**, **Star**, and **Stop**, which keeps later rules from running on that message. A new **Move to folder** also checks **Stop**, so a message goes to one folder only; clear it to let later rules see the message too.
- **Up**, **Down** and **Delete** to order or remove the rule. Rules run from the top down.

**Add rule** adds one. Nothing changes on your mail server until you choose **Save rules**; a line tells you when there are unsaved changes. **Check the server** asks the provider what it holds now, without changing anything.

Mail server rules cannot delete or forward mail. Moving to Trash is only a move, and can be undone.

Things to know:

- The out-of-office reply always runs first, so no rule can stop it.
- If two rules both move the same message, a copy goes into each folder, unless the first one also has **Stop**.
- A rule that only marks read or stars, placed after a rule that moved the message without **Stop**, does not affect the moved copy. Put **Mark as read** and **Star** in the same rule that moves.
- A rule whose folder was deleted or renamed says **Needs a folder**, and does not run until you choose one and save.
- The status line says whether the rules are on your mail server. If another rules script is already active there, Mailroom does not replace it: it keeps your list, says so, and asks you to turn the other rules off in your provider's own settings and save again. A script changed outside Mailroom is reported the same way.
- **What runs on your mail server** shows the script Mailroom wrote for the account, read-only.
- Mail server rules run first, at delivery. A message they move never reaches the Inbox, so Mailroom's rules and learned sorting see it in its folder and do not file it again.

## Suggested rules

After you move the same sender's mail by hand, Mailroom asks "Always put mail from … in …?", with **Make a rule** and **Not now**. A rule made this way can also move that sender's earlier messages. Settings → **Sorting** → **Rules** shows how many rules are suggested.

## Snooze, pin and mute

| Action | What it does | Key |
|---|---|---|
| **Snooze** | Hides a message until a time you choose (**Later today**, **Tomorrow**, **Next week** or **Pick a date and time**), then brings it back. **Snoozed** lists them; **Bring it back now** returns one early. | `b` |
| **Pin** | Highlights a message or conversation where it is, so it stands out in any list. It does not remind you or move anything. `is:pinned` finds pinned mail. | `p` |
| **Mute conversation** | New replies go straight to Archive, unread, with no notification. This happens in Mailroom only; the inbox in your other mail apps still shows them. | `m` |

## Labels and folders

A **label** says what mail is about, and a message can have several. Press `l` to apply one, or `l` then `1`–`9` for your first nine. Create one with **New label…** in the sidebar. A label marked "stays in Mailroom" is not visible in other mail apps.

**Folders** are your provider's own folders. Drag a message onto a folder or label in the sidebar to file it.

**Needs sorting** holds mail nothing has placed yet. It is in the sidebar under your areas, and `g` then `n` opens it. It collects the mail no area claims and the mail Mailroom could not categorize, so you can sort both in one place:

- Where Mailroom has a question about a group of messages, it asks it there.
- **Label all** files a group at once.
- `-` marks a message as not needing sorting.

## Sort old mail that is alike

Open a message and choose **More** (**⋯**) → **More like this** to list the messages closest in meaning, then select the ones you want and move them together. See [More like this](search.md#more-like-this).

## Clean up old senders

Settings → **Data** → **Clean up** ranks senders, domains or mailing lists by **Most mail** or **Most ignored**, with **Unsubscribe…**, **Archive all**, **Move all to…** and **Block…** for each.

## Related

- [The Inbox and areas](desk-and-areas.md)
- [Search](search.md)
- [Contacts, VIPs and blocking](contacts-and-calendar.md)
