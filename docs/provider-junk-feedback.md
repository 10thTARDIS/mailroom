# Junk feedback to providers: what a move teaches (#315)

**Status:** research note, 2026-12-19. Part of #86; read with ADR-064 (junk learning).

Mailroom tells a provider "this is junk" or "this is not junk" in two ways today:

1. **The move.** Mark as junk is an ordinary move into the account's Junk-role
   mailbox; Not junk is a move to the Inbox. Both are written back like any move
   (on Gmail, into or out of `[Gmail]/Spam`, the `\Junk` mailbox).
2. **The keywords.** A rescue (Not junk) removes `$Junk`/`Junk` from the copy, so the
   next sync does not re-junk it, and adds `$NotJunk` where the mailbox accepts new
   keywords (learned from the writeback session's PERMANENTFLAGS; the first rescue in a
   mailbox Mailroom has never written to sends no `$NotJunk`). A move into Junk
   withdraws a `$NotJunk` left on the copy and deliberately does **not** add `$Junk`
   (`internal/store/junk_verdict.go`: on a placement-only provider a `$Junk` added on
   the way in would ride every later ordinary move back out).

The question for #315 was whether any provider offers a better channel than these.

## Keywords

`$Junk` and `$NotJunk` are registered in IANA's "IMAP and JMAP Keywords" registry
(created by RFC 5788) for common use in both IMAP and JMAP, where they are spelled
`$junk`/`$notjunk`. The pre-RFC draft described them as mutually exclusive. They are
a convention, not a contract: nothing obliges a server to train on them, and several
providers ignore them entirely. Mailroom treats them as a courtesy, never as the signal.

## Per provider

| Provider | Move into Junk | Move out of Junk | Keywords honoured | Mailroom today |
|---|---|---|---|---|
| Gmail (IMAP) | Files the message under Spam. Whether an IMAP move trains Gmail's classifier is **not documented by Google**; community reports conflict, and some say only the web/app "Report spam" trains it | Moves it back; whether that counts as "not spam" is likewise undocumented | Gmail exposes labels, not IMAP keywords, for its verdict; `$Junk`/`$NotJunk` are stored as ordinary keywords | Moves via `[Gmail]/Spam` (the `\Junk` mailbox); syncs All Mail, Spam and Trash only <!-- wording-ok: a provider's own folder or quoted help title --> |
| Microsoft 365 / Outlook.com (IMAP) | Moves to Junk Email. Microsoft documents training through its own "Not junk" / "Report" actions in Outlook; an IMAP move is **not documented** as training | Same: Microsoft advises "It's not junk" over dragging out | Not documented for IMAP | Moves via the Junk Email folder (preset knows both spellings) |
| Fastmail | Moving into the Spam folder does **not** train the personal filter. Fastmail documents dedicated learning folders: a folder set to "learn as spam" (or "as not spam") is scanned daily | Moving out of Spam does not train either | Not used for training | Ordinary moves only; no learning-folder support <!-- wording-ok: a provider's own folder or quoted help title --> |
| Migadu | Judges by placement; Mailroom's measurement found it never tags its verdict with a keyword. Whether a move trains its filter is **not documented** | Not documented | Accepts keywords (so `$NotJunk` is stored) | Ordinary moves; `$NotJunk` on rescue |
| Self-hosted Dovecot + rspamd | With the standard IMAPSieve setup (`report-spam.sieve` on copies into Junk, `report-ham.sieve` on copies out of it), **the move trains rspamd** both ways | Trains as ham, except moves to Trash | Not needed; the move is the signal | Ordinary moves, which this setup learns from |
| Dovecot + SpamAssassin | The same IMAPSieve pattern with `sa-learn` in place of `rspamc` | Same | Same | Same |

"Not documented" means the provider's own documentation, read on the date above, does
not say; community reports were not taken as fact.

## What ADR-064's writeback means per provider

ADR-064 writes junk learning's own placements back like the user's moves, behind its
precision gate. Per provider that means:

- **Self-hosted IMAPSieve setups (rspamd, SpamAssassin):** these will learn from
  Mailroom's learned moves exactly as from the user's own. This is the case the
  ADR's gate exists for: a learned move reaches the filter only after the learner has
  measured itself right on this user's mail, and stops when it no longer is.
- **Fastmail:** nothing learns from a move in either direction, so writeback changes
  what other clients see in Spam and nothing else. <!-- wording-ok: a provider's own folder or quoted help title -->
- **Gmail, Microsoft, Migadu:** undocumented. Treat a learned move as possibly
  training the provider, which the gate already assumes.

## Conclusion

**The move is the signal everywhere we support, with one exception worth a feature:
Fastmail.** There, neither a move nor a keyword trains anything; only its learning
folders do. A per-account option to also copy a junk decision into a user-named
"learn as spam" / "learn as not spam" folder would give Fastmail users, and any <!-- wording-ok: a provider's own folder or quoted help title -->
provider with the same model, a real feedback channel. That is proposed as its own
issue. No provider offers a feedback API usable over IMAP; Gmail's REST API can apply
its `SPAM` label, but Google does not document that as training either, and Mailroom
syncs Gmail over IMAP.

Keep `$NotJunk` on rescue as today: it costs nothing where it is ignored and is the
registered convention where it is not.

## Sources

- IANA, "IMAP and JMAP Keywords" registry; RFC 5788 (and RFC 8621, which updates it).
- Dovecot documentation, "Spam Reporting" and "Replacing antispam plugin with <!-- wording-ok: a provider's own folder or quoted help title -->
  IMAPSieve"; rspamd documentation, "Feedback from users with IMAPSieve".
- Fastmail help, "Improving spam protection" and "Report spam/non-spam". <!-- wording-ok: a provider's own folder or quoted help title -->
- Microsoft support, "Filter junk email and spam in Outlook". <!-- wording-ok: a provider's own folder or quoted help title -->
- Google Gmail API, `users.messages.modify` and the labels guide (the `SPAM` system label).
- Mailroom: `internal/store/junk_verdict.go`, `internal/provider/presets.go`,
  `internal/mailsync/gmail.go`, `packages/client-core/src/junk.ts`.
