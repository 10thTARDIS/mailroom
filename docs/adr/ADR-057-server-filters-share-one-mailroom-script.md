# ADR-057: Server filters are a structured list compiled into one Mailroom script, shared with the out-of-office reply

**Status:** Accepted (v1.105; operator decision Q100, 2026-12-04). Amends ADR-034 §1 and §3.

## Context

Spec §5 asks for "a vacation responder / server-side filters written via
ManageSieve". ADR-034 shipped the responder as one script of Mailroom's own,
`mailroom-vacation`. Filter editing (#29) is the other half of that sentence.
Mailroom's own rules run only while Mailroom is syncing. A server filter
runs at delivery, so it keeps working in any other client and while Mailroom is
down.

The provider facts ADR-034 measured still bind:

- **One active script.** No `include`, so two scripts cannot both run.
- **MAXSCRIPTSIZE** is in the tens of kilobytes. The contacts-only reply
  already shrinks its list to fit.
- An account may carry other scripts (active or not) that are **not
  Mailroom's**. ADR-034 never writes, reads, activates or deletes them.

So filters and the reply must live in **one** script, or one of them cannot
run.

## Decision

1. **One script, `mailroom`, holds both.**
   - Mailroom writes, activates and deletes only this script, plus the old
     `mailroom-vacation` while it migrates.
   - The script is rendered from Mailroom's stored state on every change: the
     reply block, then the filter list (§4). It is never patched in place.
   - **Migration.** The first write after upgrade, of either filters or the
     reply, follows ADR-034's install sequence: LISTSCRIPTS, CHECKSCRIPT,
     PUTSCRIPT `mailroom`, LISTSCRIPTS again, SETACTIVE `mailroom`, then
     DELETESCRIPT `mailroom-vacation`, but only when it carries ADR-034's
     recorded SHA-256.
     A `mailroom-vacation` edited outside Mailroom is left in place, inactive,
     and reported. Until that first write, an existing reply keeps running
     untouched.
2. **A structured list, not a Sieve text box.** A filter is:
   - a match: **From**, **To or Cc**, **Subject**, **List-Id** or a named
     header; with *contains*, *is* or *ends with*; all or any of up to 10
     conditions;
   - one or more actions:
     - **Move to folder** (`fileinto`), for an existing folder only;
     - **Mark as read** (`imap4flags` `\Seen`);
     - **Flag** (`\Flagged`);
     - **Stop** (no later filter runs).
   - Every user value is quoted the way `outofoffice.sieveQuote` quotes it
     today. The script is generated, so no user text ever reaches Sieve as
     syntax. Settings can show the generated script read-only.
3. **No action that destroys or sends mail.** `discard`, `reject`/`ereject`
   and `redirect` are not offered.
   - Discard loses mail with no trash and no undo. CLAUDE.md records this
     project's most expensive class of mistake as the change that silently
     does damage.
   - Redirect sends mail through the provider, outside the outbound ledger,
     which is ADR-034's deviation but unbounded.
   - "Move to Trash" stays possible as an ordinary folder move, which the
     user can undo.
4. **The reply is evaluated first.** The reply block comes before the filters
   and never ends in `stop`, so no filter can silence the out-of-office reply.
   Its own refusals (spam headers, lists, `:addresses`) are unchanged.
5. **Refuse rather than displace (unchanged from ADR-034 §2).**
   - If another script is active, saving filters is refused. The refusal names
     that script and saves nothing on the server.
   - Mailroom keeps the list, marked "not on the server", so nothing typed is
     lost. Mailroom never imports, merges or reads the foreign script.
6. **Size is checked before sending.**
   - The rendered script must fit MAXSCRIPTSIZE, with CHECKSCRIPT run before
     PUTSCRIPT.
   - If the reply's contacts list would push it over, the list is cut as
     today, and the cut is shown.
   - If filters alone exceed the limit, saving is refused with the byte
     counts. Filters are never dropped silently.
7. **Drift is shown, never repaired by force (ADR-034 §4, widened).**
   - The stored SHA-256 covers the whole `mailroom` script.
   - `displaced`, `missing` and `modified` are reported for filters exactly as
     they are for the reply.
   - No timer activates a script or changes which filters are live; only a
     Save does. Timers may replace our own active, unmodified script in place
     to refresh the contacts list or take the reply out at its window's end.
   - **The reply's window ending is a timer, too.** When filters remain, it
     replaces Mailroom's script in place (CHECKSCRIPT, PUTSCRIPT, no
     SETACTIVE) only if that script is active and unmodified. Otherwise it
     writes nothing and records what it found. The script's own date guard
     still stops the reply on time (ADR-034 §5). The daily contacts refresh
     likewise leaves the script alone while any filter needs a folder.

8. **Turning everything off restores the previous state.** With no filters and
   no reply, Mailroom runs SETACTIVE "" and DELETESCRIPT `mailroom`. ADR-034
   §3's rule that Mailroom leaves the user's own active script alone carries
   over.
9. **Filters are per account and stored in Mailroom.**
   - They live in `app.server_filters` (one row per filter, in order) with
     `app.server_filter_conditions` and `app.server_filter_actions` beneath it,
     all JSON-free columns, all RLS-forced like every user table. A fourth
     table, `app.server_script`, records what Mailroom last saw of the one
     script (its SHA-256, the old script's SHA-256 until it is deleted, drift
     state), because that state is shared by the reply and the filters.
   - The list is a JMAP object, `ServerFilters`, one per mail account with the
     account's id as its id (as `OutOfOffice` is), so it has a change state
     and every change to the list or to the script's recorded state appends
     one `change_log` row in the same transaction. *Amended at build time:*
     this sentence first said "Filters are not JMAP mail objects, so there is
     no `change_log` row". The API exposes the list through `ServerFilters/get`
     and `/set` with a state string, and the load-bearing invariant covers
     every JMAP-visible object, so the settings-only reading did not hold.
   - A filter's name is stored and shown, and is never rendered into the
     script, not even as a comment.
   - Folders are named by mailbox id and resolved to the server's folder name
     when the script is rendered. Each move also stores the server's folder
     name as of the last save, with no foreign key to the mailbox: a folder
     that is deleted, or renamed since, marks its filter "needs a folder"
     (`needsFolder` in the API); the filter is kept and is not rendered. Saving
     it again re-points it at the folder's current name.
   - When another script is active the list is still saved, marked
     `not_on_server` with the refusal's sentence, so nothing typed is lost
     (§5). Any other failure (invalid, too large, an extension the server
     lacks, unreachable) saves nothing.

## How filters and Mailroom's own sorting meet

A server filter runs first, at delivery. Mail it moves never reaches the
inbox, so Mailroom's rules, learned sorting and the desk see it in the folder
it was moved to and do not file it again. Settings says this next to the list.
Mailroom rules are not copied to the server: they act on areas (labels), which
Sieve cannot see.

## Alternatives considered

- **A raw Sieve text editor.** It is the most capable, but Mailroom could not
  render it alongside the reply without parsing it. It would allow discard and
  redirect, and the user would own syntax errors that stop all filtering at
  delivery. Rejected.
- **Exporting Mailroom rules to Sieve.** Rules act on areas and kinds, which
  have no server-side meaning. A partial export would be a second, divergent
  copy. Rejected.
- **Two scripts with a switch between them.** The reply or the filters would
  be off whenever the other is on. Rejected.
- **Merging with a foreign active script.** This is ADR-034's rejected option,
  for the same reason: it edits somebody else's filters.

## Consequences

- A user with webmail filters active elsewhere cannot save server filters in
  Mailroom until they turn those off, as for the reply.
- The first write after upgrade renames the reply's script. The `sievelive` CI
  job covers:
  - the migration, including an edited `mailroom-vacation` left in place;
  - a filter that moves, marks read, flags and stops;
  - the reply still answering mail that a filter moved;
  - the size refusal.
- The feature matrix row "Server-side Sieve filter editing" moves to shipped
  when beta 4 is released.
