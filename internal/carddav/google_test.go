// SPDX-License-Identifier: AGPL-3.0-only

package carddav

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"mailroom/internal/xoauth2"
)

// tokens hands out its list in turn, moving on when one is refused.
type tokens struct {
	list     []string
	rejected []string
	err      error
}

func (s *tokens) Token(context.Context) (xoauth2.Secret, error) {
	if s.err != nil {
		return "", s.err
	}
	return xoauth2.Secret(s.list[0]), nil
}

func (s *tokens) Reject(t xoauth2.Secret) {
	s.rejected = append(s.rejected, t.Reveal())
	if len(s.list) > 1 {
		s.list = s.list[1:]
	}
}

const googleHost = "www.googleapis.com"

// google lays out what Google's guide describes, for one token.
func (f *fake) google(good string) (auth *[]string) {
	auth = &[]string{}
	guard := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			*auth = append(*auth, r.Header.Get("Authorization"))
			if r.Header.Get("Authorization") != "Bearer "+good {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
	const me = "/carddav/v1/principals/ada@example.com/"
	f.routes[googleHost+"/.well-known/carddav"] = guard(redirect(301, "/carddav/v1/principals/ada@example.com"))
	f.routes[googleHost+strings.TrimSuffix(me, "/")] = guard(multi(props(me, principal(me)+homeSet(me+"lists/"))))
	f.routes[googleHost+me+"lists/"] = guard(multi(props(me+"lists/", `<d:resourcetype><d:collection/></d:resourcetype>`),
		props(me+"lists/default/", `<d:displayname>Address Book</d:displayname>`+bookType)))
	return auth
}

func TestGoogleDiscovery(t *testing.T) {
	f, tr := newFake(t)
	auth := f.google("fresh")
	src := &tokens{list: []string{"stale", "fresh"}}
	d, err := NewGoogleClient(tr, src).Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := "https://" + googleHost + "/carddav/v1/principals/ada@example.com/lists/default/"
	if len(d.Books) != 1 || d.Books[0].URL != want {
		t.Errorf("books = %+v", d.Books)
	}
	if !slices.Equal(src.rejected, []string{"stale"}) {
		t.Errorf("rejected %v, want the one Google refused", src.rejected)
	}
	for _, a := range *auth {
		if !strings.HasPrefix(a, "Bearer ") {
			t.Errorf("signed in with %q", a)
		}
	}
	if f.srvName != "" {
		t.Error("looked Google up in the DNS")
	}
}

// What other clients report of the real server, in place of what the guide says: no
// principal, and no mark on an address book.
func TestGoogleDiscoveryWithoutAPrincipal(t *testing.T) {
	const principals = "/carddav/v1/principals/ada@example.com/"
	const book = principals + "lists/default/"
	untyped := multi(props(book, `<d:displayname>Address Book</d:displayname>`))
	for name, landing := range map[string]string{"at the address book": book, "at the principal": principals} {
		f, tr := newFake(t)
		f.routes[googleHost+"/.well-known/carddav"] = redirect(301, landing)
		f.routes[googleHost+principals] = multi(props(principals, `<d:displayname>Ada</d:displayname>`))
		f.routes[googleHost+book] = untyped
		d, err := NewGoogleClient(tr, &tokens{list: []string{"t"}}).Discover(context.Background())
		if err != nil || len(d.Books) != 1 || d.Books[0].URL != "https://"+googleHost+book || d.Books[0].Name != "Address Book" || !d.Books[0].ReadOnly {
			t.Errorf("%s: %+v, %v", name, d, err)
		}
	}
	// Anywhere else is not guessed at.
	f, tr := newFake(t)
	f.routes[googleHost+"/.well-known/carddav"] = redirect(301, "/somewhere/")
	f.routes[googleHost+"/somewhere/"] = multi(props("/somewhere/", `<d:displayname>x</d:displayname>`))
	if d, err := NewGoogleClient(tr, &tokens{list: []string{"t"}}).Discover(context.Background()); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown place: %+v, %v", d, err)
	}
}

// A sync token Google has forgotten, after 29 days, is refused with 403: that means a full
// listing, and not that the person took the permission away.
func TestGoogleForgottenSyncToken(t *testing.T) {
	f, tr := newFake(t)
	const book = "/carddav/v1/principals/ada@example.com/lists/default/"
	f.routes[googleHost+book] = func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), "old") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, `<d:multistatus xmlns:d="DAV:">`+props(book+"1", `<d:getetag>"a"</d:getetag>`)+`<d:sync-token>new</d:sync-token></d:multistatus>`)
	}
	c := NewGoogleClient(tr, &tokens{list: []string{"t"}})
	ch, err := c.Changes(context.Background(), "https://"+googleHost+book, "old")
	if err != nil || !ch.Complete || ch.Token != "new" || len(ch.Cards) != 1 {
		t.Errorf("%+v, %v", ch, err)
	}
	f.routes[googleHost+book] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }
	if _, err := c.Changes(context.Background(), "https://"+googleHost+book, "new"); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("no permission: %v", err)
	}
}

// The token also opens the person's mail, so no other host gets it: not one that Google's
// own domain is behind, and not on another port.
func TestGoogleTokenStaysAtGoogle(t *testing.T) {
	for _, to := range []string{"https://x.www.googleapis.com/x", "https://people.googleapis.com/x", "https://googleapis.com/x", "https://www.googleapis.com:8443/x", "https://evil.example/x"} {
		f, tr := newFake(t)
		f.routes[googleHost+"/.well-known/carddav"] = redirect(301, to)
		_, err := NewGoogleClient(tr, &tokens{list: []string{"t"}}).Discover(context.Background())
		var host *HostError
		if !errors.As(err, &host) {
			t.Errorf("%s: %v, want a HostError", to, err)
		}
		if h := f.hosts(); !slices.Equal(h, []string{googleHost}) {
			t.Errorf("%s: contacted %v", to, h)
		}
	}
	f, tr := newFake(t)
	f.routes[googleHost+"/.well-known/carddav"] = redirect(301, "http://"+googleHost+"/x")
	if _, err := NewGoogleClient(tr, &tokens{list: []string{"t"}}).Discover(context.Background()); !errors.Is(err, ErrInsecure) {
		t.Errorf("plain http: %v", err)
	}
}

func TestGoogleRefusals(t *testing.T) {
	status := func(n int) http.HandlerFunc { return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(n) } }
	temporary := errors.New("no network")
	for name, tc := range map[string]struct {
		status int
		err    error
		want   error
		asked  int
	}{
		"token refused twice":  {status: 401, want: ErrPassword, asked: 2},
		"contacts not allowed": {status: 403, want: ErrNotAllowed, asked: 1},
		"sign-in ended":        {err: xoauth2.ErrReauthRequired, want: ErrPassword},
		"token not to be had":  {err: temporary, want: temporary},
	} {
		f, tr := newFake(t)
		f.routes[googleHost+"/.well-known/carddav"] = status(tc.status)
		_, err := NewGoogleClient(tr, &tokens{list: []string{"t"}, err: tc.err}).Discover(context.Background())
		if !errors.Is(err, tc.want) || len(f.seen) != tc.asked {
			t.Errorf("%s: %v after %d requests, want %v after %d", name, err, len(f.seen), tc.want, tc.asked)
		}
		if tc.want == temporary && errors.Is(err, ErrPassword) {
			t.Errorf("%s: asks the person to sign in again", name)
		}
	}
}
