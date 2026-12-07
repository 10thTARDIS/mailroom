// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/attachtext"
)

// AttachmentSearch/getStatus: how far "Search inside attachments" has got, for the
// plain-words progress line in Settings (ADR-058 §9). Read-only, the caller's own
// attachments only (a UserTx under RLS), and COUNTS ONLY: no file name, no text, no
// message id leaves it. A Mailroom extension under the desk capability, closed to
// API keys. The switch itself is the `attachmentSearchEnabled` property of
// DeskPreferences, like learnedPlacementEnabled.
func (a *API) attachmentSearchGetStatus(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string `json:"accountId"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	st, err := attachtext.ReadStatus(ctx, a.store, userID, attachtext.DefaultPerMinute)
	if err != nil {
		return nil, &MethodError{Type: errServerFail, Description: "cannot read attachment search progress"}
	}
	reasons := map[string]int64{}
	for k, v := range st.RefusedByReason {
		reasons[k] = v
	}
	out := map[string]any{
		"accountId":        userID.String(),
		"enabled":          st.Enabled,
		"total":            st.Candidates,
		"searched":         st.Searched,
		"extracted":        st.Extracted,
		"refused":          st.Refused,
		"failed":           st.Failed,
		"pending":          st.Pending,
		"refusedByReason":  reasons,
		"estimatedMinutes": st.EstimatedMinutes,
	}
	return mustMarshal(out), nil
}
