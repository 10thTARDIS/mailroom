// SPDX-License-Identifier: AGPL-3.0-only

package carddav

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"mailroom/internal/egress"
)

func TestParseLink(t *testing.T) {
	for in, want := range map[string]string{
		" webcal://Cal.Example.com/private-123/basic.ics?a=b#x ": "https://cal.example.com/private-123/basic.ics?a=b",
		"https://cal.example.com:8443/x.ics":                     "https://cal.example.com:8443/x.ics",
		"http://cal.example.com/x.ics":                           "",
		"cal.example.com/x.ics":                                  "",
		"https://ada:pw@cal.example.com/x.ics":                   "",
		"file:///etc/passwd":                                     "",
		"":                                                       "",
		"https://cal.example.com/" + strings.Repeat("a", 2000):   "",
	} {
		got := ""
		if u, err := ParseLink(in); err == nil {
			got = u.String()
		} else if !errors.Is(err, ErrLink) || in != "" && strings.Contains(err.Error(), in) {
			t.Errorf("%q: %v", in, err)
		}
		if got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

func TestReadLink(t *testing.T) {
	ctx := context.Background()
	f, tr := newFake(t)
	tr.feeds = func(string) Doer { return tr.public }
	const link = "webcal://cal.example.com/secret-123/basic.ics"
	seen := http.Header{}
	f.routes["cal.example.com/secret-123/basic.ics"] = func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		if r.Header.Get("If-None-Match") == `W/"1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `W/"1"`)
		_, _ = io.WriteString(w, "BEGIN:VCALENDAR")
	}
	got, err := tr.ReadLink(ctx, link, "")
	if err != nil || string(got.Body) != "BEGIN:VCALENDAR" || got.Mark != `etag:W/"1"` || got.Unchanged {
		t.Fatalf("%+v, %v", got, err)
	}
	if got, err = tr.ReadLink(ctx, link, got.Mark); err != nil || !got.Unchanged || got.Mark != `etag:W/"1"` {
		t.Errorf("asked again: %+v, %v", got, err)
	}
	if seen.Get("Authorization") != "" || seen.Get("Cookie") != "" {
		t.Errorf("sent %v", seen)
	}
	// By date, for a server without ETags.
	f.routes["cal.example.com/dated"] = func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		w.Header().Set("Last-Modified", "Mon, 05 Jan 2026 10:00:00 GMT")
	}
	if got, _ = tr.ReadLink(ctx, "https://cal.example.com/dated", ""); got.Mark != "date:Mon, 05 Jan 2026 10:00:00 GMT" {
		t.Errorf("mark %q", got.Mark)
	}
	if _, _ = tr.ReadLink(ctx, "https://cal.example.com/dated", got.Mark); seen.Get("If-Modified-Since") != "Mon, 05 Jan 2026 10:00:00 GMT" {
		t.Errorf("sent %v", seen)
	}
	// Redirects may leave the host, and never https.
	to := func(where string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, where, http.StatusFound) }
	}
	f.routes["cal.example.com/away"] = to("https://files.example.net/x.ics")
	f.routes["files.example.net/x.ics"] = func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "there") }
	f.routes["cal.example.com/plain"] = to("http://cal.example.com/x")
	f.routes["cal.example.com/round"] = to("/round")
	for status, path := range map[int]string{401: "/401", 403: "/403", 410: "/410", 500: "/500"} {
		f.routes["cal.example.com"+path] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }
	}
	f.routes["cal.example.com/304"] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(304) }
	if got, err := tr.ReadLink(ctx, "https://cal.example.com/away", ""); err != nil || string(got.Body) != "there" {
		t.Errorf("redirected: %+v, %v", got, err)
	}
	for path, want := range map[string]error{"plain": ErrInsecure, "round": ErrRedirects, "401": ErrLinkRefused, "403": ErrLinkRefused,
		"nowhere": ErrLinkRefused, "410": ErrLinkRefused, "304": ErrResponse} {
		if _, err := tr.ReadLink(ctx, "https://cal.example.com/"+path, ""); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", path, err, want)
		}
	}
	var se *StatusError
	if _, err := tr.ReadLink(ctx, "https://cal.example.com/500", ""); !errors.As(err, &se) || se.Status != 500 {
		t.Errorf("500: %v", err)
	}
}

type doerFunc func(*http.Request) (*http.Response, error)

func (f doerFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

// The link goes into no error, whatever went wrong: errors are logged.
func TestALinkIsInNoError(t *testing.T) {
	tr := &Transport{}
	for name, err := range map[string]error{
		"refused": &url.Error{Op: "Get", URL: "https://cal.example.com/secret-123", Err: errors.New("connection refused")},
		"nested":  &url.Error{Op: "Get", URL: "x", Err: &url.Error{Op: "Get", URL: "https://cal.example.com/secret-123", Err: io.EOF}},
		"text":    errors.New("could not get https://cal.example.com/secret-123"),
		"private": &url.Error{Op: "Get", URL: "https://cal.example.com/secret-123", Err: egress.ErrBlockedAddress},
	} {
		tr.feeds = func(string) Doer { return doerFunc(func(*http.Request) (*http.Response, error) { return nil, err }) }
		_, got := tr.ReadLink(context.Background(), "https://cal.example.com/secret-123", "")
		if got == nil || strings.Contains(got.Error(), "secret") || !strings.Contains(got.Error(), "cal.example.com") {
			t.Errorf("%s: %v", name, got)
		}
		if name == "nested" && !errors.Is(got, io.EOF) {
			t.Errorf("%s: %v doesn't say what went wrong", name, got)
		}
		if name == "private" && !errors.Is(got, ErrPrivateAddress) {
			t.Errorf("%s: %v", name, got)
		}
	}
	// The real transport refuses this server's own network.
	real := NewTransport([]string{"allowed.example.com"})
	if _, err := real.ReadLink(context.Background(), "https://127.0.0.1:1/x", ""); !errors.Is(err, ErrPrivateAddress) {
		t.Errorf("loopback: %v", err)
	}
	if real.feeds("allowed.example.com") == real.feeds("other.example.com") {
		t.Error("a host on the operator's list gets the same treatment as any other")
	}
	body := io.NopCloser(&failing{})
	tr.feeds = func(string) Doer {
		return doerFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: body, Header: http.Header{}}, nil
		})
	}
	if _, err := tr.ReadLink(context.Background(), "https://cal.example.com/", ""); !errors.Is(err, ErrFeedTooLarge) {
		t.Errorf("too large: %v", err)
	}
}

type failing struct{}

func (*failing) Read([]byte) (int, error) { return 0, egress.ErrTooLarge }
