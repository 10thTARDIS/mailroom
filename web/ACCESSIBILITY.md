# Accessibility — the model this client is built on

Spec §12 lists screen-reader support, keyboard operation and contrast as
requirements. This file records **how** they are met, because most of the answer
is a small number of decisions that are invisible in a diff and easy to undo by
accident. It is the client's half of the accessibility work; the automated checks that
assert it are a separate increment (see the last section).

Everything here is observable in the DOM or in the accessibility tree. Nothing
below is a promise about intent.

## The message list is a grid, and focus lives on the grid

`ui/desk/VirtualList.tsx` renders the Inbox's list and the Starred page's list as
a `role="grid"`:

| element | role | notes |
|---|---|---|
| the list (`ul.desk-list`) | `grid` | `tabIndex=0`, `aria-rowcount`, `aria-multiselectable`, `aria-activedescendant` |
| each item (`li.desk-item`) | `row` | `aria-rowindex` (one-based, into the whole list — not into what is rendered) |
| a message row's three regions | `gridcell` | sender · subject+preview · time and marks |
| an area's label (the All tab only) | `rowheader` | holds an `<h2>` that is a plain label, **not a control**: no button, no `aria-expanded`, nothing folds (v1.105 beta 2). It stays an `<h2>` so a reader can still jump between areas by heading |
| the line, a drawer's label (the All tab only), "show more", a section error, the empty state | one `gridcell` | |

**One grid per tab, with the drawer inside it** (v1.105 beta 2). A tab's list is
the Important mail, then the line, then that area's drawer, all as rows of
the same `role="grid"`: `aria-rowcount` and `aria-rowindex` count straight
through the line, `j`/`k` and the arrow keys cross it, and a drawer's messages are
ordinary message rows (the same names, selection and cursor) that carry only an
`is-quiet` class. The grid sits inside the tab panel below.

**Focus is on the container, with `aria-activedescendant` naming the cursor row —
not a roving `tabIndex`.** The list is virtualised, so a row can unmount while it
holds focus; focus would fall to `<body>`, every key would go quiet, and nothing
on screen would say why. The container is never unmounted by scrolling, so the
only thing that can go stale is an attribute.

That trade has one obligation: **the row `aria-activedescendant` names must be in
the document.** An id resolving to nothing is worse than no attribute — the grid
claims a current row and a screen reader finds none. So the cursor row is
rendered even when the viewport has been scrolled away from it, at its true
offset (`pinnedWindow`, in `core/desk.ts` beside the window arithmetic it
extends, tested there).

The rows' own buttons are `tabIndex={-1}`: the keyboard acts on the cursor row,
and two tab stops per row meant Tab took forty presses to cross a screenful.
A click still focuses them, and the grid takes movement keys from there too.

### A row's name is a sentence

`ui/desk/rowName.ts` builds it, in this order, dropping every clause whose fact
is absent:

> **Unread**, sender, subject, `in <area>`, `<account> account`, `arrived at
> <alias>`, time, `Starred`, `Pinned`, `Came back from a snooze`, `Has an
> attachment`, `An attachment is held`, the sender-warning sentence, `<n>
> messages in this conversation`, `waiting to send`, `Change not yet confirmed by
> the server`

Rules that are easy to break later:

- **Unread is a word.** On screen it is weight plus a dot; neither is audible.
  "Read" is deliberately never said — the absence is the statement.
- **Nothing is carried by color alone.** The account dot, the warning glyph and
  the marks are `role="img"` with labels, and each is also a clause above. The
  row the reading pane is showing carries `aria-current` (an accent bar is not a
  word).
- **Two facts are legitimately absent, not broken.** `senderWarnings` and
  `attachmentScan` are body properties: a row fetched as part of a list does not
  have them, and the mark is not claimed. The Starred page states no area,
  because its query never asked for one.
- The row is the announcement; the cell buttons are secondary. The sender button
  is "Select mail from …", the main button is "Open …" — it used to repeat the
  sender.

### The grid's keyboard

While focus is in the list:

| key | |
|---|---|
| `↑` / `↓`, `j` / `k` | previous / next message (`j`/`k` work from anywhere on the screen) |
| `Home` / `End` | first / last message |
| `PageUp` / `PageDown` | a screenful of rows |
| `Enter`, `o` | open |
| `Space` (`Shift+Space`) | select (extend the range) — `x` still does this too |
| `Shift+↑` / `Shift+↓` | put the message on the other side of the line |

`gridKeyIntent` (`ui/desk/gridKeys.ts`, pure and tested) decides what the grid
claims. It claims **nothing** carrying Ctrl/⌘/Alt, and nothing for `j`/`k` or
Shift+Arrow — those belong to the route's own chain, and the grid calls the
route's cursor mover rather than growing a second one, because with a message
open moving the cursor also moves the reading pane.

**`Tab` is Tab again.** It used to switch Inbox halves while focus was in the
list, which trapped the keyboard in both directions *and* meant Tab could never
reach the controls inside the list — the line's stricter/looser and a drawer's
Archive all were unreachable. The tabs move on their own arrows.

## One live region

`ui/desk/HeaderSentence.tsx` is `role="status" aria-live="polite"`, and it is the
only live region in the Inbox. It already contains every number the rest of the
screen would have announced, so a second region is duplication that interrupts.
Section errors are deliberately **not** `role="alert"`.

The exceptions, all narrow: the shell's offline/error banners, the shell's
pending-approvals banner (an always-present `role="status"` wrapper,
empty while nothing is waiting, so the first request IS announced), and the
selection toolbar's count (`role="status"` — "2 selected", "3 selected"). The
count has a known limit written down beside it: a live region must exist before
its text changes, and the toolbar does not exist until something is selected, so
the *first* selection may not be announced.

Toasts are a `role="status" aria-live="polite"` container; an undo toast's
countdown is `role="timer"` (implicit `aria-live="off"`, so the number ticking
does not re-announce the sentence around it).

## Roles per screen

| screen | |
|---|---|
| rail / bottom bar | `<nav aria-label>` |
| the route | `<main id="messages" tabIndex={-1}>` — the skip link's target, with a visible focus edge |
| reading pane | `<aside aria-label={subject}>` → `complementary` |
| the Inbox's tabs | `role="tablist"` (`aria-label` "Areas") of `role="tab"`: **All**, then one per area in rail order, then **Needs sorting** while it holds mail. One tab stop (roving `tabIndex`), `aria-selected`, `aria-controls` → `#desk-panel`. Left, Right, Home and End move between tabs and **select as they go** (automatic activation), moving focus with the selection; they stop at the ends. Each tab is named explicitly ("Bills, 4 to review") rather than from its name plus a count pill, because the panel and the grid BORROW that name. **The row never wraps** (it scrolls sideways and keeps the selected tab in view); an area with nothing above the line and an empty drawer is `is-dimmed`, drawn in the muted color and italic, and is still a tab. `[` and `]` step to the previous and next tab from anywhere in the Inbox |
| the Inbox's tab panel | `role="tabpanel"` `#desk-panel`, `aria-labelledby` → the selected tab, and holding the grid, which carries the same `aria-labelledby`. **axe has no rule that a tab panel has a name**, so the lane asserts it itself (`tabPanelProblems`, exit 7) and proves it can fail by stripping the label |
| the Starred and follow-up strip | `<nav aria-label="Starred and follow-ups">` of links to the Starred page. It never expands: no button, no `aria-expanded`. The follow-up list itself (a region named "Follow up", each row's action group named by its row) is on the Starred page |
| the line | `role="slider"`, `aria-valuemin=0` / `max=1` / `now`, and an `aria-valuetext` that states the split rather than the number |
| toolbars | `role="toolbar" aria-label`, every button a word, or (when the width is short) an icon whose `aria-label` and `title` are that word. **No toolbar wraps** (v1.105, exit 37 in the lane at 1440, 1024, 768, 390 and 320 px). The reading toolbar's five actions (Archive, Starred, Snooze, Reply, Reply all) are always on the bar, on a phone too, and turn into icons rather than moving into More (the phone row is always icons); More's contents are the same at every width. The Inbox's selection toolbar keeps Archive, Starred and Re-file on the bar with the less common bulk actions in More. The composer's Send row shortens its status and turns its secondary buttons into icons |
| the composer's formatting bar | `role="toolbar"`, **always one row** (v1.105: it never wraps and never scrolls sideways) with **one tab stop** (roving `tabIndex`; Left, Right, Home and End move along what is on the bar *now*: Text style, the controls that fit, More). The editing area is a `role="textbox" aria-multiline` named "Message". **Text style** (font and size together) and **More** are menu buttons (`aria-haspopup="menu"`, `aria-expanded`; Down opens, Escape closes and returns to the button) that open a real `role="menu"` with Up, Down, Home and End: font and size are `menuitemradio`s in two headed groups, the toggles in More (strike, code, subscript, superscript, code block, header row, and any primary control that has moved in) are `menuitemcheckbox`es with `aria-checked`, the rest `menuitem`s; an unavailable one uses `aria-disabled`. When the bar is narrower than its controls, the rightmost primary controls move into More (a measured overflow, `ui/overflow.ts`), at the top, in their order. Primary: Bold, Italic, Underline (`aria-pressed`, and each title lists its shortcut), the two lists, quote, link. More: strikethrough, code, subscript, superscript, picture, Insert table, Clear formatting, then undo, redo, text and highlight color, indent, outdent and code block. The two color items open a named palette row under the bar (`aria-expanded` is not on a menu item: the row is `role="group"`; focus moves into it, the arrow keys step through the named swatches, Escape closes it and returns to More). Indent is Ctrl+] and Outdent Ctrl+[. Tab leaves the body (it does not indent a list item or a paragraph). **Tables (ADR-051 beta 4):** *Insert table* is in More always; the eight table tools (add row above and below, add column left and right, delete row, delete column, *Header row*, delete table) appear in More under a **Table** heading only while the cursor is in a table (v1.105: they used to sit on the bar `aria-disabled` outside one, which is what made the bar thirty controls wide). They are in More, not on the bar, so the bar never changes size under the user and the fixed-size body's layout checks, #83, never see it shift. *Insert table* is `aria-disabled` inside a table (tables stay simple, no table in a cell). *Header row* is a toggle (`aria-pressed`). There is no merge, split or resize control. In the body, the arrow keys move between cells (ProseMirror's own cell navigation: at the edge of a cell's text an arrow crosses into the next cell, and Up and Down move between rows), and **Tab and Shift+Tab leave the editor from every cell**, the last one included: the table extension's own Tab (which adds a row at the last cell) is switched off. A table wider than the body scrolls sideways inside the editing area, which is the focusable scroller; the page does not. The editor is a separate chunk, so the composer shows a polite "Loading the editor…" status until it arrives, and the axe lane waits for the real screen before it measures (ADR-051). **Quoted originals (ADR-051 beta 5):** a reply or forward opens with the original quoted inside the body as ordinary content, a `blockquote` under the attribution paragraph, so a screen reader reads it as a quotation in the editing area and the arrow keys move through it like any text. There is no new control and no live region. Where the quote left something out it says so in plain text inside the quote ("[picture not included]", "[The rest of the original message is not included]"), which is the only way a non-visual reader would learn that a picture or the tail was dropped; a flattened newsletter reads as plain headings, paragraphs and lists in order, and a kept data table keeps its header cells (`th scope="col"`) |
| sender popover | `role="tooltip"` while hovered (the anchor points `aria-describedby` at it), `role="dialog"` once pinned |
| attachment viewer | `role="dialog" aria-modal`, focus trapped, Escape closes and returns focus |
| settings | a place in the content area beside the sidebar, not a dialog and not trapped. `<main id="messages" class="content settings-content">` (the skip link's target, like every other place) holding a `region` named "Settings" with one `<h1>`, a `nav` of sections, an `<h2>` per section and an `<h3>` per second-and-later panel. A **Back to mail** button leads the header; the sidebar marks Settings `aria-current="page"` and nothing else. Nothing is folded: no `<details>`, no `aria-expanded` toggle, no control named More, Show, Advanced or Expand (lane exit 38) |
| search box | the input is an ARIA 1.2 `combobox` that owns its `listbox` of suggestions through `aria-controls`/`aria-activedescendant`; focus never leaves the input, nothing is active until an arrow key, Escape collapses the list and keeps the text |
| search options | an in-page `<form>` named by its `<h2>`, opened by a button with `aria-expanded`/`aria-controls`; not a dialog and not trapped (the results it refines stay usable). Focus goes to its first field on open and back to the button on Escape or Cancel; every control is named by its visible `<label>`; one column at phone width |
| search sort | `role="group"` named "Sort search results" of two buttons with `aria-pressed` |
| key dialogs (Settings › Keys) | `role="dialog" aria-modal`, named by their `<h2>` (`aria-labelledby`), focus trapped, Escape closes and returns focus to the button that opened them. They open over the settings page, so each stops Escape from propagating: the shell's Escape never sees a key the dialog handled |
| revoke key | the confirm button is `aria-disabled`, NOT `disabled`, until a reason is chosen and the fingerprint's last 8 characters are typed: it stays a tab stop, is announced as unavailable, and its `aria-describedby` names what it is waiting for. A click on it while unavailable does nothing |
| key-expiry banner | a `banner-warn` block in the Inbox whose sentence is `role="status"`; "Extend it" and "Dismiss" are word buttons, Dismiss named for the key it dismisses |
| pending-approvals banner | in the shell, over every mail view: a `role="status"` (polite) wrapper that is always rendered and empty while nothing waits; "N actions waiting for your approval" and a word button, "Review", that opens Settings → API keys |
| API key token dialog | a labeled modal (`aria-labelledby` → its heading) that traps Tab and starts on the token field; it has NO close button and ignores Escape and clicks outside, because closing it is when the key is gone for good: only "Done, I've saved the key" closes it. Escape is still stopped there, so it cannot leave Settings behind it |
| approve request | Approve… opens a labeled modal that traps Tab, starts on Cancel, and states in one sentence exactly what approving does; the request's recipients, subject and names are each their own `<bdi dir="auto">`, never loose text, so right-to-left characters in them cannot reorder the page's own words; the server's answer is a `role="status"` line on the card |
| create API key | the Create button is `aria-disabled`, not `disabled`, until the form is complete (and, for send plus delete, until the phrase is typed), described by the sentence saying what it waits for; a click while unavailable sends nothing |
| invitation card | a `<section aria-label>` → `region` named "Calendar invitation: <title>" (or "Canceled event: …", "Reply to an invitation: …"); Accept / Maybe / Decline are a `role="group"` named "Respond to this invitation" of buttons whose `aria-pressed` is the answer the SERVER recorded, after a reload, not the click. The answer is announced by the undo toast, so the card adds no live region |

**The two row layouts share one DOM.** A row is `role="row"` with three
`gridcell`s — sender, subject, marks and time — whichever of `One line` and
`Multi-line` is chosen, and its accessible name is the same sentence from
`ui/desk/rowName.ts` either way. Only CSS grid placement differs: on one line the
three cells are three columns; on three lines the sender and the marks share the
first line and the subject and the snippet take the two below. Nothing appears or
disappears from the accessibility tree, no element changes role, and no mark loses
its label — which is why every assertion in this file holds in both, and why the
lane lints the multi-line Inbox as a screen of its own rather than taking that on
trust.

**The text size is a `role="slider"` with a word for a value.** `aria-valuemin=1`,
`aria-valuemax=5`, `aria-valuenow` the step, and `aria-valuetext` the word
("Smallest", "Small", "Default", "Large", "Largest") — "3 of 5" is not a size.
Arrow keys move one step and clamp at both ends; `Home`/`End` ARE implemented
here, unlike on the line's slider, because the ends of this range really are
"smallest" and "largest". The five words are also buttons with `aria-pressed`,
placed as SIBLINGS of the slider rather than inside it: `slider` supports no
focusable descendants.

**The line's arrows follow ARIA, not the row's layout**: `↑`/`→` = stricter,
because a stricter line is a higher `aria-valuenow`. `Enter` applies a pending
line, `Escape` cancels. `Home`/`End` are deliberately unimplemented — their
slider meaning is "jump to the minimum/maximum", and the ends of this range are
"show everything" and "show nothing".

**The line says what is below it** (v1.105 beta 2): its visible words are "the
line" and a summary, "2 in the drawer · archives after 7 days" on an area's tab
(or "never archives", or with "· auto-archive off" appended) and "37 in the drawers" on All,
where each drawer has its own label ("Promotions drawer · 24 · archives after 30
days"). A drawer is not a disclosure any more, so it has no `aria-expanded`; its
**Archive all** is named for the area ("Archive all in Promotions").

## Focus when a layer takes over

`ui/focusTrap.ts` is the one implementation. `tabTarget` — the wrap decision — is
pure and tested, including the case hand-rolled traps miss: focus on the dialog's
own container, where forward is already right and **backward walks out of the
back of the dialog**.

- **Trapped:** the attachment viewer, the Inbox's confirm dialog, the key dialogs
  in Settings, and the composer when it has the main area or the phone screen.
  Each has something live behind it — the list beside it, or covered opaquely but
  still in the tab order. **Settings is not trapped** (v1.105 beta 4): it sits
  beside the sidebar and under the top bar, which are real and usable, so Tab
  goes where the eye does. It opens on the search field and, on close, hands focus
  back to whatever opened it if that is still in the document, or to the Inbox's
  grid if not.
- **Not trapped:** focused reading. There the stylesheet gives the list
  `display: none`, so it is not in the tab order at all and there is nothing to
  trap focus away from; what *is* still on screen is the rail, the search box and
  the header, and trapping would cut the reader off from all three while claiming
  a modality the pane does not have. What it does instead is move focus into the
  pane when it takes over (an element that becomes `display: none` while focused
  hands focus to `<body>`) and hand it back to the grid when it closes.
- **Escape peels one layer, top-most first.** Each layer stops propagation —
  capture-phase on `window`, or React's `stopPropagation`, which halts the native
  event at the root container before the shell's window listener sees it. The
  menus and the account switcher are peeled in order inside the shell's own
  chain.

## Reaching a toast

`Ctrl/⌘+Z` runs the newest undo offer from wherever focus is. **`g u`** moves
focus to its Undo button instead, for a reader who wants to hear what happened
before deciding — and focusing it pauses the countdown (hover does too). Both are
in the keys sheet; neither is printed on the toast.

## Motion and color

`prefers-reduced-motion: reduce` is answered once, in `styles.css`:
`* { transition: none !important; animation: none !important }`. `!important`
means stylesheet order cannot defeat it. There are two transitions in the whole
tree (the Starred caret, the swipe snap-back), no `@keyframes`, no smooth scrolling,
and nothing calls `Element.animate` or `scrollIntoView`.

Color is never the only carrier — see the row's name above, and `tokens.css`,
which declares its text/background pairs as machine-readable `@contrast`
comments that `scripts/check-tokens.mjs` checks in both themes as part of
`npm run build`. Focus is always a visible edge (a 2px inset outline).

## The phone

Same names, same roles. Both swipe actions have a named button equivalent that
needs no swipe: tapping the sender (or a long press anywhere on the row) selects
it, which docks the selection toolbar at the thumb with **Archive** and
**Starred** as words. Nothing appears on hover over a row, on any width.

## What is CHECKED, and what is not

Everything above is asserted on every push by `scripts/a11y-e2e.sh` (CI job
`accessibility`), against the **real image** serving the **real built client**
over real HTTP, with a real Dovecot mailbox of thirteen messages behind it. The
Inbox it drives has two populated areas, a drawer with a count, an unread row, a
read row, a flagged row, an attachment and a two-message thread — and the lane
**fails if the fixture did not produce that**, because an assertion made against
an empty Inbox is the shape of the mistake this project keeps a rule about.

Two instruments, because one of them cannot see most of this file:

**axe-core** (exact-pinned devDependency; nothing in `src/` imports it) runs over
sixteen surfaces — the day-one setup wizard (`#/setup`), the Inbox's All tab, the
Inbox's **tab row** (v1.105 beta 2), an area's tab showing the line and its drawer,
the Starred page, All mail, Settings,
Settings with a section open, the composer, **the composer reached by reloading its URL** (the warm path once stayed green while a reload hung), the reading pane, the sender popover
pinned, the attachment viewer, focused reading, **the Inbox in the multi-line row
layout**, and **the Inbox at the largest text size** — in **three themes** (light,
dark, and "system" with the OS asking for dark, which is a different code path).
The last two are chosen through the Appearance controls, like the theme, and put
back afterwards so the announcement script still runs on the default layout.
WCAG 2 A + AA violations fail the build, and every run prints its `passes`
denominator so `violations=0` cannot be mistaken for a linter that examined
nothing. `color-contrast-enhanced` (AAA, 7:1)
is measured separately and gated against `scripts/a11y-contrast.allow`, where each
line names an element, the **worst ratio it was measured at**, and why
4.5:1 is the right answer for it.

**Chromium's accessibility tree** — read through puppeteer's snapshot and CDP
`Accessibility.getPartialAXTree`, which is what a screen reader on that platform
consumes — is asserted after each step of the Inbox's core loop: opening the app,
moving between rows, archiving (with `g u`, the Undo button's name, and the
`role="timer"` holding while focused), flagging, crossing the line, the line's
slider and its `aria-valuetext`, moving between tabs, the tab panel's name, the
drawer below the line and `j`/`k` crossing the line inside a tab, and a
fault replacing the header sentence. Each step asserts the computed **role, name,
value and states** of the active row or focused node, plus the text of the live
region — the inputs to any announcement — and the transcript is printed, so the
sentence a reader would be given is in the log rather than behind a boolean.

**Four negative controls run in the same job and must each go red**: a nameless
button must make axe report `button-name`; a glyph-only button losing its
`aria-label` must make the tree check go red; `p.desk-header` losing `role` and
`aria-live` must fail the live-region check; `#desk-grid` losing
`aria-activedescendant` must fail the cursor check. A control that stays green
fails the run, so a green job also says the checks can fail.

**The sender card's Learned sorting section** (and Settings' status block) is
covered by the same lane, in three themes, on three synthetic senders filed
through the real `Email/set` path: the exact sentence the server's answer
produces, the section's name, the trust switch as a named `switch`, the Forget
question opening with focus on **Keep it**, Escape closing only the question
(the card and the message stay, focus returns to Forget), and the status block
read against `LearnedSorting/status`. Six in-run controls (an emptied sentence, a
switch whose label text is removed, a nameless switch added, a pale sentence,
Escape pressed from outside the question, and the status sentence emptied) must
each go red. The card is measured moved out from under the message header: axe
reads the card's lower half as clipped by it (the card is `position: fixed` but a
DOM child of the header) and checked no contrast there at all, a blind spot the
older sender popover still has. The trust switch is exercised on a
*trusted* sender: the server never calls an untrusted sender unverified, so that
is the one state that draws it.

The lane was probed the same way, by deleting `aria-rowindex` from
`ui/desk/VirtualList.tsx` and rebuilding the image: **all thirty-three axe passes
stayed green** and the lane went red on `NOACTIVE move: aria-rowindex went 0 -> 0`.
That is the argument for the second instrument, measured rather than asserted.

### The bounds, in words

- **No screen reader runs.** No runner here is Windows, so NVDA is unavailable and
  JAWS is not licensable in CI; VoiceOver has no automation interface. What is
  asserted is the tree an AT consumes, never an AT's output.
- **Nothing here is evidence about phrasing or verbosity.** Whether a comma is a
  pause, how much of a row is spoken at default verbosity, and whether a polite
  region is read exactly once are the AT's business. The `role="timer"` claim is
  checked structurally (its value holds while the toast is focused), not
  acoustically.
- **`aria-current` is read from the DOM, not the tree.** CDP's `AXPropertyName`
  has no `current`, so Chromium does not expose it as a computed property.
- **The message body is not linted.** It renders in a sandboxed, opaque-origin
  `srcdoc` iframe that axe cannot enter and must not — that document is a
  stranger's HTML, and `scripts/hostile-content-e2e.sh` is what governs it.
- **The attachment viewer's HELD panel is not covered.** It needs a quarantined
  part, which needs a real scanner detection (`scripts/clamav-test.sh`'s
  territory); the fixture cannot produce one cheaply. Named on the lane's final
  line rather than quietly skipped.
- **The phone form is not covered.** The lane runs at one desktop viewport, so
  the swipe equivalents and the bottom bar are asserted by this document and by
  the unit tests, not by the browser.

### What the lane found on its first complete run

Two things, both fixed here, and both worth reading as evidence about what these
instruments can see:

- `--fg-muted` on `--bg-selected` was **4.21:1 in dark — below AA** — on the
  rail's unread count for the mailbox you are in and on the attachment viewer's
  caption for the thumbnail you are on. `scripts/check-tokens.mjs` could not have
  found it: it checks the pairs `tokens.css` declares, and this pair existed only
  because two rules met in the cascade. The pair is now declared (so it is a red
  build in both themes) and the dark value moved to `#1d3450`.
- **`g u` lost the reader's place.** Escape out of the focused undo toast removed
  the focused element, so focus fell to `<body>` — the exact failure this document
  already warns about twice, in the key increment A added for screen-reader users.
  `ui/Toasts.tsx` now hands focus back to where `g u` took it from, or to the grid.

### The DOM ids the lane relies on

| | |
|---|---|
| the Inbox's grid | `#desk-grid` |
| the Starred page's grid | `#tray-grid` |
| a row | `<gridId>-item-<itemKey>`, non-word characters replaced by `-` (`#desk-grid-item-r-01J…` for a message row, `#desk-grid-item-line`, `#desk-grid-item-d-<areaId>`) |
| the Inbox's tabs | `#desk-tab-<id>`: `#desk-tab-all`, `#desk-tab-<areaId>`, `#desk-tab-unsorted`; the row `.desk-tabs` |
| the Inbox's tab panel | `#desk-panel` |
| the Starred strip | `nav.desk-strip`, its follow-up link `a.desk-strip-followup` |
| the line's slider | `#desk-line-slider` |
| the header sentence | `p.desk-header[role=status]` |
| the toast container | `div.toasts[role=status]`, an undo toast's button `.toast-undo .toast-undo-action`, its countdown `.toast-countdown[role=timer]` |
| the sender popover | `#sender-popover-<messageId>` |
| a settings row's body | `#setting-body-<rowId>` |
| the search box | `input.search-input`, its listbox `#search-suggestions`, options `#search-suggestions-<n>`; the options form `#search-options`, its fields `#search-options-<field>` |

## The Settings page (v1.105 beta 4)

Settings is a place in the app, not a dialog and not a card over it. It renders in
the content area, beside the sidebar, the way the inbox does; on a phone the
header's ☰ rail and the bottom bar stay around it. The sidebar marks **Settings**
`aria-current="page"` and marks no folder (the list underneath is not on screen).
The way out is a **Back to mail** button first in the page's header, the sidebar
beside it, and **one Escape** on a laptop or desktop; on a phone Escape goes from a
section to the list of sections and then out. `escapeTarget` is told which layout
it is (`{ phone }`, from the viewport, which `core/` does not read), and leaving
Settings is always a replacement of the route rather than `history.back()`, so it is
never a walk back through the sections opened on the way.

The sections are a `nav` with a group label above each run of links, and the open
section is the link with `aria-current="page"` (and a heavier weight and a leading
bar, so it is not color alone). One `h1` names the page, and each section is one
`h2`. Choosing a section moves focus to its `h2` (`tabIndex=-1`), so a
screen-reader user starts at the top of what they chose; going back to the list on
the narrow layout puts focus on the link for the section just left. While someone is
typing in "Find a setting", the search never steals focus — it narrows the list and
opens the first match instead.

**Nothing is folded away.** Every setting and its explanation is on the page: no
`<details>`, no `aria-expanded` toggle, no "More", "Show more", "Advanced" or tab.
Beta 3's per-row "more" controls are panels of their own; the two halves of Rules and
filters are two headed parts side by side; every area's "Fed by" checkboxes, Add area
and Day-one setup are always shown; each key's history is read as the card appears and
listed under it; a pending approval lists every recipient; the revoked keys and
disconnected apps are headed lists with their counts. The scope words ("login", <!-- wording-ok: the scope key in code, not the word shown -->
"account", "area", "web") print their sentence beside them instead of in a tooltip.
The lane walks every section in a real browser (zero `details`, no `aria-expanded`
without `aria-haspopup`, no control named /more|show|advanced|expand/i, with a planted
one proving the probe can fail), and a source test does the same for every file.

**Mail server rules (v1.105 beta 5).** The second part of the Rules page is one block per mail
account, each a `section` named by its account's heading (`aria-labelledby`), so a
reader with two accounts hears "Main, region" and "Work, region". Every filter is a
`fieldset` whose `legend` is "Filter N: name", with the conditions as a list and the
actions as a nested `fieldset` ("Then") of labeled checkboxes. The condition selects and
text inputs are named by `aria-label` with the filter and condition numbers ("Condition 2
of filter 1: the text"); the header-name field exists only while the condition is
"Another header". Up, Down, Delete, Remove and Add condition carry the filter number in
their names and still contain their visible words ("Up" in "Move filter 2 up"). Up on the
first filter and Down on the last are `disabled`. The status line is `role="status"`,
polite, and a warning is the sentence plus the warn tone, never color alone. A refusal
from Save is `role="alert"` beside the button. The generated script is a `pre` with
`role="region"`, `tabindex="0"` and a name ("The script generated for Main"), so a
keyboard user can scroll it. There is no `<details>`, no disclosure and no "More".
The lane (exit 39) builds a filter through the page, runs axe on it in light, dark and
system dark, checks every control's computed name, that Move ticks Stop, that the script
is on screen and focusable, presses Save and requires an alerted refusal or a saved line,
and strips a control's name to prove the name check can fail. The lane has no ManageSieve
server, so a save that the provider accepts is not exercised there.

**Width.** The open section is a CSS grid of cards,
`repeat(auto-fit, minmax(min(100%, 26rem), 1fr))`, so a wide window shows as many
columns as there are panels and a narrow one shows one; tables take the whole row;
prose is capped at 70 characters inside a card, never on the page. The lane measures
at 1920, 2560, 3440 and 3840 px that the panels span at least 70% of the page and
prints the numbers.

At 899 px and below (the content beside the sidebar is then too narrow for two
columns) the list is the first screen and a section opens on its own with an "All
settings" back button.

The Areas and drawers table is a real `table` with a visually-hidden caption and
column headers. At phone width it becomes a stacked list per area (the headers stay
for the accessibility tree; each cell shows its own column name), and it never
scrolls the page sideways. Every control in a row names the area it belongs to.

The sender card's short actions keep their long names ("Always show images from …")
because a visible word has to be found in the name as a WORD (axe's
label-content-name-mismatch). The card's menus open in flow on a desktop and fixed to
the bottom of the screen on a phone, so none is cut off.

## Offline reading (v1.107, ADR-059)

Two surfaces were added, and both follow rules already in this file.

**The offline banner.** When a load could not reach the server and the page was
restored from this device's saved mail, a `role="status"` banner in the shell reads
"Offline: showing mail saved on this device", beside the existing offline banner and in
the same place. It is a banner, not a toast, so it does not time out and is not a second
live region competing for the one in the header (it appears with the page, and is read
once by being first in the reading order, not announced). It is present exactly while the
page shows saved mail; the lane asserts both that it is there after the offline reload and
that it is absent in the same session online.

**Settings, This device, Offline reading.** A section like the others: an `h2`, one
`fieldset` with a `legend`, and one checkbox whose accessible name is its visible text
("Keep recently read mail on this device for offline reading": the `label` wraps the
input, WCAG 2.5.3). The explanation, the exclusions (encrypted messages, attachments, remote
images), the ranking sentence and the stored-count line are printed in the page, not behind
a disclosure (the Settings nothing-hidden rule). The count line is plain text, not a live
region: it changes as mail arrives, and an announcement per message would be noise.

An encrypted message offline shows a `role="status"` line in place of its body saying it is
not saved on this device, so the pane is never silently empty.

The lane (`scripts/a11y-e2e.sh`) adds this section to the Settings walk (axe, SETTINGSFIT and
SETTINGSSTYLE apply as to every section) and an OFFLINE step: load, open a message, switch
the browser offline, reload, and read the message, the banner and the Inbox's saved rows.
