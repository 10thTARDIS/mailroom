// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mailroom/internal/servertext"
	"mailroom/internal/servertext/pseudotest"
)

// The issue's "done when", for the sign-in surface: every variant of the page,
// rendered in the pseudo-locale, has no plain English in it. A phrase written into
// the template or the handler instead of the catalog shows up here.
func TestSignInPageSaysEverythingThroughTheCatalog(t *testing.T) {
	page := testPage(t)
	dev, err := NewPage(PageConfig{DevAuth: true})
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		p      *Page
		target string
	}{
		"plain":           {page, "/auth/login?pseudo"},
		"denied":          {page, "/auth/login?pseudo&error=" + ErrorDenied},
		"expired":         {page, "/auth/login?pseudo&error=" + ErrorExpired},
		"failed":          {page, "/auth/login?pseudo&error=" + ErrorFailed},
		"unprovisionable": {page, "/auth/login?pseudo&error=" + ErrorUnprovisionable},
		"signed out":      {page, "/auth/login?pseudo&notice=" + NoticeSignedOut},
		"dev-auth":        {dev, "/auth/login?pseudo"},
	}
	for name, c := range cases {
		body := render(t, c.p, c.target).Body.String()
		pseudotest.AssertHTML(t, "sign-in "+name, body, "Mailroom")
		if !strings.Contains(body, "Sign in") && !strings.Contains(body, "Šíĝñ") {
			t.Errorf("sign-in %s: the pseudo page lost its sign-in words:\n%s", name, body)
		}
	}
}

// NEGATIVE CONTROL: the check can see the failure it claims to exclude. The same
// page with one sentence hard-coded in English is reported, and so is the page
// rendered in English (where every phrase is plain).
func TestPseudoCheckSeesAHardCodedSentence(t *testing.T) {
	body := render(t, testPage(t), "/auth/login?pseudo").Body.String()
	if got := pseudotest.HTMLProblems(body, "Mailroom"); len(got) != 0 {
		t.Fatalf("the clean pseudo page is already reported: %v", got)
	}
	broken := strings.Replace(body, `<p class="sub">`, `<p class="sub">This sentence skipped the catalog. `, 1)
	if got := pseudotest.HTMLProblems(broken, "Mailroom"); len(got) != 1 || !strings.Contains(got[0], "skipped the catalog") {
		t.Errorf("a hard-coded sentence was not reported exactly once: %v", got)
	}
	english := render(t, testPage(t), "/auth/login").Body.String()
	if got := pseudotest.HTMLProblems(english, "Mailroom"); len(got) < 5 {
		t.Errorf("the English page should report its plain phrases, got %v", got)
	}
}

// Before sign-in there is no saved language: the browser's Accept-Language decides,
// then English. Accept-Language never selects the development pseudo-locale.
func TestSignInPageFollowsTheBrowserLanguage(t *testing.T) {
	defer servertext.Register("de", map[string]string{"signin.heading": "Anmelden", "signin.button": "Jetzt anmelden"})()
	get := func(accept, target string) (string, string) {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		if accept != "" {
			req.Header.Set("Accept-Language", accept)
		}
		rec := httptest.NewRecorder()
		testPage(t).Handler(rec, req)
		if rec.Header().Get("Vary") != "Accept-Language" {
			t.Errorf("a page that depends on Accept-Language must say so with Vary, got %q", rec.Header().Get("Vary"))
		}
		return rec.Body.String(), target
	}
	body, _ := get("de-AT, en;q=0.5", "/auth/login")
	if !strings.Contains(body, `<html lang="de">`) || !strings.Contains(body, "Jetzt anmelden") || !strings.Contains(body, "Anmelden") {
		t.Errorf("German browser did not get the German page:\n%s", body)
	}
	// A key German lacks is English, one key at a time.
	if !strings.Contains(body, "Your mail, on hardware you control.") {
		t.Errorf("an untranslated key did not fall back to English")
	}
	body, _ = get("fr", "/auth/login")
	if !strings.Contains(body, `<html lang="en">`) || strings.Contains(body, "Anmelden") {
		t.Errorf("a language with no words did not fall back to English")
	}
	body, _ = get("pseudo", "/auth/login")
	if strings.Contains(body, "Šíĝñ") {
		t.Errorf("Accept-Language selected the development pseudo-locale")
	}
}

func TestTooLongAuthorizePageIsTranslated(t *testing.T) {
	get := func(target, accept string) string {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		if accept != "" {
			req.Header.Set("Accept-Language", accept)
		}
		return authorizeTooLongPage(req)
	}
	pseudotest.AssertHTML(t, "authorize too long", get("/oauth/authorize?pseudo", "")+strings.Repeat(" ", 200), "Mailroom")
	if got := get("/oauth/authorize", "pseudo"); !strings.Contains(got, "too long") {
		t.Errorf("a browser cannot select pseudo, so this page stays English:\n%s", got)
	}
	defer servertext.Register("de", map[string]string{"server.page.tooLongHeading": "Diese Anfrage ist zu lang"})()
	if got := get("/oauth/authorize", "de"); !strings.Contains(got, "Diese Anfrage ist zu lang") || !strings.Contains(got, `lang="de"`) {
		t.Errorf("German browser did not get the German page:\n%s", got)
	}
}
