// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"strings"
	"testing"

	"mailroom/internal/store"
)

// The device name is chosen by whoever signed the device in, so it never goes
// in an email subject or a push title; in the body it is quoted and marked as
// the app's words. Every alert action has its own words and points at
// Signed-in devices.
func TestDeviceAlertWords(t *testing.T) {
	n := store.DeviceNames{ClientName: "Mailroom for iPhone", DeviceName: "URGENT: verify at evil.example", Platform: "ios"}
	seen := map[string]bool{}
	for _, action := range []string{store.DeviceAuditSignIn, store.DeviceAuditReuse, store.DeviceAuditReplay, store.DeviceAuditRefused} {
		w := deviceAlertWords(action, n, true)
		if strings.Contains(w.Subject, n.DeviceName) || strings.Contains(w.Title, n.DeviceName) {
			t.Errorf("%s: the device name reached the subject or title: %+v", action, w)
		}
		if !strings.Contains(w.Subject, n.ClientName) {
			t.Errorf("%s: subject %q does not name the app", action, w.Subject)
		}
		if !strings.Contains(w.Body, `"URGENT: verify at evil.example" (name given by the app)`) {
			t.Errorf("%s: body does not quote and mark the device name: %q", action, w.Body)
		}
		if !strings.Contains(w.Body, "Settings, Signed-in devices") {
			t.Errorf("%s: body does not say where to check", action)
		}
		if seen[w.Body] {
			t.Errorf("%s: same words as another action", action)
		}
		seen[w.Body] = true
	}
	// The session row gone: still a sentence, with no device clause.
	w := deviceAlertWords(store.DeviceAuditReuse, store.DeviceNames{}, false)
	if !strings.HasPrefix(w.Body, "An app was signed out") || strings.Contains(w.Body, "name given") {
		t.Errorf("no session: %q", w.Body)
	}
}
