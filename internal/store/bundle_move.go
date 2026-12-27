// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/oklog/ulid/v2"
)

// MOVING EXISTING MAIL INTO A BUNDLE (ADR-065 section 3, "Move the 34 earlier
// messages too?").
//
// Adding a member only changes where NEW mail goes. Mail already in the mailbox
// moves only when the user asks, after being told how many messages that is,
// the way a block's "move existing" and the clean-up assistant's "Move the rest"
// ask: count first, confirm, then act. Two functions, one plan:
//
//   - PlanBundleMove reads and writes nothing. It is the REPORT: how many
//     messages from the member exist, and of those how many would move, are
//     already there, or stay where they are because the user (or a rule) filed
//     them elsewhere.
//   - ApplyBundleMove runs the same plan and writes it. It takes the count the
//     user was shown and refuses when the plan no longer gives that count, so the
//     number on the confirm button is the number that moves.
//
// THE SAME DECISIONS AS A RULE THAT FILES INTO AN AREA (area_filing.go,
// PlanAreaFiling): another area's desk or setup label comes off, so the bundle's
// own label wins; mail the user filed in another area stays there, and so does
// mail another rule filed. The apply is ordinary ApplyEmailUpdate calls, so each
// message that actually changes appends exactly one Email change row in this
// transaction, a message that already sits in the bundle appends none, and no
// IMAP writeback is enqueued (area labels are local-only, ADR-031).
//
// WHICH MESSAGES: the clean-up assistant's own set for that key (the same
// exclusions: not trashed, not junk, not a draft, not from the user), so a
// count here matches the count on the row the user saw. A member that is an
// address leaves out mail whose list key belongs to ANOTHER bundle, because
// at ingest the list key wins and the plan must not undo that precedence.

// BundleMoveMax bounds one plan and one apply, like a rule's apply
// (api applyMaxMutations): what lies beyond is reported as Total and Capped,
// never silently dropped.
const BundleMoveMax = 1000

var (
	// ErrAreaNotBundle is returned when the area is not a bundle.
	ErrAreaNotBundle = errors.New("store: the area is not a bundle")
	// ErrBundleMemberMissing is returned by ApplyBundleMove when the key is not a
	// member of that bundle: existing mail moves only for a member the user added.
	ErrBundleMemberMissing = errors.New("store: the key is not a member of this bundle")
	// ErrBundleMoveCountChanged is returned by ApplyBundleMove when the plan no
	// longer matches the count the caller confirmed.
	ErrBundleMoveCountChanged = errors.New("store: the number of messages to move changed since it was reported")
)

// BundleMovePlan is the report: per-outcome counts over the messages considered.
type BundleMovePlan struct {
	Target AreaFilingTarget
	Member AreaMember
	// Total is every message the member's key matches. Considered is how many the
	// plan looked at (at most BundleMoveMax, newest first); Capped says Total is
	// larger, so the counts below are a lower bound.
	Total, Considered int
	Capped            bool
	// Per-outcome counts (AreaFiling*), summing to Considered less messages that
	// vanished since the read.
	Move, AlreadyThere, ContestedByUser, ContestedByRule, ContestedOther int

	ids   []ulid.ULID
	steps map[ulid.ULID]AreaFilingStep
}

// BundleMoveResult is what ApplyBundleMove did.
type BundleMoveResult struct {
	Plan BundleMovePlan
	// Moved is how many messages actually changed (one Email change row each).
	// AlreadyDone is how many the plan would have moved but a no-op update found
	// already in place.
	Moved, AlreadyDone int
	MessageIDs         []ulid.ULID
}

// PlanBundleMove is the read-only report for member in bundle areaID. member
// need not be a member yet: the question is "if I add it".
func (tx *UserTx) PlanBundleMove(ctx context.Context, areaID ulid.ULID, member AreaMember) (BundleMovePlan, error) {
	m, err := NormalizeAreaMember(member)
	if err != nil {
		return BundleMovePlan{}, err
	}
	var labelStr, presentation string
	if err := tx.tx.QueryRow(ctx,
		`SELECT label_id::text, presentation FROM app.areas WHERE user_id = $1 AND id = $2`,
		tx.userID.String(), areaID.String()).Scan(&labelStr, &presentation); err != nil {
		if isNoRows(err) {
			return BundleMovePlan{}, ErrAreaNotFound
		}
		return BundleMovePlan{}, fmt.Errorf("store: bundle move (read area): %w", err)
	}
	if presentation != AreaPresentationBundle {
		return BundleMovePlan{}, ErrAreaNotBundle
	}
	labelID, err := ulid.Parse(labelStr)
	if err != nil {
		return BundleMovePlan{}, fmt.Errorf("store: bundle move: label id %q: %w", labelStr, err)
	}
	plan := BundleMovePlan{Target: AreaFilingTarget{AreaID: areaID, LabelID: labelID}, Member: m}

	ids, total, err := tx.bundleMoveCandidates(ctx, areaID, m)
	if err != nil {
		return BundleMovePlan{}, err
	}
	plan.ids, plan.Total, plan.Considered = ids, total, len(ids)
	plan.Capped = total > len(ids)
	plan.steps, err = tx.PlanAreaFiling(ctx, plan.Target, ids)
	if err != nil {
		return BundleMovePlan{}, err
	}
	for _, step := range plan.steps {
		switch step.Outcome {
		case AreaFilingMove:
			plan.Move++
		case AreaFilingAlreadyThere:
			plan.AlreadyThere++
		case AreaFilingContestedByUser:
			plan.ContestedByUser++
		case AreaFilingContestedByRule:
			plan.ContestedByRule++
		case AreaFilingContestedOther:
			plan.ContestedOther++
		}
	}
	return plan, nil
}

// bundleMoveCandidates enumerates the messages the member's key matches, newest
// first, at most BundleMoveMax, with how many there are in all.
func (tx *UserTx) bundleMoveCandidates(ctx context.Context, areaID ulid.ULID, m AreaMember) ([]ulid.ULID, int, error) {
	listKey, err := senderKeySQL(SenderByList)
	if err != nil {
		return nil, 0, err
	}
	mine, wild, err := tx.myAddressesAndDomains(ctx)
	if err != nil {
		return nil, 0, err
	}
	excl, err := tx.senderStatsExclusions(ctx)
	if err != nil {
		return nil, 0, err
	}
	args := []any{tx.userID.String(), nil, BundleMoveMax, 0, mine, wild}
	args = append(args, excl.args...)
	// Every placeholder is typed and used: an untyped one compared with the
	// app.ulid domain, or one the statement never mentions, is SQLSTATE 42P18
	// ("could not determine data type of parameter"), as CI found.
	args = append(args, m.Key)
	keyPH := fmt.Sprintf("$%d::text", len(args))

	keyExpr := listKey
	if m.Kind == AreaMemberAddress {
		args = append(args, areaID.String())
		areaPH := fmt.Sprintf("$%d::app.ulid", len(args))
		// The list key wins at ingest, so mail whose list belongs to another
		// bundle is that bundle's, not this address's.
		keyExpr = `CASE WHEN ` + listKey + ` IN (
			SELECT om.key FROM app.area_members om
			 WHERE om.user_id = $1 AND om.key_kind = 'list' AND om.area_id <> ` + areaPH + `)
			THEN NULL ELSE lower(m.from_address::text) END`
	}
	rows, err := tx.tx.Query(ctx, senderMineCTE(keyExpr, excl.sql)+`
		SELECT id::text, count(*) OVER () FROM mine
		 WHERE k = `+keyPH+`
		 ORDER BY received_at DESC, id
		 LIMIT $3 OFFSET $4`, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("store: bundle move candidates: %w", err)
	}
	defer rows.Close()
	var (
		ids   []ulid.ULID
		total int
	)
	for rows.Next() {
		var s string
		if err := rows.Scan(&s, &total); err != nil {
			return nil, 0, fmt.Errorf("store: scan bundle move candidate: %w", err)
		}
		id, err := ulid.Parse(s)
		if err != nil {
			return nil, 0, fmt.Errorf("store: bundle move candidate id %q: %w", s, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("store: bundle move candidates: %w", err)
	}
	return ids, total, nil
}

// ApplyBundleMove moves the plan's messages into the bundle. expectMove is the
// Move count the user was shown; a plan that no longer gives it fails with
// ErrBundleMoveCountChanged and writes nothing. The key must already be a member
// of the bundle. All of it runs under one savepoint.
func (tx *UserTx) ApplyBundleMove(ctx context.Context, areaID ulid.ULID, member AreaMember, expectMove int) (BundleMoveResult, error) {
	var out BundleMoveResult
	err := tx.inSavepoint(ctx, func() error {
		m, err := NormalizeAreaMember(member)
		if err != nil {
			return err
		}
		plan, err := tx.PlanBundleMove(ctx, areaID, m)
		if err != nil {
			return err
		}
		var one int
		if err := tx.tx.QueryRow(ctx, `
			SELECT 1 FROM app.area_members
			 WHERE user_id = $1 AND area_id = $2 AND key_kind = $3 AND key = $4`,
			tx.userID.String(), areaID.String(), string(m.Kind), m.Key).Scan(&one); err != nil {
			if isNoRows(err) {
				return ErrBundleMemberMissing
			}
			return fmt.Errorf("store: bundle move (member): %w", err)
		}
		out.Plan = plan
		if plan.Move != expectMove {
			return fmt.Errorf("%w: reported %d, now %d", ErrBundleMoveCountChanged, expectMove, plan.Move)
		}
		prev, err := tx.ChangeState(ctx, ObjectEmail)
		if err != nil {
			return err
		}
		for _, id := range plan.ids {
			step, ok := plan.steps[id]
			if !ok || (step.Outcome != AreaFilingMove && step.Outcome != AreaFilingAlreadyThere) {
				continue // gone since the read, or filed elsewhere by the user or a rule
			}
			up := EmailUpdate{
				AddLabelIDs: []ulid.ULID{plan.Target.LabelID},
				LabelSource: BundleLabelSource(),
			}
			for _, r := range step.Remove {
				up.RemoveLabelIDs = append(up.RemoveLabelIDs, r.LabelID)
			}
			found, state, err := tx.ApplyEmailUpdate(ctx, id, up)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			// ApplyEmailUpdate appends no row for a message that already carries
			// everything asked, so an advanced state IS "this one changed".
			if state <= prev {
				out.AlreadyDone++
				continue
			}
			prev = state
			out.Moved++
			out.MessageIDs = append(out.MessageIDs, id)
		}
		return nil
	})
	if err != nil {
		return BundleMoveResult{}, err
	}
	return out, nil
}
