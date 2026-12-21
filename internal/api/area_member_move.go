// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// ---- Area/previewMemberMove and Area/moveMemberMail --------------------------
//
// "Move the 34 earlier messages too?" (ADR-065 section 3). Adding a member to a
// bundle sends only NEW mail there. These two methods are how existing mail
// follows, and only when the user asks: the report first, then the move, which
// takes the count the report gave and refuses when it has changed. The
// decisions live in store.PlanBundleMove / ApplyBundleMove (the area-filing
// plan a rule uses: mail the user filed elsewhere stays there); this file parses
// and renders.
//
// Mailroom extensions under the desk capability, closed to API keys like every
// other desk method that writes or reads the user's own arrangement.

type bundleMoveArgs struct {
	AccountID string `json:"accountId"`
	AreaID    string `json:"areaId"`
	Member    struct {
		Kind string `json:"kind"`
		Key  string `json:"key"`
	} `json:"member"`
	// ExpectMove is Area/moveMemberMail's confirmation: the `move` count the
	// report gave. A pointer so a missing value is refused rather than read as 0.
	ExpectMove *int `json:"expectMove"`
}

func parseBundleMoveArgs(userID ulid.ULID, rawArgs json.RawMessage) (bundleMoveArgs, ulid.ULID, store.AreaMember, *MethodError) {
	var args bundleMoveArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return args, ulid.ULID{}, store.AreaMember{}, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return args, ulid.ULID{}, store.AreaMember{}, mErr
	}
	areaID, err := ulid.Parse(args.AreaID)
	if err != nil {
		return args, ulid.ULID{}, store.AreaMember{}, &MethodError{Type: errInvalidArguments, Description: "areaId is not a valid id"}
	}
	m, err := store.NormalizeAreaMember(store.AreaMember{Kind: store.AreaMemberKind(args.Member.Kind), Key: args.Member.Key})
	if err != nil {
		return args, ulid.ULID{}, store.AreaMember{}, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	return args, areaID, m, nil
}

// bundleMoveError maps the store's refusals to method errors.
func bundleMoveError(err error) *MethodError {
	switch {
	case errors.Is(err, store.ErrAreaNotFound):
		return &MethodError{Type: errInvalidArguments, Description: "no such area"}
	case errors.Is(err, store.ErrAreaNotBundle), errors.Is(err, store.ErrBundleMemberMissing),
		errors.Is(err, store.ErrAreaMemberInvalid):
		return &MethodError{Type: errInvalidArguments, Description: err.Error()}
	case errors.Is(err, store.ErrBundleMoveCountChanged):
		return &MethodError{Type: errStateMismatch, Description: err.Error()}
	}
	return &MethodError{Type: errServerFail, Description: err.Error()}
}

func bundleMovePlanObject(userID ulid.ULID, p store.BundleMovePlan) map[string]any {
	return map[string]any{
		"accountId":       userID.String(),
		"areaId":          p.Target.AreaID.String(),
		"member":          map[string]string{"kind": string(p.Member.Kind), "key": p.Member.Key},
		"total":           p.Total,
		"considered":      p.Considered,
		"capped":          p.Capped,
		"move":            p.Move,
		"alreadyThere":    p.AlreadyThere,
		"contestedByUser": p.ContestedByUser,
		"contestedByRule": p.ContestedByRule,
		"contestedOther":  p.ContestedOther,
	}
}

func (a *API) areaPreviewMemberMove(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	_, areaID, member, mErr := parseBundleMoveArgs(userID, rawArgs)
	if mErr != nil {
		return nil, mErr
	}
	var plan store.BundleMovePlan
	mErr = a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var err error
		if plan, err = tx.PlanBundleMove(ctx, areaID, member); err != nil {
			return bundleMoveError(err)
		}
		return nil
	})
	if mErr != nil {
		return nil, mErr
	}
	return mustMarshal(bundleMovePlanObject(userID, plan)), nil
}

func (a *API) areaMoveMemberMail(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	args, areaID, member, mErr := parseBundleMoveArgs(userID, rawArgs)
	if mErr != nil {
		return nil, mErr
	}
	if args.ExpectMove == nil || *args.ExpectMove < 0 {
		return nil, &MethodError{Type: errInvalidArguments,
			Description: "expectMove is required: the move count Area/previewMemberMove reported"}
	}
	var res store.BundleMoveResult
	mErr = a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var err error
		if res, err = tx.ApplyBundleMove(ctx, areaID, member, *args.ExpectMove); err != nil {
			return bundleMoveError(err)
		}
		return nil
	})
	if mErr != nil {
		return nil, mErr
	}
	out := bundleMovePlanObject(userID, res.Plan)
	out["moved"] = res.Moved
	out["alreadyDone"] = res.AlreadyDone
	return mustMarshal(out), nil
}
