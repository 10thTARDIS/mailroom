// SPDX-License-Identifier: AGPL-3.0-only

package api

// TELLING THE USER ABOUT A DEVICE (ADR-061 section 5, decision 5, increment 2).
//
// A new app device, a reused refresh token, a replayed code and a provider
// refusal each queue one store.DeviceAlertJobKind job, in the transaction that
// records the event (store.AuditDevice). This runs it: an email to the user's
// own address and a push to their devices. The email exists because when the new
// or compromised device is the user's only one, a push reaches nobody.
//
// What crosses into the alert, and how:
//   - The job carries ids only. The app and device names are re-read here under
//     the user's identity.
//   - The device name is the app's words, chosen by whoever signed it in, so it
//     never goes in an email subject or a push title, and in the body it is
//     quoted and marked as the app's. The app's name is the verified name of an
//     operator-listed app.
//   - The email is sent from the user's own default address to itself, through
//     the ordinary draft and submission path, so it is in their Sent folder too.
//     Its idempotency key is the alert's id, and an existing submission for it
//     is checked first, so a retried job neither sends twice nor drafts twice.
//     A user with no address that can send gets the push and the Activity entry
//     only, and the log says so.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/compose"
	"mailroom/internal/servertext"
	"mailroom/internal/store"
)

// devicesAlertURL is where a device alert's push opens.
const devicesAlertURL = "/#/settings/devices"

type deviceAlertPayload struct {
	SessionID string `json:"session_id"`
	Action    string `json:"action"`
	AlertID   string `json:"alert_id"`
}

// deviceAlertText is one alert's words: a title (push) and subject (email) that
// name only the verified app, and a body that may quote the device name.
type deviceAlertText struct {
	Title, Subject, Body string
}

// deviceAlertWords is one alert's words in loc's language. The words are the
// catalog's "server.deviceAlert.*" keys (web/src/app/locales/en.ts); the device
// name is quoted, never reaches a subject or title, and is left out when the app
// gave none.
func deviceAlertWords(loc servertext.Locale, action string, n store.DeviceNames, found bool) deviceAlertText {
	app := loc.T("server.deviceAlert.anApp")
	device := ""
	if found {
		app = n.ClientName
		if n.DeviceName != "" {
			device = loc.T("server.deviceAlert.deviceClause", "name", fmt.Sprintf("%q", n.DeviceName))
		}
	}
	check := "\n\n" + loc.T("server.deviceAlert.check")
	subject := func(key string) string {
		return loc.T("server.deviceAlert.subjectPrefix", "text", loc.T(key, "app", app))
	}
	body := func(p1, p2 string) string {
		return loc.T(p1, "app", app, "device", device) + "\n\n" + loc.T(p2) + check
	}
	switch action {
	case store.DeviceAuditSignIn:
		return deviceAlertText{
			Title:   loc.T("server.deviceAlert.signIn.title"),
			Subject: subject("server.deviceAlert.signIn.subject"),
			Body:    body("server.deviceAlert.signIn.p1", "server.deviceAlert.signIn.p2"),
		}
	case store.DeviceAuditReuse:
		return deviceAlertText{
			Title:   loc.T("server.deviceAlert.safety.title"),
			Subject: subject("server.deviceAlert.safety.subject"),
			Body:    body("server.deviceAlert.reuse.p1", "server.deviceAlert.reuse.p2"),
		}
	case store.DeviceAuditReplay:
		return deviceAlertText{
			Title:   loc.T("server.deviceAlert.safety.title"),
			Subject: subject("server.deviceAlert.safety.subject"),
			Body:    body("server.deviceAlert.replay.p1", "server.deviceAlert.replay.p2"),
		}
	case store.DeviceAuditDPoPMismatch:
		return deviceAlertText{
			Title:   loc.T("server.deviceAlert.safety.title"),
			Subject: subject("server.deviceAlert.safety.subject"),
			Body:    body("server.deviceAlert.dpop.p1", "server.deviceAlert.dpop.p2"),
		}
	default: // store.DeviceAuditRefused
		return deviceAlertText{
			Title:   loc.T("server.deviceAlert.refused.title"),
			Subject: subject("server.deviceAlert.refused.subject"),
			Body:    body("server.deviceAlert.refused.p1", "server.deviceAlert.refused.p2"),
		}
	}
}

// DeviceAlertHandler runs store.DeviceAlertJobKind jobs.
func (a *API) DeviceAlertHandler(log *slog.Logger) func(context.Context, store.Job) error {
	if log == nil {
		log = slog.Default()
	}
	return func(ctx context.Context, job store.Job) error {
		if job.UserID == nil {
			return fmt.Errorf("api: device alert job %s has no user", job.ID)
		}
		userID := *job.UserID
		var pl deviceAlertPayload
		if err := json.Unmarshal(job.Payload, &pl); err != nil {
			return fmt.Errorf("api: device alert job %s: bad payload: %w", job.ID, err)
		}
		sessionID, err := ulid.Parse(pl.SessionID)
		if err != nil {
			return fmt.Errorf("api: device alert job %s: bad session id: %w", job.ID, err)
		}
		if !store.DeviceAlertAction(pl.Action) || pl.AlertID == "" {
			return fmt.Errorf("api: device alert job %s: not an alert (%q)", job.ID, pl.Action)
		}
		lg := log.With("user_id", userID.String(), "session", sessionID.String(), "action", pl.Action)

		var (
			names   store.DeviceNames
			found   bool
			setting string
		)
		if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
			var err error
			if names, found, err = tx.DeviceNamesFor(ctx, sessionID); err != nil {
				return err
			}
			// The alert is written in the user's saved language. A job has no browser,
			// so with none saved it is English.
			setting, err = tx.DeskLanguage(ctx)
			return err
		}); err != nil {
			return fmt.Errorf("api: device alert: %w", err)
		}
		words := deviceAlertWords(servertext.Negotiate(setting, ""), pl.Action, names, found)

		// The email first: it is idempotent (keyed by the alert), so a retry
		// after a failed push cannot send it twice.
		sent, why, err := a.sendSelfNotice(ctx, userID, "device-alert:"+pl.AlertID, words.Subject, words.Body)
		if err != nil {
			return err
		}
		if !sent {
			lg.Warn("device alert: no email sent", "why", why)
		}
		if a.alerts != nil {
			// Urgent: a security alert reaches the user in quiet hours too.
			if err := a.alerts.NotifyAgentAlert(ctx, userID, words.Title, words.Subject, devicesAlertURL, true); err != nil {
				return fmt.Errorf("api: device alert push: %w", err)
			}
		}
		lg.Info("device alert delivered", "email", sent)
		return nil
	}
}

// sendSelfNotice emails text to the user's own default address, from it, once
// per key. sent is false with a reason when there is nothing to send from
// (no composer, no address that can send, or the send was refused); err is a
// fault worth retrying.
func (a *API) sendSelfNotice(ctx context.Context, userID ulid.ULID, key, subject, text string) (sent bool, why string, err error) {
	if a.composer == nil {
		return false, "this server is not configured to send mail", nil
	}
	err = a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		done, err := tx.SubmissionExistsForKey(ctx, key)
		if err != nil {
			return err
		}
		if done {
			sent = true
			return nil
		}
		from, ok, err := selfNoticeAddress(ctx, tx)
		if err != nil {
			return err
		}
		if !ok {
			why = "no account has an address that can send"
			return nil
		}
		res, err := a.composer.SaveDraft(ctx, tx, userID, compose.DraftRequest{
			From: compose.Address{Email: from}, To: []compose.Address{{Email: from}},
			Subject: subject, Text: text,
		})
		if err != nil {
			why = "the notice could not be drafted: " + err.Error()
			return errSkipNotice
		}
		raw, _ := json.Marshal(map[string]any{"emailId": res.EmailID.String(), "idempotencyKey": key})
		if _, _, _, serr := a.createSubmission(ctx, tx, userID, raw); serr != nil {
			why = "the send was refused: " + serr.Description
			return errSkipNotice // roll back the draft too
		}
		sent = true
		return nil
	})
	if err == errSkipNotice {
		return false, why, nil
	}
	return sent, why, err
}

// errSkipNotice rolls back a notice that cannot be sent without retrying it.
var errSkipNotice = fmt.Errorf("api: notice not sent")

// selfNoticeAddress is the address a notice to the user goes from and to: the
// default fixed identity of the user's first account that has one.
func selfNoticeAddress(ctx context.Context, tx *store.UserTx) (string, bool, error) {
	accts, err := tx.ListAccounts(ctx)
	if err != nil {
		return "", false, err
	}
	for _, ac := range accts {
		id, ok, err := tx.DefaultIdentityForAccount(ctx, ac.ID)
		if err != nil {
			return "", false, err
		}
		if ok && id.Kind == store.IdentityFixed && id.Address != "" {
			return id.Address, true, nil
		}
	}
	return "", false, nil
}
