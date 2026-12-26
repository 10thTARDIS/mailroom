// SPDX-License-Identifier: AGPL-3.0-only

// Package relay passes notifications from Mailroom servers to iPhones (ADR-075). Only the
// holder of an app's key can send to an iPhone app, so the servers of everyone who uses
// the publisher's app send through the publisher's relay.
//
// To a server it is an ordinary Web Push service (RFC 8030). A phone asks for an endpoint
// and gives it to its server, with two keys, as a browser does. The server encrypts for
// those keys (RFC 8291) before anything reaches the relay.
//
// WHAT IT MUST NEVER HOLD, and tests check: what a message says, a log of messages, or a
// phone's token or endpoint in a log line.
package relay

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"mailroom/internal/clientaddr"
	"mailroom/internal/webpush"
)

const (
	// MaxMessage is the largest encrypted message. In base64 and with its wrapping it
	// then fits the 4,096 bytes Apple takes. RFC 8030 lets a service refuse a larger
	// one, and Mailroom's own are at most about 2,500.
	MaxMessage = 2900

	maxTTL        = 28 * 24 * time.Hour
	unusedDays    = 90
	perPhone      = 20
	sendTimeout   = 15 * time.Second
	maxEndpoints  = 1_000_000
	endpointBytes = 24
)

// Limits are what one hour allows.
type Limits struct {
	// Messages for each endpoint.
	Messages int
	// NewEndpoints for each address, and NewEndpointsAll for everyone together.
	NewEndpoints    int
	NewEndpointsAll int
}

// DefaultLimits are generous for a person and small for a flood. A mailbox that gets a
// message a minute stays below the first.
func DefaultLimits() Limits { return Limits{Messages: 120, NewEndpoints: 30, NewEndpointsAll: 5000} }

// Config is what New needs. A nil Apple is a relay that is not set up: it runs, says so
// at /healthz, and sends nothing.
type Config struct {
	// Origin is the relay's public address, https and without a path.
	Origin         string
	Book           *Book
	Apple          *AppleKey
	Limits         Limits
	TrustedProxies []netip.Prefix
	Log            *slog.Logger
	// Client reaches Apple. Nil is a client of its own.
	Client *http.Client
	// Now is the clock. Nil is the real one.
	Now func() time.Time
}

// Relay is the HTTP service.
type Relay struct {
	origin  string
	book    *Book
	apple   *apple
	trusted []netip.Prefix
	log     *slog.Logger
	now     func() time.Time

	messages, all *hourly
	fromAddress   byAddress

	// refusing is whether Apple turned the relay itself away the last time.
	refusing atomic.Bool
}

// New builds the relay.
func New(c Config) *Relay {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	r := &Relay{
		origin: c.Origin, book: c.Book, trusted: c.TrustedProxies, log: c.Log, now: c.Now,
		messages:    newHourly(c.Limits.Messages, c.Now),
		fromAddress: newByAddress(c.Limits.NewEndpoints, c.Now),
		all:         newHourly(c.Limits.NewEndpointsAll, c.Now),
	}
	if c.Apple != nil {
		client := c.Client
		if client == nil {
			client = &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 10 * time.Minute}}
		}
		// Apple does not redirect. Following one would carry the token elsewhere.
		own := *client
		own.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		r.apple = newApple(*c.Apple, &own, c.Now)
	}
	return r
}

// Handler is the relay's routes.
func (r *Relay) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/endpoints", r.create)
	mux.HandleFunc("POST /p/{name}", r.push)
	mux.HandleFunc("DELETE /p/{name}", r.remove)
	mux.HandleFunc("GET /healthz", r.health)
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, q)
	})
}

func (r *Relay) today() int64 { return r.now().Unix() / 86400 }

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func refuse(w http.ResponseWriter, status int, why string) {
	reply(w, status, map[string]string{"error": why})
}

func (r *Relay) tooMany(w http.ResponseWriter, h *hourly) {
	w.Header().Set("Retry-After", strconv.Itoa(int(h.untilNextHour().Seconds())))
	refuse(w, http.StatusTooManyRequests, "too many requests")
}

// Apple does not say how long a token is, only that it changes. Today it is 64 digits.
var appleToken = regexp.MustCompile(`^(?:[0-9a-f]{2}){32,100}$`)

// create makes an endpoint for a phone. Any copy of the app may ask; what it gets is only
// good for sending to the phone whose token it named.
func (r *Relay) create(w http.ResponseWriter, q *http.Request) {
	// A form of another website cannot send this type without the browser asking first.
	if mt, _, err := mime.ParseMediaType(q.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		refuse(w, http.StatusUnsupportedMediaType, "send application/json")
		return
	}
	if r.apple == nil {
		refuse(w, http.StatusServiceUnavailable, "this relay is not set up")
		return
	}
	var in struct {
		Token    string `json:"token"`
		Sandbox  bool   `json:"sandbox"`
		VAPIDKey string `json:"vapidKey"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, q.Body, 2048)).Decode(&in); err != nil {
		refuse(w, http.StatusBadRequest, "not valid JSON")
		return
	}
	in.Token = strings.ToLower(in.Token)
	if !appleToken.MatchString(in.Token) {
		refuse(w, http.StatusBadRequest, "token is not a device token")
		return
	}
	if _, err := webpush.ParseVAPIDPublicKey(in.VAPIDKey); err != nil {
		refuse(w, http.StatusBadRequest, "vapidKey is not a VAPID public key")
		return
	}
	// Counted after the checks, and the address before everyone: one address that is
	// over its own limit must not use up what is there for all.
	if !r.fromAddress.allow(clientaddr.Of(q, r.trusted)) {
		r.tooMany(w, r.all)
		return
	}
	if !r.all.allow("") {
		r.log.Warn("the limit of new endpoints for everyone is reached")
		r.tooMany(w, r.all)
		return
	}
	if r.book.Len() >= maxEndpoints {
		r.log.Error("the relay is full")
		refuse(w, http.StatusServiceUnavailable, "the relay is full")
		return
	}
	// Apple is asked whether there is such a phone. Without this, made-up tokens would
	// fill the book until nobody else fits in.
	e := Entry{Token: in.Token, Sandbox: in.Sandbox, Key: in.VAPIDKey, Day: r.today()}
	ctx, cancel := context.WithTimeout(q.Context(), sendTimeout)
	defer cancel()
	switch what, err := r.ask(ctx, e, message{probe: true}); what {
	case sent:
	case gone:
		refuse(w, http.StatusBadRequest, "Apple knows no phone with this token")
		return
	default:
		r.unsent(w, what, err)
		return
	}
	raw := make([]byte, endpointBytes)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	e.Name = base64.RawURLEncoding.EncodeToString(raw)
	if err := r.book.Add(e, perPhone); err != nil {
		r.log.Error("could not store an endpoint", "err", err)
		refuse(w, http.StatusInternalServerError, "could not be stored")
		return
	}
	reply(w, http.StatusCreated, map[string]string{"endpoint": r.origin + "/p/" + e.Name})
}

// remove deletes an endpoint. Knowing its name is what it takes: only the phone and its
// server do, and either may end it.
func (r *Relay) remove(w http.ResponseWriter, q *http.Request) {
	found, err := r.book.Delete(q.PathValue("name"))
	switch {
	case err != nil:
		r.log.Error("could not delete an endpoint", "err", err)
		refuse(w, http.StatusInternalServerError, "could not be deleted")
	case !found:
		refuse(w, http.StatusNotFound, "no such endpoint")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// push is RFC 8030 section 5: a server sends one message.
func (r *Relay) push(w http.ResponseWriter, q *http.Request) {
	name := q.PathValue("name")
	e, ok := r.book.Get(name)
	if !ok {
		// A Web Push sender drops the endpoint on this answer, which is right: the phone
		// asks for a new one when the app next starts.
		refuse(w, http.StatusNotFound, "no such endpoint")
		return
	}
	key, err := webpush.VerifyVAPID(q.Header.Get("Authorization"), r.origin, r.now())
	if err != nil {
		w.Header().Set("WWW-Authenticate", "vapid")
		refuse(w, http.StatusUnauthorized, "no valid VAPID authorization")
		return
	}
	if key != e.Key {
		refuse(w, http.StatusForbidden, "the endpoint belongs to another server")
		return
	}
	m, status, why := readMessage(w, q)
	if status != 0 {
		refuse(w, status, why)
		return
	}
	if !r.messages.allow(name) {
		r.tooMany(w, r.messages)
		return
	}
	if r.apple == nil {
		refuse(w, http.StatusServiceUnavailable, "this relay is not set up")
		return
	}

	ctx, cancel := context.WithTimeout(q.Context(), sendTimeout)
	defer cancel()
	switch what, err := r.ask(ctx, e, m); what {
	case sent:
		if err := r.book.Used(name, r.today()); err != nil {
			r.log.Error("could not note that an endpoint is in use", "err", err)
		}
		w.WriteHeader(http.StatusCreated)
	case gone:
		if _, err := r.book.Delete(name); err != nil {
			r.log.Error("could not delete an endpoint", "err", err)
		}
		refuse(w, http.StatusGone, "the app is no longer on this phone")
	default:
		r.unsent(w, what, err)
	}
}

// ask sends to Apple and keeps in mind whether Apple accepts the relay.
func (r *Relay) ask(ctx context.Context, e Entry, m message) (outcome, error) {
	what, err := r.apple.send(ctx, e, m)
	switch what {
	case refused:
		if !r.refusing.Swap(true) {
			r.log.Error("Apple refuses this relay: check its key, key id, team id and topic", "err", err)
		}
	case sent:
		if r.refusing.Swap(false) {
			r.log.Info("Apple accepts this relay again")
		}
	}
	return what, err
}

// unsent answers for a message that did not go out and says nothing about the phone.
func (r *Relay) unsent(w http.ResponseWriter, what outcome, err error) {
	switch what {
	case refused:
		refuse(w, http.StatusBadGateway, "the relay is not accepted by Apple")
	case busy:
		w.Header().Set("Retry-After", "60")
		refuse(w, http.StatusServiceUnavailable, "try again later")
	default:
		r.log.Warn("Apple did not take a message", "err", err)
		refuse(w, http.StatusBadGateway, "the message was not taken")
	}
}

// RFC 8030 section 5.4: at most 32 characters of the base64url alphabet.
var topic = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// readMessage takes the message as it is. It checks its form and size, and cannot check
// more: the relay has no key to it.
func readMessage(w http.ResponseWriter, q *http.Request) (message, int, string) {
	var m message
	if q.Header.Get("Content-Encoding") != "aes128gcm" {
		return m, http.StatusUnsupportedMediaType, "only aes128gcm is accepted: the message must be encrypted"
	}
	ttl, err := strconv.ParseUint(q.Header.Get("TTL"), 10, 31)
	if err != nil {
		return m, http.StatusBadRequest, "TTL is missing or not a number"
	}
	m.ttl = min(time.Duration(ttl)*time.Second, maxTTL)
	switch q.Header.Get("Urgency") {
	case "", "normal", "high":
		m.urgent = true
	case "low", "very-low":
	default:
		return m, http.StatusBadRequest, "Urgency is not one of the four"
	}
	if t := q.Header.Get("Topic"); t != "" {
		if !topic.MatchString(t) {
			return m, http.StatusBadRequest, "Topic is not valid"
		}
		m.replace = t
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, q.Body, MaxMessage))
	var large *http.MaxBytesError
	switch {
	case errors.As(err, &large):
		return m, http.StatusRequestEntityTooLarge, "the message is too large"
	case err != nil:
		return m, http.StatusBadRequest, "the message did not arrive"
	case !looksEncrypted(body):
		return m, http.StatusBadRequest, "the message is not encrypted"
	}
	m.body = body
	return m, 0, ""
}

// looksEncrypted checks the head of an RFC 8291 message: a salt, the record size, and a
// 65-byte public key, then at least one byte and its tag. A server that forgot to encrypt
// is told so, instead of its text going out to Apple.
func looksEncrypted(b []byte) bool {
	const head = 16 + 4 + 1 + 65
	return len(b) > head+16 && b[20] == 65 && b[21] == 4
}

// health is for the operator's monitoring. It says nothing about anyone.
func (r *Relay) health(w http.ResponseWriter, _ *http.Request) {
	state := "ready"
	switch {
	case r.apple == nil:
		state = "not set up"
	case r.refusing.Load():
		state = "refused"
	}
	reply(w, http.StatusOK, map[string]string{"status": "ok", "apple": state})
}

// Run removes unused endpoints, once at the start and then daily, until ctx ends.
func (r *Relay) Run(ctx context.Context) {
	for {
		if n, err := r.book.Sweep(r.today() - unusedDays); err != nil {
			r.log.Error("could not remove unused endpoints", "err", err)
		} else if n > 0 {
			r.log.Info("removed unused endpoints", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}
