// SPDX-License-Identifier: AGPL-3.0-only

package oauthserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mailroom/internal/servertext"
	"mailroom/internal/servertext/pseudotest"
	"mailroom/internal/store"
)

var pseudo = servertext.Negotiate("pseudo", "")

// What the sample pages show that is not Mailroom's own words: the names and
// addresses of the app, the person's accounts and the raw scope names.
func sampleOutsideValues() []string {
	out := []string{"Example Assistant", "Unverified Tool", "Mailroom for iPhone", "Mailroom for Android", "app.example.com",
		"apps.example.com", "tool.example.com", "127.0.0.1", "Kitchen iPad", "Work phone", "Personal", "Work", "admin:all", "req-0123"}
	return append(out, testClosedSet...)
}

// The issue's "done when", for the approval and error pages: each page, rendered
// in the pseudo-locale, has no plain English left in it.
func TestApprovalAndErrorPagesSayEverythingThroughTheCatalog(t *testing.T) {
	for name, render := range consentSamplesIn(pseudo) {
		w := httptest.NewRecorder()
		render(w)
		pseudotest.AssertHTML(t, name, w.Body.String(), sampleOutsideValues()...)
		if !strings.Contains(w.Body.String(), `<html lang="en">`) {
			t.Errorf("%s: the pseudo-locale is English text and should say lang=en", name)
		}
		if w.Header().Get("Vary") != "Accept-Language" {
			t.Errorf("%s: a page that depends on Accept-Language must say Vary", name)
		}
	}
}

// The messages the handlers put on these pages are catalog keys too.
func TestEveryErrorMessageIsInTheCatalog(t *testing.T) {
	for _, k := range []string{"server.error.formUnreadable", "server.error.approvalInvalid", "server.error.approvalExpired",
		"server.error.tooManyAttempts", "server.error.fault", "server.error.faultShort", "server.error.pageFailed",
		"server.error.returnInvalid", "server.error.otherAccount", "server.error.returnNotRegistered", "server.error.providerIncomplete",
		"server.error.clientNotRegistered", "server.error.clientMissing", "server.error.clientUnverified",
		"server.error.clientRateLimited", "server.error.clientPinChanged"} {
		if got := pseudo.T(k); got == k || pseudotest.TextProblems(got) != nil {
			t.Errorf("%s in the pseudo-locale = %q", k, got)
		}
	}
	// A refused client reaches the page as a message in the reader's language.
	e := errClient{key: "server.error.clientRateLimited"}
	if pseudotest.TextProblems(e.text(pseudo)) != nil || !strings.Contains(e.Error(), "Too many applications") {
		t.Errorf("errClient: pseudo %q, English %q", e.text(pseudo), e.Error())
	}
	// The parameterized ones keep their values.
	if got := pseudo.T("server.error.repeatsParam", "name", "scope"); !strings.Contains(got, "(scope)") {
		t.Errorf("repeatsParam lost its parameter: %q", got)
	}
}

// The typed confirmation is the translated phrase, and the English one still works.
func TestTypedConfirmationAcceptsTheShownPhraseAndEnglish(t *testing.T) {
	defer servertext.Register("de", map[string]string{"server.consent.ackPhrase": "senden und loeschen"})()
	de := servertext.Negotiate("de", "")
	s := testServer()
	post := func(ack string) string {
		form := "scope=mail:send&scope=mail:delete&accounts_mode=all&rate=60&budget=500&ack=" + strings.ReplaceAll(ack, " ", "+")
		r := httptest.NewRequest(http.MethodPost, "/oauth/consent", strings.NewReader(form))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		_ = r.ParseForm()
		_, msg := s.parseDecision(r, de, store.OAuthRequest{ClientID: "c", ClientName: "n"}, s.ceiling())
		return msg
	}
	for _, ok := range []string{"senden und loeschen", "Senden  und LOESCHEN", "send and delete"} {
		if msg := post(ok); msg != "" {
			t.Errorf("%q was refused: %s", ok, msg)
		}
	}
	// NEGATIVE CONTROL: a wrong phrase is refused, in the reader's language.
	if msg := post("yes"); msg != de.T("server.consent.ackRequired", "phrase", "senden und loeschen") || !strings.Contains(msg, "senden und loeschen") {
		t.Errorf("a wrong phrase gave %q", msg)
	}
}

// NEGATIVE CONTROL: the check sees a hard-coded sentence on these pages. The page
// below is the real pseudo page with one English sentence added next to a
// translated one, which the check must report; an untouched page is clean.
func TestPseudoCheckSeesAHardCodedSentenceOnTheApprovalPage(t *testing.T) {
	w := httptest.NewRecorder()
	consentSamplesIn(pseudo)["consent-readonly"](w)
	page := w.Body.String()
	if got := pseudotest.HTMLProblems(page, sampleOutsideValues()...); len(got) != 0 {
		t.Fatalf("the clean page is already reported: %v", got)
	}
	broken := strings.Replace(page, `<p class="hint" id="rate-help">`, `<p class="hint" id="rate-help">Per minute. `, 1)
	if got := pseudotest.HTMLProblems(broken, sampleOutsideValues()...); len(got) != 1 || !strings.Contains(got[0], "Per minute.") {
		t.Errorf("a hard-coded sentence was not reported: %v", got)
	}
	// The same page in English is reported throughout: nothing is plain by accident.
	w = httptest.NewRecorder()
	consentSamples()["consent-readonly"](w)
	if got := pseudotest.HTMLProblems(w.Body.String(), sampleOutsideValues()...); len(got) < 10 {
		t.Errorf("the English page should report its plain phrases, got %d", len(got))
	}
}

// Without a store the language is the browser's: the signed-in setting needs one
// (its read is covered by the integration test), and Accept-Language still works.
func TestLocaleForFollowsTheBrowserWithoutASetting(t *testing.T) {
	defer servertext.Register("de", map[string]string{"server.consent.deny": "Ablehnen"})()
	r := httptest.NewRequest(http.MethodGet, "/oauth/authorize", nil)
	r.Header.Set("Accept-Language", "de-CH, en;q=0.5")
	if got := testServer().localeFor(r, [16]byte{}).Tag(); got != "de" {
		t.Errorf("localeFor = %q, want de", got)
	}
}

// Every platform an app may name has a label in the catalog, including the one for
// a platform the closed set does not list.
func TestEveryPlatformHasALabel(t *testing.T) {
	for code := range platformCodes {
		key := platformKey(code)
		if !servertext.Has(key) {
			t.Errorf("platform %q: no catalog key %q", code, key)
		}
	}
	if platformKey("plan9") != "server.app.platform.unlisted" {
		t.Errorf("an unlisted platform is %q", platformKey("plan9"))
	}
}
