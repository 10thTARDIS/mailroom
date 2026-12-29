# Measuring search

`internal/search/relevance` measures how well search ranks messages. It exists so that search by meaning has to show two things before it ships: that it finds messages which share no word with the query, and that the searches that already work do not get worse.

Run the report on the engine Mailroom ships:

```sh
CGO_ENABLED=1 go run -tags tantivy ./cmd/search-relevance
```

This needs the Tantivy static library, which `scripts/tantivy-test.sh` shows how to install. Without it the command stops instead of measuring something else. `-memory` measures the in-memory engine that the tests use.

It is not part of `mailroom-admin`. That command is built without CGO, so it would measure the in-memory engine and print numbers that say nothing about the search in a real installation.

## The corpus

522 invented messages and 154 judged queries, built from a fixed seed. The same source always gives the same bytes, and a test pins their hash. There is no real mail in it.

- **24 subjects**, written by hand: a car repair, a mortgage, a choir. Each has three letters, a reply that quotes the first, and a mention in a family letter that covers several subjects.
- **420 other messages**: newsletters, monthly statements that differ by a month and an amount, receipts, notifications and mailing list digests. Their shapes come from the published formats named in `distractors.go`. Some use the words of the queries in another sense.

Every message goes through the real parser, indexer and search service.

| Class | Asks | Checked by a test |
|---|---|---|
| **about** (48) | by meaning: "plumber water leak" | no word of the query, in any form, is in a message that answers it |
| **exact** (58) | by a word, a sender or a subject | the query matches the listed messages and no others |
| **mixed** (48) | with one word that is in the answers and others that are not | some of its words are in the answers, and not all |

An answer is graded 2 if it is about the subject and 1 if it only mentions it.

## The numbers

- **Recall@10** is the share of the answers that are in the first ten results (of ten, for a query with more answers than that).
- **nDCG@10** also counts the order. The gain is 2^grade − 1.
- The intervals are 95% bootstrap intervals that resample subjects, not queries, because two queries about one subject succeed or fail together.

## The baseline

Full-text search on the shipped engine, 29 December 2026, corpus `562a4d9f2798`:

| Class | Recall@10 | nDCG@10 | Queries with no result |
|---|---|---|---|
| about | 0.000 [0.000, 0.000] | 0.000 [0.000, 0.000] | 48 of 48 |
| exact | 1.000 [1.000, 1.000] | 1.000 [1.000, 1.000] | 0 of 58 |
| mixed | 0.000 [0.000, 0.000] | 0.000 [0.000, 0.000] | 48 of 48 |

- **About is zero**, as it must be. If it were not, the queries would be leaking keywords.
- **Mixed is zero too.** Every word of a query has to match, so one wrong word empties the result.
- **Typo tolerance costs nothing here.** Before #626 exact nDCG was 0.989, because a match on part of a word could rank above a real one. A word is now taken for a typo only when no message has it.

`TestFullTextOnTantivy` fails when these numbers move.

## Everyday mail

The messages above are short and to the point, and most real ones are not. `Everyday` puts around each message what real mail has: earlier messages quoted below, other business before the point, notices, long link addresses, and the text a second time as HTML. The questions and answers stay the same. What is added comes only from messages that answer no question.

Search by meaning alone, two such mailboxes:

| Recall@10 | about | mixed |
|---|---|---|
| Mailroom 2.4 | 0.221 [0.146, 0.304] and 0.175 [0.113, 0.246] | 0.279 [0.212, 0.350] and 0.179 [0.113, 0.250] |
| Now | 0.404 [0.317, 0.500] and 0.392 [0.296, 0.488] | 0.646 [0.554, 0.738] and 0.663 [0.583, 0.742] |

`TestMeaningInEverydayMail` fails when the low end falls below 0.25 (about) or 0.45 (mixed). What is around the messages is invented too, and how much of it real mail has differs from one mailbox to the next. The numbers compare two versions of Mailroom. They don't predict what a person will see.

## The gates

Both read the low end of the interval, not the mean.

| Gate | Passes when | Shown to work by |
|---|---|---|
| Finds by meaning | about recall@10 is above 0.25 (chance is about 0.02) | random vectors fail it; a ranker that knows the answers passes |
| No regression | exact nDCG@10 falls by less than 0.02, compared query by query | a bad semantic ranker fails it alone and passes behind the fusion step |

## Joining word matches and meaning

Two ways of joining the lists were measured, on 24 December and so before #626, with a semantic ranker that returns random messages, the worst a model could do:

| Fusion | Change in exact nDCG@10 | No regression |
|---|---|---|
| Strict word matches, then semantic results, then typo-tolerant matches | +0.011 [0.000, 0.034] | pass |
| Reciprocal rank fusion (k = 60) | −0.161 [−0.225, −0.105] | **fail** |

With a perfect semantic ranker both reach a recall of 1.000 on the about queries. The first is therefore the one to build on: a model can add results but can't push down a message that has every word of the query.

## Limits

- 24 subjects are few, so the intervals are wide. A difference smaller than they are is not a finding.
- The corpus is in English and one person wrote it. It can reject a model; it can't show that one is good on a real mailbox.
- It is small, so it says nothing about speed or index size.

## Adding a subject

Write the messages first, in the words their senders would use. Then write the queries in the words of someone who has forgotten those. The tests name any shared word. The pinned hash and the baseline change with the corpus, so measure again and update this page and `tantivy_test.go`.
