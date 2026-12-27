// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"testing"

	"mailroom/internal/store"
)

// Junk feedback through learning folders on the Account object (#414).

func TestAccountObjectCarriesLearningFolders(t *testing.T) {
	j, n := store.NewULID(), store.NewULID()
	a := store.Account{ID: store.NewULID(), ProviderProfile: "fastmail", LearnJunkMailboxID: &j}
	o := accountObject(a, nil, false, nil)
	if o["learnAsJunkMailboxId"] != j.String() || o["learnAsNotJunkMailboxId"] != nil || o["junkFeedbackEnabled"] != false {
		t.Fatalf("one folder set: %v %v %v, want the id, null, and not enabled",
			o["learnAsJunkMailboxId"], o["learnAsNotJunkMailboxId"], o["junkFeedbackEnabled"])
	}
	a.LearnNotJunkMailboxID = &n
	if o := accountObject(a, nil, false, nil); o["junkFeedbackEnabled"] != true {
		t.Errorf("both folders set: junkFeedbackEnabled = %v, want true", o["junkFeedbackEnabled"])
	}
	sug := o["learnFolderSuggestions"].(map[string]any)
	if got := sug["asJunk"].([]string); len(got) == 0 {
		t.Errorf("fastmail suggestions = %v, want its learning folder names", sug)
	}
	generic := accountObject(store.Account{ID: store.NewULID(), ProviderProfile: "generic"}, nil, false, nil)
	if got := generic["learnFolderSuggestions"].(map[string]any)["asJunk"].([]string); len(got) != 0 {
		t.Errorf("a provider without learning folders suggests %v", got)
	}
}

func TestAccountPatchLearningFolders(t *testing.T) {
	api := &API{}
	id := store.NewULID().String()
	prep := func(patch string) preparedUpdate {
		return api.prepareAccountUpdate(context.Background(), store.NewULID(), store.NewULID().String(), json.RawMessage(patch))
	}

	pu := prep(`{"learnAsJunkMailboxId":"` + id + `","learnAsNotJunkMailboxId":null}`)
	if pu.err != nil || !pu.patch.SetLearnJunk || pu.patch.LearnJunkMailboxID == nil || pu.patch.LearnJunkMailboxID.String() != id ||
		!pu.patch.SetLearnNotJunk || pu.patch.LearnNotJunkMailboxID != nil {
		t.Fatalf("patch = %+v err %v, want junk set and not-junk cleared", pu.patch, pu.err)
	}
	// An omitted property is left alone.
	if pu := prep(`{"notifyPush":true}`); pu.patch.SetLearnJunk || pu.patch.SetLearnNotJunk {
		t.Errorf("an unrelated patch touched the learning folders: %+v", pu.patch)
	}
	for _, bad := range []string{
		`{"learnAsJunkMailboxId":"not-an-id"}`,
		`{"learnAsNotJunkMailboxId":7}`,
		`{"junkFeedbackEnabled":true}`,
		`{"learnFolderSuggestions":{}}`,
	} {
		if pu := prep(bad); pu.err == nil || pu.err.Type != setInvalidProps {
			t.Errorf("%s: err = %+v, want invalidProperties", bad, pu.err)
		}
	}
}
