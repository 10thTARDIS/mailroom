<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Contacts, calendar and out of office

How to manage the people you write to, answer meeting invitations, and set an automatic reply.

**On this page:** [Contacts](#contacts) · [From a file](#bring-contacts-from-another-program) · [Groups](#contact-groups) · [Photos](#photos) · [VIPs and blocking](#vips-and-blocking) · [Connect an address book](#connect-an-address-book) · [Merge contacts](#merge-two-addresses-into-one-contact) · [Connect a calendar](#connect-a-calendar) · [See your calendar](#see-your-calendar) · [Add or change an event](#add-or-change-an-event) · [Meeting invitations](#meeting-invitations) · [Out of office](#out-of-office)

## Contacts

Mailroom builds your contacts from your mail: people you send to appear by themselves. Open **Contacts** in the sidebar to:

- search them;
- show **All saved**, **VIP**, **Has a key** or **Blocked senders**;
- sort by **Name** or **Last mail (newest first)**.

To add someone else, choose **Add a contact…** and fill in a name, an email address, or both. They don't need to have written to you. If Mailroom already knows the address from your mail, that person is added with their history. Your own addresses can't be contacts.

Open a contact to see their addresses, how often you have written, recent mail (**See all mail with …** runs a search), and the key you hold for them.

- **Add photo** puts a picture on the contact. See [Photos](#photos).
- **Edit name** sets *your* name for them. **Use theirs** goes back to the name their mail uses.
- **Details** holds phone numbers, postal addresses, websites, a birthday and more. Choose **Add details** (or **Edit details**), add as many as you like, give each a label such as "work", and choose **Save details**.
- **Notes** holds up to 4,000 characters, for you only.
- **Remove from contacts…** hides them from the list. Nothing is deleted: mail, keys, notes and any block stay.

### Bring contacts from another program

Export your contacts there first, as a vCard file (`.vcf`) if it can. Google Contacts, Outlook and Thunderbird can also write CSV, which works when its column names are in English.

1. On the Contacts page, choose **Add contacts from a file…** under the list, and pick the file.
2. Mailroom shows what is in it: how many people are new, how many get something new, how many you have already, and what is left out and why.
3. Someone in the file may have addresses of several of your contacts. Check those who are one person, and Mailroom joins those contacts.
4. Choose **Add … people**.

People are matched by email address and never by name. What a contact has already stays, and nothing is sent to an address book. You can add the same file again: nobody is added twice, unless you changed a contact that has no email address.

## Contact groups

A group is a list of people with a name, such as "Family". Choose one under **Group** on the Contacts page to see everyone in it.

- **Make one** with **New group…**.
- **Put people in it.** Choose **Choose contacts…** under the list, check the people, then **Add to group…**. On a contact's page, **Add to group…** does the same for that person. **Remove from …** takes people out.
- **Write to a group.** Type its name in **To**, **Cc** or **Bcc** and choose it. Everyone in it is added at once, so you can see who gets the message and remove anyone. Mailroom names those it left out because they have no email address.
- **Find their mail.** **See their mail** above the list shows the mail from and to everyone in the group. In the search box, type `from:group:Family`. You can save that search, and it follows the group.
- **Rename…** and **Delete group…** are above the list. Deleting a group asks first. The people in it stay in your contacts.

**Groups and your address book.** Groups in a connected address book appear in Mailroom, and a group with the same name in two address books is one group here. What you change goes to the address book within about a minute, and deleting the group deletes it there too. A group you make in Mailroom stays in Mailroom until you choose **Add to address book…** above its list. People who have no card in that address book stay in the group in Mailroom only, and the group says how many they are.

## Photos

Photos in a connected address book show in the contacts list, on the contact's page and on the card you get when you select a sender's name.

- **Add photo** or **Change photo** on a contact's page uses a picture of your own. When the contact is in an address book you can change, it goes there too, and so to your phone. **Remove photo** removes it in both, after asking.
- **Mailroom keeps a small copy** without the place and time your camera adds, and never sends that copy over a photo you didn't change.
- **A web address instead of a photo** is never opened, because that would tell its owner that you looked. The contact's page says so. You can add a photo yourself.
- **In the message list**, turn on **Show photos in the message list** in Settings → **Appearance**. It is off at first. A photo shows only when a check confirmed the sender's address, and never in Junk. If you see none, ask the person who runs your Mailroom whether older mail has been checked.
- **A photo doesn't prove who sent a message.** Look at the address and any warning.

## VIPs and blocking

- **VIP** marks someone you always want to hear from. Their mail can notify you during quiet hours, and `is:vip` finds it. Turn it on or off on their contact page, on the sender card, or in Settings → **Privacy and security** → **Senders**.
- **Block…** sends their new mail to Junk or Trash (you choose, under **New mail from them goes to**). Mail already here stays where it is. A block matches the exact address. **Unblock** reverses it.

## Connect an address book

Mailroom can sign in to the address book your phone uses, and bring in the people in it.

1. Go to Settings → **Accounts** → **Address books**.
2. Under **Connect an address book**, fill in the **Server address**, **User name** and **Password** from the table below, and choose **Connect**.
3. Check **Sync** next to an address book. Mailroom reads it and shows what importing it would do: how many new contacts, how many cards join a contact you already have, and what is left out. Nothing changes yet.
4. Choose **Import**. Mailroom then checks for changes every 15 minutes.

| Provider | Server address | User name | Password |
|---|---|---|---|
| iCloud | `contacts.icloud.com` | Your Apple Account email address | An app-specific password, made in your Apple Account's sign-in settings |
| Fastmail | `carddav.fastmail.com` | Your full Fastmail address | An app password with access to contacts, made in Fastmail's privacy and security settings |
| Nextcloud | Your Nextcloud address, such as `cloud.example.com` | Your Nextcloud user name | An app password, made in Nextcloud's security settings |
| Another provider | The CardDAV address on its help pages | As its help pages say | An app password if it offers one |

- **Cards are matched by email address**, never by name, and Mailroom never merges two people by itself. A card whose addresses could belong to more than one person waits in the list until you say whose it is.
- **What you wrote in Mailroom stays**: a name you gave a contact, your notes, VIP and blocks.
- **Your edits are sent back.** When you change the name or the details of a contact that came from an address book, the change is there within about a minute. Your notes, VIP, blocks and addresses learned from mail are never sent, and importing by itself changes nothing in the address book.
- **Add a contact to your address book** with **Add to address book…** on the contact's page. You choose which of their email addresses go. For several at once, use **Choose contacts…** under the list of contacts. Nothing is added by itself, however often you write to someone.
- **Email addresses Mailroom learned from mail** stay in Mailroom until you send them. When someone's entry lacks one, their contact page says so, and **Add there…** lets you choose which to add.
- **Delete someone from your address book** with **Delete…** next to its name on the contact's page. They are deleted on your phone too, and stay in Mailroom. Removing a contact in Mailroom never deletes them from the address book.
- **When a change can't be sent**, the contact's page and **Address books** in Settings say what it was and why. If the same thing was changed on your phone, that version stays. **Apply again** sends yours once more: a name or a birthday is replaced, and a phone number or other detail is added next to theirs. **Dismiss** takes it off the list. Mailroom keeps these for 30 days.
- **When a card is deleted there**, the details that came from it go, and the contact and its mail stay.
- **When an entry was matched to the wrong contact**, choose **Not this person…** next to the address book on that contact's page. The entry gets a contact of its own, with the details that came from it. If that person was in your contacts already, merge the two. Nothing changes in the address book.
- **Undo a deletion** under **Address books** in Settings, which lists the contacts deleted in the last 30 days, on your phone or in Mailroom. **Put back** writes one to the address book again exactly as it was.
- **"Paused"** means many cards disappeared at once, which can be a mistake or a fault on the server. Mailroom removes nothing until you choose **Remove their details**. **Check again** looks whether they are back.
- **Use an app password** wherever you can. It gives access to less than your main password, and you can cancel it without changing anything else.
- **Google contacts** need no password. Connect the Gmail account with **Connect Gmail** first, then choose **Add the contacts of…** under **Address books** in Settings. Google asks you to allow it, and you come back to choose what to import. Mailroom only reads them: a change you make in Mailroom stays in Mailroom. Google may leave out labels, and birthdays without a year. If you don't see the button, the person who runs your Mailroom hasn't turned this on.
- **"Sign in to … ?"** appears when your provider sends Mailroom to a server under another name. Your password has not been sent there. Choose **Sign in there** only if you know the name belongs to your provider.
- **A server on your own network** has to be allowed by the person who runs your Mailroom. The message says which setting to use.
- **Change password** signs in again with a new one. **Disconnect…** makes Mailroom forget the password and the address books, and asks whether to remove what was imported. Nothing is deleted on the server.
- **Unchecking Sync** only stops the updates. Your contacts stay as they are, and checking it again goes on from there.

## Merge two addresses into one contact

If someone writes from two addresses:

1. Open one contact and choose **Merge with…**.
2. Search for the other and review **What will be combined**.
3. Choose **Merge**.

Keys stay tied to each address. Both contacts' details are kept, so remove any you now have twice. **Separate…** splits them apart again and gives each contact its own details back. A contact that had no email address is listed there by name.

## Connect a calendar

See the calendar you already have beside your mail. It stays where it is: Mailroom keeps an encrypted copy and checks for changes. A server is checked every 15 minutes and a link every hour.

**With a calendar server.** In **Settings**, **Accounts**, **Calendars**, enter the server's address, your user name and your password. Many providers want an app password here. Then choose which calendars to sync. This works with servers that speak CalDAV, such as iCloud, Fastmail and Nextcloud. We tested it with servers of our own (Radicale and Nextcloud) and not yet with iCloud or Fastmail accounts. If yours doesn't work, tell us.

**With a link.** For a calendar you can read and not change, such as holidays or a team's schedule, paste its link under **Subscribe with a link**. It starts with `https://` or `webcal://` and often ends in `.ics`. Whoever has the link can read the calendar, so Mailroom never shows it again.

For a Google calendar, open its settings at Google and copy the **secret address in iCal format**.

If the server has an address on your own network, the person who runs Mailroom has to allow it first (`MAILROOM_PRIVATE_ADDRESS_BOOK_HOSTS`).

## See your calendar

**Calendar** in the sidebar shows your events as an **Agenda**, a **Week** or a **Month**. Choose an event to see when and where it is. On a phone, the week shows one day at a time; choose the day at the top.

- Times are in the time zone of the device you use.
- Under **Calendars**, choose which ones to show. Their colors come from the calendar's own server.
- A dashed outline means that the event doesn't make you busy.
- If Mailroom can't show everything in a calendar, it says which one.
- On a wide screen, the next 7 days are also beside your Inbox while no message is open. Choose **Hide** to put them away. To get them back, tick the box under **Calendars** on the calendar page. Each device remembers its own choice.

Mailroom has no reminders, so keep those in your calendar app.

## Add or change an event

1. On the calendar page, choose the day and then **New event**.
2. Fill in the **Title** and when it **Starts** and **Ends**. For a whole day or several, check **All day**. **Where** and **Notes** are up to you.
3. Choose the **Calendar** and then **Save**.

The event goes straight to your calendar's server, and to your phone the next time that syncs. To change or delete one, open it and choose **Change** or **Delete**. Deleting asks first, and the event is gone from your other devices too.

- **If somebody changed the event meanwhile**, nothing is saved. What you typed stays in the form, the rest shows the new version, and you can save again.
- **Events that repeat** are shown, and you change them in your calendar app.
- **Events with guests** too, because your calendar's server would write to the guests.
- **A calendar you subscribed to with a link** can only be read, and so can one that somebody shares with you that way.

## Meeting invitations

An email with a calendar invitation shows a card above the message with **When**, **Where**, **Organizer** and **Guests**.

Choose **Accept**, **Maybe** or **Decline**. Mailroom sends your answer to the organizer from the address the invitation was sent to. Like any message, the answer waits briefly in the Outbox, so **Undo send** works.

- If the event was canceled or updated, the card says so.
- If the invitation was not sent to an address you can send from, it says it cannot be answered here.
- An update that cannot be verified as from the organizer changes nothing else.

If you connected a calendar, the card also says what you have at that time, or that you are free. For a meeting that repeats, Mailroom compares the first date only. This is for you alone: your answer never mentions it.

**To put the meeting into your calendar**, choose which one next to **When you accept or say maybe, add it to**. Mailroom remembers your choice, and **No calendar** leaves it out. The organizer gets one answer, from Mailroom. **Undo send** takes the event out again.

- If the organizer changes the meeting, answer the new invitation. The event in your calendar is then updated.
- If the meeting is canceled or you decline it, the card says that it is still in your calendar, and **Remove it** deletes it there.
- An invitation to a single day of a repeating meeting can't be added. Do that in your calendar app.

## Out of office

An automatic reply for when you are away.

1. Go to Settings → **Accounts** → **Out of office**.
2. Switch on **Send an automatic reply** for the account.
3. Optionally set **First day away** and **Last day away**. With no first day it starts when you save; with no last day it runs until you turn it off.
4. Write the **Subject** and **Message**.
5. Choose how often one sender gets a reply (**Reply to the same sender at most once every this many days**, 1 to 30).
6. To reply only to people you know, check **Only reply to people I have written to or marked as VIP**.
7. Choose **Save the reply for** your account.

Things to know:

- Not every account can do this. One that cannot says "Not available for this account".
- Your mail provider sends the replies, not Mailroom, so they keep going while Mailroom is down.
- Mail your provider marks as junk gets no reply, and neither does mail sent to a catch-all address.
- If another rules script on your mail server takes over, Settings says "Another rules script is now active on your mail server, so the reply is not being sent."

## Related

- [Search](search.md)
- [Encryption (PGP)](encryption.md)
- [Settings map](settings.md)
