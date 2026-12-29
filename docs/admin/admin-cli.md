<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# Admin CLI (`mailroom-admin`)

How to run `mailroom-admin`, and the commands an operator needs, grouped by task.

**On this page:** [Run a command](#run-a-command) · [Report first, then `--apply`](#report-first-then---apply) ·
[Users](#users) · [Accounts](#accounts) · [Reports and health](#reports-and-health) ·
[Backfills and repairs](#backfills-and-repairs) · [PGP](#pgp) · [Rules and sorting](#rules-and-sorting) ·
[Other commands](#other-commands)

## Run a command

`mailroom-admin` ships in the `mailroom` image at `/mailroom-admin` and needs that container's
environment and secrets. Run it inside the stack:

```sh
mradmin() { docker compose -f deploy/compose.yml exec mailroom /mailroom-admin "$@"; }
mradmin <command> --user-id <id> [flags]
```

Add `-T` to `exec` in scripts with no terminal. Other binaries in the image (`/mailroom-migrate`,
`/mailroom-census`, `/mailroom-crypto`) need `docker run --entrypoint`, because the image entrypoint
is `/mailroom` and `docker run` appends arguments to it.

Most commands take a user's id (a ULID) as `--user-id` (some use `--user`). Find ids in the
`login provisioned` log line, or:

```sh
docker compose -f deploy/compose.yml exec postgres psql -U postgres -d mailroom \
  -c 'select id, email, role, disabled_at from app.users'
```

## Report first, then `--apply`

Anything that changes data prints a report and writes nothing until you pass `--apply`.
Read the report, which gives per-case counts rather than one total, then rerun with `--apply`.
Backfills work in batches while Mailroom keeps running, and a second run changes nothing.

Exceptions that act immediately: `add-account`, `enable-account`, `disable-account`,
`set-account-credentials`, `sync-once`, `user`, every `pgp-*` command that writes (`pgp-revoke` is
irreversible), `quarantine --release/--revoke`, `placement-report --reset-gate` and
`drawer-report --enable/--disable`. Some older commands have `--dry-run` (default true) as well as
`--apply`.

## Users

| Command | What it does |
|---|---|
| `user disable\|enable <id-or-email>` | Reversible block of sign-in, sessions, keys and background work. Refuses to disable the last enabled user. |
| `delete-user --user-id U [--apply --confirm-user-id U --actor A --accept-key-loss]` | Irreversible hard delete of a user and all their data. Report first; `--apply` needs the id typed again. |
| `activity [--since 7d\|DATE] [--source S,..] [--user ID [--limit N]]` | Activity records per kind, or one user's merged entries. Read-only, never content. |
| `export-report --user-id U` | Per-table export disposition. Read-only. |

## Accounts

| Command | What it does |
|---|---|
| `add-account --user-id U --name N --imap-host H --imap-user X (--imap-pass-file F) --smtp-host H [--smtp-port --smtp-user --smtp-pass-file --provider-profile --ingest-only]` | Create an account. `--imap-pass-file` keeps the password off the command line. |
| `list-accounts --user-id U` | Accounts and ids. |
| `accounts-report --user-id U [--accounts-file F] [--fail-on-drift]` | File versus database differences, read-only. |
| `enable-account --user-id U --account-id A [--force]` | Re-validate and switch sync back on. |
| `disable-account --user-id U --account-id A` | Pause an account. |
| `set-account-credentials --user-id U --account-id A (--password-file F \| --from-accounts-file --account NAME) [--smtp-too --username]` | Rotate credentials, validating first. |
| `sync-once --user-id U` | Run a sync pass now. |
| `writeback-ledger --user-id U --account-id A [--apply] [--discard]` | Report, replay or discard ingest-only entries. |
| `provision-identity --user-id U (--domain D \| --address A) [--account-id --display-name --apply]` | Add a sending identity. |
| `consolidate-folders --user-id U --account-id A --from PATTERN --into FOLDER [--delete-empty PATTERN] [--max-folders N] [--apply] [--despite-ingest-only]` | Move mail between folders and delete emptied ones **on the provider**. |
| `gmail-census --user-id U --account-id A [--limit N --top N --budget-mb N --skip-dedup]` | Read-only preview of a Gmail import. |
| `gmail-probe --user-id U --account-id A [--write --i-own-this-throwaway-account --alias ADDR --skip-smtp]` | Answers the open Gmail questions against a **throwaway** Gmail account (does a label change bump MODSEQ, what label create/rename/delete answer, what MOVE to Trash keeps, whether SMTP rewrites a From). Read-only unless `--write` **and** `--i-own-this-throwaway-account`. Prints answer, evidence and bound per question. See [OAuth providers](../oauth-providers.md). |
| `mailbox-roles [--user U] [--verbose]` | Which special folders the provider advertises. Exits non-zero if drafts or sent is missing. |
| `sieve-report --user-id U [--account NAME] [--show-active]` | What the provider's ManageSieve holds. Read-only. |
| `provider-report --user-id U` | Per account: profile, its preset, and what the preset changes against the behavior before presets. Profile names and counts only. Read-only. |

See [accounts](accounts.md).

## Reports and health

| Command | What it does |
|---|---|
| `attachment-report [--user U] [--verbose] [--apply]` | Attachments by scan verdict and the re-scan queue (`due now`). `--apply` repairs only wrong attachment flags. |
| `quarantine --user U [--release MSG:PART] [--revoke MSG:PART]` | What the download gate refuses; release or revoke one part. |
| `jobs-report` | Background jobs per kind and state, and what the daily cleanup would delete. |
| `blob-report [--user U] [--verbose]` | Blob files versus database rows. |
| `proxy-report --user-id U [--top N --fetch --prefetch-window D]` | Remote-image hosts, cache size and what prefetch would fetch. Counters live in `/metrics`. |
| `auth-report --user-id U [--authserv] [--no-ar] [--dkim]` | Sender-authentication corpus. `--authserv` per id and month, for choosing a date bound. |
| `sender-report --user U [--verbose]` | Sender-warning corpus. |
| `smime-report [--user U] [--verbose] [--batch N]` | How much S/MIME mail there is, per user: messages examined and unreadable, enveloped / opaque-signed / detached-signed counts, distinct correspondents (listed only with `--verbose`) and a count by year. Read-only; reads MIME structure only, never decrypts. |
| `link-report [--user U] [--verbose]` | Link-warning signals, read-only: per user, messages and links examined and unreadable messages; per signal (userinfo, lookalikeKnown, textMismatch, confusableHost, punycode, ipLiteral, insecure), messages hit, links hit, distinct hosts and the most links one message carried. Also prints the number of known domains (own, written to, saved contacts), because lookalikeKnown and textMismatch cannot fire without them, and `textMismatchBroad`, a measurement-only count of every text-versus-link domain difference. `--verbose` adds up to 10 sample hits per signal, with hosts stripped of control and bidi characters. Reads HTML links as the sanitiser shows them, and plain-text URLs. Nothing is fetched or resolved. |
| `carddav-report [--user U]` | What the first sync of each connected address book would do, before anything is imported. It signs in to the user's address book server and reads every card; nothing is written, in Mailroom or on the server, and there is no `--apply`. Per address book, a count of the cards that would become a new contact, become one with no email address, link to a contact Mailroom has, or need the user's answer (their addresses belong to several contacts, or to one that has another card there), and of groups and cards that can't be read. Every case is printed, zeros included, and they add up to what the server listed. It also counts the contacts that become saved, which makes them known senders, the linked contacts that keep the name the user gave them, and what is left out because a contact can't hold it. It prints counts and address book names, never what is in a card. An address book that can't be read is reported as "NOT MEASURED" and makes the command exit non-zero. |
| `junk-report [--user U]` | Your users' own junk corrections, read-only: per account and direction (into Junk, out of Junk), counts over 30, 90 and 365 days against the history recorded; how many corrected senders sent more mail afterwards and whether it landed in Junk, counting messages and senders apart; and how often each stored signal (failed authentication, DKIM signature, List-Id, List-Unsubscribe, bulk precedence, auto-submitted, several recipients, first message from the sender, saved contact) and each kind and sender-infrastructure class (computed now from stored headers, the way the categories are computed) is present on mail corrected into Junk versus out of it. Signals Mailroom does not store are listed as "not available". Recording began when the instance reached 2.1.0, so an upgraded instance holds nothing older; an account with no corrections prints "no corrections", and fewer than 40 corrections prints "rates are not meaningful". Only the user's own actions count, never moves by rules, assistants, blocks or Mailroom itself. |
| `unsubscribe-report [--user U] [--top N]` | How much mail offers one-click unsubscribe (RFC 8058). Read-only; nothing is fetched or resolved. Per user and in total: messages by form (one-click with a covering valid DKIM signature; one-click without one; https `List-Unsubscribe` only; `mailto:` only; none), and the same per sender, keyed as the clean-up assistant ranks them (the list when the message has a List-Id, otherwise the From address). A message with both an https and a `mailto:` address counts under its best form. It also separates why a one-click message is not covered, and counts the `none` messages that have a malformed header, only `http:` addresses or only other schemes. **How "covered" is judged.** DKIM is not re-verified. The report reads the receiving server's `Authentication-Results` (only a trusted one, per `MAILROOM_AUTHSERV_IDS`, so with none configured nothing is covered) and each `DKIM-Signature`'s `h=` list. Covered means a `dkim=pass` plus a signature whose `h=` lists both `List-Unsubscribe` and `List-Unsubscribe-Post`, and, when the pass names its signing domain, that the signature is the one for that domain. When the pass names no domain, it is an approximation (a pass plus any covering signature), and the report counts how many rest on it. It does not check the body hash or the signature value. Skips drafts and mail Mailroom wrote. `--top` lists that many senders per one-click form. |
| `bundle-report [--user U] [--days N] [--read-rate R]` | Which senders look like newsletters worth bundling, and how many of them you engage with. Read-only. A sender is the clean-up assistant's key: the List-Id when there is one, else the From address. Per signal (List-Id present, List-Unsubscribe present, kind list or promotional, ESP class newsletter, never written to, read rate under `--read-rate`, default 0.25), it prints senders, messages, and how many of those senders you replied to or starred. Header signals hold when more than half of a sender's messages carry them. Then the same for all signals together, with the count that is neither replied to nor starred. Prints its window (`--days`, default 365, 0 for all mail), that it has no row limit, and the threshold used. An empty result names the signal that was empty. Measures only; nothing is bundled or moved. |
| `compact-changelog --user-id U [--retention D] [--apply]` | Change history older than retention (default 90 days, minimum 7). |

## Backfills and repairs

| Command | What it does |
|---|---|
| `backfill-recipients [--user U] [--apply] [--batch N]` | Fill To, Cc, Bcc and list-id columns for older mail. |
| `backfill-from-verified [--user U] [--apply] [--batch N]` | Record for older mail whether its sender was vouched for. Contact photos show in the message list only on such mail. |
| `placement-backfill-summaries --user-id U [--apply]` | Write Activity rows for older placement backfills. |
| `area-index [--user-id U] [--apply] [--batch N]` | Fill the stored area of existing mail. |
| `backfill-attachments --user U [--apply]` | Create missing attachment rows. |
| `backfill-model-blobs [--user U] [--apply]` | Register model files that lack a blob row (else they leak). |
| `backfill-dedup-hash --user-id U [--apply] [--recompute]`, `collapse-duplicates --user-id U [--apply --limit N]` | Hash and merge duplicate messages. |
| `collapse-provenance --user-id U [--apply]` | Restore label attribution lost by past merges. |
| `contact-dates-backfill`, `contact-names-clean --user-id U [--apply]` | Correct contact first/last seen dates; strip control characters from names. |
| `repair-contacts`, `repair-sent-drafts`, `backfill-alias --user-id U [--apply]` | Contact, Sent/Draft and alias clean-ups. `repair-contacts` also lists addresses that count as written to although no message shows it, and with `--clear-unproven --apply` sets them back. Run `backfill-from-verified --apply` before that. |
| `thread-report --user U [--apply]` | Find (and with `--apply` merge) conversations split by a shared Message-ID. |
| `resnippet --user-id U [--apply]` | Recompute message snippets. |

All take `--batch N` where batching applies. See [upgrading](upgrading.md#run-the-post-upgrade-commands).

## PGP

| Command | What it does |
|---|---|
| `pgp-generate --user-id U --email E [--name --expires-days N --print-public]` | Make a key. Expires after 730 days by default, `0` never. |
| `pgp-import --user-id U --file F [--passphrase-file F]` | Import a key. |
| `pgp-export-wrapped --user-id U --key-id K --passphrase-file F --out F` | Passphrase-protected backup of a private key. |
| `pgp-list --user-id U` | Keys and ids. Read-only. |
| `pgp-bind --user-id U --key-id K --identity-id I` | Make a key an identity's signing key. |
| `pgp-publish`, `pgp-unpublish --user-id U --key-id K` | Serve or withdraw a key over WKD. |
| `pgp-retire --user-id U --key-id K [--unbind]` | Decrypt-only and unpublished. |
| `pgp-extend --user-id U --key-id K --days N` | Re-sign with a new expiry; same fingerprint. |
| `pgp-revoke --user-id U --key-id K --reason compromised\|superseded\|retired --confirm LAST8` | Real OpenPGP revocation. Irreversible. |
| `key-discover --user U [--apply] [--limit N]` | Look up correspondents' published keys. |
| `pgp-report`, `pgp-verify --user-id U` | Signing prevalence and key expiry; signature checks. Read-only. |

Keys, backup and DNS: [PGP keys](pgp-keys.md).

## Rules and sorting

| Command | What it does |
|---|---|
| `area-plan --user-id U --plan F [--apply]` | Load an area plan; creates and updates, never deletes. |
| `area-report --user-id U [--plan F]` | How mail would resolve into areas. Read-only. |
| `materialize-area-labels --user-id U [--apply]` | Write an area's label onto mail that only landed there by verdict. |
| `day-one --user-id U [--account-id A --window N --plan F --apply --undo RUN --runs]` | Turn a folder-sorted mailbox into an Inbox: census and preview first, `--undo` reverses a run. |
| `day-one-server-archive --user-id U [--apply --limit N]` | Move day-one archives still in INBOX on the server to Archive. |
| `placement-report --user-id U [--reset-gate AREA]` | Learned sorting outcomes and correction gates. Read-only except `--reset-gate`. Placements made on a **single filing** and on a **recency run** are listed as their own "arrival" rows (open, kept, corrected), apart from the ordinary rule, and the verdict table splits confident keys by the evidence they rest on. |
| `placement-measure --user-id U [--split-days N --window-days N --recent-days N --auth-scan-max N --no-headers]` | Measure learned sorting before changing it. Read-only counts: why arrivals were not placed (30 days), filed senders refused only for authentication, recency for mixed senders, the "opened and left alone" and "archived unread" signals scored on a time split, and the List-Id ceiling. |
| `app-client-check [--allow-custom-scheme] [--allow-private] URL` | For people who publish their own build of the phone app: checks the app's document, the page behind its return address and the files that tie it to the app, and prints the line for `MAILROOM_APP_CLIENTS`. See [Publish an app](app-publishing.md). Needs no database. Read-only. |
| `filing-report --user-id U [--split-days N]` | How much of where you file mail the sender already explains, for each area, and what is left over: senders with several topics, senders that changed, and new senders. It is the first question before a model that reads mail. The report also tests its own measurement on your mail and says whether that passed. Read-only. |
| `filing-kind-report --user-id U [--days N]` | How many senders send several kinds of mail, such as sign-in codes and a newsletter, and what would change if learned sorting went by the sender and the kind of mail instead of the sender alone. Read-only. |
| `filing-meaning-report --user-id U [--days N] [--samples N]` | A trial of sorting by meaning within one sender's mail: where you file a sender's mail into several areas, what would the closest of your earlier filings have said, and was it right? It needs the model for search by meaning. Counts and area names only; `--samples N` also prints the subjects of the newest N decisions with their reasons. Read-only, and nothing is moved. |
| `signin-report --user-id U [--days N] [--samples N]` | How many messages are recognized as sign-in codes, sign-in links and password resets, and how many of them are important on the day they arrive. Counts only; `--samples N` also prints the senders and subjects of the newest N, to judge whether they are codes. Read-only. |
| `filing-content-report --user-id U [--weeks N]` | Whether the text of a message would say where you file it, when the sender is new. That is the only mail that `filing-report` leaves over for a model that reads. It replays the last 13 weeks: each week it learns from what you had filed by then, and is asked about the first message of each new sender. It compares messages by their words, and by their meaning when the model for search by meaning is installed. Encrypted text and attachments that no scan found clean are never used, and nothing it reads is kept. It takes about a minute for 500 filed messages. Read-only. |
| `placement-backfill --user-id U [--exclude A] [--no-single] [--no-recency] [--apply] [--undo BATCH]` | Apply learned sorting to mail already in the Inbox. The plan splits its moves by evidence (ordinary, single filing, recency run), in total and per key; `--no-single` and `--no-recency` leave the weaker ones out, to backfill on the old rule. Backfilled moves are not gated, so read the split first. |
| `placement-explain --user-id U (--message-id M \| --sender A)` | Why learned sorting did or did not move a message: the evidence and the rule it rests on (ordinary, single filing, recency), whether the sender is trusted and whether trust was what let it through, and any Forget mark. |
| `drawer-report --user-id U [--apply] [--enable\|--disable]` | Preview the drawer auto-archive; flip its switch. |
| `suggest-rules`, `accept-rules`, `apply-rules --user-id U [--apply]` | Persist, accept and apply rules derived from your filing. `apply-rules --undo` reverses. |
| `delete-label --user-id U --name N [--apply]` | Delete a label. |
| `untangle-labels --user-id U --plan F [--apply]` | Batch label clean-up from a plan. |
| `classify-tabs`, `map-label-tabs --user-id U [--apply]` | Fill stored tab verdicts; point labels at tabs. |

### `placement-measure`

Read-only, and it changes nothing about where mail goes. It prints counts and your area names only (no addresses, senders or subjects). Area names are yours: review them before pasting the output anywhere public. Its six sections:

1. **Why arrivals were not placed.** The last 30 days, per reason, from a per-day tally kept at
   arrival. It records going forward, so the section says how many of the 30 days it covers.
2. **Authentication-only refusals.** Messages from senders you have filed (confident or thin
   evidence, not already placed by a label) that are refused for authentication and nothing
   else, how many senders that is, and how many an enabled rule already covers. It reads each
   message's raw headers like `placement-backfill`; `--no-headers` uses the stored failure flag
   instead, which is a lower bound. `--auth-scan-max` caps the headers read and the report says
   when it bit.
3. **Recency.** For senders you file into more than one area, how many end in a run of the last
   2, 3 or 5 filings into one area, and how much mail they received lately.
4. **"Left alone."** Inbox placements you opened and did not move within 7 days, as a candidate
   signal: events from mail placed before the split day teach, later mail scores. Later mail
   from a taught sender falls into four classes: filed by you into the taught area (kept), filed
   elsewhere or its label taken off (corrected), untouched and already in the taught
   area (agree: no change, left out of precision), and untouched and in another
   area (unresolved). Precision and its lower bound use kept and corrected only, and WOULD CHANGE
   prints how many messages the signal would really have moved. An event needs its area label
   to be present now, so mail you moved after the split is missing; the report prints that
   count. Shown beside the same signal with "opened" dropped and the rate at which you move
   mail anyway.
5. **"Archived unread."** Senders whose mail you archive unopened, and what you later did with
   their mail in Primary (or filed out of it), per area of origin, beside a base-rate row for
   senders the signal does not teach. "Opened" is an `open` event; "seen" is the seen flag
   alone, which a bulk mark-read or another client can set.
6. **List-Id.** How many addresses send under more than one List-Id, and the ceiling on mixed
   senders a List-Id key could separate. Pessimistic: addresses with a filing whose List-Id is
   not recorded yet are undetermined, and "list versus no list" is not counted as separating.

`--split-days` (default 45) sets the split day D, printed in the report, and `--window-days`
(default 365) how far back sections 4 and 5 read.

## `ai-help-measure`

How often a language model answers rightly (ADR-068, #354). It reads no mail and opens no database: the
questions are about [invented mail](../ai-help-evaluation.md).

```
mailroom-admin ai-help-measure [--model NAME] [--feature NAME] [--only tuning|held-out] [--parallel N] [--all] [--file PATH]
```

`--model` names a model from the settings file, and is needed only when there are several. `--parallel` is how
many questions are asked at the same time (default 2). `--all` prints every answer, not only those with a
mistake. It sends several hundred questions, and a company's model charges for them.

## `ai-help-report`

What [AI help](ai-help.md) is set up to do (ADR-068). **Read-only.**

```
mailroom-admin ai-help-report [--ask]
```

For each language model: whether it counts as an outside company's, whether its address is one
Mailroom may connect to, and how many people chose it. Then how many people have AI help off, and
the tokens used in the last 24 hours. A line that starts with ⚠ needs your attention.

`--ask` also sends each model one fixed sentence, with no mail in it, and says how long the answer
took and whether it was right. It counts toward nobody's limit.

## `meaning-report`

What [search by meaning](search-by-meaning.md) would cost and reach (ADR-067, #351). **Read-only; there is no `--apply`.** `MAILROOM_SEARCH_BY_MEANING` turns it on, and this is to be read first.

```
mailroom-admin meaning-report [--user-id 01J...] [--workers N]
```

It says whether the setting is on and whether the model loads, and then for one user or every active user:

- how many messages it read;
- how many have less to go on, by reason: encrypted (only the subject), no text (only the subject), file unreadable (subject and preview), and no subject or text at all (never found);
- how many are one, two, three or four pieces of about 1,000 characters, and how many are longer, so that the rest isn't used;
- the disk space, and the time to make the numbers on one thread;
- what the index has now: which model, how many messages, and how many changes are waiting.

It reads every message, `--workers` at a time (four unless you say otherwise). Counts only: no address, subject, message id or text.

## `attachment-text-report`

Search inside Office and OpenDocument attachments (ADR-058 §9, #21). **Read-only; there is no `--apply`.** The setting is the user's own (Settings → Privacy and security → Search) and the backfill runs by itself, so this report exists to be read first: it tells "the backfill ran and found nothing" apart from "there was nothing to do".

```
mailroom-admin attachment-text-report --user-id 01J...
```

It prints, for one user:

- the setting (on or off);
- the eligible attachments by format (`docx`, `xlsx`, `pptx`, `odt`, `ods`, `odp`, and the three groups refused on their claims alone: `macro-enabled`, `older binary format`, `mismatched type`) with, per format and in total, how many are extracted, refused, pending and failed;
- the refusals by reason (`quarantined` held or flagged, `risky` a program or disguised file, `macroEnabled`, `legacyFormat`, `encrypted` a password-protected file, `unavailable` a part of an encrypted message, `tooLarge`, `tooLong`, `tooManyEntries`, `tooDeep`, `timeout`, `typeMismatch`, `malformed`, `unsupported`, `missing`);
- the backfill: attachments searched so far, its rate (10 messages a minute per user), the position (how many messages are still waiting and the received date of the newest of them, since it goes newest first), the time left at that rate, and whether the job is queued.

Counts and format names only: no file name, no message id, no text. Example, with synthetic numbers:

```
Search inside attachments
  setting: on

Eligible attachments (by declared type and name), and what became of them
  format                  eligible  extracted  refused  pending  failed
  docx                        1900       1010       90      800       0
  ods                           60         10        0       50       0
  xlsx                         900        420       30      450       0
  older binary format          220          0      220        0       0
  macro-enabled                 40          0       40        0       0
  total                       3120       1440      380     1300       0

Refused, by reason
  legacyFormat       220
  macroEnabled       40
  quarantined        18
  encrypted          9
  tooLong            2
  risky              1

Backfill (newest mail first)
  searched so far:   1820 of 3120 attachments
  rate:              10 messages a minute, per user
  position:          980 messages still waiting; the newest of them was received 2026-08-14
  time left:         about 1.6 hours at this rate
  job:               queued
```

If **job** says "NOT queued although work is waiting", the server has not been restarted since the feature was installed: the backfill is seeded at start-up.

## Other commands

Developer, diagnostic or tuning commands. They report first; those that write take `--apply`:

`classify` kind counts · `kind-sweep` kind thresholds · `induce` rules a pattern would propose ·
`suggest-report` rule-derived suggestions · `tabs` tab distribution · `tab-eval` tab classifier
replay · `rescore` · `train-labels` · `backfill-function-signals` (sender-function signals; `--apply`) · `priority-report` · `priority-reply-backfill` ·
`priority-rescore` · `priority-train` (priority model; the last three take `--apply`) ·
`diff-duplicates` duplicate byte diffs · `css-report` · `pixel-report` · `contact-dates-report` ·
`nudge-report` follow-up accuracy · `from-field-report` odd From fields · `plaintext-report`
plain-text wrapping · `plan-check` query-plan timing.

Every subcommand is registered in `cmd/mailroom-admin/main.go`. Run it with a bad name to list them.

## Related

- [Upgrading](upgrading.md)
- [Accounts](accounts.md)
- [Monitoring](monitoring.md)
- [Admin guide](README.md)
