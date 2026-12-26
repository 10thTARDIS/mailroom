// SPDX-License-Identifier: AGPL-3.0-only

package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// THE DISPATCHER (#372, ADR-076 sections 2 and 5): it tells each webhook what changed.
//
// A webhook has a position in the change log. A delivery is the next stretch of the log,
// told in one request for each event the webhook asked for. The stretch, the event and the
// id are stored BEFORE the request is made, and the position moves only when every request
// of the stretch was accepted. So a restart at any moment repeats a request with the same
// id and messages, and never loses one.
//
// What a request says is worked out when it is sent, from the key as it is then.

const (
	// lookEvery is how often a user's webhooks are looked at.
	lookEvery = 5 * time.Second
	// betweenDeliveries is the least time between two requests of one webhook, so that a
	// thousand changes become a few requests.
	betweenDeliveries = 5 * time.Second
	// maxMessages is how many messages one request names.
	maxMessages = 100
	// maxAtOnce is how many requests the whole server has open.
	maxAtOnce = 32
	// slowFactor times the length of an accepted request is the least time to the next one
	// of that webhook, so that a receiver that always answers late holds a place for a
	// fifth of the time at most, and not all of it.
	slowFactor = 5
	// maxLooks is how many stretches of the log one pass reads for a webhook when there is
	// nothing to say about them. The next pass goes on from there.
	maxLooks = 20
	// unitMessages is how many messages with details cost a key one unit of its daily
	// budget, as when it reads them itself (api.ReadUnitObjects).
	unitMessages = 50
)

// retryAfterFailure is the wait after each failure in a row. After the last one, about
// three days in, the webhook is switched off.
var retryAfterFailure = []time.Duration{
	5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour,
	10 * time.Hour, 14 * time.Hour, 20 * time.Hour, 24 * time.Hour,
}

// sendsRequests is Sender, for tests.
type sendsRequests interface {
	Send(ctx context.Context, r Request) (Result, error)
}

// Dispatcher sends the webhooks of every user.
type Dispatcher struct {
	store  *store.Store
	sealer Sealer
	sender sendsRequests
	log    *slog.Logger
	slots  chan struct{}
	// later adds a little chance to a wait, so that receivers that went down together are
	// not all tried at once.
	later func(time.Duration) time.Duration
}

// NewDispatcher builds the dispatcher. There is one for the server: it holds the limit on
// open requests.
func NewDispatcher(st *store.Store, sealer Sealer, sender *Sender, log *slog.Logger) *Dispatcher {
	return newDispatcher(st, sealer, sender, log)
}

func newDispatcher(st *store.Store, sealer Sealer, sender sendsRequests, log *slog.Logger) *Dispatcher {
	return &Dispatcher{store: st, sealer: sealer, sender: sender, log: log, slots: make(chan struct{}, maxAtOnce),
		later: func(d time.Duration) time.Duration { return d + rand.N(d/10+1) }}
}

// Run sends one user's webhooks until ctx ends.
func (d *Dispatcher) Run(ctx context.Context, userID ulid.ULID) {
	t := time.NewTicker(lookEvery)
	defer t.Stop()
	for {
		if err := d.Pass(ctx, userID, time.Now()); err != nil && ctx.Err() == nil {
			d.log.WarnContext(ctx, "webhooks: a pass failed", "user_id", userID.String(), "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Pass makes the requests that are due, one after the other. One webhook's trouble does
// not keep the others back.
func (d *Dispatcher) Pass(ctx context.Context, userID ulid.ULID, now time.Time) error {
	var hooks []store.Webhook
	if err := d.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		hooks, err = tx.ListWebhooks(ctx)
		return err
	}); err != nil {
		return err
	}
	var failed error
	for _, w := range hooks {
		if !due(w, now) {
			continue
		}
		if err := d.deliver(ctx, userID, w, now); err != nil {
			failed = errors.Join(failed, fmt.Errorf("webhook %s: %w", w.ID, err))
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return failed
}

func due(w store.Webhook, now time.Time) bool {
	return w.State == store.WebhookOn && (w.NextAttemptAt == nil || !now.Before(*w.NextAttemptAt))
}

// prepared is a request that is ready to be made.
type prepared struct {
	hook     store.Webhook
	request  Request
	messages int
	took     time.Duration
}

func (d *Dispatcher) deliver(ctx context.Context, userID ulid.ULID, w store.Webhook, now time.Time) error {
	p, res, err := d.send(ctx, userID, w, now)
	if err != nil || p == nil {
		return err
	}
	// When the server is stopping, ctx is over and nothing is recorded: that was not the
	// receiver's failure, and the same request is made after the start.
	return d.store.UserTx(ctx, userID, func(tx *store.UserTx) error { return d.settle(ctx, tx, p, res, now) })
}

// send waits for its turn, and only then asks what the key may read and makes the request:
// the wait can be long, and the key can be narrowed or revoked meanwhile.
func (d *Dispatcher) send(ctx context.Context, userID ulid.ULID, w store.Webhook, now time.Time) (*prepared, Result, error) {
	select {
	case d.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, Result{}, ctx.Err()
	}
	defer func() { <-d.slots }()
	var p *prepared
	if err := d.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		p, err = d.prepare(ctx, tx, userID, w.ID, w.KeyID, now)
		return err
	}); err != nil || p == nil {
		return nil, Result{}, err
	}
	start := time.Now()
	res, err := d.sender.Send(ctx, p.request) // no transaction is open meanwhile
	p.took = time.Since(start)
	return p, res, err
}

// prepare decides what a webhook says next and stores that decision. It returns nil when
// there is nothing to say.
func (d *Dispatcher) prepare(ctx context.Context, tx *store.UserTx, userID, id, keyID ulid.ULID, now time.Time) (*prepared, error) {
	// The key first, in the order a revocation takes them. Its lock also keeps the budget
	// from being spent twice, as for each of the key's own calls.
	key, found, err := tx.LockAPIKey(ctx, keyID)
	if err != nil || !found || !key.Active() {
		return nil, err // paused: the position stays, and it goes on from there
	}
	w, found, err := tx.LockWebhook(ctx, id)
	if err != nil || !found || !due(w, now) {
		return nil, err
	}
	event, ids, changed, err := next(ctx, tx, &w, key)
	if err != nil {
		return nil, err
	}
	if event == "" {
		if changed {
			return nil, tx.UpdateWebhook(ctx, w)
		}
		return nil, nil
	}
	if w.DeliveryID == nil {
		did := store.NewULID()
		w.DeliveryID, w.DeliveryEvent, w.Attempts = &did, event, 0
	}
	if err := tx.UpdateWebhook(ctx, w); err != nil {
		return nil, err
	}
	body, err := d.body(ctx, tx, w, key, event, ids)
	if err != nil {
		return nil, err
	}
	req, err := d.sealer.Open(ctx, userID, w, now)
	if err != nil {
		return nil, err
	}
	req.ID, req.Body = w.DeliveryID.String(), body
	return &prepared{hook: w, request: req, messages: len(ids)}, nil
}

// next finds the event to tell about, moving w past everything there is nothing to say
// about. An empty event: nothing is left. changed: w moved.
func next(ctx context.Context, tx *store.UserTx, w *store.Webhook, key store.APIKey) (event string, ids []ulid.ULID, changed bool, err error) {
	for looks := 0; ; looks++ {
		if w.Resync {
			if w.DeliveryID == nil {
				pos := w.Position
				w.DeliveryTo, w.DeliveryEvent = &pos, store.WebhookMailResync
			}
			return store.WebhookMailResync, nil, true, nil
		}
		if looks == maxLooks && w.DeliveryTo == nil {
			return "", nil, changed, nil
		}
		c, err := tx.WebhookChanges(ctx, key, w.Position, w.DeliveryTo, maxMessages)
		if errors.Is(err, store.ErrCannotCalculateChanges) {
			// The log no longer reaches back this far. Say so, and start from now.
			pos, err := tx.WebhookPosition(ctx)
			if err != nil {
				return "", nil, false, err
			}
			w.SwitchOn(pos)
			w.Resync = true
			continue
		}
		if err != nil {
			return "", nil, false, err
		}
		if c.To == w.Position {
			return "", nil, changed, nil
		}
		changed = true
		if w.DeliveryTo == nil {
			w.DeliveryTo = &c.To
		}
		for _, e := range store.WebhookEvents {
			at := slices.Index(store.WebhookEvents, w.DeliveryEvent) // -1: none was tried yet
			here := slices.Index(store.WebhookEvents, e)
			if here < at || (here == at && w.DeliveryID == nil) || !slices.Contains(w.Events, e) {
				continue
			}
			if ids := c.Of(e); len(ids) > 0 {
				if e != w.DeliveryEvent {
					w.DeliveryEvent, w.DeliveryID, w.Attempts = e, nil, 0
				}
				return e, ids, true, nil
			}
		}
		w.Position = c.To
		w.DeliveryTo, w.DeliveryEvent, w.DeliveryID, w.Attempts = nil, "", nil, 0
	}
}

// message is a message with details.
type message struct {
	ID         string    `json:"id"`
	From       from      `json:"from"`
	Subject    string    `json:"subject"`
	ReceivedAt time.Time `json:"receivedAt"`
}

type from struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// body is what the request says: ids, and the sender and subject when the webhook's owner
// asked for them and the key can still pay for reading them.
func (d *Dispatcher) body(ctx context.Context, tx *store.UserTx, w store.Webhook, key store.APIKey, event string, ids []ulid.ULID) ([]byte, error) {
	data := map[string]any{}
	if event != store.WebhookMailResync {
		list := make([]string, len(ids))
		for i, id := range ids {
			list[i] = id.String()
		}
		data["emailIds"] = list
	}
	if w.IncludeDetails && (event == store.WebhookMailReceived || event == store.WebhookMailChanged) {
		cost := (len(ids) + unitMessages - 1) / unitMessages
		used, err := tx.APIKeyUsageAt(ctx, key.ID, time.Now(), time.Minute, time.Minute)
		if err != nil {
			return nil, err
		}
		// At most half of the budget: anyone who writes to the user causes deliveries, and
		// must not be able to use up what the key's own calls need.
		spent, err := tx.WebhookCostLast24h(ctx, key.ID)
		if err != nil {
			return nil, err
		}
		if used.CostLast24h+cost <= key.DailyBudget && spent+cost <= key.DailyBudget/2 {
			msgs, err := tx.WebhookMessages(ctx, ids)
			if err != nil {
				return nil, err
			}
			emails := make([]message, len(msgs))
			for i, m := range msgs {
				emails[i] = message{ID: m.ID.String(), From: from{m.FromName, m.FromAddress}, Subject: m.Subject, ReceivedAt: m.ReceivedAt.UTC()}
			}
			data["emails"] = emails
			if _, err := tx.InsertAPIKeyEvent(ctx, store.APIKeyEvent{KeyID: key.ID, Method: store.WebhookSendMethod,
				Outcome: store.KeyOutcomeOK, Cost: cost, Summary: map[string]any{"ids": len(ids), "host": w.Host}}); err != nil {
				return nil, err
			}
		}
	}
	return json.Marshal(map[string]any{"type": event,
		"timestamp": ulid.Time(w.DeliveryID.Time()).UTC().Format(time.RFC3339), "data": data})
}

// settle records what became of a request and decides when the next one is made.
func (d *Dispatcher) settle(ctx context.Context, tx *store.UserTx, p *prepared, res Result, now time.Time) error {
	w, found, err := tx.LockWebhook(ctx, p.hook.ID)
	if err != nil || !found {
		return err // deleted meanwhile, or its key was revoked
	}
	if err := tx.RecordWebhookAttempt(ctx, store.WebhookAttempt{WebhookID: w.ID, DeliveryID: *p.hook.DeliveryID, At: now,
		Event: p.hook.DeliveryEvent, Messages: p.messages, Reason: string(res.Reason), Status: res.Status}); err != nil {
		return err
	}
	if w.DeliveryID == nil || *w.DeliveryID != *p.hook.DeliveryID {
		return nil // switched off or pointed elsewhere meanwhile
	}
	switch {
	case res.Reason == Accepted:
		if w.DeliveryEvent == store.WebhookMailResync {
			w.Resync, w.DeliveryTo, w.DeliveryEvent = false, nil, ""
		}
		at := now.Add(max(betweenDeliveries, slowFactor*p.took))
		w.DeliveryID, w.NextAttemptAt = nil, &at
		return tx.UpdateWebhook(ctx, w)
	case res.Reason == ReasonGone:
		w.SwitchOff(store.WebhookOffGone)
	case w.Attempts >= len(retryAfterFailure):
		w.SwitchOff(store.WebhookOffFailures)
	default:
		at := now.Add(max(d.later(retryAfterFailure[w.Attempts]), res.RetryAfter))
		w.Attempts++
		w.NextAttemptAt = &at
		return tx.UpdateWebhook(ctx, w)
	}
	if err := tx.UpdateWebhook(ctx, w); err != nil {
		return err
	}
	d.log.WarnContext(ctx, "webhooks: one was switched off", "webhook_id", w.ID.String(), "host", w.Host, "reason", w.OffReason)
	return tx.AuditWebhook(ctx, "off", w, true)
}
