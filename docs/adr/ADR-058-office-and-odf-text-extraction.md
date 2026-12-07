# ADR-058: Office and OpenDocument attachments are previewed as extracted text, by a bounded pure-Go extractor in our own process

**Status:** Accepted (operator plan for v1.107). Extends ADR-027 and ADR-056 (the
quarantine and risky-type gates stay in front), applies ADR-006 (no CGO) and spec
§11 (hostile content). Search is a later increment that reuses the same extractor.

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
- **Nothing new is cached.** The text is computed per request. The plain-text
  preview caches nothing either. `app.attachments.extracted_text_hash` stays
  unwritten until the search increment.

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

Search (a later increment) feeds the same `Result.Text` to the index and writes
`extracted_text_hash`. It must run under the same limits and the same gates; it
must not call `archive/zip` itself.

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
