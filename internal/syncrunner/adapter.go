// SPDX-License-Identifier: AGPL-3.0-only

package syncrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/notify"
	"mailroom/internal/servertext"
	"mailroom/internal/store"
	"mailroom/internal/webpush"
)

// StoreLister satisfies AccountLister over a *store.Store, running the list
// inside a Store.UserTx so RLS scopes it to the owning user (CLAUDE.md).
type StoreLister struct {
	store *store.Store
}

// NewStoreLister wraps a *store.Store as an AccountLister.
func NewStoreLister(s *store.Store) *StoreLister { return &StoreLister{store: s} }

var _ AccountLister = (*StoreLister)(nil)

var _ ReconnectLister = (*StoreLister)(nil)
var _ AccountReader = (*StoreLister)(nil)

// GetAccount runs UserTx.GetAccount.
func (l *StoreLister) GetAccount(ctx context.Context, userID, accountID ulid.ULID) (store.Account, error) {
	var out store.Account
	err := l.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		out, e = tx.GetAccount(ctx, accountID)
		return e
	})
	return out, err
}

// ListAwaitingReconnect runs UserTx.ListAwaitingReconnect.
func (l *StoreLister) ListAwaitingReconnect(ctx context.Context, userID ulid.ULID) ([]store.Account, error) {
	var out []store.Account
	err := l.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		out, e = tx.ListAwaitingReconnect(ctx)
		return e
	})
	return out, err
}

// ListSyncableAccounts runs UserTx.ListSyncableAccounts.
func (l *StoreLister) ListSyncableAccounts(ctx context.Context, userID ulid.ULID) ([]store.Account, error) {
	var out []store.Account
	err := l.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		out, e = tx.ListSyncableAccounts(ctx)
		return e
	})
	return out, err
}

// ListDisabledAccounts runs UserTx.ListDisabledAccounts.
func (l *StoreLister) ListDisabledAccounts(ctx context.Context, userID ulid.ULID) ([]store.Account, error) {
	var out []store.Account
	err := l.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		out, e = tx.ListDisabledAccounts(ctx)
		return e
	})
	return out, err
}

// StoreUserLister satisfies UserLister over a *store.Store, listing every
// provisioned, enabled user through store.ListActiveUserIDs (the narrow SECURITY
// DEFINER app.active_user_ids — the only way to enumerate users under RLS).
type StoreUserLister struct {
	store *store.Store
}

// NewStoreUserLister wraps a *store.Store as a UserLister.
func NewStoreUserLister(s *store.Store) *StoreUserLister { return &StoreUserLister{store: s} }

var _ UserLister = (*StoreUserLister)(nil)

// ListActiveUserIDs runs Store.ListActiveUserIDs.
func (l *StoreUserLister) ListActiveUserIDs(ctx context.Context) ([]ulid.ULID, error) {
	return l.store.ListActiveUserIDs(ctx)
}

// StoreHealthRecorder satisfies HealthRecorder over a *store.Store, writing each
// account's sync-health telemetry inside a Store.UserTx so RLS scopes the upsert
// to the owning user (CLAUDE.md, spec §12 / mailroom#43).
type StoreHealthRecorder struct {
	store *store.Store
}

// NewStoreHealthRecorder wraps a *store.Store as a HealthRecorder.
func NewStoreHealthRecorder(s *store.Store) *StoreHealthRecorder {
	return &StoreHealthRecorder{store: s}
}

var (
	_ HealthRecorder = (*StoreHealthRecorder)(nil)
	_ PauseRecorder  = (*StoreHealthRecorder)(nil)
)

// RecordSyncSuccess runs UserTx.RecordSyncSuccess under userID's RLS scope.
func (h *StoreHealthRecorder) RecordSyncSuccess(ctx context.Context, userID, accountID ulid.ULID, at time.Time) error {
	return h.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		return tx.RecordSyncSuccess(ctx, accountID, at)
	})
}

// RecordSyncFailure runs UserTx.RecordSyncFailure under userID's RLS scope.
func (h *StoreHealthRecorder) RecordSyncFailure(ctx context.Context, userID, accountID ulid.ULID, errMsg string, at time.Time) error {
	return h.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		return tx.RecordSyncFailure(ctx, accountID, errMsg, at)
	})
}

// RecordSyncPaused runs UserTx.RecordSyncPaused under userID's RLS scope.
func (h *StoreHealthRecorder) RecordSyncPaused(ctx context.Context, userID, accountID ulid.ULID, reason string, at time.Time) error {
	return h.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		return tx.RecordSyncPaused(ctx, accountID, reason, at)
	})
}

// PushSender is the seam StorePushNotifier uses to deliver one encrypted push.
// *webpush.Sender satisfies it. It is an interface so the notifier unit-tests
// with a fake and net/http never enters this package.
type PushSender interface {
	Send(ctx context.Context, sub webpush.Subscription, payload []byte) (webpush.Result, error)
}

// StorePushNotifier satisfies PushNotifier over a *store.Store and a PushSender.
// It opens a Store.UserTx for the user whose sync pass fired it — so RLS scopes
// the push_subscriptions read to exactly that user (no bypass, ADR-016) — lists
// the active subscriptions, sends each an encrypted "new mail" push, and retires
// any endpoint the push service reports GONE (404/410) in the SAME transaction.
//
// TRIAGE-AWARE (#59). Each device has a mode (every message, above the line,
// VIPs only, either), the user may have quiet hours, and an account may have
// push switched off; internal/notify decides what each device is told and
// store.PushCounts measures the batch. A device whose count comes out zero is
// sent nothing.
type StorePushNotifier struct {
	store  *store.Store
	sender PushSender
	log    *slog.Logger
	// now is the clock quiet hours are judged by — time.Now in production, a
	// fixed instant in tests.
	now func() time.Time
}

// NewStorePushNotifier wraps a store + sender as a PushNotifier.
func NewStorePushNotifier(s *store.Store, sender PushSender, log *slog.Logger) *StorePushNotifier {
	if log == nil {
		log = slog.Default()
	}
	return &StorePushNotifier{store: s, sender: sender, log: log, now: time.Now}
}

// WithClock replaces the notifier's clock (tests: quiet hours on a fake clock).
func (p *StorePushNotifier) WithClock(now func() time.Time) *StorePushNotifier {
	p.now = now
	return p
}

var _ PushNotifier = (*StorePushNotifier)(nil)

// NotifyNewMail delivers the new-mail push to userID's registered devices. A send
// failure to one device is logged and skipped (the subscription is kept for a
// later retry); a GONE result retires that subscription. The only errors it
// returns are store-level failures (listing/marking) — the runner treats even
// those as fail-soft telemetry (notifyPush).
//
// newMessages is the plain count (every-message mode sends exactly what it
// always did); ids are the same messages, counted by category only when some
// device's mode or quiet hours need it (notify.NeedsBreakdown).
func (p *StorePushNotifier) NotifyNewMail(ctx context.Context, userID ulid.ULID, acct store.Account, newMessages int, ids []ulid.ULID) error {
	// Push switched off for this account (#59): nothing to any device. The
	// account is the one the runner loaded for this pass.
	if !acct.NotifyPush {
		return nil
	}
	return p.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		subs, err := tx.ListActivePushSubscriptions(ctx)
		if err != nil {
			return err
		}
		if len(subs) == 0 {
			return nil
		}
		prefs, err := tx.GetDeskPreferences(ctx)
		if err != nil {
			return err
		}
		quiet := quietHoursOf(prefs.QuietHours)
		quietNow := quiet.Active(p.now())
		modes := make([]notify.Mode, len(subs))
		for i, s := range subs {
			modes[i] = notify.Mode(s.NotifyMode)
		}
		counts := notify.Counts{All: newMessages}
		if notify.NeedsBreakdown(modes, quietNow) {
			pc, err := tx.PushCounts(ctx, ids, prefs.LineThreshold)
			if err != nil {
				return err
			}
			counts.AboveLine, counts.VIP, counts.AboveLineOrVIP = pc.AboveLine, pc.VIP, pc.AboveLineOrVIP
		}
		lang := servertext.EnglishLocale
		if prefs.Language != nil {
			lang = servertext.Negotiate(*prefs.Language, "")
		}
		topic, name, about := "account-"+acct.ID.String(), acct.Name, []any{"account_id", acct.ID.String()}
		return p.tellAbout(ctx, tx, subs, modes, counts, ids, prefs, quietNow, lang, topic, name, false, about)
	})
}

// NotifyBundle tells the user's devices about the mail of a scheduled bundle that just came
// in (ADR-083): one notification with the count and the bundle's name, whatever the device
// shows for a single message. Each device's own choice and quiet hours hold, as for new
// mail. ids are messages whose account notifies.
func (p *StorePushNotifier) NotifyBundle(ctx context.Context, userID, areaID ulid.ULID, name string, ids []ulid.ULID) error {
	if len(ids) == 0 {
		return nil
	}
	return p.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		subs, err := tx.ListActivePushSubscriptions(ctx)
		if err != nil || len(subs) == 0 {
			return err
		}
		prefs, err := tx.GetDeskPreferences(ctx)
		if err != nil {
			return err
		}
		pc, err := tx.PushCounts(ctx, ids, prefs.LineThreshold)
		if err != nil {
			return err
		}
		modes := make([]notify.Mode, len(subs))
		for i, s := range subs {
			modes[i] = notify.Mode(s.NotifyMode)
		}
		counts := notify.Counts{All: pc.Found, AboveLine: pc.AboveLine, VIP: pc.VIP, AboveLineOrVIP: pc.AboveLineOrVIP}
		return p.tellAbout(ctx, tx, subs, modes, counts, ids, prefs, quietHoursOf(prefs.QuietHours).Active(p.now()),
			servertext.EnglishLocale, "bundle-"+areaID.String(), name, true, []any{"area_id", areaID.String()})
	})
}

// tellAbout tells each device about one batch of new mail, by its mode and quiet hours.
// together says it is one notification however few messages there are.
func (p *StorePushNotifier) tellAbout(ctx context.Context, tx *store.UserTx, subs []store.PushSubscription, modes []notify.Mode,
	counts notify.Counts, ids []ulid.ULID, prefs store.DeskPreferences, quietNow bool, lang servertext.Locale,
	topic, name string, together bool, about []any) error {
	quiet := quietHoursOf(prefs.QuietHours)
	summaries := map[int][]byte{}
	each := map[notify.Category][]note{}
	for i, sub := range subs {
		category := notify.Choose(modes[i], quietNow, quiet.AllowVIP)
		n := counts.Of(category)
		if n == 0 {
			continue
		}
		var notes []note
		if !together && sub.ShowMessage && n <= maxMessagesNamed {
			list, ok := each[category]
			if !ok {
				var err error
				if list, err = messagePayloads(ctx, tx, lang, ids, prefs.LineThreshold, category, n); err != nil {
					return err
				}
				each[category] = list
			}
			notes = list
		}
		if notes == nil && sub.Collects {
			// It has not been told about the last ones yet: one count for all of them.
			waiting, err := tx.PushWaitingCount(ctx, sub.ID, topic)
			if err != nil {
				return err
			}
			payload, err := newMailPayload(name, n+waiting)
			if err != nil {
				return err
			}
			notes = []note{{payload: payload, topic: topic, class: store.PushClassMail, messages: n + waiting}}
		}
		if notes == nil {
			summary, ok := summaries[n]
			if !ok {
				var err error
				if summary, err = newMailPayload(name, n); err != nil {
					return err
				}
				summaries[n] = summary
			}
			notes = []note{{payload: summary, topic: topic, class: store.PushClassMail}}
		}
		for _, one := range notes {
			sent, err := p.deliver(ctx, tx, sub, one, about...)
			if err != nil {
				return err
			}
			if !sent {
				break // the same endpoint would fail for the others too
			}
		}
	}
	return nil
}

// note is one notification, and what a device that fetches needs to know about it
// (store.PushNote).
type note struct {
	payload  []byte
	topic    string
	class    string
	message  *ulid.ULID
	messages int
}

// deliver sends one payload to one device: the only place that does, whatever the
// channel. For a phone that nothing can send to, it is kept until the phone asks. sent is false when it did not arrive. An endpoint that is gone is retired; any
// other failure keeps the registration for a later try. The error is the store's alone.
func (p *StorePushNotifier) deliver(ctx context.Context, tx *store.UserTx, sub store.PushSubscription, n note, about ...any) (sent bool, err error) {
	if sub.Collects {
		return true, tx.KeepPush(ctx, sub.ID, store.PushNote{
			Topic: n.topic, Class: n.class, MessageID: n.message, Messages: n.messages, Payload: n.payload})
	}
	res, serr := p.sender.Send(ctx, webpush.Subscription{
		Endpoint: sub.Endpoint, P256dh: sub.KeysP256dh, Auth: sub.KeysAuth}, n.payload)
	if serr != nil {
		p.log.Warn("push send failed; keeping subscription for retry", append(about, "err", serr)...)
		return false, nil
	}
	if res == webpush.Gone {
		return false, tx.MarkPushSubscriptionExpired(ctx, sub.ID)
	}
	return true, nil
}

// pushEvent sends one notification that is not about new mail to every active device of
// the user, if notify.Interrupts lets it. held reports that quiet hours kept it back.
func (p *StorePushNotifier) pushEvent(ctx context.Context, userID ulid.ULID, event notify.Event, payload []byte, about ...any) (held bool, err error) {
	about = append(about, "event", string(event))
	err = p.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		subs, err := tx.ListActivePushSubscriptions(ctx)
		if err != nil || len(subs) == 0 {
			return err
		}
		// The settings are read only when they can matter: a security alert must not fail
		// because they could not be read.
		if !notify.Interrupts(event, true) {
			prefs, err := tx.GetDeskPreferences(ctx)
			if err != nil {
				return err
			}
			if !notify.Interrupts(event, quietHoursOf(prefs.QuietHours).Active(p.now())) {
				held = true
				return nil
			}
		}
		one := note{payload: payload, topic: string(event) + "-" + ulid.Make().String(), class: store.PushClassNotice}
		if event == notify.SecurityAlert {
			one.class = store.PushClassAlert
		}
		for _, sub := range subs {
			if _, err := p.deliver(ctx, tx, sub, one, about...); err != nil {
				return err
			}
		}
		return nil
	})
	return held, err
}

// maxMessagesNamed is how many messages of one pass a device is told about one by one
// (ADR-073 section 2). More become one notification with the count: a phone that has
// been off should not buzz forty times.
const maxMessagesNamed = 3

// messagePayloads is one payload for each message of the category, oldest first, so the
// newest ends up on top. It returns nil when the messages found do not account for the n
// that were counted (one was removed in between): the caller then says the count, which
// is never a claim about a particular message.
func messagePayloads(ctx context.Context, tx *store.UserTx, lang servertext.Locale, ids []ulid.ULID, threshold float32, category notify.Category, n int) ([]note, error) {
	important := category == notify.AboveLine || category == notify.AboveLineOrVIP
	vip := category == notify.VIP || category == notify.AboveLineOrVIP
	msgs, err := tx.PushMessages(ctx, ids, threshold, important, vip, maxMessagesNamed+1)
	if err != nil {
		return nil, err
	}
	if len(msgs) != n {
		return nil, nil
	}
	out := make([]note, 0, len(msgs))
	for _, m := range msgs {
		b, err := messagePayload(lang, m)
		if err != nil {
			return nil, err
		}
		out = append(out, note{payload: b, topic: "message-" + m.ID.String(), class: store.PushClassMail, message: &m.ID})
	}
	return out, nil
}

// messagePayload is the notification for one message (ADR-073): who wrote it, the
// subject, the message's id for the buttons, and the words the service worker needs. The
// worker has no catalog of its own, so its words travel with the notification, in the
// language the user reads.
func messagePayload(lang servertext.Locale, m store.PushMessage) ([]byte, error) {
	title := notify.SenderLine(m.FromName, m.FromAddress)
	if title == "" {
		title = lang.T("server.push.noSender")
	}
	subject := notify.SubjectLine(m.Subject)
	if subject == "" {
		subject = lang.T("server.push.noSubject")
	}
	id := m.ID.String()
	b, err := json.Marshal(pushPayload{
		Title: title,
		Body:  subject,
		URL:   "/#/inbox?m=" + id,
		Tag:   "message-" + id,
		Ref:   id,
		Actions: []pushAction{
			{Action: "archive", Title: lang.T("server.push.archive")},
			{Action: "reply", Title: lang.T("server.push.reply")},
		},
		Said: map[string]string{
			"handled": lang.T("server.push.handled"),
			"failed":  lang.T("server.push.failed"),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("syncrunner: marshal message push payload: %w", err)
	}
	return b, nil
}

// quietHoursOf converts the stored setting into internal/notify's terms.
func quietHoursOf(q store.QuietHours) notify.QuietHours {
	return notify.QuietHours{
		Enabled:  q.Enabled,
		Start:    q.Start,
		End:      q.End,
		Days:     uint8(q.Days & int(notify.AllDays)),
		Zone:     q.Timezone,
		AllowVIP: q.AllowVIP,
	}
}

// pushPayload is the notification the service worker renders. The part after URL is
// there only for a notification about one message.
type pushPayload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
	// Tag makes a repeated notification for one message replace the first.
	Tag string `json:"tag,omitempty"`
	// Ref is the message's id. It opens nothing without the user's sign-in.
	Ref     string       `json:"ref,omitempty"`
	Actions []pushAction `json:"actions,omitempty"`
	// Said is what the worker says after a button: "handled" and "failed".
	Said map[string]string `json:"said,omitempty"`
}

// pushAction is one button of a notification.
type pushAction struct {
	Action string `json:"action"`
	Title  string `json:"title"`
}

// newMailPayload builds the small JSON body for a new-mail notification.
func newMailPayload(accountName string, newMessages int) ([]byte, error) {
	body := fmt.Sprintf("%d new message", newMessages)
	if newMessages != 1 {
		body += "s"
	}
	if accountName != "" {
		body += " in " + accountName
	}
	b, err := json.Marshal(pushPayload{Title: "New mail", Body: body, URL: "/"})
	if err != nil {
		return nil, fmt.Errorf("syncrunner: marshal push payload: %w", err)
	}
	return b, nil
}

// PushReconnectNeeded tells every active device of the user that an account
// must be signed in again (#52): the one push a grant's transition into
// needs_reauth owes (internal/oauthmail/notify.go). Like an agent alert it
// goes to every device whatever the device's mail mode, and whatever the
// account's new-mail switch — it is not about new mail, and the mail it IS
// about is what stops arriving until the user acts. It respects quiet hours by
// sending nothing and reporting quiet, so the caller tries again later rather
// than dropping the only notice this transition gets. It satisfies
// oauthmail.ReconnectPusher.
func (p *StorePushNotifier) PushReconnectNeeded(ctx context.Context, userID, accountID ulid.ULID, accountName string) (quiet bool, err error) {
	body := "Sign in to " + accountName + " again so Mailroom can keep syncing it. Nothing is lost while you wait."
	if accountName == "" {
		body = "Sign in to one of your accounts again so Mailroom can keep syncing it. Nothing is lost while you wait."
	}
	payload, err := json.Marshal(pushPayload{Title: "Reconnect your account", Body: body,
		URL: "/#/settings/accounts/" + accountID.String()})
	if err != nil {
		return false, fmt.Errorf("syncrunner: marshal reconnect payload: %w", err)
	}
	return p.pushEvent(ctx, userID, notify.Reconnect, payload, "account_id", accountID.String())
}

// NotifyAgentAlert pushes an API-key alert (#49, ADR-042 §6) to every active
// device of the user — whatever the device's mail mode, because these are not
// about mail. An urgent alert (an anomaly rule fired) is a security alert and
// is sent during quiet hours too; any other (an approval request) respects
// them. It satisfies api.AlertNotifier.
func (p *StorePushNotifier) NotifyAgentAlert(ctx context.Context, userID ulid.ULID, title, body, url string, urgent bool) error {
	payload, err := json.Marshal(pushPayload{Title: title, Body: body, URL: url})
	if err != nil {
		return fmt.Errorf("syncrunner: marshal alert payload: %w", err)
	}
	event := notify.Approval
	if urgent {
		event = notify.SecurityAlert
	}
	_, err = p.pushEvent(ctx, userID, event, payload)
	return err
}
