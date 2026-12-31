// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"strings"

	"mailroom/internal/auth"
)

// WHAT A FIRST-PARTY APP DEVICE MAY DO (ADR-061 section 6a).
//
// A device is not a key and not a browser. Until first-party apps the API's
// authority model was binary: a request either carried an API key's policy or
// was "a session" with a person's whole authority, and any new credential that
// set a user id without a key id inherited that whole authority by default. A
// device does not. Every method that ADR-042 keeps from agents (a sessionOnly or
// notForKeys line in agent_scopes.go) carries an explicit DEVICE decision here,
// and a method without one is DENIED, so adding a method costs one more
// decision and forgetting it fails closed (and fails the walking test,
// TestEveryDeviceDecisionIsExplicit).
//
// A method with an ordinary key-reachable line (mail, labels, contacts, search)
// is open to a device: reading and organizing mail is what the app exists to do.
// A denied method answers a typed method error, browserRequired, so the app can
// say "do this in Mailroom in a browser" rather than fail obscurely.
//
// The decision is enforced in invoke (every method call), in sessionOnlyGuard
// and pendingSet and the other handler-level checks that guard session-only
// authority (so a path that reaches a handler without invoke cannot skip it),
// and the MCP bridge refuses a device by name.

// errBrowserRequired is the method error for a call a device may not make: the
// person must do it in Mailroom in a browser.
const errBrowserRequired = "browserRequired"

// browserRequired is the refusal of a denied method.
func browserRequired(method string) *MethodError {
	return &MethodError{Type: errBrowserRequired, Description: "Do this in Mailroom in a browser (" + method + " is not available to an app)"}
}

// deviceDecision is one method's line in the device table.
type deviceDecision struct {
	allow  bool
	reason string
}

// deviceAllow opens a method that is session-only or not for keys to a device,
// with the reason it is safe and wanted.
func deviceAllow(reason string) deviceDecision { return deviceDecision{allow: true, reason: reason} }

// deviceDeny closes one, with the reason.
func deviceDeny(reason string) deviceDecision { return deviceDecision{reason: reason} }

const (
	whyDevRead = "a read the app needs to show the user's own mail and settings"
	whyDevOrg  = "organising and replying to mail, which the app exists to do"
	// v1.108's account upkeep, allowed by the operator (Q122, ADR-061 §6a): it
	// acts only on the user's own accounts, mints nothing and outlives nothing;
	// Dismiss never deletes mail.
	whyDevCheck   = "checking the user's own accounts for new mail, which the app's refresh does"
	whyDevResolve = "retrying or dismissing the user's own stuck changes and messages not imported, as the health panel does"
	// Denials: so a stolen phone cannot persist, exfiltrate or lock the owner out.
	whyDevUnsub    = "a one-click unsubscribe, sent only when a person confirms it"
	whyDevAIOff    = "turning AI help off only takes a permission away"
	whyDevAIAsk    = "asking a language model the person agreed to in a browser, within their daily limit; it changes nothing"
	whyDevAIOn     = "agreeing to send mail to a language model outlives the device and is decided in a browser"
	whyDevKeys     = "key and grant management is for a person in a browser: a device must never mint, widen or approve another credential"
	whyDevPrivate  = "operations with your private keys are for a person in a browser"
	whyDevCreds    = "accounts, identities and their credentials are for a person in a browser"
	whyDevOutlive  = "it would outlive the device: a forward, an auto-reply or a standing filter is decided in a browser"
	whyDevBypass   = "it bypasses a safeguard (quarantine) and is a person's decision in a browser"
	whyDevPush     = "browser push registration; an app registers for notifications with AppDevice/setPush"
	whyDevSetup    = "day-one setup reorganises the whole mailbox"
	whyDevSelf     = "an app may sign ITSELF out, and no other session"
	whyDevHold     = "approving an agent's held send or delete is for a person in a browser: a thief could release it"
	whyDevTrust    = "trusting or refusing a correspondent's key is a person's decision in a browser"
	whyDevPrivacy  = "loosening remote-content protection outlives the device"
	whyDevCalendar = "the app has no calendar in this release"
	whyDevMarkers  = "merging or separating contacts can carry a block or VIP marker to another address, which a device may not set directly"
)

// devicePolicies is the device table: one line for EVERY method whose key line
// is sessionOnly or notForKeys. Keep it sorted by object, then method. A method
// that is deviceOnly (a keyPolicy flag) needs no line: only devices reach it.
var devicePolicies = map[string]deviceDecision{
	// --- Increment-1 allow list: reads the app needs (ADR-061 section 6a) ----
	"Account/get":         deviceAllow(whyDevRead),
	"Account/query":       deviceAllow(whyDevRead),
	"Account/changes":     deviceAllow(whyDevRead),
	"Account/getHealth":   deviceAllow(whyDevRead),
	"Activity/list":       deviceAllow(whyDevRead),
	"UserKey/get":         deviceAllow(whyDevRead),
	"Unsubscribe/check":   deviceAllow(whyDevRead),
	"Unsubscribe/send":    deviceAllow(whyDevUnsub),
	"Assist/get":          deviceAllow(whyDevRead),
	"Assist/turnOff":      deviceAllow(whyDevAIOff),
	"Assist/summarize":    deviceAllow(whyDevAIAsk),
	"Assist/findDates":    deviceAllow(whyDevAIAsk),
	"Assist/translate":    deviceAllow(whyDevAIAsk),
	"Assist/draftReplies": deviceAllow(whyDevAIAsk),
	"Assist/improve":      deviceAllow(whyDevAIAsk),
	"Assist/search":       deviceAllow(whyDevAIAsk),
	"ContactKey/get":      deviceAllow(whyDevRead),
	"ContactKey/history":  deviceAllow(whyDevRead),
	"RecipientKey/lookup": deviceAllow(whyDevRead),
	"OutOfOffice/get":     deviceAllow(whyDevRead),
	"ServerFilters/get":   deviceAllow(whyDevRead),
	"Blob/previewText":    deviceAllow(whyDevRead),

	// The signed-in devices list, and an app signing itself out (the handler
	// refuses any other session and "*others*").
	"SignedInDevice/get": deviceAllow(whyDevRead),
	"SignedInDevice/set": deviceAllow(whyDevSelf),

	// Organizing and replying to mail.
	"Mailbox/set":         deviceAllow(whyDevOrg),
	"Rule/set":            deviceAllow(whyDevOrg),
	"Rule/apply":          deviceAllow(whyDevOrg),
	"Triage/set":          deviceAllow(whyDevOrg),
	"Triage/open":         deviceAllow(whyDevOrg),
	"Email/replyToInvite": deviceAllow(whyDevOrg),
	"MDN/send":            deviceAllow(whyDevOrg),
	"MDN/parse":           deviceAllow(whyDevRead),

	// Account upkeep from v1.108 (operator decision, Q122).
	"Account/syncNow":               deviceAllow(whyDevCheck),
	"Account/retryStuckChanges":     deviceAllow(whyDevResolve),
	"Account/dismissStuckChanges":   deviceAllow(whyDevResolve),
	"Account/retryImportFailures":   deviceAllow(whyDevResolve),
	"Account/dismissImportFailures": deviceAllow(whyDevResolve),

	// Address book servers (#339): no app connects to one yet.
	"AddressBook/get":              deviceDeny(whyDevCreds),
	"AddressBook/changes":          deviceDeny(whyDevCreds),
	"AddressBook/set":              deviceDeny(whyDevCreds),
	"AddressBook/preview":          deviceDeny(whyDevCreds),
	"AddressBook/questions":        deviceDeny(whyDevCreds),
	"AddressBook/answer":           deviceDeny(whyDevCreds),
	"AddressBook/addContact":       deviceDeny(whyDevCreds),
	"AddressBook/addGroup":         deviceDeny(whyDevCreds),
	"AddressBook/deleteCard":       deviceDeny(whyDevCreds),
	"AddressBook/detachCard":       deviceDeny(whyDevCreds),
	"AddressBook/missingAddresses": deviceDeny(whyDevCreds),
	"AddressBook/addAddresses":     deviceDeny(whyDevCreds),
	"AddressBook/deletedCards":     deviceDeny(whyDevCreds),
	"AddressBook/putBackCard":      deviceDeny(whyDevCreds),
	"AddressBook/lostEdits":        deviceDeny(whyDevCreds),
	"AddressBook/applyLostEdit":    deviceDeny(whyDevCreds),
	"AddressBook/dismissLostEdit":  deviceDeny(whyDevCreds),
	"AddressBookAccount/get":       deviceDeny(whyDevCreds),
	"AddressBookAccount/changes":   deviceDeny(whyDevCreds),
	"AddressBookAccount/set":       deviceDeny(whyDevCreds),
	"CalendarAccount/get":          deviceDeny(whyDevCreds),
	"CalendarAccount/changes":      deviceDeny(whyDevCreds),
	"CalendarAccount/set":          deviceDeny(whyDevCreds),
	"Calendar/get":                 deviceDeny(whyDevCalendar),
	"Calendar/changes":             deviceDeny(whyDevCalendar),
	"Calendar/set":                 deviceDeny(whyDevCalendar),
	"CalendarEvent/between":        deviceDeny(whyDevCalendar),
	"CalendarEvent/get":            deviceDeny(whyDevCalendar),
	"CalendarEvent/set":            deviceDeny(whyDevCalendar),
	"CalendarEvent/addInvite":      deviceDeny(whyDevCalendar),

	// --- Denied in increment 1 ------------------------------------------------
	"ApiKey/get":              deviceDeny(whyDevKeys),
	"Webhook/get":             deviceDeny(whyDevKeys),
	"Webhook/set":             deviceDeny(whyDevKeys),
	"Webhook/test":            deviceDeny(whyDevKeys),
	"Webhook/getAttempts":     deviceDeny(whyDevKeys),
	"DisposableService/get":   deviceDeny(whyDevCreds),
	"DisposableService/set":   deviceDeny(whyDevCreds),
	"DisposableAddress/get":   deviceDeny(whyDevCreds),
	"DisposableAddress/set":   deviceDeny(whyDevCreds),
	"DisposableAddress/relay": deviceDeny(whyDevCreds),
	"ApiKey/set":              deviceDeny(whyDevKeys),
	"ApiKey/getEvents":        deviceDeny(whyDevKeys),
	"OAuthClient/get":         deviceDeny(whyDevKeys),
	"OAuthClient/set":         deviceDeny(whyDevKeys),
	"OAuthFamily/set":         deviceDeny(whyDevKeys),
	"PendingAction/set":       deviceDeny(whyDevHold),
	"UserKey/generate":        deviceDeny(whyDevPrivate),
	"UserKey/import":          deviceDeny(whyDevPrivate),
	"UserKey/set":             deviceDeny(whyDevPrivate),
	"UserKey/extend":          deviceDeny(whyDevPrivate),
	"UserKey/revoke":          deviceDeny(whyDevPrivate),
	"UserKey/export":          deviceDeny(whyDevPrivate),
	"UserKey/replace":         deviceDeny(whyDevPrivate),
	"ContactKey/decide":       deviceDeny(whyDevTrust),
	"ContactKey/import":       deviceDeny(whyDevTrust),
	"ContactKey/set":          deviceDeny(whyDevTrust),
	"ContactKey/refresh":      deviceDeny(whyDevTrust),
	"Identity/set":            deviceDeny(whyDevCreds),
	"Account/set":             deviceDeny(whyDevCreds),
	"Account/oauthStart":      deviceDeny(whyDevCreds),
	"Account/oauthDisconnect": deviceDeny(whyDevCreds),
	"OutOfOffice/set":         deviceDeny(whyDevOutlive),
	"Assist/turnOn":           deviceDeny(whyDevAIOn),
	"ServerFilters/set":       deviceDeny(whyDevOutlive),
	"Email/releaseAttachment": deviceDeny(whyDevBypass),
	"WebPushSubscription/get": deviceDeny(whyDevPush),
	"WebPushSubscription/set": deviceDeny(whyDevPush),
	"Setup/apply":             deviceDeny(whyDevSetup),
	"Setup/undo":              deviceDeny(whyDevSetup),
	"RemoteAllow/set":         deviceDeny(whyDevPrivacy),

	// --- notForKeys lines the ADR's allow list does not name -------------------
	// ADR-061 section 6a says each needs an explicit decision. These are reads
	// and the app's own organization and preferences (no credential, no forward,
	// no send path, nothing that outlives the device in a way that reaches the
	// outside); each is a one-line change to deny. RemoteAllow/set and
	// ContactKey/refresh above are denied for the reasons given there.
	"Email/queryChanges":         deviceAllow(whyDevRead),
	"OutOfOffice/check":          deviceAllow(whyDevRead),
	"ServerFilters/check":        deviceAllow(whyDevRead),
	"Email/dismissCategory":      deviceAllow(whyDevOrg),
	"Thread/set":                 deviceAllow(whyDevOrg),
	"Contact/merge":              deviceDeny(whyDevMarkers),
	"ContactFile/preview":        deviceDeny(whyDevMarkers),
	"ContactFile/import":         deviceDeny(whyDevMarkers),
	"RuleFile/preview":           deviceDeny(whyDevSetup),
	"RuleFile/import":            deviceDeny(whyDevSetup),
	"Contact/separate":           deviceDeny(whyDevMarkers),
	"ContactGroup/set":           deviceDeny(whyDevMarkers),
	"ContactGroup/get":           deviceAllow(whyDevRead),
	"ContactGroup/query":         deviceAllow(whyDevRead),
	"ContactGroup/changes":       deviceAllow(whyDevRead),
	"SenderStats/get":            deviceAllow(whyDevRead),
	"SenderStats/emailIds":       deviceAllow(whyDevRead),
	"FollowUp/get":               deviceAllow(whyDevRead),
	"FollowUp/set":               deviceAllow(whyDevOrg),
	"ComposeSnippet/get":         deviceAllow(whyDevRead),
	"ComposeSnippet/changes":     deviceAllow(whyDevRead),
	"ComposeSnippet/set":         deviceAllow(whyDevOrg),
	"SavedSearch/get":            deviceAllow(whyDevRead),
	"SavedSearch/changes":        deviceAllow(whyDevRead),
	"SavedSearch/set":            deviceAllow(whyDevOrg),
	"CategoryTab/get":            deviceAllow(whyDevRead),
	"CategoryTab/changes":        deviceAllow(whyDevRead),
	"CategoryTab/set":            deviceAllow(whyDevOrg),
	"RemoteAllow/get":            deviceAllow(whyDevRead),
	"RemoteAllow/changes":        deviceAllow(whyDevRead),
	"RemoteContent/request":      deviceAllow(whyDevRead),
	"Rule/get":                   deviceAllow(whyDevRead),
	"Rule/query":                 deviceAllow(whyDevRead),
	"Rule/changes":               deviceAllow(whyDevRead),
	"Rule/preview":               deviceAllow(whyDevRead),
	"Rule/induce":                deviceAllow(whyDevRead),
	"Rule/tighten":               deviceAllow(whyDevRead),
	"Triage/get":                 deviceAllow(whyDevRead),
	"Triage/correct":             deviceAllow(whyDevOrg),
	"Area/changes":               deviceAllow(whyDevRead),
	"Area/set":                   deviceAllow(whyDevOrg),
	"Area/getSummary":            deviceAllow(whyDevRead),
	"Area/getDesk":               deviceAllow(whyDevRead),
	"Area/ruleSuggestion":        deviceAllow(whyDevRead),
	"Area/dismissRuleSuggestion": deviceAllow(whyDevOrg),
	"Area/previewMemberMove":     deviceAllow(whyDevRead),
	"Area/moveMemberMail":        deviceAllow(whyDevOrg),
	"Area/deliverNow":            deviceAllow(whyDevOrg),
	"LearnedPlacement/getStatus": deviceAllow(whyDevRead),
	"AttachmentSearch/getStatus": deviceAllow(whyDevRead),
	"LearnedSender/get":          deviceAllow(whyDevRead),
	"LearnedSender/forget":       deviceAllow(whyDevOrg),
	"LearnedSender/trust":        deviceAllow(whyDevOrg),
	"LearnedSorting/status":      deviceAllow(whyDevRead),
	"DeskPreferences/get":        deviceAllow(whyDevRead),
	"DeskPreferences/changes":    deviceAllow(whyDevRead),
	"DeskPreferences/set":        deviceAllow(whyDevOrg),
	"ClientPreferences/get":      deviceAllow(whyDevRead),
	"ClientPreferences/changes":  deviceAllow(whyDevRead),
	"ClientPreferences/set":      deviceAllow(whyDevOrg),
	"Setup/census":               deviceAllow(whyDevRead),
	"Setup/preview":              deviceAllow(whyDevRead),
	"Setup/get":                  deviceAllow(whyDevRead),
	"Setup/changes":              deviceAllow(whyDevRead),
}

// deviceMayCall is the device decision for one method: allowed, or why not. It
// FAILS CLOSED: an unknown method, and a session-only or not-for-keys method
// with no line in devicePolicies, are denied.
func deviceMayCall(method string) (allowed bool, reason string) {
	pol, known := keyPolicies[method]
	if !known {
		return false, "no policy line"
	}
	if pol.deviceOnly {
		return true, "only an app reaches it"
	}
	if pol.keyReachable() {
		return true, "an ordinary mail method"
	}
	d, ok := devicePolicies[method]
	if !ok {
		return false, "no device decision (deny by default)"
	}
	return d.allow, d.reason
}

// deviceGuard is the method-level check every guard of session-only authority
// calls, so a path that reaches a handler without invoke cannot skip the device
// decision (ADR-061 section 6, "method-level guards"). For a device it returns
// browserRequired for a denied method; for a request whose principal is
// inconsistent it refuses; for a browser session or a key it returns nil (a
// key's own checks are separate).
func deviceGuard(ctx context.Context, method string) *MethodError {
	switch auth.PrincipalFromContext(ctx).Kind {
	case auth.PrincipalAppDevice:
		if ok, _ := deviceMayCall(method); !ok {
			return browserRequired(method)
		}
	case auth.PrincipalUnknown:
		return forbidden("this request has no valid principal")
	}
	return nil
}

// DevicePathAllowed is the route predicate of a device token (ADR-061 section 6):
// the routes an app needs. It does NOT contain /mcp, and nothing is added to it
// except on purpose. The bearer gate applies it, and the principal gate applies
// it again.
func DevicePathAllowed(r *http.Request) bool {
	p := r.URL.Path
	switch r.Method {
	case http.MethodPost:
		return p == "/jmap" || strings.HasPrefix(p, "/jmap/upload/")
	case http.MethodGet:
		return p == "/jmap/session" || p == "/.well-known/jmap" ||
			strings.HasPrefix(p, "/jmap/download/") || strings.HasPrefix(p, "/jmap/preview/") ||
			strings.HasPrefix(p, "/jmap/proxy/") || strings.HasPrefix(p, "/jmap/eventsource/")
	}
	return false
}

// principalGate is the second layer in front of the API (ADR-061 section 6): it
// sits outermost in Handler, decides nothing about authority, and refuses a
// request whose principal contradicts itself or a device on a route outside its
// list, with the gate's uniform 401. It FAILS CLOSED on an unknown kind. A
// request with no user at all is passed on: the handlers refuse it themselves.
func (a *API) principalGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.UserIDFromContext(r.Context()); !ok {
			next.ServeHTTP(w, r)
			return
		}
		switch auth.PrincipalFromContext(r.Context()).Kind {
		case auth.PrincipalSession, auth.PrincipalAPIKey:
			next.ServeHTTP(w, r)
		case auth.PrincipalAppDevice:
			if r.URL.Path == MCPPath || !DevicePathAllowed(r) {
				refuseKey(w)
				return
			}
			next.ServeHTTP(w, r)
		default:
			refuseKey(w)
		}
	})
}
