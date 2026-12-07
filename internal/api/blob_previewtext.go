// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/attachrisk"
	"mailroom/internal/officetext"
)

// Blob/previewText: the TEXT of an Office or OpenDocument attachment, as data
// (ADR-058).
//
// It is a JMAP method rather than a route for the reason the plain-text preview
// does not use the inline route either: the answer is OUR output (text we built),
// not the attachment's bytes, so it needs no inline disposition, no frame and no
// sandbox header, and travels in a JSON response the client renders as text nodes.
// docs/hostile-content.md §2.4 still counts exactly two doors for the attachment's
// own bytes; this opens none.
//
// THE ORDER IS THE CONTROL. Everything that can refuse runs before the first byte
// of the attachment is parsed:
//
//  1. the account is the caller's, the blobId names a PART, and the blob is the
//     caller's own (blobOwnedByUser, in a UserTx, so RLS decides);
//  2. old mail is re-scanned (ADR-056), then the quarantine gate reads the
//     verdict (ADR-027 §8): a held or unreadable attachment is NEVER extracted;
//  3. the risky-type check (ADR-056): a program, script or disguised file is
//     never opened by the extractor;
//  4. only then does officetext see the bytes, under its own bounds.
//
// A refusal is a normal RESULT, not a method error: `available: false` with a
// reason code and a plain-English message. A method error is reserved for a
// request that is wrong (bad id, not yours) or a server that failed.
type previewTextArgs struct {
	AccountID string `json:"accountId"`
	BlobID    string `json:"blobId"`
}

// previewRefusal is why there is no text. Reason is one of officetext's codes or
// one of the three the gates add: quarantined, risky, unavailable.
type previewRefusal struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// The gate reasons, beside officetext's own.
const (
	previewQuarantined = "quarantined"
	previewRisky       = "risky"
	previewUnavailable = "unavailable"
	previewBusy        = "busy"
)

// officeSlotWait bounds how long a request waits for an extraction slot. The
// server sets no per-request deadline, so without this a wait ended only when the
// client went away.
var officeSlotWait = 10 * time.Second

// acquireOfficeSlot takes one extraction slot, waiting at most officeSlotWait (and
// never past ctx). The release func must be called exactly once.
func acquireOfficeSlot(ctx context.Context) (release func(), ok bool) {
	wctx, cancel := context.WithTimeout(ctx, officeSlotWait)
	defer cancel()
	select {
	case officeExtractSlots <- struct{}{}:
		return func() { <-officeExtractSlots }, true
	case <-wctx.Done():
		return nil, false
	}
}

// officeExtractSlots bounds how many extractions run at once, so a burst of
// previews cannot hold more than a few documents' decoders in memory together.
// A request waits for a slot only as long as its own context allows.
var officeExtractSlots = make(chan struct{}, 4)

// extractFunc is officetext.Extract's shape; API.extractOffice can replace it so
// the quarantine test can prove the extractor was never called.
type extractFunc func(r io.ReaderAt, size int64, declaredType, filename string) (officetext.Result, error)

func (a *API) blobPreviewText(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args previewTextArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	ref, err := parseBlobID(args.BlobID)
	if err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "blobId is not one this server issued"}
	}
	if ref.part == "" {
		return nil, &MethodError{Type: errInvalidArguments, Description: "blobId must name an attachment part"}
	}
	if a.blobs == nil {
		return nil, &MethodError{Type: errNotFound, Description: "no such blob"}
	}

	owned, _, _, messageID, err := a.blobOwnedByUser(ctx, userID, ref.hash)
	if err != nil {
		return nil, &MethodError{Type: errServerFail, Description: "cannot resolve the blob"}
	}
	if !owned {
		// Indistinguishable from a blob that does not exist.
		return nil, &MethodError{Type: errNotFound, Description: "no such blob"}
	}

	result := func(extra map[string]any) json.RawMessage {
		out := map[string]any{"accountId": userID.String(), "blobId": args.BlobID}
		for k, v := range extra {
			out[k] = v
		}
		return mustMarshal(out)
	}
	refused := func(reason, message string) (json.RawMessage, *MethodError) {
		return result(map[string]any{"available": false, "refusal": previewRefusal{Reason: reason, Message: message}}), nil
	}

	// A part of a decrypted message is re-derived and scanned on demand and has
	// no stored bytes to read here (ADR-037): not offered, with a reason.
	if ref.decrypted {
		return refused(previewUnavailable, "Can't preview: this attachment is part of an encrypted message. Download it to open it.")
	}

	if a.openRescan != nil {
		a.openRescan.BeforeServe(ctx, userID, messageID, ref.part)
	}
	blocked, state, err := a.quarantineGate(ctx, userID, messageID, ref.part)
	if err != nil {
		return nil, &MethodError{Type: errServerFail, Description: "cannot resolve the blob"}
	}
	if blocked {
		msg := "Can't preview: this attachment is held because it could not be checked. Release it to preview it."
		if state == "flagged" {
			msg = "Can't preview: this attachment is held because the scanner flagged it."
		}
		return refused(previewQuarantined, msg)
	}

	// THE SLOT IS TAKEN BEFORE THE PART IS READ. Reading the raw message and
	// decoding the part is the other big allocation, so waiting for a slot after it
	// would let any number of requests hold a decoded attachment while queueing.
	release, ok := acquireOfficeSlot(ctx)
	if !ok {
		return refused(previewBusy, "Can't preview: Mailroom is busy previewing other documents; try again in a moment.")
	}
	defer release()

	data, contentType, name, err := a.blobBytes(ctx, userID, ref)
	if err != nil {
		return nil, &MethodError{Type: errNotFound, Description: "no such blob"}
	}

	// A macro-enabled document is refused by the extractor with its own reason;
	// every other risky type is never opened at all.
	if rr := attachrisk.Classify(name, contentType, data); rr.Risky && rr.Reason != attachrisk.MacroDocument {
		return refused(previewRisky, "Can't preview: this file looks like a program or is not what its name says it is.")
	}

	extract := a.extractOffice
	if extract == nil {
		extract = officetext.Extract
	}
	res, err := extract(bytes.NewReader(data), int64(len(data)), contentType, name)
	if err != nil {
		var refusal *officetext.Refusal
		if errors.As(err, &refusal) {
			return refused(string(refusal.Reason), refusal.Message())
		}
		return nil, &MethodError{Type: errServerFail, Description: "extraction failed"}
	}
	return result(map[string]any{
		"available":  true,
		"format":     string(res.Format),
		"text":       res.Text,
		"characters": res.Characters,
	}), nil
}
