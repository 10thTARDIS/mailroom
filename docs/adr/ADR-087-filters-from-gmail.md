# ADR-087: Filters from Gmail

- **Status:** Accepted (2026-12-31)
- **Issue:** #641
- **Builds on:** ADR-086 (the preview is the import without the writing), spec §8 (the rules engine)

## Context

Someone who leaves Gmail has filters that took years to collect. Gmail exports them as one XML file. Mailroom's rules can do much of the same, and not all of it.

Filters of Thunderbird and Outlook, signatures and archives of mail are not part of this. So few people would use each that they can wait until someone asks.

## Decision

### 1. All of a filter's conditions, or no rule

A rule can't test everything that a filter can: there is no "not", no size, no attachment, and nothing about the text of a message. A filter that uses one of these is listed with the reason and doesn't become a rule. A rule that lacks a condition acts on more mail than the filter did, and what it hides from the Inbox is mail that the user never sees.

The same holds for what is unclear: a property we don't know could be a condition, `a AND b OR c` is not defined anywhere, and "me" is another address in each account.

An action is different. A rule that lacks one does less. So the rest is taken over, and the preview names what is left out: mark as read, delete, forward, never send to Spam, never mark as important, a Gmail category, a template.

### 2. Words are whole words

Gmail finds whole words, so "art" is not in "smart". A rule's `contains` would find it there. Conditions on words therefore become patterns such as `(?i)\bart\b`. They are less pleasant to read in the editor, but do what the filter did.

A whole address is compared as a whole, and `@example.com` with the domain. Gmail also finds a word in a sender's *name*. A rule's `from` holds only the address, so a word that isn't part of one is looked for in the From header, where both are.

Gmail's search syntax is read where rules have the same thing: OR, AND, brackets, braces, quotes, and `from:`, `to:`, `cc:`, `subject:`, `list:` and `deliveredto:`. OR ties closer than words side by side.

### 3. The same file twice

A filter is there already if a rule has the same conditions and the same actions, whatever its name is and whether it is on. If not, its name is looked at. A rule's name comes from the filter, so a rule of that name that does something else is one the user has changed, and it stays. Only a rule that was both renamed and changed is added again.

Gmail writes one filter for each label. Filters with the same conditions become one rule.

### 4. One transaction

All rules of a file are made, with the labels they need, or none. There is one plan, and the preview shows what the import stores. Labels are found by their full name, such as `Work/Bills`. That is also how a connected Gmail account's labels are named in Mailroom, so both use one label.

The upload is deleted after an import. It says who writes to the user.

### 5. What a file can cost

At most 5 MB, 2,000 filters and 20,000 conditions, with 500 in one filter. Nothing that the file names is opened.

## Consequences

- `urn:mailroom:rules` gets revision 2 with `RuleFile/preview` and `RuleFile/import`. API keys can't use them, as they can't write rules. The phone app can't either, because this is a job for the day someone moves in.
- There is no new table.
- If rules learn "not" or to look for attachments, more filters fit, and the same file can be added again for them.
- We found no file exported by today's Gmail to test with. What is known about the format comes from programs that write such files. A property that isn't known makes a filter unfit, and so shows up in the preview.
- A connected Gmail account runs its own filters as well. Both do the same to a message, so nothing happens twice.
