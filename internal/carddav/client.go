// SPDX-License-Identifier: AGPL-3.0-only

// Package carddav is Mailroom's own small CardDAV client (ADR-066 §7, §8), which also reads
// and writes calendars (kind.go, ADR-085). The
// libraries we tested lose the host of a redirected home set and follow a 301
// by turning PROPFIND into GET, so requests, redirects and hrefs are handled
// here, whole and as sent.
//
// WHERE THE PASSWORD GOES IS DECIDED HERE, before every request and every
// redirect: only to the host the user typed, to hosts under the same
// registrable domain, and to hosts the user agreed to. Any other host stops the
// work with a *HostError naming it, and nothing at all is sent to it.
package carddav

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"mailroom/internal/egress"
	"mailroom/internal/xoauth2"
)

// PrivateHostsSetting names the operator's list of hosts allowed to have a
// private address, for the refusal message.
const PrivateHostsSetting = "MAILROOM_PRIVATE_ADDRESS_BOOK_HOSTS"

const (
	requestTimeout  = 30 * time.Second
	maxResponse     = 8 << 20
	maxRedirects    = 5
	maxServerURL    = 2000
	defaultTLSPort  = "443"
	contentTypeXML  = "application/xml; charset=utf-8"
	maxBooks        = 200
	maxHomes        = 10
	discoverTimeout = 2 * time.Minute
)

// Errors a caller tells the user about. None holds a password.
var (
	// ErrServerURL: what the user typed is not a usable server address.
	ErrServerURL = errors.New("carddav: the server address must be a host name or an https:// address")
	// ErrPassword: the server refused the user name or password.
	ErrPassword = errors.New("carddav: the server refused the user name or password")
	// ErrAuthMethod: the server offers no sign-in with a password over https.
	ErrAuthMethod = errors.New("carddav: the server does not accept a password sign-in")
	// ErrNotFound: no address books were found at that address.
	ErrNotFound = errors.New("carddav: no address books were found at that address")
	// ErrPrivateAddress: the host has a private address and is not on the
	// operator's list.
	ErrPrivateAddress = errors.New("carddav: the server has a private network address; an administrator can allow its name in " + PrivateHostsSetting)
	// ErrResponse: the server's answer could not be understood.
	ErrResponse = errors.New("carddav: the server's answer could not be read")
	// ErrInsecure: a redirect to plain http, common behind a proxy that is not
	// set up for https. The password is never sent there.
	ErrInsecure = errors.New("carddav: the server redirected to an address that is not https")
	// ErrRedirects: too many redirects, or one that goes nowhere.
	ErrRedirects = errors.New("carddav: the server redirected too many times")
)

// HostError: the server sent us to a host the user has not agreed to sign in to.
type HostError struct {
	// Host is the host, with its port when that is not 443.
	Host string
}

func (e *HostError) Error() string {
	return "carddav: the server sent us to another host, " + e.Host
}

// StatusError is an answer that is neither success nor one of the errors above.
type StatusError struct {
	Method string
	Status int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("carddav: the server answered %s with %d", e.Method, e.Status)
}

// Doer performs one request without following redirects. *egress.Client built
// with MaxRedirects < 0 satisfies it.
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// Transport reaches address book servers. One serves every user.
type Transport struct {
	public, private Doer
	feeds           func(host string) Doer
	privateHosts    map[string]bool
	dns             DNS
}

// DNS looks up a domain's CardDAV service records (RFC 6764). *net.Resolver
// satisfies it.
type DNS interface {
	LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// NewTransport builds the guarded transport. privateHosts are the only host
// names that may have an RFC 1918, loopback or unique-local address; link-local
// addresses, the cloud metadata service among them, stay refused for all.
func NewTransport(privateHosts []string) *Transport {
	policy := egress.Policy{Timeout: requestTimeout, MaxBytes: maxResponse, MaxRedirects: -1}
	private := policy
	private.Exempt = func(a netip.Addr) bool { return a.IsPrivate() || a.IsLoopback() }
	t := &Transport{public: egress.New(policy), private: egress.New(private),
		privateHosts: map[string]bool{}, dns: net.DefaultResolver}
	policy.MaxBytes, policy.Timeout = maxFeed, feedTimeout
	private.MaxBytes, private.Timeout = maxFeed, feedTimeout
	publicFeeds, privateFeeds := egress.New(policy), egress.New(private)
	t.feeds = func(host string) Doer {
		if t.privateHosts[canonicalHost(host)] {
			return privateFeeds
		}
		return publicFeeds
	}
	for _, h := range privateHosts {
		if u, err := url.Parse("https://" + strings.TrimSpace(h)); err == nil && asciiHost(u) {
			t.privateHosts[canonicalHost(u.Hostname())] = true
		}
	}
	return t
}

func (t *Transport) doer(host string) Doer {
	if t.privateHosts[canonicalHost(host)] {
		return t.private
	}
	return t.public
}

// Client is one user's connection to one server.
type Client struct {
	kind               *kind
	t                  *Transport
	server             *url.URL
	username, password string
	allowed            map[string]bool
	// tokens, when set, take the place of the user name and password (google.go).
	tokens xoauth2.TokenSource
}

// NewClient prepares a client. server is what the user typed; allowedHosts are
// the hosts they agreed to sign in to besides it.
func NewClient(t *Transport, server, username, password string, allowedHosts []string) (*Client, error) {
	u, err := ParseServer(server)
	if err != nil {
		return nil, err
	}
	c := &Client{kind: cards, t: t, server: u, username: username, password: password, allowed: map[string]bool{}}
	for _, h := range allowedHosts {
		if u, err := url.Parse("https://" + strings.TrimSpace(h)); err == nil && asciiHost(u) {
			c.allowed[hostLabel(u)] = true
		}
	}
	return c, nil
}

// ParseServer reads a server address as typed: a host name, or an https URL.
// Its String is what is stored.
func ParseServer(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxServerURL {
		return nil, ErrServerURL
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	// A user name or password in the address would end up in logs and errors.
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(u.Host, " \t") {
		return nil, ErrServerURL
	}
	u.Scheme = "https"
	if !asciiHost(u) {
		return nil, ErrServerURL
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u, nil
}

func canonicalHost(h string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
}

// asciiHost rewrites u's host to the form that goes on the wire, lowercase and
// with xn-- labels, and reports false for a host that has none. Every URL
// passes through here before mayContact: the public suffix list holds the xn--
// forms, so a Unicode suffix would be missed and two strangers' domains under
// it would look like one.
func asciiHost(u *url.URL) bool {
	h := canonicalHost(u.Hostname())
	if _, err := netip.ParseAddr(h); err != nil {
		if h, err = idna.Lookup.ToASCII(h); err != nil || h == "" {
			return false
		}
	}
	switch p := u.Port(); {
	case p != "":
		u.Host = net.JoinHostPort(h, p)
	case strings.Contains(h, ":"):
		u.Host = "[" + h + "]"
	default:
		u.Host = h
	}
	return true
}

func portOf(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	return defaultTLSPort
}

// hostLabel is how a host is shown and stored: with its port unless that is 443.
func hostLabel(u *url.URL) string {
	h := canonicalHost(u.Hostname())
	if p := portOf(u); p != defaultTLSPort {
		return net.JoinHostPort(h, p)
	}
	return h
}

// mayContact reports whether the password may go to u's host, which asciiHost
// has been over.
func (c *Client) mayContact(u *url.URL) bool {
	if c.tokens != nil {
		return hostLabel(u) == hostLabel(c.server)
	}
	if c.allowed[hostLabel(u)] {
		return true
	}
	// Another port is another service, unless it is the default one.
	if p := portOf(u); p != portOf(c.server) && p != defaultTLSPort {
		return false
	}
	a, b := canonicalHost(u.Hostname()), canonicalHost(c.server.Hostname())
	if a == b {
		return true
	}
	// An IP address has no domain, and neither has a bare name.
	if _, err := netip.ParseAddr(a); err == nil {
		return false
	}
	da, errA := publicsuffix.EffectiveTLDPlusOne(a)
	db, errB := publicsuffix.EffectiveTLDPlusOne(b)
	return errA == nil && errB == nil && da == db
}

// response is a finished answer: its body, and the URL that gave it after any
// redirects, which is what its hrefs are relative to.
type response struct {
	status int
	url    *url.URL
	header http.Header
	body   []byte
}

// do sends one request, following redirects with the method and body kept.
func (c *Client) do(ctx context.Context, method string, u *url.URL, header map[string]string, body []byte) (*response, error) {
	for hop := 0; ; hop++ {
		if hop > maxRedirects {
			return nil, ErrRedirects
		}
		if u.Scheme != "https" {
			return nil, ErrInsecure
		}
		target := *u // the caller's URL is not changed
		u = &target
		if u.User != nil || !asciiHost(u) {
			return nil, ErrRedirects
		}
		if !c.mayContact(u) {
			return nil, &HostError{Host: hostLabel(u)}
		}
		resp, err := c.send(ctx, func() (*http.Request, error) {
			req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
			if err != nil {
				return nil, fmt.Errorf("carddav: build request: %w", err)
			}
			for k, v := range header {
				req.Header.Set(k, v)
			}
			return req, nil
		})
		if err != nil {
			if errors.Is(err, ErrPassword) || errors.Is(err, ErrNotAllowed) {
				return nil, err
			}
			if errors.Is(err, egress.ErrBlockedAddress) {
				return nil, fmt.Errorf("%w (%s)", ErrPrivateAddress, hostLabel(u))
			}
			return nil, fmt.Errorf("carddav: reach %s: %w", hostLabel(u), err)
		}
		b, rerr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			next, perr := u.Parse(resp.Header.Get("Location"))
			if perr != nil || resp.Header.Get("Location") == "" {
				return nil, ErrRedirects
			}
			// A write may move to another host the user agreed to, and never to
			// another file.
			if (method == http.MethodPut || method == http.MethodDelete) && next.EscapedPath() != u.EscapedPath() {
				return nil, ErrRedirects
			}
			u = next
			continue
		case http.StatusUnauthorized:
			if !offersBasic(resp.Header.Values("WWW-Authenticate")) {
				return nil, ErrAuthMethod
			}
			return nil, ErrPassword
		}
		if rerr != nil {
			return nil, fmt.Errorf("%w: %w", ErrResponse, rerr)
		}
		return &response{status: resp.StatusCode, url: u, header: resp.Header, body: b}, nil
	}
}

// offersBasic reports whether a 401 leaves the password as the thing to blame.
// A server that names no method at all is taken to mean the password.
func offersBasic(challenges []string) bool {
	if len(challenges) == 0 {
		return true
	}
	for _, ch := range challenges {
		// Several challenges may share a line: "Digest realm=…, Basic realm=…".
		for _, part := range strings.Split(ch, ",") {
			if f := strings.Fields(part); len(f) > 0 && strings.EqualFold(f[0], "Basic") {
				return true
			}
		}
	}
	return false
}
