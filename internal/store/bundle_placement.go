// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"

	"github.com/oklog/ulid/v2"
)

// BUNDLE MEMBERSHIP AT INGEST (ADR-065 section 3).
//
// A new message whose sender (or list) is a member of a bundle is placed in
// that bundle: the bundle area's OWN label is written through insertAreaOwnLabel,
// the one write learned placement and the desk already place mail through. The
// message then resolves to the bundle BY LABEL, so the stored resolved area
// (ADR-049) is right, learned placement sees a label-decided area and leaves it
// alone, and writeback needs nothing new (the area labels are local-only).
//
// PRECEDENCE: block, then the user's rules, then mute / scoring /
// categorization, THEN THIS, then learned placement, then the desk's own label.
// The ingest caller owns "block first" (this never runs for a blocked sender);
// this function owns "a rule's label wins": a message that already resolves BY
// LABEL is left where it is.
//
// LOOKUP, the clean-up assistant's key: the normalized list key when the
// message has one, else the lower-cased From address. Both are looked up and the
// list key wins when they name different bundles. The list key is computed by
// senderKeySQL(SenderByList), the very expression the ranking groups by, so
// the stored key and the looked-up key cannot drift.
//
// CHANGE_LOG: none of its own. The label rides the Email `created` row the ingest
// transaction appends right after, exactly as learned placement's does.
// CALLING THIS OUTSIDE AN INGEST TRANSACTION THAT WILL APPEND THAT ROW WOULD
// BREAK THE LOAD-BEARING INVARIANT (CLAUDE.md).

// BundleReason says why BundleMembershipForNewMessage did or did not place.
type BundleReason string

// The outcomes. Every one is a state a caller can log or count.
const (
	// BundlePlaced: the message was filed in its bundle.
	BundlePlaced BundleReason = "placed"
	// BundleNotMember: neither the list key nor the address is a member.
	BundleNotMember BundleReason = "notMember"
	// BundleLabelDecided: a label (a rule's) already decides the message's area.
	BundleLabelDecided BundleReason = "labelDecided"
)

// BundlePlacement is what BundleMembershipForNewMessage decided.
type BundlePlacement struct {
	Reason BundleReason
	// AreaID is the bundle, set when Placed.
	AreaID *ulid.ULID
	// Notify is the bundle's own setting, set when Placed.
	Notify bool
	// VIP is true when the message is from a VIP. Read only when the bundle does
	// not notify or has a schedule: a VIP always notifies and never waits.
	VIP bool
	// Held is true when the message waits for the bundle's time (ADR-083).
	Held bool
}

// Placed reports whether the message went into a bundle.
func (p BundlePlacement) Placed() bool { return p.Reason == BundlePlaced }

// Quiet reports whether the message must stay out of the new-mail push: it is not from a
// VIP, and it went into a bundle that does not notify or that has it wait.
func (p BundlePlacement) Quiet() bool { return p.Placed() && !p.VIP && (!p.Notify || p.Held) }

// BundleMembershipForNewMessage files msgID in its bundle when its sender or
// list is a member, unless a label already decides its area. All or nothing: the
// reads and the write run in one savepoint, so a failure leaves nothing behind
// and the caller logs and swallows the error.
func (tx *UserTx) BundleMembershipForNewMessage(ctx context.Context, msgID ulid.ULID) (BundlePlacement, error) {
	var out BundlePlacement
	err := tx.inSavepoint(ctx, func() error {
		var e error
		out, e = tx.bundleMembership(ctx, msgID)
		return e
	})
	if err != nil {
		return BundlePlacement{}, err
	}
	return out, nil
}

func (tx *UserTx) bundleMembership(ctx context.Context, msgID ulid.ULID) (BundlePlacement, error) {
	// A rule's label (or a label that feeds an area) is final.
	res, err := tx.ResolveAreas(ctx, []ulid.ULID{msgID})
	if err != nil {
		return BundlePlacement{}, err
	}
	if r, ok := res[msgID]; ok && r.ByLabel {
		return BundlePlacement{Reason: BundleLabelDecided}, nil
	}

	listKey, err := senderKeySQL(SenderByList)
	if err != nil {
		return BundlePlacement{}, err
	}
	var areaStr string
	var notify, scheduled bool
	err = tx.tx.QueryRow(ctx, `
		SELECT am.area_id::text, a.notify, a.delivered_through IS NOT NULL
		  FROM app.messages m
		  JOIN app.area_members am
		    ON am.user_id = m.user_id
		   AND ((am.key_kind = 'list' AND am.key = `+listKey+`)
		     OR (am.key_kind = 'address' AND am.key = lower(m.from_address::text)))
		  JOIN app.areas a
		    ON a.user_id = am.user_id AND a.id = am.area_id AND a.presentation = 'bundle'
		 WHERE m.user_id = $1 AND m.id = $2
		 ORDER BY (am.key_kind = 'list') DESC
		 LIMIT 1`,
		tx.userID.String(), msgID.String()).Scan(&areaStr, &notify, &scheduled)
	if err != nil {
		if isNoRows(err) {
			return BundlePlacement{Reason: BundleNotMember}, nil
		}
		return BundlePlacement{}, fmt.Errorf("store: bundle membership lookup: %w", err)
	}
	areaID, err := ulid.Parse(areaStr)
	if err != nil {
		return BundlePlacement{}, fmt.Errorf("store: bundle area id %q: %w", areaStr, err)
	}

	applied, err := tx.insertAreaOwnLabel(ctx, msgID, areaID, BundleLabelSource())
	if err != nil {
		return BundlePlacement{}, err
	}
	if !applied {
		// ResolveAreas said no label decides the area, so the own label cannot
		// already be here. Refuse loudly rather than report a placement that
		// wrote nothing (CLAUDE.md: "ran without erroring while doing nothing").
		return BundlePlacement{}, fmt.Errorf("store: bundle membership: area %s label already on message %s", areaID, msgID)
	}
	out := BundlePlacement{Reason: BundlePlaced, AreaID: &areaID, Notify: notify}
	if !notify || scheduled {
		if err := tx.tx.QueryRow(ctx,
			`SELECT `+fromVIPSQL+` FROM app.messages m WHERE m.user_id = $1 AND m.id = $2`,
			tx.userID.String(), msgID.String()).Scan(&out.VIP); err != nil {
			return BundlePlacement{}, fmt.Errorf("store: bundle membership (vip): %w", err)
		}
	}
	if scheduled && !out.VIP {
		if _, err := tx.tx.Exec(ctx,
			`UPDATE app.messages SET held_on_arrival = true WHERE user_id = $1 AND id = $2`,
			tx.userID.String(), msgID.String()); err != nil {
			return BundlePlacement{}, fmt.Errorf("store: bundle membership (hold): %w", err)
		}
		out.Held = true
	}
	return out, nil
}
