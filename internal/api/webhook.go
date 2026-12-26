// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
	"mailroom/internal/webhook"
)

// Webhook/get, /set, /test and /getAttempts for the `urn:mailroom:webhooks` extension
// (#371, ADR-076): where one of the user's API keys has Mailroom send word of new mail.
//
// SESSION ONLY, all four. A key must not make a webhook: whoever stole one could go on
// receiving after the key's owner took it back.
//
// The signing secret leaves the server twice: in the answer to a create, and in the
// answer to `newSecret`. Nothing else returns, logs or audits it. The address is
// returned to its owner and audited by its host alone, because its path is often a
// password.

// WebhookSender makes one request. *webhook.Sender satisfies it.
type WebhookSender interface {
	CheckAddress(address string) (host string, err error)
	Send(ctx context.Context, r webhook.Request) (webhook.Result, error)
}

type webhooks struct {
	sealer webhook.Sealer
	sender WebhookSender
	tests  testLimit
}

// WithWebhooks turns webhooks on. Without it the capability is absent.
func WithWebhooks(sealer webhook.Sealer, sender WebhookSender) Option {
	return func(a *API) { a.webhooks = &webhooks{sealer: sealer, sender: sender} }
}

func webhooksCapability() map[string]any {
	return map[string]any{"events": store.WebhookEvents, "maxPerKey": store.MaxWebhooksPerKey, "maxPerUser": store.MaxWebhooksPerUser}
}

// maxWebhookName is the longest name, in characters, as on the table.
const maxWebhookName = 100

// Tests a user can send: a test makes this server connect where the user says, before
// anything there has agreed to it.
const (
	webhookTestsPerWindow = 10
	webhookTestWindow     = time.Minute
)

// testLimit counts the tests of each user. It is kept here and not with the webhook,
// which can be deleted and made again.
type testLimit struct {
	mu   sync.Mutex
	sent map[ulid.ULID][]time.Time
}

func (l *testLimit) allow(user ulid.ULID, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sent == nil {
		l.sent = map[ulid.ULID][]time.Time{}
	}
	for u, at := range l.sent { // users who stopped testing do not stay
		if now.Sub(at[len(at)-1]) >= webhookTestWindow {
			delete(l.sent, u)
		}
	}
	at := slices.DeleteFunc(l.sent[user], func(t time.Time) bool { return now.Sub(t) >= webhookTestWindow })
	if len(at) >= webhookTestsPerWindow {
		return false
	}
	l.sent[user] = append(at, now)
	return true
}

func attemptObject(a store.WebhookAttempt) map[string]any {
	var status any
	if a.Status != 0 {
		status = a.Status
	}
	return map[string]any{"deliveryId": a.DeliveryID.String(), "at": jmapDate(a.At), "event": a.Event,
		"messages": a.Messages, "accepted": a.Reason == "", "reason": nullIfEmpty(a.Reason), "status": status}
}

func webhookObject(w store.Webhook, address string, last *store.WebhookAttempt, paused bool) map[string]any {
	var lastAttempt any
	if last != nil {
		lastAttempt = attemptObject(*last)
	}
	return map[string]any{
		"id": w.ID.String(), "apiKeyId": w.KeyID.String(), "name": w.Name, "url": address, "host": w.Host,
		"events": w.Events, "includeDetails": w.IncludeDetails, "state": w.State,
		"offReason": nullIfEmpty(w.OffReason), "paused": paused, "lastAttempt": lastAttempt,
		"createdAt": jmapDate(w.CreatedAt),
	}
}

func (a *API) webhookGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string    `json:"accountId"`
		IDs       *[]string `json:"ids"`
	}
	if mErr := a.webhookArgs(ctx, userID, "Webhook/get", rawArgs, &args, &args.AccountID); mErr != nil {
		return nil, mErr
	}
	list, notFound := []map[string]any{}, []string{}
	mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		hooks, err := tx.ListWebhooks(ctx)
		if err != nil {
			return serverFail(err)
		}
		attempts, err := tx.ListWebhookAttempts(ctx, nil)
		if err != nil {
			return serverFail(err)
		}
		keys, err := tx.ListAPIKeys(ctx)
		if err != nil {
			return serverFail(err)
		}
		found := map[string]bool{}
		for _, w := range hooks {
			id := w.ID.String()
			if args.IDs != nil && !slices.Contains(*args.IDs, id) {
				continue
			}
			found[id] = true
			address, err := a.webhooks.sealer.OpenAddress(ctx, userID, w.ID, w.AddressCT)
			if err != nil {
				return serverFail(err)
			}
			var last *store.WebhookAttempt
			for i := range attempts {
				if attempts[i].WebhookID == w.ID {
					last = &attempts[i]
				}
			}
			paused := slices.ContainsFunc(keys, func(k store.APIKey) bool { return k.ID == w.KeyID && !k.Active() })
			list = append(list, webhookObject(w, address, last, paused))
		}
		if args.IDs != nil {
			for _, id := range *args.IDs {
				if !found[id] {
					notFound = append(notFound, id)
				}
			}
		}
		return nil
	})
	if mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "state": "0", "list": list, "notFound": notFound}), nil
}

// webhookArgs is what every method here begins with: who may call, whether there are
// webhooks at all, and whose account it is.
func (a *API) webhookArgs(ctx context.Context, userID ulid.ULID, method string, raw json.RawMessage, into any, account *string) *MethodError {
	if mErr := sessionOnlyGuard(ctx, method); mErr != nil {
		return mErr
	}
	if a.webhooks == nil {
		return forbidden("webhooks are turned off on this server")
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	return resolveAccount(userID, *account)
}

// serverFail logs what went wrong and tells the caller only that something did: these
// errors are about sealed secrets.
func serverFail(err error) *MethodError {
	slog.Error("webhook method failed", "err", err)
	return &MethodError{Type: errServerFail, Description: "the webhook could not be read or saved"}
}

// webhookSettings is a create or an update. Pointers tell absent from empty.
type webhookSettings struct {
	APIKeyID       *string   `json:"apiKeyId"`
	Name           *string   `json:"name"`
	URL            *string   `json:"url"`
	Events         *[]string `json:"events"`
	IncludeDetails *bool     `json:"includeDetails"`
	Enabled        *bool     `json:"enabled"`
	NewSecret      *bool     `json:"newSecret"`
}

func invalidWebhook(property, why string) *SetError {
	return &SetError{Type: setInvalidProps, Description: why, Properties: []string{property}}
}

func decodeWebhookSettings(raw json.RawMessage) (webhookSettings, *SetError) {
	var s webhookSettings
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields() // a misspelled property must not pass for a saved one
	if err := dec.Decode(&s); err != nil {
		return s, &SetError{Type: setInvalidProps, Description: err.Error()}
	}
	return s, nil
}

// applyWebhookSettings checks the settings and writes them into w. others are the user's
// webhooks, for the name.
func (a *API) applyWebhookSettings(ctx context.Context, userID ulid.ULID, w *store.Webhook, s webhookSettings, key store.APIKey, others []store.Webhook) (*SetError, error) {
	if s.Name != nil {
		name := strings.TrimSpace(*s.Name)
		if name == "" || utf8.RuneCountInString(name) > maxWebhookName || safeText(name, 4*maxWebhookName) != name {
			return invalidWebhook("name", fmt.Sprintf("a name has 1 to %d ordinary characters", maxWebhookName)), nil
		}
		if slices.ContainsFunc(others, func(o store.Webhook) bool { return o.Name == name && o.ID != w.ID }) {
			return &SetError{Type: setAlreadyExists, Description: "you already have a webhook with this name",
				Properties: []string{"name"}}, nil
		}
		w.Name = name
	}
	if s.Events != nil {
		var events []string
		for _, e := range store.WebhookEvents { // in our order, once each
			if slices.Contains(*s.Events, e) {
				events = append(events, e)
			}
		}
		for _, e := range *s.Events {
			if !slices.Contains(store.WebhookEvents, e) {
				return invalidWebhook("events", fmt.Sprintf("there is no event %q", safeText(e, 40))), nil
			}
		}
		if len(events) == 0 {
			return invalidWebhook("events", "choose at least one event"), nil
		}
		// Both are checked again for each delivery. Said here too, because a webhook that
		// never sends looks broken.
		if !slices.Contains(key.Scopes, scopeMailRead) {
			return invalidWebhook("events", "this API key cannot read mail, so there is nothing it could be told"), nil
		}
		if key.AccountIDs != nil && slices.Contains(events, store.WebhookMailDeleted) {
			return invalidWebhook("events", "a key limited to some accounts is not told about deleted messages: nothing is left that says which account they were in"), nil
		}
		w.Events = events
	}
	if s.IncludeDetails != nil {
		w.IncludeDetails = *s.IncludeDetails
	}
	if s.URL != nil {
		host, err := a.webhooks.sender.CheckAddress(*s.URL)
		if err != nil {
			var bad *webhook.ErrAddress
			if errors.As(err, &bad) {
				return invalidWebhook("url", bad.Why), nil
			}
			return nil, err
		}
		same := false
		if w.AddressCT != nil {
			old, err := a.webhooks.sealer.OpenAddress(ctx, userID, w.ID, w.AddressCT)
			if err != nil {
				return nil, err
			}
			same = old == *s.URL
		}
		if !same {
			ct, err := a.webhooks.sealer.SealAddress(ctx, userID, w.ID, *s.URL)
			if err != nil {
				return nil, err
			}
			w.NewAddress(ct, host)
		}
	}
	return nil, nil
}

// newWebhookSecret makes a secret and seals it for w.
func (a *API) newWebhookSecret(ctx context.Context, userID ulid.ULID, id ulid.ULID) (secret string, ct []byte, err error) {
	if secret, err = webhook.NewSecret(); err != nil {
		return "", nil, err
	}
	ct, err = a.webhooks.sealer.SealSecret(ctx, userID, id, secret)
	return secret, ct, err
}

func (a *API) createWebhook(ctx context.Context, tx *store.UserTx, userID ulid.ULID, raw json.RawMessage) (map[string]any, *SetError, error) {
	s, serr := decodeWebhookSettings(raw)
	if serr != nil {
		return nil, serr, nil
	}
	if s.Enabled != nil || s.NewSecret != nil {
		return nil, invalidWebhook("enabled", "a new webhook starts when a test was accepted"), nil
	}
	if s.APIKeyID == nil || s.Name == nil || s.URL == nil || s.Events == nil {
		return nil, &SetError{Type: setInvalidProps, Description: "apiKeyId, name, url and events are required"}, nil
	}
	noKey := invalidWebhook("apiKeyId", "there is no such API key, or it was revoked")
	kid, err := ulid.Parse(*s.APIKeyID)
	if err != nil {
		return nil, noKey, nil
	}
	have, err := tx.LockWebhooks(ctx)
	if err != nil {
		return nil, nil, err
	}
	key, found, err := tx.LockAPIKey(ctx, kid)
	if err != nil {
		return nil, nil, err
	}
	if !found || key.RevokedAt != nil {
		return nil, noKey, nil
	}
	if key.Kind != store.KeyKindKey {
		return nil, invalidWebhook("apiKeyId", "a connected app has no webhooks; make an API key"), nil
	}
	ofKey := 0
	for _, w := range have {
		if w.KeyID == kid {
			ofKey++
		}
	}
	if ofKey >= store.MaxWebhooksPerKey || len(have) >= store.MaxWebhooksPerUser {
		return nil, &SetError{Type: setForbidden, Description: fmt.Sprintf(
			"there can be %d webhooks for each key and %d in all; delete one first", store.MaxWebhooksPerKey, store.MaxWebhooksPerUser)}, nil
	}
	w := store.Webhook{ID: store.NewULID(), KeyID: kid, State: store.WebhookNew, CreatedAt: time.Now()}
	if serr, err := a.applyWebhookSettings(ctx, userID, &w, s, key, have); serr != nil || err != nil {
		return nil, serr, err
	}
	secret, ct, err := a.newWebhookSecret(ctx, userID, w.ID)
	if err != nil {
		return nil, nil, err
	}
	w.SecretCT = ct
	if err := tx.CreateWebhook(ctx, w); err != nil {
		return nil, nil, err
	}
	if err := auditWebhook(ctx, tx, "create", w); err != nil {
		return nil, nil, err
	}
	obj := webhookObject(w, *s.URL, nil, !key.Active())
	obj["secret"] = secret
	return obj, nil, nil
}

// updateWebhook returns what the client must be told beyond "done": the new secret.
func (a *API) updateWebhook(ctx context.Context, tx *store.UserTx, userID ulid.ULID, id string, raw json.RawMessage) (told map[string]any, serr *SetError, err error) {
	hid, perr := ulid.Parse(id)
	if perr != nil {
		return nil, &SetError{Type: setNotFound}, nil
	}
	s, serr := decodeWebhookSettings(raw)
	if serr != nil {
		return nil, serr, nil
	}
	if s.APIKeyID != nil {
		return nil, invalidWebhook("apiKeyId", "a webhook stays with its API key"), nil
	}
	have, err := tx.LockWebhooks(ctx)
	if err != nil {
		return nil, nil, err
	}
	w, found, err := tx.LockWebhook(ctx, hid)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		return nil, &SetError{Type: setNotFound}, nil
	}
	key, _, err := tx.GetAPIKey(ctx, w.KeyID)
	if err != nil {
		return nil, nil, err
	}
	before := w
	if serr, err := a.applyWebhookSettings(ctx, userID, &w, s, key, have); serr != nil || err != nil {
		return nil, serr, err
	}
	if s.Enabled != nil {
		switch {
		case !*s.Enabled && w.State == store.WebhookOn:
			w.SwitchOff(store.WebhookOffUser)
		case *s.Enabled && w.State == store.WebhookNew:
			return nil, invalidWebhook("enabled", "send a test first: the receiver has to accept it"), nil
		case *s.Enabled && w.State == store.WebhookOff:
			pos, err := tx.WebhookPosition(ctx)
			if err != nil {
				return nil, nil, err
			}
			w.SwitchOn(pos)
		}
	}
	if s.NewSecret != nil && *s.NewSecret {
		secret, ct, err := a.newWebhookSecret(ctx, userID, w.ID)
		if err != nil {
			return nil, nil, err
		}
		w.NewSecret(ct, time.Now())
		told = map[string]any{"secret": secret}
	}
	if err := tx.UpdateWebhook(ctx, w); err != nil {
		return nil, nil, err
	}
	action := "update"
	if told != nil {
		action = "new_secret"
	}
	if w.State != before.State {
		if told == nil {
			told = map[string]any{}
		}
		told["state"], told["offReason"] = w.State, nullIfEmpty(w.OffReason)
	}
	return told, nil, auditWebhook(ctx, tx, action, w)
}

// auditWebhook records a change of a webhook with its key's others, so it is listed in
// Activity. Never the secret, and of the address only the host.
func auditWebhook(ctx context.Context, tx *store.UserTx, action string, w store.Webhook) error {
	return tx.AuditAPIKeyLifecycle(ctx, "api_key.webhook_"+action, w.KeyID, map[string]any{
		"webhookId": w.ID.String(), "name": w.Name, "host": w.Host, "events": w.Events,
		"includeDetails": w.IncludeDetails, "state": w.State})
}

func (a *API) webhookSet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args emailSetArgs
	if mErr := a.webhookArgs(ctx, userID, "Webhook/set", rawArgs, &args, &args.AccountID); mErr != nil {
		return nil, mErr
	}
	res := newSetResult(userID)
	res.OldState, res.NewState = "0", "0"
	err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		for cid, raw := range args.Create {
			obj, serr, err := a.createWebhook(ctx, tx, userID, raw)
			switch {
			case err != nil:
				return err
			case serr != nil:
				res.NotCreated[cid] = *serr
			default:
				res.Created[cid] = obj
			}
		}
		for id, raw := range args.Update {
			told, serr, err := a.updateWebhook(ctx, tx, userID, id, raw)
			switch {
			case err != nil:
				return err
			case serr != nil:
				res.NotUpdated[id] = *serr
			case told != nil:
				res.Updated[id] = told
			default:
				res.Updated[id] = nil
			}
		}
		for _, id := range args.Destroy {
			hid, perr := ulid.Parse(id)
			var w store.Webhook
			var found bool
			if perr == nil {
				var err error
				if w, found, err = tx.LockWebhook(ctx, hid); err != nil {
					return err
				}
			}
			if !found {
				res.NotDestroyed[id] = SetError{Type: setNotFound}
				continue
			}
			if _, err := tx.DeleteWebhook(ctx, hid); err != nil {
				return err
			}
			if err := auditWebhook(ctx, tx, "delete", w); err != nil {
				return err
			}
			res.Destroyed = append(res.Destroyed, id)
		}
		return nil
	})
	if err != nil {
		return nil, serverFail(err)
	}
	return mustMarshal(res), nil
}

// webhookTest is Webhook/test: one request with the event webhook.test. The first one
// that is accepted at an address turns the webhook on.
func (a *API) webhookTest(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string `json:"accountId"`
		ID        string `json:"id"`
	}
	if mErr := a.webhookArgs(ctx, userID, "Webhook/test", rawArgs, &args, &args.AccountID); mErr != nil {
		return nil, mErr
	}
	noSuch := &MethodError{Type: errInvalidArguments, Description: "there is no such webhook"}
	id, err := ulid.Parse(args.ID)
	if err != nil {
		return nil, noSuch
	}
	var w store.Webhook
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var found bool
		var err error
		if w, found, err = tx.LockWebhook(ctx, id); err != nil {
			return serverFail(err)
		}
		if !found {
			return noSuch
		}
		return nil
	}); mErr != nil {
		return nil, mErr
	}
	now := time.Now()
	if !a.webhooks.tests.allow(userID, now) {
		return nil, forbidden(fmt.Sprintf("at most %d tests a minute; try again shortly", webhookTestsPerWindow))
	}
	// No transaction is open while the receiver takes its time.
	req, err := openWebhookRequest(ctx, a.webhooks.sealer, userID, w, now)
	if err != nil {
		return nil, serverFail(err)
	}
	delivery := store.NewULID()
	req.ID = delivery.String()
	req.Body = mustMarshal(map[string]any{"type": store.WebhookTest, "timestamp": jmapDate(now), "data": map[string]any{}})
	sent, err := a.webhooks.sender.Send(ctx, req)
	if err != nil {
		return nil, serverFail(err)
	}

	attempt := store.WebhookAttempt{WebhookID: id, DeliveryID: delivery, At: now, Event: store.WebhookTest,
		Reason: string(sent.Reason), Status: sent.Status}
	state := w.State
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		cur, found, err := tx.LockWebhook(ctx, id)
		if err != nil {
			return serverFail(err)
		}
		if !found {
			return noSuch // deleted meanwhile
		}
		if err := tx.RecordWebhookAttempt(ctx, attempt); err != nil {
			return serverFail(err)
		}
		// It answers for the address it was sent to, which may not be the address any more.
		if sent.Reason == webhook.Accepted && cur.State == store.WebhookNew && bytes.Equal(cur.AddressCT, w.AddressCT) {
			pos, err := tx.WebhookPosition(ctx)
			if err != nil {
				return serverFail(err)
			}
			cur.SwitchOn(pos)
			if err := tx.UpdateWebhook(ctx, cur); err != nil {
				return serverFail(err)
			}
			if err := auditWebhook(ctx, tx, "on", cur); err != nil {
				return serverFail(err)
			}
		}
		state = cur.State
		return nil
	}); mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "id": args.ID, "attempt": attemptObject(attempt), "state": state}), nil
}

// openWebhookRequest opens what a webhook's requests need: the address, and the secrets
// that sign now.
func openWebhookRequest(ctx context.Context, s webhook.Sealer, userID ulid.ULID, w store.Webhook, now time.Time) (webhook.Request, error) {
	var r webhook.Request
	var err error
	if r.Address, err = s.OpenAddress(ctx, userID, w.ID, w.AddressCT); err != nil {
		return r, err
	}
	sealed := [][]byte{w.SecretCT}
	if w.OldSecretUntil != nil && now.Before(*w.OldSecretUntil) {
		sealed = append(sealed, w.OldSecretCT)
	}
	for _, ct := range sealed {
		secret, err := s.OpenSecret(ctx, userID, w.ID, ct)
		if err != nil {
			return r, err
		}
		r.Secrets = append(r.Secrets, secret)
	}
	return r, nil
}

func (a *API) webhookGetAttempts(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string `json:"accountId"`
		ID        string `json:"id"`
	}
	if mErr := a.webhookArgs(ctx, userID, "Webhook/getAttempts", rawArgs, &args, &args.AccountID); mErr != nil {
		return nil, mErr
	}
	noSuch := &MethodError{Type: errInvalidArguments, Description: "there is no such webhook"}
	id, err := ulid.Parse(args.ID)
	if err != nil {
		return nil, noSuch
	}
	list := []map[string]any{}
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		if _, found, err := tx.LockWebhook(ctx, id); err != nil {
			return serverFail(err)
		} else if !found {
			return noSuch
		}
		attempts, err := tx.ListWebhookAttempts(ctx, &id)
		if err != nil {
			return serverFail(err)
		}
		for _, at := range attempts {
			list = append(list, attemptObject(at))
		}
		return nil
	}); mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "id": args.ID, "list": list,
		"kept": store.WebhookAttemptsKept}), nil
}
