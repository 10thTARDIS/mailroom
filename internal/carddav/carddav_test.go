// SPDX-License-Identifier: AGPL-3.0-only

package carddav

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"mailroom/internal/egress/egresstest"
)

// fake is a set of https hosts, all answered by one handler, that records every
// request that reached it.
type fake struct {
	t       *testing.T
	mu      sync.Mutex
	seen    []string // "METHOD host path depth auth"
	routes  map[string]http.HandlerFunc
	srv     []*net.SRV
	txt     []string
	srvName string
}

func newFake(t *testing.T) (*fake, *Transport) {
	t.Helper()
	f := &fake{t: t, routes: map[string]http.HandlerFunc{}}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		f.mu.Lock()
		f.seen = append(f.seen, fmt.Sprintf("%s %s%s %s %s:%s", r.Method, r.Host, r.URL.EscapedPath(), r.Header.Get("Depth"), user, pass))
		h := f.routes[r.Host+r.URL.EscapedPath()]
		f.mu.Unlock()
		if h == nil {
			http.NotFound(w, r)
			return
		}
		h(w, r)
	}))
	t.Cleanup(s.Close)
	doer := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // a test server for every host name
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, s.Listener.Addr().String())
			},
		},
	}
	return f, &Transport{public: doer, private: doer, privateHosts: map[string]bool{}, dns: f}
}

func (f *fake) LookupSRV(_ context.Context, service, proto, name string) (string, []*net.SRV, error) {
	f.srvName = "_" + service + "._" + proto + "." + name
	if f.srv == nil {
		return "", nil, &net.DNSError{IsNotFound: true}
	}
	return "", f.srv, nil
}

func (f *fake) LookupTXT(context.Context, string) ([]string, error) { return f.txt, nil }

func (f *fake) hosts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, s := range f.seen {
		h := strings.Split(strings.Fields(s)[1], "/")[0]
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

func multi(responses ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PROPFIND" {
			http.Error(w, "a web page", http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:card="urn:ietf:params:xml:ns:carddav">`+strings.Join(responses, "")+`</d:multistatus>`)
	}
}

func props(href, inner string) string {
	return `<d:response><d:href>` + href + `</d:href>` +
		`<d:propstat><d:prop><d:getetag/><d:displayname>WRONG</d:displayname></d:prop><d:status>HTTP/1.1 404 Not Found</d:status></d:propstat>` +
		`<d:propstat><d:prop>` + inner + `</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`
}

func redirect(status int, to string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", to)
		w.WriteHeader(status)
	}
}

const (
	bookType = `<d:resourcetype><d:collection/><card:addressbook/></d:resourcetype>`
	writable = `<d:current-user-privilege-set><d:privilege><d:read/></d:privilege><d:privilege><d:write/></d:privilege></d:current-user-privilege-set>`
	readable = `<d:current-user-privilege-set><d:privilege><d:read/></d:privilege></d:current-user-privilege-set>`
)

func principal(href string) string {
	return `<d:current-user-principal><d:href>` + href + `</d:href></d:current-user-principal>`
}
func homeSet(href string) string {
	return `<card:addressbook-home-set><d:href>` + href + `</d:href></card:addressbook-home-set>`
}

// install gives host the ordinary layout: well-known, principal, home, books.
func (f *fake) install(host, homeURL string) {
	f.routes[host+"/.well-known/carddav"] = redirect(301, "/dav/")
	f.routes[host+"/dav/"] = multi(props("/dav/", principal("/dav/p/ada/")))
	f.routes[host+"/dav/p/ada/"] = multi(props("/dav/p/ada/", homeSet(homeURL)))
}

func (f *fake) client(tr *Transport, server string, allowed ...string) *Client {
	f.t.Helper()
	c, err := NewClient(tr, server, "ada", "s3cret-pw", allowed)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func booksAt(prefix string) http.HandlerFunc {
	return multi(
		props(prefix, `<d:displayname>Home</d:displayname><d:resourcetype><d:collection/></d:resourcetype>`),
		props(prefix+"My%20Friends/", `<d:displayname>My Friends</d:displayname>`+bookType+writable),
		props(prefix+"company/", `<d:displayname>Company</d:displayname>`+bookType+readable),
		props(prefix+"quiet/", bookType),
		props(prefix+"calendar/", `<d:displayname>Calendar</d:displayname><d:resourcetype><d:collection/></d:resourcetype>`),
	)
}

func TestDiscoverFromAHostName(t *testing.T) {
	f, tr := newFake(t)
	f.install("dav.example.com", "/dav/books/ada/")
	f.routes["dav.example.com/dav/books/ada/"] = booksAt("/dav/books/ada/")
	d, err := f.client(tr, "dav.example.com").Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Book{
		{URL: "https://dav.example.com/dav/books/ada/My%20Friends/", Name: "My Friends"},
		{URL: "https://dav.example.com/dav/books/ada/company/", Name: "Company", ReadOnly: true},
		{URL: "https://dav.example.com/dav/books/ada/quiet/"},
	}
	if d.Home != "https://dav.example.com/dav/books/ada/" || !slices.Equal(d.Books, want) {
		t.Errorf("discovered %+v", d)
	}
	for _, s := range f.seen {
		if !strings.HasPrefix(s, "PROPFIND ") {
			t.Errorf("a redirect changed the method: %s", s)
		}
	}
}

// Every redirect status keeps the method and the body.
func TestRedirectsKeepTheRequest(t *testing.T) {
	for _, status := range []int{301, 302, 307, 308} {
		f, tr := newFake(t)
		f.install("dav.example.com", "/b/")
		f.routes["dav.example.com/.well-known/carddav"] = redirect(status, "https://dav.example.com/dav/")
		var body string
		inner := f.routes["dav.example.com/dav/"]
		f.routes["dav.example.com/dav/"] = func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
			inner(w, r)
		}
		f.routes["dav.example.com/b/"] = booksAt("/b/")
		if _, err := f.client(tr, "dav.example.com").Discover(context.Background()); err != nil || body != findBody {
			t.Errorf("%d: %v, body %q", status, err, body)
		}
	}
}

func TestDiscoverFromAnAddress(t *testing.T) {
	f, tr := newFake(t)
	f.routes["example.com/me/book/"] = multi(props("/me/book/", `<d:displayname>Mine</d:displayname>`+bookType+writable))
	f.routes["example.com/me/"] = multi(props("/me/", `<card:addressbook-home-set><d:href>/h1/</d:href><d:href>/h2/</d:href></card:addressbook-home-set>`))
	f.routes["example.com/h1/"] = multi(props("/h1/a/", bookType))
	f.routes["example.com/h2/"] = multi(props("/h2/b/", bookType))
	d, err := f.client(tr, "https://Example.com/me/book/").Discover(context.Background())
	if err != nil || len(d.Books) != 1 || d.Books[0].Name != "Mine" || d.Books[0].URL != "https://example.com/me/book/" {
		t.Errorf("an address book's own address: %+v, %v", d, err)
	}
	d, err = f.client(tr, "example.com/me/").Discover(context.Background())
	if err != nil || len(d.Books) != 2 || d.Home != "https://example.com/h1/" {
		t.Errorf("two home sets: %+v, %v", d, err)
	}
}

func TestDiscoverFromDNS(t *testing.T) {
	f, tr := newFake(t)
	f.srv = []*net.SRV{{Target: "contacts.example.com.", Port: 8443}}
	f.txt = []string{"v=1", "path=/start"}
	f.routes["contacts.example.com:8443/start"] = multi(props("/start", homeSet("/h/")))
	f.routes["contacts.example.com:8443/h/"] = multi(props("/h/a/", bookType))
	_, err := f.client(tr, "example.com").Discover(context.Background())
	var host *HostError
	if !errors.As(err, &host) || host.Host != "contacts.example.com:8443" {
		t.Fatalf("another port of the same domain: %v, want a question", err)
	}
	d, err := f.client(tr, "example.com", "contacts.example.com:8443").Discover(context.Background())
	if err != nil || len(d.Books) != 1 || d.Books[0].URL != "https://contacts.example.com:8443/h/a/" {
		t.Errorf("%+v, %v", d, err)
	}
	if f.srvName != "_carddavs._tcp.example.com" {
		t.Errorf("looked up %s", f.srvName)
	}
}

// The password goes nowhere the user has not agreed to: from a redirect, a
// principal, a home set, an address book and a DNS record alike.
func TestAnotherHostStopsAndAsks(t *testing.T) {
	const other = "books.other.example.net"
	for why, setup := range map[string]func(*fake){
		"redirect":  func(f *fake) { f.routes["example.com/.well-known/carddav"] = redirect(301, "https://"+other+"/dav/") },
		"principal": func(f *fake) { f.routes["example.com/dav/"] = multi(props("/dav/", principal("https://"+other+"/p/"))) },
		"home set":  func(f *fake) { f.install("example.com", "https://"+other+"/h/") },
		"book": func(f *fake) {
			f.routes["example.com/h/"] = multi(props("https://"+other+"/h/a/", bookType))
		},
		"dns": func(f *fake) { f.srv = []*net.SRV{{Target: other + ".", Port: 443}} },
	} {
		f, tr := newFake(t)
		f.install("example.com", "/h/")
		setup(f)
		_, err := f.client(tr, "example.com").Discover(context.Background())
		var host *HostError
		if !errors.As(err, &host) || host.Host != other {
			t.Errorf("%s: %v, want a question about %s", why, err, other)
		}
		if got := f.hosts(); slices.Contains(got, other) {
			t.Errorf("%s: something was sent to %s", why, other)
		}
	}
	// The control: agreed to, the same redirect is followed with the password.
	f, tr := newFake(t)
	f.routes["example.com/.well-known/carddav"] = redirect(301, "https://"+other+"/dav/")
	f.install(other, "/h/")
	f.routes[other+"/h/"] = booksAt("/h/")
	d, err := f.client(tr, "example.com", other).Discover(context.Background())
	if err != nil || len(d.Books) != 3 || !strings.HasSuffix(f.seen[len(f.seen)-1], "ada:s3cret-pw") {
		t.Errorf("agreed: %+v, %v", d, err)
	}
}

func TestMayContact(t *testing.T) {
	_, tr := newFake(t)
	for _, tc := range []struct {
		server, to string
		want       bool
	}{
		{"contacts.example.com", "https://p42-contacts.example.com/x", true},
		{"contacts.example.com", "https://contacts.example.com:8443/", false},
		{"contacts.example.com:8443", "https://contacts.example.com:8443/", true},
		{"contacts.example.com:8443", "https://contacts.example.com/", true},
		{"example.com", "https://example.com.evil.test/", false},
		{"example.com", "https://notexample.com/", false},
		{"ada.co.uk", "https://bob.co.uk/", false},         // a public suffix is nobody's domain
		{"ada.github.io", "https://bob.github.io/", false}, // nor is a shared one
		{"192.0.2.1", "https://192.0.2.2/", false},
		{"192.0.2.1", "https://192.0.2.1/", true},
		{"nas", "https://other/", false},
		// A Unicode public suffix, in either form.
		{"ada.公司.cn", "https://bob.公司.cn/", false},
		{"ada.公司.cn", "https://bob.xn--55qx5d.cn/", false},
		{"ada.公司.cn", "https://dav.ada.xn--55qx5d.cn/", true},
		{"bücher.example", "https://dav.xn--bcher-kva.example/", true},
	} {
		c, err := NewClient(tr, tc.server, "u", "p", nil)
		if err != nil {
			t.Fatal(err)
		}
		u, err := c.server.Parse(tc.to)
		if err != nil {
			t.Fatal(err)
		}
		if !asciiHost(u) {
			t.Fatalf("%s has no ASCII form", tc.to)
		}
		if got := c.mayContact(u); got != tc.want {
			t.Errorf("from %s to %s: %v, want %v", tc.server, tc.to, got, tc.want)
		}
	}
}

// The rule holds on the way out too, not only in mayContact.
func TestAUnicodeRedirectToAStrangerStops(t *testing.T) {
	f, tr := newFake(t)
	f.routes["ada.xn--55qx5d.cn/.well-known/carddav"] = redirect(301, "https://bob.公司.cn/dav/")
	_, err := f.client(tr, "ada.公司.cn").Discover(context.Background())
	var host *HostError
	if !errors.As(err, &host) || host.Host != "bob.xn--55qx5d.cn" {
		t.Errorf("%v, want a question about bob", err)
	}
	if got := f.hosts(); !slices.Equal(got, []string{"ada.xn--55qx5d.cn"}) {
		t.Errorf("contacted %v", got)
	}
	// The host as the question showed it is what agreeing stores.
	f.install("bob.xn--55qx5d.cn", "/h/")
	f.routes["bob.xn--55qx5d.cn/h/"] = booksAt("/h/")
	if d, err := f.client(tr, "ada.公司.cn", host.Host).Discover(context.Background()); err != nil || len(d.Books) != 3 {
		t.Errorf("agreed: %+v, %v", d, err)
	}
}

func TestDiscoverIsBounded(t *testing.T) {
	homes := func(n int, href func(int) string) string {
		var b strings.Builder
		for i := range n {
			b.WriteString("<d:href>" + href(i) + "</d:href>")
		}
		return "<card:addressbook-home-set>" + b.String() + "</card:addressbook-home-set>"
	}
	books := func(prefix string, n int) http.HandlerFunc {
		var rs []string
		for i := range n {
			rs = append(rs, props(fmt.Sprintf("%s%d/", prefix, i), bookType))
		}
		return multi(rs...)
	}
	each := func(i int) string { return fmt.Sprintf("/h%d/", i) }

	f, tr := newFake(t)
	f.routes["example.com/me/"] = multi(props("/me/", homes(maxHomes+1, each)))
	if _, err := f.client(tr, "example.com/me/").Discover(context.Background()); !errors.Is(err, ErrResponse) {
		t.Errorf("too many homes: %v", err)
	}
	for _, s := range f.seen {
		if strings.Contains(s, "example.com/h") {
			t.Errorf("a home was read before the count was checked: %s", s)
		}
	}

	// The bound is on the books in all, not on each home's.
	f, tr = newFake(t)
	f.routes["example.com/me/"] = multi(props("/me/", homes(2, each)))
	f.routes["example.com/h0/"], f.routes["example.com/h1/"] = books("/h0/", maxBooks), books("/h1/", 1)
	if _, err := f.client(tr, "example.com/me/").Discover(context.Background()); !errors.Is(err, ErrResponse) {
		t.Errorf("too many books in all: %v", err)
	}
	f.routes["example.com/h1/"] = books("/h1/", 0)
	if d, err := f.client(tr, "example.com/me/").Discover(context.Background()); err != nil || len(d.Books) != maxBooks {
		t.Errorf("exactly the most: %d books, %v", len(d.Books), err)
	}

	// The same home named twice is read once.
	f, tr = newFake(t)
	f.routes["example.com/me/"] = multi(props("/me/", homes(2, func(int) string { return "/h0/" })))
	f.routes["example.com/h0/"] = books("/h0/", 1)
	if d, err := f.client(tr, "example.com/me/").Discover(context.Background()); err != nil || len(d.Books) != 1 {
		t.Errorf("one home twice: %+v, %v", d, err)
	}
}

func TestDiscoverErrors(t *testing.T) {
	answer := func(status int, challenge string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			if challenge != "" {
				w.Header().Set("WWW-Authenticate", challenge)
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, "s3cret-pw is wrong")
		}
	}
	for why, tc := range map[string]struct {
		h    http.HandlerFunc
		want error
	}{
		"password":        {answer(401, `Basic realm="x"`), ErrPassword},
		"no challenge":    {answer(401, ""), ErrPassword},
		"digest or basic": {answer(401, `Digest realm="x", Basic realm="y"`), ErrPassword},
		"digest only":     {answer(401, `Digest realm="x"`), ErrAuthMethod},
		"web page":        {answer(200, ""), ErrNotFound},
		"plain http":      {redirect(301, "http://example.com/dav/"), ErrInsecure},
		"loop":            {redirect(302, "/.well-known/carddav"), ErrRedirects},
		"not xml": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(207)
			_, _ = io.WriteString(w, "<s3cret-pw")
		}, ErrResponse},
	} {
		f, tr := newFake(t)
		f.routes["example.com/.well-known/carddav"] = tc.h
		_, err := f.client(tr, "example.com").Discover(context.Background())
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", why, err, tc.want)
		}
		if err != nil && (strings.Contains(err.Error(), "s3cret-pw") || strings.Contains(err.Error(), "ada")) {
			t.Errorf("%s: the error names a credential: %v", why, err)
		}
	}
	f, tr := newFake(t)
	f.routes["example.com/.well-known/carddav"] = answer(503, "")
	var status *StatusError
	if _, err := f.client(tr, "example.com").Discover(context.Background()); !errors.As(err, &status) || status.Status != 503 {
		t.Errorf("a broken server: %v, want its status", err)
	}
	// A wrong password ends the search: one try, not one for each place.
	f, tr = newFake(t)
	f.routes["example.com/.well-known/carddav"] = answer(401, "")
	_, _ = f.client(tr, "example.com").Discover(context.Background())
	if len(f.seen) != 1 {
		t.Errorf("a refused password was tried %d times", len(f.seen))
	}
}

func TestParseServer(t *testing.T) {
	for in, want := range map[string]string{
		"example.com":                "https://example.com/",
		" https://Example.com/dav/ ": "https://example.com/dav/",
		"example.com:8443/x%20y/":    "https://example.com:8443/x%20y/",
		"Bücher.example":             "https://xn--bcher-kva.example/",
		"[2001:db8::1]":              "https://[2001:db8::1]/",
		"[2001:db8::1]:8443":         "https://[2001:db8::1]:8443/",
		"xn--a.example":              "",
		"http://example.com":         "",
		"https://ada:pw@example.com": "",
		"ada@example.com":            "",
		"https://":                   "",
		"":                           "",
		"https://example.com/?a=b":   "",
		"file:///etc/passwd":         "",
	} {
		u, err := ParseServer(in)
		if want == "" {
			if !errors.Is(err, ErrServerURL) {
				t.Errorf("%q: %v, want ErrServerURL", in, err)
			}
			continue
		}
		if err != nil || u.String() != want {
			t.Errorf("%q = %v, %v, want %s", in, u, err, want)
		}
	}
}

// The real transport refuses a private address with no connection made, and
// admits one only for a listed name. A link-local address is refused even then.
func TestPrivateAddresses(t *testing.T) {
	l := egresstest.Listen(t, func(c net.Conn) { _ = c.Close() })
	server := fmt.Sprintf("127.0.0.1:%d", l.Port())
	run := func(server string, listed ...string) error {
		c, err := NewClient(NewTransport(listed), server, "ada", "s3cret-pw", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Discover(context.Background())
		return err
	}
	err := run(server)
	if !errors.Is(err, ErrPrivateAddress) || !strings.Contains(err.Error(), PrivateHostsSetting) {
		t.Errorf("unlisted: %v, want a refusal naming the setting", err)
	}
	if n := l.Connections(t); n != 0 {
		t.Errorf("a refused address got %d connections", n)
	}
	if err := run(server, "127.0.0.1"); err == nil || errors.Is(err, ErrPrivateAddress) {
		t.Errorf("listed: %v, want it to get past the guard", err)
	}
	if n := l.Connections(t); n == 0 {
		t.Error("a listed address was never contacted: the refusal above proves nothing")
	}
	if err := run("169.254.169.254", "169.254.169.254"); !errors.Is(err, ErrPrivateAddress) {
		t.Errorf("link-local, listed: %v, want a refusal", err)
	}
}
