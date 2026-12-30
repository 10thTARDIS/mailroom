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
)

// store is a server with one book that keeps what is written to it, and checks
// conditions as a server does.
type store struct {
	cards map[string]string // by path
	etag  func(body string) string
	log   []string
	after func(r *http.Request) // runs before a request is looked at
	alter func(string) string   // what the server makes of a card
}

func strong(body string) string { return `"` + strings.ToValidUTF8(body, "") + `"` }

func (s *store) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.after != nil {
		s.after(r)
	}
	path := r.URL.EscapedPath()
	s.log = append(s.log, r.Method+" "+path+" "+r.Header.Get("If-Match")+r.Header.Get("If-None-Match"))
	have, ok := s.cards[path]
	if m := r.Header.Get("If-Match"); m != "" && (!ok || m != s.etag(have) || strings.HasPrefix(m, "W/")) || r.Header.Get("If-None-Match") == "*" && ok {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	switch r.Method {
	case http.MethodPut:
		b, _ := io.ReadAll(r.Body)
		if r.Header.Get("Content-Type") != cards.contentType {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		s.cards[path] = string(b)
		if s.alter != nil {
			s.cards[path] = s.alter(string(b))
		}
		w.WriteHeader(http.StatusCreated)
	case http.MethodDelete:
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(s.cards, path)
		w.WriteHeader(http.StatusNoContent)
	default:
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("ETag", s.etag(have))
		_, _ = io.WriteString(w, have)
	}
}

const aPath = "/b/a.vcf"

func newStore(t *testing.T, etag func(string) string) (*store, *Client) {
	t.Helper()
	s := &store{cards: map[string]string{aPath: "one"}, etag: etag}
	f, tr := newFake(t)
	for _, p := range []string{aPath, "/b/n%20%25.vcf", "/b/moved.vcf"} {
		f.routes["dav.example.com"+p] = s.ServeHTTP
		f.routes["p2.example.com"+p] = s.ServeHTTP
	}
	return s, f.client(tr, "dav.example.com")
}

const storeURL = "https://dav.example.com"

// Whatever kind of ETag the server gives, a version that was seen is changed and
// one that was not is left alone.
func TestWriteOnlyOverWhatWasSeen(t *testing.T) {
	ctx := context.Background()
	for kind, etag := range map[string]func(string) string{
		"strong": strong, "weak": func(b string) string { return "W/" + strong(b) }, "none": func(string) string { return "" },
	} {
		s, c := newStore(t, etag)
		read := func() Card {
			t.Helper()
			got, err := c.Card(ctx, storeURL+aPath)
			if err != nil || got.Err != nil {
				t.Fatal(err, got.Err)
			}
			return got
		}
		first := read()
		s.log = nil
		got, err := c.Save(ctx, first, []byte("two"))
		if err != nil || s.cards[aPath] != "two" || string(got.Raw) != "two" || got.ETag != etag("two") || got.URL != first.URL {
			t.Errorf("%s: save: %+v, %v; the server has %q", kind, got, err, s.cards[aPath])
		}
		if want := "PUT " + aPath + ` "one"`; kind == "strong" && s.log[0] != want {
			t.Errorf("asked %q, want %q first", s.log, want)
		}

		// Someone else's version.
		s.cards[aPath] = "theirs"
		if _, err := c.Save(ctx, got, []byte("three")); !errors.Is(err, ErrChanged) {
			t.Errorf("%s: save over a change: %v", kind, err)
		}
		if err := c.Delete(ctx, got); !errors.Is(err, ErrChanged) || errors.Is(err, errAlreadyGone) {
			t.Errorf("%s: delete over a change: %v", kind, err)
		}
		if s.cards[aPath] != "theirs" {
			t.Errorf("%s: a change was overwritten with %q", kind, s.cards[aPath])
		}
		theirs := read()
		if err := c.Delete(ctx, theirs); err != nil || len(s.cards) != 0 {
			t.Errorf("%s: delete: %v, %v", kind, err, s.cards)
		}
		// Deleted there: a save must not bring it back.
		if _, err := c.Save(ctx, theirs, []byte("four")); !errors.Is(err, ErrChanged) || len(s.cards) != 0 {
			t.Errorf("%s: save after a delete: %v, %v", kind, err, s.cards)
		}
		if kind != "strong" {
			if err := c.Delete(ctx, theirs); err != nil {
				t.Errorf("%s: delete twice: %v", kind, err)
			}
			s.log = nil
			if _, err := c.Save(ctx, Card{URL: first.URL, ETag: first.ETag}, []byte("x")); !errors.Is(err, ErrNoVersion) || len(s.log) != 0 {
				t.Errorf("%s: with nothing to compare: %v, %v", kind, err, s.log)
			}
		}
	}
}

func TestCreate(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t, strong)
	for _, book := range []string{"/b", "/b/"} {
		delete(s.cards, "/b/n%20%25.vcf")
		got, err := c.Create(ctx, storeURL+book, "n %.vcf", []byte("new"))
		if err != nil || s.cards["/b/n%20%25.vcf"] != "new" || got.URL != storeURL+"/b/n%20%25.vcf" || got.ETag != `"new"` {
			t.Errorf("%s: %+v, %v, %v", book, got, err, s.cards)
		}
	}
	if _, err := c.Create(ctx, storeURL+"/b/", "a.vcf", []byte("new")); !errors.Is(err, ErrChanged) || s.cards[aPath] != "one" {
		t.Errorf("over a card that is there: %v, %q", err, s.cards[aPath])
	}
	s.log = nil
	for _, name := range []string{"", ".", "..", "../x.vcf", `..\x`, "x/y"} {
		if _, err := c.Create(ctx, storeURL+"/b/", name, []byte("new")); err == nil || len(s.log) != 0 {
			t.Errorf("%q was asked for: %v", name, s.log)
		}
	}
}

// A server says where it put a new card, and is believed only within the book.
func TestCreateElsewhere(t *testing.T) {
	for loc, want := range map[string]string{
		"/b/moved.vcf": storeURL + "/b/moved.vcf", "moved.vcf": storeURL + "/b/moved.vcf",
		"/other/x.vcf": storeURL + aPath, "https://evil.example/b/x.vcf": storeURL + aPath, "/b/": storeURL + aPath,
	} {
		f, tr := newFake(t)
		f.routes["dav.example.com"+aPath] = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", loc)
			w.WriteHeader(http.StatusCreated)
		}
		if got, err := f.client(tr, "dav.example.com").Create(context.Background(), storeURL+"/b/", "a.vcf", []byte("new")); err != nil || got.URL != want {
			t.Errorf("%s: %+v, %v, want %s", loc, got, err, want)
		}
	}
}

// What the server made of a card is what comes back. When it can't be read, the
// save still counts, and without an ETag the next sync looks.
func TestSaveReadsBack(t *testing.T) {
	ctx := context.Background()
	s, c := newStore(t, strong)
	s.alter = func(b string) string { return b + "+PRODID" }
	was := Card{URL: storeURL + aPath, ETag: `"one"`}
	got, err := c.Save(ctx, was, []byte("two"))
	if err != nil || string(got.Raw) != "two+PRODID" || got.ETag != `"two+PRODID"` {
		t.Errorf("altered: %+v (%s), %v", got, got.Raw, err)
	}
	s.after = func(r *http.Request) {
		if r.Method == http.MethodGet {
			panic(http.ErrAbortHandler)
		}
	}
	got, err = c.Save(ctx, got, []byte("three"))
	if err != nil || string(got.Raw) != "three" || got.ETag != "" || got.URL != was.URL {
		t.Errorf("not read back: %+v (%s), %v", got, got.Raw, err)
	}
}

func TestWriteRefusals(t *testing.T) {
	ctx := context.Background()
	was := Card{URL: storeURL + aPath, ETag: `"one"`, Raw: []byte("one")}
	for status, refused := range map[int]bool{400: true, 403: true, 405: true, 409: true, 413: true, 415: true, 423: false, 429: false, 500: false, 503: false, 507: false} {
		f, tr := newFake(t)
		f.routes["dav.example.com"+aPath] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }
		c := f.client(tr, "dav.example.com")
		_, save := c.Save(ctx, was, []byte("two"))
		_, create := c.Create(ctx, storeURL+"/b/", "a.vcf", []byte("two"))
		for what, err := range map[string]error{"save": save, "create": create, "delete": c.Delete(ctx, was)} {
			if err == nil || errors.Is(err, ErrChanged) || Refused(err) != refused {
				t.Errorf("%s, %d: %v, refused %t", what, status, err, Refused(err))
			}
		}
	}
	// The book itself is gone: not "the card exists already".
	f, tr := newFake(t)
	if _, err := f.client(tr, "dav.example.com").Create(ctx, storeURL+"/b/", "a.vcf", nil); !Refused(err) {
		t.Errorf("a book that is gone: %v", err)
	}
}

// A redirected write goes to the same file or nowhere, and never to a stranger.
func TestWriteRedirects(t *testing.T) {
	ctx := context.Background()
	was := Card{URL: storeURL + "/r/a.vcf", ETag: `"one"`}
	for to, ok := range map[string]bool{
		"https://p2.example.com/r/a.vcf": true, "/b/a.vcf": false, "https://p2.example.com/b/a.vcf": false, "https://example.net/r/a.vcf": false,
	} {
		s := &store{cards: map[string]string{"/r/a.vcf": "one", aPath: "one"}, etag: strong}
		f, tr := newFake(t)
		f.routes["dav.example.com/r/a.vcf"] = redirect(308, to)
		f.routes["p2.example.com/r/a.vcf"], f.routes["p2.example.com"+aPath], f.routes["dav.example.com"+aPath] = s.ServeHTTP, s.ServeHTTP, s.ServeHTTP
		c := f.client(tr, "dav.example.com")
		_, err := c.Save(ctx, was, []byte("two"))
		if (err == nil) != ok || s.cards[aPath] != "one" || (s.cards["/r/a.vcf"] == "two") != ok {
			t.Errorf("save, %s: %v, %v", to, err, s.cards)
		}
		if !ok {
			if err := c.Delete(ctx, was); err == nil || len(s.cards) != 2 {
				t.Errorf("delete, %s: %v, %v", to, err, s.cards)
			}
		}
		if slices.Contains(f.hosts(), "example.net") {
			t.Error("a stranger was asked")
		}
	}
}
