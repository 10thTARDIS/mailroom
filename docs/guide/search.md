<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Search

How to find mail across all your accounts, using plain words or operators.

**On this page:** [Search basics](#search-basics) · [Operators](#operators) · [Search by meaning](#search-by-meaning) · [OR and brackets](#or-and-brackets) · [Search options](#search-options) · [Saved searches](#saved-searches)

## Search basics

Press `/`, or click the search box, and type. Results update after a short pause.

- Every word you type has to be in the message, in any order. One can be in the subject and another in the text.
- The last word can be the start of a word, so `invo` finds "invoice".

- Put words in quotes to find them together, in that order: `"quarterly revenue"`. Other endings of a word count too, so this also finds "quarterly revenues".
- End a word with `*` to match any ending: `overd*`.
- A small typo is forgiven when none of your messages has the word as you typed it. Mailroom then looks for something close in subjects and people's names. It needs at least four letters to go by.
- Trash and Junk are left out unless you add `in:anywhere`.

Use **Sort search results** to choose **Newest first** or **Best match**.

## Operators

Type an operator, a colon and a value, with no space after the colon.

| Operator | Finds | Example |
|---|---|---|
| `from:` | Mail from an address, or from anyone at a domain | `from:alice@example.com`, `from:shop.example` |
| `from:group:` | Mail from anyone in a [contact group](contacts-and-calendar.md#contact-groups), by the group's name | `from:group:Family`, `from:group:"Book club"` |
| `to:` | Mail sent to an address (To or Cc), or with `group:` to anyone in a contact group | `to:bob@example.com`, `to:group:Family` |
| `cc:` | The same as `to:` | `cc:bob@example.com` |
| `alias:` | Mail delivered to one of your addresses | `alias:me@example.com` |
| `subject:` | Words in the subject only | `subject:invoice` |
| `body:` | Words in the message text, and in its Office and OpenDocument attachments | `body:refund` |
| `label:` | Mail with a label, by name | `label:Work`, `label:"Client Work"` |
| `area:` | Mail in an area, by name | `area:Updates` |
| `list:` | Mail from a mailing list | `list:lists.example.org` |
| `account:` | Mail in one account, by name | `account:Personal` |
| `is:` | A state: `unread`, `read`, `starred` (`intray` also works), `answered`, `draft`, `junk`, `trashed`, `snoozed`, `muted`, `pinned`, `important`, `vip` | `is:unread` |
| `has:` | Has `attachment`, `pdf`, `image`, `document`, `spreadsheet`, `presentation` or `unsubscribe` | `has:pdf` |
| `in:` | Where: `trash`, `junk`, or `anywhere` to include both | `in:anywhere` |
| `filename:` | An attachment's name or extension | `filename:report.pdf` |
| `attachment:` | Words inside Word, Excel, PowerPoint and OpenDocument attachments | `attachment:budget` |
| `larger:` / `smaller:` | Size, with `K`, `M` or `G` | `larger:5M` |
| `after:` / `before:` | Received on or after, or before, a day | `after:2026-01-01` |
| `on:` | Received on one day | `on:2026-07-12` |
| `date:` | Received in a month or year | `date:2026-07` |
| `newer_than:` / `older_than:` | Relative age, in `d`ays, `w`eeks, `m`onths or `y`ears | `newer_than:7d` |

Put `-` in front of any operator to exclude it: `-is:read`, `-label:Noise`.

A search by group uses the group as it is now. When you add someone to "Family", a saved search for `from:group:Family` finds their mail too, old and new. If you rename or delete the group, the search tells you that the group is gone, and you can change the name in it. A group can have up to 1,000 addresses in a search.

An unknown value, such as `is:bananas`, finds nothing rather than being ignored. A colon that is not an operator (a web address, say) is searched as ordinary text.

## Searching inside attachments

Words inside Word (`.docx`), Excel (`.xlsx`), PowerPoint (`.pptx`) and OpenDocument (`.odt`, `.ods`, `.odp`) attachments are searchable. A plain search such as `budget` and `body:budget` find a message whose attachment contains the word, and `attachment:budget` finds only those. A match in an attachment counts for less than a match in the subject or the message itself, so it tends to come lower in the results.

- It is **on by default**, for all your mail, including mail from before the feature existed. Older mail is read slowly in the background, newest first, so syncing and sending are never held up. Settings → **Privacy and security** → **Search** shows how far it has got ("1,240 of 3,500 attachments searched so far").
- The words are kept encrypted, like the rest of your mail. Switching **Search inside attachments** off in the same place stops it, and removes the attachment words from your search at once. Switching it on again starts over from your newest mail.
- Never searched: held or risky files, files with macros, and encrypted mail. A password-protected file, an older binary `.doc`, `.xls` or `.ppt`, a file that is damaged, and one with an enormous amount of text are skipped too, and counted on the Settings line as "could not be searched".
- A file you release from the held list is read shortly afterwards and becomes searchable. If a file is held again (a later scan flags it, or you take the release back), its words stop being searchable at once.
- Sheets that are hidden in a spreadsheet are searched too. Only text is read: formulas, comments, headers and footers, speaker notes and pictures are not.

## Search by meaning

When you remember what a message was about but not its words, search by meaning. It is there only if the person who runs your server has turned it on.

1. Search for what you remember, such as `money I lent to family`.
2. Choose **By meaning** above the results.

The search box then shows `about:"money I lent to family"`. You can type that yourself too, and add other operators: `about:"summer plans" from:alice after:2025-01-01`.

- Messages with all your words come first, then the closest in meaning, marked **By meaning**.
- There is always a closest message. If you have no mail about something, you still get results, and they are about something else.
- It understands English.
- It finds up to 100 messages by meaning, and it doesn't look inside attachments.
- It can't be combined with `OR` or brackets, or left out with `-`.

Choose **Newest first** or **Best match** to go back to searching for the words.

### More like this

Find the messages closest in meaning to one you have, for example to sort old mail in one go. It is there when search by meaning is on.

1. Open a message and choose **More** (**⋯**) → **More like this**.
2. Look through the list. The message itself is first, and the closest others follow, up to 100. There is always a closest one, so the ones further down may be about something else.
3. Select the ones you want and move or label them together. **Undo** takes it all back.

Nothing moves until you do that, and what you move counts as your own choice, so [learned sorting](sorting.md#learned-sorting) learns from it. You can narrow the list like any search: add `from:` or `before:` after the `like:` in the search box.

## Ask a question

If you turned on AI help, you can search for a question in plain words and have it turned into a search. See [AI help](ai-help.md#while-searching).

## OR and brackets

Words are combined with "and" by default. Write `OR` in capitals for either.

| Search | Means |
|---|---|
| `from:alice OR from:bob` | Mail from either |
| `invoice (from:alice OR from:bob)` | Invoices from either |
| `invoice -(from:alice from:bob)` | Invoices, except those matching both |

`a b OR c` means "`a` and `b`, or `c`". Use brackets to be sure.

## Search options

Open **Search options** beside the box for a form: **From**, **To**, **Subject**, **Has the words**, **Doesn't have**, **Date within**, **Larger than**, **Smaller than**, **Area**, **Has attachment** and **Include Trash and Junk**. It writes the operators for you.

## Saved searches

1. Run a search.
2. Choose **Save this search** (the star button beside the search box), type a name under **Save as**, and check **Show in the sidebar**.

A saved search appears under **Smart folders** and behaves like a folder that fills itself. Change the name or query, or delete one, in Settings → **Sorting** → **Saved searches** (**Edit**, **Delete**).

### Saved searches above the Inbox list

Check **Show above the Inbox list** when you save a search, or later in Settings → **Sorting** → **Saved searches** → **Edit**. The **All** tab of the Inbox then starts with a box for that search: its name, how many messages it finds and the three newest conversations. You can have five.

- **Choose the name** to see all results.
- **The arrow** before the name folds the box. A folded search doesn't run.
- **↑ and ↓** move it, and so does dragging its heading. **✕** takes it out of the Inbox. The search itself stays saved.
- **On a phone** each box shows only its name and count. The arrow opens its messages in place.

Order and folding are the same on all your devices. The boxes show results from all your accounts, so they are not there while you look at one account.

A message in a box is also in its area, as usual. The boxes are updated after the Inbox itself, and a search that takes the server long is updated less often.

## Related

- [Sorting your mail](sorting.md)
- [Keyboard shortcuts](keyboard-shortcuts.md)
- [Settings map](settings.md)
