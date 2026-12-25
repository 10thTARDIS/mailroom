# ADR-069: Saved searches in the Inbox: where they show, duplicates, limit and refresh

- **Status:** Proposed (2026-12-25). Where they show, or whether to build this at all, is with the maintainer (Q159, section 1). Nothing is built until it is answered.
- **Issue:** #360 (parent #41). Carried out by #361–#363.
- **Builds on:** ADR-049 (each message's area is stored), the saved searches capability (`docs/api/savedsearches.md`), `docs/client-design-exploration.md`.

## Context

#41 asks for more than one list on the first screen, such as "From the team" or "Waiting on a reply", each visible without switching views.

Since it was written, the Inbox got one tab for each area, and a saved search can be pinned to the sidebar. So the feature has to offer something those two do not: **seeing several lists at once**. A saved search as one more tab would not. It would be the sidebar pin again, in a second place.

### What a section costs

Measured on the shared test host with synthetic mailboxes, 20 runs each, while other work was running. Two passes of the 100,000-message case differed by up to three times, so these are sizes, not precise figures. The table has the second pass, with the stored area index ready as on a real server; every saved search was slower in it. "Newest 5 conversations and the total" is what a section needs.

| Saved search | 20,000 messages, median | 100,000 messages, median | 100,000 messages, 95th percentile |
|---|---|---|---|
| Words, sender or subject, 500 matches: the database part | 17 ms | 24 ms | 32 ms |
| Starred | 3 ms | 38 ms | 60 ms |
| Last 30 days | 30 ms | 110 ms | 136 ms |
| Unread, all mail | 39 ms | 518 ms | 909 ms |
| Unread, Inbox only | 64 ms | 1,047 ms | 1,241 ms |
| *For comparison: the Inbox's own counts today* | *69 ms* | *1,257 ms* | *1,609 ms* |

The search engine adds about 36 ms for 500 matches, measured separately on 100,000 messages. The two parts were not measured together.

So a search for words or a sender costs about 60 ms, and a broad one such as "unread" costs about as much as the Inbox's own counts.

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
- Five word or sender searches come to about 0.3 seconds of work on 100,000 messages. Five of the costliest come to about 5 seconds, which is why section 4 exists. A larger number would also push the Inbox itself off a laptop screen.

### 4. Refresh: with the Inbox, after it, one at a time

- No notification of its own. When the client learns through `/changes` that mail changed, it refreshes the Inbox first and then the blocks.
- **One at a time**, so blocks never compete with the Inbox or with each other for the database.
- Only blocks that are on screen and open.
- A block waits at least **ten times as long as its last run took**, and never less than 5 seconds, before it runs again. A cheap one stays current, and a costly one uses at most about a tenth of one database connection for each open client.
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

- #361 stores a place, an order and an open state for each saved search. #362 has little left to build beyond its parity test. #363 is most of the work.
- "Unread" as a block is slow on very large mailboxes. It is allowed, and refreshes less often.
- If the maintainer decides the sidebar pin is enough, #41 and its children close without code.
