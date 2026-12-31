# ADR-086: Contacts from a file

- **Status:** Accepted (2026-12-31) for contacts. Which other things Mailroom imports is a decision of its own (#641).
- **Issue:** #641
- **Builds on:** ADR-066 (matching and deletion for address books), ADR-041 (saved contacts, merge by tombstone), ADR-071 (groups), ADR-072 (photos).

## Context

Someone who comes from another mail app brings their mail with IMAP. Their contacts come along only if they sit in an address book Mailroom can sync with. Everyone else has a file: every program of note exports vCards, CSV, or both.

A file is not a small address book. An address book is kept in step, so its cards are stored and stay linked. A file is read once, may be years old, and is quite likely to be read again.

## Decision

### 1. A file leaves no card behind

What an entry says goes into the contact as if the person had typed it. No card, no link, no source is stored. So nothing can be "undone by file", which is why the preview comes first and an import only ever adds.

### 2. The rules of ADR-066, and two more

An entry matches a contact by email address, never by name. An entry whose addresses belong to several contacts is left out until the user says that they are one person. Names and values that are there stay.

Two rules are new:

- **An entry that would add nothing is passed over.** This is what makes a second import harmless. For an entry without an address, that means a saved contact with exactly its name and all of its details. A name alone is not enough to give a contact something new, but it is enough to not make another one: there is nothing that would be lost.
- **An address belongs to whoever has it first in the file.** A couple with one address are two people. The second one, if the name is another, becomes a contact without that address. An address book asks here (ADR-066 section 2). A file has nowhere to keep a question, and the user can merge the two.

An entry with only the user's own addresses is their own card, which every export has. It is left out.

What this costs: a contact without an address that the user has changed since, for example by deleting a phone number, is made again by a second import. Remembering every entry of every file to avoid that is not worth it.

### 3. Nothing goes to an address book

ADR-066 section 5 says so for contacts. For a file it means: new details of a contact with a card stay in Mailroom, a group that an address book keeps gets nobody from the file, and a contact with a card gets no photo, because each of these would be sent. The preview names the groups.

### 4. The preview is the import without the writing

One function decides what happens to each entry, and both use it. The preview runs it over the whole file and the import over 50 entries at a time, each batch in one transaction with its change rows. It keeps between batches which names had which address, so that the size of a batch makes no difference.

### 5. Reading files

- The content decides the format. A name or a type says what the sender believed.
- **vCard** goes through `internal/vcard`, as cards from an address book do. One broken card costs no other.
- **CSV** has no standard, so columns are known by name: those of Thunderbird (from its source), Outlook (from Microsoft's sample file) and Google (a template of the older format, and the names on its help page for the newer one). Names are compared by letters and digits only. No file exported by the current Google Contacts was at hand to test with.
- **A column that isn't known is named in the preview** if anything is in it. A program that renames a column then costs the user a line of text and not a silent loss. Outlook and Thunderbird translate their column names, so a table in another language is refused with the advice to export vCards.
- **A birthday such as 3/4/1990** is read the way another date in the same file proves. If none does, it is left out and counted.
- The limits are 50 MB and 10,000 entries. A photo's address is never opened.

### 6. The upload is deleted

It holds the details of people who never chose to be there. It goes after an import that left nothing open. One that is only previewed goes when unused uploads do.

## Consequences

- `urn:mailroom:contacts` gets revision 4 with `ContactFile/preview` and `ContactFile/import`. Both are for a person: not for API keys, and not for the phone app.
- There is no new table.
- Answers are kept in memory. A restart in the middle of an import leaves what was added, and the user starts it again.
