// SPDX-License-Identifier: AGPL-3.0-only

// Package disposable makes, turns off and deletes disposable addresses at the services that
// offer them (ADR-084). One file for each service; nothing outside this package knows how
// any of them works.
package disposable

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"mailroom/internal/egress"
)

// Kind is a service.
type Kind string

// The services that need a sign-in.
const (
	SimpleLogin Kind = "simplelogin"
	Addy        Kind = "addy"
	Fastmail    Kind = "fastmail"
	Migadu      Kind = "migadu"
)

// Settings is a connection to one service.
type Settings struct {
	Kind Kind
	// URL is where a self-hosted SimpleLogin or addy.io is; "" is the hosted one. The
	// others have one address and take none.
	URL string
	// Key is the API key or token.
	Key string
	// User is the name Migadu's key belongs to.
	User string
	// Mailbox is the address mail goes to. Migadu needs it, and makes addresses at its
	// domain.
	Mailbox string
}

// Address is one that a service made.
type Address struct {
	// ID is what the service calls it.
	ID    string
	Email string
	// CanSend: the service says the mail account may use it as From.
	CanSend bool
}

// Request is what a new address is for.
type Request struct {
	// Note is for the person, such as the shop's name. The service keeps it too.
	Note string
	// LocalPart is the part before the @, made by NewLocalPart. A service that chooses for
	// itself ignores it.
	LocalPart string
}

// Service is one connected service.
type Service interface {
	// Check signs in and changes nothing.
	Check(ctx context.Context) error
	Create(ctx context.Context, r Request) (Address, error)
	// SetEnabled turns an address on or off. It is right to call it twice.
	SetEnabled(ctx context.Context, a Address, on bool) error
	// Delete deletes it. One that is gone already is no error.
	Delete(ctx context.Context, a Address) error
	// Relay is the address to write to so that recipient gets the message from a.
	// ErrNoRelay: write to the recipient, with a as From.
	Relay(ctx context.Context, a Address, recipient string) (string, error)
}

// What can go wrong, for the person. Nothing the service answered is part of an error's
// text: it can hold anything.
var (
	ErrKey     = errors.New("the service did not accept the API key")
	ErrPlan    = errors.New("the service does not allow this with your plan, or you have reached a limit")
	ErrBusy    = errors.New("the service asks to wait; try again in a few minutes")
	ErrRefused = errors.New("the service refused the request")
	ErrReach   = errors.New("the service could not be reached, or gave an answer Mailroom does not know")
	ErrNoRelay = errors.New("this service has no relay addresses")
	ErrGone    = errors.New("the service does not have this address any more")
)

// ErrSettings is a setting that cannot be right. Its text is for the person.
type ErrSettings struct{ Property, Why string }

func (e *ErrSettings) Error() string { return e.Why }

// Doer is the guarded client (internal/egress).
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Connector makes services that go through the guarded client.
type Connector struct {
	private      map[string]bool
	open, listed *egress.Client
}

// NewConnector: https only, public addresses only, no redirects, because a redirect would
// carry the key to another address. privateHosts are the names of self-hosted services on
// the server's own network, listed by the operator.
func NewConnector(privateHosts []string) *Connector {
	p := egress.Policy{Timeout: 20 * time.Second, MaxBytes: maxAnswer, MaxRedirects: -1, UserAgent: "Mailroom"}
	listed := p
	listed.Exempt = egress.IsPrivateNetwork // not link-local, where cloud metadata services are
	c := &Connector{private: map[string]bool{}, open: egress.New(p), listed: egress.New(listed)}
	for _, h := range privateHosts {
		c.private[hostKey(h)] = true
	}
	return c
}

func hostKey(h string) string { return strings.TrimSuffix(strings.ToLower(h), ".") }

// Open makes the service that s describes. It connects to nothing yet.
func (c *Connector) Open(s Settings) (Service, error) {
	client := c.open
	if u, err := url.Parse(strings.TrimSpace(s.URL)); err == nil && s.URL != "" {
		if c.private[hostKey(u.Hostname())] && (u.Port() == "" || u.Port() == "443") {
			client = c.listed
		}
		if u.Host != "" && u.Scheme == "https" && client.CheckURL(u) != nil {
			return nil, &ErrSettings{"url", "this server does not connect to that address"}
		}
	}
	return New(s, client)
}

const maxAnswer = 1 << 20

// New makes the service that s describes.
func New(s Settings, c Doer) (Service, error) {
	if strings.TrimSpace(s.Key) == "" || strings.ContainsAny(s.Key, "\r\n") {
		return nil, &ErrSettings{"key", "enter the API key"}
	}
	switch s.Kind {
	case SimpleLogin, Addy:
		hosted := map[Kind]string{SimpleLogin: "https://app.simplelogin.io", Addy: "https://app.addy.io"}[s.Kind]
		base, err := baseURL(s.URL, hosted)
		if err != nil {
			return nil, err
		}
		if s.Kind == SimpleLogin {
			return &simpleLogin{api{c, base, map[string]string{"Authentication": s.Key}}}, nil
		}
		return &addy{api{c, base, map[string]string{"Authorization": "Bearer " + s.Key, "X-Requested-With": "XMLHttpRequest"}}}, nil
	case Fastmail, Migadu:
		if s.URL != "" {
			return nil, &ErrSettings{"url", "this service has one address, and it can't be changed"}
		}
		if s.Kind == Fastmail {
			return &fastmail{api: api{c, "https://api.fastmail.com", map[string]string{"Authorization": "Bearer " + s.Key}}}, nil
		}
		return newMigadu(s, c)
	default:
		return nil, &ErrSettings{"kind", "Mailroom doesn't know this service"}
	}
}

func baseURL(typed, hosted string) (string, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return hosted, nil
	}
	u, err := url.Parse(typed)
	// A bare ? or # leaves RawQuery and Fragment empty, and would take in the path that is
	// put after it.
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(typed, "?#") {
		return "", &ErrSettings{"url", "enter the server's address, starting with https://"}
	}
	// From its parts, and not as it was typed.
	return "https://" + u.Host + strings.TrimRight(u.EscapedPath(), "/"), nil
}

// api is what every service has in common.
type api struct {
	c       Doer
	base    string
	headers map[string]string
}

// call makes one request and reads the JSON answer into out. ok lists the statuses that are
// right; a 404 is ErrGone.
func (a api) call(ctx context.Context, method, path string, in, out any, ok ...int) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("disposable: encode request: %w", err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, body)
	if err != nil {
		return ErrReach
	}
	for k, v := range a.headers {
		req.Header[k] = []string{v} // as written: SimpleLogin's header has a name of its own
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := a.c.Do(req)
	if err != nil {
		return ErrReach // never err itself: it can hold the address and what it led to
	}
	defer func() { _ = res.Body.Close() }()
	for _, s := range ok {
		if res.StatusCode != s {
			continue
		}
		if out == nil {
			return nil
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(out); err != nil {
			return ErrReach
		}
		return nil
	}
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return ErrKey
	case res.StatusCode == http.StatusForbidden, res.StatusCode == http.StatusPaymentRequired:
		return ErrPlan
	case res.StatusCode == http.StatusNotFound:
		return ErrGone
	case res.StatusCode == http.StatusTooManyRequests:
		return ErrBusy
	case res.StatusCode >= 400 && res.StatusCode < 500:
		return ErrRefused
	default:
		return ErrReach
	}
}

// gone makes "it is not there" a success, for a delete.
func gone(err error) error {
	if errors.Is(err, ErrGone) {
		return nil
	}
	return err
}

// PlainAddress is s as a bare address in lower case, or "" when it is anything else. What a
// service answers ends up in a message's header, so it is checked like typed text.
func PlainAddress(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || len(s) > 254 {
		return ""
	}
	for _, r := range s {
		if r <= ' ' || r > '~' {
			return ""
		}
	}
	return s
}
