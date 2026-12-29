// SPDX-License-Identifier: AGPL-3.0-only

package webhook

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mailroom/internal/egress"
)

const (
	// Timeout is how long one request may take, answer included.
	Timeout = 10 * time.Second
	// maxAnswer is how much of the answer is read, and thrown away.
	maxAnswer = 1024
	// MaxAddressLen bounds a webhook's address.
	MaxAddressLen = 2048
)

// Reason says why a request was not accepted, from this fixed list. Nothing the receiver
// answered and no address a name led to is ever part of it: otherwise a webhook could be
// used to look around inside a network (ADR-076 section 6).
type Reason string

// The reasons.
const (
	Accepted     Reason = ""
	ReasonStatus Reason = "status"       // an answer that is not 2xx
	ReasonGone   Reason = "gone"         // 410: the receiver wants no more
	ReasonMoved  Reason = "redirect"     // 3xx, which is never followed
	ReasonDenied Reason = "notAllowed"   // the address as written is not one this server connects to
	ReasonSlow   Reason = "timeout"      // no answer in time
	ReasonTLS    Reason = "certificate"  // the certificate is not valid for the host
	ReasonNoWay  Reason = "noConnection" // anything else before an answer
)

// Result is what became of one request.
type Result struct {
	Reason Reason
	// Status is the answer's number, or 0 without one.
	Status int
	// RetryAfter is what the receiver asked for, or 0.
	RetryAfter time.Duration
}

// ErrAddress is why an address is refused when it is typed in. Its text is for the person.
type ErrAddress struct{ Why string }

func (e *ErrAddress) Error() string { return e.Why }

// Sender sends webhook requests through the guarded client.
type Sender struct {
	private map[string]bool
	// open: any host, https, public addresses only.
	open *egress.Client
	// listedTLS: a host the operator listed, https, public or private.
	listedTLS *egress.Client
	// listedPlain: a listed host over plain http, private addresses only. If its name
	// began to lead to a public address, the request would cross the internet unencrypted.
	listedPlain *egress.Client

	plainPolicy egress.Policy
	now         func() time.Time
}

// NewSender builds a Sender. privateHosts are what the operator listed: a host, for the
// usual ports of http and https, or a host and a port. Only that port is opened, because
// every user can send there and could otherwise try all the others.
func NewSender(privateHosts []string) *Sender {
	base := egress.Policy{Timeout: Timeout, MaxBytes: maxAnswer, MaxRedirects: -1, UserAgent: "Mailroom-Webhook"}
	tlsListed, plain := base, base
	tlsListed.Exempt = egress.IsPrivateNetwork // not link-local, where cloud metadata services are
	plain.Schemes, plain.PrivateOnly = []string{"http"}, true
	s := &Sender{private: map[string]bool{}, open: egress.New(base), listedTLS: egress.New(tlsListed),
		listedPlain: egress.New(plain), plainPolicy: plain, now: time.Now}
	for _, h := range privateHosts {
		if host, port, err := net.SplitHostPort(h); err == nil {
			s.private[net.JoinHostPort(hostKey(host), port)] = true
			continue
		}
		s.private[net.JoinHostPort(hostKey(h), "80")] = true
		s.private[net.JoinHostPort(hostKey(h), "443")] = true
	}
	return s
}

// listed reports whether the operator listed the host and port of u.
func (s *Sender) listed(u *url.URL) bool {
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return s.private[net.JoinHostPort(hostKey(u.Hostname()), port)]
}

func hostKey(h string) string { return strings.TrimSuffix(strings.ToLower(h), ".") }

// CheckAddress reports why an address cannot be used, or its host when it can. Where the
// name leads is checked at every connection and not here.
func (s *Sender) CheckAddress(raw string) (host string, err error) {
	if len(raw) > MaxAddressLen {
		return "", &ErrAddress{"the address is too long"}
	}
	u, perr := url.Parse(raw)
	if perr != nil || u.Host == "" || u.Hostname() == "" || u.Opaque != "" {
		return "", &ErrAddress{"this is not a web address"}
	}
	if u.User != nil {
		return "", &ErrAddress{"the address must not hold a user name or a password"}
	}
	if u.Fragment != "" || strings.Contains(raw, "#") {
		return "", &ErrAddress{"the address must not have a part after #"}
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !s.listed(u) {
			return "", &ErrAddress{"the address must start with https"}
		}
	default:
		return "", &ErrAddress{"the address must start with https"}
	}
	if err := s.client(u).CheckURL(u); err != nil {
		return "", &ErrAddress{"this server does not connect to that address"}
	}
	return u.Host, nil
}

func (s *Sender) client(u *url.URL) *egress.Client {
	switch {
	case !s.listed(u):
		return s.open
	case u.Scheme == "http":
		return s.listedPlain
	default:
		return s.listedTLS
	}
}

// Request is one webhook request.
type Request struct {
	Address string
	// ID is the same on every attempt of one delivery.
	ID      string
	Body    []byte
	Secrets []string
}

// Send makes one attempt. The error is ours alone (a secret that cannot sign); what the
// receiver or the network did is in the Result.
func (s *Sender) Send(ctx context.Context, r Request) (Result, error) {
	if _, err := s.CheckAddress(r.Address); err != nil {
		// Accepted once and not any more: the operator changed the list.
		return Result{Reason: ReasonDenied}, nil
	}
	at := s.now()
	sig, err := Sign(r.Secrets, r.ID, at, r.Body)
	if err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.Address, bytes.NewReader(r.Body))
	if err != nil {
		return Result{Reason: ReasonDenied}, nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("webhook-id", r.ID)
	req.Header.Set("webhook-timestamp", strconv.FormatInt(at.Unix(), 10))
	req.Header.Set("webhook-signature", sig)
	resp, err := s.client(req.URL).Do(req)
	if err != nil {
		return Result{Reason: reasonOf(err)}, nil
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body) // stops by itself at maxAnswer
	res := Result{Status: resp.StatusCode}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
	case resp.StatusCode == http.StatusGone:
		res.Reason = ReasonGone
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		res.Reason = ReasonMoved
	default:
		res.Reason = ReasonStatus
		res.RetryAfter = retryAfter(resp.Header.Get("Retry-After"), at)
	}
	return res, nil
}

func reasonOf(err error) Reason {
	var (
		ne   net.Error
		cert *tls.CertificateVerificationError
		auth x509.UnknownAuthorityError
		name x509.HostnameError
	)
	switch {
	case errors.As(err, &cert), errors.As(err, &auth), errors.As(err, &name):
		return ReasonTLS
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return ReasonSlow
	default:
		// Also when the name leads to a refused address. Told apart, the two would say which
		// names exist inside the server's network.
		return ReasonNoWay
	}
}

// maxRetryAfter is the longest wait a receiver can ask for.
const maxRetryAfter = 24 * time.Hour

func retryAfter(h string, now time.Time) time.Duration {
	var d time.Duration
	if n, err := strconv.ParseInt(strings.TrimSpace(h), 10, 64); err == nil {
		if n > int64(maxRetryAfter/time.Second) {
			return maxRetryAfter
		}
		d = time.Duration(n) * time.Second
	} else if at, err := http.ParseTime(h); err == nil {
		d = at.Sub(now)
	}
	return max(0, min(d, maxRetryAfter))
}
