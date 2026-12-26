// SPDX-License-Identifier: AGPL-3.0-only

package relay

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// APPLE'S PUSH SERVICE (APNs), and nothing else of Apple's. It takes a JSON object of at
// most 4,096 bytes over HTTP/2, with a token signed by the app publisher's key.

const (
	appleProduction = "https://api.push.apple.com"
	appleSandbox    = "https://api.sandbox.push.apple.com"

	// Apple refuses a token older than an hour, and a new one more often than every
	// twenty minutes.
	appleTokenAge = 40 * time.Minute

	applePayloadMax = 4096
)

// AppleKey is the publisher's signing key and what it is for.
type AppleKey struct {
	Key    *ecdsa.PrivateKey
	KeyID  string
	TeamID string
	// Topic is the app's bundle id.
	Topic string
}

// ParseAppleKey reads the .p8 file Apple gives out.
func ParseAppleKey(file []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(file)
	if block == nil {
		return nil, errors.New("relay: the Apple key file is not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		// The error of the parser is left out: it can quote what it was given.
		return nil, errors.New("relay: the Apple key file holds no PKCS#8 key")
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("relay: the Apple key is not a P-256 key")
	}
	return key, nil
}

// outcome is what became of one message.
type outcome int

const (
	sent    outcome = iota
	gone            // the app is not on that phone any more
	busy            // try again later
	refused         // Apple does not accept the relay itself: its key, its topic
	unfit           // this one message is wrong
)

// apple sends to APNs.
type apple struct {
	cred       AppleKey
	client     *http.Client
	production string
	sandbox    string
	now        func() time.Time

	mu       sync.Mutex
	token    string
	signedAt time.Time
}

func newApple(cred AppleKey, client *http.Client, now func() time.Time) *apple {
	return &apple{cred: cred, client: client, production: appleProduction, sandbox: appleSandbox, now: now}
}

// providerToken is the signed token, the same one until it is old.
func (a *apple) providerToken() (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if age := now.Sub(a.signedAt); a.token != "" && age >= 0 && age < appleTokenAge {
		return a.token, nil
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: a.cred.Key},
		(&jose.SignerOptions{}).WithHeader("kid", a.cred.KeyID))
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{"iss": a.cred.TeamID, "iat": now.Unix()})
	if err != nil {
		return "", err
	}
	obj, err := signer.Sign(claims)
	if err != nil {
		return "", err
	}
	token, err := obj.CompactSerialize()
	if err != nil {
		return "", err
	}
	a.token, a.signedAt = token, now
	return token, nil
}

// message is what the relay was given, without looking into it.
type message struct {
	body   []byte
	ttl    time.Duration
	urgent bool
	// probe is a message nobody sees, only to learn whether Apple knows the phone.
	probe   bool
	replace string // the RFC 8030 Topic: a later message takes the place of an earlier one
}

// applePayload wraps the encrypted message. The app's extension decrypts `m` and writes
// the real notification. What stands in `alert` is seen only when it could not, so it
// says nothing that would be wrong for any message.
func applePayload(body []byte) ([]byte, error) {
	return json.Marshal(map[string]any{
		"aps": map[string]any{
			"alert":           map[string]string{"title": "Mailroom", "body": "Open Mailroom to see what is new."},
			"mutable-content": 1,
			"sound":           "default",
		},
		"m": base64.RawURLEncoding.EncodeToString(body),
	})
}

func (a *apple) send(ctx context.Context, e Entry, m message) (outcome, error) {
	payload, kind := []byte(`{"aps":{"content-available":1}}`), "background"
	var err error
	if !m.probe {
		kind = "alert"
		payload, err = applePayload(m.body)
	}
	if err != nil {
		return unfit, err
	}
	if len(payload) > applePayloadMax {
		return unfit, fmt.Errorf("relay: %d bytes for Apple", len(payload))
	}
	token, err := a.providerToken()
	if err != nil {
		return refused, fmt.Errorf("relay: sign the token for Apple: %w", err)
	}
	host := a.production
	if e.Sandbox {
		host = a.sandbox
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, host+"/3/device/"+e.Token, bytes.NewReader(payload))
	if err != nil {
		return unfit, errors.New("relay: build the request to Apple")
	}
	h := req.Header
	h.Set("Authorization", "bearer "+token)
	h.Set("Content-Type", "application/json")
	h.Set("apns-topic", a.cred.Topic)
	h.Set("apns-push-type", kind)
	h.Set("apns-priority", "10")
	if !m.urgent {
		h.Set("apns-priority", "5")
	}
	h.Set("apns-expiration", "0")
	if m.ttl > 0 {
		h.Set("apns-expiration", strconv.FormatInt(a.now().Add(m.ttl).Unix(), 10))
	}
	if m.replace != "" {
		h.Set("apns-collapse-id", m.replace)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		// Not %w: the error quotes the address, and the phone's token is in it.
		return busy, errors.New("relay: no answer from Apple")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return sent, nil
	}
	var said struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&said)
	err = fmt.Errorf("relay: Apple answered %d %.60q", resp.StatusCode, said.Reason)
	switch {
	case resp.StatusCode == http.StatusGone, said.Reason == "BadDeviceToken":
		return gone, err
	case resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode >= 500:
		return busy, err
	case resp.StatusCode == http.StatusForbidden, said.Reason == "DeviceTokenNotForTopic", said.Reason == "BadTopic", said.Reason == "TopicDisallowed", said.Reason == "MissingTopic":
		// NOT gone, although Apple words one of them as a fault of the phone's token: a
		// wrong bundle id in the relay's settings would then delete every phone.
		return refused, err
	default:
		return unfit, err
	}
}
