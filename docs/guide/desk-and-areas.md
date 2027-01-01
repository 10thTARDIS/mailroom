<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# The Inbox and areas

Mailroom sorts your Inbox into areas and puts the Important mail in each area first.

**On this page:** [The Inbox](#the-inbox) · [Areas](#areas) · [The line](#move-the-line) · [Drawers](#drawers) · [Bundles](#bundles) · [Starred](#starred) · [Follow-ups](#follow-ups) · [Day-one setup](#day-one-setup)

## The Inbox

The Inbox is your mail, sorted into areas. Along the top is a row of tabs: **All**, then one tab per area, in the same order as the sidebar.

- Each tab shows how many messages it has to review: its Important mail.
- A tab with no Important mail and an empty drawer is dimmed, but stays in place, so you can always see every area.

Inside a tab, read from top to bottom:

1. **Important mail** comes first.
2. **The line** is a bar across the list. It says what is below it, for example "the line · 2 in the drawer · archives after 7 days".
3. **The drawer** is below the line: the area's Not important mail, shown a little quieter.

**What the marks mean.** A dot before the sender means the message is unread. If you have several accounts and look at all of them together, a colored bar at the left edge shows which account a message came to. Point at it to see the account's name. You choose the color in Settings → **Accounts**, under **Color**.

It is one list, so the arrow keys and `j` / `k` continue across the line into the drawer.

The **All** tab shows every area's Important mail, grouped under each area's name, then one line, then every area's drawer. The area names are headings only: nothing on the page folds or hides.

**Moving between tabs:**

- `[` and `]` move to the previous and next tab. The left and right arrow keys do the same while a tab is focused.
- The row of tabs never wraps. If there are more areas than fit, it scrolls sideways and keeps your tab in view.
- Mailroom remembers your tab on this device. The address in your browser includes it, so a link opens the same tab.

**Above the tabs**, a slim strip shows how many messages are starred and how long the oldest has waited, with **Open Starred**. When a follow-up is due, it also shows a **Follow up** count. The strip only links to the [Starred page](#starred); nothing in it opens or expands.

**Needs sorting.** Mail that no area has claimed yet appears on **All**, and in its own **Needs sorting** tab while there is any. Place a message once, and Mailroom adds the area and offers a rule. **Needs sorting** in the sidebar opens all of it.

## Areas

An area is a section of your Inbox, such as **Primary**, **Updates** or **Promotions**. Areas exist in Mailroom only; your other mail apps do not see them.

**Why a message is in its area.** Open the sender's name to see the sender card. Its **Why it is here** line names the area and how it was chosen:

| Shown as | Meaning |
|---|---|
| you placed it | You moved it there. |
| by rule | One of your rules. |
| Learned sorting | [Learned sorting](sorting.md#learned-sorting) placed it. |
| in a bundle you made | The message's sender or mailing list is in one of your bundles. |
| by Day-one setup | [Day-one setup](#day-one-setup) placed it. |
| filed by an AI tool (API key) | An [AI assistant](ai-assistants.md) moved it. |
| by type | Mailroom's built-in sorting by what the mail is, such as a receipt or a newsletter. |

**Manage areas** in Settings → **Sorting** → **Areas and drawers**. It is one table with a row per area and four columns:

| Column | What you can change |
|---|---|
| **Area** | **Rename**, reorder with **↑** and **↓**, or **Delete**. Delete asks first. The area's label stays on its mail; only the area goes, so its mail moves to **Needs sorting**. |
| **Fed by** | The categories (Personal, Social, Promotional, Notifications and Forums) and labels that feed the area. |
| **Drawer archives after** | How long the area's drawer waits before auto-archive. |
| **In sidebar** | Clear it to remove the area from the sidebar but keep it in the Inbox. |

**Add area** and **Day-one setup** are above the table. On a phone, each area is a card instead of a table row.

## Move the line

The line is a score. Mail at or above it is Important; mail below it goes to the area's drawer. The score is learned from what you do. **Why is this ranked here?** on a message explains its score.

1. In the Inbox, find **the line**, the bar between the Important mail and the drawer.
2. Choose **stricter** (fewer messages to review) or **looser** (more).
3. Read the preview, for example "at 0.65: 12 to review · 40 in drawers".
4. Choose **Apply**.

Nothing moves until you apply. You can also set it in Settings → **Sorting** → **The line**, which shows how the last 7 days would have looked.

**To correct one message:**

- Press `!` to mark it **Important**, or `n` to mark it **Not important**.
- Or press `Shift+↑` or `Shift+↓` to move it above or below the line.

## Drawers

A drawer holds an area's Not important mail, below the line. It is already on the page, under the line on that area's tab (and under its own "drawer" heading on **All**), so there is nothing to open.

The line, or the drawer's heading, says how long its mail waits ("archives after 7 days") or "never archives". "Auto-archive off" means a period is set, but auto-archive is not running yet.

- **Archive all** archives everything in the drawer after you confirm. It is at the end of the line on an area's tab, and on the drawer's heading on **All**.
- A drawer only archives. It never deletes and never marks mail read. Archived mail stays in **All mail** and in search.
- Set how long each area waits in Settings → **Sorting** → **Areas and drawers**: **Drawer archives after** in the area's row, or **Default drawer period** above the table.

If you see "Auto-archive is off", drawers do not archive by themselves, whatever their periods say. Choosing a drawer period in [Day-one setup](#day-one-setup) turns auto-archive on; your operator can turn it on too.

## Bundles

A bundle is an area that groups newsletters and similar mail by sender, so you read them in one place. A bundle shows one row for each sender or mailing list instead of one row for each message.

Each row shows:

- who it is from, or the name of the mailing list;
- how many messages are unread;
- the subject and time of the newest message.

A bundle has no Important and Not important line, because the bundle is already where mail that can wait goes. Open a row to see that sender's messages, and open a message as usual.

**Row actions.** Under each row are four buttons:

- **Mark all read** marks that sender's unread messages as read.
- **Archive all** archives that sender's messages.
- **Unsubscribe** opens the same unsubscribe window as the message view. It explains that unsubscribing tells the sender your address is real, and it does nothing until you choose a way to unsubscribe. If the sender's newest message has no unsubscribe link, the window says so.
- **Read as digest** reads that sender's unread messages in one scroll, as described below.

Mark all read and Archive all offer **Undo**.

**Read as digest.** To read a bundle's newsletters without opening them one at a time, choose **Read as digest**. It is on the bundle's own row, which reads for example "Newsletters: 3 unread", and under each sender's row. The first reads all the bundle's unread messages and the second only that sender's. It does nothing when there is nothing unread.

A digest shows those messages one after another in one scroll, newest first. It is a window over the Inbox, so close it when you are done.

- Each message appears as it does when you open it on its own: the same sandboxed view, with remote images blocked until you choose **Show remote content** for that one message. Allowing one message's images does not allow another's.
- Each message has its sender, subject and date, **Mark as read**, **Archive**, and **Unsubscribe** where the message offers it.
- A message counts as read when you mark it. Scrolling past it does not.
- **Archive all read** archives the messages you have marked read in this digest. **Archive** and **Archive all read** offer **Undo**.
- It shows 10 messages, then **Show more** with how many are left. A message's text loads as you scroll to it.
- Press `j` and `k` for the next and previous message, `e` to archive the one you are on, `Shift+I` to mark it read, `Shift+E` for **Archive all read**, and `Esc` to close the digest and return to the button you used.

If the Inbox has not loaded all of a bundle, the digest says how many messages it covers.

The Inbox loads all of a bundle by itself, up to 500 Important and 500 Not important conversations, so the counts and the two actions cover the whole bundle. If a bundle holds more than that, a line under it says how many are loaded. The counts and the actions then cover only those, and the rest appear as you archive them. If part of a bundle could not be loaded, **Show more** tries again.

**Bundle a sender.** Open a message and choose **Bundle mail like this**. Pick a bundle, or make a new one by choosing **A new bundle** and naming it. From then on, new mail from that sender, or from that mailing list if the message came from one, goes to the bundle. Mailroom then asks "Move the 34 earlier messages too?" with the real count. Choose **Move** to move them, or **Not now** to leave them where they are. Messages you filed in another area yourself stay there.

To take a sender out, open one of its messages and choose **Stop bundling**.

**Set up bundles in Settings.** Go to Settings → **Sorting** → **Areas and drawers** → **Bundles**. For each area you can:

- choose whether it shows as a **List** or a **Bundle**. A bundle that still has senders in it cannot go back to a list. Remove its senders first;
- turn **Notify me** on or off for a bundle. It is off by default, so a bundle does not buzz your phone. A sender you marked as VIP always notifies;
- choose **When mail comes in**: **As it arrives**, or **At a set time** on the days you check;
- see the senders and lists in a bundle, **Remove** one, or add one by typing its address or its mailing list ID.

**Mail at a set time.** With a set time, new mail in the bundle waits and comes into the Inbox together, for example every day at 18:00. Until then the bundle says how many messages are waiting and until when. Choose **Show now** to see them sooner.

- Waiting mail isn't counted in the Inbox and doesn't notify you. If **Notify me** is on, you get one notification when it comes in.
- Search and folders have the mail right away, and so do other mail apps.
- Mail from a VIP sender never waits, and neither does mail that you move into the bundle yourself.
- If you go back to **As it arrives**, everything that is waiting comes in at once.

A sender or list can be in only one bundle. Your block list and your own rules win over a bundle, so a blocked sender's mail never goes into one.

## Starred

Star a message you need to come back to. Press `s` on a message, or choose **Star**, to star it or remove the star.

Open **Starred** in the sidebar to see all starred mail, grouped as **Today**, **This week**, **Over a week** and **Over a month**. Your [follow-ups](#follow-ups) are listed above it.

The strip above the Inbox's tabs links to this page. Set when it starts reminding you in Settings → **Sorting** → **Starred** (**Remind me after**). Starring never moves or deletes anything.

## Follow-ups

Mailroom reminds you of conversations that went quiet. The strip above the Inbox's tabs counts them ("Follow up · 2") and links to the Starred page, where each one has **Done** and **Snooze…**.

Turn them on in Settings → **Sorting** → **Starred**:

- **Remind me when no one has answered my mail for a week**
- **Remind me about mail I haven't replied to** (off until you turn it on), with **Remind me after** a number of days

A reminder stops by itself a month after the message.

## Day-one setup

The first time you sign in with mail, a four-step setup sorts your folders into areas. Every step shows a preview and changes nothing until you choose to.

1. **What is in your account**: your folders, and how new mail should arrive.
2. **The mail already in those folders**: how far back counts as new, and what to do with older mail. You can undo this step.
3. **Rules, learned from your folders**: proposed rules, each showing what it would have done.
4. **The line and the drawers, to start**.

Choose **Skip setup** at any time. To run it again, or to import one folder later, go to Settings → **Sorting** → **Areas and drawers** → **Day-one setup**.

## Related

- [Sorting your mail](sorting.md)
- [Settings map](settings.md)
- [Keyboard shortcuts](keyboard-shortcuts.md)
