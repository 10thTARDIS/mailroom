# Wording

How Mailroom writes: in the app, in the docs, and in code comments. Use the fewest words that leave exactly one reading. If a sentence could mean two things, rewrite it; do not just shorten it.

`scripts/wording-check.cjs` checks the rules that a script can check. The rest is review.

## Scope

| Applies to | Notes |
|---|---|
| App text (`web/src/app/locales/*.ts`, server-generated text the user sees) | Every rule, and the length limits |
| User guide, admin docs, API docs, development docs, README files | Every rule except the length limits |
| Code comments | Every rule. Comments explain why the code is the way it is; identifiers are quoted as they are |
| Changelog and release notes | Every rule, plus the release-notes rules in `CLAUDE.md` |

**Historical records are not rewritten:** ADRs, `docs/mailroom-design-review.md`, `docs/mailroom-spec.md`, `docs/client-design-exploration.md`, `docs/search-spike.md` and `docs/production-cutover-runbook.md`. Fix only broken links and status lines in them.

**Identifiers do not change for wording.** API names, JSON properties, database columns, CSS classes and keyboard-shortcut codes (`deskPreferences`, `isInTray`, `lineSide`) are part of the stable API or the code. The glossary governs the words people read, not the names code uses.

## Rules

1. **Lead with the point.** The first sentence says what something is or does. Detail follows only if it is needed.
2. **One term per thing.** Use the term in the [glossary](#glossary) everywhere: app, docs, notices, Undo. Add a new term to the glossary before using it.
3. **Plain words.** App text and the user guide never show internal names, issue numbers or ADR references. Technical terms are fine in admin and developer docs; define each on first use.
4. **Address the reader as "you", in the active voice.** In app text, Mailroom is "Mailroom", never "we".
5. **Be concrete.** Name the action and its result.
   - Yes: "Moves the message to Junk."
   - No: "Handles junk."
6. **Buttons and menu items start with a verb and say what happens.** Use sentence case. Aim for three words or fewer. The confirmation reuses the button's word.
   - Yes: **Archive** → "Archived". **Open example.com anyway**.
   - No: **OK**, **Submit**, **Proceed**.
7. **Errors say what happened, why if known, and what to do next.** Do not blame the reader. No error codes in app text (admin output may show them).
   - Yes: "Couldn't send. Your mail server refused the address. Check it and send again."
   - No: "Error 550."
8. **No filler or hedging.** Cut "simply", "just", "please", "basically", "in order to", "note that", "actually", "very". Use "may" only for permission; otherwise write "can" or "might". In code comments, "actually" may stay where it marks the difference between what is claimed and what happens.
9. **No vague references.** If "this", "it" or "that" could point at two things, name the thing.
10. **"Never" and "always" only when true and tested.** This matters most for privacy and security claims.
11. **Length limits for app text.**
    - A notice (toast) or tooltip: one sentence.
    - A setting's description: two sentences at most.
    - An empty state: one line and one action.
12. **Structure for scanning.** Three or more parallel items become a list; a comparison becomes a table. Keep paragraphs short.
13. **Links describe where they go.** Never "click here" or "this link".
14. **A control's visible label is its accessible name.** See `web/ACCESSIBILITY.md`.
15. **American spelling.** "Color", "organize", "behavior", "canceled", "center", "license" (noun and verb), "dialog".
16. **Numbers.** Write numerals ("3 messages", "after 7 days"). Spell out units ("minutes", not "mins"). Dates and times use the reader's locale.

## Glossary

Use the **Term** column. Words in **Not** are retired from text people read; the reason is in the last column.

### Where mail is

| Term | Meaning | Not | Why |
|---|---|---|---|
| **Inbox** | Mailroom's main view: your mail, sorted into areas. | desk | One name for the place you read mail. |
| **the inbox in your other mail apps** | A provider's own INBOX folder, as other apps show it. | (bare) inbox | Keeps it apart from Mailroom's Inbox. |
| **Bundle** | An area that groups newsletters and similar mail by sender, so you read them in one place. | digest (for the area) | New in 2.2. |
| **Digest** | Reading several of a bundle's messages in one scroll. | | New in 2.2. |
| **Area** | A section of your Inbox, such as Primary, Updates or Promotions. | | Do not explain areas as labels in app text or the user guide. |
| **Label** | A tag on a message. A message can have several. | tag | |
| **Folder** | A folder on your mail provider. | mailbox | |
| **Category** | One of Mailroom's five built-in categories: Personal, Social, Promotional, Notifications and Forums. Each sorts mail by what it is and can feed an area. Areas keep their own names (by default Primary, Updates and Promotions), so a category never shares a name with an area. | category tab, Gmail category; the old category names Primary, Promotions and Updates | Not the Inbox's area tabs, and not Gmail's own categories. The old category names clash with area names: "Promotions is fed by Promotions" names two things. Primary, Promotions and Updates remain right for areas. |
| **Needs sorting** | Mail that no area has claimed yet. | unsorted | |
| **Junk** | Mail you or your provider marked as junk. Show a provider's own folder name as it is (for example Gmail's "Spam"). | spam (in our own wording) | One word for the concept. |
| **Archive**, **Trash** | | | |

### What needs you

| Term | Meaning | Not | Why |
|---|---|---|---|
| **Important** / **Not important** | Mailroom's verdict on a message, learned from what you do. You can change it. | priority, surface, needs you, above / below the line (as a verdict) | One pair of words for one axis. |
| **the line** | The threshold between Important and Not important in an area. | | |
| **the drawer** | Where an area's Not important mail sits, below the line. | | |
| **Auto-archive** | Archiving a drawer's mail after a period you choose. | sweep, sweeping | Internal words. |
| **Archives after 7 days** | How long a drawer waits before auto-archive. | clears after | "Clears" can read as "deletes". |
| **Starred** | Mail you marked to come back to. The **Starred** page lists it, with your follow-ups. | in-tray, tray | Most people read the star as "starred". |
| **Pin** | Highlights a message where it is, so it stands out in any list. It does not remind you or move anything. | | Keeps it distinct from Starred. |
| **Snooze** | Hides a message until a time you choose, then brings it back. | | |
| **Follow-up** | A reminder about a conversation that went quiet. | | |
| **Mute** | New replies in a conversation skip your Inbox. | ignore | |
| **Remind me after** | When a starred message or follow-up reminds you. | nag, nag after | |

### What sorts mail

| Term | Meaning | Not | Why |
|---|---|---|---|
| **Rules** | Rules that run in Mailroom. | filters | Where it runs is the difference. |
| **Mail server rules** | Rules that run on your mail server, even when Mailroom is not open. | server filters, Sieve (in app text) | |
| **Suggested rules** | Rules Mailroom offers from what you do. | | |
| **Learned sorting** | Mailroom placing mail in areas, learned from where you move it. | learned placement | |
| **Day-one setup** | The first sorting of your mail into areas. A message it placed shows **by Day-one setup**. | | |
| **by type** | A reason a message is in an area: Mailroom's built-in sorting by what the mail is (a receipt, a newsletter). | automatically, the desk's plan | Vague; "the desk's plan" was this reason's old wording, not Day-one setup's. |

### Everything else

| Term | Meaning | Not | Why |
|---|---|---|---|
| **message** | One email. | email (as a noun in app text), mail item | "Email" stays as a verb and in "email address". |
| **conversation** | A message and its replies. | thread | |
| **account** | A mail account connected to Mailroom. | mailbox | |
| **Address book** | A collection of contacts on another server that Mailroom syncs with. | CardDAV (except to name the server a provider's help pages describe), collection | New in 2.3. |
| **address** | An address you send from. | identity | |
| **Disposable address** | An address for one shop or site, which you can turn off. | alias, masked email (except as a service's own name) | New in 2.7. |
| **service** | A program elsewhere that makes disposable addresses. | alias provider, integration | |
| **sign in**, **sign out** | | log in, login, log out, logout | |
| **app** | A Mailroom app on a phone or computer. | client (in app text) | |
| **AI help** | Mailroom asking a language model about your mail when you press a button. | AI assistant (that is a tool with a key), T2, LLM | New in 2.4. |
| **language model** | What AI help asks. | LLM, AI (alone), provider (in app text) | |
| **Webhook** | A signed request Mailroom sends to another program when mail arrives or changes. | callback, hook | New in 2.5. |
| **receiver** | The program a webhook sends to. | endpoint, consumer | |
| **AI assistant** | An AI tool connected to Mailroom with a key. | agent, MCP client (in app text) | |

## Using the check

`scripts/wording-check.cjs` reports, per rule, every line that uses a retired term, filler, British spelling or "click here" in app text and the docs in scope. A line that must keep a word (a quotation, a provider's own name for something) carries `wording-ok: <reason>` in a comment on the same line, or the file is listed in `scripts/wording-allow.txt` with a reason.

CI runs the check on every change, and any finding fails the build. Use `--report` locally to see the findings without failing.

```sh
node scripts/wording-check.cjs --self-test   # every rule can fire; exemptions hold
node scripts/wording-check.cjs --report      # per-rule counts and samples
node scripts/wording-check.cjs --verbose     # every finding
```
