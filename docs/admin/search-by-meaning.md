<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Search by meaning

Ordinary search finds the words you type. Search by meaning finds messages that are about
something, also when they use other words: "money I lent to family" finds the message that
says "I'll pay you back for the car in June, love, your sister".

It is **off until you turn it on**, because it has a cost and limits you should know first.

**On this page:** [What it does](#what-it-does) · [See what it would cost](#see-what-it-would-cost) · [Turn it on](#turn-it-on) · [Turn it off](#turn-it-off) · [Watch it](#watch-it)

## What it does

A small model turns the text of each message into numbers, and messages about the same thing
get similar numbers. The model is in the Mailroom image. It runs on your server, on an
ordinary processor, and nothing is sent anywhere.

- **People ask for it.** They choose **By meaning** above their search results, or type
  `about:"money I lent to family"`. Ordinary search stays exactly as it was.
- **There is always a closest message.** Search by meaning can't say "you have no mail about
  that". In tests with invented mail, about 7 in 10 of its results were about something else.
  The page says so, and marks what was found this way.
- **It understands English.** In another language it finds mostly unrelated mail. If your
  users write in other languages, leave it off.
- **It uses the subject and the first 3,500 characters or so of a message**, not counting links.
  When a message comes both as text and as a web page, it uses one of them. It doesn't use
  attachments. Of mail that arrived encrypted it uses only the subject.

## See what it would cost

Run this first. It reads every message and changes nothing, and a large mailbox takes
some minutes:

```
docker compose -f deploy/compose.yml exec mailroom /mailroom-admin meaning-report
```

It reports for each user how much disk space it takes, how many messages have little or
nothing to go on and why, and what the index has now. Add `--user-id` for one user.

As a rule of thumb, for 100,000 messages:

- up to 230 MB in the `search` volume, and for a while the size of the search index again;
- about 40 MB of memory for the server;
- a search takes about a tenth to a third of a second, and up to about two thirds with a few
  filters such as `is:important`, on an old and busy server.

**The `search` volume must be on an encrypted disk**, as it already must for ordinary search.
The numbers are made from the text of your mail and can give part of it away. See
[security](security.md#encrypt-the-volumes). They are never in a backup, a log or the API.

## Turn it on

1. Set `MAILROOM_SEARCH_BY_MEANING=1` in `deploy/.env`.
2. Restart the server: `docker compose -f deploy/compose.yml up -d mailroom`.

Mailroom then makes each user's search index again in the background, which takes about as long
as it does after an upgrade that changes the index. Ordinary search works meanwhile, with the old
index. Until it is finished, the account health panel says how far it is, and searches by meaning are
refused with that reason. If the server restarts before it is finished, it starts that user's
index over.

New mail is included within seconds after that.

## Turn it off

Remove the setting and restart. The numbers are deleted from the disk as each user's index is
opened, and `about:` is refused. Nothing else changes.

## Watch it

- The log says `search by meaning is on` when the server starts. If the model is missing or
  damaged, it says `search by meaning is OFF although MAILROOM_SEARCH_BY_MEANING is on` at
  level ERROR, and everything else works.
- `mailroom_search_index_rebuilding` is above zero while indexes are being made.
- `mailroom_search_duration_seconds{kind="meaning"}` is how long the comparison takes. It grows
  with the number of messages, because each search looks at all of them. `kind="meaning-words"` is
  the second step, which puts the closest hundred in order and takes about as long in any mailbox.
