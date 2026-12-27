// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"testing"

	"mailroom/internal/store"
)

// NEGATIVE CONTROL: an EmailSubmission create for an ordinary message cannot
// ask for a null envelope sender, whatever it puts in the body. The flag is
// set only by the read receipt send path (createSubmissionAs).
func TestSubmissionRequestCannotAskForANullSender(t *testing.T) {
	id := store.NewULID().String()
	for name, body := range map[string]string{
		"extra property":        `{"emailId":"` + id + `","nullSender":true}`,
		"go field name":         `{"emailId":"` + id + `","NullSender":true}`,
		"snake case":            `{"emailId":"` + id + `","null_sender":true}`,
		"empty envelope sender": `{"emailId":"` + id + `","envelope":{"mailFrom":{"email":""},"rcptTo":[{"email":"a@example.com"}]}}`,
		"null envelope sender":  `{"emailId":"` + id + `","envelope":{"mailFrom":null,"rcptTo":[{"email":"a@example.com"}]}}`,
	} {
		req, serr := parseSubmitRequest(json.RawMessage(body))
		if serr != nil {
			// Not a pass: the control is only meaningful if the body parsed.
			t.Fatalf("%s: body was refused (%v), so the control proves nothing", name, serr)
		}
		if req.NullSender {
			t.Errorf("%s: parseSubmitRequest set NullSender from a client body", name)
		}
	}
}
