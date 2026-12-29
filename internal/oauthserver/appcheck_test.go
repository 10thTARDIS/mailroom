// SPDX-License-Identifier: AGPL-3.0-only

package oauthserver

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// site is a website: a path and what it answers. "type|header: value|body" per path.
type site map[string]string

func (s site) Do(r *http.Request) (*http.Response, error) {
	resp := &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: r}
	answer, ok := s[r.URL.Path]
	if !ok {
		return resp, nil
	}
	parts := strings.SplitN(answer, "|", 3)
	resp.StatusCode = 200
	if to, moved := strings.CutPrefix(parts[0], "->"); moved {
		resp.StatusCode = 302
		resp.Header.Set("Location", to)
		return resp, nil
	}
	resp.Header.Set("Content-Type", parts[0])
	if k, v, ok := strings.Cut(parts[1], ": "); ok {
		resp.Header.Set(k, v)
	}
	resp.Body = io.NopCloser(strings.NewReader(parts[2]))
	return resp, nil
}

const (
	appDoc    = "https://apps.example.com/mailroom/app.json"
	goodPage  = `<!doctype html><title>Open this in the app</title><script>history.replaceState(null, '', location.pathname);</script><p>Open this. <a href="https://help.example.org/x">Help</a><img src="/logo.png"><img src="data:image/png;base64,AA">`
	goodDoc   = `{"client_id":"` + appDoc + `","client_name":"My Mailroom","application_type":"native","redirect_uris":["https://apps.example.com/mailroom/return"]}`
	androidOK = `[{"relation":["delegate_permission/common.handle_all_urls"],"target":{"namespace":"android_app","package_name":"com.example.mailroom","sha256_cert_fingerprints":["FP"]}}]`
	appleOK   = `{"applinks":{"details":[{"appIDs":["ABCDE12345.com.example.mailroom"],"components":[{"/":"/mailroom/return*"}]}]}}`
)

func goodSite() site {
	return site{
		"/mailroom/app.json":                      "application/json||" + goodDoc,
		"/mailroom/return":                        "text/html; charset=utf-8|Referrer-Policy: no-referrer|" + goodPage,
		"/.well-known/assetlinks.json":            "application/json||" + strings.Replace(androidOK, "FP", strings.Repeat("AB:", 31)+"0F", 1),
		"/.well-known/apple-app-site-association": "application/json||" + appleOK,
	}
}

func TestCheckAppPasses(t *testing.T) {
	c := CheckApp(t.Context(), goodSite(), appDoc, false)
	if !c.OK() || c.Name != "My Mailroom" || c.Pin != RedirectsPin([]string{"https://apps.example.com/mailroom/return"}) {
		t.Fatalf("%+v", c)
	}
	// One of the two phones is enough.
	s := goodSite()
	delete(s, "/.well-known/apple-app-site-association")
	if c := CheckApp(t.Context(), s, appDoc, false); !c.OK() {
		t.Errorf("Android alone: %+v", c)
	}
	// A script of its own may do it, from a file.
	s = goodSite()
	s["/mailroom/return"] = "text/html|Referrer-Policy: unsafe-url, no-referrer, made-up|<script src=clear.js></script>"
	s["/mailroom/clear.js"] = "text/javascript||// see https://docs.example.org\nhistory.replaceState(null, '', '/')"
	if c := CheckApp(t.Context(), s, appDoc, false); !c.OK() {
		t.Errorf("a script in a file: %+v", c)
	}
	// Addresses in the page start where <base> says.
	s["/mailroom/return"] = "text/html|Referrer-Policy: no-referrer|<base href=/files/><script src=clear.js></script>"
	s["/files/clear.js"] = "text/javascript||history.replaceState(null, '', '/')"
	delete(s, "/mailroom/clear.js")
	if c := CheckApp(t.Context(), s, appDoc, false); !c.OK() {
		t.Errorf("a script below <base>: %+v", c)
	}
	// Apple's older form.
	s = goodSite()
	s["/.well-known/apple-app-site-association"] = `application/json||{"applinks":{"details":[{"appID":"ABCDE12345.com.example.mailroom","paths":["NOT /other/*","/mailroom/*"]}]}}`
	if c := CheckApp(t.Context(), s, appDoc, false); !c.OK() {
		t.Errorf("Apple's older form: %+v", c)
	}
	// A scheme of its own needs no page.
	s = site{"/mailroom/app.json": "application/json||" + strings.Replace(goodDoc, "https://apps.example.com/mailroom/return", "com.example.apps:/return", 1)}
	if c := CheckApp(t.Context(), s, appDoc, true); !c.OK() {
		t.Errorf("a scheme of its own: %+v", c)
	}
	if c := CheckApp(t.Context(), s, appDoc, false); c.OK() || c.Pin != "" {
		t.Errorf("a scheme of its own, not allowed: %+v", c)
	}
}

func TestCheckAppFinds(t *testing.T) {
	page := func(html string) string { return "text/html|Referrer-Policy: no-referrer|" + html }
	const clear = `<script>history.replaceState(null,'','/')</script>`
	for name, x := range map[string]struct{ path, answer, says string }{
		"a redirect on another host": {"/mailroom/app.json", "application/json||" + strings.Replace(goodDoc, "apps.example.com/mailroom/return", "evil.example.org/return", 1), "is refused"},
		"another client_id":          {"/mailroom/app.json", "application/json||" + strings.Replace(goodDoc, "app.json", "other.json", 1), "different client_id"},
		"no document":                {"/mailroom/app.json", "text/html||x", "not JSON"},

		"no policy":               {"/mailroom/return", "text/html||" + goodPage, "must send Referrer-Policy"},
		"a leaking policy":        {"/mailroom/return", "text/html|Referrer-Policy: no-referrer, origin|" + goodPage, `sends "origin"`},
		"a policy in the page":    {"/mailroom/return", page(goodPage + `<meta name=referrer content=unsafe-url>`), "inside the page"},
		"a policy on a link":      {"/mailroom/return", page(goodPage + `<a href=/ referrerpolicy=origin>x</a>`), "inside the page"},
		"a redirect":              {"/mailroom/return", "->https://apps.example.com/", "sends the browser on"},
		"no page":                 {"/mailroom/return", "application/json||{}", "not a web page"},
		"no script":               {"/mailroom/return", page("<p>Open this"), "no script that removes"},
		"only a comment":          {"/mailroom/return", page("<script>/* replaceState */</script>"), "no script that removes"},
		"a foreign script":        {"/mailroom/return", page(goodPage + `<script src="//cdn.example.org/a.js"></script>`), "cdn.example.org"},
		"a foreign picture":       {"/mailroom/return", page(goodPage + `<img src=https://cdn.example.org/a.png>`), "cdn.example.org"},
		"a foreign srcset":        {"/mailroom/return", page(goodPage + `<img srcset="/a.png 1x, https://cdn.example.org/b.png 2x">`), "cdn.example.org"},
		"a foreign style sheet":   {"/mailroom/return", page(goodPage + `<link rel=stylesheet href=https://fonts.example.org/css>`), "fonts.example.org"},
		"a foreign font":          {"/mailroom/return", page(goodPage + `<style>@font-face{src:url("https://fonts.example.org/f")}</style>`), "fonts.example.org"},
		"a foreign style":         {"/mailroom/return", page(goodPage + `<p style="background:url(//cdn.example.org/x)">`), "cdn.example.org"},
		"a foreign frame":         {"/mailroom/return", page(goodPage + `<iframe srcdoc="<img src='https://cdn.example.org/x'>">`), "cdn.example.org"},
		"a foreign form":          {"/mailroom/return", page(goodPage + `<form action=https://a.example.org>`), "a.example.org"},
		"a refresh":               {"/mailroom/return", page(goodPage + `<meta http-equiv=refresh content="0; url=https://a.example.org/">`), "a.example.org"},
		"a base":                  {"/mailroom/return", page(`<base href=https://a.example.org/>` + clear + `<img src=x.png>`), "a.example.org"},
		"a script that calls":     {"/mailroom/return", page(goodPage + `<script>fetch("https://a.example.org/?"+location.search)</script>`), "a.example.org in a script"},
		"an attribute that calls": {"/mailroom/return", page(goodPage + `<p onclick="fetch('https://a.example.org/')">`), "a.example.org in a script"},
		"the same host in clear":  {"/mailroom/return", page(goodPage + `<img src=http://apps.example.com/a.png>`), "http://apps.example.com"},
		"a missing script":        {"/mailroom/return", page(clear + `<script src=gone.js></script>`), "can't be read"},

		"a bad fingerprint":     {"/.well-known/assetlinks.json", "application/json||" + androidOK, "fingerprint"},
		"no app for Android":    {"/.well-known/assetlinks.json", "application/json||[]", "lets no app"},
		"another relation":      {"/.well-known/assetlinks.json", "application/json||" + strings.Replace(strings.Replace(androidOK, "handle_all_urls", "get_login_creds", 1), "FP", strings.Repeat("AB:", 31)+"0F", 1), "lets no app"},
		"no app for the iPhone": {"/.well-known/apple-app-site-association", "application/json||{}", "names no app"},
		"an older exclusion":    {"/.well-known/apple-app-site-association", `application/json||{"applinks":{"details":[{"appID":"ABCDE12345.com.example.mailroom","paths":["NOT /mailroom/*","*"]}]}}`, "no app may open"},
		"a wrong type":          {"/.well-known/assetlinks.json", "text/plain||[]", "must be application/json"},
		"a moved file":          {"/.well-known/apple-app-site-association", "->/x", "follow no redirect"},
		"another path":          {"/.well-known/apple-app-site-association", "application/json||" + strings.Replace(appleOK, "/mailroom/return*", "/other/*", 1), "no app may open"},
		"an excluded path":      {"/.well-known/apple-app-site-association", "application/json||" + strings.Replace(appleOK, `[{"/"`, `[{"/":"*","exclude":true},{"/"`, 1), "no app may open"},
		"no team":               {"/.well-known/apple-app-site-association", "application/json||" + strings.Replace(appleOK, "ABCDE12345.", "", 1), "team id"},
		"a query is asked for":  {"/.well-known/apple-app-site-association", "application/json||" + strings.Replace(appleOK, `return*"`, `return*","?":{"x":"1"}`, 1), "no app may open"},
	} {
		s := goodSite()
		s[x.path] = x.answer
		c := CheckApp(t.Context(), s, appDoc, false)
		said := ""
		for _, f := range c.Findings {
			if !f.OK {
				said += f.Text + "\n"
			}
		}
		if !strings.Contains(said, x.says) || strings.Count(said, "\n") != 1 {
			t.Errorf("%s: want one finding with %q, got:\n%s", name, x.says, said)
		}
	}
	s := goodSite()
	delete(s, "/.well-known/apple-app-site-association")
	delete(s, "/.well-known/assetlinks.json")
	if c := CheckApp(t.Context(), s, appDoc, false); c.OK() {
		t.Error("no file for any phone passes")
	}
}

// The check may not become a way to look around in the server's own network.
func TestTheAppCheckKeepsToPublicAddresses(t *testing.T) {
	for _, id := range []string{"https://127.0.0.1/app.json", "https://169.254.169.254/latest/app.json", "https://10.0.0.1/app.json"} {
		c := CheckApp(t.Context(), NewAppCheckClient(false), id, false)
		if c.OK() || !strings.Contains(c.Findings[0].Text, "not publicly routable") {
			t.Errorf("%s: %+v", id, c)
		}
	}
	if c := CheckApp(t.Context(), NewAppCheckClient(true), "https://169.254.169.254/latest/app.json", false); c.OK() {
		t.Error("link-local is reached when private addresses are allowed")
	}
}
