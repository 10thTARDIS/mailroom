// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/store"
	"mailroom/internal/webpush"
)

// SignedInDevice/get and /set for the `urn:mailroom:devices` extension (#937,
// ADR-048 section 6). A signed-in device is a server-side browser session; the
// list is what Settings > Security shows, and /set with `destroy` is "sign out
// that device".
//
// Like WebPushSubscription it is OPERATIONAL data read on demand, not a
// JMAP-synced object: it appends no change_log row and there is NO
// SignedInDevice/changes. The state string is a digest of the ids listed, so a
// client that wants to know whether the list moved re-fetches it.
//
// Both methods are session-only (agent_scopes.go): an API key is not a session,
// has its own page, and must never end a person's sessions.
//
// The raw user agent is never returned, only the description describeUserAgent
// derives from it.

// reasonSignedOutElsewhere is the revoked_reason for a device signed out from
// another one.
const reasonSignedOutElsewhere = store.SessionRevokedSignedOutElsewhere

// othersToken is the literal in `destroy` meaning every session but this one.
const othersToken = "*others*"

// SessionRevoker is told, AFTER a device sign-out has committed, which sessions
// it ended and each one's SEALED refresh token, so the provider's grant can be
// revoked too (RFC 7009). Only ciphertext crosses this boundary; the
// implementation (cmd/mailroom) opens it. It must not block the response: the
// installed one detaches. Nil means no provider revocation.
type SessionRevoker func(userID, sessionID ulid.ULID, sealedRefresh []byte)

// WithSessionRevoker installs the provider-revocation hook for device sign-outs.
func WithSessionRevoker(f SessionRevoker) Option { return func(a *API) { a.sessionRevoker = f } }

// SessionLive reports whether a session is still usable, for the EventSource
// re-check. It must stamp nothing and never renew.
type SessionLive func(ctx context.Context, sessionID, userID ulid.ULID) (bool, error)

// WithSessionLive installs the stream re-check. Without it a stream is never
// re-checked (dev-auth, tests).
func WithSessionLive(f SessionLive) Option { return func(a *API) { a.sessionLive = f } }

// devicesState is the get response's state: a digest of the listed ids.
func devicesState(ids []string) string {
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	sum := sha256.Sum256([]byte(strings.Join(sorted, ",")))
	return "d" + hex.EncodeToString(sum[:6])
}

type deviceObject struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	CreatedAt   string `json:"createdAt"`
	LastSeenAt  string `json:"lastSeenAt"`
	LastAddr    string `json:"lastAddr"`
	IsCurrent   bool   `json:"isCurrent"`
	// Additive properties (ADR-061 section 5, ADR-060 section 3.4). Kind is
	// "browser" or "app"; Expired is set for an app whose newest refresh token
	// has expired (it is listed so the user can see it, and refused); the rest
	// are an app's own. ClientName and DeviceName are text the app supplied
	// (cleaned when stored) and are shown as given by the app, never as markup.
	Kind       string `json:"kind"`
	Expired    bool   `json:"expired"`
	ClientName string `json:"clientName,omitempty"`
	ClientHost string `json:"clientHost,omitempty"`
	DeviceName string `json:"deviceName,omitempty"`
	Platform   string `json:"platform,omitempty"`
	// The facts Description is built from, so a client can compose it in the
	// reader's language (revision 2). Browser and System are always present: null
	// for an app and for a user agent that names no known browser. DeviceUnnamed
	// marks an app that gave no device name; DeviceName then holds the English
	// words older clients show.
	Browser       *string `json:"browser"`
	System        *string `json:"system"`
	DeviceUnnamed bool    `json:"deviceUnnamed,omitempty"`
	// Push is what this device registered for notifications, or null (revision 3).
	Push *devicePush `json:"push"`
}

// devicePush is a device's own registration: never the endpoint, never the keys.
// Its id is a WebPushSubscription's, so a browser can change or remove it there.
type devicePush struct {
	ID          string  `json:"id"`
	NotifyMode  string  `json:"notifyMode"`
	ShowMessage bool    `json:"showMessage"`
	Collects    bool    `json:"collects"`
	CreatedAt   string  `json:"createdAt"`
	ExpiredAt   *string `json:"expiredAt"`
}

func devicePushOf(ps *store.PushSubscription) *devicePush {
	if ps == nil {
		return nil
	}
	return &devicePush{ID: ps.ID.String(), NotifyMode: ps.NotifyMode, ShowMessage: ps.ShowMessage,
		Collects: ps.Collects, CreatedAt: jmapDate(ps.CreatedAt), ExpiredAt: jmapDatePtr(ps.ExpiredAt)}
}

// deviceObjectOf renders one live session row.
func deviceObjectOf(r store.SessionRow, current ulid.ULID) deviceObject {
	o := deviceObject{
		ID:         r.ID.String(),
		CreatedAt:  jmapDate(r.CreatedAt),
		LastSeenAt: jmapDate(r.LastSeenAt),
		LastAddr:   r.LastAddr,
		IsCurrent:  r.ID == current,
		Kind:       "browser",
	}
	if r.Kind == store.SessionKindApp {
		o.Kind, o.Expired = "app", r.Expired
		o.DeviceName, o.DeviceUnnamed = r.DeviceName, store.GivenDeviceName(r.DeviceName) == ""
		if o.DeviceUnnamed {
			o.DeviceName = store.LegacyUnnamedDevice
		}
		o.Description = r.ClientName + " on " + o.DeviceName
		o.ClientName, o.ClientHost, o.Platform = r.ClientName, r.ClientHost, r.Platform
		return o
	}
	o.Description = describeUserAgent(r.UserAgent)
	browser, system := browserAndSystem(r.UserAgent)
	o.Browser, o.System = strOrNull(browser), strOrNull(system)
	return o
}

type deviceGetResult struct {
	AccountID string         `json:"accountId"`
	State     string         `json:"state"`
	List      []deviceObject `json:"list"`
	NotFound  []string       `json:"notFound"`
}

func (a *API) signedInDeviceGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string    `json:"accountId"`
		IDs       *[]string `json:"ids"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	res := deviceGetResult{AccountID: userID.String(), List: []deviceObject{}, NotFound: []string{}}

	// Dev-auth has no browser sessions, so its list holds only app devices (ADR-061
	// section 9) and nothing is "current" for its browser.
	cur, hasSession := auth.SessionFromContext(ctx)
	if !hasSession && a.store == nil {
		// No session and no database (a unit test, or a wiring without one): there
		// is nothing to list.
		if args.IDs != nil {
			res.NotFound = append(res.NotFound, *args.IDs...)
		}
		res.State = devicesState(nil)
		return mustMarshal(res), nil
	}
	if args.IDs != nil {
		// ids other than null are not supported: a list is a handful of rows and
		// the client asks for all of it. Say "not found" rather than guess.
		res.NotFound = append(res.NotFound, *args.IDs...)
		res.State = devicesState(nil)
		return mustMarshal(res), nil
	}

	var rows []store.SessionRow
	var push []store.PushSubscription
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var err error
		if rows, err = tx.ListLiveSessions(ctx); err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		if push, err = tx.ListPushSubscriptions(ctx); err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		return nil
	}); mErr != nil {
		return nil, mErr
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID.String())
		o := deviceObjectOf(r, cur.ID)
		o.Push = devicePushOf(store.PushOfSession(push, r.ID))
		res.List = append(res.List, o)
	}
	res.State = devicesState(ids)
	return mustMarshal(res), nil
}

type deviceSetResult struct {
	AccountID    string              `json:"accountId"`
	Created      map[string]any      `json:"created"`
	Updated      map[string]any      `json:"updated"`
	Destroyed    []string            `json:"destroyed"`
	NotCreated   map[string]SetError `json:"notCreated"`
	NotUpdated   map[string]SetError `json:"notUpdated"`
	NotDestroyed map[string]SetError `json:"notDestroyed"`
}

// signedInDeviceSet implements destroy and nothing else.
//
// `destroy` takes session ids, and the literal "*others*" for every session but
// the caller's. For each session it ends: the row is revoked
// (signed_out_elsewhere), the push subscriptions registered from it are deleted
// in the same transaction, and, after commit, its refresh token is revoked at the
// provider in the background (SessionRevoker).
//
// DESTROYING THE CURRENT SESSION by its id is allowed and equals signing out
// here: this request was authenticated before it ran, so it succeeds, and the
// NEXT request is a 401. The client then goes to the sign-in page, the same as
// after any session loss. (It does not clear the browser cookie; the 401 does the
// work.)
//
// An unknown, already-revoked or another user's id is notDestroyed/notFound
// (RLS makes the last indistinguishable from the first). Dev-auth has no
// sessions: every id is notFound and "*others*" does nothing.
func (a *API) signedInDeviceSet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args emailSetArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	res := deviceSetResult{
		AccountID:    userID.String(),
		Created:      map[string]any{},
		Updated:      map[string]any{},
		Destroyed:    []string{},
		NotCreated:   map[string]SetError{},
		NotUpdated:   map[string]SetError{},
		NotDestroyed: map[string]SetError{},
	}
	for cid := range args.Create {
		res.NotCreated[cid] = SetError{Type: setForbidden,
			Description: "devices are created by signing in, not by this method"}
	}
	for id := range args.Update {
		res.NotUpdated[id] = SetError{Type: setForbidden, Description: "a signed-in device cannot be changed"}
	}

	cur, hasSession := auth.SessionFromContext(ctx)
	if !hasSession && a.store == nil {
		for _, id := range args.Destroy {
			if id != othersToken {
				res.NotDestroyed[id] = SetError{Type: setNotFound}
			}
		}
		return mustMarshal(res), nil
	}
	isDevice := auth.PrincipalFromContext(ctx).Kind == auth.PrincipalAppDevice
	if isDevice {
		// An app may sign ITSELF out and no other session (ADR-061 section 6a):
		// destroying another session, or every other one, is refused here, in the
		// handler, whatever invoke decided.
		var own []string
		for _, id := range args.Destroy {
			if id == cur.ID.String() {
				own = append(own, id)
				continue
			}
			res.NotDestroyed[id] = SetError{Type: setForbidden, Description: "a device can only sign itself out"}
		}
		args.Destroy = own
	}

	var (
		others   bool
		valid    []ulid.ULID
		sealed   map[ulid.ULID][]byte
		ended    []ulid.ULID
		notFound []string
	)
	for _, id := range args.Destroy {
		if id == othersToken {
			// Without a session there is no "the others" to keep: dev-auth's
			// browser has none, and "*others*" there does nothing (ADR-048 section 6).
			others = hasSession
			continue
		}
		sid, err := ulid.Parse(id)
		if err != nil {
			res.NotDestroyed[id] = SetError{Type: setNotFound}
			continue
		}
		valid = append(valid, sid)
	}

	if len(valid) > 0 || others {
		err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
			// Reset per attempt: a transaction body must not accumulate state.
			sealed, ended, notFound = map[ulid.ULID][]byte{}, nil, nil
			if len(valid) > 0 {
				r, err := tx.RevokeSessions(ctx, valid, reasonSignedOutElsewhere)
				if err != nil {
					return err
				}
				ended = append(ended, r.IDs...)
				for id, ct := range r.RefreshCT {
					sealed[id] = ct
				}
				got := make(map[ulid.ULID]bool, len(r.IDs))
				for _, id := range r.IDs {
					got[id] = true
				}
				for _, id := range valid {
					if !got[id] {
						notFound = append(notFound, id.String())
					}
				}
			}
			if others {
				r, err := tx.RevokeSessionsExcept(ctx, cur.ID, reasonSignedOutElsewhere)
				if err != nil {
					return err
				}
				ended = append(ended, r.IDs...)
				for id, ct := range r.RefreshCT {
					sealed[id] = ct
				}
			}
			return nil
		})
		if err != nil {
			return nil, &MethodError{Type: errServerFail, Description: err.Error()}
		}
	}
	for _, id := range notFound {
		res.NotDestroyed[id] = SetError{Type: setNotFound}
	}
	seen := map[ulid.ULID]bool{}
	for _, id := range ended {
		if seen[id] {
			continue
		}
		seen[id] = true
		res.Destroyed = append(res.Destroyed, id.String())
		a.limiter.ForgetDevice(userID, id) // a browser's id matches no bucket: harmless
		if ct := sealed[id]; len(ct) > 0 && a.sessionRevoker != nil {
			a.sessionRevoker(userID, id, ct)
		}
	}
	return mustMarshal(res), nil
}

// appDeviceGet is AppDevice/get: the calling app's own device. It is deviceOnly
// (agent_scopes.go): an API key, an OAuth agent token and a browser session are
// all refused before it runs.
func (a *API) appDeviceGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string `json:"accountId"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	pr := auth.PrincipalFromContext(ctx)
	if pr.Kind != auth.PrincipalAppDevice {
		return nil, forbidden("AppDevice/get is available only to the Mailroom app")
	}
	var rows []store.SessionRow
	var push []store.PushSubscription
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var err error
		if rows, err = tx.ListLiveSessions(ctx); err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		if push, err = tx.ListPushSubscriptions(ctx); err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		return nil
	}); mErr != nil {
		return nil, mErr
	}
	for _, r := range rows {
		if r.ID == pr.Session.ID {
			o := deviceObjectOf(r, r.ID)
			o.Push = devicePushOf(store.PushOfSession(push, r.ID))
			return mustMarshal(map[string]any{"accountId": userID.String(), "device": o}), nil
		}
	}
	return nil, forbidden("this device is no longer signed in")
}

// appDeviceSetPush is AppDevice/setPush (#293, ADR-075): the calling app registers the
// phone it runs on, changes what it is told, or stops. It acts on the caller's own device
// and takes no id, so there is no way to name another one. deviceOnly, like AppDevice/get.
//
// The registration is a row of app.push_subscriptions bound to the device's session, so
// signing the device out deletes it in the same transaction (revokeSessionRow).
func (a *API) appDeviceSetPush(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string          `json:"accountId"`
		Push      json.RawMessage `json:"push"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	pr := auth.PrincipalFromContext(ctx)
	if pr.Kind != auth.PrincipalAppDevice {
		return nil, forbidden("AppDevice/setPush is available only to the Mailroom app")
	}
	invalid := func(why string) *MethodError {
		return &MethodError{Type: errInvalidArguments, Description: why}
	}
	if len(args.Push) == 0 {
		return nil, invalid("push is required: an object, or null to stop notifications")
	}
	// Pointers, so that absent is told apart from empty and from false.
	var in *struct {
		Endpoint *string `json:"endpoint"`
		Keys     *struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		NotifyMode  *string `json:"notifyMode"`
		ShowMessage *bool   `json:"showMessage"`
		Collect     *bool   `json:"collect"`
	}
	dec := json.NewDecoder(bytes.NewReader(args.Push))
	dec.DisallowUnknownFields() // a misspelled showMessage must not pass for a saved one
	if err := dec.Decode(&in); err != nil {
		return nil, invalid("push: " + err.Error())
	}
	collects := in != nil && in.Collect != nil
	if in != nil {
		if collects && (!*in.Collect || in.Endpoint != nil || in.Keys != nil) {
			return nil, invalid("push.collect is true or absent, and goes without endpoint and keys")
		}
		if (in.Endpoint == nil) != (in.Keys == nil) {
			return nil, invalid("push.endpoint and push.keys belong together")
		}
		if in.NotifyMode != nil && !store.ValidPushMode(*in.NotifyMode) {
			return nil, invalid(invalidPushMode().Description)
		}
		if in.Endpoint != nil {
			if a.vapidPublicKey == "" {
				return nil, forbidden("notifications are not set up on this server")
			}
			// The server will POST to this address: see createPushSubscription.
			if err := pushEndpointPolicy.CheckURLString(*in.Endpoint); err != nil {
				return nil, invalid("push.endpoint is not a permitted URL: " + err.Error())
			}
			if err := webpush.CheckKeys(in.Keys.P256dh, in.Keys.Auth); err != nil {
				return nil, invalid("push.keys: " + err.Error())
			}
		}
	}

	var out *devicePush
	sid := pr.Session.ID
	mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		fail := func(err error) *MethodError {
			if errors.Is(err, store.ErrSessionEnded) {
				return forbidden("this device is no longer signed in")
			}
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		if in == nil {
			if _, err := tx.ClearDevicePush(ctx, sid); err != nil {
				return fail(err)
			}
			return nil
		}
		reg := store.PushSubscriptionInput{SessionID: &sid, NotifyMode: in.NotifyMode, ShowMessage: in.ShowMessage}
		if in.Endpoint != nil || collects {
			if reg.Collects = collects; !collects {
				reg.Endpoint, reg.KeysP256dh, reg.KeysAuth = *in.Endpoint, in.Keys.P256dh, in.Keys.Auth
			}
			ps, err := tx.SetDevicePush(ctx, reg)
			if err != nil {
				return fail(err)
			}
			out = devicePushOf(&ps)
			return nil
		}
		// Only the choices: the registration itself, and whether it has expired, stay.
		ps, err := tx.DevicePush(ctx, sid)
		if err != nil {
			return fail(err)
		}
		if ps == nil {
			return invalid("this device has no registration to change: send endpoint and keys, or collect")
		}
		if in.NotifyMode != nil {
			if _, err := tx.SetPushSubscriptionMode(ctx, ps.ID, *in.NotifyMode); err != nil {
				return fail(err)
			}
			ps.NotifyMode = *in.NotifyMode
		}
		if in.ShowMessage != nil {
			if _, err := tx.SetPushSubscriptionShowMessage(ctx, ps.ID, *in.ShowMessage); err != nil {
				return fail(err)
			}
			ps.ShowMessage = *in.ShowMessage
		}
		out = devicePushOf(ps)
		return nil
	})
	if mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "push": out}), nil
}

// maxCollectShown bounds what one AppDevice/collect says was shown: more than can wait.
const maxCollectShown = 100

// appDeviceCollect is AppDevice/collect (#308, ADR-075 section 1): a phone that nothing
// can send to fetches its notifications. They were decided and worded when the mail came,
// as for every other device. One stays until the phone says that it was shown, so an
// answer that got lost on the way loses nothing.
func (a *API) appDeviceCollect(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string   `json:"accountId"`
		Shown     []string `json:"shown"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	pr := auth.PrincipalFromContext(ctx)
	if pr.Kind != auth.PrincipalAppDevice {
		return nil, forbidden("AppDevice/collect is available only to the Mailroom app")
	}
	if len(args.Shown) > maxCollectShown {
		return nil, &MethodError{Type: errInvalidArguments, Description: "shown has too many ids"}
	}
	shown := make([]ulid.ULID, 0, len(args.Shown))
	for _, s := range args.Shown {
		id, err := ulid.Parse(s)
		if err != nil {
			return nil, &MethodError{Type: errInvalidArguments, Description: "shown: not an id"}
		}
		shown = append(shown, id)
	}
	var (
		notes []store.PushNote
		push  *store.PushSubscription
	)
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var err error
		if push, err = tx.DevicePush(ctx, pr.Session.ID); err == nil && push != nil {
			notes, err = tx.WaitingPush(ctx, push.ID, shown)
		}
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		return nil
	}); mErr != nil {
		return nil, mErr
	}
	list := make([]map[string]any, 0, len(notes))
	for _, n := range notes {
		list = append(list, map[string]any{"id": n.ID.String(), "notification": n.Payload})
	}
	// push tells the phone when it has been turned off elsewhere.
	return mustMarshal(map[string]any{"accountId": userID.String(), "push": devicePushOf(push), "list": list}), nil
}

// ---- user agent description ------------------------------------------------

// uaRule is one row of a table: the first row whose needle appears in the user
// agent decides. Order is the whole logic, because user agents imitate each
// other (Edge and Opera say Chrome; Chrome says Safari; an iPhone says Mac OS X;
// Android says Linux), so the more specific product is listed first.
type uaRule struct {
	needle string
	name   string
}

var uaBrowsers = []uaRule{
	{"Edg/", "Edge"}, {"EdgA/", "Edge"}, {"EdgiOS/", "Edge"}, {"Edge/", "Edge"},
	{"OPR/", "Opera"}, {"OPiOS/", "Opera"}, {"Opera", "Opera"},
	{"SamsungBrowser/", "Samsung Internet"},
	{"Vivaldi/", "Vivaldi"},
	{"Firefox/", "Firefox"}, {"FxiOS/", "Firefox"},
	{"Chrome/", "Chrome"}, {"CriOS/", "Chrome"},
	{"Safari/", "Safari"},
	// An installed web app on iOS drops the Safari/ token but keeps WebKit.
	{"AppleWebKit/", "Safari"},
}

var uaSystems = []uaRule{
	{"iPhone", "iPhone"},
	{"iPad", "iPad"},
	{"Android", "Android"},
	{"Windows", "Windows"},
	{"CrOS", "ChromeOS"},
	{"Macintosh", "macOS"}, {"Mac OS X", "macOS"},
	{"Linux", "Linux"}, {"X11", "Linux"},
}

// unknownBrowser is what a user agent that names no known browser is called.
const unknownBrowser = "Unknown browser"

// describeUserAgent reduces a User-Agent header to "Browser on System" for the
// devices list: "Firefox on Linux", "Safari on iPhone". It is a convenience for
// recognizing your own devices, not a fingerprint, and it never echoes the raw
// string back (which is attacker-controlled text and can be long).
func describeUserAgent(ua string) string {
	browser, system := browserAndSystem(ua)
	switch {
	case browser == "":
		return unknownBrowser
	case system == "":
		return browser
	}
	return browser + " on " + system
}

// browserAndSystem is describeUserAgent's two facts, each a product name from the
// tables above or "". A system is named only beside a known browser, so the facts
// and the description never disagree.
func browserAndSystem(ua string) (browser, system string) {
	if browser = firstMatch(uaBrowsers, ua); browser != "" {
		system = firstMatch(uaSystems, ua)
	}
	return browser, system
}

func firstMatch(rules []uaRule, s string) string {
	for _, r := range rules {
		if strings.Contains(s, r.needle) {
			return r.name
		}
	}
	return ""
}

// streamRecheckInterval is how often an open EventSource stream re-checks that
// its session is still usable (ADR-048 section 6).
const streamRecheckInterval = 30 * time.Second
