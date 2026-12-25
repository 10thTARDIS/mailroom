# ADR-066: Address book sync (CardDAV): matching, conflicts, deletion, and what goes out

- **Status:** Accepted (2026-12-25). Q151–Q153 and Q155 answered by the maintainer, each as recommended.
- **Issue:** #337 (parent #6)
- **Amends:** spec §4a (address-book edits are intents too), §9 (threat-model table) and §10a (what `go-webdav` gives us); feature matrix §7; the acceptance criterion of #341 (section 8).
- **Builds on:** ADR-041 (saved contacts, merge by tombstone), ADR-040 (contact keys), spec §3's rule that third-party protocol code sits behind our own interfaces, `internal/egress`.

## Context

Mailroom's contacts come from mail: one contact per address, with the user's own markers on top (saved, name, notes, VIP, block, keys). A card in an address book is a different thing: one *person*, with several addresses, phones and details, owned by another server and edited from a phone. v2.3.0 joins the two, in both directions.

Three harms to design against, worst first:

1. **Damage to the user's real address book.** It is usually the only copy, and it is shared with their phone. A bad write reaches every device in minutes.
2. **Two people folded into one.** The wrong person gets the mail, and possibly an encrypted message for the wrong key.
3. **Correspondents published by accident.** Mailroom knows everyone the user has ever written to. None of that belongs on another company's server unless the user puts it there.

Being slow to sync, or asking one question too many, costs far less than any of these.

### What a probe of the libraries found

Spec §10a expects `go-webdav` to provide the client. `go-webdav` v0.8.2 and `go-vcard` v0.1.0 were run against small synthetic inputs:

| Probe | Result |
|---|---|
| Decode a card and encode it again, 11 property shapes | 10 of the 11 came back different; only a plain `NOTE` survived |
| `CATEGORIES:Family,Team` | Becomes `Family\,Team`: two groups turn into one |
| `ADR` with an escaped `;` | The backslash is escaped again, so the address splits in the wrong place |
| Inline `PHOTO` data URI | Its comma is escaped, which corrupts the photo |
| Quoted-printable value with a soft line break; a line without a colon | The rest of the value, or the whole line, is dropped with no error |
| A home set on another host (how some large providers answer) | Only the path is returned; the host is lost |
| A PUT answered with a weak ETag | The write succeeds and the client reports an error, so a retry follows a write that already happened |
| A 301 or 302 on `PROPFIND` (common on `/.well-known/carddav`) | Go's HTTP client repeats the request as `GET` |

By reading the source: the client also returns only the parsed card, never the bytes the server sent.

So a decode, change, encode round trip would do harm 1 on the first edit of an ordinary card, without an error.

## Decision

### 1. The model: a contact has links to cards

- An **address book account** holds the server address, the user name and the sealed password. An **address book** is one collection in it, with a "sync this" switch, off until the user turns it on.
- A **card** row is one remote object: address book, href, UID, ETag, and the **raw vCard exactly as received**, encrypted at rest.
- A card links to **at most one** contact. A contact may have **several** cards: the same person in two books, or two linked contacts the user merged.
- **An address still belongs to one contact** (`contact_addresses` is unique per user and address). When two cards list the same address (a shared family address), the contact that has it keeps it. The other card's contact shows the address as shared, and the raw card keeps it, so it is never removed from the server.
- A card with **no email address** makes a contact with no addresses. The contact list and its counts join through addresses today and would miss it, so #338 fixes those queries first, with a test.
- Merging and separating in Mailroom **never merges, splits or deletes cards**. Links move with their contact, as addresses and keys do. A contact with several cards sends an edit to the card the edited detail came from; a new detail goes to the card linked first, unless the user picks another.

### 2. Matching on first sync (Q151)

By email address only, compared as `contact_addresses` compares them. Never by name: two people share a name more often than an address book admits.

| The card's addresses | What happens |
|---|---|
| None is known | A new contact is made and linked |
| All known ones belong to one contact | The card links to it |
| They belong to several contacts | **A proposal.** Nothing is linked or merged until the user says so |
| The card has no address | A new contact, linked |
| Another card in the same book already linked that contact | **A proposal**: same person, or two people sharing an address? |
| The card can't be parsed, or holds nothing to tell a person by | Counted, kept and shown; never written back |
| The card is a group: a list of other cards | Counted and kept, with no contact (#342) |

- **A proposal is answered card by card:** it belongs to one of the contacts, they are all one person (they are merged, which Separate undoes), or it is someone else, who becomes a new contact. A shared address stays with the contact that has it. The choices are worked out again when the user answers, because mail goes on changing the contacts.
- The report comes first (#340): a count for each row above, before anything is created.
- A match is only ever made on an address **in the card**. Addresses Mailroom learned by itself never cause one.
- **The first link overwrites nothing typed by hand.** If the user gave the contact a name in Mailroom and the card has another, Mailroom keeps showing the user's, pushes neither, and offers "Use the name from the address book". The report counts these.
- With no name typed by the user, the contact takes the card's, in place of one learned from mail. A detail the contact already has is not repeated, and one a contact can't hold stays in the card and is counted.
- Linking marks the contact saved, and remembers whether it was saved before (section 4 needs it).

*Added on 2026-12-25 while building it.* A match that turns out wrong is taken back with "Not this person…" on the contact's page. The card gets a contact of its own, and with it go the name, the details and the addresses that came from the card. An address that mail has come from or gone to stays where it is. The user merges the new contact with the right one, if there is one, so no second way of choosing a contact is needed. It is refused while an edit is on its way to the card, because that edit was meant for the other person, and when the contact would have nothing left.

### 3. Conflicts

A local edit is an intent on named fields ("the name is now X", "phone 2 is removed"), never "the card is now this". It mirrors spec §4a.

1. Read the stored raw card, change only the edited fields' lines (section 8), and `PUT` with `If-Match: <etag>`.
2. On `412`, fetch the card again and compare each edited field three ways: what it was when the user edited it, what the user made it, and what the server has now.
   - Changed only here: re-apply it.
   - Changed only there: take the server's.
   - Changed on both sides: **the server's value wins**, as spec §4a rules for anything a remote server can represent. The user's value is not lost silently: Activity records that their edit was not applied, with a button to apply it again.
3. After 5 rounds, or on a permanent refusal, the intent is dead-lettered and shown on account health.

*Added on 2026-12-25 while building it.* Edits that did not get there are listed with their values on the contact's page and under Settings → Address books, each with "Apply again" and "Dismiss". Activity says that one was lost and links to the contact; it doesn't say what was edited, because no Activity entry carries content. "Apply again" replaces a name or a birthday. Any other detail that was changed there is not known to be the same one any more, so the user's is added next to it and nothing of the server's is lost.

A `PUT` whose response was lost is not repeated blindly: the card is read first, and an edit already there counts as done. Weak ETags can't be used with `If-Match`; a server that gives only those gets a read-compare-write with the window stated in the docs, and its report says so.

`app.writeback_intents` needs a mail account and a message, so contacts get a table of their own with the same states.

### 4. Deletion (Q152)

**A card deleted on the server:**
- The link goes, and so do the details that came only from that card (phones, postal addresses, birthday).
- The contact, its addresses, mail history, VIP, block, keys and the notes typed in Mailroom all **stay**.
- The contact goes back to being saved or not, as it was before the link. If only the sync had saved it, it leaves the Contacts page.
- The encrypted raw card is kept for **30 days**, so "Put back" can restore it. (Changed on 2026-12-25 while building it: this first said from Activity. The list is under Settings → Address books, because no Activity entry carries a name. The card is written back byte for byte, and to the contact it was linked to, which is remembered for a card that has no email address.)

**What counts as deleted.** Only an explicit "gone" for that card from `sync-collection`, or its absence from a *complete* listing, and then only after a direct request for the card answers 404 or 410. An error, a timeout or a truncated listing never deletes. A card that disappears and reappears in the same pass with the same UID has moved, and keeps its link.

**Many at once.** If one pass would unlink more than 10 cards *and* more than a fifth of the book, the sync stops before the first and asks. An emptied or replaced book, a restored server and a wrong collection all look like this.

**From Mailroom:**
- Unsaving a contact never touches the server.
- "Delete from address book" is its own action. It names the book, asks for confirmation, and sends `DELETE` with `If-Match`; if the card changed since, it asks again. The contact keeps its details: the user deleted the card, not the person. (Settled 2026-12-25 while building it.)
- Disconnecting the account deletes nothing on the server. Mailroom removes the links, raw cards and password; the user chooses whether the imported details stay. Names stay either way.
- Turning a book off only stops its sync. The links and cards stay, so turning it on again goes on from there. (Changed on 2026-12-25 while building it: this first said that turning a book off removes them too. A switch should be safe to flip, and importing again would make a second contact of every card without an email address.)

### 5. What goes out (Q153)

**Nothing goes to an address book unless the user puts it there.** "Saved" can't be the trigger, because sending someone a message saves them (ADR-041), and the book would fill with every shop and support desk the user ever answered.

- A contact is added to a book by an explicit "Add to address book", one at a time or for a selection. The question lists the contact's email addresses, learned ones included, and sends those that are left checked. (Built one at a time first, 2026-12-25.)
- For a contact that has a card, edits to its synced details go out. That is what "sync" means to the user.
- **Never sent:** addresses Mailroom learned from mail (offered on the contact's page, for the user to choose), the alias a person reached the user at, mail counts, VIP, block, encryption keys, and Mailroom's own notes. A card's `NOTE` is a separate detail, labeled as coming from the address book, because the user wrote Mailroom's notes believing they stay in Mailroom.

### 6. Polling

- `sync-collection` (RFC 6578) where offered, otherwise a listing of ETags; on the existing sync runner's schedule and backoff, every 15 minutes, plus "Sync now" and straight after a local edit.
- A truncated result (507 on the collection) is continued from the token it carries. It is not an error and not a complete listing.
- An expired token means a full listing, compared by ETag. It re-imports nothing whose ETag is unchanged.
- A pass that finds no change writes no change rows. A `PUT` is followed by a read when the server returns no ETag, and the server's version is stored, so our own write doesn't come back as a remote edit.
- Limits, each reported when reached: 10,000 cards per book, 2 MB per card, 20 books per user.

### 7. Credentials and egress

- The password is sealed as mail credentials are (`credentials_ct`, `credentials_dek`, `envelope_ver`), under its own row and purpose. It never appears in a log, an error or Activity. The docs ask for an app password.
- `https` only. Every request goes through `internal/egress`. We follow redirects ourselves, keeping the method and body, with each hop checked.
- **Where the password may go:** the host the user typed, and hosts under the same registrable domain (which covers providers that give each user a numbered host). Any other host, whether from a redirect, a home set or a DNS record, stops and asks: "example.com sends you to books.example.net. Sign in there?" The answer is stored for that account.
- **Servers on a private network.** A self-hosted address book often has a private address, which egress refuses. `MAILROOM_ALLOW_PRIVATE_ACCOUNT_HOSTS` is not reused: an operator who set it agreed to IMAP and SMTP connections, and HTTP requests chosen by any user of the instance reach much more. A new `MAILROOM_PRIVATE_ADDRESS_BOOK_HOSTS` lists the **host names** allowed to have a private address, and is empty by default. It admits RFC 1918, loopback and unique-local addresses for those names only. Link-local addresses, including the cloud metadata service, stay refused. The refusal message names the setting.

### 8. The card is edited, never regenerated

- `internal/carddav` is our own small client behind our own interface: `PROPFIND`, multiget, `sync-collection`, `PUT`, `DELETE`. It keeps the received bytes, whole hrefs and ETags as sent. It is a few requests with XML bodies; working around the library on each of the findings above would be more code than that.
- `internal/vcard` holds a line-level reader and editor. It splits a card into unfolded properties that remember their original bytes, and an edit replaces, adds or removes only the lines of the edited field (and `REV`). Everything else is copied.
- **This replaces #341's "an unknown vCard field round-trips byte-identical"**, which was right about the aim and too weak: *every* property the user didn't edit is byte-identical in the request we send. What the server then stores is its own affair; some rewrite cards on receipt.
- XML can't carry a bare carriage return, so a card from a multiget has lost its original line ends; they are put back as CRLF. An edit therefore starts from the card fetched by itself, which is every byte.
- A card the reader doesn't fully understand is shown as far as possible, and is read-only.
- The CI server must be an independent implementation. `go-webdav`'s own server would share the parser's mistakes.

### 9. Which fields

| vCard | In Mailroom | Edited and sent |
|---|---|---|
| `FN`, `N` | Name | yes |
| `EMAIL`, `TEL`, `ADR`, `URL` with their type or Apple label | Details | yes |
| `ORG`, `TITLE`, `BDAY`, `NICKNAME`, `NOTE` | Details | yes |
| `CATEGORIES`, group cards | Groups | #342 |
| `PHOTO` | Photo, inline data only; a URL is never fetched | #343 |
| `KEY` | Kept, not shown, **never imported as an encryption key**: a card is not evidence for a key (ADR-040) | no |
| Everything else | Kept in the raw card, not shown | no |

Both vCard 3.0 and 4.0 are read. A card is written in the version it came in; a new card is 3.0, which every server we target accepts. Details are ordinary rows, readable by the server like names and notes today; the raw card is a sealed blob.

### 10. The API: extend `urn:mailroom:contacts` (Q155)

Revision 2 adds `details` and `cards` (book, state, read-only or not) to Contact, `create` in `Contact/set`, and an `AddressBook` object. It is additive, so revision 1 clients keep working.

JMAP for Contacts (RFC 9610) is not adopted now. Its ContactCard is a *card*. Mailroom's Contact is a *correspondent*: learned addresses, the alias they reached the user at, VIP, block, merge and separate, and whether a key has been verified. The standard has none of these; its card format does have a field for the keys themselves (`cryptoKeys`, RFC 9553). The rest would be vendor properties on someone else's type, every field would need a JSContact mapping, and it would become part of the stable API before a client has asked for it. Nothing here prevents it: the raw card is kept, so an RFC 9610 view can be added next to this one.

## Wording

New glossary terms in `docs/wording.md`, added when #339 ships:

| Term | Meaning | Not |
|---|---|---|
| **Address book** | A collection of contacts on another server that Mailroom syncs with. | CardDAV, collection |
| **Card** | One person's entry in an address book. | vCard, object |

Actions: **Add to address book**, **Delete from address book**, **Put back**, **Sync now**.

## Alternatives considered

- **Use `go-webdav` and `go-vcard` directly.** Fails harm 1; see the probe.
- **Read-only sync.** Much safer and about half the work, but #6 asks for both directions. It is still the order of delivery: #340 is useful before #341 exists, and v2.3.0 could ship without #341 if its tests don't hold.
- **Local edit wins a same-field conflict.** It contradicts spec §4a and needs a clock both sides trust.
- **Mirror remote deletes fully.** It would let a delete on a phone remove a block or an encryption key in Mailroom.
- **Sync every saved contact out.** Harm 3.

## Consequences

- **#338:** migration for details, address books, cards and contact intents, each with forced RLS, an isolation test and a place in the export and restore drill. New change-stream type for address books. A contact with no address appears in lists.
- **#339:** the client, discovery, the sign-in host rule and the private-host setting. Negative controls: a redirect to a private address; a redirect to another domain never receives the password.
- **#340:** the report with section 2's rows, then apply. The delete rules and the many-at-once stop, each with a control.
- **#341:** the line editor, tested over every shape in the probe table and by changing one field at a time and comparing all other bytes.
- **#342, #343, #344** build on this and add no new rule about matching, deletion or what goes out.
- The threat-model table gains the address-book password: whoever has it can read, change and delete the user's address book until it is revoked, and with a provider's main password, more than that.
- Saved contacts count as known senders for link warnings and junk decisions. Importing a book therefore widens both. That is wanted, since the user chose these people, and the report states how many it adds.

## Decisions recorded

Q151–Q153 were answered on 2026-12-24 and Q155 on 2026-12-25, each as recommended.

| Question | Answer |
|---|---|
| Q151: how does a card find its contact? (section 2) | By address only, and ask before merging. |
| Q152: what does deleting a card on the server do? (section 4) | Remove the details that came from the card, and keep what is Mailroom's own. |
| Q153: what does Mailroom send to the address book? (section 5) | Only people the user adds. |
| Q154, asked again as Q155: extend our contacts API, or adopt RFC 9610? (section 10) | Extend our own API now. Add the standard later if an app needs it. |
