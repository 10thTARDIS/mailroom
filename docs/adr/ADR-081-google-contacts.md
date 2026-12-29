# ADR-081: Google contacts

- **Status:** Proposed. The maintainer decides with the test version of 2.6.
- **Issue:** #344 (parent #97).
- **Builds on:** ADR-046 (Google sign-in for mail), ADR-066 (address book sync).

## Context

ADR-066 left Google out, because Google takes no password for contacts. It does speak CardDAV, the protocol Mailroom already uses, with the sign-in Mailroom already has for Gmail. The People API would be a second protocol for the same data.

What Google's guide says and what it leaves open: https, OAuth only; addresses have to be discovered each time; vCard 3.0; sync tokens that end after 29 days. It doesn't say whether a card changes its address or its UID after it is written, nor what happens to parts of a card Google doesn't know. The guide names neither the permission to ask for nor the API to switch on. Both are taken from [vdirsyncer](https://vdirsyncer.pimutils.org/en/stable/config.html), a CardDAV client that has worked with Google for years: `https://www.googleapis.com/auth/carddav` and "CardDAV API".

vdirsyncer also reports that the server differs from the guide: the well-known address leads straight to one address book, its principal answers 404, and nothing marks it as an address book. It warns about losing data when writing, and says that labels don't arrive as `CATEGORIES`, and that a birthday without a year is missing.

**We have no Google account to try this on.** Everything below is tested against stand-ins for both descriptions: the guide's and vdirsyncer's.

## Decision

### 1. An address book account can use a mail account's sign-in

`AddressBookAccount/set` takes `mailAccountId` in place of the server, the user name and the password. There is no second sign-in to keep: one Google account has one grant. Everything after the sign-in, from the preview to the questions about unclear cards, is ADR-066 unchanged.

### 2. The person is asked only when they add their contacts

Connecting a Gmail account asks for mail and nothing else, as before. **Add the contacts of…** asks Google for the contacts too, through the same page as reconnecting. A person who unticks them keeps the mail sign-in they had.

A new sign-in at Google replaces the whole grant. So a later reconnect asks for the contacts again if the grant had them or an address book uses it. Otherwise fixing the mail would quietly end the contacts.

### 3. Mailroom only reads

Every Google address book is read-only, whatever Google says. A card written wrongly would be wrong on the person's phone, we can't see what Google makes of one, and other clients warn about exactly this. Writing needs a decision of its own, after someone with a real account has tried it.

Google has no permission just for reading over CardDAV, so its page speaks of editing and deleting. Mailroom says so before the person goes there.

### 4. The token goes to one host

The same token opens the person's mail. The client sends it to `www.googleapis.com` over https and nowhere else: no other name under that domain, no other port, no redirect elsewhere. This is stricter than ADR-066 section 7, where the person can agree to a second host. A password is never sent there: an address book with that server and a password is refused before anything is sent.

### 5. The operator turns it on

`MAILROOM_GOOGLE_CONTACTS`, off by default. The operator has to allow it in their Google project first, and until then everybody who tried would be refused by Google.

### 6. When the sign-in ends

- The grant ends, or Google refuses the token twice: the address book waits, and says **Sign in again**. Reconnecting the mail account wakes it too.
- Google answers that the contacts aren't allowed: an error that names Google. It is tried again at growing intervals, because the operator may be the one who has to fix it.
- The mail account is disconnected or deleted: the contacts stay and stop syncing. The same Google account can take them up again.

- Google moves an address book: it reads as no longer listed. Disconnecting and adding it again finds the new place. Google's guide asks clients to look again every few weeks; doing that by itself waits until we have seen it happen.

## Not now

- Writing to Google (section 3).
- The People API, and "Other contacts", which CardDAV doesn't have.
- Contacts without mail: a Google account has to be connected for mail first.
