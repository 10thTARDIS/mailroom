// SPDX-License-Identifier: AGPL-3.0-only

package oauthserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"mailroom/internal/store"
	"mailroom/internal/textcheck"
)

// The first-party client list (ADR-061 section 2).
//
// A client is first-party ONLY because the operator's configuration says so:
// MAILROOM_APP_CLIENTS is a list of Client ID Metadata Document URLs, each
// optionally pinned. Nothing a client says about itself can make it one, a
// registered or unlisted client declaring application_type "native" is still an
// agent client, and a client_id on the list resolves ONLY as first-party (it
// never reaches ADR-050's agent consent).
//
// Listing a URL is a standing delegation to whoever controls that host, so the
// documents are re-fetched at least hourly (the cache is clamped to one hour),
// a change to redirect_uris, client_name or application_type is logged at WARN
// and reported through the AppClientChanged hook, and a pin refuses a document
// whose redirect URIs no longer match.

// AppClient is one entry of the operator's list.
type AppClient struct {
	// ID is the document URL, which is the client_id.
	ID string
	// PinSHA256 is the lowercase hex SHA-256 of the document's sorted,
	// newline-joined redirect_uris, or "" for an unpinned entry.
	PinSHA256 string
	// DPoPRequired is the entry's "dpop=required" flag (ADR-062 section 6): its
	// devices are always bound to a key, a code grant without a proof is refused,
	// and a device with no key is refused at its next refresh.
	DPoPRequired bool
}

// AppClientChange is what a changed first-party document looked like before and
// after (ADR-061 section 2): recorded as an operator-visible Activity entry in
// increment 2; until then it is logged at WARN.
type AppClientChange struct {
	ClientID string
	Old, New AppDocSummary
}

// AppClientChangeNotice is a recorded change of a first-party document, as the
// operator's notice shows it (ADR-061 increment 2): kept for changeNoticeTTL
// after the change, in the document cache under "<client_id>#changed".
type AppClientChangeNotice struct {
	ClientID  string        `json:"client_id"`
	ChangedAt time.Time     `json:"changed_at"`
	Old       AppDocSummary `json:"old"`
	New       AppDocSummary `json:"new"`
}

// changeNoticeTTL is how long the operator is shown a change.
const changeNoticeTTL = 30 * 24 * time.Hour

// changedSuffix keys a change notice in the document cache (a client_id never
// contains '#', as for lastSuffix).
const changedSuffix = "#changed"

// AppClientChanges lists the recorded changes of the listed first-party apps'
// documents in the last changeNoticeTTL, newest first. A cache that cannot be
// read reports none (the WARN line was logged when the change was seen).
func (s *Server) AppClientChanges(ctx context.Context) []AppClientChangeNotice {
	if s.apps == nil || s.st == nil {
		return nil
	}
	var out []AppClientChangeNotice
	for _, id := range s.apps.ids() {
		raw, _, found, err := s.st.GetCIMDDocument(ctx, id+changedSuffix)
		if err != nil || !found {
			continue
		}
		var n AppClientChangeNotice
		if json.Unmarshal(raw, &n) == nil && n.ClientID == id {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ChangedAt.After(out[j].ChangedAt) })
	return out
}

// AppDocSummary is the part of a first-party document the change alert compares.
type AppDocSummary struct {
	Name            string   `json:"name"`
	ApplicationType string   `json:"application_type"`
	RedirectURIs    []string `json:"redirect_uris"`
}

// ParseAppClients reads MAILROOM_APP_CLIENTS entries: "<url>" optionally followed
// by "#" and options joined with "&": "sha256=<64 hex>" (the redirect pin) and
// "dpop=required" (ADR-062), as in "<url>#sha256=<64 hex>&dpop=required". Each
// URL must be a valid metadata-document URL (https, with a path). An unknown
// option is an error: a misspelt "dpop=requierd" must not quietly leave a
// published build unconstrained.
func ParseAppClients(entries []string) ([]AppClient, error) {
	var out []AppClient
	seen := map[string]bool{}
	for _, raw := range entries {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		id, opts, hasOpts := strings.Cut(raw, "#")
		if _, err := validCIMDURL(id); err != nil {
			return nil, fmt.Errorf("app client %q: %w", id, err)
		}
		c := AppClient{ID: id}
		if hasOpts {
			for _, opt := range strings.Split(opts, "&") {
				switch {
				case opt == "dpop=required":
					c.DPoPRequired = true
				case strings.HasPrefix(opt, "sha256="):
					hexPin := strings.TrimPrefix(opt, "sha256=")
					if len(hexPin) != 64 {
						return nil, fmt.Errorf("app client %q: a pin is #sha256=<64 hex digits>", id)
					}
					if _, err := hex.DecodeString(hexPin); err != nil {
						return nil, fmt.Errorf("app client %q: the pin is not hexadecimal", id)
					}
					if c.PinSHA256 != "" {
						return nil, fmt.Errorf("app client %q: the pin is given twice", id)
					}
					c.PinSHA256 = strings.ToLower(hexPin)
				default:
					return nil, fmt.Errorf("app client %q: unknown option %q (a pin is sha256=<64 hex digits>; the other option is dpop=required)", id, opt)
				}
			}
		}
		if seen[id] {
			return nil, fmt.Errorf("app client %q is listed twice", id)
		}
		seen[id] = true
		out = append(out, c)
	}
	return out, nil
}

// RedirectsPin is the pin value for a set of redirect URIs: the SHA-256 of the
// sorted, newline-joined list, lowercase hex.
func RedirectsPin(uris []string) string {
	s := slices.Clone(uris)
	slices.Sort(s)
	sum := sha256.Sum256([]byte(strings.Join(s, "\n")))
	return hex.EncodeToString(sum[:])
}

// appDocument is a first-party document as kept in the cache and compared.
type appDocument struct {
	Name            string   `json:"client_name"`
	ApplicationType string   `json:"application_type"`
	RedirectURIs    []string `json:"redirect_uris"`
}

func (d appDocument) summary() AppDocSummary {
	return AppDocSummary{Name: d.Name, ApplicationType: d.ApplicationType, RedirectURIs: slices.Clone(d.RedirectURIs)}
}

// appClients is the list, the opt-in for private-use schemes, and the last
// documents seen (for the change alert).
type appClients struct {
	byID         map[string]AppClient
	customScheme map[string]bool

	mu   sync.Mutex
	last map[string]appDocument
}

func newAppClients(list []AppClient, customScheme []string) *appClients {
	a := &appClients{byID: map[string]AppClient{}, customScheme: map[string]bool{}, last: map[string]appDocument{}}
	for _, c := range list {
		a.byID[c.ID] = c
	}
	for _, id := range customScheme {
		if id = strings.TrimSpace(id); id != "" {
			a.customScheme[id] = true
		}
	}
	return a
}

// listed reports whether id is on the operator's list. Nil-safe: no list, nobody
// is first-party.
func (a *appClients) listed(id string) (AppClient, bool) {
	if a == nil {
		return AppClient{}, false
	}
	c, ok := a.byID[id]
	return c, ok
}

// IDs are the listed client ids, sorted.
func (a *appClients) ids() []string {
	if a == nil {
		return nil
	}
	out := make([]string, 0, len(a.byID))
	for id := range a.byID {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

const (
	// lastSuffix names the cache entry holding the last document seen for a listed
	// client, for change detection across restarts and processes.
	lastSuffix = "#last"
	lastDocTTL = 30 * 24 * time.Hour
)

func (a *appClients) has(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, ok := a.last[id]
	return ok
}

func (a *appClients) seed(id string, d appDocument) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.last[id]; !ok {
		a.last[id] = d
	}
}

// note records the document just fetched for id and returns what it replaced,
// when that differs in a way worth alerting on.
func (a *appClients) note(id string, d appDocument) (old appDocument, changed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	old, had := a.last[id]
	a.last[id] = d
	if !had {
		return appDocument{}, false
	}
	ou, nu := slices.Clone(old.RedirectURIs), slices.Clone(d.RedirectURIs)
	slices.Sort(ou)
	slices.Sort(nu)
	return old, old.Name != d.Name || old.ApplicationType != d.ApplicationType || !slices.Equal(ou, nu)
}

// ---- redirect rules (ADR-061 section 2) -------------------------------------

// ErrAppRedirectURI is the reason a first-party redirect URI is not acceptable.
var ErrAppRedirectURI = errors.New("a first-party redirect URI is a claimed https URL on the document's own host, or (only for an opted-in client) the private-use form")

// reversedHost is the document host's labels reversed, lowercase:
// apps.example.com becomes com.example.apps.
func reversedHost(host string) string {
	labels := strings.Split(strings.ToLower(host), ".")
	slices.Reverse(labels)
	return strings.Join(labels, ".")
}

// ValidateAppRedirectURI checks one redirect URI of a first-party document. docHost
// is the document URL's host (without port is compared as written: a claimed https
// URL must be on exactly the document's host). allowCustom is the operator's
// opt-in for this client. Loopback and every other form are refused.
func ValidateAppRedirectURI(raw, docHost string, allowCustom bool) error {
	if raw == "" || len(raw) > maxRedirectURILen {
		return ErrAppRedirectURI
	}
	for _, c := range raw {
		if c < 0x21 || c == 0x7f || c == '\\' {
			return ErrAppRedirectURI
		}
	}
	if strings.Contains(raw, "#") {
		return ErrAppRedirectURI
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Fragment != "" {
		return ErrAppRedirectURI
	}
	switch u.Scheme {
	case "https":
		// A claimed link: the host is the document's host, matched exactly.
		if u.Host == "" || !strings.EqualFold(u.Host, docHost) || u.Opaque != "" || u.Path == "" || u.Path == "/" {
			return ErrAppRedirectURI
		}
		return nil
	case "http", "":
		return ErrAppRedirectURI // loopback and everything cleartext is refused
	default:
		// The private-use form (RFC 8252 section 7.1), opted in per client only.
		if !allowCustom {
			return ErrAppRedirectURI
		}
		// scheme ":/" path: a single slash, no authority, no query, no fragment.
		want := reversedHost(hostWithoutPort(docHost))
		if u.Scheme != want || u.Scheme != strings.ToLower(u.Scheme) {
			return ErrAppRedirectURI
		}
		prefix := u.Scheme + ":/"
		rest, ok := strings.CutPrefix(raw, prefix)
		if !ok || strings.HasPrefix(rest, "/") || rest == "" || u.Host != "" || u.RawQuery != "" || strings.Contains(raw, "?") {
			return ErrAppRedirectURI
		}
		return nil
	}
}

func hostWithoutPort(h string) string {
	if u, err := url.Parse("https://" + h); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return h
}

// MatchAppRedirectURI reports whether presented is exactly one of the
// registered URIs (byte for byte: no loopback-style port leniency) and passes the
// rules.
func MatchAppRedirectURI(registered []string, presented, docHost string, allowCustom bool) bool {
	if ValidateAppRedirectURI(presented, docHost, allowCustom) != nil {
		return false
	}
	return slices.Contains(registered, presented)
}

// parseAppDocument validates a first-party document against its client_id and the
// first-party rules (ADR-061 section 2).
func parseAppDocument(clientID string, body []byte, allowCustom bool) (appDocument, error) {
	var raw struct {
		ClientID        string   `json:"client_id"`
		Name            string   `json:"client_name"`
		Redirects       []string `json:"redirect_uris"`
		AuthMethod      *string  `json:"token_endpoint_auth_method"`
		ApplicationType string   `json:"application_type"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return appDocument{}, errors.New("the client metadata is not valid JSON")
	}
	if raw.ClientID != clientID {
		return appDocument{}, errors.New("the client metadata names a different client_id")
	}
	if raw.ApplicationType != "native" {
		return appDocument{}, errors.New(`a first-party app's metadata must say application_type "native"`)
	}
	if raw.AuthMethod != nil && *raw.AuthMethod != "none" {
		return appDocument{}, errors.New("only public clients (token_endpoint_auth_method none) are supported")
	}
	if err := textcheck.CheckName(raw.Name); err != nil {
		return appDocument{}, errors.New("the client metadata's client_name " + err.Error())
	}
	name := cleanName(raw.Name)
	if name == "" {
		return appDocument{}, errors.New("the client metadata has no client_name")
	}
	if len(raw.Redirects) == 0 || len(raw.Redirects) > maxClientURI {
		return appDocument{}, errors.New("the client metadata needs between 1 and 10 redirect_uris")
	}
	u, err := validCIMDURL(clientID)
	if err != nil {
		return appDocument{}, err
	}
	for _, r := range raw.Redirects {
		if err := ValidateAppRedirectURI(r, u.Host, allowCustom); err != nil {
			return appDocument{}, fmt.Errorf("a redirect_uri in the client metadata is not acceptable: %w", err)
		}
	}
	return appDocument{Name: name, ApplicationType: raw.ApplicationType, RedirectURIs: raw.Redirects}, nil
}

// appCacheTTL clamps a first-party document's cache lifetime to at most one hour
// (ADR-061 section 2): ADR-050's 24 hours is too long for a standing delegation.
func appCacheTTL(ttl time.Duration) time.Duration { return min(ttl, time.Hour) }

// resolveApp resolves a LISTED client_id: the cache, else a fetch (charged by
// allowFetch like any outbound request), validated as first-party, pinned,
// compared with the last document seen. It returns a Client of class app.
func (s *Server) resolveApp(ctx context.Context, entry AppClient, allowFetch func() bool) (Client, error) {
	allowCustom := s.apps.customScheme[entry.ID]
	check := func(d appDocument) (Client, error) {
		if entry.PinSHA256 != "" && RedirectsPin(d.RedirectURIs) != entry.PinSHA256 {
			return Client{}, errClient{"This application's registered return addresses no longer match what the operator approved, so it cannot be approved."}
		}
		return Client{ID: entry.ID, Name: d.Name, Kind: store.OAuthClientCIMD, Class: store.OAuthClassApp, RedirectURIs: d.RedirectURIs}, nil
	}
	if raw, _, found, err := s.st.GetCIMDDocument(ctx, entry.ID); err != nil {
		return Client{}, err
	} else if found {
		var d appDocument
		if json.Unmarshal(raw, &d) == nil && d.Name != "" && len(d.RedirectURIs) > 0 && d.ApplicationType == "native" {
			return check(d)
		}
	}
	if allowFetch != nil && !allowFetch() {
		return Client{}, errClient{"Too many applications were checked in a short time. Wait a moment and try again."}
	}
	return s.fetchApp(ctx, entry, allowCustom, check)
}

// fetchApp fetches, validates and caches a first-party document.
func (s *Server) fetchApp(ctx context.Context, entry AppClient, allowCustom bool, check func(appDocument) (Client, error)) (Client, error) {
	body, ttl, err := s.fetchCIMDBody(ctx, entry.ID)
	var d appDocument
	if err == nil {
		d, err = parseAppDocument(entry.ID, body, allowCustom)
	}
	if err != nil {
		s.log.InfoContext(ctx, "oauth: first-party client metadata refused", "client_id_host", hostOf(entry.ID), "err", err)
		return Client{}, errClient{"This application's identity could not be verified, so it cannot be approved."}
	}
	// Seed the comparison from the last document seen by ANY process (the cache,
	// under "<client_id>#last": a client_id never contains '#'), so a change made
	// while this process was down is still noticed after a restart.
	if !s.apps.has(entry.ID) {
		if raw, _, found, gerr := s.st.GetCIMDDocument(ctx, entry.ID+lastSuffix); gerr == nil && found {
			var prev appDocument
			if json.Unmarshal(raw, &prev) == nil && prev.Name != "" {
				s.apps.seed(entry.ID, prev)
			}
		}
	}
	// The change alert is about what the OPERATOR delegated, so it runs before the
	// pin decides: a document that no longer matches its pin is refused AND reported.
	if old, changed := s.apps.note(entry.ID, d); changed {
		s.log.WarnContext(ctx, "oauth: a first-party app's metadata document CHANGED (listing it is a standing delegation to its host)",
			"client_id", entry.ID, "old_name", old.Name, "new_name", d.Name,
			"old_application_type", old.ApplicationType, "new_application_type", d.ApplicationType,
			"old_redirect_uris", old.RedirectURIs, "new_redirect_uris", d.RedirectURIs)
		// The operator's notice: kept in the document cache, so it survives a
		// restart and is shown to admins in account health for 30 days.
		now := time.Now().UTC()
		if raw, merr := json.Marshal(AppClientChangeNotice{ClientID: entry.ID, ChangedAt: now, Old: old.summary(), New: d.summary()}); merr == nil {
			if _, perr := s.st.PutCIMDDocument(ctx, entry.ID+changedSuffix, raw, now.Add(changeNoticeTTL)); perr != nil {
				s.log.WarnContext(ctx, "oauth: could not record the first-party document change for the operator", "err", perr)
			}
		}
		if s.appChanged != nil {
			s.appChanged(context.WithoutCancel(ctx), AppClientChange{ClientID: entry.ID, Old: old.summary(), New: d.summary()})
		}
	}
	if raw, merr := json.Marshal(d); merr == nil {
		if _, perr := s.st.PutCIMDDocument(ctx, entry.ID+lastSuffix, raw, time.Now().Add(lastDocTTL)); perr != nil {
			s.log.WarnContext(ctx, "oauth: could not remember the first-party document for change detection", "err", perr)
		}
	}
	c, cerr := check(d)
	if cerr != nil {
		s.log.WarnContext(ctx, "oauth: a first-party app's metadata document no longer matches its pin; refused",
			"client_id", entry.ID)
		return Client{}, cerr
	}
	raw, _ := json.Marshal(d)
	if _, perr := s.st.PutCIMDDocument(ctx, entry.ID, raw, time.Now().Add(appCacheTTL(ttl))); perr != nil {
		s.log.WarnContext(ctx, "oauth: could not cache first-party client metadata", "err", perr)
	}
	return c, nil
}

// RefreshAppClients re-fetches every listed document now (ADR-061 section 2: at
// least hourly), so a change is noticed when it happens and not when someone next
// signs in. It returns how many documents were fetched and how many were refused.
// Nothing is cached for a refused one.
func (s *Server) RefreshAppClients(ctx context.Context) (fetched, refused int) {
	if s.apps == nil {
		return 0, 0
	}
	for _, id := range s.apps.ids() {
		entry := s.apps.byID[id]
		if _, err := s.fetchApp(ctx, entry, s.apps.customScheme[id], func(d appDocument) (Client, error) {
			if entry.PinSHA256 != "" && RedirectsPin(d.RedirectURIs) != entry.PinSHA256 {
				return Client{}, errClient{"pin"}
			}
			return Client{}, nil
		}); err != nil {
			refused++
			continue
		}
		fetched++
	}
	return fetched, refused
}
