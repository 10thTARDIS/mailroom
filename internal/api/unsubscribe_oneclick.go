// SPDX-License-Identifier: AGPL-3.0-only

package api

// Unsubscribe/check and Unsubscribe/send (#390, ADR-070): one-click unsubscribe,
// RFC 8058. Gated on capUnsubscribe, for a person only: never an API key.
//
// THE ONE REQUEST THIS SERVER MAKES TO AN ADDRESS OUT OF A MESSAGE BESIDES THE
// IMAGE PROXY. What makes it acceptable is in internal/unsubscribe: a signature
// proves the sender wrote the address, checked here, now, from the stored bytes;
// the request goes through internal/egress, which connects only to public
// addresses; and nothing is followed or retried.
//
// The address is never in an answer, an error or a log. The client gets the host.

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/mime"
	"mailroom/internal/store"
	"mailroom/internal/unsubscribe"
)

// Reasons beyond unsubscribe.Reason.
const (
	reasonUnsubAlreadySent = "alreadySent"
	reasonUnsubUnavailable = "unavailable"
)

// oneClickProveTimeout bounds the DNS lookups of the signature check.
const oneClickProveTimeout = 10 * time.Second

// oneClick is what WithOneClickUnsubscribe wires.
type oneClick struct {
	client unsubscribe.HTTPClient
	prover func() unsubscribe.Prover
}

// WithOneClickUnsubscribe wires one-click unsubscribe. client must be the
// guarded one (unsubscribe.NewClient); prover makes a DKIM verifier for one
// request, so no DNS answer outlives it. Without this every message reports
// "unavailable".
func WithOneClickUnsubscribe(client unsubscribe.HTTPClient, prover func() unsubscribe.Prover) Option {
	return func(a *API) { a.oneClick = &oneClick{client: client, prover: prover} }
}

type unsubscribeRequestView struct {
	ID      string `json:"id"`
	At      string `json:"at"`
	Outcome string `json:"outcome"`
}

func unsubscribeRequestOf(r *store.UnsubscribeRequest) *unsubscribeRequestView {
	if r == nil {
		return nil
	}
	return &unsubscribeRequestView{ID: r.ID.String(), At: jmapDate(r.CreatedAt), Outcome: r.Outcome}
}

type unsubscribeCheckArgs struct {
	AccountID string `json:"accountId"`
	EmailID   string `json:"emailId"`
}

type unsubscribeCheckResult struct {
	AccountID string  `json:"accountId"`
	EmailID   string  `json:"emailId"`
	OneClick  bool    `json:"oneClick"`
	Host      *string `json:"host"`
	// Signer is set when another domain than the sender's vouches for the address.
	Signer *string `json:"signer"`
	Reason *string `json:"reason"`
	// LastRequest is the newest request to this sender and host within a day.
	LastRequest *unsubscribeRequestView `json:"lastRequest"`
}

// unsubscribeMessage reads one of the caller's messages. A message Mailroom
// wrote for the user comes back with no bytes: there is nobody to unsubscribe from.
func (a *API) unsubscribeMessage(ctx context.Context, userID ulid.ULID, emailID string) (store.MessageAuthRef, []byte, *MethodError) {
	id, err := ulid.ParseStrict(emailID)
	if err != nil {
		return store.MessageAuthRef{}, nil, &MethodError{Type: errNotFound, Description: "no such message"}
	}
	var ref store.MessageAuthRef
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var e error
		if ref, e = tx.MessageAuthRefByID(ctx, id); errors.Is(e, store.ErrMessageNotFound) {
			return &MethodError{Type: errNotFound, Description: "no such message"}
		} else if e != nil {
			return &MethodError{Type: errServerFail, Description: e.Error()}
		}
		return nil
	}); mErr != nil {
		return ref, nil, mErr
	}
	if ref.LocallyAuthored {
		return ref, nil, nil
	}
	raw, err := a.raw.ReadRaw(ctx, userID, ref.ContentHash)
	if err != nil {
		return ref, nil, &MethodError{Type: errServerFail, Description: "the message could not be read"}
	}
	return ref, raw, nil
}

// unsubscribeCheck says whether one-click can be offered for a message. It uses
// no network: the signature itself is checked when the person presses.
func (a *API) unsubscribeCheck(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := sessionOnlyGuard(ctx, "Unsubscribe/check"); mErr != nil {
		return nil, mErr
	}
	var args unsubscribeCheckArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	out := unsubscribeCheckResult{AccountID: userID.String(), EmailID: args.EmailID}
	no := func(why string) (json.RawMessage, *MethodError) {
		out.Reason = &why
		return mustMarshal(out), nil
	}
	if a.oneClick == nil || a.raw == nil {
		return no(reasonUnsubUnavailable)
	}
	ref, raw, mErr := a.unsubscribeMessage(ctx, userID, args.EmailID)
	if mErr != nil {
		return nil, mErr
	}
	if raw == nil {
		return no(string(unsubscribe.ReasonNotOffered))
	}
	var authResults []string
	if msg, err := mime.ParseBytes(raw); err == nil {
		authResults = msg.Header.Values("Authentication-Results")
	}
	offer, why := unsubscribe.Look(raw, ref.FromAddress, authResults,
		store.TrustTime(ref.ReceivedAt, ref.ProviderDated), a.trustedAuthservIDs)
	if offer == nil {
		return no(string(why))
	}
	out.OneClick, out.Host = true, &offer.Host
	if offer.Signer != "" {
		out.Signer = &offer.Signer
	}
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		last, err := tx.RecentUnsubscribeRequest(ctx, ref.FromAddress, offer.Host)
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		out.LastRequest = unsubscribeRequestOf(last)
		return nil
	}); mErr != nil {
		return nil, mErr
	}
	return mustMarshal(out), nil
}

type unsubscribeSendArgs struct {
	AccountID string `json:"accountId"`
	EmailID   string `json:"emailId"`
	// Host is the host the person was asked about.
	Host string `json:"host"`
	// LastRequestID is the earlier request the person was told about, when they
	// ask to send again within a day.
	LastRequestID *string `json:"lastRequestId"`
}

type unsubscribeSendResult struct {
	AccountID string `json:"accountId"`
	EmailID   string `json:"emailId"`
	Sent      bool   `json:"sent"`
	// Reason is set when nothing was sent.
	Reason *string `json:"reason"`
	// Request is the one just sent, or for "alreadySent" the earlier one.
	Request *unsubscribeRequestView `json:"request"`
}

// unsubscribeSend sends the one request, after the person confirmed.
func (a *API) unsubscribeSend(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := sessionOnlyGuard(ctx, "Unsubscribe/send"); mErr != nil {
		return nil, mErr
	}
	var args unsubscribeSendArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	if args.Host == "" {
		return nil, &MethodError{Type: errInvalidArguments, Description: "host must be the one Unsubscribe/check returned"}
	}
	var known *ulid.ULID
	if args.LastRequestID != nil {
		k, err := ulid.ParseStrict(*args.LastRequestID)
		if err != nil {
			return nil, &MethodError{Type: errInvalidArguments, Description: "lastRequestId is not an id"}
		}
		known = &k
	}
	out := unsubscribeSendResult{AccountID: userID.String(), EmailID: args.EmailID}
	no := func(why string) (json.RawMessage, *MethodError) {
		out.Reason = &why
		return mustMarshal(out), nil
	}
	if a.oneClick == nil || a.raw == nil {
		return no(reasonUnsubUnavailable)
	}
	ref, raw, mErr := a.unsubscribeMessage(ctx, userID, args.EmailID)
	if mErr != nil {
		return nil, mErr
	}
	if raw == nil {
		return no(string(unsubscribe.ReasonNotOffered))
	}
	proveCtx, cancel := context.WithTimeout(ctx, oneClickProveTimeout)
	offer, why := unsubscribe.Prove(proveCtx, a.oneClick.prover(), raw, ref.FromAddress)
	cancel()
	if offer == nil {
		return no(string(why))
	}
	if offer.Host != args.Host {
		return nil, &MethodError{Type: errInvalidArguments, Description: "host is not the one this message names"}
	}

	// Recorded first, so a second press finds it, and outside any transaction
	// while a stranger's server is waited for.
	var req *store.UnsubscribeRequest
	repeat := false
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var err error
		req, err = tx.BeginUnsubscribeRequest(ctx, ref.ID, ref.FromAddress, offer.Host, known)
		if errors.Is(err, store.ErrUnsubscribeRepeat) {
			repeat = true
			return nil
		}
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		return nil
	}); mErr != nil {
		return nil, mErr
	}
	if repeat {
		out.Request = unsubscribeRequestOf(req)
		return no(reasonUnsubAlreadySent)
	}

	// From here the request is finished and recorded even if the person closes
	// the page: it can't be taken back, so its answer must not be lost.
	sendCtx := context.WithoutCancel(ctx)
	outcome, status := unsubscribe.Send(sendCtx, a.oneClick.client, offer)
	req.Outcome = string(outcome)
	if mErr := a.withUserTx(sendCtx, userID, func(tx *store.UserTx) *MethodError {
		if err := tx.FinishUnsubscribeRequest(sendCtx, req.ID, req.Outcome, status); err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		return nil
	}); mErr != nil {
		return nil, mErr
	}
	out.Sent, out.Request = true, unsubscribeRequestOf(req)
	return mustMarshal(out), nil
}
