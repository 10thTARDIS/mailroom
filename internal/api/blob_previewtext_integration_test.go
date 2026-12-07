// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

// Integration tests for Blob/previewText (ADR-058) against a real Postgres with
// RLS and a real encrypted blob store.
//
// The two claims that matter are both about what the method does NOT do:
// it does not extract another user's attachment, and it does not extract a held
// one. Each is proven with a control that shows the same call succeeding for the
// legitimate case, so a refusal cannot be a broken fixture.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/officetext"
)

// docxBytes is a real minimal .docx.
func docxBytes(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	put := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	put("[Content_Types].xml", `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/></Types>`)
	put("word/document.xml", `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>`+text+`</w:t></w:r></w:p></w:body></w:document>`)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const docxMIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

// rawWithOffice is a message with a text body (part 1) and one attachment
// (part 2) of the given name and declared type.
func rawWithOffice(att []byte, name, ctype string) []byte {
	enc := base64.StdEncoding.EncodeToString(att)
	var wrapped strings.Builder
	for len(enc) > 76 {
		wrapped.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	wrapped.WriteString(enc + "\r\n")
	return []byte("From: Alice <alice@example.com>\r\n" +
		"To: You <you@example.com>\r\n" +
		"Subject: Report\r\n" +
		"Date: Mon, 6 Jan 2025 10:00:00 +0000\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"bnd\"\r\n\r\n" +
		"--bnd\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nSee attached.\r\n" +
		"--bnd\r\n" +
		fmt.Sprintf("Content-Type: %s; name=\"%s\"\r\n", ctype, name) +
		fmt.Sprintf("Content-Disposition: attachment; filename=\"%s\"\r\n", name) +
		"Content-Transfer-Encoding: base64\r\n\r\n" + wrapped.String() +
		"--bnd--\r\n")
}

// countingExtract wraps the real extractor and counts calls.
func countingExtract(n *atomic.Int32) extractFunc {
	return func(r io.ReaderAt, size int64, declaredType, filename string) (officetext.Result, error) {
		n.Add(1)
		return officetext.Extract(r, size, declaredType, filename)
	}
}

func decodeObject(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return out
}

func previewText(t *testing.T, h *composeHarness, as ulid.ULID, blobID string) (map[string]any, *MethodError) {
	t.Helper()
	raw, mErr := h.api.blobPreviewText(context.Background(), as, mustJSON(t, map[string]any{"blobId": blobID}))
	if mErr != nil {
		return nil, mErr
	}
	return decodeObject(t, raw), nil
}

func TestBlobPreviewTextReturnsTheDocumentsText(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	var calls atomic.Int32
	h.api.extractOffice = countingExtract(&calls)
	msgID := seedRawMessage(t, h, a, rawWithOffice(docxBytes(t, "Quarterly numbers"), "report.docx", docxMIME))
	_, byName := partBlobIDs(t, h, a, msgID)

	res, mErr := previewText(t, h, a.UserID, byName["report.docx"])
	if mErr != nil {
		t.Fatalf("method error: %+v", mErr)
	}
	if res["available"] != true || res["text"] != "Quarterly numbers" || res["format"] != "docx" {
		t.Fatalf("result = %v", res)
	}
	if calls.Load() != 1 {
		t.Errorf("extractor called %d times, want 1", calls.Load())
	}
	// A whole-message blobId is not a part.
	if _, mErr := previewText(t, h, a.UserID, strings.SplitN(byName["report.docx"], ".", 2)[0]); mErr == nil || mErr.Type != errInvalidArguments {
		t.Errorf("bare blobId: %+v, want invalidArguments", mErr)
	}
}

func TestBlobPreviewTextRefusesAnotherUsersBlob(t *testing.T) {
	h := newComposeHarness(t)
	a, b := seedTwo(t, h.super)
	var calls atomic.Int32
	h.api.extractOffice = countingExtract(&calls)
	msgID := seedRawMessage(t, h, a, rawWithOffice(docxBytes(t, "A's private figures"), "report.docx", docxMIME))
	_, byName := partBlobIDs(t, h, a, msgID)
	blobID := byName["report.docx"]

	// CONTROL: the owner can read it, so the refusal below is isolation and not a
	// fixture that never worked.
	if res, mErr := previewText(t, h, a.UserID, blobID); mErr != nil || res["available"] != true {
		t.Fatalf("CONTROL FAILED: the owner cannot extract their own attachment: %v %+v", res, mErr)
	}
	before := calls.Load()

	res, mErr := previewText(t, h, b.UserID, blobID)
	if mErr == nil || mErr.Type != errNotFound {
		t.Fatalf("B extracting A's blob: result %v, error %+v, want notFound", res, mErr)
	}
	if strings.Contains(fmt.Sprint(res, mErr), "private figures") {
		t.Errorf("the refusal leaked the document's text")
	}
	if calls.Load() != before {
		t.Errorf("the extractor ran for a user who does not own the blob")
	}
	// Naming another account is refused before anything else.
	if _, mErr := h.api.blobPreviewText(context.Background(), b.UserID,
		mustJSON(t, map[string]any{"accountId": a.UserID.String(), "blobId": blobID})); mErr == nil || mErr.Type != errAccountNotFound {
		t.Errorf("foreign accountId: %+v, want accountNotFound", mErr)
	}
}

func TestBlobPreviewTextNeverExtractsAHeldAttachment(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	var calls atomic.Int32
	h.api.extractOffice = countingExtract(&calls)
	raw := rawWithOffice(docxBytes(t, "held content"), "report.docx", docxMIME)
	msgID := seedRawMessage(t, h, a, raw)
	_, byName := partBlobIDs(t, h, a, msgID)
	blobID := byName["report.docx"]

	// CONTROL: clean (and with no verdict at all) extracts, with the extractor called.
	seedAttachmentRows(t, h, a.UserID, msgID, raw, map[string]string{"2": "clean"})
	if res, mErr := previewText(t, h, a.UserID, blobID); mErr != nil || res["available"] != true {
		t.Fatalf("CONTROL FAILED: a clean attachment did not extract: %v %+v", res, mErr)
	}
	if calls.Load() != 1 {
		t.Fatalf("CONTROL FAILED: extractor calls = %d", calls.Load())
	}

	for _, state := range []string{"flagged", "unknown"} {
		seedAttachmentRows(t, h, a.UserID, msgID, raw, map[string]string{"2": state})
		before := calls.Load()
		res, mErr := previewText(t, h, a.UserID, blobID)
		if mErr != nil {
			t.Fatalf("%s: method error %+v", state, mErr)
		}
		refusal, _ := res["refusal"].(map[string]any)
		if res["available"] != false || refusal["reason"] != "quarantined" {
			t.Errorf("%s: result = %v, want available=false reason=quarantined", state, res)
		}
		if _, leaked := res["text"]; leaked {
			t.Errorf("%s: the refusal carries text", state)
		}
		if calls.Load() != before {
			t.Errorf("%s: the extractor ran on a held attachment", state)
		}
	}
}

func TestBlobPreviewTextRefusalsAreResultsWithReasons(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	for _, c := range []struct {
		name, ctype, reason string
	}{
		{"macros.docm", "application/vnd.ms-word.document.macroEnabled.12", "macroEnabled"},
		{"old.doc", "application/msword", "legacyFormat"},
		{"liar.docx", docxMIME, "typeMismatch"}, // bytes below are not a package
		{"invoice.docx.exe", docxMIME, "risky"},
	} {
		att := docxBytes(t, "x")
		if c.reason == "typeMismatch" {
			att = []byte("plain text pretending to be a document")
		}
		msgID := seedRawMessage(t, h, a, rawWithOffice(att, c.name, c.ctype))
		_, byName := partBlobIDs(t, h, a, msgID)
		res, mErr := previewText(t, h, a.UserID, byName[c.name])
		if mErr != nil {
			t.Fatalf("%s: %+v", c.name, mErr)
		}
		refusal, _ := res["refusal"].(map[string]any)
		if res["available"] != false || refusal["reason"] != c.reason || !strings.HasPrefix(fmt.Sprint(refusal["message"]), "Can't preview") {
			t.Errorf("%s: result = %v, want reason %s", c.name, res, c.reason)
		}
	}
}

// With every extraction slot taken the method answers "busy" as a result (never
// waiting for ever), and it has not read or extracted anything: the slot is taken
// before the part is read.
func TestBlobPreviewTextWhenAllSlotsAreBusy(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	var calls atomic.Int32
	h.api.extractOffice = countingExtract(&calls)
	msgID := seedRawMessage(t, h, a, rawWithOffice(docxBytes(t, "busy test"), "report.docx", docxMIME))
	_, byName := partBlobIDs(t, h, a, msgID)

	oldWait := officeSlotWait
	officeSlotWait = 100 * time.Millisecond
	defer func() { officeSlotWait = oldWait }()
	var releases []func()
	for i := 0; i < cap(officeExtractSlots); i++ {
		rel, ok := acquireOfficeSlot(context.Background())
		if !ok {
			t.Fatal("could not take a slot")
		}
		releases = append(releases, rel)
	}
	res, mErr := previewText(t, h, a.UserID, byName["report.docx"])
	for _, r := range releases {
		r()
	}
	if mErr != nil {
		t.Fatalf("method error %+v", mErr)
	}
	refusal, _ := res["refusal"].(map[string]any)
	if res["available"] != false || refusal["reason"] != "busy" {
		t.Errorf("result = %v, want available=false reason=busy", res)
	}
	if calls.Load() != 0 {
		t.Errorf("the extractor ran while every slot was taken")
	}
	// Control: with the slots free the same call extracts.
	if res, mErr := previewText(t, h, a.UserID, byName["report.docx"]); mErr != nil || res["available"] != true {
		t.Errorf("CONTROL FAILED: %v %+v", res, mErr)
	}
}
