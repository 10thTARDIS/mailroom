# ADR-051: The compose editor moves to Tiptap (ProseMirror), with rich paste parsed into its schema

**Status:** Accepted (v1.101.0; #82, #83). Amends ADR-015, which it partly
supersedes (§4). The operator's decisions (2026-11-06): Tiptap 3 (§1), and paste
keeps formatting, with Mod-Shift-V for plain text (§4). Amended 2026-12-22 (§8,
#456): replies and forwards no longer rebuild the original; it goes out as it
arrived, and "Forward as attachment" is added.

## Context

The composer's rich-text editor is a dependency-free `contentEditable` with an
`execCommand` toolbar (`web/src/app/ui/Compose.tsx`). It offers bold, italic,
underline, two kinds of list, links and inline pictures. #82 asks for a full
mail-editor toolset:

- fonts, font size, text colour, highlight colour;
- strike-through, subscript, superscript;
- nested lists with indent and outdent, paragraph indentation;
- block quotes, inline code, code blocks;
- tables;
- undo and redo.

`execCommand` is deprecated, has no table support, and its undo stack breaks as
soon as the page changes the DOM itself. The operator chose (2026-11-04, on #82)
to move to a maintained editor library, provided security is kept. The conditions
are recorded on #82:

- the server stays the trust boundary;
- paste is sanitised in the editor;
- no CSP relaxation;
- no remote loading or telemetry;
- an AGPL-compatible supply chain;
- links and pictures follow today's rules;
- the editor is accessible;
- the output is mail-client HTML.

Two existing facts frame the choice:

1. **The shell's CSP** (`cmd/mailroom/main.go`, `appCSP`) is strict for scripts
   (`script-src 'self'` plus one pinned hash: no inline script and no `eval`) but
   already permits inline styles (`style-src 'self' 'unsafe-inline'`), because
   rendered mail needs them. An editor that injects a `<style>` element or sets
   `style` attributes therefore needs no policy change. One that needs `eval`,
   `new Function` or an inline script is excluded.
2. **ADR-015** makes the compose editor the one allowed `innerHTML` site. It holds
   only because of three facts:
   - the editor is seeded with an escaped plain-text reply quote, never the
     parent's HTML;
   - it reads back only the user's own content;
   - paste is plain text only, "deferred behind a client sanitizer".

## Decision

### 1. Tiptap 3, open-source packages only

The editor is **Tiptap 3** (`@tiptap/*`, MIT), on ProseMirror (MIT). We use only
its open-source packages:

- `@tiptap/core`, `@tiptap/pm`, `@tiptap/react` and `@tiptap/starter-kit`;
- `@tiptap/extension-table` (TableKit);
- `@tiptap/extension-text-style` (text style, colour, font family, font size and
  background colour);
- `@tiptap/extension-highlight`, `@tiptap/extension-subscript`,
  `@tiptap/extension-superscript`, `@tiptap/extension-image`,
  `@tiptap/extension-text-align` and `@tiptap/extension-file-handler`.

Paragraph indentation has no official extension, so it is a small extension of
our own in `web/src/app/ui/editor/`.

Why it wins (survey of 2026-11-06, against the #82 conditions):

| | Tiptap 3 | Lexical | ProseMirror directly | TinyMCE 8 / CKEditor 5 | Quill 2 |
|---|---|---|---|---|---|
| Licence of everything used | MIT | MIT | MIT | GPL-2.0-or-later (compatible) | BSD-3 |
| Script CSP (no eval/inline) | yes | yes | yes | yes | yes (ESM build) |
| Network calls / telemetry | none found | none | none | local licence check; CKEditor shows a mandatory logo | none |
| Pasted HTML parsed into a schema | yes, in an inert document | yes | yes | yes | yes |
| Every #82 feature, open source | all but paragraph indent | no image node; reading HTML back drops colour, size and font | all, but each written by us | yes | tables experimental |
| Maintenance | very active, SECURITY.md | active, still 0.x, no SECURITY.md found | active, no SECURITY.md | active; many XSS advisories in 2026 | last release 2024-11 |
| Size (gzip, our feature set) | ~150 KB | ~164 KB without images | ≤ Tiptap, not measured | ~330–450 KB | ~60 KB |

- **Lexical:** the second choice. It would cost us an image node and custom
  importers so that replies, drafts and forwards keep their colours and fonts.
- **ProseMirror directly:** the same security base as Tiptap, with every mark,
  node and command written by us.
- **TinyMCE and CKEditor:** heavier, with more advisories. CKEditor's free licence
  also shows a "Powered by" logo.
- **Quill:** unmaintained.

### 2. The security conditions, as enforced rules

- **The server is still the boundary.** Every body the editor produces is sent
  through `SanitizeOutboundHTML` before it is saved or transmitted, exactly as
  today. The editor's schema is a convenience and never the control.
- **No Pro or private-registry package, and a pinned supply chain.**
  - Dependencies are exact versions in `package-lock.json`.
  - A web test lists the `@tiptap/*` and `prosemirror-*` packages the build may
    contain. It fails on any other `@tiptap` package, on any `@tiptap-pro` scope,
    and on a registry other than `registry.npmjs.org` in the lockfile.
  - The minimum version is the first one with every 2026 advisory fixed (3.30.4
    at the time of writing). Renovate or Dependabot keeps it current, and
    `npm audit` is part of the existing dependency checks.
- **No runtime style injection that we don't ship.** `injectCSS: false`. The
  editor's few required rules (ProseMirror's base CSS) come in our own static
  stylesheet. (The policy would allow injection; we turn it off so the styles are
  ours and reviewable.)
- **No eval, no network.** A build check fails if the bundled editor code contains
  `eval(`, `new Function` or `importScripts`. The existing CSP and the
  `connect-src 'self'` policy are the run-time backstop.
- **Links:** the Link extension's `isAllowedUri` permits only `http`, `https` and
  `mailto`. Today's link rules for `rel` and target are applied when sent.
- **Pictures stay attachments.** The image button and pasted or dropped image
  files go through today's upload path and are inserted as `cid:` references.
  Pasted HTML that names a remote `<img src="https://…">` is not hot-linked: the
  image is dropped on paste and the user is told why.
- **Accessibility:**
  - the toolbar is ours: a `role="toolbar"` with named buttons, roving focus and
    keyboard shortcuts listed in their titles;
  - the editing surface carries `aria-label`, `aria-multiline` and the composer's
    label;
  - the existing axe checks run over the composer in light and dark, at desktop
    and phone widths.

### 3. What is sent: mail-client HTML

The editor's `getHTML()` is the source. A small serializer we own turns it into
mail-client HTML before the draft is saved:

- inline styles only, no classes;
- tables with explicit borders and cell padding;
- lists with standard nesting;
- `<span style>` for colour, size and font, with highlight as a
  `background-color`;
- indentation as `margin-left` on block elements.

Its tests, together with the server sanitiser's, run every #82 format through the
full round trip: composer → `SanitizeOutboundHTML` → MIME → the reader's sanitiser
→ the rendered message. Each format must survive each step. Drafts reopen with
their formatting intact, because Tiptap parses inline `color`, `font-size` and
`font-family` back into its marks.

The plain-text toggle keeps working. Rich to plain degrades each format sensibly:
tables become aligned text, quotes get `>`, code is kept verbatim, and lists keep
their markers.

### 4. ADR-015 amended: rich paste, parsed in an inert document

- **Paste becomes rich, safely.** Tiptap parses pasted HTML with ProseMirror's
  `DOMParser` in a document created by `document.implementation.createHTMLDocument`.
  That document is inert: scripts don't run, event handlers don't fire, nothing
  loads. The parser keeps only what the editor's schema defines, so unknown
  elements and attributes, event handlers and disallowed URL schemes are dropped
  before anything reaches the live page.
  - We additionally strip remote images on paste (§2).
  - We keep a "Paste as plain text" shortcut (Mod-Shift-V).
  - A hostile-paste test suite pastes the cases ADR-015 feared (`<img onerror>`,
    `<svg onload>`, `javascript:` and `data:` links, `<iframe>`, `<style>`, form
    controls, CSS `url()` in style attributes) and asserts that nothing executes
    or loads, and that the resulting document holds none of them.
- **Reply quotes stay as today: escaped plain text, never the parent's HTML.**
  Quoting a message with its formatting would be a separate decision.
  *Superseded for HTML originals by §7 (#92).*
- **Compose.tsx no longer uses `innerHTML`.** The editor is seeded through
  `setContent` (a schema parse) and read through `getHTML()` (a serializer).
  ADR-015's exception is retired, and the web build's no-`innerHTML` check applies
  to Compose.tsx like every other file. The check scans our source, not
  `node_modules`; the editor's own internal DOM handling is covered by the
  hostile-paste suite and the server sanitiser, not by that check.

### 5. The composer layout (#83)

The body fills the composer between the fields and the attachment and action bar,
at a fixed size, and scrolls inside itself. The toolbar stays at the top of the
body. The attachment area and Send/Discard stay visible. This holds in rich and
plain mode and at phone width. It lands with the new editor, because both change
the same layout.

### 6. Delivery (operator's choice: betas per step)

1. **Beta 1:** Tiptap with exactly today's features and #83. Nothing is gained or
   lost, so any regression from the switch shows on its own. It includes:
   - the supply-chain, no-eval and hostile-paste tests;
   - the browser CSP check: the composer loaded with a draft holding `style`
     spans raises no CSP violation, verified with a real browser;
   - rich paste, which is part of the change.
2. **Beta 2:** the new formatting: fonts, size, text and highlight colour,
   strike-through, subscript and superscript, quotes, code and code blocks,
   paragraph and list indentation, and undo/redo in the toolbar.
3. **Beta 3:** tables, and the full round-trip suite for every format.

#43, #47 and #35 ride in whichever beta has room.

**As released:** the steps shipped as v1.101.0-beta.1 (step 1), beta.3 (step 2,
alongside format=flowed sending, #93) and beta.4 (step 3), with #43, #47 and the
#35 report in beta.2. #35's display change was measured and not built. Step 4,
formatted quotes (§7, #92), shipped as beta.5.

### 7. Amendment (2026-11-06): replies and forwards quote with formatting (#92)

The operator decided (2026-11-06) that replies and forwards quote the original
with its formatting, in v1.101.0, as its own beta. This retires §4's plain-text
quote rule for originals that have an HTML body.

**The source is never the raw part.** The quote is built from the original's
HTML body value as the JMAP API returns it. That value has already been through
the reader's sanitiser on the server (`bodyValues` in `internal/api/body.go`), so
remote content is parked, active content is gone, and CSS is allowlisted, before
the browser sees any of it. An original with no HTML body keeps today's escaped
plain-text quote. So does a reply written in plain-text mode, and the plain
alternative of every reply is still derived from the editor's document.

**Three layers, each sufficient for its own threat:**

1. **Server, on read:** the reader's sanitiser, as above.
2. **Editor, on seed:** the HTML is parsed into the editor's schema in an inert
   document (§4), so anything the schema does not define is dropped. The beta-1
   image rule and the beta-2 style rules apply unchanged. Specifically for quotes:
   - a parked remote image (`data-mailroom-remote-src`, `data-mailroom-blocked`)
     and an image whose `src` is a Mailroom proxy path are dropped, never revived;
   - an inline `cid:` image is kept only when the original lists that part with a
     blob the reply can carry as its own inline attachment, within the reply's
     attachment limits. Otherwise it is dropped, and the quote says so.
3. **Server, on save and send:** `SanitizeOutboundHTML`, as for every draft.

**Layout tables are not data tables.** Most HTML mail lays itself out with
tables, and the editor would turn each one into a bordered grid. A quoted table
is kept as a table only when it reads as data: no nested table, no
`role="presentation"`, more than one column in some row, and at most 20 columns.
Any other table is flattened, its cells' content kept in order as blocks. The
rule runs on the quote only; pasting keeps §4's behaviour.

**Size.** The quote is cut at a whole top-level block once it passes a fixed
budget of the original's text, a constant in the code, followed by a note that
the rest is not included. The same note appears when the server already
truncated the body value (`isTruncated`). A quote never cuts mid-element, and
the note is our own text, not the original's.

**Encrypted originals** follow the existing quoting rules exactly (ADR-037:
plaintext is never persisted). Formatted quoting adds no path by which a
decrypted body reaches a saved draft that the plain-text quote did not already
have.

**What does not change:** the attribution line, where the quote sits (last,
below the signature), the forward's subject and attachments, and the server's
sanitisation of every saved and sent body.

**Tests:**
- a hostile-original suite: the hostile-paste payloads delivered as received
  messages through the real reader sanitiser, then replied to and forwarded.
  It asserts nothing runs or loads and that the quote and the saved draft hold
  none of them, with a negative control showing the oracle can fail;
- a round trip per supported format: received HTML, then the quote, then a saved
  draft that reopens identically, then the outbound sanitiser;
- layout tables flattened and data tables kept, both with synthetic newsletter-
  shaped fixtures;
- the plain-text fallback, truncation at a block boundary with the note, `cid:`
  kept and dropped, and encrypted originals unchanged.

### 8. Amendment (2026-12-22): a reply or forward never alters the original (#456)

**The operator's decision (2026-12-22):** a reply or a forward must not change the
original on its own, because that can make something be missed or left out. Both a
faithful Forward and a "Forward as attachment" are wanted. This retires §7's quote
rebuild for replies and forwards. §7 stays the rule for nothing else.

**What §7 did, and why it is wrong for this job.** The quote was parsed into the
editor's schema, so:
- every picture loaded from the web was dropped;
- layout tables were flattened;
- styles outside the editor's set were removed;
- the text past a 50,000-character budget was cut.

On commercial mail (bookings, receipts, statements) that leaves bare text. The
outbound sanitizer then also drops every remote `<img>`. Both are reasonable for text
the user writes, and wrong for a message the user is passing on.

**The new rule:**

1. **The editor holds only the user's own text.** The original is not loaded into
   it and cannot be edited there. Below the editor the composer shows the
   original as a read-only preview, rendered exactly as the reader renders it:
   in the sandboxed frame, with remote content blocked as in the reader. The
   composer's preview fetches nothing new.
2. **The server assembles the message, from the original's own bytes.** The
   draft names the original (`quoteOf`: the email id, plus `reply` or `forward`).
   On save and on send, the server builds the body:
   - the user's HTML (outbound-sanitized as today);
   - the attribution line ("On {date}, {name} wrote:" for a reply, the usual
     "Forwarded message" header block for a forward);
   - then the original's HTML part, inside a marked wrapper
     (`<div data-mailroom-original>`, `<blockquote>` for a reply).

   The original never round-trips through the browser. On resume, the client
   splits the draft at the marker: the user's part goes to the editor, and the
   original goes to the preview.
3. **What the original keeps, and what is removed.** The original passes through a
   third sanitizer policy, **forwarded-original**. It is the reader's
   element, attribute and CSS rules, with two differences from outbound:
   - **remote `<img>` sources are kept as written**, so they load in the
     recipient's mail app. Mailroom never fetches them, and the user's own
     privacy does not change. A tracking pixel in the original is kept: it is the
     original sender's, and removing it would be an alteration;
   - **`<style>` blocks and inline styles** pass the reader's CSS allowlist, not
     the editor's narrower one.

   Active content is removed exactly as on the read path: scripts, event
   handlers, `javascript:` and similar schemes, forms, frames, `<base>`, meta
   refresh, and CSS expressions or `url()` other than an `https` image. The
   original's styles are scoped to its wrapper, so they cannot change the user's
   own text. The original's layout cannot leave its wrapper, and the assembled
   message is re-parsed and checked before it is saved or sent. If the original
   cannot be sent exactly, Mailroom asks before sending it as plain text, and
   offers Forward as attachment. **`cid:`
   pictures** are carried as inline parts copied from the original by the
   server, with no client-side byte cap.
4. **No cut.** There is no text or element budget on the original. If the whole
   message would exceed the server's size limit, the send is refused with a
   plain explanation, and "Forward as attachment" is offered instead.
5. **The plain-text alternative** is the user's text, then the original's own
   `text/plain` part when it has one, `>`-quoted for a reply, else the reader's
   text rendering of its HTML.
6. **The user may remove the whole original** ("Remove the original"), an explicit
   choice. They may not edit inside it.
7. **Forward as attachment** attaches the original as `message/rfc822`:
   unchanged, except that a Bcc header (present only on the user's own sent copy)
   is removed, as for any outgoing message. Otherwise the same bytes as View
   source, copied by the server from the original's blob, with the user's text as
   the body.
8. **Encrypted originals** keep ADR-037's rules: a decrypted body is never
   persisted. A reply or forward of an encrypted message keeps today's behavior
   (an escaped plain-text quote, built client-side and never stored decrypted),
   until a decision is made on encrypting the outgoing copy.

**Tests that must exist:**
- An assembly test on the SMTP sink, with a fixture built from nested layout tables,
  remote and `cid:` pictures, a `<style>` block and inline styles: everything arrives
  intact.
- A negative control: a hostile original (script, handlers, a form, an iframe,
  `<base>`, `javascript:` and CSS `expression()`) arrives with all of it removed.
- The resume split.
- Forward as attachment's bytes, byte-identical to the stored blob.

## Consequences

- **Cost:** about 150 KB gzip of editor code. It is loaded only when the composer
  opens (a separate chunk), so the reading views are unaffected.
- **Maintenance:** a fast-moving dependency with occasional core advisories.
  Keeping it current is part of routine dependency maintenance.
- **Vendor risk:** a commercial company could move a feature we use into its paid
  tier. Everything we use is MIT on npm today. If that happened, we would pin the
  last MIT version and could fall back to ProseMirror directly, which Tiptap is
  built on, without changing the stored format, which is HTML.
- **ADR-015** is partly superseded (§4). Its plain-text reply quoting is
  retired for HTML originals by §7; it remains for plain-text originals.

## Alternatives considered

The table in §1, and keeping and extending the `execCommand` editor, which was
rejected on #82: no tables, a deprecated API, and an undo stack that breaks as
soon as the page changes the DOM itself.

## References

#82, #83 · ADR-015, ADR-042 · `cmd/mailroom/main.go` (`appCSP`),
`internal/api/sanitize.go`, `internal/api/sanitize_css.go` · Tiptap docs and
security advisories (GHSA-cp6q-959q-f8rh and others, fixed by 3.30.4+)
