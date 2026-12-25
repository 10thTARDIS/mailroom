// SPDX-License-Identifier: AGPL-3.0-only

package unsubscribe

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"mailroom/internal/egress"
)

// Outcome of the one request. A closed set, part of the API.
type Outcome string

const (
	// Accepted: the sender's server answered 2xx.
	Accepted Outcome = "accepted"
	// Refused: it answered anything else, a redirect included.
	Refused Outcome = "refused"
	// Unreachable: no answer, or the address is not one Mailroom may connect to.
	Unreachable Outcome = "unreachable"
)

// sendTimeout bounds the whole request.
const sendTimeout = 10 * time.Second

var errAddress = errors.New("unsubscribe: address not permitted")

// checkAddress: https, a host, no user name, port 443.
func checkAddress(u *url.URL) error {
	if !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" || u.User != nil ||
		(u.Port() != "" && u.Port() != "443") {
		return errAddress
	}
	return nil
}

// HTTPClient is the guarded client. *egress.Client satisfies it.
type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

// NewClient returns the client one-click requests go through: https only,
// public addresses only, no redirects.
func NewClient() *egress.Client { return egress.New(policy()) }

func policy() egress.Policy {
	return egress.Policy{Timeout: sendTimeout, MaxBytes: 1, MaxRedirects: -1}
}

// Send makes the one request. There is no retry. The answer's status is read and
// its body is not. status is 0 when there was no answer.
//
// The error is deliberately not returned: it would quote the address.
func Send(ctx context.Context, c HTTPClient, o *Offer) (out Outcome, status int) {
	return send(ctx, c, o, checkAddress)
}

// send is Send with its address check apart, so a test can use a real server,
// which is never on port 443.
func send(ctx context.Context, c HTTPClient, o *Offer, check func(*url.URL) error) (out Outcome, status int) {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	ctx = egress.WithRequestCheck(ctx, check)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.Address.String(), strings.NewReader(oneClickBody))
	if err != nil {
		return Unreachable, 0
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// One connection for one request, and no body net/http could send again.
	req.Close, req.GetBody = true, nil
	resp, err := c.Do(req)
	if err != nil {
		return Unreachable, 0
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return Accepted, resp.StatusCode
	}
	return Refused, resp.StatusCode
}
