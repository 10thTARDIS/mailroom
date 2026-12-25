<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Contacts, calendar and out of office

How to manage the people you write to, answer meeting invitations, and set an automatic reply.

**On this page:** [Contacts](#contacts) · [VIPs and blocking](#vips-and-blocking) · [Merge contacts](#merge-two-addresses-into-one-contact) · [Meeting invitations](#meeting-invitations) · [Out of office](#out-of-office)

## Contacts

Mailroom builds your contacts from your mail: people you send to appear by themselves. Open **Contacts** in the sidebar to:

- search them;
- show **All saved**, **VIP**, **Has a key** or **Blocked senders**;
- sort by **Name** or **Last mail (newest first)**.

To add someone else, choose **Add a contact…** and fill in a name, an email address, or both. They don't need to have written to you. If Mailroom already knows the address from your mail, that person is added with their history. Your own addresses can't be contacts.

Open a contact to see their addresses, how often you have written, recent mail (**See all mail with …** runs a search), and the key you hold for them.

- **Edit name** sets *your* name for them. **Use theirs** goes back to the name their mail uses.
- **Details** holds phone numbers, postal addresses, websites, a birthday and more. Choose **Add details** (or **Edit details**), add as many as you like, give each a label such as "work", and choose **Save details**.
- **Notes** holds up to 4,000 characters, for you only.
- **Remove from contacts…** hides them from the list. Nothing is deleted: mail, keys, notes and any block stay.

## VIPs and blocking

- **VIP** marks someone you always want to hear from. Their mail can notify you during quiet hours, and `is:vip` finds it. Turn it on or off on their contact page, on the sender card, or in Settings → **Privacy and security** → **Senders**.
- **Block…** sends their new mail to Junk or Trash (you choose, under **New mail from them goes to**). Mail already here stays where it is. A block matches the exact address. **Unblock** reverses it.

## Merge two addresses into one contact

If someone writes from two addresses:

1. Open one contact and choose **Merge with…**.
2. Search for the other and review **What will be combined**.
3. Choose **Merge**.

Keys stay tied to each address. Both contacts' details are kept, so remove any you now have twice. **Separate…** splits them apart again and gives each contact its own details back. A contact that had no email address is listed there by name.

## Meeting invitations

An email with a calendar invitation shows a card above the message with **When**, **Where**, **Organizer** and **Guests**.

Choose **Accept**, **Maybe** or **Decline**. Mailroom sends your answer to the organizer from the address the invitation was sent to. Like any message, the answer waits briefly in the Outbox, so **Undo send** works.

- If the event was canceled or updated, the card says so.
- If the invitation was not sent to an address you can send from, it says it cannot be answered here.
- An update that cannot be verified as from the organizer changes nothing else.

Mailroom does not have a calendar view or sync with calendar apps. Add events to your calendar yourself.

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
