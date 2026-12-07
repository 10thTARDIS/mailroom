// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/attachtext"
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

// The gate reasons, beside officetext's own. They are attachtext's, which owns
// the sequence (ADR-058 §9): the preview and the search worker share it.
const (
	previewQuarantined = attachtext.ReasonQuarantined
	previewRisky       = attachtext.ReasonRisky
	previewUnavailable = attachtext.ReasonUnavailable
	previewBusy        = attachtext.ReasonBusy
)

// officeSlotWait bounds how long a request waits for an extraction slot. The
// server sets no per-request deadline, so without this a wait ended only when the
// client went away.
var officeSlotWait = 10 * time.Second

// acquireOfficeSlot takes one extraction slot, waiting at most officeSlotWait (and
// never past ctx). The release func must be called exactly once.
func acquireOfficeSlot(ctx context.Context) (release func(), ok bool) {
	return attachtext.AcquireSlot(ctx, officeSlotWait)
}

// officeExtractSlots bounds how many extractions run at once, so a burst of
// previews cannot hold more than a few documents' decoders in memory together.
// It is the SAME channel the search worker takes its slots from (attachtext), so
// previews and background extraction share the cap of four rather than each
// having one.
var officeExtractSlots = attachtext.ExtractSlots

// extractFunc is officetext.Extract's shape; API.extractOffice can replace it so
// the quarantine test can prove the extractor was never called.
type extractFunc = attachtext.ExtractFunc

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

	// THE GATE SEQUENCE IS attachtext.Gate.Run, shared with the search worker:
	// decrypted part, re-scan, quarantine, slot, bytes, risky type, extractor. The
	// order is the control and lives in one place.
	gate := &attachtext.Gate{Store: a.store, Acquire: acquireOfficeSlot, Extract: a.extractOffice}
	if a.openRescan != nil {
		gate.Rescan = a.openRescan
	}
	out, err := gate.Run(ctx, attachtext.Request{
		UserID: userID, MessageID: messageID, PartPath: ref.part, Decrypted: ref.decrypted,
		Load: func(ctx context.Context) (attachtext.Part, error) {
			data, contentType, name, err := a.blobBytes(ctx, userID, ref)
			return attachtext.Part{Data: data, ContentType: contentType, Name: name}, err
		},
	})
	switch {
	case errors.Is(err, attachtext.ErrLoad):
		return nil, &MethodError{Type: errNotFound, Description: "no such blob"}
	case err != nil:
		return nil, &MethodError{Type: errServerFail, Description: "cannot resolve the blob"}
	case out.Refusal != nil:
		return refused(out.Refusal.Reason, out.Refusal.Message)
	}
	res := out.Result
	return result(map[string]any{
		"available":  true,
		"format":     string(res.Format),
		"text":       res.Text,
		"characters": res.Characters,
	}), nil
}
