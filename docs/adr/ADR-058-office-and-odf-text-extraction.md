# ADR-058: Office and OpenDocument attachments are previewed as extracted text, by a bounded pure-Go extractor in our own process

**Status:** Accepted (operator plan for v1.107). Extends ADR-027 and ADR-056 (the
quarantine and risky-type gates stay in front), applies ADR-006 (no CGO) and spec
§11 (hostile content). Search reuses the same extractor: see section 9, which also
records the one place it deviates from the spec (on by default, operator decision
Q108).

## Context

Preview covers PDF, images and plain text. A Word, Excel, PowerPoint or
OpenDocument attachment has no preview: the only way to read it is to download it
and open it in a desktop application, with the user's own privileges. That is the
attack path the reading pane exists to close (docs/hostile-content.md §2.4).

Rendering such a document faithfully means parsing and laying out attacker-chosen
content. A text preview answers "what does this say" and does not need layout, so
it avoids rendering attacker-controlled layout altogether. It does need a new
untrusted-input parser in our own process, which is why this is an ADR.

## Decision

### 1. What is read

Pure Go, no CGO and no new dependency: `archive/zip` and `encoding/xml`, in
`internal/officetext`. `Extract(r io.ReaderAt, size int64, declaredType, filename string) (Result, error)`
returns text, or a typed `*Refusal`.

| Format | Parts read |
|---|---|
| docx | `word/document.xml`, then `word/footnotes.xml` and `word/endnotes.xml` if present |
| xlsx | `xl/workbook.xml` (sheet names, hidden state), its relationships, `xl/sharedStrings.xml`, each worksheet |
| pptx | `ppt/presentation.xml` and its relationships (slide order), each slide |
| odt, ods, odp | `content.xml` |

Output is text only. Paragraphs and table cells end a line (at most one blank line
is ever kept). A spreadsheet is listed sheet by sheet (`Sheet: name`, with
`(hidden)` where the file says so), one row per line, cells separated by tabs in
their columns, numbers as stored (no number formatting is applied), formulas not
shown. A presentation is `Slide N` headings in presentation order. Tracked-change
deletions, alt text, embedded binary data, formulas and phonetic guides are not
text and are skipped. Characters that can reorder surrounding text (the bidi
embedding, override and isolate controls) and control characters are replaced by
U+FFFD, so the text cannot be made to read differently from how it is stored.

Everything else is ignored, never read: images, embedded objects and OLE
payloads, themes, styles, headers and footers, comments, notes, and every part not
listed above. Macros are covered in section 4.

Out of scope for this increment, by design: legacy binary formats, templates
(`.dotx`, `.ott`), speaker notes, headers and footers, comments, charts.

### 2. Detection: content AND declaration

A document is previewed only when the bytes and the claims agree.

- **From the claims:** the declared media type and the file extension each name a
  format (or none). Both are read. Two supported formats that differ are a
  **mismatch** and are refused. A type that names none (`application/octet-stream`,
  `application/zip`) defers to the extension.
- **From the bytes:** a zip beginning `PK\x03\x04` that has an ODF `mimetype`
  entry, or `[Content_Types].xml` plus exactly one of `word/document.xml`,
  `xl/workbook.xml`, `ppt/presentation.xml`.
- **Refused without parsing:** legacy binary types (`.doc`, `.xls`, `.ppt`,
  `.dot`, `.xlt`, `.pps`, `.pot`, `.xlsb` and their media types) with a *legacy
  format* reason; macro-enabled types (`.docm`, `.xlsm`, `.pptm`, templates and
  add-ins, and any `…macroEnabled…` media type) with a *macros* reason.
- A file that starts with the OLE compound-file magic where a zip package was
  declared is the container Office uses for **password-protected** OOXML (and for
  every legacy format): *encrypted*. A zip entry with the encryption flag, or an
  ODF manifest with `encryption-data`, is *encrypted* too.
- Anything else that is not what it says, including a non-zip, is a *mismatch*.

### 3. Bounds

Every bound is enforced **while reading**, and every one fails **closed** with a
visible reason (`cannot preview: …`). Nothing is ever shortened and presented as
the whole document. Bytes are counted as they are decompressed; a zip header's
claimed size is never trusted (it is only used as an early refusal, and a lying
header is tested).

| Bound | Value | Why |
|---|---|---|
| Attachment (compressed) size | 25 MiB | Equal to the existing image/PDF preview bound (`PREVIEW_MAX_BYTES`) and the usual mail size ceiling, so it is effectively "any attachment"; it is not the protection, the decompression bounds below are. It also bounds what is read into memory from the blob store. |
| Zip entries | 2,000 | A large real package (a deck with media, a workbook with many sheets) has a few hundred. 2,000 leaves headroom and keeps the directory small. Checked from the end-of-central-directory record before the directory is parsed. |
| Central directory size | 256 bytes x entries (512 KB at the default) | A real record is about 90 bytes. `archive/zip` reads directory records until the signature stops matching and allocates one `File` each, whatever count the end record claims, so the directory is bounded first and `archive/zip` is handed a view that ends exactly where the directory is declared to end. The parsed entry count must equal the claimed one. |
| ZIP64 | refused | Nothing under the attachment cap needs it, and every ZIP64 trigger that `archive/zip` honours (count 0xFFFF, size 0xFFFF or 0xFFFFFFFF, offset 0xFFFFFFFF, a locator 20 bytes before the end record, in the file or in the view) would let it find a different directory from the one the bounds were computed on. All are refused. |
| Decompressed bytes per entry | 16 MiB | A 300-page document's `document.xml` is a few MiB; a large worksheet is tens of MiB, which we decline to preview. Bounds the decoder's working set, since a single text node is buffered whole by `encoding/xml`. |
| Decompressed bytes, whole package | 48 MiB | Three full-size parts; stops a package of many individually-small parts. |
| XML nesting depth | 128 | Real documents nest to a few dozen (nested tables are the deepest case); a flat cap stops a deep-nesting expansion at negligible cost. |
| Extracted text | 1,000,000 characters (runes) | About 200 pages. Charged before each write. This is what bounds shared-string and repeated-row/cell expansion (a short package that expands to a huge output): a repeat is refused up front when it cannot fit in the remaining budget, in O(1), not looped over. |
| Distinct sheet and slide ids | each `r:id` once; no more sheets or slides than the package has parts | A repeated id made the same part be parsed again for every repeat (a measured 8 KB workbook naming one sheet 100,000 times cost 3.2 s of CPU and 774 MiB of allocation). Now refused as `malformed` while the list is read, before any part is parsed. |
| Shared strings | 1,048,576 items, and 16 bytes plus the text of each charged against the 16 MiB entry budget | An empty `<si/>` costs five bytes of XML and a slice slot; 3 million of them (23 KB compressed) once built a 172 MiB live table. Over the cap is `tooLarge`. |
| ODS space runs | one space per `text:s` inside a cell, whatever `text:c` says | A cell's text is flattened to one line, so a run collapses to one space anyway; writing the claimed width first let a 37 KB file allocate 2.7 GiB. Outside a cell the run is honoured and charged to the output cap. |
| Wall-clock time | 5 s | Measured parse speed is about 15 MiB/s of XML, so the maximum 48 MiB takes about 3 s on an idle host; 5 s leaves headroom for a loaded one and is short enough that a stall is not a denial of service. Checked on every read and in the repeat loops. |
| Concurrent extractions | 4, and a 10 s wait for a slot | Memory is bounded per extraction; this bounds the sum. The slot is taken **before** the raw message is read and the part decoded (that is the other large allocation), and the wait is bounded by its own 10 s timeout because the server sets no per-request deadline. A request that cannot get a slot is answered with the `busy` result, not an error. |

The web client additionally shows at most 200,000 characters and says so when it
has cut the text, as for plain text today.

### 4. What is never done

- **Nothing is written to disk.** There is no temporary file and no extraction
  directory. An entry name is only ever compared against the parts we look for,
  never used as a path; a name with `..`, a leading `/`, a backslash, a NUL or a
  drive prefix is ignored and cannot stand in for a real part.
- **No external entities, no DTDs.** `encoding/xml` has no DTD machinery: it
  never fetches a DTD or an external entity, and with its `Entity` table left nil
  it treats an undeclared entity as a syntax error rather than expanding it. We
  go further: a `<!DOCTYPE>` (which arrives as a directive token) is refused
  outright, so nothing declared in one is ever interpreted. Charset readers are
  not installed, so a non-UTF-8 declaration is an error.
- **Macros and embedded objects are never executed or extracted, and a
  macro-enabled document is refused, not stripped.** A package is refused when any
  entry is `vbaProject.bin`, a macro sheet (`macrosheets/`), or, for ODF, under
  `Basic/` or `Scripts/`; when `[Content_Types].xml` declares a macro-enabled part or a
  `vbaProject` content type or part name (a `.docm` renamed `.docx`); when any
  `.rels` part has a relationship whose type ends in `/vbaProject`, whatever the
  target entry is called; or when its type or extension says so. Stripping
  would mean writing a modified document, which is a promise we cannot keep.
- Hyperlinks, relationships with an external target, and embedded OLE payloads
  are never followed or opened.

### 5. Where it runs, and why no sandbox

In the API process, with the bounds above as the protection.

The reasons that is acceptable: the parsers are the Go standard library's (memory
safe; the failure mode of a bug is a panic, which `Extract` recovers and turns
into a *malformed* refusal, not code execution); the input is bounded in size,
entries, depth, output, time and concurrency, so the worst case is a refused
document, not exhaustion; there is no native code (ADR-006); nothing is written
or fetched; and the output is text we built, not the attachment. Compare the PDF
path, which hands the bytes to the browser's own engine.

What it does not protect against, said plainly: a vulnerability in
`archive/zip`, `compress/flate` or `encoding/xml` would be in our process. They
are heavily used and the project already depends on them; `govulncheck` is in CI.
If the extractor ever grows a non-standard-library dependency, a native library,
or is asked to read more formats, it needs to move out of process first. That is
a reason to revisit this ADR, not a reason to add a sandbox now.

### 6. How it is served

As **data in a JMAP response**, not through the inline preview route:

- A new method, `Blob/previewText` (`urn:ietf:params:jmap:mail`, session-only: not
  offered to API keys), takes a part `blobId` and returns either
  `{available: true, format, text, characters}` or
  `{available: false, refusal: {reason, message}}`. A refusal is a normal result;
  a method error is for a wrong request (not yours, not found).
- The text is **our output**, not the attachment's bytes. The route that serves
  attachment bytes inline (`/jmap/preview`) is unchanged and still serves only
  `application/pdf`; this opens no new door for attachment bytes
  (docs/hostile-content.md §2.4 still counts two, plus the PDF route).
- The client renders the text as **text nodes** in a `<pre>`, under a fixed note:
  "Text only: formatting, images and embedded objects are not shown."
- **Authorization** is the download route's: the account is the caller's, the blob
  is resolved in a `UserTx` under RLS, and a blob that is not the caller's is
  `notFound`, indistinguishable from one that does not exist.
- **Order is the control.** Old mail is re-scanned (ADR-056), then the
  **quarantine gate** reads the verdict (ADR-027 §8); then the **risky-type
  check** (ADR-056) runs; only then are the bytes given to the extractor. A held,
  flagged or unreadable attachment is never extracted, and a program, script or
  disguised file is never opened by the extractor. An unattached upload and an
  attachment with no scan row yet (mail ingested before the projection existed)
  follow ADR-027's coverage policy exactly as a download does: no row is not a
  block, and `attachment-report` measures that gap. A part of an encrypted
  (decrypted-on-demand) message is not offered.
- **Nothing new is cached by the preview.** The text is computed per request. The
  plain-text preview caches nothing either. Search stores its own copy; see section 9.

### 7. Refusal reasons

| Code | Wording shown | When |
|---|---|---|
| `tooLarge` | Can't preview: this document is too large to preview safely. | an attachment, entry or package size cap |
| `tooManyEntries` | Can't preview: this document is made of too many parts. | entry count or directory size |
| `tooDeep` | Can't preview: this document is nested too deeply. | XML depth |
| `tooLong` | Can't preview: this document has too much text to preview. | output cap |
| `timeout` | Can't preview: reading this document took too long. | wall-clock |
| `macroEnabled` | Can't preview: this document contains macros. | declared or found |
| `legacyFormat` | Can't preview: this is an older binary Office format. Download it to open it. | .doc/.xls/.ppt and kin |
| `encrypted` | Can't preview: this document is password-protected. | OLE container, encrypted entry, ODF encryption |
| `typeMismatch` | Can't preview: this file is not the kind of document its name says it is. | claims and bytes disagree |
| `malformed` | Can't preview: this document is damaged or not valid. | bad zip or XML, a DTD, ZIP64, an unknown charset |
| `unsupported` | Can't preview: this kind of document is not supported. | not one of the six |
| `quarantined` | Can't preview: this attachment is held. Release it first to preview it. | the gate |
| `risky` | Can't preview: this file looks like a program or is not what its name says it is. | ADR-056 |
| `unavailable` | Can't preview: this attachment is part of an encrypted message. Download it to open it. | decrypted message part |
| `busy` | Can't preview: Mailroom is busy previewing other documents; try again in a moment. | no extraction slot within 10 s |

### 8. One extractor, two consumers

Search feeds the same `Result.Text` to the index and writes
`extracted_text_hash` (section 9). It runs under the same limits and the same
gates; it does not call `archive/zip` itself.

### 9. Search (amendment, operator decision Q108, 2026-12-07)

**Deviation from the spec, stated plainly.** Spec §7 says attachment text is
indexed "opt-in, size-capped", and §5 says its extraction is "async and
rate-limited". The size cap and the rate limit stand. Q108 turns *opt-in* into
**on by default, including mail that was stored before the feature existed**, with
a per-user switch (Settings → Privacy and security → Search, "Search inside
attachments") that turns it off. This section is the ADR the spec's rule requires
for that deviation.

**9.1 Where the text is stored, and why.** The text is stored, sealed, in a new
table, `app.attachment_text` (migration 00106), and is also in the search index.
Index-only was the first choice and does not work, for a reason about the indexer
and not about the extractor: the index **replaces a message's whole document**
every time anything about the message changes (a read flag is enough), so the
words have to be somewhere the indexer can fetch them again. Extracting on every
re-index is a document parse per flag change; and rebuilding the index
(schema bumps, a lost index directory) would mean repeating the whole multi-hour
backfill. So the text lives in the database, the index is still a disposable cache,
and a rebuild reads the text back instead of re-extracting it.

The choice between an encrypted blob and a database row came down to what each
costs to get wrong. The blob store is content-addressed and reference-guarded
(`blobreclaim.go`): five call sites reclaim blobs when a message is purged,
collapsed, or an account is deleted, each from a hash it already holds, so a text
blob would have needed a sixth referent in the guard and a change to every
caller's reclaim list, and a missed one leaves an orphaned file nobody counts. A
row in a table that cascades from `app.attachments` and `app.messages` cannot be
orphaned by any of them. The row is sealed (XChaCha20-Poly1305 under the user's
mail key, the key scheme id as the envelope's key id, user id and attachment id as
associated data, compressed first), so the
database does not hold the words in the clear. (The index does, as it does for
bodies, and the existing at-rest-encryption requirement on the index volume
covers it.)

`app.attachments.extracted_text_hash` is the SHA-256 of the extracted text. It is
**not** a blob reference and `blobreclaim.go`'s attachments clause stays unarmed:
the text is not a blob.

**9.2 What is read.** The same extractor under the same limits (section 3), with
no search-specific raising of `officetext.Limits`: a document over the 1,000,000
character output cap is refused as `tooLong`, recorded, counted, and **not
searched**, rather than indexed in part and presented as the whole. In the index
the text is further bounded at 1 MiB a document and 2 MiB a message, so that
a mailbox of large spreadsheets cannot grow the index without limit; for Latin
text that is at least the extractor's cap, for CJK text it clips at about a third
of a million characters, which is the one place a document can be indexed in part
(the report counts the attachments the cap clips, so the bound is reported).
**Hidden spreadsheet sheets are indexed** (the preview labels them "(hidden)"; a
search should find a word wherever it is in the file). Held, unknown, risky and
macro-enabled files, and every part of an encrypted message, are never extracted.

**9.3 One gate, two callers.** The order in section 6 is now one function,
`attachtext.Gate.Run`, which `Blob/previewText` and the search worker both call:
decrypted part, re-scan of old mail, the quarantine gate, an extraction slot (taken
before the bytes are read), the risky-type check, then the extractor. A worker has
no request context to remember the list for it, which is the reason it is in one
place. The extraction slots are the same four the previews use, so a burst of
either cannot hold more than four decoders in memory in total.

The worker adds one check the preview cannot make: **the message is encrypted**
(an RFC 3156 `multipart/encrypted`, a bare OpenPGP part, S/MIME enveloped data
anywhere in its structure), in which case every part is refused as `unavailable`
before any gate or the extractor sees it (ADR-037: decrypted content is never
persisted, and the index is a persistence). The check is deliberately broad: it
costs an unsearchable file when it is wrong in one direction, and a decrypted
document in a store when it is wrong in the other.

**9.4 The job, and its throttle.** Two durable job kinds (both in
`jobPayloadKeys`: a message id, and nothing):

| Kind | Payload | Queued by | Does |
|---|---|---|---|
| `attachment_extract` | `message_id` | ingest, in the arrival transaction, for a message with a part whose declared type or name could be Office/ODF; not for imported archives | one message's pending parts |
| `attachment_backfill` | none | boot (per user), and switching the setting on | a tick of the rate-limited stream |

A backfill tick visits at most **10 messages**, newest first by received time, for
at most **20 seconds** (a real deadline on the tick, not only a check between
messages), and schedules the next tick **one minute** later; it schedules none when
nothing is left or the switch is off, so the chain ends by itself. There is no
cursor: a part leaves the work set when it is visited (the partial index
`attachments_user_text_pending` holds only unvisited candidates), so "what is
left" costs the work left, not the size of the mailbox.

The dispatcher runs one handler at a time and claims every due job in file order,
so the limits that matter are the aggregate ones, and there are three:

- **One tick works at a time, process-wide.** A tick may start only when no other
  ended less than **10 seconds** ago; a tick that finds that put itself off by a
  minute plus up to half a minute of random, without reading anything. So N users'
  ticks due together cost the dispatcher one tick's work and N-1 cheap
  reschedules, not N x 20 s, and a send or snooze due in the same pass waits for at
  most one tick. Boot seeds are spread over the first minute for the same reason.
- **A message is bounded.** One visit (so one `attachment_extract` job) reads at
  most **20 parts** and stops starting new ones after **30 seconds**; the rest
  are left pending, unrecorded, and a backfill tick is queued to take them. A job
  as a whole has a deadline of twice that. A message built of a hundred documents
  is therefore read over several minutes and never holds the dispatcher for one.
- **The extractor is bounded** as before (5 s a document, four slots shared with
  the previews; the worker waits 15 s for one and otherwise gives the message back
  without recording anything against it).

Both numbers of the first kind are constants, not settings: a knob would be a way
to starve the queue sends and snoozes share. A tick that does work can still hold
the dispatcher for its budget (20 s) plus one document (5 s); that, and not the
number of users, is the worst case a send waits.

Every outcome is **recorded per attachment** (`text_state`: `extracted`,
`refused` with a `text_reason`, or `failed`), so a refusal is neither retried for
ever nor invisible. A recorded state is final, with two exceptions that follow the user's own
decisions about the file: **releasing** a held attachment clears its refusal and queues
its message in the release's transaction (only while the setting is on), and
**holding** a part that was already read (a re-scan that flags it, or a revoked
release) deletes its text, records it as refused because held, and appends the
change row, in the same transaction, so a held file is never searchable. A transient fault (the blob store,
the key) is counted (`text_attempts`), returns an error so the dispatcher backs
off, and becomes `failed` after three. 

**9.5 The change log.** Storing a text appends one Email `updated` row per message
(not per attachment) in the same transaction as the write and `extracted_text_hash`;
a refusal appends none, because nothing the index holds changed. Switching the
setting off deletes every text and appends one row per message that had one, in the
transaction that flips the switch. The write materialises the preferences row if the user has none (a lock on a
missing row locks nothing) and takes a share lock on it, so a switch-off racing an extraction either commits first (the extraction
writes nothing) or waits (and its purge then deletes what was written).
The purge runs inside the request that flips the switch, so on a very large mailbox that
request takes a few seconds and holds the locks extractions wait on; that is accepted, since
switching search off is rare and nothing else waits on it.

**9.6 The index.** A new analyzed field, `attachtext` (schema version 4), not
stored, so a match in an attachment has no snippet of its own. Free text and
`body:` read it at half a body match's weight (subject 3, participants 2, body 1,
attachment 0.5), so on a comparable match it ranks below; a new `attachment:`
operator reads it alone. (A weight is a prior, not an ordering: BM25's length
normalisation still applies inside each field, so a short attachment can outscore
a long mail body that mentions the word once. The ranking test equalises the
lengths to isolate the weights, on the real engine.) Schema 4 is rebuilt
the usual way. While a user's index is still on schema 3, free text and `body:`
are answered without the new branch (`ExpandFor`) and only `attachment:` answers
`ErrIndexUpgrading`, so nothing that worked stops working during the upgrade.

**9.7 Report first.** `mailroom-admin attachment-text-report --user-id` is
read-only and prints eligible attachments by format, extracted, refused by reason,
pending and failed, the backfill's position and rate, and the time left at that
rate. Counts and format names only. Settings shows the same progress in words.

**9.8 What would be observed if this were broken.** A feature that "ran and
changed nothing" is the failure the project has paid for before, so each claim has
an observable: a held, risky, macro or encrypted attachment leaves the extractor's
call counter at zero beside a control that moves it; a stored text without its
change row, or the reverse, fails the same-transaction test; the ranking test is
built so that a tie would put the attachment first; switching off leaves no row
and no hit; and the report's pending count falls as ticks run.

## Consequences

- Office and ODF attachments become readable in the viewer without leaving
  Mailroom, and without a layout engine.
- A new untrusted-input parser runs in the API process; section 5 states the
  trade. Its tests include a negative control for every bound (the same document
  without the hostile part extracts), and each bound was probed by removing it and
  watching its test fail.
- A reader sees text, not the document: no images, no formatting, no
  formulas, no number formats. The viewer says so.
- Large spreadsheets (a worksheet over 16 MiB decompressed, or over a million
  characters of text) are refused with a reason rather than shortened.
- A macro-enabled document is refused even though its text would be harmless to
  read, because "refused, not stripped" is the only rule that cannot be wrong.

## References

ADR-006 (no CGO), ADR-027 (attachment scanning, the quarantine), ADR-056 (old
attachments and risky types), spec §3, §11, docs/hostile-content.md §2.4,
Forgejo/GitHub issue #21.
