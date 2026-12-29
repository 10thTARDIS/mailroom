# ADR-079: Searching by contact group

- **Status:** Proposed (2026-12-29).
- **Issue:** #523 (parent #6)
- **Builds on:** ADR-071 (contact groups, section 7), ADR-069 (saved searches in the Inbox), ADR-042 (API keys).

## Context

People want the mail from everyone in a group such as "Family" in one search. ADR-071 left it out because it changes the search language, and three things had to be settled: when the group is looked up, what happens when it is gone, and how large it can be.

The worst harm is a search that looks complete and is not. A person who sees four messages from "Team" takes it that there are four.

## Decision

### 1. The words

`from:group:Family`, and the same after `to:`, `cc:` and `recipient:`. A name with a space is quoted: `from:group:"Book club"` or `from:"group:Book club"`. Case and extra spaces don't count, as everywhere in groups. A double quote in a group's name is ignored, because a search can't be written with one.

`alias:` takes no group. It is about the user's own addresses.

### 2. The group is looked up when the search runs

The server puts the addresses of the members in the place of the group, every time. So:

- A saved search follows the group. Whoever is added to "Family" is in the search from then on, with their old mail too.
- All addresses of a contact count, also those that came with a merge.
- The search index holds nothing about groups, and nothing is indexed again when one changes.

A group with nobody in it, or only people without an address, finds nothing.

### 3. A group that is not there is an error

The search does not run. The answer is `invalidArguments` with the name in `unknownGroup`, and Mailroom says "There is no contact group named “Family”. It may have been renamed or deleted." A saved search in the Inbox says so in its box.

An unknown label finds nothing (`label:Typo`). That is not good enough here:

- `-from:group:Famly` would show all mail, as if nobody in it were family.
- Groups come from address books. They can be renamed on a phone, where nobody thinks of a saved search. Its box would be empty and look as if there were no mail.

**Saved searches are not rewritten when a group is renamed.** Their text is the user's. The message says what to change.

### 4. At most 1,000 addresses

A larger group is refused, with the reason. Leaving some out would give the harm above.

### 5. API keys can't use it

Groups are not for keys (ADR-071), and whose mail a search finds says who is in the group. It is `forbidden` in `Email/query` and `SearchSnippet/get`. An app on a phone, which may read groups, may use it.

### 6. On a device without a connection

The device keeps no groups, so it says that only the server can search with `from:group:`, as it does for `about:`.

## Alternatives considered

- **Write the addresses into the search when it is saved.** Then the group and the search drift apart, which is what a saved search by group is meant to avoid.
- **Keep the group's id in the search.** It would survive a rename, but the text in the box would no longer be the search, and it could not be typed.
- **A new operator, `group:Family`.** It would have to mean from, to or both, and would need a second one for the other.
