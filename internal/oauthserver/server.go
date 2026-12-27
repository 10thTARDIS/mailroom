// SPDX-License-Identifier: AGPL-3.0-only

// Package oauthserver is Mailroom's OAuth 2.1 authorization server for /mcp
// (ADR-050). A grant is an API key row of kind 'oauth', so everything an
// approved client may do is decided by the gate ADR-042 already enforces; this
// package only issues, rotates and revokes the tokens that resolve to it.
//
// It owns no database access: everything goes through internal/store.
package oauthserver

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/dpop"
	"mailroom/internal/servertext"
	"mailroom/internal/store"
)

// MCPResourcePath is the resource the tokens are issued for.
const MCPResourcePath = "/mcp"

// JMAPResourcePath is the resource a first-party app's tokens are issued for
// (ADR-061 section 1): the JMAP API, never /mcp.
const JMAPResourcePath = "/jmap"

// Token lifetimes (ADR-050 section 3, section 5).
const (
	AccessTokenTTL  = time.Hour
	RefreshTokenTTL = 30 * 24 * time.Hour
	CodeTTL         = 60 * time.Second
)

// Policy is the key policy the consent screen presents: the closed scope set
// and the limit bounds ApiKey/set enforces. cmd/mailroom fills it from
// internal/api so there is one source.
type Policy struct {
	Scopes         []string // the closed set, in display order
	Destructive    []string // scopes that may wait for approval
	DefaultRate    int
	MaxRate        int
	DefaultBudget  int
	MaxBudget      int
	DefaultSuspend bool
	// DefaultScopes is what an authorization request that names no scope asks
	// for, and what the protected-resource metadata advertises.
	DefaultScopes []string
}

// GrantApproval is what a consent decision asks the grant writer to store.
type GrantApproval struct {
	ClientID, ClientName, ClientKind, RedirectHost string
	Scopes                                         []string
	ConfirmScopes                                  []string
	// AccountIDs nil means every account.
	AccountIDs       []string
	RatePerMinute    int
	DailyBudget      int
	SuspendOnAnomaly bool
	// AcknowledgeSendAndDelete is set only when the user typed the confirmation.
	AcknowledgeSendAndDelete bool
}

// ApproveFunc creates or updates the grant for the signed-in user inside tx,
// through the same validation and audit ApiKey/set uses (internal/api). A
// non-empty refusal is a user-facing reason; err is a server fault.
type ApproveFunc func(ctx context.Context, tx *store.UserTx, in GrantApproval) (key store.APIKey, refusal string, err error)

// Config configures a Server.
type Config struct {
	// Issuer is the origin (https://host[:port]); the resource is Issuer+/mcp.
	Issuer string
	Store  *store.Store
	Policy Policy
	// Approve writes the grant. Required.
	Approve ApproveFunc
	// Alert pushes the refresh-reuse anomaly to the user. Optional.
	Alert func(userID ulid.ULID, key store.APIKey)
	// CIMD is the metadata fetcher; nil builds the guarded one from
	// AllowPrivateClientHosts.
	CIMD Doer
	// CIMDTimeout bounds one metadata fetch; zero means 5 seconds.
	CIMDTimeout             time.Duration
	AllowPrivateClientHosts bool
	// DCR is MAILROOM_OAUTH_DCR: Dynamic Client Registration (register.go). When
	// false the registration endpoint answers 404 and the metadata omits
	// registration_endpoint.
	DCR bool
	// MaxUnusedRegistrations caps registrations no live grant uses; zero means
	// store.MaxUnusedRegisteredClients. A test seam.
	MaxUnusedRegistrations int
	// Now is the registration limiter's clock; nil means time.Now. A test seam.
	Now     func() time.Time
	Limiter *auth.FailureLimiter
	Logger  *slog.Logger

	// App is first-party app sign-in (ADR-061). The zero value is OFF: no client
	// is first-party, no route behaves differently, and a device token is just an
	// unknown credential.
	App AppConfig
}

// AppConfig is first-party app sign-in's configuration (ADR-061 section 2).
type AppConfig struct {
	// Clients is the operator's list (MAILROOM_APP_CLIENTS). Empty means app
	// sign-in is off entirely.
	Clients []AppClient
	// CustomSchemeClients are the client ids (document URLs) the operator opted in
	// to private-use redirect schemes (MAILROOM_APP_CLIENTS_ALLOW_CUSTOM_SCHEME).
	CustomSchemeClients []string
	// SignInOff is MAILROOM_APP_SIGNIN=off: the authorize and consent branch and
	// the code grant refuse as for an unknown client; existing devices keep
	// working (refresh, revoke) until revoked.
	SignInOff bool
	// Device connects the branch to the provider, the key custody and the alerts.
	Device DeviceDeps
	// DPoPNonceKey keys the stateless server nonces of DPoP (ADR-062): every
	// process serving the token endpoint must hold the same key, so they agree on
	// what is current. At least 32 bytes. Nil draws a random one, which is right
	// for a single process only.
	DPoPNonceKey []byte
	// ClientChanged is told when a listed document's redirect_uris, client_name or
	// application_type changed (the operator-visible Activity entry is increment
	// 2; it is logged at WARN regardless). Optional.
	ClientChanged func(ctx context.Context, c AppClientChange)
}

// RecheckResult is how a provider re-check of a device ended.
type RecheckResult int

const (
	// RecheckOK: the device is confirmed, or inside the outage allowance.
	RecheckOK RecheckResult = iota
	// RecheckRefused: the provider (or the resolver) refused the user; the device
	// has been revoked.
	RecheckRefused
	// RecheckUnavailable: the provider could not be reached and the outage
	// allowance has passed. Nothing is committed: the refresh token stays usable.
	RecheckUnavailable
)

// DeviceEvent is a security-relevant event of a device (ADR-061 section 5).
type DeviceEvent struct {
	// Kind is one of the store.DeviceAudit* actions.
	Kind      string
	UserID    ulid.ULID
	SessionID ulid.ULID
	Client    string
	Device    string
	// Cause splits a refresh reuse: "same_address_recent" (likely a client bug or
	// a lost response) or "other" (likely theft).
	Cause string
}

// DeviceDeps is everything the app branch needs from cmd/mailroom. A nil
// RoundTrip means there is no provider (dev-auth, ADR-061 section 9).
type DeviceDeps struct {
	// RoundTrip sends the browser through the provider for one request (the
	// device flow state, internal/auth). Nil under dev-auth.
	RoundTrip func(w http.ResponseWriter, r *http.Request, userID, requestID ulid.ULID, rawRequest string) error
	// Seal and Open protect the device's provider tokens and the sealed retry pair
	// under the user's key. ownerID binds the ciphertext to a request or a
	// session or a token, purpose to what it is.
	Seal func(ctx context.Context, userID, ownerID ulid.ULID, purpose, plaintext string) ([]byte, error)
	Open func(ctx context.Context, userID, ownerID ulid.ULID, purpose string, ct []byte) (string, error)
	// Recheck runs the provider re-check (ADR-048 sections 4 and 4a) of a device
	// whose last confirmation is stale, before a refresh is served. Nil under
	// dev-auth: a device there is never renewed.
	Recheck func(ctx context.Context, ref auth.SessionRef) RecheckResult
	// RevokeProvider revokes a sealed provider refresh token at the provider
	// (RFC 7009), after commit. Nil means none.
	RevokeProvider func(userID, ownerID ulid.ULID, sealedRefresh []byte)
	// Event is told of a new device, a refresh reuse, a code replay, a sign-out.
	// Optional: push and email delivery are increment 2.
	Event func(ctx context.Context, e DeviceEvent)
	// RecheckInterval is how stale a confirmation may be before a refresh
	// re-checks the provider (ADR-048: 15 minutes).
	RecheckInterval time.Duration
}

// Server is the authorization server.
type Server struct {
	issuer   string
	resource string
	// jmapResource is the resource a first-party app's tokens are issued for.
	jmapResource string
	// apps is the first-party list, nil when app sign-in is off.
	apps       *appClients
	appOff     bool
	dev        DeviceDeps
	appChanged func(context.Context, AppClientChange)
	nonces     *dpop.Nonces
	now        func() time.Time
	st         *store.Store
	policy     Policy
	approve    ApproveFunc
	alert      func(ulid.ULID, store.APIKey)
	cimd       Doer
	cimdTTO    time.Duration
	limiter    *auth.FailureLimiter
	dcr        bool
	maxUnused  int
	regSem     chan struct{}
	regLimit   *regLimiter
	// authLimiter is charged on every authorization request: the endpoint is
	// reachable by anyone and may cause one outbound metadata fetch.
	authLimiter *auth.FailureLimiter
	log         *slog.Logger
}

// New builds a Server.
func New(c Config) (*Server, error) {
	u, err := url.Parse(c.Issuer)
	if err != nil || u.Host == "" || u.Path != "" {
		return nil, fmt.Errorf("oauthserver: issuer %q must be an origin", c.Issuer)
	}
	if c.Store == nil || c.Approve == nil {
		return nil, errors.New("oauthserver: a store and a grant writer are required")
	}
	s := &Server{issuer: c.Issuer, resource: c.Issuer + MCPResourcePath, jmapResource: c.Issuer + JMAPResourcePath,
		st: c.Store, policy: c.Policy,
		approve: c.Approve, alert: c.Alert, cimd: c.CIMD, limiter: c.Limiter, log: c.Logger,
		dcr: c.DCR, regLimit: newRegLimiter(), regSem: make(chan struct{}, registrationConcurrency), maxUnused: c.MaxUnusedRegistrations}
	if s.maxUnused <= 0 {
		s.maxUnused = store.MaxUnusedRegisteredClients
	}
	if c.Now != nil {
		s.regLimit.now = c.Now
	}
	s.now = time.Now
	if c.Now != nil {
		s.now = c.Now
	}
	s.cimdTTO = c.CIMDTimeout
	if s.cimdTTO <= 0 {
		s.cimdTTO = cimdTimeout
	}
	if s.cimd == nil {
		s.cimd = NewCIMDClient(c.AllowPrivateClientHosts)
	}
	if s.limiter == nil {
		s.limiter = auth.NewFailureLimiter(0, 0)
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	s.authLimiter = auth.NewFailureLimiter(30, 2*time.Second)
	if len(c.App.Clients) > 0 {
		// The device's provider tokens and a refresh token's retry pair are sealed;
		// without a sealer the app branch could only fail late, in a transaction.
		if c.App.Device.Seal == nil || c.App.Device.Open == nil {
			return nil, errors.New("oauthserver: app sign-in needs a sealer for the device's provider tokens")
		}
		s.apps = newAppClients(c.App.Clients, c.App.CustomSchemeClients)
		s.appOff, s.dev, s.appChanged = c.App.SignInOff, c.App.Device, c.App.ClientChanged
		if s.dev.RecheckInterval <= 0 {
			s.dev.RecheckInterval = auth.DefaultRenewInterval
		}
		if err := s.setNonceKey(c.App.DPoPNonceKey); err != nil {
			return nil, fmt.Errorf("oauthserver: DPoP nonce key: %w", err)
		}
	}
	return s, nil
}

// UseLimiter makes the token and revocation endpoints charge their failures to
// l, the bearer gate's per-address failure limiter, so a guesser has ONE budget
// across both (ADR-050 section 6).
func (s *Server) UseLimiter(l *auth.FailureLimiter) {
	if l != nil {
		s.limiter = l
	}
}

// AppEnabled reports whether first-party app sign-in is configured at all (the
// operator listed at least one client). Devices already signed in resolve and
// refresh whenever it is true, even with MAILROOM_APP_SIGNIN=off.
func (s *Server) AppEnabled() bool { return s != nil && s.apps != nil }

// Resource is the canonical resource indicator.
func (s *Server) Resource() string { return s.resource }

// MetadataURL is the protected-resource metadata URL for /mcp.
func (s *Server) MetadataURL() string {
	return s.issuer + "/.well-known/oauth-protected-resource" + MCPResourcePath
}

// Challenge is the WWW-Authenticate value of a refused /mcp request.
func (s *Server) Challenge() string {
	return `Bearer realm="mailroom", resource_metadata="` + s.MetadataURL() + `", scope="` +
		strings.Join(s.policy.DefaultScopes, " ") + `"`
}

// NotFound is the handler of every OAuth route when the surface is off.
func NotFound() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	})
}

// Client is a resolved OAuth client.
type Client struct {
	ID, Name, Kind string
	// Class is store.OAuthClassApp for a client on the operator's first-party
	// list and store.OAuthClassAgent (the zero value read as such) for every
	// other client (ADR-061 section 2).
	Class        string
	RedirectURIs []string
	OwnerID      *ulid.ULID
}

// errClient is a client that cannot be used; its text is safe to show.
// errClient is a client the page cannot go on with: a catalog key and its
// parameters, shown to the person in their language.
type errClient struct {
	key string
	kv  []string
}

// Error is the English text, for logs and tests.
func (e errClient) Error() string { return servertext.EnglishLocale.T(e.key, e.kv...) }

// text is the message in loc's language.
func (e errClient) text(loc servertext.Locale) string { return loc.T(e.key, e.kv...) }

// resolveClient decides by SHAPE first: an https URL is a metadata-document
// client and is never looked up among registered clients; a minted id
// (mc_/rc_ plus 32 hex) is looked up only there; anything else is unknown.
func (s *Server) resolveClient(ctx context.Context, id string, allowFetch func() bool) (Client, error) {
	if entry, listed := s.apps.listed(id); listed {
		// A listed client resolves ONLY as first-party, whatever else it could be.
		if s.appOff {
			return Client{}, errClient{key: "server.error.clientNotRegistered"}
		}
		return s.resolveApp(ctx, entry, allowFetch)
	}
	switch {
	case id == "":
		return Client{}, errClient{key: "server.error.clientMissing"}
	case IsCIMDClientID(id):
		return s.resolveCIMD(ctx, id, allowFetch)
	case manualClientID.MatchString(id):
		c, found, err := s.st.ResolveOAuthClient(ctx, id)
		if err != nil {
			return Client{}, err
		}
		if !found {
			return Client{}, errClient{key: "server.error.clientNotRegistered"}
		}
		return Client{ID: c.ID, Name: c.Name, Kind: c.Kind, RedirectURIs: c.RedirectURIs, OwnerID: c.OwnerID}, nil
	}
	return Client{}, errClient{key: "server.error.clientNotRegistered"}
}

func (s *Server) resolveCIMD(ctx context.Context, id string, allowFetch func() bool) (Client, error) {
	if _, err := validCIMDURL(id); err != nil {
		return Client{}, errClient{key: "server.error.clientUnverifiedWhy", kv: []string{"why", err.Error()}}
	}
	if raw, _, found, err := s.st.GetCIMDDocument(ctx, id); err != nil {
		return Client{}, err
	} else if found {
		var d cimdDocument
		if json.Unmarshal(raw, &d) == nil && d.Name != "" && len(d.RedirectURIs) > 0 {
			return Client{ID: id, Name: d.Name, Kind: store.OAuthClientCIMD, RedirectURIs: d.RedirectURIs}, nil
		}
	}
	// A cache miss causes an outbound request: that is charged.
	if allowFetch != nil && !allowFetch() {
		return Client{}, errClient{key: "server.error.clientRateLimited"}
	}
	doc, ttl, err := s.fetchCIMD(ctx, id)
	if err != nil {
		s.log.InfoContext(ctx, "oauth: client metadata refused", "client_id_host", hostOf(id), "err", err)
		return Client{}, errClient{key: "server.error.clientUnverified"}
	}
	raw, _ := json.Marshal(doc)
	if _, err := s.st.PutCIMDDocument(ctx, id, raw, time.Now().Add(ttl)); err != nil {
		s.log.WarnContext(ctx, "oauth: could not cache client metadata", "err", err)
	}
	return Client{ID: id, Name: doc.Name, Kind: store.OAuthClientCIMD, RedirectURIs: doc.RedirectURIs}, nil
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

// ---- small helpers ---------------------------------------------------------

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// randomSecret returns prefix plus 256 random bits, and its SHA-256.
func randomSecret(prefix string) (secret string, hash [32]byte, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", [32]byte{}, err
	}
	secret = prefix + strings.ToLower(b32.EncodeToString(buf))
	return secret, sha256.Sum256([]byte(secret)), nil
}

func hashOf(secret string) [32]byte { return sha256.Sum256([]byte(secret)) }

// normalizeResource folds scheme and host case and ignores a trailing slash; a
// missing resource means the canonical one.
func (s *Server) resourceMatches(presented string) bool {
	return resourceIs(presented, s.resource)
}

// jmapResourceMatches is resourceMatches for a first-party app (ADR-061 section
// 1): the resource is <issuer>/jmap, and an app that asks for /mcp is
// invalid_target, exactly as an agent client that asks for /jmap is.
func (s *Server) jmapResourceMatches(presented string) bool {
	return resourceIs(presented, s.jmapResource)
}

func resourceIs(presented, canonical string) bool {
	if presented == "" {
		return true
	}
	u, err := url.Parse(presented)
	if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return false
	}
	got := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + strings.TrimSuffix(u.EscapedPath(), "/")
	return got == strings.ToLower(canonical)
}

func clientIP(r *http.Request) string {
	h := r.RemoteAddr
	if i := strings.LastIndex(h, ":"); i > 0 {
		h = h[:i]
	}
	return strings.Trim(h, "[]")
}
