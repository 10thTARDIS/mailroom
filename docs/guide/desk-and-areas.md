<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# The desk and areas

How Mailroom arranges your inbox so that what needs you comes first.

**On this page:** [The desk](#the-desk) · [Areas](#areas) · [The line](#move-the-line) · [Drawers](#drawers) · [The in-tray](#the-in-tray) · [Follow-ups](#follow-ups) · [Day-one setup](#day-one-setup)

## The desk

The desk is your inbox, arranged by area. Along the top is a row of tabs: **All**, then one tab for each area, in the same order as the sidebar. Each tab shows how many messages in it need you, and an area with nothing waiting and an empty drawer is shown dimmed. It stays there, so you can always see all your areas.

Inside a tab you read from top to bottom:

1. **The mail that needs you** comes first.
2. **The line** is a bar across the list. It says what is on the far side of it, for example "the line · 2 in the drawer · clears after 7 days".
3. **That area's drawer** is below the line: mail the line decided can wait, drawn a little quieter.

It is one list, so the arrow keys and `j` / `k` carry on across the line into the drawer.

The **All** tab shows every area's mail that needs you, each group under its area's name, then a single line, then every area's drawer. The names are only labels: nothing on this page folds or hides.

The row of tabs never wraps onto a second line. If there are more areas than fit, it scrolls sideways and keeps the tab you are on in view. Mailroom remembers your tab on this device, and the address in your browser includes it, so a link opens the same tab. Use `[` and `]` to move to the previous and next tab, or the left and right arrow keys while a tab is focused.

Above the tabs, one slim strip shows what is in your in-tray and how long the oldest has been waiting, with **Open tray**, and a **Follow up** count when something is due. It links to the [In-tray page](#the-in-tray); nothing in it opens or expands.

Mail that belongs to no area yet appears on **All**, and gets its own **Needs sorting** tab while there is any. Place a message once and Mailroom adds the label and offers a rule. The sidebar's **Needs sorting** entry opens the whole queue.

## Areas

An area is a group of mail, such as **Primary**, **Updates** or **Promotions**. Each area is tied to a label: putting a message in the area means applying that label. The label exists in Mailroom only; other mail apps do not see it.

To see why a message is in its area, open the sender's name for the sender card, which has **Why it is here** and the **Area**. The area can have been set by:

| Shown as | Meaning |
|---|---|
| you placed it | You moved it |
| by rule | One of your rules |
| Learned sorting | [Learned sorting](sorting.md#learned-sorting) |
| by the desk's plan | [Day-one setup](#day-one-setup) |
| filed by an AI tool (API key) | An [assistant](ai-assistants.md) |
| automatically | The built-in sorting of mail by what it does |

Manage areas in Settings → **Sorting** → **Areas and drawers**. It is one table with a row per area and four columns: **Area**, **Fed by**, **Drawer clears after** and **In sidebar**. In a row you can change what feeds the area (the category tabs and labels under **Fed by**, which are checkboxes shown in the row), how long its drawer waits, and whether it is in the sidebar (untick **In sidebar** to remove it from the sidebar but not from the desk). Each row also has **Rename**, **↑** and **↓** to reorder, and **Delete**, which asks first (the label stays on its mail, and the mail moves to **Needs sorting**). **Add area** and **Day-one setup** are forms above the table. On a phone each area is a stacked card instead of a table row.

## Move the line

The line is a score. Mail at or above it is on the surface waiting for you; mail below it goes to the area's drawer. The score is learned from what you do, and **Why is this ranked here?** explains each message.

1. On the desk, find **the line**, the bar between the mail that needs you and the drawer.
2. Choose **stricter** (fewer messages to review) or **looser**.
3. Read the preview, for example "at 0.65: 12 to review, 40 in drawers".
4. Choose **Apply**.

Nothing moves until you apply. You can also set it in Settings → **Sorting** → **The line**, which shows what the last 7 days would have looked like.

To correct a single message, press `!` to mark it important or not important, or use `Shift+↑` and `Shift+↓` to move it above or below the line.

## Drawers

A drawer holds an area's mail that sits below the line. It is already on the page, under the line on that area's tab (and under its own "drawer" label on **All**), so there is nothing to open. The line, or the drawer's label, says how long its mail waits ("clears after 7 days") or "never clears". If it also says "sweep off", the period is set but nothing is running it yet.

- **Archive all** archives everything in the drawer after a confirmation. It sits at the end of the line on an area's tab, and on the drawer's label on **All**.
- A drawer only archives. It never deletes and never marks mail read, and archived mail stays in **All mail** and in search.
- Set how long each area waits in Settings → **Sorting** → **Areas and drawers** (**Drawer clears after** in the area's row, or the **Default drawer period** above the table).

If you see "Sweeping is switched off for this login", drawers will not archive by themselves until you pick a drawer period in day-one setup.

## The in-tray

The in-tray is for mail you must come back to. Press `s` on a message to put it there or take it out; the star icon on a message is the same in-tray flag, labelled **In-tray**. Open **In-tray** in the sidebar to see everything in it, grouped as **Today**, **This week**, **Over a week** and **Over a month**.

The strip above the desk's tabs links to this page, where the in-tray is listed with your follow-ups above it. Set when the strip starts nagging in Settings → **Sorting** → **In-tray** (**Nag after**). It never moves or deletes anything.

## Follow-ups

Mailroom reminds you of conversations that went quiet. The desk's strip counts them ("Follow up · 2") and links to the In-tray page, where each one shows **Done** or **Snooze…**. Turn them on in Settings → **Sorting** → **In-tray**:

- **Remind me when no one has answered my mail for a week**
- **Remind me about mail I haven't replied to** (off until you turn it on), with **Remind me after** a number of days

A reminder stops by itself a month after the message.

## Day-one setup

The first time you sign in with mail, a four-step wizard turns your folders into a desk. Every step shows a preview and writes nothing until you choose to.

1. **What is in your mailbox**: your folders, and how new mail should arrive.
2. **The mail already in those folders**: how far back counts as new, and what to do with older mail. You can undo this step.
3. **Rules, learned from your folders**: proposed rules, each showing what it would have done.
4. **The line and the drawers, to start**.

Choose **Skip setup, open the desk** at any time. To run it again or import one folder later, go to Settings → **Sorting** → **Areas and drawers** → **Day-one setup**.

## Related

- [Sorting your mail](sorting.md)
- [Settings map](settings.md)
- [Keyboard shortcuts](keyboard-shortcuts.md)
