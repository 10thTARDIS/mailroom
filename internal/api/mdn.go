// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/compose"
	"mailroom/internal/mdn"
	"mailroom/internal/mime"
	"mailroom/internal/store"
)

// READ RECEIPTS (RFC 8098 MDN, RFC 9007 JMAP MDN).
//
// Mailroom implements the standard capability urn:ietf:params:jmap:mdn: MDN/send
// and MDN/parse, exactly as RFC 9007 defines them, with ONE deliberate
// restriction on top.
//
//   - MDN/send is MANUAL ONLY. A receipt is a tracking signal, like a remote
//     image, so Mailroom never sends one on its own: this method is the only way
//     one leaves, it is session-only (an API key cannot call it, the same as
//     Email/replyToInvite), and a disposition naming automatic-action or
//     mdn-sent-automatically is refused outright. Opening a message calls
//     nothing here; a person pressing Send does.
//   - MDN/parse reads a stored message that is an MDN and says what it reports.
//
// Two Mailroom extensions ride on the Email object (urn:mailroom:compose):
// `receiptRequest`, an incoming message's request after RFC 8098's checks, and
// `receipts`, the answers that came back for a message the user sent. The
// request to send a receipt and the receipts themselves are never hidden from
// the user: the reader shows the first, the sent message shows the second.
const (
	// setMDNAlreadySent is RFC 9007 section 2.1's per-object error for an Email
	// that already carries $mdnsent.
	setMDNAlreadySent = "mdnAlreadySent"
	// keywordMDNSent is the keyword RFC 9007 names. Keywords are case-insensitive
	// (RFC 8621 section 4.1.1) and the IMAP flag is spelled $MDNSent, so it is
	// always compared folded.
	keywordMDNSent = "$mdnsent"
	// maxMDNPerCall bounds one MDN/send; each is a draft and a submission.
	maxMDNPerCall = 16
	// maxMDNText bounds a client-supplied subject or body.
	maxMDNText = 2000
)

// hasKeywordFold reports whether the keyword list holds name, ignoring case.
func hasKeywordFold(keywords []string, name string) bool {
	for _, k := range keywords {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

// receiptProblem is why a receipt request must not be offered or answered, or
// "" when it may be. It adds the facts about the STORED message (junk, trashed,
// already answered) to the checks mdn.DetectRequest made on the bytes.
func receiptProblem(ev store.EmailView, req mdn.Request, inJunkMailbox bool) string {
	switch {
	case req.Problem != "":
		return req.Problem
	case ev.LocallyAuthored:
		return "ownMessage"
	case inJunkMailbox || hasKeywordFold(ev.Keywords, store.KeywordJunk):
		return "junk"
	case ev.Trashed:
		return "trashed"
	case hasKeywordFold(ev.Keywords, keywordMDNSent):
		return "answered"
	}
	return ""
}

// receiptRequestObject renders Email.receiptRequest: null when the message asked
// for nothing (or is the user's own), else who asked and whether the request may
// be offered. A request that fails a check is still reported, with its problem,
// so a client can say so rather than saying nothing.
func receiptRequestObject(ev store.EmailView, body *emailBody, inJunkMailbox bool) any {
	if body == nil || !body.hasReceiptRequest || ev.LocallyAuthored {
		return nil
	}
	problem := receiptProblem(ev, body.receiptRequest, inJunkMailbox)
	return map[string]any{
		"address":    nilIfEmpty(body.receiptRequest.Address),
		"name":       nilIfEmpty(body.receiptRequest.Name),
		"answerable": problem == "",
		"problem":    nilIfEmpty(problem),
	}
}

// resolveJunkMailboxes reports, for the messages in the batch, which sit in a
// mailbox whose role is junk. One role lookup per distinct mailbox. Nil when the
// client did not ask for receiptRequest.
func (a *API) resolveJunkMailboxes(ctx context.Context, userID ulid.ULID, props map[string]bool,
	views map[ulid.ULID]store.EmailView) (map[ulid.ULID]bool, *MethodError) {
	if !props["receiptRequest"] {
		return nil, nil
	}
	out := map[ulid.ULID]bool{}
	mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		roles := map[ulid.ULID]bool{}
		for id, ev := range views {
			for _, mb := range ev.MailboxIDs {
				junk, seen := roles[mb]
				if !seen {
					role, found, err := tx.MailboxRole(ctx, mb)
					if err != nil {
						return &MethodError{Type: errServerFail, Description: err.Error()}
					}
					junk = found && role == "junk"
					roles[mb] = junk
				}
				if junk {
					out[id] = true
				}
			}
		}
		return nil
	})
	if mErr != nil {
		return nil, mErr
	}
	return out, nil
}

// resolveReceipts reads the receipts that came back for the sent messages in the
// batch, in one query. Nil when the client did not ask for `receipts`.
func (a *API) resolveReceipts(ctx context.Context, userID ulid.ULID, props map[string]bool,
	views map[ulid.ULID]store.EmailView) (map[ulid.ULID][]store.MDNEvent, *MethodError) {
	if !props["receipts"] {
		return nil, nil
	}
	ids := make([]ulid.ULID, 0, len(views))
	for id, ev := range views {
		if ev.LocallyAuthored {
			ids = append(ids, id)
		}
	}
	var out map[ulid.ULID][]store.MDNEvent
	mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var err error
		out, err = tx.MDNEventsForMessages(ctx, ids)
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		return nil
	})
	if mErr != nil {
		return nil, mErr
	}
	if out == nil {
		out = map[ulid.ULID][]store.MDNEvent{}
	}
	return out, nil
}

// receiptsObject renders Email.receipts: one entry per answer, newest first.
// Empty (never null) for a sent message nobody has answered, so a client that
// asked can tell "none yet" from "not asked".
func receiptsObject(events []store.MDNEvent) []map[string]any {
	out := make([]map[string]any, 0, len(events))
	for _, e := range events {
		o := map[string]any{
			"recipient": e.Recipient,
			// verified is whether the answer came from an authenticated
			// address the message was sent to. A receipt that is not verified
			// is somebody's CLAIM: a client must say so and never present it
			// as "read on ...".
			"verified":   e.Verified,
			"type":       e.Disposition,
			"actionMode": nilIfEmpty(e.ActionMode),
			"reportedAt": jmapDate(e.ReportedAt),
			"emailId":    nil,
			"blobId":     nil,
		}
		if e.MDNMessageID != nil {
			o["emailId"] = e.MDNMessageID.String()
		}
		if blob := mdnBlobID(e); blob != "" {
			o["blobId"] = blob
		}
		out = append(out, o)
	}
	return out
}

// mdnBlobID is the JMAP blob id of an MDN message: the hex of its content hash.
func mdnBlobID(e store.MDNEvent) string {
	if len(e.MDNContentHash) == 0 {
		return ""
	}
	return hex.EncodeToString(e.MDNContentHash)
}

// ---- MDN/send -------------------------------------------------------------

type mdnDispositionArg struct {
	ActionMode  string `json:"actionMode"`
	SendingMode string `json:"sendingMode"`
	Type        string `json:"type"`
}

type mdnCreate struct {
	ForEmailID             string            `json:"forEmailId"`
	Subject                *string           `json:"subject"`
	TextBody               *string           `json:"textBody"`
	ReportingUA            *string           `json:"reportingUA"`
	IncludeOriginalMessage bool              `json:"includeOriginalMessage"`
	Disposition            mdnDispositionArg `json:"disposition"`
	ExtensionFields        map[string]any    `json:"extensionFields"`
}

type mdnSendArgs struct {
	AccountID  string                     `json:"accountId"`
	IdentityID string                     `json:"identityId"`
	Send       map[string]json.RawMessage `json:"send"`
	// OnSuccessUpdateEmail maps a creation id (with its "#") to an Email/set
	// patch applied to the answered Email once its receipt is sent (RFC 9007).
	OnSuccessUpdateEmail map[string]json.RawMessage `json:"onSuccessUpdateEmail"`
}

// mdnSend answers one or more read-receipt requests, each only because the
// caller named it. See the file header for what it refuses.
func (a *API) mdnSend(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if a.composer == nil {
		return nil, &MethodError{Type: errServerFail,
			Description: "this server is not configured to send mail (no blob store or SMTP)"}
	}
	var args mdnSendArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	if len(args.Send) == 0 {
		return nil, &MethodError{Type: errInvalidArguments, Description: "send names no receipts"}
	}
	if len(args.Send) > maxMDNPerCall {
		return nil, &MethodError{Type: errRequestTooLarge,
			Description: "at most " + strconv.Itoa(maxMDNPerCall) + " receipts can be sent in one call"}
	}

	sent := map[string]any{}
	notSent := map[string]SetError{}
	updated := map[string]any{}
	notUpdated := map[string]SetError{}

	for cid, rawCreate := range args.Send {
		var c mdnCreate
		if err := json.Unmarshal(rawCreate, &c); err != nil {
			notSent[cid] = SetError{Type: setInvalidProps, Description: err.Error()}
			continue
		}
		emailID, serr := a.sendOneReceipt(ctx, userID, args.IdentityID, c)
		if serr != nil {
			notSent[cid] = *serr
			continue
		}
		sent[cid] = map[string]any{}
		if patch, ok := args.OnSuccessUpdateEmail["#"+cid]; ok {
			if uerr := a.applyReceiptPatch(ctx, userID, emailID, patch); uerr != nil {
				notUpdated[emailID.String()] = *uerr
			} else {
				updated[emailID.String()] = nil
			}
		}
	}
	res := map[string]any{
		"accountId":  userID.String(),
		"sent":       nilIfEmptyMap(sent),
		"notSent":    nilIfEmptySet(notSent),
		"updated":    nilIfEmptyMap(updated),
		"notUpdated": nilIfEmptySet(notUpdated),
	}
	return mustMarshal(res), nil
}

func nilIfEmptyMap(m map[string]any) any {
	if len(m) == 0 {
		return nil
	}
	return m
}

func nilIfEmptySet(m map[string]SetError) any {
	if len(m) == 0 {
		return nil
	}
	return m
}

// applyReceiptPatch applies an onSuccessUpdateEmail patch to the answered Email.
// It goes through the same parser and writer as Email/set, so it can change
// nothing Email/set could not.
func (a *API) applyReceiptPatch(ctx context.Context, userID, emailID ulid.ULID, patch json.RawMessage) *SetError {
	var serr *SetError
	mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		up, perr := parseEmailPatch(ctx, tx, patch)
		if perr != nil {
			serr = perr
			return nil
		}
		found, _, err := tx.ApplyEmailUpdate(ctx, emailID, up)
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		if !found {
			serr = &SetError{Type: setNotFound}
		}
		return nil
	})
	if mErr != nil {
		return &SetError{Type: "serverFail", Description: mErr.Description}
	}
	return serr
}

// sendOneReceipt sends one receipt in its own transaction, so a refusal of one
// leaves the others alone. It returns the answered Email's id.
func (a *API) sendOneReceipt(ctx context.Context, userID ulid.ULID, identityID string, c mdnCreate) (ulid.ULID, *SetError) {
	bad := func(why string, props ...string) (ulid.ULID, *SetError) {
		return ulid.ULID{}, &SetError{Type: setInvalidProps, Description: why, Properties: props}
	}
	emailID, err := ulid.Parse(c.ForEmailID)
	if err != nil {
		return ulid.ULID{}, &SetError{Type: setNotFound, Description: "forEmailId is not an Email id"}
	}

	// The disposition. Mailroom sends receipts manually only: the person pressed
	// Send, which is what manual-action and mdn-sent-manually say.
	d := c.Disposition
	if !strings.EqualFold(d.ActionMode, mdn.ActionManual) || !strings.EqualFold(d.SendingMode, mdn.SendingManual) {
		return bad("Mailroom sends read receipts only when a person asks it to: disposition must be "+
			"manual-action / mdn-sent-manually", "disposition")
	}
	typ := strings.ToLower(strings.TrimSpace(d.Type))
	if typ != "displayed" && typ != "deleted" && typ != "dispatched" && typ != "processed" {
		return bad("disposition.type must be displayed, deleted, dispatched or processed", "disposition/type")
	}
	if c.IncludeOriginalMessage {
		return bad("includeOriginalMessage is not supported", "includeOriginalMessage")
	}

	// 1. The message as stored. RLS makes another user's id indistinguishable
	//    from no id at all.
	var ev store.EmailView
	junkBox := false
	var identityAddr string
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		views, err := tx.GetEmails(ctx, []ulid.ULID{emailID})
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		if len(views) == 0 {
			return nil
		}
		ev = views[0]
		for _, mb := range ev.MailboxIDs {
			if role, found, rerr := tx.MailboxRole(ctx, mb); rerr == nil && found && role == "junk" {
				junkBox = true
			}
		}
		if identityID != "" {
			iid, perr := ulid.Parse(identityID)
			if perr != nil {
				return nil
			}
			ids, gerr := tx.GetIdentities(ctx, []ulid.ULID{iid})
			if gerr != nil {
				return &MethodError{Type: errServerFail, Description: gerr.Error()}
			}
			if len(ids) == 1 && ids[0].Kind == store.IdentityFixed {
				identityAddr = ids[0].Address
			}
		}
		return nil
	}); mErr != nil {
		return ulid.ULID{}, &SetError{Type: "serverFail", Description: mErr.Description}
	}
	if ev.ID == (ulid.ULID{}) {
		return ulid.ULID{}, &SetError{Type: setNotFound, Description: "no such email"}
	}
	if hasKeywordFold(ev.Keywords, keywordMDNSent) {
		return ulid.ULID{}, &SetError{Type: setMDNAlreadySent,
			Description: "a receipt has already been sent (or declined) for this message"}
	}

	// 2. Its bytes, read and parsed outside any transaction.
	raw, err := a.raw.ReadRaw(ctx, userID, ev.ContentHash)
	if err != nil {
		slog.ErrorContext(ctx, "cannot read a message to answer its receipt request",
			"message_id", emailID.String(), "err", err)
		return ulid.ULID{}, &SetError{Type: "serverFail", Description: "this message's contents could not be read"}
	}
	parsed, _ := mime.ParseBytes(raw)
	req, asked := mdn.DetectRequest(parsed)
	if !asked {
		return bad("this message did not ask for a read receipt", "forEmailId")
	}
	if problem := receiptProblem(ev, req, junkBox); problem != "" {
		return ulid.ULID{}, &SetError{Type: setForbidden, Description: receiptRefusal(problem), Properties: []string{"forEmailId"}}
	}

	// 3. Who answers: the identity the caller named, else the address the message
	//    was delivered to. SaveDraft and PlanSubmit re-validate the From of the
	//    bytes they build, so this only turns an unsendable answer into a clear
	//    sentence.
	from := identityAddr
	if from == "" {
		from = ev.DeliveredTo
	}
	if from == "" {
		return ulid.ULID{}, &SetError{Type: setForbiddenFrom,
			Description: "this message was not delivered to an address you can send from, so Mailroom cannot answer it for you"}
	}

	ua := "Mailroom"
	if c.ReportingUA != nil && strings.TrimSpace(*c.ReportingUA) != "" {
		ua = clip(*c.ReportingUA, 200)
	}
	report, err := mdn.BuildReport(mdn.BuildInput{
		ReportingUA:       ua,
		FinalRecipient:    from,
		OriginalRecipient: "",
		OriginalMessageID: ev.MessageIDHint,
		Type:              typ,
	})
	if err != nil {
		return bad("the message has no Message-ID to answer: " + err.Error())
	}
	subject := "Read: " + ev.Subject
	if c.Subject != nil && strings.TrimSpace(*c.Subject) != "" {
		subject = clip(*c.Subject, maxMDNText)
	}
	text := defaultReceiptText(typ, ev.Subject, from)
	if c.TextBody != nil && strings.TrimSpace(*c.TextBody) != "" {
		text = clip(*c.TextBody, maxMDNText)
	}
	// A receipt is deliberately NOT threaded onto the message it answers (no
	// In-Reply-To, no References): it would otherwise sit inside the
	// conversation as if it were a reply.
	draft := compose.DraftRequest{
		From:    compose.Address{Email: from},
		To:      []compose.Address{{Name: req.Name, Email: req.Address}},
		Subject: subject,
		Text:    text,
		Receipt: &compose.ReceiptPart{Report: report},
	}

	// 4. Draft, submit, mark answered: ONE transaction, so $mdnsent is never set
	//    for a send that was refused and a send is never scheduled without the
	//    mark that stops it being asked for again.
	var setErr *SetError
	mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		// Re-read inside the transaction: a second client may have answered it
		// since step 1.
		views, err := tx.GetEmails(ctx, []ulid.ULID{emailID})
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		if len(views) == 0 {
			setErr = &SetError{Type: setNotFound, Description: "no such email"}
			return nil
		}
		if hasKeywordFold(views[0].Keywords, keywordMDNSent) {
			setErr = &SetError{Type: setMDNAlreadySent,
				Description: "a receipt has already been sent (or declined) for this message"}
			return nil
		}
		res, err := a.composer.SaveDraft(ctx, tx, userID, draft)
		if err != nil {
			setErr = draftSetError(err)
			return nil
		}
		rawSub, _ := json.Marshal(map[string]any{"emailId": res.EmailID.String()})
		if _, _, _, se := a.createSubmissionAs(ctx, tx, userID, rawSub, true); se != nil {
			setErr = se
			return nil
		}
		if _, _, err := tx.ApplyEmailUpdate(ctx, emailID, store.EmailUpdate{AddKeywords: []string{keywordMDNSent}}); err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		return nil
	})
	if mErr != nil {
		return ulid.ULID{}, &SetError{Type: "serverFail", Description: mErr.Description}
	}
	if setErr != nil {
		return ulid.ULID{}, setErr
	}
	return emailID, nil
}

func receiptRefusal(problem string) string {
	switch problem {
	case "junk":
		return "Mailroom never answers a receipt request on junk mail."
	case "trashed":
		return "This message is in the trash, so Mailroom will not answer its receipt request."
	case "ownMessage":
		return "This is a message you sent; there is nothing to answer."
	case "answered":
		return "A receipt has already been sent (or declined) for this message."
	case mdn.ProblemReturnPath:
		return "The receipt would go to an address other than the one the message came from, so Mailroom will not offer it."
	case mdn.ProblemMultiple:
		return "The message asks for receipts to more than one address, so Mailroom will not offer it."
	case mdn.ProblemIsReport:
		return "Reports and delivery notices are never answered with a receipt."
	default:
		return "This message's receipt request cannot be answered."
	}
}

func defaultReceiptText(typ, subject, who string) string {
	switch typ {
	case "deleted":
		return "The message \"" + subject + "\" sent to " + who + " was deleted without being read.\n"
	case "dispatched":
		return "The message \"" + subject + "\" sent to " + who + " was sent on to someone else without being displayed.\n"
	case "processed":
		return "The message \"" + subject + "\" sent to " + who + " was processed without being displayed.\n"
	default:
		return "The message \"" + subject + "\" sent to " + who + " was displayed.\n\n" +
			"This receipt only says it was opened; it does not say it was read or understood.\n"
	}
}

func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// ---- MDN/parse ------------------------------------------------------------

// mdnParse reads stored messages that are MDNs and reports what each says
// (RFC 9007 section 2.2). It reads blobs the caller owns, and nothing more.
func (a *API) mdnParse(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string   `json:"accountId"`
		BlobIDs   []string `json:"blobIds"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	if len(args.BlobIDs) > maxMDNPerCall*4 {
		return nil, &MethodError{Type: errRequestTooLarge, Description: "too many blobIds in one call"}
	}
	parsedOut := map[string]any{}
	notParsable := []string{}
	notFound := []string{}

	for _, id := range args.BlobIDs {
		ref, err := parseBlobID(id)
		if err != nil || ref.part != "" || a.blobs == nil {
			notFound = append(notFound, id)
			continue
		}
		owned, _, isMessage, _, err := a.blobOwnedByUser(ctx, userID, ref.hash)
		if err != nil {
			return nil, &MethodError{Type: errServerFail, Description: "cannot resolve the blob"}
		}
		if !owned || !isMessage {
			notFound = append(notFound, id)
			continue
		}
		raw, _, _, err := a.blobBytes(ctx, userID, ref)
		if err != nil {
			notFound = append(notFound, id)
			continue
		}
		m, _ := mime.ParseBytes(raw)
		rep, ok := mdn.Parse(m)
		if !ok {
			notParsable = append(notParsable, id)
			continue
		}
		var forEmail any
		if rep.OriginalMessageID != "" {
			var mid *ulid.ULID
			if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
				var e error
				mid, e = tx.MessageByMessageID(ctx, rep.OriginalMessageID)
				if e != nil {
					return &MethodError{Type: errServerFail, Description: e.Error()}
				}
				return nil
			}); mErr != nil {
				return nil, mErr
			}
			if mid != nil {
				forEmail = mid.String()
			}
		}
		errs := any(nil)
		if len(rep.Errors) > 0 {
			errs = rep.Errors
		}
		parsedOut[id] = map[string]any{
			"forEmailId":  forEmail,
			"subject":     nilIfEmpty(m.Header.Subject()),
			"textBody":    nilIfEmpty(rep.Text),
			"reportingUA": nilIfEmpty(rep.ReportingUA),
			"disposition": map[string]any{
				"actionMode":  nilIfEmpty(rep.ActionMode),
				"sendingMode": nilIfEmpty(rep.SendingMode),
				"type":        nilIfEmpty(rep.Type),
			},
			"finalRecipient":         nilIfEmpty(rep.FinalRecipient),
			"originalMessageId":      nilIfEmpty(angled(rep.OriginalMessageID)),
			"originalRecipient":      nilIfEmpty(rep.OriginalRecipient),
			"error":                  errs,
			"includeOriginalMessage": false,
			"extensionFields":        map[string]any{},
		}
	}
	return mustMarshal(map[string]any{
		"accountId":   userID.String(),
		"parsed":      nilIfEmptyMap(parsedOut),
		"notParsable": nilIfEmptyStrings(notParsable),
		"notFound":    nilIfEmptyStrings(notFound),
	}), nil
}

func angled(id string) string {
	if id == "" {
		return ""
	}
	return "<" + id + ">"
}

func nilIfEmptyStrings(s []string) any {
	if len(s) == 0 {
		return nil
	}
	return s
}
