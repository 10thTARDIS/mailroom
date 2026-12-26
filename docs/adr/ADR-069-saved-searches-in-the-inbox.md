# ADR-069: Saved searches in the Inbox: where they show, duplicates, limit and refresh

- **Status:** Accepted (2026-12-25). Q159 answered by the maintainer as recommended.
- **Issue:** #360 (parent #41). Carried out by #361–#363.
- **Builds on:** ADR-049 (each message's area is stored), the saved searches capability (`docs/api/savedsearches.md`), `docs/client-design-exploration.md`.

## Context

#41 asks for more than one list on the first screen, such as "From the team" or "Waiting on a reply", each visible without switching views.

Since it was written, the Inbox got one tab for each area, and a saved search can be pinned to the sidebar. So the feature has to offer something those two do not: **seeing several lists at once**. A saved search as one more tab would not. It would be the sidebar pin again, in a second place.

### What a section costs

Measured on the shared test host with synthetic mailboxes. Each search ran 30 times, taking turns with the others so that other work on the host affected all of them alike. Two passes at 100,000 messages agreed within 5% on the medians. "Newest 5 conversations and the total" is what a section needs.

| Saved search | 20,000 messages, median | 100,000 messages, median | 100,000 messages, 95th percentile |
|---|---|---|---|
| Words, sender or subject, 500 matches: the database part | 18 ms | 46 ms | 74 ms |
| Starred | 4 ms | 13 ms | 29 ms |
| Last 30 days | 31 ms | 32 ms | 59 ms |
| Unread, all mail | 41 ms | 210 ms | 535 ms |
| Unread, Inbox only | 61 ms | 320 ms | 924 ms |
| *For comparison: the Inbox's own counts today* | *67 ms* | *408 ms* | *948 ms* |

The 95th percentiles are the higher of the two passes, and other work on the host is part of them.

The search engine adds about 36 ms for 500 matches, measured separately on 100,000 messages. The two parts were not measured together.

So a search for words or a sender costs about 80 ms, and a broad one such as "unread" costs nearly as much as the Inbox's own counts.

## Decision

### 1. Where they show (Q159)

- As short blocks **above the list on the Inbox's All tab**: a heading with the name and count, and the three newest conversations. The heading opens the full results.
- Above, not below as #360 suggested. The Inbox list grows as you scroll, so something under it is rarely seen.
- Area tabs do not show them.
- On a phone each block is its heading and count, with a visible control that opens the three messages in place. Otherwise two blocks would push the Inbox off the screen.
- On wide screens blocks sit side by side, using the full width.

### 2. Duplicates: a message shows in both places

A message in a block also stays in its area. The area counts keep their meaning, and creating a search never makes mail leave the Inbox list. The block says it is a search, so nobody takes it for a place mail is moved to.

### 3. At most five

- Enforced by the server, with a clear refusal.
- Five word or sender searches come to about 0.4 seconds of work on 100,000 messages. Five of the costliest come to about 1.6 seconds, on every change to the mailbox, which is why section 4 exists. A larger number would also push the Inbox itself off a laptop screen.

### 4. Refresh: with the Inbox, after it, one at a time

- No notification of its own. When the client learns through `/changes` that mail changed, it refreshes the Inbox first and then the blocks.
- **One at a time**, so blocks never compete with the Inbox or with each other for the database.
- Only blocks that are on screen and open.
- A block waits at least **ten times as long as its last run took**, and never less than 5 seconds, before it runs again. A cheap one stays current, and a costly one uses at most about a tenth of one database connection for each open client.
- **The search index is a few seconds behind the change that starts a refresh**, so a block can run too early and find nothing. The server says so (`searchBehind` on `Email/query`), and the block then runs again after its wait. Each time it is still behind, the wait doubles, up to five minutes, so an index that is being rebuilt or has stopped is not asked over and over.
- The user's own action on a message updates the block at once from what the client already has.

### 5. The same search as typing it

A block calls `Email/query` with the saved text, like the search box. There is no second filter. When the engine's limit was reached the count says "at least", as search does. A search that cannot be read shows its error in the block, never an empty list.

## Rejected

| Alternative | Why |
|---|---|
| A tab for each saved search | Shows one list at a time, as the sidebar pin does already |
| Take matching mail out of the Inbox list | Area counts would change meaning with every search, and a careless search would hide mail |
| Under the Inbox list | Rarely reached |
| No limit, with a warning | The person who sets it up is not the only one who pays: everyone on the server shares the database |
| A push for each block | Needs the server to run every saved search on every arriving message |

## Consequences

- #361 stores a place, an order and an open state for each saved search (`showInInbox`, `inboxPosition`, `isInboxCollapsed`). The order is a fraction, so moving a block writes one row. An update that leaves the three out does not change them, because an app from before 2.5 sends a saved search whole. #362 has little left to build beyond its parity test. #363 is most of the work.
- A block asks for the newest 20 messages and shows the first three conversations among them. Asking the server for conversations would be a second kind of search, and the count is messages, as on the results page.
- With one account chosen the Inbox shows no blocks: a saved search looks in all accounts, as it does when it is opened from the sidebar.
- On a phone the arrow opens a block for that visit only. Folding it for every device is done on a larger screen, and then the phone does not run it either until it is opened.
- `SavedSearch` is now one of the types the event stream announces, so an arrangement made on one device appears on the others. A client names it only to a server that has `maxInInbox`, because an older one refuses the whole stream for a type it does not know.
- "Unread" as a block costs the most on very large mailboxes. It is allowed, and refreshes less often.
- If the maintainer decides the sidebar pin is enough, #41 and its children close without code.

## Decisions recorded

Answered on 2026-12-25, each as recommended.

| Question | Answer |
|---|---|
| Q159: are saved searches in the Inbox still wanted, and where? (section 1) | Yes: blocks above the list on the All tab. |
