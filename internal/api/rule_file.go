// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/gmailfilter"
	"mailroom/internal/rules"
	"mailroom/internal/store"
)

// RuleFile/preview and RuleFile/import (#641, ADR-087): the filters that Gmail exports
// as a file, as Mailroom rules. The file is an upload. Both make the same plan, and the
// import then stores it, in one transaction: all of a file's rules come, or none.

func (a *API) ruleFilePreview(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.ruleFile(ctx, userID, rawArgs, false)
}

func (a *API) ruleFileImport(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.ruleFile(ctx, userID, rawArgs, true)
}

func (a *API) ruleFile(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage, writes bool) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string `json:"accountId"`
		BlobID    string `json:"blobId"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "the arguments could not be read"}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	noUpload := &MethodError{Type: errInvalidArguments, Description: "blobId names no upload of this account"}
	ref, err := parseBlobID(args.BlobID)
	if err != nil || ref.part != "" {
		return nil, noUpload
	}
	answer := func(reason string, report any) (json.RawMessage, *MethodError) {
		status := "done"
		if reason != "" {
			status = "failed"
		}
		return mustMarshal(map[string]any{"accountId": userID.String(), "blobId": args.BlobID, "status": status, "reason": nullableString(reason), "report": report}), nil
	}
	if a.blobs == nil {
		return answer("unavailable", nil)
	}
	size, found := int64(0), false
	if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		size, found, err = tx.UploadSize(ctx, ref.hash)
		return err
	}); err != nil {
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	switch {
	case !found:
		return nil, noUpload
	case size > gmailfilter.MaxBytes:
		return answer("tooLarge", nil)
	}
	raw, err := a.blobs.ReadRaw(ctx, userID, ref.hash)
	if err != nil {
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}

	var report gmailfilter.Report
	err = a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		have, err := tx.ListRules(ctx, false)
		if err != nil {
			return err
		}
		views, err := tx.ListLabels(ctx)
		if err != nil {
			return err
		}
		labels := make([]gmailfilter.Label, len(views))
		for i, v := range views {
			labels[i] = gmailfilter.Label{ID: v.ID, Name: v.Name, Atom: v.KeywordAtom}
		}
		if report, err = gmailfilter.Plan(raw, have, labels); err != nil || !writes {
			return err
		}
		if err := addFilterRules(ctx, tx, report, views); err != nil {
			return err
		}
		// It has done its work, and it says who writes to the user.
		return a.dropUpload(ctx, tx, ref.hash)
	})
	switch {
	case errors.Is(err, gmailfilter.ErrNotFilters):
		return answer("notFilters", nil)
	case errors.Is(err, gmailfilter.ErrTooMany):
		return answer("tooMany", nil)
	case err != nil:
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	return answer("", ruleFileObject(report))
}

func addFilterRules(ctx context.Context, tx *store.UserTx, report gmailfilter.Report, views []store.LabelView) error {
	ids := make(map[string]string, len(views)+len(report.NewLabels))
	for _, v := range views {
		ids[v.Name] = v.ID.String()
	}
	for _, name := range report.NewLabels {
		id, err := tx.CreateLabel(ctx, store.LabelRow{Name: name, MirrorToIMAP: true}) // as Label/set makes one
		if err != nil {
			return err
		}
		ids[name] = id.String()
	}
	for _, r := range report.Rules {
		if r.State != gmailfilter.New {
			continue
		}
		row := store.RuleRow{Name: r.Name, Priority: 100, Conditions: r.Conditions, Enabled: true}
		for _, act := range r.Actions {
			if act.Type == rules.ActionAddLabel {
				// A rule with a label that isn't there does nothing, and says nothing.
				if act.Label = ids[act.Label]; act.Label == "" {
					return fmt.Errorf("rule file: a label of the plan is missing")
				}
			}
			row.Actions = append(row.Actions, act)
		}
		if _, err := tx.CreateRule(ctx, row); err != nil {
			return err
		}
	}
	return nil
}

func ruleFileObject(r gmailfilter.Report) map[string]any {
	list := make([]map[string]any, 0, len(r.Rules))
	for _, one := range r.Rules {
		asks := make([]map[string]any, 0, len(one.Asks))
		for _, b := range one.Asks {
			asks = append(asks, map[string]any{"name": b.Name, "value": b.Value})
		}
		why := make([]map[string]any, 0, len(one.Why))
		for _, w := range one.Why {
			why = append(why, map[string]any{"reason": w.Code, "detail": nullableString(w.Detail)})
		}
		acts := make([]map[string]any, 0, len(one.Actions))
		for _, act := range one.Actions {
			acts = append(acts, map[string]any{"type": act.Type, "labelName": nullableString(act.Label)})
		}
		list = append(list, map[string]any{
			"state": one.State, "name": nullableString(one.Name), "filters": one.Filters, "criteria": asks,
			"actions": acts, "leftOut": append([]string{}, one.LeftOut...), "reasons": why,
		})
	}
	return map[string]any{"filters": r.Filters, "rules": list, "newLabels": append([]string{}, r.NewLabels...)}
}
