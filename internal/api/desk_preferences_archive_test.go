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
