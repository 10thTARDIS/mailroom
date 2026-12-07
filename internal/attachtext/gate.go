// SPDX-License-Identifier: AGPL-3.0-only

// Package attachtext extracts the text of Office and OpenDocument attachments
// for SEARCH, and owns the one gate sequence that stands in front of every
// extraction, whether it is a person asking for a preview or a background job
// (ADR-058 §6 and §9).
//
// # One gate, two callers
//
// Preview (internal/api, Blob/previewText) and the search worker used to be two
// places that each had to remember the same list, in the same order: decrypted
// part, re-scan of old mail, the quarantine gate, an extraction slot, the risky
// type check, then the extractor. A background job has no request to carry that
// list for it, so the list lives here once ([Gate.Run]) and both callers go
// through it. A check added here reaches both; a check one of them wants to skip
// has to say so in its request, in the open.
//
// # What search adds on top
//
// A worker has no user in front of it to notice a wrong answer, so it errs the
// other way from preview wherever the two differ: the part of an encrypted
// message is never offered (and never read: ADR-037 forbids indexing decrypted
// content); a held, flagged, risky or macro-enabled file is never opened; and a
// refusal is RECORDED against the attachment with its reason, so it is neither
// retried forever nor invisible.
package attachtext

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/attachrisk"
	"mailroom/internal/attachscan"
	"mailroom/internal/officetext"
	"mailroom/internal/store"
)

// The reasons the gates add to officetext's own (ADR-058 §7).
const (
	ReasonQuarantined = "quarantined"
	ReasonRisky       = "risky"
	ReasonUnavailable = "unavailable" // part of an encrypted message
	ReasonBusy        = "busy"
)

// Refusal is a document that was not read, and why: one of officetext's codes or
// one of the four above, with the sentence a person is shown.
type Refusal struct {
	Reason  string
	Message string
}

// ExtractFunc is officetext.Extract's shape, replaceable in tests so a gate test
// can prove the extractor was never called.
type ExtractFunc func(r io.ReaderAt, size int64, declaredType, filename string) (officetext.Result, error)

// Part is a part's bytes and its declared claims.
type Part struct {
	Data        []byte
	ContentType string
	Name        string
}

// ErrLoad wraps a failure to read the part's bytes. It says nothing about the
// document: a caller treats it as "not found" (preview) or "try again" (search).
var ErrLoad = errors.New("attachtext: the part could not be read")

// Rescanner re-scans the stale attachments of old mail before the gate reads the
// verdict (ADR-056). *rescan.OpenRescan satisfies it. It never fails a caller.
type Rescanner interface {
	BeforeServe(ctx context.Context, userID, messageID ulid.ULID, partPath string)
}

// ExtractSlots bounds how many extractions run at once, across previews AND the
// search worker, so a burst of either cannot hold more than a few documents'
// decoders in memory together (ADR-058 §3).
var ExtractSlots = make(chan struct{}, 4)

// AcquireSlot takes one extraction slot, waiting at most wait (and never past
// ctx). The release func must be called exactly once.
func AcquireSlot(ctx context.Context, wait time.Duration) (release func(), ok bool) {
	wctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	select {
	case ExtractSlots <- struct{}{}:
		return func() { <-ExtractSlots }, true
	case <-wctx.Done():
		return nil, false
	}
}

// Gate is the shared sequence. Zero values are usable except Store.
type Gate struct {
	Store *store.Store
	// Rescan is optional (nil = no re-scan, old mail is read under its stored verdict).
	Rescan Rescanner
	// Acquire takes an extraction slot. nil means a 10 s wait on ExtractSlots.
	Acquire func(ctx context.Context) (release func(), ok bool)
	// Extract is the extractor. nil means officetext.Extract.
	Extract ExtractFunc
	// Quarantine reads the stored verdict. nil means QuarantineGate over Store;
	// tests replace it to drive the gate with no database.
	Quarantine func(ctx context.Context, userID, messageID ulid.ULID, partPath string) (blocked bool, state string, err error)
}

// Request names one part.
type Request struct {
	UserID    ulid.ULID
	MessageID ulid.ULID // zero for an upload not yet attached to a message
	PartPath  string
	// Decrypted marks a part of the DECRYPTED entity of an encrypted message. It
	// is refused before anything else: its plaintext is re-derived on demand and
	// never stored (ADR-037), so it is neither available to read here nor ever to
	// be indexed.
	Decrypted bool
	// SlotHeld says the caller already holds an extraction slot (the search
	// worker takes one for a whole message, before reading the raw message), so
	// Run must not take a second one.
	SlotHeld bool
	// Load returns the part's bytes. It runs AFTER the slot is taken and after
	// every gate that does not need the bytes.
	Load func(ctx context.Context) (Part, error)
}

// Outcome is what the sequence came to: a Refusal, or a Result.
type Outcome struct {
	Refusal *Refusal
	Result  officetext.Result
}

// Run applies THE ORDER, which is the control (ADR-058 §6):
//
//  1. a part of an encrypted message is refused;
//  2. old mail is re-scanned (ADR-056);
//  3. the quarantine gate reads the verdict (ADR-027 §8): a held or unreadable
//     attachment is never extracted;
//  4. an extraction slot is taken, BEFORE the bytes are read;
//  5. the bytes are loaded, and the risky-type check (ADR-056) runs: a program,
//     script or disguised file is never opened by the extractor (a macro-enabled
//     document is left to the extractor, which refuses it with its own reason);
//  6. only then does officetext see the bytes, under its own bounds.
//
// The error is non-nil for a fault that says nothing about the document (the
// store or the blob store failed; ErrLoad wraps a failed Load), and nil
// otherwise, including when the document was refused.
func (g *Gate) Run(ctx context.Context, req Request) (Outcome, error) {
	refused := func(reason, message string) (Outcome, error) {
		return Outcome{Refusal: &Refusal{Reason: reason, Message: message}}, nil
	}

	if req.Decrypted {
		return refused(ReasonUnavailable, "Can't preview: this attachment is part of an encrypted message. Download it to open it.")
	}

	if g.Rescan != nil {
		g.Rescan.BeforeServe(ctx, req.UserID, req.MessageID, req.PartPath)
	}
	quarantine := g.Quarantine
	if quarantine == nil {
		quarantine = func(ctx context.Context, userID, messageID ulid.ULID, partPath string) (bool, string, error) {
			return QuarantineGate(ctx, g.Store, userID, messageID, partPath)
		}
	}
	blocked, state, err := quarantine(ctx, req.UserID, req.MessageID, req.PartPath)
	if err != nil {
		return Outcome{}, fmt.Errorf("attachtext: quarantine gate: %w", err)
	}
	if blocked {
		msg := "Can't preview: this attachment is held because it could not be checked. Release it to preview it."
		if state == "flagged" {
			msg = "Can't preview: this attachment is held because the scanner flagged it."
		}
		return refused(ReasonQuarantined, msg)
	}

	// THE SLOT IS TAKEN BEFORE THE PART IS READ. Reading the raw message and
	// decoding the part is the other big allocation, so waiting for a slot after it
	// would let any number of callers hold a decoded attachment while queueing.
	if !req.SlotHeld {
		acquire := g.Acquire
		if acquire == nil {
			acquire = func(ctx context.Context) (func(), bool) { return AcquireSlot(ctx, 10*time.Second) }
		}
		release, ok := acquire(ctx)
		if !ok {
			return refused(ReasonBusy, "Can't preview: Mailroom is busy previewing other documents; try again in a moment.")
		}
		defer release()
	}

	part, err := req.Load(ctx)
	if err != nil {
		return Outcome{}, fmt.Errorf("%w: %v", ErrLoad, err)
	}

	// A macro-enabled document is refused by the extractor with its own reason;
	// every other risky type is never opened at all.
	if rr := attachrisk.Classify(part.Name, part.ContentType, part.Data); rr.Risky && rr.Reason != attachrisk.MacroDocument {
		return refused(ReasonRisky, "Can't preview: this file looks like a program or is not what its name says it is.")
	}

	extract := g.Extract
	if extract == nil {
		extract = officetext.Extract
	}
	res, err := extract(bytes.NewReader(part.Data), int64(len(part.Data)), part.ContentType, part.Name)
	if err != nil {
		var refusal *officetext.Refusal
		if errors.As(err, &refusal) {
			return refused(string(refusal.Reason), refusal.Message())
		}
		return Outcome{}, fmt.Errorf("attachtext: extraction failed: %w", err)
	}
	return Outcome{Result: res}, nil
}

// QuarantineGate is THE enforcement point (ADR-027 §8): it reads the stored
// verdict, never the bytes, so it is cheap enough to sit in front of everything.
// found=false (no projected row for the path) does not block, exactly as for a
// download: a text body part has no row, and neither does an attachment of mail
// stored before the projection existed. internal/api's download route calls this
// too, so the preview, the download and the search worker cannot read the same
// verdict differently.
func QuarantineGate(ctx context.Context, st *store.Store, userID, messageID ulid.ULID, partPath string) (blocked bool, state string, err error) {
	if messageID.Compare(ulid.ULID{}) == 0 {
		// An uploaded blob the client has not attached to a message: nothing
		// has ever scanned it and no row describes it.
		return false, "", nil
	}
	var ps store.PartScanState
	var found bool
	err = st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var terr error
		ps, found, terr = tx.AttachmentScanState(ctx, messageID, partPath)
		return terr
	})
	if err != nil {
		return false, "", err
	}
	if !found {
		return false, "", nil
	}
	return attachscan.Blocked(ps.Status, ps.Released), ps.Status, nil
}
