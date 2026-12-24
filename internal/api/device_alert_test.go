// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"strings"
	"testing"

	"mailroom/internal/servertext"
	"mailroom/internal/servertext/pseudotest"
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
		w := deviceAlertWords(servertext.EnglishLocale, action, n, true)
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
	// The app gave no device name: the app is named, with no device clause.
	unnamed := deviceAlertWords(servertext.EnglishLocale, store.DeviceAuditSignIn, store.DeviceNames{ClientName: "Mailroom for iPhone"}, true)
	if !strings.HasPrefix(unnamed.Body, "Mailroom for iPhone was signed in") || strings.Contains(unnamed.Body, "name given") {
		t.Errorf("unnamed device: %q", unnamed.Body)
	}
	// The session row gone: still a sentence, with no device clause.
	w := deviceAlertWords(servertext.EnglishLocale, store.DeviceAuditReuse, store.DeviceNames{}, false)
	if !strings.HasPrefix(w.Body, "An app was signed out") || strings.Contains(w.Body, "name given") {
		t.Errorf("no session: %q", w.Body)
	}
}

// The issue's "done when", for the email and the push: every alert, rendered in the
// pseudo-locale, has no plain English in its title, subject or body. Only the app's
// name and the device's own name (the app's words, quoted) are outside the catalog.
func TestDeviceAlertSaysEverythingThroughTheCatalog(t *testing.T) {
	loc := servertext.Negotiate("pseudo", "")
	n := store.DeviceNames{ClientName: "Mailroom for iPhone", DeviceName: "Kitchen iPad", Platform: "ios"}
	allowed := []string{"Mailroom for iPhone", `"Kitchen iPad"`}
	for _, action := range []string{store.DeviceAuditSignIn, store.DeviceAuditReuse, store.DeviceAuditReplay,
		store.DeviceAuditDPoPMismatch, store.DeviceAuditRefused} {
		for _, found := range []bool{true, false} {
			w := deviceAlertWords(loc, action, n, found)
			if !found {
				// No session row: the app is "An app", from the catalog, so no outside values.
				allowed = []string{}
			}
			pseudotest.AssertText(t, action+" title", w.Title, allowed...)
			pseudotest.AssertText(t, action+" subject", w.Subject, allowed...)
			pseudotest.AssertText(t, action+" body", w.Body, allowed...)
			if found && !strings.Contains(w.Body, `"Kitchen iPad"`) {
				t.Errorf("%s: the device name is missing from the body", action)
			}
			allowed = []string{"Mailroom for iPhone", `"Kitchen iPad"`}
		}
	}
	// NEGATIVE CONTROL: the English words are reported, so a sentence that skipped the
	// catalog would be.
	en := deviceAlertWords(servertext.EnglishLocale, store.DeviceAuditSignIn, n, true)
	if got := pseudotest.TextProblems(en.Body, allowed...); len(got) < 3 {
		t.Errorf("the English body should report its plain lines, got %v", got)
	}
}

// The alert is written in the language the user saved; English is the English it was.
func TestDeviceAlertEnglishIsUnchanged(t *testing.T) {
	n := store.DeviceNames{ClientName: "Mailroom for iPhone", DeviceName: "Kitchen iPad"}
	w := deviceAlertWords(servertext.EnglishLocale, store.DeviceAuditSignIn, n, true)
	if w.Subject != "Mailroom: Mailroom for iPhone was signed in" || w.Title != "A new device signed in" {
		t.Errorf("subject/title changed: %q / %q", w.Subject, w.Title)
	}
	want := "Mailroom for iPhone was signed in to your Mailroom on the device called \"Kitchen iPad\" (name given by the app).\n\n" +
		"If this was you, there is nothing to do. If it was not, sign it out now and change your password with your sign-in provider.\n\n" +
		"You can see and sign out every signed-in device in Mailroom: Settings, Signed-in devices."
	if w.Body != want {
		t.Errorf("body changed:\n%q\nwant\n%q", w.Body, want)
	}
}
