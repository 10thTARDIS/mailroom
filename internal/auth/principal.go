// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"

	"github.com/oklog/ulid/v2"
)

// The typed principal (ADR-061 section 6). Until first-party apps the API's
// authority model was binary: a request either carried an API key's policy or
// was "a session" with a person's whole authority. A device token is a third
// kind, and the default "no key means a session" must not apply to it, so every
// request now carries ONE principal, decided once by whatever authenticated it
// (Middleware, DevAuth, BearerGate), from the database and never from anything
// the client asserts.
//
// PrincipalFromContext cross-checks the principal against the other facts the
// context carries (a key id, a session and its kind). A context whose facts
// disagree has no principal: its kind is PrincipalUnknown, and every consumer
// fails closed on it.

// PrincipalKind is who is calling.
type PrincipalKind uint8

const (
	// PrincipalUnknown is the zero value: no authenticated caller, or facts that
	// contradict each other. Consumers refuse it.
	PrincipalUnknown PrincipalKind = iota
	// PrincipalSession is a browser session (cookie), or dev-auth's operator.
	PrincipalSession
	// PrincipalAPIKey is an API key or an OAuth agent grant (ADR-042, ADR-050).
	PrincipalAPIKey
	// PrincipalAppDevice is a first-party app's device token (ADR-061).
	PrincipalAppDevice
)

func (k PrincipalKind) String() string {
	switch k {
	case PrincipalSession:
		return "session"
	case PrincipalAPIKey:
		return "api_key"
	case PrincipalAppDevice:
		return "app_device"
	}
	return "unknown"
}

// Principal is one request's caller. An AppDevice principal has a Session (Kind
// SessionKindApp) and never a KeyID; an APIKey principal has a KeyID and never a
// Session.
type Principal struct {
	Kind    PrincipalKind
	UserID  ulid.ULID
	KeyID   ulid.ULID
	Session SessionRef
}

type principalContextKey struct{}

func contextWithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, p)
}

// PrincipalFromContext returns the request's principal. It is derived from the
// facts the gate and the middleware put in the context and, when a principal
// was set explicitly, checked against them: PrincipalUnknown means the context
// is inconsistent (both a key id and an app session, a key principal without a
// key id, an app principal without an app session, ...) and must be refused.
// A context with no explicit principal (a test, a handler mounted bare) is a
// session unless it carries a key id or an app session: evidence of an agent or
// a device is never ignored.
func PrincipalFromContext(ctx context.Context) Principal {
	keyID, hasKey := APIKeyIDFromContext(ctx)
	sess, hasSess := SessionFromContext(ctx)
	isApp := hasSess && sess.Kind == SessionKindApp
	var derived PrincipalKind
	switch {
	case hasKey && isApp:
		return Principal{Kind: PrincipalUnknown}
	case hasKey:
		derived = PrincipalAPIKey
	case isApp:
		derived = PrincipalAppDevice
	default:
		derived = PrincipalSession
	}
	user, _ := UserIDFromContext(ctx)
	out := Principal{Kind: derived, UserID: user}
	if hasKey {
		out.KeyID = keyID
	}
	if hasSess {
		out.Session = sess
	}
	if exp, ok := ctx.Value(principalContextKey{}).(Principal); ok && exp.Kind != derived {
		return Principal{Kind: PrincipalUnknown}
	}
	return out
}

// ContextWithDeviceForTest returns ctx as BearerGate would give a request
// authenticated with a device token: the user, the app session and the
// principal. Nothing outside tests calls it.
func ContextWithDeviceForTest(ctx context.Context, ref SessionRef) context.Context {
	ref.Kind = SessionKindApp
	ctx = contextWithSession(contextWithUserID(ctx, ref.UserID), ref)
	return contextWithPrincipal(ctx, Principal{Kind: PrincipalAppDevice, UserID: ref.UserID, Session: ref})
}

// ContextWithPrincipalForTest sets a principal verbatim, so a test can build
// the inconsistent contexts PrincipalFromContext must refuse. Nothing outside
// tests calls it.
func ContextWithPrincipalForTest(ctx context.Context, p Principal) context.Context {
	return contextWithPrincipal(ctx, p)
}

// ContextWithKeyForTest returns ctx as BearerGate would give an API-key request:
// the user, the key id and the principal. Nothing outside tests calls it.
func ContextWithKeyForTest(ctx context.Context, userID, keyID ulid.ULID) context.Context {
	ctx = context.WithValue(contextWithUserID(ctx, userID), apiKeyIDContextKey, keyID)
	return contextWithPrincipal(ctx, Principal{Kind: PrincipalAPIKey, UserID: userID, KeyID: keyID})
}
