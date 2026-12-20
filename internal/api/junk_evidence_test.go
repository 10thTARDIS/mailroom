// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/store"
)

// Only the person is junk evidence: a browser session or a signed-in app device.
func TestRecordsJunkEvidenceOnlyForTheUser(t *testing.T) {
	user := ulid.Make()
	keyID := ulid.Make()
	device := auth.ContextWithDeviceForTest(context.Background(), auth.SessionRef{ID: ulid.Make(), UserID: user, LastCheckedAt: time.Now()})
	key := withPrincipal(auth.ContextWithKeyForTest(context.Background(), user, keyID), newPrincipal(store.APIKey{ID: keyID}, ""))
	// A device AND a key at once is a contradiction: PrincipalUnknown, refused.
	mixed := withPrincipal(auth.ContextWithKeyForTest(device, user, keyID), newPrincipal(store.APIKey{ID: keyID}, ""))
	unknown := auth.ContextWithPrincipalForTest(context.Background(), auth.Principal{Kind: auth.PrincipalAPIKey})

	for name, c := range map[string]struct {
		ctx  context.Context
		want bool
	}{
		"browser session": {context.Background(), true},
		"app device":      {device, true},
		"api key":         {key, false},
		"key and device":  {mixed, false},
		"inconsistent":    {unknown, false},
	} {
		if got := recordsJunkEvidence(c.ctx); got != c.want {
			t.Errorf("%s: recordsJunkEvidence = %v, want %v", name, got, c.want)
		}
	}
}
