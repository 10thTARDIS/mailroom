// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/kind"
	"mailroom/internal/senderwarn"
)

// SignInImportantFor is how long a sign-in code is important after it came. They stop
// working within minutes, or a day at most, so an old one that is scored again is
// scored like other mail.
const SignInImportantFor = 24 * time.Hour

// SignInVerdict is what a message is as a sign-in code (#628), one answer per question
// so that the report can say why one is not important.
type SignInVerdict struct {
	// Code: the message is a sign-in code, a sign-in link or a password reset.
	Code bool
	// Verified: the sender's domain was vouched for (messages.from_verified).
	Verified bool
	// Warned: the message carries a sender warning.
	Warned bool
	// Recent: it came within SignInImportantFor.
	Recent bool
	// Stranger: it has no code to be seen, only a link to follow, and the address never
	// wrote before. "Verify your account" from nowhere is how phishing starts.
	Stranger bool
	// Declined: the user marked the last code of this address that they ranked as not
	// important.
	Declined bool
}

// Important reports whether the message is raised. A faked code is a common trick, and
// importance would lend it weight, so anything in doubt is scored like other mail.
func (v SignInVerdict) Important() bool {
	return v.Code && v.Verified && !v.Warned && v.Recent && !v.Stranger && !v.Declined
}

// SignInVerdict judges one stored message. Ingest, re-scoring and the report all ask
// here, so they can't disagree. A message that does not exist is not a code.
func (tx *UserTx) SignInVerdict(ctx context.Context, id ulid.ULID) (SignInVerdict, error) {
	var v SignInVerdict
	var f kind.Facts
	var received time.Time
	err := tx.tx.QueryRow(ctx, `
		SELECT `+kindFactColumns+`, COALESCE(m.from_verified, false), m.received_at
		  FROM app.messages m WHERE m.user_id = $1 AND m.id = $2`, tx.userID.String(), id.String()).
		Scan(slices.Concat(kindFactScan(&f), []any{&v.Verified, &received})...)
	if isNoRows(err) {
		return SignInVerdict{}, nil
	}
	if err != nil {
		return SignInVerdict{}, fmt.Errorf("store: sign-in code: %w", err)
	}
	if v.Code = kind.SignIn(f); !v.Code {
		return SignInVerdict{}, nil
	}
	v.Recent = time.Since(received) < SignInImportantFor

	sd, err := tx.SenderDomainsFor(ctx)
	if err != nil {
		return SignInVerdict{}, err
	}
	v.Warned = len(senderwarn.NewIndex(sd.Own, sd.Known).Check(senderwarn.Sender{
		Domain: AddressDomain(NormalizeAddress(f.FromAddress)), AuthPassed: v.Verified,
	})) > 0
	if !kind.HasSignInCode(f) {
		if err := tx.tx.QueryRow(ctx, `
			SELECT NOT EXISTS (SELECT 1 FROM app.messages
			                    WHERE user_id = $1 AND from_address = $2 AND received_at < $3 AND from_verified)`,
			tx.userID.String(), f.FromAddress, received.Add(-time.Hour)).Scan(&v.Stranger); err != nil {
			return SignInVerdict{}, fmt.Errorf("store: sign-in link (earlier mail): %w", err)
		}
	}
	v.Declined, err = tx.signInDeclined(ctx, f.FromAddress)
	return v, err
}

// signInDeclined reads the user's own ranking of this address's codes, newest first.
// Ranking its newsletters says nothing about them.
func (tx *UserTx) signInDeclined(ctx context.Context, from string) (bool, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT `+kindFactColumns+`, m.line_side
		  FROM app.messages m
		 WHERE m.user_id = $1 AND m.line_side IS NOT NULL AND lower(m.from_address::text) = $2
		 ORDER BY m.line_side_at DESC NULLS LAST, m.id DESC LIMIT 200`,
		tx.userID.String(), strings.ToLower(from))
	if err != nil {
		return false, fmt.Errorf("store: ranked sign-in codes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var f kind.Facts
		var side string
		if err := rows.Scan(slices.Concat(kindFactScan(&f), []any{&side})...); err != nil {
			return false, fmt.Errorf("store: ranked sign-in codes: %w", err)
		}
		if kind.SignIn(f) {
			return LineSide(side) == LineSideDrawer, nil
		}
	}
	return false, rows.Err()
}

// SignInImportant is SignInVerdict(id).Important() for the scoring at ingest: in a
// savepoint, so a failure can't take the message with it.
func (tx *UserTx) SignInImportant(ctx context.Context, id ulid.ULID) (bool, error) {
	var v SignInVerdict
	err := tx.inSavepoint(ctx, func() (e error) {
		v, e = tx.SignInVerdict(ctx, id)
		return e
	})
	return v.Important(), err
}
