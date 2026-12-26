// SPDX-License-Identifier: AGPL-3.0-only

package syncrunner

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/servertext"
	"mailroom/internal/store"
)

// The payload is exactly the file that the service worker's test shows and presses
// (web/src/app/sw.test.ts). The two sides are different languages with no shared type,
// so a renamed field would otherwise leave both tests green and every button dead.
func TestMessagePayloadIsWhatTheServiceWorkerReads(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/app/pushMessage.testdata.json")
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := json.Compact(&want, raw); err != nil {
		t.Fatal(err)
	}
	got, err := messagePayload(servertext.EnglishLocale, store.PushMessage{
		ID: ulid.MustParse("01J0EXAMP1EMESSAGE00000000"), FromName: "Ann", FromAddress: "ann@example.com", Subject: "Lunch",
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want.String() {
		t.Errorf("payload\n got %s\nwant %s", got, want.String())
	}
}
