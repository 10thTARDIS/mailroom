# ADR-065: Bundles and digests

- **Status:** Accepted (2026-12-21, maintainer answers Q141–Q143; one change from the proposal, in section 4).
- **Issue:** #329 (parent #7)
- **Amends:** spec §8 and §17 ("bundling and digest views"), feature matrix §6.
- **Builds on:** ADR-049 (the stored resolved area), ADR-032 (learned placement, and the rule that an inferred placement never overrides an explicit one), #59 (block sender), `internal/kind` (a kind may suggest, never act), #41 (saved searches as Inbox sections, v2.5.0).

## Context

Newsletters are high-volume and low-urgency. Read one at a time, from the same list as personal mail, they cost an open and a back each, and they push personal mail down. #7 asks for "bundling and digest views" without defining either. Each word has two readings that lead to different builds:

- A **bundle** could be a new way to show an area, or a new kind of object next to areas.
- A **digest** could be a reading view (several messages in one scroll), or a scheduled delivery (hold the mail and show it once a day).

Mailroom already has most of the machinery a bundle needs:
- areas, with their own label, their category and label feeds, counts, auto-archive and a stored resolved area (ADR-049);
- the Important / Not important line inside each area;
- the clean-up assistant's sender ranking, keyed on the list key or the From address;
- multi-select with bulk actions.

#41 will add saved searches shown as Inbox sections. A third, separate section model would duplicate both.

The harm to design against is **wanted mail hidden**. A newsletter a person reads, filed somewhere they don't look, is a lost message from their point of view. A newsletter left in the Inbox costs one more archive.

## Decision

### 1. A bundle is an area shown as a bundle (Q141)

A bundle is an ordinary area with `presentation: "bundle"`. Nothing about placement, counts, auto-archive, writeback, `Area/getDesk` or the resolved area changes; only how the area is shown:

- one row per member (sender or list name, unread count, newest subject), not one row per message;
- no Important / Not important line, since a bundle is already the "later" pile;
- bulk actions on a member's row: mark all read, archive all, unsubscribe (the existing confirmed action, #390).

`presentation` is a new Area property, `"list"` (today's default) or `"bundle"`. That's an additive change to `urn:mailroom:desk` (a revision bump, documented in `docs/api/desk.md`). A user can have more than one bundle (for example "Newsletters" and "Shopping"), because each is just an area.

*Rejected:* a separate Bundle object. It would need its own placement, counts, auto-archive and change stream, all of which areas already have.

### 2. Membership is keyed like the clean-up assistant

A member is the message's **list key** (`list_id_key`) when it has one, else its **From address**, lowercased. That's the key the clean-up assistant ranks senders by, so "bundle this sender" from the assistant, from a message and from a suggestion all mean the same thing.

Membership belongs to the bundle's Area object: adding or removing a member appends that Area's change row in the same transaction (as `area_feeds` does), with no new object type. A sender can be a member of at most one bundle.

### 3. Where it sits at ingest

```
block → rules → mute → scoring, categorization → BUNDLE MEMBERSHIP → learned placement → the area's own label
```

- **Block wins.** A blocked sender's mail goes to Junk or Trash, never into a bundle.
- **The user's own rules win.** A rule is more specific than membership, and both are the user's.
- **Membership beats learned placement.** Membership is an explicit choice; learned placement is inferred, and an inferred placement never overrides an explicit one (ADR-032).
- **The mechanism is the bundle area's own label**, written exactly as learned placement writes it (`insertAreaOwnLabel`). The message then resolves to the bundle by label, the stored resolved area stays correct, and writeback needs nothing new.
- **Existing mail** from a new member moves only when the user asks ("Move the 34 earlier messages too?"), with a count first, as block and the clean-up assistant already do.

### 4. Each bundle has its own notification setting (Q142)

Each bundle has a **Notify me** setting:
- **Off by default.** A bundle is where you put mail you've decided can wait, so a new bundle doesn't buzz.
- **On, per bundle,** for someone who wants one bundle (say "Shopping", for delivery notices) to notify as ordinary mail does.

VIP senders notify wherever they land, whatever the setting. The setting is part of the Area object (`notify`, a Boolean; ignored unless `presentation` is `"bundle"`), so changing it writes the Area change row.

*The proposal was "never notify, VIP excepted". The maintainer chose a per-bundle setting instead.*

### 5. The digest is a reading view; scheduled delivery is deferred (Q143)

**In 2.2.0:** the digest is a way to read a member's, or a whole bundle's, unread messages one after another in one scroll.
- Each message renders exactly as the single-message view does, in its own sandboxed frame, with remote content decided per message.
- Messages load as the reader scrolls, with a fixed cap per page.
- Keyboard: next and previous message, archive this one, archive all read.

**Not in 2.2.0:** scheduled delivery, meaning holding bundled mail out of the counts until a set time, then showing it at once. It changes what the Inbox's counts mean and needs time-zone and daylight-saving handling. A bundle with notifications off already gives most of the "once a day" feel. #336 moves to a later 2.x milestone, to be built if people ask for it.

### 6. Bundles and #41 sections

They do different jobs, and they don't conflict:
- **A bundle places mail.** Each message is in at most one area, so it is in at most one bundle.
- **A section is a view.** A saved search shown on the Inbox (#41) can match bundled mail too, just as typing the search would. A section never moves anything.

### 7. Nothing joins a bundle on its own

Kinds (`list`, `promotional`) and ESP classes may **suggest** a bundle (#335). They never place mail in one without the user's yes, per sender or for a listed set of senders. A suggestion never includes a sender the user has written to, replied to or starred. It is shown only for signals the bundle report (#330) measured as precise, gated on the bottom of a confidence interval.

## Wording

New glossary terms in `docs/wording.md`:

| Term | Meaning | Not |
|---|---|---|
| **Bundle** | An area that groups newsletters and similar mail by sender, so you read them in one place. | digest (for the area) |
| **Digest** | Reading several of a bundle's messages in one scroll. | |

Actions: **Bundle mail like this**, **Stop bundling**, **Read as digest**.

## Alternatives considered

- **A separate Bundle object.** It duplicates areas (section 1).
- **Bundles that fill themselves from kinds.** It's cheap, and it hides mail the user wanted. It fails section 7's rule and ADR-032's.
- **Scheduled delivery in 2.2.0.** Deferred, for section 5's reasons. It would also need a decision on how a held message shows in search and in other apps before its time.

## Consequences

- #331 (membership) adds one table, keyed `(user_id, area_id, key_kind, key)` with FORCE RLS and an isolation test. Area/get returns the members and Area/set changes them, through the Area change row.
- #332 adds the membership step at the place section 3 gives, the per-bundle notification setting (section 4), and the "move existing mail" report before its apply.
- #333 and #334 are the web views. The a11y lane covers both, and the digest's sandbox has a negative control.
- #335 waits for the bundle report's numbers.
- #336 leaves v2.2.0.
- A third-party app that doesn't know `presentation` shows a bundle as an ordinary area, which stays correct.

## Decisions recorded (2026-12-21)

| Question | Answer |
|---|---|
| Q141: is a bundle an area, or a new kind of object? | An area, shown as a bundle (as proposed). |
| Q142: does bundled mail notify? | A per-bundle setting (changed from the proposal); off by default, VIPs always notify. |
| Q143: what is a digest? | The reading view in 2.2.0; scheduled delivery later (as proposed). |
