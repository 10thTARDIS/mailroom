// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"html/template"
	"net/http"
	"net/url"

	"mailroom/internal/servertext"
)

// middlewareOptions configures Middleware's behavior on an unauthenticated
// request.
type middlewareOptions struct {
	onUnauthenticated http.HandlerFunc
}

// MiddlewareOption customizes Middleware.
type MiddlewareOption func(*middlewareOptions)

// OAuthAuthorizePath is the OAuth authorization endpoint, whose query survives
// the sign-in round trip (see WithUnauthenticatedRedirect).
const OAuthAuthorizePath = "/oauth/authorize"

// maxAuthorizeReturnLen bounds the authorize URL carried through sign-in. It
// rides in the signed login-state cookie as return_to: that cookie holds about
// 270 bytes of state, nonce, verifier and expiry as JSON, grows by 4/3 under
// base64 and gains a signature, and a browser drops a cookie over 4096 bytes.
// ((270+2048)*4/3)+~100 is about 3.2 KiB, leaving room for the cookie's name and
// attributes. The login redirect also carries it percent-encoded (up to 3x), so
// 2048 keeps that URL under 6.5 KiB, inside the usual 8 KiB request-line limit.
// A longer request is refused with a page rather than lost in a dropped cookie.
const maxAuthorizeReturnLen = 2048

// authorizeTooLongPage is the page for an authorize request too long to carry
// through sign-in. Nobody is signed in yet, so it follows Accept-Language.
func authorizeTooLongPage(r *http.Request) string {
	loc := servertext.FromRequest(r, servertext.DevFlag(r))
	return `<!doctype html><html lang="` + template.HTMLEscapeString(loc.HTMLLang()) + `"><head><meta charset="utf-8"><title>` +
		template.HTMLEscapeString(loc.T("server.page.tooLongTitle")) + `</title></head>` +
		`<body><h1>` + template.HTMLEscapeString(loc.T("server.page.tooLongHeading")) + `</h1><p>` +
		template.HTMLEscapeString(loc.T("server.page.tooLongBody")) + `</p></body></html>`
}

// WithUnauthenticatedRedirect makes Middleware redirect unauthenticated
// requests to loginPath (with a "return_to" query parameter carrying the
// original request path) instead of the default 401 response. Use this for
// browser-facing routes; leave the default (401) for API/JMAP routes, where
// a redirect would be meaningless to a programmatic client and the user id
// must come from a verified token rather than any request-driven flow
// (spec §10).
func WithUnauthenticatedRedirect(loginPath string) MiddlewareOption {
	return func(o *middlewareOptions) {
		o.onUnauthenticated = func(w http.ResponseWriter, r *http.Request) {
			dest := loginPath
			rt := r.URL.RequestURI()
			q := r.URL.Query()
			// The one exception: the OAuth authorization endpoint (ADR-050
			// section 5) is a request, not a response. Its `state` is the
			// client's own opaque value and it carries no code, so the request
			// must come back from sign-in intact; a `code` is still dropped.
			if r.URL.Path == OAuthAuthorizePath {
				if len(rt) > maxAuthorizeReturnLen {
					h := w.Header()
					h.Set("Content-Type", "text/html; charset=utf-8")
					h.Set("Cache-Control", "no-store")
					h.Set("Vary", "Accept-Language")
					h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(authorizeTooLongPage(r)))
					return
				}
				if q.Has("code") {
					rt = r.URL.EscapedPath()
				}
			} else if q.Has("code") || q.Has("state") {
				// An OAuth authorization response (the mail-provider connect
				// callback, #52) reaching a signed-out browser: its code and
				// state must not be carried on into return_to, where they would
				// travel through the sign-in round trip. Keep the path only;
				// the connect is started again after signing in.
				rt = r.URL.EscapedPath()
			}
			if rt != "" && rt != "/" {
				dest += "?return_to=" + url.QueryEscape(rt)
			}
			http.Redirect(w, r, dest, http.StatusFound)
		}
	}
}

// Middleware requires a valid session cookie, injecting the mailroom user
// id (UserIDFromContext) and the session (SessionFromContext) into the request
// context before calling next. A failure to check the session at all (a
// database error) answers 503, not 401. By default, a missing/invalid/expired session results in
// 401 Unauthorized (suited to a JMAP/API mux); pass
// WithUnauthenticatedRedirect to redirect to a login page instead (suited
// to browser-facing routes).
func (a *Authenticator) Middleware(next http.Handler, opts ...MiddlewareOption) http.Handler {
	var o middlewareOptions
	for _, opt := range opts {
		opt(&o)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ref, outcome, reissue := a.session(r)
		if outcome == sessionStoreError {
			// A failure to CHECK the session is not an unauthenticated request:
			// 401 would make the web client read it as "session expired" and
			// bounce every open tab to sign-in. The cookie is left alone.
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return
		}
		if outcome != sessionOK {
			if o.onUnauthenticated != nil {
				o.onUnauthenticated(w, r)
				return
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if reissue != nil {
			// A renewal just confirmed the session: send the cookie again so a
			// closed browser keeps it for another 30 days.
			http.SetCookie(w, reissue)
		}
		ctx := contextWithSession(contextWithUserID(r.Context(), ref.UserID), ref)
		ctx = contextWithPrincipal(ctx, Principal{Kind: PrincipalSession, UserID: ref.UserID, Session: ref})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
