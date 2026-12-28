# ADR-059: Recently read and newly arrived mail is kept on the device for offline reading

**Status:** Accepted (operator decision Q107, 2026-12-07; scope widened the same
day to include new mail, and to rank it). Complements ADR-016 (the service worker
still never caches `/jmap`; this cache is the page's own, in IndexedDB) and rests
on ADR-037 (decrypted content is never persisted).

## Context

The app opens offline, and mail already loaded in an open tab stays readable. But
nothing of the mailbox survives a reload while offline: the service worker caches
the app shell only, and the client's persistent stores (`localStorage`) hold the
offline action queue, the optimistic overlay, preferences and search history, no
mail. The operator's requirement is concrete: receive an email, go offline, and be
able to read it, whether or not it was opened first. After a reload with no
network the user must be able to read what they read recently and what arrived,
and queue actions against it (the existing offline queue already does the
queuing).

Putting mail at rest in a browser is a change in the threat model, so every rule
below is a bound or an exclusion, and each is tested.

## Decision

### 1. Where, and for whom

IndexedDB database `mailroom-offline-v1`, written with the raw API (no
dependency). Two object stores: `meta` (one small row per entry: user, kind, key,
bytes, time, thread, rank) and `data` (the payloads). Eviction and counting read
`meta` only. Every row carries the user it belongs to (the session's username);
reads and writes are per user.

**Never shared between users on one browser profile.** When a session starts, every
row belonging to anyone else is removed; a page restored from the cache for one
user is discarded (and the cache wiped) if a different user turns out to be signed
in.

### 2. What is cached, and what never is

Cached, as the client already holds it:

- **Opened mail** (kind `msg`): the message with its body values (text and HTML
  source, rendered through the same sanitiser on every display, offline included,
  so a sanitiser fix applies to saved mail too), its recipients and its thread.
- **New mail** (kind `new`): the same, for mail that arrived and was prefetched
  (§4).
- **The desk's first screen** (kinds `desk`, `snap`): the sections as loaded, at
  most 100 rows of list properties, the counts, areas, mailboxes, labels,
  identities and desk preferences, and when it was saved.

Never cached:

- **Decrypted PGP content (ADR-037).** One function, `forCache`, is the gate every
  message passes through. An encrypted message is stored as a **stub**: list
  properties, an empty preview, `encrypted: true`, `offlineStub: true`, no body, no
  attachments list, no decryption flags. The reading pane says "This message is
  encrypted. It is not saved on this device, so it cannot be read offline." Desk
  rows are a whitelist of list properties, never "the message minus the body", so
  a body merged into the same store object cannot ride along. **Prefetch asks only
  whether a message is encrypted before fetching anything else**: `Email/get` of
  `encrypted` alone reads the blob and decrypts nothing (internal/api/body.go), and
  the body request is made only for messages that answered no. So prefetching never
  causes the server to decrypt (and audit) a message nobody opened.
- **Attachment bytes**, **remote images**, and anything from a download URL. Only
  JMAP `Email/get` is used. The attachment list (names, sizes) is metadata and is
  kept; opening an attachment offline fails as it always did.
- **Drafts.**

### 3. Budgets, ranking and eviction

Two budgets that cannot evict each other, and one shared byte cap.

| Budget | Bound | Order kept |
| --- | --- | --- |
| Recently opened | last **200** opened | most recently opened first |
| New mail | newest **200** received within **14 days** | rank, then newest received |
| Desk first screen | **100** rows | replaced wholesale each time |
| Everything | **48 MiB** of JSON, one entry at most **4 MiB** | see below |

200 opened is the operator's number. 200 new and 14 days: a second budget so a
flood of newsletters cannot push out what the user deliberately read and reading
cannot starve new mail; two weeks covers a holiday without keeping a month of mail
on a laptop. **48 MiB is a design bound, not a measurement**: 400 messages at about
120 KB each, with typical bodies far smaller; it exists for the pathological ones,
and one entry over 4 MiB (a twelfth of the cap) is not stored at all. Bytes are the
UTF-8 length of the JSON, which tracks the structured-clone size closely enough
for a bound.

**New mail is ranked, using only signals the client already holds** (no
classifier, no server call), lowest number first:

0. a VIP sender, or marked important (`isImportant`)
1. in the tray (starred)
2. above the line in an area (the desk's "needs you" surface sections)
3. Primary kind (a label mapped to the Primary tab)
4. everything else
5. promotions, updates, forums, social (labels mapped to those tabs), or below the
   line (a drawer)

Prefetch fills the budget best rank first, newest first within a rank. When the
budget is full a message is fetched only if it beats the worst entry held (so a
promotion arriving into a budget of better mail is not even requested, and an
important message displaces the lowest-ranked entry). At the byte cap, eviction
drops new mail first (lowest rank, then oldest), then opened mail (oldest), then
desk rows; the snapshot and cursor records are never evicted. The recently-opened
budget ignores rank: anything the user opened is kept by recency.

**VIPs are the user's VIP contacts**, read with `Contact/query` (`isVip: true`) and
`Contact/get` (the same call Settings → Senders uses for "VIPs"), matched to the
sender by address, case-insensitively. They are read when a session starts, re-read
at most every 5 minutes while prefetching, and re-read at once when a contact is
changed on the Contacts page. The read fails open: a server without contacts, a
refusal or no network leaves the previous set (empty at first) and ranking carries on
without VIPs. At most 100 VIP contacts are read (the server's page). **Follow-ups due
are not a signal**: reminders are a separate list, not a property of the message, so
a message that is only a follow-up is ranked as the unremarkable mail it otherwise is.

### 4. Prefetch is polite

Background, after a 3 s start delay, batches of at most 10 messages, at least 2 s
apart. It runs only when the app is online and talking to the server (not when
serving from the cache), `navigator.onLine`, **not when `navigator.connection.saveData`
is set** (it is then not attempted, not merely slowed), and not once the tab has
been hidden for 5 minutes. A transport failure puts the batch back and waits 30 s.
Candidates are unread mail or mail on the desk's first screen or tray, received
within 14 days, not trash, junk, sent or drafts. Nothing older than six months is
ever fetched, so the re-scan-on-open path (ADR-056) is never triggered by
prefetching.

### 5. Clearing

Cleared, for everyone, and **terminal**:

- on **sign-out**: the cache is cleared and the redirect waits for it, bounded;
- when the **session is rejected** (remote revocation from the signed-in devices
  page, or expiry): every 401/403 anywhere in the client sets the connection
  `unauthenticated`, and the mirror clears on that transition, before the redirect
  to sign-in, before anything else. A device that is offline cannot learn it was
  revoked; its cache stays until it is next online or the user signs out or turns
  the switch off (the threat model below says so);
- when the **switch is turned off** (immediately, and writes stop);
- when a **different user** signs in.

Clearing is built so it cannot be raced or stalled:

1. The pending-wipe marker is written and the "whose cache to open offline"
   pointer removed, synchronously, on every path, first.
2. The mirror goes **terminal** before any IndexedDB work: every write path
   (snapshot, opened, prefetch, `/changes` reconciliation, write-through) checks
   it and is a no-op, and the cache layer refuses a write that began before a wipe.
   A snapshot also requires a change cursor.
3. The clear runs outside the queue of cache work, so queued writes cannot delay
   it.
4. The marker is removed only when the clear is known to have committed. If a
   sign-out's clear has not finished in 1.5 s the database is **deleted outright**
   before the browser navigates.
5. **On the next start, if the marker is present, the wipe is finished before
   anything is restored or rendered from the cache.** If it cannot be finished the
   cache is not used.

### 6. Reconciliation

The cache keeps its own `Email` change cursor, taken before any message is cached
(so a change between fetching and noting the cursor cannot be missed). At every
session start and on reconnect after an offline load, before anything is reloaded,
it replays `Email/changes` from it: a destroyed message is removed from the cache
(and from the restored page), a changed one has its keywords, mailboxes and labels
re-read and merged over the stored copy (bodies are kept, since messages are
immutable apart from those). `cannotCalculateChanges` empties the mail, since
mail that cannot be checked is not shown. While online, the existing change loop
writes through to cached copies and removes ones the store drops. A cache with no
cursor is not written to.

### 7. Reading offline

On load, if the server cannot be **reached** (a transport failure, not "it said
no"), the engine restores the store from the cache, marks it, and keeps trying to
reconnect. The page shows the banner "Offline: showing mail saved on this device"
beside the existing offline banner, and the header's "last synced" is the snapshot's
time. Nothing restored has a change cursor, so the change loop does not believe it
has checked anything. Queued actions work through the existing queue against the
restored mail. On reconnect the engine connects, reconciles (§6), applies the result
to what is on screen, and then performs the ordinary start.

**Lists and search (2.5).** A list or a search that the server does not answer, or not within
1.5 seconds, is filled from the cached mail and what the store holds. The filters of the view
are evaluated here. A list that only the server knows, such as an area or a category, stays
an error. A query is read as the server reads it: both
parsers are tested against one file of queries and answers
(`packages/client-core/src/localSearch.cases.json`). The list says that it is from this
device. What only the server can answer (`about:`, `area:`, `account:`, `attachment:`,
`is:vip`, `is:muted`) is named instead of being ignored. The text of an encrypted message is
never searched. The server's answer replaces the list when it arrives.

### 8. Failure modes

- **Quota errors** (`QuotaExceededError`) and any other storage failure: every
  public method of the storage layer resolves, none rejects; the failure is
  recorded and the app works without the cache.
- **Private windows** where IndexedDB is absent or throws on access: the same, and
  Settings says the browser does not allow saving mail here.
- A corrupt or older database is never trusted past a version check; the cache is
  advisory and rebuilt by reading.

### 9. The switch, and the threat model

Settings, This device: "Keep recently read mail on this device for offline
reading", **on by default**, per device (a localStorage flag; it does not sync, since
whether mail may rest on a computer is the owner of that computer's decision). The
page prints the explanation, the exclusions and the ranking sentence, and a line
"N messages stored: X recently opened, Y new. About Z".

**Threat model, stated plainly.** Mail at rest on the device is readable by anyone
who can open the browser profile (another operating-system user with access, a
stolen unlocked or unencrypted disk, malware running as the user). This is
**a deliberate trade for offline reading**, bounded by the budgets above, excluding
anything the server decrypts for the user, and removable at any time. It adds no
new exposure over the browser's own HTTP cache for mail the user has already
viewed, beyond the unopened new-mail budget, which is the point. Sign-out, revocation
(when online), switching off and a different user all remove it; full-disk
encryption remains the recommendation.

### 10. Tests as evidence

`core/offlineMirror.test.ts` runs against a small in-memory IndexedDB
(`core/idbShim.testdata.ts`; `fake-indexeddb` is not a dependency). The headline is
the operator's scenario: mail arrives, is never opened, the network goes, the page
reloads, and it is readable. The plaintext scan has a negative control (it is run
against a cache that did store plaintext), and every clearing trigger is asserted
against a cache that visibly held rows first. The accessibility lane repeats the
scenario in a real browser.

## Consequences

- Mail can now rest in the browser profile. That is the point, and the switch is the
  answer for anyone who does not want it.
- Reading offline shows what was true when it was saved, and says when.
- Encrypted mail is not readable offline; the stub says so.
- A device that is offline when its session is revoked keeps its cache until it is
  next online (or the user clears it).
- The ranking is only as good as the signals the client holds; follow-ups due are
  not among them.
