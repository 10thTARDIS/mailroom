// SPDX-License-Identifier: AGPL-3.0-only

package carddav

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const (
	bookURL  = "https://dav.example.com/ada/friends/"
	bookPath = "dav.example.com/ada/friends/"
	cardText = "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Bea\r\nEND:VCARD\r\n"
)

// book answers each kind of request about one address book; a missing one is
// refused with 403.
type book struct {
	collect  func(token string) string
	list     func() string
	multiget func(hrefs string) string
	asked    []string
}

func between(s, a, b string) string {
	_, s, _ = strings.Cut(s, a)
	s, _, _ = strings.Cut(s, b)
	return s
}

func (b *book) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	body := string(raw)
	out := ""
	switch {
	case strings.Contains(body, "<sync-collection"):
		token := between(body, "<sync-token>", "</sync-token>")
		b.asked = append(b.asked, "collect "+token)
		if b.collect != nil {
			out = b.collect(token)
		}
	case strings.Contains(body, "addressbook-multiget"):
		b.asked = append(b.asked, "multiget")
		if b.multiget != nil {
			out = b.multiget(body)
		}
	case r.Method == "PROPFIND" && r.Header.Get("Depth") == "1":
		b.asked = append(b.asked, "list")
		if b.list != nil {
			out = b.list()
		}
	}
	if out == "" {
		http.Error(w, "no", http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = io.WriteString(w, `<d:multistatus xmlns:d="DAV:" xmlns:card="urn:ietf:params:xml:ns:carddav">`+out+`</d:multistatus>`)
}

func entry(name, etag string) string {
	return props("/ada/friends/"+name, `<d:getetag>`+etag+`</d:getetag><d:resourcetype/>`)
}
func whole(href, status string) string {
	return `<d:response><d:href>` + href + `</d:href><d:status>HTTP/1.1 ` + status + `</d:status></d:response>`
}
func tokenIs(t string) string { return `<d:sync-token>` + t + `</d:sync-token>` }

const self = `<d:response><d:href>/ada/friends/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/><card:addressbook/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`

func changesOf(t *testing.T, b *book, token string) (Changes, error) {
	t.Helper()
	f, tr := newFake(t)
	f.routes[bookPath] = b.ServeHTTP
	return f.client(tr, "dav.example.com").Changes(context.Background(), bookURL, token)
}

func TestChanges(t *testing.T) {
	const a, b, c = bookURL + "a.vcf", bookURL + "b.vcf", bookURL + "c.vcf"
	listed := func() string { return self + entry("a.vcf", `"1"`) }
	for name, tc := range map[string]struct {
		book  book
		token string
		want  Changes
		asked string
	}{
		"the whole book": {
			book: book{collect: func(string) string {
				return self + entry("a.vcf", `W/"1"`) + entry("b.vcf", `"2"`) +
					props("/ada/friends/sub/", `<d:getetag>"9"</d:getetag><d:resourcetype><d:collection/></d:resourcetype>`) + tokenIs("t1")
			}},
			want:  Changes{Cards: []Ref{{a, `W/"1"`}, {b, `"2"`}}, Token: "t1", Complete: true},
			asked: "collect ",
		},
		"since a token": {
			token: "t<1>&",
			book: book{collect: func(string) string {
				return entry("b.vcf", `"3"`) + whole("/ada/friends/a.vcf", "404 Not Found") + whole("/ada/friends/c.vcf", "410 Gone") + tokenIs("t2")
			}},
			want:  Changes{Cards: []Ref{{b, `"3"`}}, Gone: []string{a, c}, Token: "t2"},
			asked: "collect t&lt;1&gt;&amp;",
		},
		"cut short, then continued; the last word on a card counts": {
			book: book{collect: func(tok string) string {
				if tok == "" {
					return entry("a.vcf", `"1"`) + entry("b.vcf", `"1"`) + whole("/ada/friends/", "507 Insufficient Storage") + tokenIs("p1")
				}
				return entry("a.vcf", `"2"`) + whole("/ada/friends/b.vcf", "404 Not Found") + tokenIs("t1")
			}},
			want:  Changes{Cards: []Ref{{a, `"2"`}}, Gone: []string{b}, Token: "t1", Complete: true},
			asked: "collect |collect p1",
		},
		"a token the server forgot": {
			token: "old",
			book: book{collect: func(tok string) string {
				if tok != "" {
					return ""
				}
				return entry("a.vcf", `"1"`) + tokenIs("t9")
			}},
			want:  Changes{Cards: []Ref{{a, `"1"`}}, Token: "t9", Complete: true},
			asked: "collect old|collect ",
		},
		"no sync-collection": {
			book:  book{list: listed},
			want:  Changes{Cards: []Ref{{a, `"1"`}}, Complete: true},
			asked: "collect |list",
		},
		"a listing cut short is not complete": {
			book:  book{list: func() string { return entry("a.vcf", `"1"`) + whole("/ada/friends/", "507 Insufficient Storage") }},
			want:  Changes{Cards: []Ref{{a, `"1"`}}},
			asked: "collect |list",
		},
		"an empty answer is not an empty book": {
			book:  book{list: func() string { return " " }},
			want:  Changes{},
			asked: "collect |list",
		},
		"a card the server could not describe is still there": {
			book:  book{list: func() string { return self + whole("/ada/friends/a.vcf", "500 Oops") }},
			want:  Changes{Cards: []Ref{{a, ""}}, Complete: true},
			asked: "collect |list",
		},
	} {
		got, err := changesOf(t, &tc.book, tc.token)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v, %v\nwant %+v", name, got, err, tc.want)
		}
		if asked := strings.Join(tc.book.asked, "|"); asked != tc.asked {
			t.Errorf("%s: asked %q, want %q", name, asked, tc.asked)
		}
	}
}

// Each of these must fail, not come back as a short listing.
func TestChangesRefuses(t *testing.T) {
	many := func(n int) func(string) string {
		return func(string) string {
			var b strings.Builder
			for i := range n {
				b.WriteString(entry(fmt.Sprintf("%d.vcf", i), `"1"`))
			}
			return b.String()
		}
	}
	cut := whole("/ada/friends/", "507 Insufficient Storage")
	page := 0
	for name, tc := range map[string]struct {
		collect func(string) string
		want    error
	}{
		"over the limit":           {many(MaxCards + 1), ErrTooManyCards},
		"cut short with no token":  {func(string) string { return cut }, ErrResponse},
		"cut short, same token":    {func(string) string { return cut + tokenIs("p") }, ErrResponse},
		"never ends":               {func(string) string { page++; return cut + tokenIs(fmt.Sprint(page)) }, ErrResponse},
		"another book":             {func(string) string { return props("/ada/company/a.vcf", "") }, ErrResponse},
		"a book with a like name":  {func(string) string { return props("/ada/friends-2/a.vcf", "") }, ErrResponse},
		"another host":             {func(string) string { return props("https://example.net/ada/friends/a.vcf", "") }, ErrResponse},
		"another host, one domain": {func(string) string { return props("https://b.example.com/ada/friends/a.vcf", "") }, ErrResponse},
		"dots":                     {func(string) string { return props("/ada/friends/../company/a.vcf", "") }, ErrResponse},
		"escaped dots":             {func(string) string { return props("/ada/friends/%2e%2e/company/a.vcf", "") }, ErrResponse},
		"a long address":           {func(string) string { return entry(strings.Repeat("a", maxHref), "") }, ErrResponse},
		"a long ETag":              {func(string) string { return entry("a.vcf", strings.Repeat("1", maxETag+1)) }, ErrResponse},
		"a long token":             {func(string) string { return tokenIs(strings.Repeat("1", maxToken+1)) }, ErrResponse},
		"no address":               {func(string) string { return props("", "") }, ErrResponse},
	} {
		if got, err := changesOf(t, &book{collect: tc.collect}, ""); !errors.Is(err, tc.want) || !reflect.DeepEqual(got, Changes{}) {
			t.Errorf("%s: %d cards, %v, want %v", name, len(got.Cards), err, tc.want)
		}
	}
	if got, err := changesOf(t, &book{collect: many(MaxCards)}, ""); err != nil || len(got.Cards) != MaxCards {
		t.Errorf("exactly the limit: %d cards, %v", len(got.Cards), err)
	}
}

// A redirect can't widen what counts as inside the book.
func TestChangesFollowsAMovedBookOnlySoFar(t *testing.T) {
	for to, ok := range map[string]bool{
		"https://b.example.com/ada/friends/": true,
		"/ada/friends":                       true,
		"/":                                  false,
		"/ada/":                              false,
		"/ada/company/":                      false,
	} {
		f, tr := newFake(t)
		answer := &book{list: func() string { return self + entry("a.vcf", `"1"`) }, collect: func(string) string { return entry("a.vcf", `"1"`) }}
		for _, listOnly := range []bool{false, true} {
			if listOnly {
				answer.collect = nil
			}
			f.routes[bookPath] = redirect(308, to)
			if !strings.Contains(to, "://") {
				f.routes["dav.example.com"+to] = answer.ServeHTTP
			}
			f.routes["b.example.com/ada/friends/"] = answer.ServeHTTP
			got, err := f.client(tr, "dav.example.com").Changes(context.Background(), bookURL, "")
			if ok && (err != nil || len(got.Cards) != 1) || !ok && (!errors.Is(err, ErrResponse) || len(got.Cards) != 0) {
				t.Errorf("redirected to %s (plain listing %v): %+v, %v", to, listOnly, got, err)
			}
		}
	}
}

// A busy or broken server is not one that refuses: nothing else is tried.
func TestChangesStopsWhenTheServerIsBusy(t *testing.T) {
	for _, status := range []int{408, 429, 502, 503} {
		f, tr := newFake(t)
		f.routes[bookPath] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }
		_, err := f.client(tr, "dav.example.com").Changes(context.Background(), bookURL, "t")
		var se *StatusError
		if !errors.As(err, &se) || se.Status != status || len(f.seen) != 1 {
			t.Errorf("%d: %v after %d requests", status, err, len(f.seen))
		}
	}
	f, tr := newFake(t)
	if _, err := f.client(tr, "dav.example.com").Changes(context.Background(), bookURL, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("a book that is not there: %v, want ErrNotFound", err)
	}
}

func cardData(href, etag, data string) string {
	return props(href, `<d:getetag>`+etag+`</d:getetag><card:address-data>`+data+`</card:address-data>`)
}

func serve(status int, contentType, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept-Encoding") != "identity" {
			status = http.StatusTeapot
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("ETag", ` "own" `)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func TestCards(t *testing.T) {
	names := []string{"together", "a%40b", "missing", "empty", "gone", "forbidden", "page", "blank"}
	urls := make([]string, len(names))
	for i, n := range names {
		urls[i] = bookURL + n
	}
	for _, multiget := range []bool{true, false} {
		f, tr := newFake(t)
		var sent string
		b := &book{}
		if multiget {
			b.multiget = func(body string) string {
				sent = body
				return cardData("/ada/friends/together", `"m1"`, "BEGIN:VCARD\nFN:A &amp; B&#13;\nEND:VCARD\n") +
					cardData("/ada/friends/a@b", `"m2"`, cardText) + // spelled its own way
					cardData("/ada/friends/empty", `"m3"`, "") +
					whole("/ada/friends/gone", "404 Not Found")
			}
		}
		f.routes[bookPath] = b.ServeHTTP
		// LF line ends: a card fetched by itself is not touched.
		own := strings.ReplaceAll(cardText, "\r\n", "\n")
		for _, n := range []string{"together", "a%40b", "missing", "empty"} {
			f.routes[bookPath+n] = serve(200, "text/vcard", own)
		}
		f.routes[bookPath+"gone"] = serve(410, "text/plain", "")
		f.routes[bookPath+"forbidden"] = serve(403, "text/plain", "")
		f.routes[bookPath+"page"] = serve(200, "text/html; charset=utf-8", "<p>Sign in</p>")
		f.routes[bookPath+"blank"] = serve(200, "text/vcard", "\r\n")

		got := map[string]Card{}
		calls := 0
		err := f.client(tr, "dav.example.com").Cards(context.Background(), bookURL, urls, func(c Card) error {
			calls++
			got[strings.TrimPrefix(c.URL, bookURL)] = c
			return nil
		})
		if err != nil || calls != len(names) || len(got) != len(names) {
			t.Fatalf("multiget %v: %d calls, %d cards, %v", multiget, calls, len(got), err)
		}
		want := map[string]Card{"missing": {ETag: `"own"`, Raw: []byte(own)}, "empty": {ETag: `"own"`, Raw: []byte(own)},
			"together": {ETag: `"own"`, Raw: []byte(own)}, "a%40b": {ETag: `"own"`, Raw: []byte(own)}, "gone": {Gone: true}}
		if multiget {
			want["together"] = Card{ETag: `"m1"`, Raw: []byte("BEGIN:VCARD\r\nFN:A & B\r\nEND:VCARD\r\n")}
			want["a%40b"] = Card{ETag: `"m2"`, Raw: []byte(cardText)}
			if !strings.Contains(sent, "<href>/ada/friends/a%40b</href>") {
				t.Errorf("asked for %s", sent)
			}
		}
		for n, w := range want {
			w.URL = bookURL + n
			if !reflect.DeepEqual(got[n], w) {
				t.Errorf("multiget %v, %s: %+v, want %+v", multiget, n, got[n], w)
			}
		}
		for _, n := range []string{"forbidden", "page", "blank"} {
			if c := got[n]; c.Err == nil || c.Raw != nil || c.Gone {
				t.Errorf("multiget %v, %s: %+v, want only an error", multiget, n, c)
			}
		}
	}
}

// A shared answer that can't be read costs its cards a request each, and the
// next batch is still asked for together. A refusal is not repeated.
func TestCardsBatches(t *testing.T) {
	var urls []string
	f, tr := newFake(t)
	for i := range 2*cardsPerRequest + 1 {
		n := fmt.Sprintf("%d.vcf", i)
		urls = append(urls, bookURL+n)
		f.routes[bookPath+n] = serve(200, "text/vcard", cardText)
	}
	run := func(b *book) (n int) {
		f.routes[bookPath] = b.ServeHTTP
		if err := f.client(tr, "dav.example.com").Cards(context.Background(), bookURL, urls, func(c Card) error {
			if c.Raw != nil {
				n++
			}
			return nil
		}); err != nil {
			t.Error(err)
		}
		return n
	}
	garbled := &book{multiget: func(string) string { return "<d:response>\x01" }}
	if n := run(garbled); n != len(urls) || len(garbled.asked) != 2 {
		t.Errorf("garbled: %d cards, asked together %d times, want 2 (the last card is alone)", n, len(garbled.asked))
	}
	refusing := &book{}
	if n := run(refusing); n != len(urls) || len(refusing.asked) != 1 {
		t.Errorf("refused: %d cards, asked together %d times, want 1", n, len(refusing.asked))
	}
}

// Trouble with the server ends the work: it must not be told as one bad card,
// and above all not as a deleted one.
func TestCardServerTrouble(t *testing.T) {
	for name, tc := range map[string]struct {
		h    http.HandlerFunc
		want func(error) bool
	}{
		"password": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) }, func(e error) bool { return errors.Is(e, ErrPassword) }},
		"busy":     {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }, func(e error) bool { var s *StatusError; return errors.As(e, &s) }},
		"sent elsewhere": {redirect(302, "https://example.net/a.vcf"), func(e error) bool {
			var h *HostError
			return errors.As(e, &h) && h.Host == "example.net"
		}},
	} {
		f, tr := newFake(t)
		f.routes[bookPath+"a.vcf"] = tc.h
		c := f.client(tr, "dav.example.com")
		got, err := c.Card(context.Background(), bookURL+"a.vcf")
		if err == nil || !tc.want(err) || got.Gone || got.Raw != nil {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
		err = c.Cards(context.Background(), bookURL, []string{bookURL + "a.vcf", bookURL + "b.vcf"}, func(Card) error {
			t.Errorf("%s: a card was reported", name)
			return nil
		})
		if err == nil || !tc.want(err) {
			t.Errorf("%s: Cards: %v", name, err)
		}
	}
	stop := errors.New("stop")
	f, tr := newFake(t)
	calls := 0
	if err := f.client(tr, "dav.example.com").Cards(context.Background(), bookURL, []string{bookURL + "a", bookURL + "b"}, func(Card) error { calls++; return stop }); !errors.Is(err, stop) || calls != 1 {
		t.Errorf("the caller's error: %v after %d calls", err, calls)
	}
}
