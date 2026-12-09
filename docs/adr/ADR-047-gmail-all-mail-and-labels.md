# ADR-047: Gmail live sync is All Mail plus X-GM-LABELS

**Status:** Accepted (#3, v1.96.0; this model, the
pinned go-imap fork, and full-history newest-first import were chosen).
**Deviates from spec §4's worked example (a)** for live Gmail OAuth accounts
only. Implemented in increments 5a (read path, ingest-only) and 5b
(writeback); nothing here is built by increment 2.

## Context

Spec §4 (and ADR-001) give "Gmail All Mail + label folders deliver identical
bytes → one message, N provenances" as a worked example of content-hash
identity. That example is how the Takeout importer already treats Gmail, and
it stays true for imports. For a **live** Gmail account it is the wrong sync
model:

- **Bandwidth is multiplied.** The engine downloads a whole message per folder
  before the hash can deduplicate it (`internal/mailsync/engine.go`). A message
  in Inbox with two labels is downloaded four times, against Gmail's IMAP
  download limit of 2,500 MB/day (verified for Workspace; the consumer figure is
  UNVERIFIED and assumed no higher). Exceeding it suspends IMAP for the account
  **everywhere**, the user's phone included.
- **Labels become folders.** The user's Gmail labels would appear as Mailroom
  mailboxes, and Mailroom labels written back as keywords are invisible in
  Gmail's own apps.
- **Writeback fights Gmail.** Removing a label means `\Deleted` + EXPUNGE in
  the label folder, whose effect depends on the user's "auto-expunge / when a
  message is deleted" IMAP settings; delete-to-Trash per provenance makes every
  other copy vanish and land in the dead-letter queue as noise.
- **Observation cost scales with the label count**: one SEARCH per mailbox per
  pass.

Gmail offers a better primitive. X-GM-EXT-1 gives every message a 64-bit
`X-GM-MSGID`, a thread id `X-GM-THRID`, and its labels as `X-GM-LABELS`
(readable by FETCH, writable by `STORE ±X-GM-LABELS`, searchable). SPECIAL-USE
marks `\All` (All Mail), `\Junk`, `\Trash`, `\Sent`, `\Drafts`, `\Flagged`
(Starred) and `\Important`.

**The blocker:** go-imap v2.0.0-beta.8, which Mailroom pins, cannot parse
X-GM-* FETCH items — its FETCH parser rejects any attribute it does not know
("unsupported msg-att name", `imapclient/fetch.go:805`) and `FetchOptions` is a
closed struct. Without a change to the library the read path cannot even read a
response that contains them.

## Decision

### 1. What is synced

- **Bodies come from `\All`, `\Junk` and `\Trash` only.** These three sets are
  disjoint, so each message is downloaded exactly once.
- Label folders, `[Gmail]/Important` and `[Gmail]/Starred` get
  `sync_scope = 'off'`: listed for role mapping, never fetched.
- The `\Sent` and `\Drafts` mailbox rows stay, because compose resolves them by
  role; their membership comes from the `\Sent` and `\Drafts` labels. The
  existing Message-ID probe already skips the Sent APPEND when Gmail filed its
  own copy.
- **All Mail hidden from IMAP** (no `\All` listed) is refused with an
  actionable error ("turn on 'Show in IMAP' for All Mail"), never worked around.

### 2. Labels map to Mailroom's model

- Reuse the Takeout importer's `classifyGmail` priority logic
  (`internal/importer/gmail.go`) on X-GM-LABELS. Folder: `\Inbox` → the INBOX
  row; no folder-like label → All Mail (the Archive role); plus Sent, Drafts,
  Spam and Trash. `\Starred` → `\Flagged`.
- **User labels become Mailroom labels** (`app.labels`). Labels are user-wide,
  so a same-named label from another account is the same label; writeback goes
  only to the account where the message lives.
- `\Important` and Gmail's categories are not imported: Mailroom has its own
  priority and tabs.
- `X-GM-MSGID` is stored in `message_provenance.gm_msgid` (the column exists)
  and `X-GM-THRID` is a threading hint (ADR-030's hint matching).

#### 2a. Attribution and change semantics (decided in increment 5a)

- **A Gmail user label is the user's own filing: `applied_by = 'user'`.** The
  person put it there — by hand in Gmail's apps, or through a Gmail filter
  they wrote. It is the attribution the Takeout importer already gives the
  same labels, and it makes years of the person's own sorting evidence for
  what learns from filings (learned placement, the label model, rule
  induction). It is not the training-procedure fixed point that keeps `rule`/`desk`/
  `learned` out of the evidence: nothing Mailroom decided is fed back to
  itself. Gmail's own automatic signals are never imported, so they cannot
  masquerade as filings: `\Important`, the category tabs and every other
  system label are dropped, and `\Starred` arrives as the `\Flagged` flag.
  The alternative — a distinct `provider` attribution that learners ignore —
  was rejected because it would throw away exactly the history
  that should be learned from (learned placement is "sorting learned from their
  moves"). The information is still recoverable: `message_provenance.gm_labels`
  records what Gmail reported for each copy, so weighing Gmail filings
  differently later is a join, not an unrecoverable mix.
- **Gmail's CHANGES are applied, not Gmail's state.** Each copy remembers the
  label set Gmail last reported (`gm_labels`); a reading is diffed against it
  and only the difference is applied. A label added in Mailroom, or a move
  made in Mailroom, is not undone by the next sweep of an unchanged Gmail. A
  label Gmail removed is removed whatever its `applied_by`, without recording
  a rule or learned-placement correction (it is a sync observation, not a
  gesture in Mailroom). No writeback intent is ever enqueued from a reading.
- **The folder is a canonical placement.** `\Inbox`/`\Sent`/`\Draft` set
  `app.messages.moved_mailbox_id` to the account's INBOX/Sent/Drafts row
  (archived mail keeps none and is in All Mail by provenance), on the first
  reading and whenever the label set's folder changes. Two guards: a message
  whose bytes also live in ANOTHER of the user's accounts is not placed (a
  placement overrides every location for membership), and a copy found in
  Gmail's Spam or Trash clears a placement this path made, so the message
  shows where it is. A blocked sender's arrival already moved by ingest keeps
  that move.
- **Known gap, accepted for 5a:** ingest's inbox-arrival automations (mute
  diversion, learned placement at ingest) key on the provenance mailbox being
  the INBOX. A Gmail message's provenance is All Mail, so those do not fire
  for Gmail mail yet; the Inbox placement happens in the same transaction,
  after them.

### 3. Writeback uses labels, and never EXPUNGEs outside Trash and Spam

New free-text `writeback_intents.op` values, so no migration:

- archive = `STORE -X-GM-LABELS (\Inbox)` (no MOVE, so the provenance stays
  put); move to Inbox = `+X-GM-LABELS (\Inbox)`;
- label add/remove = `±X-GM-LABELS ("name")`, for labels with
  `mirror_to_imap` (area labels stay local, ADR-031);
- `\Seen` / `\Flagged` = STORE on the All Mail UID;
- delete = MOVE to `[Gmail]/Trash`, so Gmail's 30-day purge lines up with
  ADR-009; Spam / Not spam = MOVE to or from `[Gmail]/Spam`;
- hard delete = EXPUNGE in Trash only.

No EXPUNGE anywhere else, so the model does not depend on the user's Gmail
IMAP settings. Re-resolution after a MOVE uses `UID SEARCH X-GM-MSGID`, which
is exact, instead of the Message-ID probe. Until 5b ships, Gmail accounts are
forced ingest-only (ADR-028).

#### 3a. As built in increment 5b

*(`internal/writeback/gmail.go`; the go-imap patch is patch 3 in
`third_party/go-imap/MAILROOM-PATCHES.md`.)*

- **No new op strings after all.** The intents Email/set already enqueues are
  translated at APPLY time, in a Gmail mode the runner switches on from the
  account row (`auth_kind = 'oauth2'`, `provider_profile = 'gmail'`). One
  place decides what a Gmail write is, and no enqueue path has to know which
  kind of account it is writing for. A label's `±kw` intent now carries the
  label's NAME beside its keyword atom (`{"keyword","label"}`), so a label
  renamed or deleted before the drain still writes what the user did; every
  other account ignores the name.
- **The translation** (copy in All Mail / copy in Trash or Spam): flags →
  `STORE ±FLAGS` (`\Flagged` is Gmail's star) / same; a label →
  `±X-GM-LABELS ("name")` / same; to INBOX → `+X-GM-LABELS (\Inbox)` /
  `MOVE → INBOX`; to All Mail (archive) → `-X-GM-LABELS (\Inbox)` /
  `MOVE → INBOX` then `-X-GM-LABELS (\Inbox)`; to Trash or Spam → `MOVE`; to a user-label view `L` →
  `+X-GM-LABELS (L) -X-GM-LABELS (\Inbox)` (Gmail's own "Move to") /
  `MOVE → L`; to Sent, Drafts, Starred, Important or `[Gmail]` → refused,
  dead-lettered with a reason. A plain keyword (`$Junk`, a client's token)
  stays a keyword.
- **Hard delete never EXPUNGEs outside Trash and Spam.** A permanent delete
  of a copy in Trash or Spam is expunged there; one of a copy anywhere else
  is refused (only draft retirement moves to Trash first, below). `\Deleted` is
  refused as a flag op (Gmail's default auto-expunge makes it destructive),
  and a server without MOVE is refused rather than letting the library fall
  back to COPY + `\Deleted` + EXPUNGE.
- **Draft retirement looks in the Drafts view, never All Mail.** A Gmail
  draft's provenance is All Mail, so the store addresses its header expunge
  there by Message-ID, and the message Gmail filed when the draft was SENT
  carries the same Message-ID in All Mail. On Gmail the draft is searched for
  in `[Gmail]/Drafts` only, identified by X-GM-MSGID, moved to Trash and
  expunged there. The All Mail and Drafts intents for one draft are the same
  message; the second of a pair in one pass is applied as done.
- **The copy is found by X-GM-MSGID before the first write in a pass**
  (`UID SEARCH X-GM-MSGID` in its mailbox), so a message that left All Mail
  and came back at a new UID is written where it is now (`Result.Reresolved`
  counts those). Not found is a retry until the next sync records where it
  went — never a write to the stored UID.
- **A label write is confirmed by reading it back.** The STORE is not silent:
  Gmail's echo (or, with none, a FETCH) must show every added label and none
  of the removed ones, or the intent is retried and then dead-lettered.
  Whether STORE creates a missing label is still UNVERIFIED, so both worlds
  work: an add that fails or does not stick CREATEs its user labels and is
  retried once (`Result.LabelsCreated`). The fake Gmail exercises "STORE
  creates", "STORE answers NO" and "STORE answers OK and ignores it".
- **Echo suppression.** A confirmed label write moves the copy's `gm_labels`
  baseline by exactly the confirmed delta (`RecordGmailLabelDelta`), never to
  the echoed set: a label added in Gmail's own app meanwhile is in the echo
  too and must still be imported. Without it, the next reading would report
  Mailroom's own write as a Gmail change, and with a newer Mailroom change
  still queued it would re-apply the stale state over it. A move into a
  label view records only the `\Inbox` removal, so the next reading gives
  the message the matching Mailroom label, as every other message carrying
  that Gmail label has.
- **All Mail is a Gmail OAuth account's Archive role** (`MailboxForRole`), so
  archiving in Mailroom places the message there and the move's writeback is
  the `\Inbox` removal. The M3 rule treats that placement as the one Gmail's
  Archive folder implies, so a later "back to the inbox" made in Gmail still
  applies. A generic account's `\All` is not used (it is a virtual folder on
  some servers).
- **Area labels stay local** (ADR-031): they have no keyword mapping, so no
  intent exists to write. Renaming or deleting a Mailroom label is written
  back as of v1.108 (§9, "Label rename and delete"): a Gmail label rename is a
  mailbox RENAME, and a delete is a mailbox DELETE.
- **The switch is a sibling of the sync switch** (FALSE when 5b was built;
  TRUE since v1.108, §9).
  `oauthmail.GmailWritebackReady`, mirrored by `store.GmailWritebackReady`
  (a test checks they agree), holds every Gmail OAuth account ingest-only:
  intents are born `suppressed`, Account/set refuses `writebackEnabled`, and
  the runner refuses to dial even for a row that is somehow pending.
  Separate from `GmailSyncReady` so the operator can lift sync first and run
  an account ingest-only (ADR-028's safe mode) while the read path's open
  points are settled, then lift writeback after the live test of the points
  below. Tests run the Gmail path with the hold injected off
  (`writeback.WithGmailWritebackHold`).
- **Hardened after the mail-safety review:**
  - **Draft retirement only destroys an unsent draft.** The Drafts-view
    match must have a label reading that carries `\Draft` and not `\Sent`,
    or the intent is dead-lettered.
  - **Every MOVE out of Trash or Spam is checked.** The message must be
    found by X-GM-MSGID exactly once in the destination, or the intent is
    dead-lettered loudly: a MOVE is a COPY and an EXPUNGE, and a COPY Gmail
    treated as a no-op would otherwise lose the message silently. A copy
    with no X-GM-MSGID is not moved out at all. **Restore to the archive is
    never a MOVE into All Mail**: it is the standard untrash (MOVE to INBOX,
    checked), then `-X-GM-LABELS (\Inbox)` on the All Mail copy.
  - **A message-addressed permanent delete of a copy outside Trash and Spam
    is refused.** Move-then-expunge exists only for draft retirement.
  - **A move into a label view keeps `\Inbox` until the label is
    confirmed.** The remove is not sent unless the add's echo, or a FETCH,
    shows every added label.
  - **User labels named like Gmail system folders are refused** (Inbox,
    Trash, Spam, Sent, Sent Mail, Starred, Important, Drafts, All Mail,
    Chats, Snoozed, Scheduled, and anything under `[Gmail]/` or
    `[Google Mail]/`, in any case): Gmail may read them as the folder.
  - **Labels compare case-insensitively**, as Gmail's names do, and the
    baseline records Gmail's echoed spelling.
  - **An intent's idempotency key names its kind** (`flag:`, `kw:`,
    `label:`), so a raw keyword equal to a label's atom in one update
    cannot swallow the label's intent.
  - **Ambiguous roles are refused:** an account listing two mailboxes for
    one role gets nothing written, and the Trash used for a permanent
    delete must be unambiguously Trash.
  - **UIDPLUS is required** in Gmail mode, so an EXPUNGE can never fall
    back to a plain one.
  - **Purge never promotes an expunge for a held Gmail account**
    (`ExpungeableAccountIDs` applies the hold).
- **Do not replay the hold-period ledger's flag-class rows on flip.** The
  intents born `suppressed` while `GmailWritebackReady` was false stay in
  the ledger when the switch is flipped; nothing promotes them
  automatically (the EnqueueIntent upgrade arm needs a NEW request for the
  same key). They must not be bulk-applied with `writeback-ledger --apply`
  either: a read, a star or a label set weeks earlier would overwrite what
  the person has done in Gmail since. Only new changes made after the flip
  are written back.
- **UNVERIFIED for the live test:** STORE creating a missing label (and what
  CREATE answers for an existing one); `MOVE` from Trash or Spam into INBOX
  and into a label view (each is checked afterwards by X-GM-MSGID); that Gmail
  echoes X-GM-LABELS for a non-silent STORE (a FETCH covers it if not);
  `$Junk`/`$NotJunk` keywords being accepted; label names Gmail normalises
  (a confirmed write would then fail its read-back and dead-letter, visibly);
  and that X-GM-MSGID is the same in All Mail and Trash.

### 4. Change detection

CONDSTORE MODSEQ on All Mail: a label change bumps it (verified live, §8). A periodic label
sweep stays as a safety net, `UID FETCH 1:* (X-GM-LABELS)`, at roughly 50 bytes per message (about
5 MB per 100k messages).

### 5. The go-imap fork

- **A small fork of go-imap with a `replace` directive**, adding X-GM-MSGID,
  X-GM-THRID and X-GM-LABELS. This is spec §3's own policy for the pre-stable
  client library: "pin a commit … contribute fixes upstream where sensible".
  The patch is offered upstream; the fork is dropped when upstream has it.
- **Vendored in-repo, not hosted (decided in 5a).** The module is copied into
  `third_party/go-imap` (v2.0.0-beta.8, its MIT `LICENSE` kept) and go.mod
  says `replace github.com/emersion/go-imap/v2 => ./third_party/go-imap`. A
  hosted fork would be a second repository the build depends on, at a URL
  that must stay reachable and must not identify the operator (the
  portability rule); in-repo, the patch is reviewed in the same pull request
  as the code that needs it and the build needs nothing new. The patch is
  documented in `third_party/go-imap/MAILROOM-PATCHES.md`, every patched spot
  is marked, and the Dockerfile and the restore drill's relevance filter know
  the directory. 5a patches FETCH only; STORE and SEARCH come with writeback
  (5b).
- Mailroom-side the extension stays behind `SyncSession` as an optional
  capability (`Supports(CapabilityGmailExt)`); no go-imap type escapes the seam.
- **Fallback:** if the fork proved unworkable, model (a) is the fallback, with
  its costs accepted explicitly: labels as folders and multiplied bandwidth.

### 6. Pacing and the initial import (both providers)

*(As built for Gmail in 5a — `internal/mailsync/gmail.go`; Microsoft follows
in increment 6.)*

- **The budget** is per Mailroom account over a ROLLING 24 HOURS,
  `MAILROOM_GMAIL_DAILY_DOWNLOAD_MB` (default 2000; there is no "off"),
  metered in `app.account_sync_status.download_hours` (25 one-hour buckets,
  all summed: a byte stays counted until at least 24 hours after the end of
  its hour, so the window is conservative by up to one hour and never short —
  with 24 buckets, a full budget at 00:01 and another at 24:00 would have put
  twice the budget inside one true 24 hours)
  and persisted after every FETCH command, so a restart cannot reset it.
  - **Rolling, because Gmail's window is UNVERIFIED** (calendar day — in which
    time zone — or rolling 24 hours). A calendar-day meter would allow twice
    the budget across its midnight (2,000 MB at 23:00 and 2,000 MB more at
    00:00); a rolling one is safe under either reading. Bytes are charged at
    the time they are downloaded, not at the pass's start.
  - **Per Mailroom account, not per Google identity.** The same Google account
    connected to two Mailroom accounts (two users, say) has two meters, and
    Gmail would see the sum. Not guarded in 5a.
  - It counts message-body bytes (new mail, history and gap refetches) **on
    receipt, before ingest**, so a body whose ingest then fails is still
    charged; and when a FETCH command fails part-way, the RFC822.SIZE already
    known for every requested body the callback never saw is charged too,
    because closing the command drains them off the wire.
  - The label sweep's metadata (~100 bytes a message) is not metered and is
    what the 500 MB margin to Gmail's 2,500 MB is for.
  - A per-account override was not built: it would be a JMAP-visible Account
    property with its own change rows, and nothing yet needs it.
- **The pauses are asked about before any download.** A pass first asks
  ingest whether it would refuse every message (storage quota full, scanner
  not answering PING); if so the pass stops before fetching a body. The
  generic engine only learns that from the first failed ingest, after a
  chunk has been downloaded and drained.
- **Sized before fetched.** Each chunk's RFC822.SIZE is read first (no
  bodies) and the chunk is taken only as far as the budget allows, so a day
  never overshoots; the one exception is a single message larger than the
  whole allowance on a day nothing else was downloaded, taken alone rather
  than blocking the mailbox forever.
- **History may spend 90% of the budget**; the rest is kept for new mail and
  gap refetches, which are taken first on every pass.
- **Newest first, by chunk.** A mailbox's first sync sets its cursor to
  UIDNEXT−1 and its floor (`app.mailboxes.backfill_floor_uid`) to UIDNEXT.
  History is walked downward from the floor in chunks; within a chunk the
  server answers in its own order. The floor is persisted per chunk.
- **The gap backfill is bounded by the floor**: a gap is a UID at or
  above it. Below it is history not yet imported. Gap refetches are sized
  before they are fetched and taken only as far as the budget allows; a
  mailbox with a gap left over stays unverified and unreaped, as any
  incomplete view.
- **A Gmail mailbox whose UIDVALIDITY changes is not re-fetched** (that
  would be the whole account at once, outside the budget): nothing is
  retired or reaped and the mailbox reports an error every pass until an
  operator decides.
- **Progress** is computed in `Account/getHealth` (`gmailImport`: messages on
  the server and imported, bytes imported, today's meter, the budget, and an
  ESTIMATED remaining size and ETA once there is an average to estimate
  from). Computed, so no change rows.
- **Stop = the account's existing sync switch** (`Account/set
  syncEnabled:false`; `mailroom-admin disable-account`). The floor and the
  cursors are durable, so switching it back on resumes exactly where it
  stopped. A separate "pause history, keep new mail" control was not built;
  it would be a new Account property for a need nobody has yet.
- **Gmail accounts hold no IDLE connection**: the watcher would SELECT INBOX,
  a label folder. They poll on the gmail profile's 5-minute floor.
- **Label views are marked `sync_scope = 'off'`** (except INBOX, Sent and
  Drafts, which hold placements), so clients render them as the frozen,
  never-fetched folders they are. They still appear in the mailbox list;
  hiding them is a client decision for later.
- **Migration 00079's index is a plain `CREATE INDEX`**, not CONCURRENTLY,
  inside goose's per-file transaction like every migration here (00060
  precedent, on a larger table). On existing rows it indexes nothing.
- **Label changes**: the CONDSTORE pass asks for X-GM-LABELS too, and the
  label sweep (`MAILROOM_GMAIL_LABEL_SWEEP_INTERVAL`, default 6h, 0 disables)
  re-reads FLAGS and X-GM-LABELS for every imported UID, no bodies, recording
  its progress per chunk (`label_sweep_next_uid`) so an interrupted sweep
  resumes instead of starting over. Keep the sweep on until the live test
  confirms MODSEQ covers label changes.
- **A missing X-GM-LABELS is NO reading, never "no labels".** go-imap gives
  a message nil labels, without an error, when the response was truncated,
  malformed, or split across two FETCH responses (the error, if any, comes
  only at the command's close, after earlier messages committed). Read as an
  empty set it would strip every label and placement, and the next sweep
  would re-add them as fresh `user` filings. So nil is carried as nil end to
  end: the copy is ingested or refreshed without a label reading, and
  `ApplyGmailObservation` refuses a nil set.
- **Label names are sanitised** (invalid UTF-8 replaced; NUL and C0/C1
  controls removed): modified UTF-7 can encode a NUL, which PostgreSQL text
  rejects. Labels are applied under a savepoint and a failure is logged, so a
  label that cannot be stored never blocks its message. Names are not
  Unicode-normalised: Mailroom keeps the exact name Gmail sent, which is what
  5b must write back.
- **A Gmail placement dies with the Gmail copy.** When the reaper drops an
  account's last live copy of a message (a sent or discarded draft, a
  delete-forever, a Trash purge), a placement in that Gmail account's INBOX,
  Sent or Drafts is cleared and the message is judged like any other
  (vanished, or a member elsewhere). Without this, every such message stayed
  in Drafts or INBOX forever: the reaper skips placed messages, and
  `RetireCanonicalPlacements` needs provenance in the label view, which
  never exists.
- **Gmail moves only what Gmail placed.** A folder change from Gmail
  overwrites the placement only when it is empty or is the one the previous
  Gmail folder implied; a move the user made in Mailroom stays.
- **The census** is `mailroom-admin gmail-census` — a CLI, not a JMAP method:
  it is the operator's pre-flight before switching a person's mailbox on, it
  runs for minutes on a large mailbox, and it must run while the sync hold
  stands. It EXAMINEs only All Mail, Spam and Trash, fetches only
  RFC822.SIZE, INTERNALDATE, X-GM-LABELS and (for the dedup preview)
  ENVELOPE, and reports per signal, stating its bound when it samples.

- **A per-account daily byte budget** in the provider profile — Gmail default
  2,000 MB/day, below the 2,500 MB limit, operator-overridable — counted from
  the `BodyBytesFetched` the engine already measures.
- **Full history, newest first.** The first sync starts the cursor near
  UIDNEXT, so new mail flows within minutes; history backfills downward in
  budgeted chunks below an explicit per-mailbox backfill floor (without the
  floor, the gap backfill would treat all of history as gaps and fetch it
  unpaced).
- Progress is messages done out of the server's count, **with an ETA and a
  Stop control**, on the existing sync-jobs surface. Takeout stays the
  recommended path for archives over about 10 GB.
- The connection pool stays small: Gmail allows 15 simultaneous clients per
  account.
- **Report first:** before the first real import, a per-account dry-run
  census (messages, bytes, labels, and the would-be folder and label
  assignment counts per signal).

### 7. Until 5a: connected, but held with sync off

From increment 3 (the connect flow) until this model ships, a connected Gmail
OAuth account is held with sync OFF (ADR-046 §10, "The Gmail sync hold"):
the generic engine would download every label folder with no budget, the
very pattern §6 exists to prevent. `Account/getHealth` reports
`syncHold.code = "gmail_sync_pending"`, and switching sync on is refused.
**5a built the model, the budget and the census, and deliberately left
`oauthmail.GmailSyncReady = false`**: the UNVERIFIED points below are settled
by a live test, and writeback is 5b. The model is exercised in
tests with the hold injected off (`syncrunner.WithSyncHold`); behind every
door, the sync resolver itself refuses a held account
(`syncrunner.ErrSyncHeld`). Flipping the constant is still the one line that
lifts the hold. Gmail writeback has its own hold
(`oauthmail.GmailWritebackReady`, mirrored by `store.GmailWritebackReady`):
while it is false every intent for a Gmail OAuth account is born `suppressed`
whatever its `writeback_enabled` column says, and switching writeback on is
refused. 5b built the writeback (§3a) and left that switch false too.


### 8. Live verification (`mailroom-admin gmail-probe`, v1.107; recorded for v1.108)

The UNVERIFIED points above were settled against a real consumer Gmail account over XOAUTH2. The probe used `--write`, touching only a message and labels it created itself. What it found:

| Question | Finding | Consequence for this model |
|---|---|---|
| CONDSTORE after authentication | advertised; **QRESYNC is not** | §4: MODSEQ change detection is available. Expunges (a message leaving All Mail) are not reported by VANISHED, so they are found by comparing UIDs, as the generic engine already does without QRESYNC. |
| Does adding or removing a label bump the message's MODSEQ and All Mail's HIGHESTMODSEQ? | **yes, both, for add and for remove** | §4: label changes are picked up incrementally with `CHANGEDSINCE`. The periodic full label sweep is a safety net, not the primary path. |
| `STORE +X-GM-LABELS` naming a label that does not exist | **accepted; Gmail creates the label** | §3: writeback can add a label without a prior CREATE. A typo in a label name creates a label, so names come from Mailroom's own label table, never from free text. |
| Name normalisation | **case-insensitive** (a differently cased name is the same label, listed with the first spelling); **`/` is hierarchy** (the parent is listed with `\HasChildren`) | §2: two Mailroom labels that differ only by case must map to one Gmail label, or be refused. A `/` in a Mailroom label name creates a nested Gmail label. |
| `CREATE` | new: OK; existing: `NO [ALREADYEXISTS]` | Treat ALREADYEXISTS as success when the label is the one wanted. |
| `RENAME` of a label on a message | OK; the message's `X-GM-LABELS` shows the new name at once | #37: a rename is one `RENAME`; no per-message work. |
| `DELETE` of a label on a message | OK; **the message survives in All Mail** and no longer carries the label | #37: a delete is one `DELETE`, which never expunges a message. Not measured: a label holding thousands of messages, where Gmail's delete may be slow and asynchronous. |
| `MOVE` to Trash | keeps `X-GM-MSGID`; **while in Trash the message carries no user labels and is not in All Mail**; moving it back restores both | §3 and the reaper: a message vanishing from All Mail into Trash is not a deletion and not a label removal. Sync must not write the label loss back as "the user removed these labels". |
| Sent mail | present in All Mail (5 of 5 sampled) | §1: Sent is covered by All Mail, as assumed. |
| SMTP with a From that is not a configured send-as alias | **Gmail rewrites the From to the account address** | Compose: warn before sending from an identity that Gmail has not verified as send-as, because the recipient will see a different address. |
| "Show in IMAP" | **per system label, and it can be off**: on the first run of a fresh account, LIST showed only INBOX and Important | Before the import starts, Mailroom requires `\All` (and checks `\Trash` and `\Junk`) after authentication. If they are missing, it refuses to start and tells the user exactly which Gmail setting to change. It never syncs an empty view silently. |
| Consumer daily download limit | **not measured**, by design: measuring it means being suspended | §6's 2,500 MB/day budget (verified for Workspace) stands. |

The probe's machine-readable summary is kept with the operator's notes. It contains no message content.

### 9. Going live: sync on (v1.108, #3), then writeback on (v1.108, #3 and #37)

`oauthmail.GmailSyncReady` is `true`. `GmailWritebackReady` (and its mirror in
the store) stays `false` in beta 1 (lifted in §9a), so a Gmail account syncs and is ingest-only: intents
are born suppressed and Account/set refuses `writebackEnabled`. The hold's
machinery stays behind the one switch (`SyncHold`, `ErrSyncHeld`,
`WithSyncHold`), answering "not held" for every account.

- **The Show in IMAP requirement is enforced after authentication on every
  pass.** No `\All` mailbox refuses the pass before anything is fetched. The
  state is a set of codes (`gmail_all_mail_hidden`, blocking;
  `gmail_trash_hidden`, `gmail_spam_hidden`, warnings) in
  `app.account_sync_status.gmail_setup`, rewritten on every pass, so it clears
  by itself once the label is listed. It is reported by `Account/getHealth`
  (`gmailSetup`), the Settings account panel and `gmail-census`. A hidden Trash
  or Spam is a warning because nothing in the model needs the mailbox to exist:
  a message trashed in Gmail then leaves All Mail with nowhere visible to go,
  and is treated as deleted (recoverable, ADR-009), and a restored one returns.
- **A system mailbox that stops being listed is hidden, not deleted.** The
  folder-deletion reconciler (#87) read an unlisted mailbox as a deleted
  folder, which would have dropped its provenance and soft-deleted what lived
  only there because of a settings toggle. It now skips a Gmail account's
  `\All`, `\Junk` and `\Trash` mailboxes.
- **Trash.** Verified behaviour (§8): in Trash a message has no labels and is
  not in All Mail; restoring brings both back. No new mechanism was needed for
  the common case, which the model already handled by construction: labels are
  diffed per physical copy, so a Trash copy's first reading (no baseline)
  removes nothing; the All Mail copy is retired by the reaper's UID comparison
  in the same pass that ingests the Trash copy (phase 2 follows phase 1), so
  the message is never without a live copy; and the restore is a new All Mail
  copy whose first reading re-adds the labels and the INBOX placement. One
  guard was added for the case that is not by construction: a Trash copy that
  was read with labels and is later read without them does not remove them.
  Proven with the fake Gmail modelling §8 exactly, against PostgreSQL.
- **Change detection** is as §4 says: CONDSTORE `CHANGEDSINCE` on All Mail
  carries label changes, there is no QRESYNC so expunges are found by comparing
  UIDs, and the sweep stays as a safety net.
- **Census first.** A Gmail account whose All Mail has never been synced and
  that has no recorded census spends its first pass reading its size (the same
  read-only census as `gmail-census`, sampled above 100,000 messages per
  mailbox, no body) and recording it in `gmail_census`. That pass imports
  nothing; the import starts on the next pass. `Account/getHealth` reports it
  as `gmailImport.census` and Settings shows the count, size and days at the
  budget until the first messages arrive. A census that fails does not block
  the import (the budget still bounds it); the failure is reported.
- **Corrections to this ADR found on the way.** §7 said the hold stays until
  writeback exists; the two switches are siblings, as §3a already said. The
  import progress reported a Gmail account whose mailboxes had never been
  synced as "history complete" (no mailbox had a backfill floor above 1), so
  "fully imported" would have shown between the census and the first import;
  it now requires a floor on every mailbox. The generic engine's expunge
  detection without QRESYNC is the reaper's UID observation, as §8 says;
  Gmail rides it unchanged.

#### 9a. Writeback on

`oauthmail.GmailWritebackReady` and `store.GmailWritebackReady` are `true`. The
opening paragraph of this section describes beta 1, where writeback was still
held; from this change on a Gmail OAuth account follows its own
`writeback_enabled` column. The connect callback still creates it with the
column off, so a person turns **Ingest only** off when they want Mailroom to
write to their Gmail; Account/set accepts that, and intents are born pending.
The hold's machinery (`GmailWritebackHeld`, `gmailWritebackHeldSQL`,
`WritebackHold`, `WithGmailWritebackHold`) stays behind the one switch.

- **Hold-period intents are not replayed.** Rows born `suppressed` while the
  hold stood stay `suppressed`. Nothing promotes them blindly: the drain does
  not claim a suppressed row; `EnqueueIntent`'s upgrade arm needs a new request
  for the same key, and the one caller that makes one (the purge sweep
  re-enqueueing `purge-expunge:<msg>:<acct>`) re-decides eligibility first, and
  the engine asks again at apply (`PurgeExpungeStillEligible`), expunging only
  in Trash; and `writeback-ledger --apply` is an explicit
  operator action that reports first. Only changes made after the person turns
  Ingest only off are written. Proven end to end: a suppressed row beside a new
  one stays suppressed through a live drain, and no command is sent for it.
- **Each op was run against the fake, which models §8**: flags, label add and
  remove, archive (`-X-GM-LABELS (\Inbox)`), move to Inbox, Trash, Spam, not
  Spam and restore from Trash. The negative control is on the wire: the fake
  records every EXPUNGE command with the mailbox that was selected, whether or
  not it removed anything, and the whole-surface test fails on any EXPUNGE that
  did not arrive in Trash or Spam.

#### Label rename and delete (#37)

Two new `writeback_intents.op` values, still free text (no migration):
`label-rename` (payload `label_from`, `label_to`) and `label-delete` (payload
`label`), with no message. They carry the label NAME, never its id, because a
deleted label has no row to look up by the time the intent drains.

- **Enqueue.** Renaming a mirrored Mailroom label (before and after) enqueues one
  `label-rename` per Gmail OAuth account of the user whose writeback is on;
  deleting a mirrored label enqueues one `label-delete` per such account. An
  account with writeback off gets nothing, not a suppressed row: replaying a
  weeks-old rename or delete would act on a label that has since changed meaning
  (`ReplaySuppressedIntents` also leaves these two ops alone). A local-only label
  (area labels, ADR-031) enqueues nothing. Each request has its own idempotency
  key, so A to B then B to C both run.
- **Apply.** `label-rename` is one `RENAME`; `label-delete` is one `DELETE`.
  Neither SELECTs, STOREs, MOVEs or EXPUNGEs, and neither addresses a message,
  because Gmail updates the messages itself and DELETE never deletes one (§8).
  A delete spares the account its per-message `-kw` removals
  (`EmailUpdate.SkipLabelWritebackAccounts`): for a label on thousands of
  messages they would be thousands of STOREs, each behind a rate-limited
  SEARCH, for what Gmail does in one command.
- **Guards, all dead-lettering before a command is sent**, each with a reason the
  person reads in the stuck-changes panel: only a user label (a valid name, not
  a system name in any case, not under `[Gmail]/` or `[Google Mail]/`, no
  wildcard characters, not a mailbox the account lists with a special use, and
  `gmailKindOf` must say label); the label must have no nested labels in
  Gmail's LIST (IMAP RENAME moves inferiors and what DELETE does to them was not
  measured); a RENAME onto a name Gmail already has (`ALREADYEXISTS`) is refused,
  not merged.
- **Already done is done.** `NONEXISTENT` on either command is success: the
  label is already gone (or no message ever carried it, so Gmail never had it).
  A label hidden from IMAP is indistinguishable from an absent one over IMAP, so
  its rename or delete counts as done too; that is a limit, not a decision.
- **Echo suppression.** After a confirmed RENAME or DELETE the account's copies'
  `gm_labels` baselines move too (`RecordGmailLabelRenamed` / `Deleted`);
  otherwise the next reading would report Mailroom's own rename as a label
  change made in Gmail, and a label created again under the old name would be
  stripped from messages. Proven with a negative control.
- **Ordering: a queued label write uses the label's name now.** Intents
  drain in `(created_at, id)` order, so a `+kw` enqueued before a rename
  normally runs first, under the old name, and the rename carries it. But a
  write can be re-pended by a transient failure and run on a later pass, or
  dead-lettered and retried much later, after the rename or delete has reached
  Gmail. Replaying the carried name then re-creates the label the person
  renamed or deleted, and echo suppression hides it from both sides (review
  finding; an earlier draft wrongly called this a one-pass window). So at
  apply time the engine resolves the name (`GmailLabelNameNow`): the carried
  name is followed through every later label rename or delete on the account
  that has been **applied**; the walk stops at the first later one not yet
  applied, because that one runs after the write and carries the label with
  it. An applied delete, or a keyword atom no longer backed by any Mailroom
  label, means the label is gone: an add dead-letters ("no longer exists"), a
  removal is already true. A rename whose target name a later applied op has
  since renamed or deleted is not replayed either
  (`GmailLabelRenameSuperseded`), which covers a dead rename retried from
  Settings → Accounts.
- **Under the instance switch a label delete is not enqueued.** It would be
  born suppressed, and the ledger replay deliberately skips label ops, so
  lifting the switch would leave the label on every message in Gmail. Instead
  the per-message removals go to the ledger as before, and an operator's
  `writeback-ledger --apply` takes the label off each message. A rename made
  under the switch is still not replayed (known limit): Gmail keeps the old
  name until the person renames the label again or renames it in Gmail.

#### Label names (decided)

- **Case.** Gmail's label names are case-insensitive; Mailroom's are not. Two
  Mailroom labels that differ only in case are **refused, not merged**: no
  write is made for either, for message label writes and for rename and delete
  alike, and each dead-letters with a reason naming the clash. Merging looked
  friendlier and is not safe: removing "work" from a message in Mailroom would
  remove the one Gmail label "Work" from it while the Mailroom "Work" label
  still says it is there, and the next reading would put the label back as a
  Gmail change. The check counts the user's labels that have a keyword atom,
  by lower-cased name (`LabelNameFoldCount`), so a label that was never
  mirrored never collides. It counts the atom, not the mirroring switch: a
  label keeps its atom when mirroring is turned off and its adds and removes
  are still written by name (review finding). Gmail
  sync creates a Mailroom label per exact spelling, so a user with a Mailroom
  "work" and a Gmail "Work" lands here too: both stay, neither writes, and
  renaming one resolves it.
- **Slash.** A `/` is Gmail's hierarchy and is **written as it is**. Gmail's own
  nested labels reach Mailroom with their slashes, so refusing slashes would
  stop writing back the labels people already have. The consequences are
  handled where they bite: a rename or delete of a label that Gmail lists
  children under is refused, and a new Mailroom label `a/b` is a nested label
  in Gmail.
- **Create.** `STORE +X-GM-LABELS` still creates a missing label (§8), so names
  come only from Mailroom's own label table. When a STORE does not stick, the
  engine CREATEs and retries once; `ALREADYEXISTS` is treated as success when the
  label is the one wanted.
- **Hidden from IMAP.** If CREATE answers `ALREADYEXISTS` and the retried STORE
  still does not stick, Gmail has the label but will not apply it over IMAP
  ("Show in IMAP" is off for it). That dead-letters at once as a stuck change that
  names the setting, and creates nothing. How real Gmail answers a STORE for a
  hidden label was not measured; the fake models the hardest case (accepted, not
  applied) and the engine is safe in the others (applied; refused).

#### Trash

A message in Trash carries no user labels (§8), so a label add is never sent to
a copy in Trash: the intent dead-letters with "restore the message, then add the
label", and a label removal is applied as done (nothing to remove). This is one
filter in front of the per-copy loop; a message with another copy outside Trash
is written there as usual. It is the write-side twin of the read-side guard
above (a Trash copy read without labels removes none).

#### Send-as warning

Compose warns before Send when the From is not the Gmail account's own address:
"Gmail will send this from <account>, because <alias> is not set up as a 'Send
mail as' address in Gmail" (§8: Gmail rewrites a From it has not verified).
Gmail's verified list is not readable over IMAP or SMTP, so the warning is shown
for **every** different address, with a second sentence saying that if the alias
is set up under Settings, Accounts, Send mail as in Gmail, it can be ignored.
That errs toward warning once too often, not toward a silent rewrite. It is a
visible line above the action row, not behind a toggle, and applies only to a
Gmail OAuth account whose address is known.

#### A message that keeps failing (#228)

Found on the first real import: one message the store could not take (a NUL
byte in its Subject, since dropped by the parser) failed its whole fetch
command on every pass. The cursor stayed put, so each pass fetched the same
history chunk again and failed on the same message, re-downloading the chunk
each time. Within hours the history share of the budget was gone and the
import stopped with no error to show, because nothing was left to spend.

Decided, for every account (generic IMAP too, where the same loop stalled a
mailbox's new mail):

- **A failed message is stepped over, not fatal.** It is recorded
  (`app.ingest_failures`, migration 00110), the rest of the command is
  ingested, and the cursor or backfill floor moves past it. Nothing is
  downloaded twice.
- **Only a refused row is bad mail.** A failure is stepped over only when
  PostgreSQL refused the row's data (SQLSTATE class 22, 23 or 54,
  `store.IsPerMessageIngestError`), or the server sent no body. Everything
  else fails the command and records nothing: fail closed. (An independent
  review found the first draft stepped over the storage-quota pause and any
  unclassified error, which would have set every arriving message aside while
  an account was over quota.)
- **The gap check is the retry.** The stepped-over UID has no provenance below
  the cursor, so `MissingUIDs` lists it and the gap backfill fetches it alone
  (sized and budgeted on Gmail). Not in the same pass that failed it, and not
  within an hour of its last attempt, so three attempts span hours. A mailbox
  whose only gaps are recorded failures is unverified (not reaped, due again)
  but reports no error. The cursor moves past a stepped-over UID only once its
  failure is recorded: a command that dies part-way leaves the cursor short of
  it.
- **Three failed attempts set it aside.** `MissingUIDs` then skips it, and so
  does a range fetch that carries it again. Account health lists set-aside and
  retrying messages, with the reason, and the card says "Needs attention".
  Retry (`Account/retryImportFailures`) puts a set-aside message back with no
  attempts counted and makes its mailbox due for observation, so the next pass
  tries it; Dismiss stops it being shown or retried. Neither touches
  the server or a JMAP object.
- **An outage is not bad mail.** Beyond the classification above, a cancelled
  pass, a failure to record, and a command in which most messages fail (five or
  more, and over half of what it delivered) fail the command as before and
  record nothing. Healthy messages are never set aside because the database
  or blob store was down.
- **A paused import says so.** Account health reports `pausedForBudget` and
  `resumesAt` (the first hour the rolling window has room again) while history
  is incomplete and the share is spent, so it no longer looks idle.

A store without the ledger keeps the old rule (the first failure fails the
command); the engine's tests pin both.

## Consequences

- One download per message, labels that round-trip with Gmail's own apps, and
  writeback that cannot be changed in meaning by a user setting.
- Mailroom carries a fork of its IMAP library until upstream accepts the
  patch, and must re-apply it on every go-imap bump.
- ADR-001 example (a) still describes imports and still holds for any Gmail
  account connected with an app password through the generic path; this ADR
  governs only Gmail OAuth accounts with the `gmail` profile.
- The UNVERIFIED points — MODSEQ on label changes, STORE creating a label, the
  consumer bandwidth figure, labels with "Show in IMAP" off still appearing in
  X-GM-LABELS, Gmail's post-auth CONDSTORE, the exact wire form of system
  labels (atom vs quoted; both are parsed) — are settled with a real account
  before the hold is lifted. 5a's tests run against a scripted fake Gmail
  built from Google's documentation, not against Gmail.

## References

- #3.
- ADR-001 (content-hash identity), ADR-009 (deletion), ADR-028 (ingest-only),
  ADR-030 (threading hints), ADR-031 (area labels local), ADR-046 (OAuth).
- Spec §3 (pinned client library), §4 (Gmail handling), §18.4.
