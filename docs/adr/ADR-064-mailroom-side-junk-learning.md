# ADR-064: Mailroom-side junk learning, for providers that do not learn

- **Status:** Accepted (2026-12-19, maintainer answers Q133–Q136; two changes from the proposal, recorded in sections 1 and 5). Decided in v2.1.0; built in v2.2.0 (#312, #313, #314; moved up from v2.6.0 by the maintainer, Q137).
- **Issue:** #311 (parent #86)
- **Amends:** spec §2 and §6 ("we consume Junk verdicts"; "Junk is read-only"),
  feature matrix §6 "Spam filtering" and §9 "Not planned: being a spam filter".
- **Builds on:** ADR-032 (learned placement and its gate), ADR-042 §3a (a key's
  moves are never the user's evidence), ADR-043 (gates on a lower confidence
  bound), ADR-036 (local DKIM), ADR-029 (a Mailroom-only placement), #310 (Mark
  as junk), #315 (provider feedback).

## Context

Mailroom leaves the spam verdict to the mail provider and mirrors it. That is
right for a provider that filters well and learns from its users' corrections.
Some do neither: a small host may run a fixed rule set, and a provider may file
spam into a Junk folder without ever learning from a user moving mail in or out
of it. On such an account the user corrects the same kind of mail every day, and
the corrections go nowhere.

Mailroom already holds most of what a junk judgement needs: trusted
authentication results and its own DKIM check (ADR-035, ADR-036), sender history
and contacts, list and bulk headers, and soon the link signals of #11. It also
has a working pattern for learning from the user's own acts without learning
from itself (ADR-032) and for gating a learner on measured harm (ADR-043).

What it must not become is a second, opaque spam filter that hides mail. The
harm that matters is **a wanted message moved out of sight**; a missed spam
message costs one more Mark as junk. Every choice below is made against that
asymmetry.

## Decision

### 1. Scope and switch

- **On by default, per account; the user can switch it off.** (Maintainer
  decision, Q133: "this is more of a gap than I expected".) The setting lives in
  Settings, Accounts, next to the account's other sync options (no disclosure),
  and says plainly what it does and that the provider's own verdict is never
  cleared.
- **The operator can disable it server-wide** (`MAILROOM_JUNK_LEARNING=off`),
  which hides the setting and stops every phase below, without deleting
  evidence.
- A new account starts in **report-only mode** (section 6). Acting begins **by
  itself** when the switch-on criterion is met for that account, with no second
  opt-in; the user is told when it starts (an Activity entry and a one-time
  notice naming the measured precision), and one click turns it off. The gate,
  not a second switch, is what stands between a guess and the user's mail.

### 2. Evidence: the user's own junk decisions, and nothing else

Evidence is a row the user's own act produced, recorded at the act:

| act | label |
|---|---|
| Mark as junk (#310), or a move into the Junk-role mailbox by the user | junk |
| Not junk, or a move out of Junk to anywhere but Trash by the user | not junk |

Never evidence: moves by an API key or agent (`applied_by = 'agent'`, ADR-042
§3a), by a rule, by sync (the provider's own filing), by Mailroom's own junk
placement (section 5), by a block (a block is the user's decision about a
sender, already enforced at ingest; it is recorded separately and not double
counted), or by a bulk clean-up action. Deleting or archiving unread mail is a
dismissal, not a junk verdict, and is not evidence. A learner trained on its own
output confirms its own mistakes (ADR-032 §1).

### 3. What it learns from: two layers

**Layer A: sender keys (ADR-032's pattern).** A key is the lowercased,
authenticated From address, with the domain as a fallback under ADR-032's
restrictions (never freemail, never the user's own domains, at least two
distinct addresses, all agreeing). A key is confident for junk when it has at
least 2 junk decisions and no not-junk decision newer than its newest junk one.
This is precise, explainable ("you marked mail from this address as junk
twice") and needs no model.

**Layer B: a feature model, for mail from senders with no history.** A
logistic model from `internal/ml` over **non-identity** features only:

- authentication: trusted SPF/DKIM/DMARC results, Mailroom's local DKIM, and
  alignment of the From domain;
- relationship: first contact, never replied to, not in contacts;
- bulk shape: `List-Id`, `List-Unsubscribe`, `Precedence: bulk`, a bulk-sender
  header, many recipients, the user only in Bcc;
- links, once #11's detectors exist: the per-signal flags (display/target
  mismatch, confusable or IP-literal hosts, userinfo tricks).

**No message-body bag-of-words in the first version.** Body words carry
sender identity by another name (signatures, templates), which is the
memorisation that made an earlier evaluation measure the wrong thing (#169,
#220). They also make every explanation unreadable. Body features may be
proposed later only with an audited evaluation (section 7) showing they raise
the lower bound at the acting threshold.

Sender identity (`from:`, `dom:`) is not a feature of layer B: layer A is where
identity is used, and only as explicit, inspectable evidence.

### 4. Composition with the provider and with the user

- Mailroom may only **add** a junk placement. It never clears a provider
  verdict, never moves mail out of Junk, never sets `$Junk` on the provider
  (`internal/store/junk_verdict.go`'s rule stands), and never deletes.
- **Never junked:** VIP senders, saved contacts, threads the user has replied
  to, mail from the user's own identities, mail with a sender warning that the
  user has already dismissed, and anything a rule placed. A block is unchanged
  and runs first, as today.
- It acts at ingest, after the provider's verdict, the block and rules, and
  before learned placement; a message it places in Junk is not area-placed.
- **Not junk is always one action away** and is itself evidence (section 2).

### 5. The placement is written back to the provider

(Maintainer decision, Q134; the proposal was Mailroom-only.) A learned junk
placement is an ordinary move into the account's Junk mailbox and is **written
back like the user's own moves**, so the user's other mail clients see the same
Junk. What follows from that, and is accepted:

- **The provider may learn from it.** On providers that train on folder moves, a
  learned placement teaches the provider's filter too. This is why the gate
  (section 6) is on the lower confidence bound and stops acting the moment the
  bound drops: a machine move reaches the provider only when the machine has
  measured itself right on this user's own mail.
- **Not junk undoes it everywhere.** Not junk on a learned placement moves the
  message back on the provider as well, and that Not junk is evidence like any
  other (section 2).
- **Still never:** clearing a provider verdict, setting `$Junk`, moving mail out
  of Junk, or deleting (section 4). Writeback carries the move only.
- Writeback follows the account's existing rules: an account in Ingest only, or
  with writeback off, gets a Mailroom-only placement, exactly as for the user's
  own moves.

The placement is recorded as `applied_by = 'junk_learned'` with the reason, so
it is never read as evidence by any learner (section 2) and Undo/Not junk can
explain what it reverses.

### 6. Report-only first, then a gate on the lower bound

**Report-only mode.** Every decision both layers would make is logged with its
reasons and never acted on. Each logged decision resolves from what the user
later does with that message, within 14 days:

- **wrong** (false positive): opened for more than the 4-second dwell
  (ADR-043's signal), replied to, starred, filed into an area, or moved out of
  Junk if it was there;
- **right**: marked junk, moved into Junk, or blocked;
- **unresolved**: anything else, including deleted or archived unread. These
  are counted and reported, never assumed either way.

`mailroom-admin junk-report` prints, per account and **per layer and per
signal**: decisions, resolved, right, wrong, unresolved, and the 95% Wilson
lower bound on precision over the resolved ones. It always states how many
messages it examined, so an empty report cannot read as a clean one.

**Switch-on criterion.** Acting is offered for an account only when its
report-only decisions show, over at least 14 days and at least 40 resolved
decisions, a **Wilson lower bound on precision of at least 0.90** (40 of 40
right gives 0.912; 39 of 40 gives 0.871, which fails). Each layer is judged
separately; a layer that has not passed stays report-only while the other acts.

**While acting.** The same bound is computed over the last 40 resolved acted
placements (a rescue is wrong; leaving it in Junk past 14 days is right). When
it falls below 0.90 that layer **stops acting** and returns to report-only, the
change is recorded in Activity, and the user is told once. Nothing is deleted.

Why 0.90 and not ADR-032's 0.80: a misplaced area filing is still in front of
the user; a misplaced junk placement is out of sight. The threshold is a
constant in one place with a test pinning the 40/40 and 39/40 boundary.

### 7. The evaluation is audited before any number is trusted

Before layer B's numbers are used for anything, its pipeline is audited (#220):

- folds grouped by sender domain, so no sender is in both training and test;
- features computed **as of arrival** (no feature may see the user's later act);
- a label-shuffled control must score at chance, or the pipeline is broken;
- a deliberately leaked feature (the label itself) must be caught by the
  leakage test.

### 8. Storage and lifecycle

- `app.junk_evidence` (user, account, message, label, source act, time) and
  `app.junk_decisions` (message, layer, would-act or acted, reasons, resolution)
  are user tables with forced RLS and deny-by-default policies; hot indexes lead
  with `user_id`. Neither is JMAP-visible; a placement itself is an ordinary
  mailbox change with its change row.
- The layer B model follows spec §8's model lifecycle: snapshots, N kept
  versions, rollback, and **"Reset junk learning"** per account in Settings,
  which deletes that account's evidence, decisions and model and returns it to
  report-only.
- Deleting an account or user deletes its rows by cascade.

### 9. What the user sees

- A message Mailroom placed in Junk says so on the message: "Mailroom put this
  in Junk because you marked mail from this address as junk twice" (layer A), or
  the two or three strongest layer B reasons in words ("not signed by its
  sender's domain; first message from this sender; sent to a list"). Never a
  score alone.
- Junk shows which messages Mailroom placed there, distinct from the provider's.
- Settings, Accounts shows the phase (off, learning, acting, stopped) and the
  report's headline numbers in plain words.
- An API key reads the placement and its reason like any other mailbox state;
  a key's moves never feed it.

## Alternatives considered

- **Leave it to the provider (status quo).** Right for providers that learn;
  leaves the user correcting the same mail forever on providers that don't.
  Rejected as the default (Q133): it remains available by switching learning off.
- **A full content filter (rspamd or SpamAssassin in the stack).** Duplicates
  the provider's job with rules we did not write and cannot explain, and adds a
  service to every deployment. Rejected.
- **One model including sender identity and body words.** Higher apparent
  scores, from memorising senders; unexplainable; the failure the measurement
  discipline exists to prevent. Rejected for the first version.
- **Mailroom-only placement** (the proposal). Keeps machine moves off the
  provider, at the cost of other clients disagreeing with Mailroom about Junk.
  Rejected by the maintainer (Q134) in favour of writeback behind the gate.
- **A second, explicit switch before acting.** Rejected with on-by-default
  (Q133): the gate decides, and the user is told when acting starts.

## Consequences

- Spec §2 and §6 and the feature matrix change from "Mailroom never filters"
  to "Mailroom never overrides the provider, and may add a junk placement of
  its own when the user turns it on". The edits are in the same commit, marked
  pending this ADR.
- Builds (v2.2.0, moved up from v2.6.0, Q137): #312 the report and evidence capture, #313 report-only
  scoring at ingest, #314 acting behind the gate. #310 (Mark as junk) records
  evidence from v2.1.0 on, so history exists when learning starts.
- `junk-report` is the standing check; a layer that cannot pass its gate simply
  never acts.

## Decisions recorded (2026-12-19)

1. Who switches it on: **the user, per account, on by default**; the operator
   keeps the server-wide off switch. (Q133)
2. Placement: **written back to the provider**, behind the gate. (Q134)
3. Acting threshold: **0.90 lower bound over 40 resolved decisions after at least
   14 days**, as proposed. (Q135)
4. Evidence: **recorded from v2.1.0**: Mark as junk and Not junk write evidence
   rows now; nothing learns from them until the build in v2.2.0. (Q136)
