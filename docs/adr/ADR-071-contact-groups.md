# ADR-071: Contact groups: one list by name, synced where it came from

- **Status:** Accepted (2026-12-25; Q162–Q164 answered as proposed).
- **Issue:** #342 (parent #6)
- **Builds on:** ADR-066 (cards, edits as intents, what goes out), ADR-041 (merge by tombstone).

## Context

People keep groups such as "Family" or "Team" in their address books. #342 asks for them in Mailroom: on the Contacts page, when addressing mail, and in both directions with the address book.

vCard has two ways to say that someone is in a group, and a server may hold either or both:

| Form | Where the membership is | An empty group | Renaming |
|---|---|---|---|
| **Group card**: a card with `KIND:group` (4.0) or `X-ADDRESSBOOKSERVER-KIND:group` (3.0) and a `MEMBER` line for each member's UID | In one card, apart from the people | Exists | One card is written |
| **`CATEGORIES`** on each person's card | In every member's card | Can't exist | Every member's card is written |

Three harms, worst first:

1. **Mail to someone who should not get it.** A group stands for people the user no longer sees one by one.
2. **Damage to the address book.** Renaming a category rewrites many cards. `go-vcard` turns `CATEGORIES:Family,Team` into one group (ADR-066).
3. **Telling another company who is in "Creditors".** What a group is called says something about its members.

## Decision

### 1. The model

- A **group** has a name and members. Members are contacts. It is a new JMAP type, `ContactGroup`, with its own change rows, forced RLS and a place in the export.
- **Two groups never have the same name**, compared without case and outer spaces. So "Family" as a group card, "family" as a category and "Family" in a second address book are one group in Mailroom. A person means the same people by it, and compose needs one answer for one name.
- A **place** links a group to an address book, as a group card or as a category. A group can have several places, or none.
- A merge moves memberships to the contact that stays, and separating gives them back. A deleted contact leaves its groups.

### 2. Reading

- A group card's `MEMBER` lines name UIDs (`urn:uuid:` or bare). A UID that no card of that address book has is **kept in the card and counted**, and never dropped by a later edit.
- Each value of a `CATEGORIES` line is a group. An escaped comma belongs to the name.
- A name is cleaned as a contact's is. One that is empty or over the limit is left out and counted.
- Who is in a group is worked out when it is read, from the cards that keep it and from those the user put in it in Mailroom. Linking, merging or deleting a card has no second list to bring in line.
- A member who leaves on the server leaves in Mailroom, unless another place of the group still has them.

### 3. What goes out (Q162)

**A group syncs where it came from. A group made in Mailroom stays in Mailroom until the user adds it to an address book.** That is ADR-066 section 5's rule, applied to groups.

- Adding or removing a member edits the group's places in the address books where that contact has a card. A member without a card there is in the group in Mailroom only, and the group says how many those are. Nobody gets a card because of a group.
- Edits are intents on one membership ("add this UID", "remove this category"), with `If-Match` and a fresh read, as for details. Both sides adding different members keeps both.
- A new group takes the form its address book already uses. In one that has no groups, it is a group card.
- A rename writes the group card, or each member's category. Those that fail are listed with the other failed changes, and the group shows its new name meanwhile.

### 4. Deleting (Q163)

**Deleting a group asks first, says how many people are in it, and deletes the group from its address books too.** The people and their cards stay. Deleted on the server, a group that has no other place goes from Mailroom. The group card is kept for 30 days and can be put back like any other card.

Where the user takes a card or an address book out of Mailroom and keeps the contacts, those stay in their groups in Mailroom, and a group that was kept nowhere else stays too.

### 5. Addressing mail

- Compose offers groups next to contacts. Choosing one **puts its members in the field at once**, one chip each, where the user can remove any of them. Nothing about the group is stored in the draft, and nothing is expanded at send time (harm 1).
- Members without an address are left out, and the field says who.
- One with several addresses gets the one with the most mail, as when the contact is chosen alone.
- An address that is in To, Cc or Bcc already is not added again.
- Above 20 people in To or Cc, compose suggests Bcc once, since every member would see the others' addresses.

### 6. The API

`ContactGroup/get`, `/query`, `/set` and `/changes` in `urn:mailroom:contacts`. A device may read groups if it may read contacts. Only a person changes one, as for contacts.

### 7. Search (Q164)

**Not in 2.3.** `from:group:family` would be useful, and it needs the group's addresses resolved at query time, saved searches that change when the group does, and a rule for a group that is gone. That is a change of the search language, and has its own issue (#523). Decided in [ADR-079](ADR-079-search-by-contact-group.md).

## Alternatives considered

- **Show the two forms as two things.** It is how the servers work, and not how anyone thinks of "Family".
- **A group per address book, names may repeat.** Then compose asks which "Family", and moving someone between address books loses them.
- **Convert categories to group cards.** It rewrites cards for no gain the user asked for, and apps that read only categories lose the groups.
- **Expand at send time.** A member added after the draft was written would get the mail unseen.

## What is not known yet

CI runs both forms against a real Radicale and a real Nextcloud: reading, changing while the phone changes the same card, adding, and deleting. **iCloud and Fastmail have not been tried**, and neither has what a phone's own app shows of a group in either form. No account is at hand to try them, so 2.3 doesn't wait for it: its release notes say so, and `mailroom-admin carddav-report` lets someone who has one look before anything changes.
