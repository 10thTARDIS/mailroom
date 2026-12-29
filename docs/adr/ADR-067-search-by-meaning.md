# ADR-067: Search by meaning: model, inference, vector store, ranking and the `about:` operator

- **Status:** Accepted (2026-12-25). Q156 and Q157 answered by the maintainer, each as recommended.
- **Issue:** #345 (parent #8). Carried out by #347–#351.
- **Amends:** spec §3 (static embeddings run in plain Go, not through ONNX) and §7 (what "optional CPU semantic search" is); feature matrix §5.
- **Builds on:** ADR-006 (embedded engine, our own query AST, the index is a disposable cache), ADR-037 (decrypted PGP text never persists), the relevance harness (`docs/search-relevance.md`, #346).

## Context

Full-text search cannot find a message that shares no word with the query. On the judged corpus the shipped engine finds almost none of them: recall@10 is 0.004 for "about" queries and 1.000 for exact ones.

A small embedding model fills that gap, and brings a new way to go wrong: it always has an answer. It ranks every message, whether or not any of them is relevant. The harms to design against, worst first:

1. **Message content kept somewhere it should not be.** A vector is made from the message and can give part of it away.
2. **Keyword search gets worse.** The message the user knows is there drops down the page.
3. **Unrelated mail presented as an answer.**

### What was measured

All figures are from throwaway code on the synthetic corpus: 522 short English messages (244 characters on average) and 154 judged queries. Timings are single runs on a 2013 server CPU that was also doing other work, so read them as rough.

| Model | File | Dims | Embed, per message | "About" recall@10 [95% interval] | Mixed recall@10 |
|---|---|---|---|---|---|
| potion-base-8M (static, English) | 30 MB | 256 | 0.04 ms | 0.529 [0.458, 0.600] | 0.646 |
| potion-base-32M (static, English) | 125 MB | 512 | 0.05 ms | 0.575 [0.500, 0.646] | 0.679 |
| potion-retrieval-32M (static, English) | 125 MB | 512 | 0.05 ms | 0.529 [0.438, 0.621] | 0.704 |
| potion-multilingual-128M (static) | 507 MB | 256 | 0.24 ms | 0.358 [0.279, 0.442] | 0.500 |
| all-MiniLM-L6-v2 (transformer, ONNX) | 87 MB | 384 | 59 ms | 0.600 [0.512, 0.688] | 0.713 |
| multilingual-e5-small (transformer, ONNX) | 465 MB | 384 | 120 ms | 0.554 [0.463, 0.642] | 0.717 |

- **The English models cannot be told apart here.** Their intervals overlap. The multilingual static model is clearly lower on English. The corpus has no other language, so it says nothing about what that model gains elsewhere.
- **Storing vectors as 8-bit integers costs nothing measurable**: within 0.01 for every model.
- **Every model passes both gates** when its results come after the strict full-text ones. This was measured with the in-memory engine, not Tantivy.
- **A similarity cutoff does not work.** For queries about something in the mailbox, about 3 in 10 of the first ten results are relevant. For 16 made-up queries about things the mailbox does not contain, there were still ten results every time. A cutoff high enough to silence most of those also removes most of the right answers:

| Cutoff (potion-base-8M) | Recall@10 | Share of results that are relevant | Queries about absent things that still get results |
|---|---|---|---|
| none | 0.53 | 0.26 | 100% |
| 0.20 | 0.42 | 0.33 | 56% |
| 0.30 | 0.18 | 0.39 | 19% |
| 0.35 | 0.07 | 0.33 | 0% |

- **Long unrelated text hides a message.** With about 2,500 characters of footer added to half the mail, recall falls from 0.529 to 0.325. Embedding the message in pieces of 1,000 characters and keeping the best piece gives 0.408. It helps; it does not cure it. This used one made-up footer and has no intervals.

## Decision

### 1. Model: potion-base-8M, shipped in the image (Q156)

- `potion-base-8M`, 256 dimensions, English. The model card gives its license as MIT, which AGPL-3.0-only can include; the notice ships with it.
- The larger English models cost twice the storage and scan time for a gain this corpus cannot confirm.
- The upstream file is fetched at a pinned revision when the image is built and **checked against a SHA-256 in the tree**. It is checked again when it is loaded, then reduced to 8-bit (about 8 MB in memory). A missing or altered file turns the feature off with a clear error; search carries on without it.
- The server never downloads a model while running.
- **English only is a real limit for other operators.** A query in another language, or English mail searched in another language, will mostly return noise. The documentation and the setting say so. The alternative is the multilingual model: about 500 MB more in the image, a second kind of tokenizer to write, and weaker English.

### 2. Inference: plain Go

Tokenizer, table lookup, average, normalize. A prototype gave the same tokens as the reference library for all 522 corpus messages. It differed on 1 of 28 deliberately awkward strings, one with private-use and unassigned characters, which #347 must fix. It took 0.05 ms for a corpus message and 14 ms for 100 kB of text, with no CGO.

ADR-006 keeps CGO for the search engine only, and this keeps it that way.

### 3. Store: 8-bit vectors in the user's index directory, scanned in full

- One vector file inside each user's versioned index directory. It is part of the disposable cache: never backed up, always rebuildable.
- **One cursor.** Vectors and full text are written by the same indexer from the same `change_log` stream, and the cursor moves only after both are safely written. Replaying a change gives the same result.
- The index version records the model and its dimensions. Turning the feature on, or changing the model, is an ordinary rebuild-and-swap, and the old index keeps serving meanwhile.
- A query compares against **every** vector, split over up to four workers. No approximate index.

### 4. What is embedded

- The subject and body text the index already extracts, in pieces of about 1,000 characters, **at most the first four**. A message scores as its best piece. Four is chosen for cost and was not measured on its own; #351 reports how much mail is longer than that. *Changed by the amendment of 2026-12-29 below.*
- **Attachment text is not embedded** in the first version. Full-text search still finds it. This is narrower than #345 allows, and avoids any question about quarantined or unscanned files.
- **Decrypted PGP text is never embedded** (ADR-037). The embedder is given the same document the full-text index gets, which does not contain it, and #348 adds a test that would find it if it did.
- **Vectors are message content.** They get the same directory permissions and at-rest encryption requirement as the index, go when the message goes, and never appear in logs, metrics or the API.

### 5. Ranking, and when it runs (Q157)

- Results by meaning appear **only when asked for**: with `about:` or the "by meaning" control. Ordinary search does not change at all.
- When asked for, the order is: messages that match the words strictly, then messages by meaning, then typo-tolerant matches. Never merged by score. On the harness this order kept exact queries intact even with a random ranker in the second place (+0.011 [0.000, 0.034]); reciprocal rank fusion with that same ranker failed (−0.161 [−0.225, −0.105]).
- A message found only by meaning **says so** in the results.
- There is no similarity cutoff, because none works. The page says these are the closest matches, not that they are about the subject.

### 6. The query: an `about:` node

- `about:"money I lent to family"` becomes a node in Mailroom's own query AST. No model name, vector or score appears in the API.
- It combines with filters by AND: `about:holiday from:alice after:2025-01-01`. Inside OR or NOT it is refused with the parser's error, because "not about X" has no edge: every message is about X to some degree.
- **Filters apply before the list is cut, never after.** Messages are taken in order of score and checked against the filters until enough pass. Cutting first would return nothing for a filter that matches little mail.
- At most 100 messages by meaning, reported through `searchCapped`, so the number is never read as a total.
- `about` is listed in `operators` only when the feature is on and the model has loaded. Adding it raises the `urn:mailroom:search` revision.
- Off by default. The operator turns it on after reading the coverage report (#351).

## Budgets

The numbers #347–#351 are held to. The reference mailbox is 100,000 messages with four pieces each, the most section 4 allows.

| Budget | Limit | What the prototype suggests |
|---|---|---|
| A search with `about:`, p95, all stages | under 100 ms (spec §15) | not measured end to end; see below |
| Vector scan, two workers | at most 70 ms | about 59 ms, scaled up from 44 ms for 300,000 pieces |
| Disk, per message | at most 1,200 bytes | 1,120 bytes (4 × (256 + 24 for ids)) |
| Embedding time added to a rebuild, one thread | at most 120 s per 100,000 messages | about 60 s, from the 100 kB timing |
| Memory for the model | at most 50 MB | about 8 MB of vectors plus the word list |

**Measured end to end (2026-12-26).** 100,001 synthetic messages with 400,004 pieces, on a busy server from 2013. **The 100 ms budget is not met there, and ordinary search does not meet it there either.**

| Search | p50 | p95 |
|---|---|---|
| Ordinary, no filter | 73 ms | 122 ms |
| `about:` alone | 95 ms | 155 ms |
| `about:` with `is:unread` | 112 ms | 143 ms |
| `about:` with a sender who wrote much of the mail | 217 ms | 346 ms |
| `about:` leaving that sender out | 139 ms | 240 ms |
| `about:` with a sender of 10 messages | 78 ms | 90 ms |
| `about:` with a date and `is:pinned` | 112 ms | 335 ms |
| `about:` with `is:important` | 232 ms | 655 ms |
| The vector scan alone | 59 ms | 153 ms |

What section 6 costs is why the filters differ. The closest messages are checked in batches: dates and states such as `is:unread` by the database, everything else by the index, at about 0.05 ms for each message. When few of the first batch pass, the index lists its matches instead, at about 0.25 ms for each. The first version checked everything in the index and took up to 4 s with `is:unread`. The search is accepted as it is: it runs only when somebody asks for it, and the scan is the first thing to speed up.

A mailbox several times larger will miss the 100 ms budget with a full scan: 500,000 messages at four pieces each comes to about 160 ms with four workers. The scan time is therefore recorded as a metric. Faster comparison code comes first if it is needed; an approximate index would need its own ADR.

The quality gates are the harness's: for "about" queries the lower bound of recall@10 is above 0.25, and for exact queries the lower bound of the nDCG change is above −0.02. #349 runs them again with Tantivy.

## Rejected

| Alternative | Why |
|---|---|
| A transformer model through ONNX | Over 1,000 times slower to embed: 100,000 messages take more than an hour and a half instead of about a minute. A second CGO dependency. Its lead over the static models is inside the intervals |
| Reciprocal rank fusion, or a weighted sum of scores | Fusion failed the exact-query gate with a random ranker. It was not tried with the real models: the order in section 5 passes without tuning, and weights would be tuned on 154 synthetic queries |
| A similarity cutoff | See the table above |
| Comparing one bit per dimension first, then the best few exactly | Fast (21 ms on one thread for 300,000 pieces), but keeping the best 5% dropped recall from 0.529 to 0.392, or 0.417 after centering |
| An in-memory approximate index (HNSW) | More memory, awkward deletes, and results that vary, to solve a size problem the reference mailbox does not have. Not measured |
| A Postgres vector extension | Puts derived message content in the canonical store and its backups, against spec §7, and makes every operator install an extension |
| A model path the operator sets | Every other model needs its own parity test and quality numbers. It can be added when a second model exists |
| A download on first use | The server would call out to a third party, and an offline install would silently lack the feature |

## Amendment, 2026-12-29: what is compared, and a second step (#608)

People who tried 2.4 found the results unfocused: mail that was only vaguely related came before mail about the subject. The corpus could not show it, because its messages are short. With around each message what everyday mail has (`relevance.Everyday`), recall@10 of search by meaning fell from 0.53 to about 0.2 for "about" queries, and from 0.65 to between 0.18 and 0.28 for mixed ones.

A vector is an average of all the words, so whatever says nothing about the subject pulls it away. Three changes to section 4, and one to section 5:

- **The text is cleaned first.** Links are taken out, as are the invisible characters newsletters pad with. When a message has its text both plain and as HTML, one of them is used. Before, the second copy took up half of the pieces.
- **Pieces are about 500 characters, at most eight, each with the subject in front.** This reaches about as far into a message as before.
- **The hundred closest are then compared word by word.** For each word of the query the closest word in the message counts, rare words for more, and half of that is added to the score. It uses the same model and the text the index has already. It changes the order of what was found and never what is found. The strict matches still come first and the typo-tolerant ones last.

Recall@10 in everyday mail is now about 0.40 and 0.65, and unchanged within the intervals in the short corpus.

| Also measured | Result |
|---|---|
| Subtracting the average vector of the mailbox | Worse in both corpora |
| Leaving out quoted text | Better order in everyday mail, but recall in the short corpus fell from 0.53 to 0.42: a reply is often about what it quotes |
| Quoted text in pieces of its own | A few hundredths more recall, but less often the best message first. Not worth a second rule for what a quote is |
| Pieces of 250 or 150 characters | No better, for two to three times the vectors |
| Exact words only in the second step | Helps mixed queries, not "about" ones |

**Cost.** At most eight vectors for each message instead of four, so up to 2,240 bytes on disk and a longer scan where mail is long. The budget of 1,200 bytes for each message no longer holds; the limit is now 2,300. Taking out links and second copies means that most messages have fewer pieces than their length suggests.

The second step took 0.04 seconds for a hundred long messages on a current server, and 0.2 seconds on the one from 2013 while it was very busy. It is left as it is, for the reason given under Budgets: it runs only when somebody asks for it. The number of query words compared is limited to 32.

An index made before this change is made again once, in the background, as after any change of model.

## Amendment: more like this (2.6, #629)

`like:<message id>` is `about:` with a message in place of the words, so that old mail can be sorted in bulk.

- **It compares with the middle of the message's own vectors**, which are stored already. Nothing is embedded for it. Taking each of its pieces apart would find everything that has the same footer.
- **There is no second step by words.** A whole message has too many words to compare one by one, and most of them say nothing about it.
- **It is a search, not a new list.** Filters, selection, moving, labels, undo, the keyboard and screen readers work as they do for any search, and the filings are the person's own.
- **Nothing is moved by it.** There is no cutoff that tells alike from closest (section 5), so a person has to look. The list says so, and how many messages were compared.

## A conflict in the spec

Spec §7 says decrypted mail is indexed, so the index holds the plaintext of encrypted mail. ADR-037 decided the opposite and is what the code does. The spec text, and two code comments that repeat it, are to be corrected under #483. This ADR follows ADR-037.

## Consequences

- "About X" queries go from finding almost nothing to finding roughly half of what a person would pick, on synthetic English mail. Real mailboxes are longer and messier, so expect less.
- About 7 in 10 results by meaning will not be relevant. That is why they are asked for, labeled, and placed after the strict matches.
- The image grows by about 30 MB, and an index by up to 1.2 kB for each message where the feature is on.
- Changing the model later means a rebuild for each user, and nothing else.

## Decisions recorded

Answered on 2026-12-25, each as recommended.

| Question | Answer |
|---|---|
| Q156: English only first, or many languages? (section 1) | English only first. Other languages later, if someone needs them. |
| Q157: only when asked, or in every search? (section 5) | Only when asked. |
