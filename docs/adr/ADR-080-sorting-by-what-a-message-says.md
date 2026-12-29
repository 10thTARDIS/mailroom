# ADR-080: Sorting by what a message says

- **Status:** Accepted for a trial, in the narrower form of section 4. Sections 1 to 3 were written before the numbers from a real mailbox were in.
- **Issues:** #378 (section 1 and 2), #379 (the verdict), parents #22 and #32.
- **Builds on:** ADR-023 (why content could not decide before), ADR-032 (learned placement and its gate), ADR-037 (decrypted mail is never stored), ADR-067 (vectors in the search index), ADR-068 (optional AI help).

## Context

Learned placement files mail by who sent it. It says nothing about the first message of a new sender, and that is the only place where reading the message could help (#376, #377). The question is whether that help is worth a model made from people's mail.

## 1. What such a model is: mail in another form

A model made from one mailbox can give back what is in it. Word counts name the people and companies in somebody's mail, and a vector says what a message is about. So whatever is kept for this counts as message content, and these rules hold for every option below:

- One for each user, never shared, and never made from more than one user's mail. No starting model comes from anybody's mailbox.
- It goes when the user goes. What it knows from a message goes when that message goes, and when the user takes a filing back.
- It never appears in logs, metrics, the API or an export. A report prints counts and area names.
- Decrypted PGP mail, quarantined files and files not yet scanned are never read for it. Its text comes from the same document as the search index, which has none of them.
- Only the user's own filings teach it, as in ADR-032. What Mailroom, a rule or an API key filed does not.

## 2. How it could run

| Option | Cost | Privacy | Needs |
|---|---|---|---|
| **A. Compare with filed mail.** A new message goes where the five senders with the most similar mail were filed | At most five messages for each sender. It learns at once, there is no training run | What it keeps is a copy of data the search index has already, under the same rules. Taking a message out is deleting a row | Plain Go. With meaning: the model that search by meaning ships |
| **B. A trained model in Go** (such as logistic regression on words) | A training run after every change, and versions to keep | A message can't be taken out of the numbers. It has to be trained again from what is left. Stored sealed, as the priority model is | Plain Go |
| **C. A trainer beside Mailroom** (the optional Python sidecar of the spec) | One more program to run and update | Mail text leaves the process. Also the problem of B | Python, a model format, and somebody who runs it |
| **D. Ask the language model** (ADR-068) | Seconds for each message, for all mail that arrives | Every new sender's mail goes to the provider without anybody asking for it. ADR-068 rules that out, and also lets nothing the model says move mail | A provider |

**Recommended, if anything is built: A.**

- It is the only one where "delete this message" is also true of the model.
- It can say why, with something a person can check: "Like *Your order has shipped* from Example Shop, which you filed under Purchases." #381 asks for exactly that, and B and D can't give it honestly.
- Its examples live in the user's index directory, next to the vectors. They are a cache: not in the database or a backup, and made again from the filings.
- It is what `filing-content-report` measures, so the numbers are about what would be built.

It does not replace AI help and does not need it. AI help answers when somebody asks, about one message. This would decide on its own, about mail nobody has looked at yet, which is why it gets no language model.

**A message can be written to be filed somewhere.** With every option a stranger can copy the words of a shop's mail and land in Purchases. The harm is limited, because no area hides mail from the Junk check or from search, and the warnings on a message stay. But an area that archives by itself, or that shows nothing in the Inbox, must not be a target for mail from a new sender. #382 has to hold to that.

## 3. What has to be true to build it, written down before the numbers

`filing-content-report` replays the last weeks: what was filed before a week teaches, and the first message of every new sender in that week scores. To say yes, all of these have to hold on a mailbox that somebody files by hand:

1. **It is right where it acts.** For at least one area, the bottom of the 95% interval is at or above 0.80, from at least 20 answers. That is the gate of ADR-032. How well it ranks (AUC) does not count.
2. **It knows more than a habit.** It is right more often than filing everything where most senders go.
3. **It is worth having.** It files at least one in five of the first messages it is asked about. Below that, a person would not notice it, and would still have to learn what "Why here" means for it.
4. **The controls pass.** The report refuses to print a verdict when they don't.

One mailbox can say yes only for itself, because other people file otherwise. So it would come switched off, with the report as the way to find out.

If they don't hold, #32 is closed as not planned with the numbers' meaning in words, and #380 to #383 with it. If there are too few filings to tell, the answer is "not yet", with how many more it takes. The report prints that.

## 4. Verdict

**Not for new senders, yes to a trial for senders of several kinds of mail.**

For the first message of a new sender, the conditions of section 3 were not met. So a new sender's mail stays where the desk puts it. Other mailboxes can be asked with the same report.

That report asked the wrong question for the people who want this, though. What bothers them is not a stranger's first message. It is one address that sends several kinds of mail, where sorting by sender gives up. Most of that is solved without reading for meaning, by learning each kind of mail apart (ADR-032, #627) and recognizing sign-in codes (#628). What is left is mail of one kind, from one sender, that goes to several areas. There the choice is small, the examples are close, and the reason is easy to check.

So the trial is this:

- **Only among areas the user filed this sender's mail into,** with at least two filings in each, and only where the kind of mail leaves more than one.
- **The area whose mail is closest in meaning,** by the vectors of search by meaning (option A). The reason is the closest message: "like *Our office moves*, which you filed under Updates".
- **It moves nothing.** `filing-meaning-report` works out what it would have done with each message as it came, from what was filed by then. It is a replay and not a log: the filings and the text are stored anyway, so a table of guesses would be a second copy of private data, with rules of its own for deletion. A report in a read-only transaction can't write a label by mistake either.
- **Two things are counted.** Mail the user filed, where the right answer is known, next to what sorting does today. And mail the user left alone, where every other answer would have been a move that nobody asked for.

The bar to act is unchanged: 20 answers and a lower bound of 0.80. Acting needs a decision of its own, with an amendment to ADR-032 (#382), and the numbers of more than one mailbox if they can be had.
