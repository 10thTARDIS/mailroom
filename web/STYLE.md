<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# Mailroom web style

Short and factual. It was derived from the Inbox, the reading pane, the sender card
and the composer, then applied to Settings first. The sizes are `rem`, so every
number scales with the five text sizes (`tokens.css`). Colors come from
`tokens.css` only (`npm run check:tokens`); nothing here introduces a token.

## Type scale

Six sizes, no others. The accessibility lane (`SETTINGSSTYLE`, exit 38) measures
every piece of text in Settings against this list.

| Style | Size | Weight | Used for |
| --- | --- | --- | --- |
| Page title | 1.1429rem | 600 | the `h1` in a header bar |
| Section heading | 1.2857rem | 600 | the `h2` of a section |
| Panel title | 1.0714rem | 600 | the `h3` of a panel |
| Group label | 0.9286rem | 600 | a legend, an `h4`, a table column head, a field label |
| Body | 1rem | 400 | everything you read and press |
| Help | 0.8571rem | 400, muted | hints, notes, state lines, scope lines, chips, monospace |

Group labels are sentence case, never upper case, never letter-spaced. Help text
is `--fg-muted`; everything else is `--fg`. Monospace (fingerprints, snippets) is
help-sized.

## Spacing scale

4, 8, 12, 16, 24, 32 px. Nothing else.

- 4: lines of one head (title, description, scope, state); a hint under its control.
- 8: rows inside a group; a label and its control; buttons in a row; inline gaps.
- 12: a panel's head to its controls; padding inside a boxed sub-card.
- 16: panel padding; groups inside a panel; panels in the grid.
- 24: the section's side padding; 32: the gap between columns inside a panel and the
  section's bottom padding.

Radius is `--radius` (8px) for panels, buttons, inputs and sub-cards; chips are
fully round. Borders are 1px: `--border` for structure, `--border-strong` for a
control's edge.

## Buttons

One height (2.5714rem; 44px on a phone), one radius, one padding, a label that
never wraps. An action is a button; a place you go is a link.

| Kind | Class | Use |
| --- | --- | --- |
| Primary | `button button-primary` | the one commit a panel exists for (Save, Create, Approve). At most one per panel. |
| Secondary | `button` | an ordinary action (Add area, Import, Copy). |
| Quiet | `button button-quiet` | actions that repeat down a list or table (Rename, Reset, Cancel). Same shape, lighter border. |
| Danger | `button button-danger` (add `button-quiet` in a list) | anything destructive: Delete, Remove, Revoke. Red text and border; confirm first. |
| Icon | `icon-button` + `aria-label` | a glyph only (move up, move down). Square, same height. |

`.link-button` is the legacy name. Inside Settings it draws as a quiet button; new
code uses `button button-quiet`.

## Link or button

A link goes somewhere: `<a href>` through `SettingsLink` (carries the account
scope, opens in a new tab on request). It is the accent color, underlined, body
size. A button does something: it changes data, opens a dialog, resets a value.
Never an underlined tinted box for an action, never a bordered box for navigation.

## Form controls

- Text input, select, textarea: 1px `--border-strong`, `--radius`, body size,
  same height as a button, so an input and its button on one line align.
- A label is a group label above its control, or the control's own words beside a
  checkbox or radio.
- A control with a button or unit beside it is a `field-inline` row, centered.
- Checkbox and radio are one style: native, 16px, accent-colored, with the words
  beside them and the whole label as the target. A short list of choices sits in
  a row (`choice-row`), a longer one in a column. There are no pill or segmented
  variants.
- Focus is the global ring on every control: 2px `--accent`, 1px offset. Do not remove it.
  The one exception is a heading that takes focus programmatically (a section just
  opened): it is not a control, so it shows a 2px accent underline under its words
  instead of a box.
- On a phone every primary control is at least 44px tall.

## Panels (Settings)

Every panel has the same anatomy, in this order:

1. Title (`h3`, always, a phrase of its own; not the section's name again).
2. Optional one-line description (help text).
3. Scope line: a gray info chip with the word and the sentence beside it (help text).
4. State line: facts in help text; a fact that is a problem is a warning chip.
5. Controls, groups 16px apart, rows inside a group 8px apart.

Padding is 16px. A table or long list takes the whole row (`is-wide`); a panel of
independent groups lays them out in columns (`setting-blocks`); a panel of one
column of prose in a section of one panel is capped (`is-narrow`) rather than
stretched. Nothing in Settings is hidden: no details, tabs, More/Show/Advanced
controls, collapsed rows, or tooltips that hold information.

## Mail server rules and other editors

Anything that edits a list of cards follows the same pieces: an account or group is a
bordered sub-card titled with a group label; each item is a card with its title as a
group label; conditions are rows of selects and inputs at fixed widths so columns
align; Up/Down are quiet buttons and Delete is `button button-quiet button-danger`
at the end of the card's last row; a status, a missing choice and unsaved changes are
chips; a generated script or snippet is a `pre` code block in a sunken box.

## Chips

One shape (fully round, help size, 600), three meanings:

- Info: gray outline. A fact about a thing: scope, "This device", where an entry
  came from (`chip chip-info`).
- Warning: warning colors. Something is wrong or is not doing what it says
  (`chip chip-warn`).
- Changed: selected fill with an accent outline. A control is not at its default;
  its Reset sits beside it (`chip chip-changed`).

A sentence that needs attention is a notice (`banner banner-warn`, `banner-error`):
the same border and radius, body size.
