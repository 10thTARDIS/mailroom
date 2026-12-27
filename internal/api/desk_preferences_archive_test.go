// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"testing"
)

// archiveMarksRead (#393) is validated in Go before the store is touched, so a
// bad value is refused without a transaction (a nil one here: reaching the
// store would panic, which is the negative control that validation runs first).
func TestDeskPreferencesArchiveMarksReadRejectsNonBoolean(t *testing.T) {
	for _, raw := range []string{
		`{"archiveMarksRead":"no"}`,
		`{"archiveMarksRead":1}`,
		`{"archiveMarksRead":null}`,
		`{"archiveMarksRead":{}}`,
	} {
		serr := updateDeskPreferences(context.Background(), nil, json.RawMessage(raw))
		if serr == nil {
			t.Errorf("%s: accepted, want invalidProperties", raw)
			continue
		}
		if serr.Type != setInvalidProps || len(serr.Properties) != 1 || serr.Properties[0] != "archiveMarksRead" {
			t.Errorf("%s: got %+v, want invalidProperties naming archiveMarksRead", raw, serr)
		}
	}
}

// readReceiptPolicy (#417) takes only "never" or "ask", validated before the
// store is touched (a nil tx panics if validation is skipped).
func TestDeskPreferencesReadReceiptPolicyRejectsOtherValues(t *testing.T) {
	for _, raw := range []string{
		`{"readReceiptPolicy":"always"}`,
		`{"readReceiptPolicy":""}`,
		`{"readReceiptPolicy":true}`,
		`{"readReceiptPolicy":null}`,
		`{"readReceiptPolicy":"ASK"}`,
	} {
		serr := updateDeskPreferences(context.Background(), nil, json.RawMessage(raw))
		if serr == nil {
			t.Errorf("%s: accepted, want invalidProperties", raw)
			continue
		}
		if serr.Type != setInvalidProps || len(serr.Properties) != 1 || serr.Properties[0] != "readReceiptPolicy" {
			t.Errorf("%s: got %+v, want invalidProperties naming readReceiptPolicy", raw, serr)
		}
	}
}

// language (#298) takes a well-formed BCP 47 tag, "pseudo" or null, validated before
// the store is touched (a nil tx panics if validation is skipped).
func TestDeskPreferencesLanguageRejectsOtherValues(t *testing.T) {
	for _, raw := range []string{
		`{"language":"english"}`,
		`{"language":"pt_BR"}`,
		`{"language":""}`,
		`{"language":"en-"}`,
		`{"language":7}`,
		`{"language":true}`,
		`{"language":["de"]}`,
		`{"language":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`,
	} {
		serr := updateDeskPreferences(context.Background(), nil, json.RawMessage(raw))
		if serr == nil {
			t.Errorf("%s: accepted, want invalidProperties", raw)
			continue
		}
		if serr.Type != setInvalidProps || len(serr.Properties) != 1 || serr.Properties[0] != "language" {
			t.Errorf("%s: got %+v, want invalidProperties naming language", raw, serr)
		}
	}
}
