// SPDX-License-Identifier: AGPL-3.0-only

package oauthserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/servertext"
	"mailroom/internal/store"
)

// The consent screen (ADR-050 section 5): server-rendered, one inline style
// pinned by CSP hash, no script, framing refused. It is the API key form for an
// app: what it may read, what it may change, and sending and deleting with the
// ask-first choice beside each, in the words Settings uses.
//
// form-action is deliberately NOT in the policy: Chromium applies it to the
// redirect that follows the POST, which goes to the client's redirect URI, so
// 'self' would break every approval there. With no script and every value
// escaped by html/template there is no injection to exploit it through.

// A scope in plain words is the catalog's "apiKeys.scope.<scope>" entry, the same
// words the key dialog in the web app shows (one key, so they cannot drift), in
// the reader's language. The raw name is shown beside it, secondary.

// scopeWords is a scope in words; the raw name for one the catalog lacks, so a
// new scope is shown rather than hidden.
func scopeWords(loc servertext.Locale, scope string) string {
	if k := "apiKeys.scope." + scope; servertext.Has(k) {
		return loc.T(k)
	}
	return scope
}

// localeFor is the language for a signed-in user's request: their saved language
// (DeskPreferences.language), then the browser's Accept-Language, then English.
// A failed read of the setting is not a failed page: it falls back to the browser's.
func (s *Server) localeFor(r *http.Request, userID ulid.ULID) servertext.Locale {
	var setting string
	if s.st.Connected() {
		_ = s.st.UserTx(r.Context(), userID, func(tx *store.UserTx) error {
			var err error
			setting, err = tx.DeskLanguage(r.Context())
			return err
		})
	}
	return servertext.FromRequest(r, setting)
}

// The page's palette is CSS custom properties, light first and dark under
// prefers-color-scheme. consent_test.go checks the contrast of every pair.
const pageCSS = `:root{color-scheme:light dark;--bg:#ffffff;--fg:#1a1a1a;--muted:#4b5563;--line:#6b7280;--btn:#1d4ed8;--btn-fg:#ffffff;--warn-bg:#fffbeb;--warn-line:#92400e;--err-bg:#fef2f2;--err-line:#b91c1c;--focus:#1d4ed8}
@media (prefers-color-scheme:dark){:root{--bg:#111827;--fg:#f3f4f6;--muted:#d1d5db;--line:#9ca3af;--btn:#93c5fd;--btn-fg:#0b1220;--warn-bg:#2a1f05;--warn-line:#fbbf24;--err-bg:#3b0d0d;--err-line:#fca5a5;--focus:#93c5fd}}
body{margin:0;background:var(--bg);color:var(--fg);font:1rem/1.5 system-ui,sans-serif}
main{max-width:40rem;margin:0 auto;padding:1rem}
h1{font-size:1.5rem;line-height:1.25}
h2{font-size:1.25rem;line-height:1.25;margin-top:1.5rem}
fieldset{border:1px solid var(--line);border-radius:.5rem;margin:1rem 0;padding:.5rem 1rem .75rem;min-width:0}
legend{font-weight:600;padding:0 .25rem}
label{display:block;padding:.3rem 0}
.ask{margin-left:1.75rem}
input[type=checkbox],input[type=radio]{width:1.25rem;height:1.25rem;margin:0 .5rem 0 0;vertical-align:-.2rem}
input[type=number],input[type=text]{display:block;box-sizing:border-box;width:100%;max-width:20rem;min-height:2.75rem;margin-top:.25rem;padding:.4rem .6rem;font:inherit;color:var(--fg);background:var(--bg);border:1px solid var(--line);border-radius:.375rem}
code{font-size:.875em;color:var(--muted);overflow-wrap:anywhere}
.hint{margin:.25rem 0;color:var(--muted);font-size:.875rem}
.warn,.err{margin:1rem 0;padding:.5rem 1rem;border:2px solid;border-radius:.5rem}
.warn{background:var(--warn-bg);border-color:var(--warn-line)}
.err{background:var(--err-bg);border-color:var(--err-line)}
.new{font-weight:700}
.facts{margin:1rem 0;display:grid;grid-template-columns:max-content 1fr;gap:.25rem 1rem}
.facts dt{font-weight:600}
.facts dd{margin:0;overflow-wrap:anywhere}
.sub{margin-left:1.75rem}
.actions{display:flex;flex-wrap:wrap;gap:.75rem;margin:1.5rem 0}
button{min-height:2.75rem;padding:.5rem 1.25rem;font:inherit;cursor:pointer;border:2px solid var(--btn);border-radius:.375rem}
button.primary{background:var(--btn);color:var(--btn-fg)}
button.secondary{background:transparent;color:var(--fg);border-color:var(--line)}
:focus-visible{outline:3px solid var(--focus);outline-offset:2px}
@media (max-width:30rem){main{padding:.75rem}.actions button{flex:1 1 100%}.ask,.sub{margin-left:0}.facts{grid-template-columns:1fr}.facts dd{margin-bottom:.5rem}}`

func sha256Source(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

var pageCSP = strings.Join([]string{
	"default-src 'none'",
	"style-src " + sha256Source(pageCSS),
	"base-uri 'none'",
	"frame-ancestors 'none'",
}, "; ")

// scopeRow is one scope on the page. Destructive scopes carry the ask-first
// choice, shown right beside them.
type scopeRow struct {
	Name        string
	Words       string
	Checked     bool
	New         bool
	NewTag      string // "(new)" in the reader's language, shown when New
	Destructive bool
	AskChecked  bool
	AskLabel    string
}

// scopeGroup is one fieldset of scopes: read, change, or sending and deleting.
type scopeGroup struct {
	Title       string
	Hint        string
	Destructive bool
	AskHint     string
	Rows        []scopeRow
}

type accountRow struct {
	ID      string
	Name    string
	Checked bool
}

type consentView struct {
	CSS             template.CSS
	RequestID       string
	ClientName      string
	Verified        bool   // identified by the host of its client_id
	ClientHost      string // that host
	Registered      string // "manual" for the user's own registration
	RedirectHost    string
	LoopbackWarning bool
	Groups          []scopeGroup // ticked from the request or the grant
	AlsoGroups      []scopeGroup // everything else in the closed set, unticked
	ShowAck         bool         // the typed send-and-delete confirmation
	Unavailable     []string
	Accounts        []accountRow
	Restricted      bool
	Rate            int
	Budget          int
	Suspend         bool
	Reauth          bool
	Error           string
	MaxRate         int
	MaxBudget       int
	AskHint         string
}

const groupTmpl = `{{define "group"}}<fieldset><legend>{{.Title}}</legend>
<p class="hint">{{.Hint}}</p>
{{range .Rows}}<label><input type="checkbox" name="scope" value="{{.Name}}"{{if .Checked}} checked{{end}}> {{.Words}} <code>{{.Name}}</code>{{if .New}} <span class="new">{{.NewTag}}</span>{{end}}</label>
{{if .Destructive}}<label class="ask"><input type="checkbox" name="confirm" value="{{.Name}}"{{if .AskChecked}} checked{{end}}> {{.AskLabel}}</label>
{{end}}{{end}}
{{if .Destructive}}<p class="hint">{{.AskHint}}</p>{{end}}
</fieldset>{{end}}`

// consentPage is what the consent template renders: the view, the language, and
// the sentences that carry markup around a value, built once per render.
type consentPage struct {
	consentView
	L           servertext.Locale
	Intro       template.HTML
	Redirect    template.HTML
	ReauthText  template.HTML
	AckLabel    template.HTML
	Unavailable template.HTML
}

var consentTmpl = template.Must(template.Must(template.New("consent").Parse(groupTmpl)).Parse(`<!doctype html>
<html lang="{{.L.HTMLLang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light dark">
<meta name="referrer" content="no-referrer"><title>{{.L.H "server.consent.title"}}</title><style>{{.CSS}}</style></head>
<body><main>
<h1>{{.L.H "server.consent.heading" "client" .ClientName}}</h1>
{{if .Error}}<p class="err" role="alert">{{.Error}}</p>{{end}}
<p>{{.Intro}}</p>
<p>{{.Redirect}}</p>
{{if .LoopbackWarning}}<p class="warn" role="note">{{.L.H "server.consent.loopback"}}</p>{{end}}
{{if .Reauth}}<p>{{.ReauthText}}</p>{{end}}
<form method="post" action="/oauth/consent">
<input type="hidden" name="request" value="{{.RequestID}}">
{{range $g := .Groups}}{{template "group" $g}}{{end}}
{{if .AlsoGroups}}<h2>{{.L.H "server.consent.alsoAllow"}}</h2>
<p class="hint">{{.L.H "server.consent.alsoAllowHint"}}</p>
{{range $g := .AlsoGroups}}{{template "group" $g}}{{end}}{{end}}
{{if .ShowAck}}<fieldset><legend>{{.L.H "server.consent.ackLegend"}}</legend>
<p class="hint" id="ack-help">{{.L.H "server.consent.ackHelp"}}</p>
<label for="ack">{{.AckLabel}}</label>
<input type="text" id="ack" name="ack" autocomplete="off" spellcheck="false" aria-describedby="ack-help">
</fieldset>{{end}}
{{if .Unavailable}}<p class="hint">{{.Unavailable}}</p>{{end}}
<fieldset><legend>{{.L.H "server.consent.accountsLegend"}}</legend>
<label><input type="radio" name="accounts_mode" value="all"{{if not .Restricted}} checked{{end}}> {{.L.H "server.consent.accountsAll"}}</label>
<label><input type="radio" name="accounts_mode" value="some"{{if .Restricted}} checked{{end}}> {{.L.H "server.consent.accountsSome"}}</label>
{{range .Accounts}}<label class="sub"><input type="checkbox" name="account" value="{{.ID}}"{{if .Checked}} checked{{end}}> {{.Name}}</label>{{end}}
</fieldset>
<fieldset><legend>{{.L.H "server.consent.limitsLegend"}}</legend>
<label for="rate">{{.L.H "server.consent.rate"}}</label>
<input type="number" id="rate" name="rate" min="1" max="{{.MaxRate}}" value="{{.Rate}}" aria-describedby="rate-help">
<p class="hint" id="rate-help">{{.L.H "server.consent.range" "max" (printf "%d" .MaxRate)}}</p>
<label for="budget">{{.L.H "server.consent.budget"}}</label>
<input type="number" id="budget" name="budget" min="1" max="{{.MaxBudget}}" value="{{.Budget}}" aria-describedby="budget-help">
<p class="hint" id="budget-help">{{.L.H "server.consent.range" "max" (printf "%d" .MaxBudget)}}</p>
<label><input type="checkbox" name="suspend" value="1"{{if .Suspend}} checked{{end}}> {{.L.H "server.consent.suspend"}}</label>
</fieldset>
<div class="actions"><button type="submit" class="primary" name="action" value="approve">{{.L.H "server.consent.approve"}}</button>
<button type="submit" class="secondary" name="action" value="deny">{{.L.H "server.consent.deny"}}</button></div>
</form></main></body></html>`))

var errorTmpl = template.Must(template.New("err").Parse(`<!doctype html>
<html lang="{{.L.HTMLLang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>{{.L.H "server.page.errorTitle"}}</title><style>{{.CSS}}</style></head><body><main><h1>{{.L.H "server.page.errorHeading"}}</h1><p class="err" role="alert">{{.Msg}}</p></main></body></html>`))

func setPageHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Vary", "Accept-Language")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", pageCSP)
}

// errorPage shows msg, already in the reader's language (loc.T).
func errorPage(w http.ResponseWriter, loc servertext.Locale, status int, msg string) {
	var buf bytes.Buffer
	if err := errorTmpl.Execute(&buf, map[string]any{"CSS": template.CSS(pageCSS), "Msg": msg, "L": loc}); err != nil {
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	setPageHeaders(w)
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func renderConsent(w http.ResponseWriter, status int, loc servertext.Locale, v consentView) {
	v.CSS = template.CSS(pageCSS)
	page := consentPage{consentView: v, L: loc}
	switch {
	case v.Verified:
		page.Intro = loc.HTML("server.consent.verified", servertext.Strong("client", v.ClientName), servertext.Strong("host", v.ClientHost))
	case v.Registered == "manual":
		page.Intro = loc.HTML("server.consent.manual", servertext.Strong("client", v.ClientName))
	default:
		page.Intro = loc.HTML("server.consent.unverified", servertext.Strong("client", v.ClientName)) +
			" <em>" + loc.H("server.consent.unverifiedNote") + "</em>"
	}
	page.Redirect = loc.HTML("server.consent.redirect", servertext.Strong("host", v.RedirectHost))
	page.ReauthText = loc.HTML("server.consent.reauth", servertext.Span("new", "new", loc.T("server.consent.newBadge")))
	page.AckLabel = loc.HTML("server.consent.ackLabel", servertext.Code("phrase", loc.T("server.consent.ackPhrase")))
	if len(v.Unavailable) > 0 {
		var list template.HTML
		for i, sc := range v.Unavailable {
			if i > 0 {
				list += ", "
			}
			list += template.HTML("<code>" + template.HTMLEscapeString(sc) + "</code>")
		}
		page.Unavailable = loc.HTML("server.consent.unavailable", servertext.Raw("scopes", list))
	}
	var buf bytes.Buffer
	if err := consentTmpl.Execute(&buf, page); err != nil {
		errorPage(w, loc, http.StatusInternalServerError, loc.T("server.error.pageFailed"))
		return
	}
	setPageHeaders(w)
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// offered is the requested scopes that are in the closed set, in the closed
// set's order, and the requested ones that are not.
func (s *Server) offered(requested []string) (known, unknown []string) {
	for _, sc := range s.policy.Scopes {
		if slices.Contains(requested, sc) {
			known = append(known, sc)
		}
	}
	for _, sc := range requested {
		if !slices.Contains(s.policy.Scopes, sc) && !slices.Contains(unknown, sc) {
			unknown = append(unknown, sc)
		}
	}
	return known, unknown
}

// preticked is what the consent page starts ticked: the request's scopes that
// are in the closed set, plus (on re-authorization) the scopes the grant already
// holds. It decides only what is pre-ticked, never what may be granted.
func (s *Server) preticked(requested, grantScopes []string) []string {
	known, _ := s.offered(requested)
	var out []string
	for _, sc := range s.policy.Scopes {
		if slices.Contains(known, sc) || slices.Contains(grantScopes, sc) {
			out = append(out, sc)
		}
	}
	return out
}

// ceiling is the most a decision may grant: the whole closed set (ADR-050
// section 5, amended). The page offers every scope, the requested ones ticked
// and the rest under "Also allow", because a client that asks only for the
// starting set and supports neither custom scopes nor step-up could otherwise
// never be granted more. consentFor renders it and parseDecision enforces it,
// from this one function so they cannot drift. Unknown scopes are not in it.
func (s *Server) ceiling() []string { return s.policy.Scopes }

func (s *Server) buildConsent(ctx context.Context, tx *store.UserTx, loc servertext.Locale, req store.NewOAuthRequest, rawID, errMsg string) (consentView, error) {
	return s.consentFor(ctx, tx, loc, req.ClientID, req.ClientName, req.ClientKind, req.RedirectHost, req.AllLoopback, req.Scopes, rawID, errMsg)
}

func (s *Server) consentFor(ctx context.Context, tx *store.UserTx, loc servertext.Locale, clientID, name, kind, redirectHost string, loopback bool, requested []string, rawID, errMsg string) (consentView, error) {
	known, unknown := s.offered(requested)
	v := consentView{RequestID: rawID, ClientName: name, RedirectHost: redirectHost, LoopbackWarning: loopback,
		Unavailable: unknown, Rate: s.policy.DefaultRate, Budget: s.policy.DefaultBudget, Suspend: s.policy.DefaultSuspend,
		Error: errMsg, MaxRate: s.policy.MaxRate, MaxBudget: s.policy.MaxBudget}
	if kind == store.OAuthClientCIMD {
		v.Verified, v.ClientHost = true, hostOf(clientID)
	}
	if kind == store.OAuthClientManual {
		v.Registered = "manual"
	}
	grant, hasGrant, err := tx.LockOAuthGrantForClient(ctx, clientID)
	if err != nil {
		return v, err
	}
	accounts, err := tx.ListAccounts(ctx)
	if err != nil {
		return v, err
	}
	scopes := known
	if hasGrant {
		v.Reauth = true
		scopes = s.preticked(requested, grant.Scopes)
		v.Rate, v.Budget, v.Suspend = grant.RatePerMin, grant.DailyBudget, grant.SuspendOnAnomaly
		v.Restricted = grant.AccountIDs != nil
	}
	v.Groups, v.AlsoGroups, v.AskHint = s.groupsFor(loc, scopes, grant, hasGrant)
	v.ShowAck = len(s.policy.Destructive) > 0
	for _, a := range accounts {
		row := accountRow{ID: a.ID.String(), Name: a.Name}
		if hasGrant && grant.AccountIDs != nil {
			for _, id := range grant.AccountIDs {
				if id == a.ID {
					row.Checked = true
				}
			}
		}
		v.Accounts = append(v.Accounts, row)
	}
	return v, nil
}

// groupsFor arranges every scope of the closed set into the page's groups: read,
// change, and sending and deleting, each scope in words with its raw name beside
// it. Scopes in ticked go in the first list, ticked; every other scope goes in
// the second, unticked ("Also allow"). A destructive scope's ask-first box starts
// ticked wherever it is, so ticking the scope holds it for approval by default.
func (s *Server) groupsFor(loc servertext.Locale, ticked []string, grant store.APIKey, hasGrant bool) (main, also []scopeGroup, hint string) {
	build := func(want bool) []scopeGroup {
		groups := []*scopeGroup{
			{Title: loc.T("server.consent.groupRead"), Hint: loc.T("server.consent.groupReadHint")},
			{Title: loc.T("server.consent.groupChange"), Hint: loc.T("server.consent.groupChangeHint")},
			{Title: loc.T("server.consent.groupDestructive"), Destructive: true,
				Hint: loc.T("server.consent.groupDestructiveHint"), AskHint: loc.T("apiKeys.create.askFirstHint")},
		}
		for _, sc := range s.policy.Scopes {
			if slices.Contains(ticked, sc) != want {
				continue
			}
			row := scopeRow{Name: sc, Words: scopeWords(loc, sc), Checked: want}
			if want && hasGrant && !slices.Contains(grant.Scopes, sc) {
				row.New, row.NewTag = true, loc.T("server.consent.newTag")
			}
			g := groups[1]
			switch {
			case slices.Contains(s.policy.Destructive, sc):
				g = groups[2]
				// Destructive scopes start as "ask me first", and keep the grant's
				// own choice on re-authorization when it already holds the scope.
				row.Destructive, row.AskChecked = true, true
				row.AskLabel = loc.T("apiKeys.create.askFirstFor", "scope", scopeWords(loc, sc))
				if hasGrant && slices.Contains(grant.Scopes, sc) {
					row.AskChecked = slices.Contains(grant.ConfirmScopes, sc)
				}
			case strings.HasSuffix(sc, ":read"):
				g = groups[0]
			}
			g.Rows = append(g.Rows, row)
		}
		var out []scopeGroup
		for _, g := range groups {
			if len(g.Rows) > 0 {
				out = append(out, *g)
			}
		}
		return out
	}
	return build(true), build(false), loc.T("apiKeys.create.askFirstHint")
}

var errRefused = errors.New("oauthserver: decision refused")

// Consent is POST /oauth/consent: the user's decision. It must be mounted
// behind the session gate; it carries its own auth.CSRFGuard, so a cross-site
// POST is refused (403) wherever it is mounted. The request id is single use and
// is the caller's own (RLS): a forged, replayed, expired or other user's
// decision is refused identically.
func (s *Server) Consent() http.Handler {
	return auth.CSRFGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, ok := auth.UserIDFromContext(r.Context())
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		loc := s.localeFor(r, userID)
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err := r.ParseForm(); err != nil {
			errorPage(w, loc, http.StatusBadRequest, loc.T("server.error.formUnreadable"))
			return
		}
		rawID := r.PostForm.Get("request")
		action := r.PostForm.Get("action")
		if rawID == "" || (action != "approve" && action != "deny") {
			errorPage(w, loc, http.StatusBadRequest, loc.T("server.error.approvalInvalid"))
			return
		}
		hash := hashOf(rawID)

		var (
			req      store.OAuthRequest
			redirect string
			refusal  string
			gone     bool
			deniedCT []byte
		)
		err := s.st.UserTx(r.Context(), userID, func(tx *store.UserTx) error {
			var found bool
			var err error
			req, found, err = tx.GetOAuthRequest(r.Context(), hash)
			if err != nil {
				return err
			}
			if !found || req.DecidedAt != nil {
				gone = true
				return errRefused
			}
			if req.ClientClass == store.OAuthClassApp {
				// A first-party app's request has no scopes to choose and no grant:
				// its own decision (ADR-061 section 1 steps 5 and 6).
				if s.apps == nil || s.appOff {
					gone = true
					return errRefused
				}
				rd, aerr := s.appDecision(r.Context(), tx, loc, userID, req, action, &refusal, &gone, &deniedCT)
				redirect = rd
				return aerr
			}
			if action == "deny" {
				if decided, err := tx.DecideOAuthRequest(r.Context(), req.ID); err != nil || !decided {
					gone = !decided
					if err == nil {
						err = errRefused
					}
					return err
				}
				redirect = "deny"
				return nil
			}
			in, msg := s.parseDecision(r, loc, req, s.ceiling())
			if msg != "" {
				refusal = msg
				return errRefused
			}
			if decided, err := tx.DecideOAuthRequest(r.Context(), req.ID); err != nil || !decided {
				gone = !decided
				if err == nil {
					err = errRefused
				}
				return err
			}
			// The same writer ApiKey/set uses: validation, caps, audit.
			key, msg, err := s.approve(r.Context(), tx, in)
			if err != nil {
				return err
			}
			if msg != "" {
				refusal = msg
				return errRefused
			}
			code, codeHash, err := randomSecret("mrcode_")
			if err != nil {
				return err
			}
			if err := tx.InsertOAuthCode(r.Context(), store.NewOAuthCode{ID: store.NewULID(), Hash: codeHash,
				APIKeyID: key.ID, ClientID: req.ClientID, RedirectURI: req.RedirectURI,
				CodeChallenge: req.CodeChallenge, Resource: req.Resource, Scopes: key.Scopes, TTL: CodeTTL}); err != nil {
				return err
			}
			redirect = code
			return nil
		})
		switch {
		case err == nil:
		case errors.Is(err, errRefused) && gone && refusal != "":
			// A request whose provider round trip never completed (app branch): it
			// cannot be approved, and the message says why.
			errorPage(w, loc, http.StatusBadRequest, refusal)
			return
		case errors.Is(err, errRefused) && gone:
			errorPage(w, loc, http.StatusBadRequest, loc.T("server.error.approvalExpired"))
			return
		case errors.Is(err, errRefused):
			// The request is still undecided (the transaction rolled back):
			// show the page again with the reason.
			var v consentView
			verr := s.st.UserTx(r.Context(), userID, func(tx *store.UserTx) error {
				var e error
				v, e = s.consentFor(r.Context(), tx, loc, req.ClientID, req.ClientName, req.ClientKind, req.RedirectHost,
					req.AllLoopback, req.Scopes, rawID, refusal)
				return e
			})
			if verr != nil {
				errorPage(w, loc, http.StatusServiceUnavailable, loc.T("server.error.fault"))
				return
			}
			renderConsent(w, http.StatusUnprocessableEntity, loc, v)
			return
		default:
			s.log.ErrorContext(r.Context(), "oauth: consent", "err", err)
			errorPage(w, loc, http.StatusServiceUnavailable, loc.T("server.error.fault"))
			return
		}
		if redirect == "deny" {
			if len(deniedCT) > 0 && s.dev.RevokeProvider != nil {
				s.dev.RevokeProvider(userID, req.ID, deniedCT)
			}
			s.redirectError(w, r, req.RedirectURI, req.State, "access_denied", "the user denied the request")
			return
		}
		s.redirectBack(w, r, req.RedirectURI, req.State, map[string]string{"code": redirect})
	}), "", s.log)
}

// parseDecision turns the posted form into a grant approval, enforcing the
// ceiling: a grant can hold only scopes in the closed set, however the form was
// crafted. The request decides only what the page pre-ticks.
func (s *Server) parseDecision(r *http.Request, loc servertext.Locale, req store.OAuthRequest, offered []string) (GrantApproval, string) {
	f := r.PostForm
	in := GrantApproval{ClientID: req.ClientID, ClientName: req.ClientName, ClientKind: req.ClientKind,
		RedirectHost: req.RedirectHost}
	for _, sc := range f["scope"] {
		if !slices.Contains(offered, sc) {
			return in, loc.T("server.consent.scopeNotRequested", "scope", sc)
		}
		if !slices.Contains(in.Scopes, sc) {
			in.Scopes = append(in.Scopes, sc)
		}
	}
	if len(in.Scopes) == 0 {
		return in, loc.T("server.consent.chooseOne")
	}
	in.ConfirmScopes = []string{}
	for _, sc := range f["confirm"] {
		if slices.Contains(s.policy.Destructive, sc) && slices.Contains(in.Scopes, sc) && !slices.Contains(in.ConfirmScopes, sc) {
			in.ConfirmScopes = append(in.ConfirmScopes, sc)
		}
	}
	if f.Get("accounts_mode") == "some" {
		in.AccountIDs = []string{}
		for _, id := range f["account"] {
			if _, err := ulid.Parse(id); err != nil {
				return in, loc.T("server.consent.chooseAccountsFromList")
			}
			in.AccountIDs = append(in.AccountIDs, id)
		}
		if len(in.AccountIDs) == 0 {
			return in, loc.T("server.consent.chooseAnAccount")
		}
	}
	var err error
	if in.RatePerMinute, err = strconv.Atoi(strings.TrimSpace(f.Get("rate"))); err != nil {
		return in, loc.T("server.consent.rateNumber")
	}
	if in.DailyBudget, err = strconv.Atoi(strings.TrimSpace(f.Get("budget"))); err != nil {
		return in, loc.T("server.consent.budgetNumber")
	}
	in.SuspendOnAnomaly = f.Get("suspend") == "1"
	hasBoth := true
	for _, sc := range s.policy.Destructive {
		hasBoth = hasBoth && slices.Contains(in.Scopes, sc)
	}
	if hasBoth && len(s.policy.Destructive) > 0 {
		// The phrase to type is shown in the reader's language; the English words
		// are accepted too, so a page that fell back to English still works.
		typed := strings.ToLower(strings.Join(strings.Fields(f.Get("ack")), " "))
		phrase := loc.T("server.consent.ackPhrase")
		if typed != strings.ToLower(phrase) && typed != strings.ToLower(servertext.EnglishLocale.T("server.consent.ackPhrase")) {
			return in, loc.T("server.consent.ackRequired", "phrase", phrase)
		}
		in.AcknowledgeSendAndDelete = true
	}
	return in, ""
}
