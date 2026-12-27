<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- Generated from web/src/app/ui/keymap.ts by `npm run gen:shortcuts` in web/. Do not edit by hand. -->
# Keyboard shortcuts

Every shortcut in Mailroom. Press `?` in the app for the same list, in the same four groups.

Shortcuts work when you are not typing in a box. `Ctrl/⌘` means Ctrl on Windows and Linux, and ⌘ on a Mac. A few keys also work in an open [digest](desk-and-areas.md#bundles), and their rows say so.

## Moving around

| Keys | Does |
|---|---|
| `j` / `k` / `↑` / `↓` | Next / previous message (↑ / ↓: in the Inbox and Starred lists; j / k: also in a digest) |
| `Home` / `End` | First / last message (in the Inbox and Starred lists) |
| `PageUp` / `PageDown` | A screenful of messages at a time (in the Inbox and Starred lists) |
| `Enter` / `o` | Open the selected message |
| `u` / `Esc` | Back to the list (Esc also leaves a digest) |
| `g` then `i` / `p` / `n` / `s` / `b` / `e` / `d` / `t` / `a` | Go to Inbox / Important / Needs sorting / Starred / Snoozed / Sent / Drafts / Trash / Archive |
| `g` then `g` | Open the account switcher |
| `g` then `0`–`9` | Show all accounts / only the Nth account |
| `/` | Search |
| `Ctrl/⌘+K` | Command palette |
| `?` | This help |

## Acting on mail

| Keys | Does |
|---|---|
| `e` | Archive (in a digest: the message you are on) |
| `#` | Delete |
| `Shift+J` | Mark as junk (moves it to Junk) |
| `s` | Star / remove the star |
| `p` | Pin / unpin |
| `b` | Snooze (in Snoozed: bring it back) |
| `!` | Mark as important |
| `n` | Mark as not important |
| `m` | Mute / unmute the conversation |
| `Shift+I` / `Shift+U` | Mark read / mark unread (also in a digest) |
| `Shift+E` | Archive all read messages (in a digest) |
| `l` | Label |
| `l` then `1`–`9` | Apply one of the first nine labels shown |
| `-` | Does not need sorting (in Needs sorting) |
| `x` / `Space` | Select / clear (Space: in the Inbox and Starred lists only) |
| `Shift+X` / `Shift+Space` | Select a range from the last message you selected (Space: in the Inbox and Starred lists only) |
| `Shift`+click | Select a range |
| `Ctrl/⌘`+click | Add or remove one message from the selection (in the Inbox and Starred lists) |
| `Ctrl/⌘+Z` | Undo the last thing you did |
| `g` then `u` | Move to the Undo button (its countdown pauses there) |

## Writing

| Keys | Does |
|---|---|
| `c` | Compose |
| `r` | Reply |
| `a` | Reply all |
| `f` | Forward |
| `Shift+F` | Forward as attachment |
| `Ctrl/⌘+Enter` | Send the message you are writing |
| `Ctrl/⌘+Shift+Enter` | Send, and archive the conversation you are replying to or forwarding |

## Inbox

| Keys | Does |
|---|---|
| `1`–`9` | Re-file into the Nth area (in Needs sorting: place it there) |
| `Shift+↑` | Move above the line: this is Important |
| `Shift+↓` | Move below the line: this belongs in the drawer |
| `[` / `]` | Previous / next tab (All, then each area) |
| `←` / `→` | Previous / next tab, while a tab is focused |

## Change a shortcut

This page lists the keys Mailroom comes with. To use your own, go to Settings → **This device** → **Keyboard shortcuts**.

1. Find the command and choose **Change**.
2. Press the key you want: a letter or a symbol, with or without Shift. If you can't use it, Mailroom says why. `Esc` cancels.

**Remove** leaves a command without a key, and **Reset** brings its original key back. Your keys work in every list of mail and on every device you sign in from, and pressing `?` shows them.

Numbers, Enter, the arrow keys, the second key after `g`, and shortcuts with Ctrl or ⌘ can't be changed.

**Use single-key shortcuts** turns every single-letter, number and symbol shortcut off. That helps with speech input, which can set them off by accident.

## Related

- [The Inbox and areas](desk-and-areas.md)
- [Search](search.md)
- [Settings map](settings.md)
