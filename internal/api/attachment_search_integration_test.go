// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

// Search inside Office and OpenDocument attachments, end to end against a real
// Postgres with RLS and a real encrypted blob store (ADR-058 §9): the worker reads
// the message through the blob store, passes the gates, seals the text into
// Postgres, the indexer reads it back through its own source and a bare-word search
// finds the message. The refusals are proven with a control beside each, so "the
// extractor was not called" cannot be a rig that never reaches it.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/attachtext"
	"mailroom/internal/search"
	"mailroom/internal/store"
)

type asRig struct {
	t       *testing.T
	h       *composeHarness
	f       apiFixture
	calls   atomic.Int32
	gate    *attachtext.Gate
	w       *attachtext.Worker
	ix      *search.Indexer
	content *search.BlobContent
	n       int
}

type blobRaw struct{ h *composeHarness }

func (b blobRaw) Raw(ctx context.Context, userID ulid.ULID, hash []byte) ([]byte, error) {
	dek, _, _ := fakeKeys{}.MailDEK(ctx, userID)
	var ch [32]byte
	copy(ch[:], hash)
	rc, err := b.h.blobs.Get(ctx, userID, dek, ch)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return io.ReadAll(rc)
}

func newASRig(t *testing.T, h *composeHarness, f apiFixture) *asRig {
	t.Helper()
	r := &asRig{t: t, h: h, f: f}
	dekFn := mailDEKFixedScheme
	rawDEK := func(ctx context.Context, u ulid.ULID) ([]byte, error) {
		dek, _, err := fakeKeys{}.MailDEK(ctx, u)
		return dek, err
	}
	r.gate = &attachtext.Gate{Store: h.api.store, Extract: countingExtract(&r.calls)}
	r.w = attachtext.NewWorker(h.api.store, blobRaw{h}, dekFn, r.gate, attachtext.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.content = search.NewBlobContent(h.blobs, rawDEK)
	ix, err := search.NewIndexer(t.TempDir(), search.MemoryFactory, search.NewStoreSource(h.api.store), r.content,
		search.WithAttachmentTexts(attachtext.NewIndexSource(h.api.store, dekFn, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	r.ix = ix
	return r
}

// seed stores raw as a new message. Every call gets its own bytes (a header no
// parser cares about), because the blob store is content-addressed and two
// messages with identical bytes would be one blob.
func (r *asRig) seed(raw []byte, scan map[string]string) ulid.ULID {
	r.t.Helper()
	r.n++
	raw = append([]byte(fmt.Sprintf("X-Seed: %d\r\n", r.n)), raw...)
	id := seedRawMessage(r.t, r.h, r.f, raw)
	seedAttachmentRows(r.t, r.h, r.f.UserID, id, raw, scan)
	return id
}

func (r *asRig) found(q string) []ulid.ULID {
	r.t.Helper()
	if _, err := r.ix.Sync(context.Background(), r.f.UserID); err != nil {
		r.t.Fatalf("index sync: %v", err)
	}
	res, err := r.ix.Search(context.Background(), r.f.UserID, search.Parse(q, search.ParseOptions{}))
	if err != nil {
		r.t.Fatalf("search %q: %v", q, err)
	}
	var out []ulid.ULID
	for _, h := range res.Hits {
		out = append(out, h.ID)
	}
	return out
}

func (r *asRig) state(msg ulid.ULID) (state, reason string, hash []byte) {
	r.t.Helper()
	var s, why *string
	if err := r.h.super.QueryRow(context.Background(),
		`SELECT text_state, text_reason, extracted_text_hash FROM app.attachments WHERE message_id=$1 AND part_path='2'`,
		msg.String()).Scan(&s, &why, &hash); err != nil {
		r.t.Fatal(err)
	}
	if s != nil {
		state = *s
	}
	if why != nil {
		reason = *why
	}
	return state, reason, hash
}

func (r *asRig) changeRows(msg ulid.ULID) int { return emailChangeRows(r.t, r.h, msg) }

func emailChangeRows(t *testing.T, h *composeHarness, msg ulid.ULID) int {
	t.Helper()
	var n int
	if err := h.super.QueryRow(context.Background(),
		`SELECT count(*) FROM app.change_log WHERE object_type='Email' AND object_id=$1`, msg.String()).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAttachmentTextIsExtractedStoredSealedAndFound(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	r := newASRig(t, h, a)
	raw := rawWithOffice(docxBytes(t, "The zeppelin budget is approved"), "plan.docx", docxMIME)
	msg := r.seed(raw, nil)

	if got := r.found("zeppelin"); len(got) != 0 {
		t.Fatalf("CONTROL FAILED: found %v before anything was extracted", got)
	}
	before := r.changeRows(msg)
	res, err := r.w.ExtractMessage(context.Background(), a.UserID, msg)
	if err != nil || res.Extracted != 1 {
		t.Fatalf("extract: %+v, %v", res, err)
	}
	state, _, hash := r.state(msg)
	want := sha256.Sum256([]byte("The zeppelin budget is approved"))
	if state != "extracted" || !bytes.Equal(hash, want[:]) {
		t.Errorf("state %q hash %x, want extracted and the SHA-256 of the text", state, hash)
	}
	if got := r.changeRows(msg) - before; got != 1 {
		t.Errorf("%d Email change rows appended with the text, want 1", got)
	}
	var sealed []byte
	if err := h.super.QueryRow(context.Background(), `SELECT sealed FROM app.attachment_text WHERE message_id=$1`, msg.String()).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("zeppelin")) {
		t.Error("the text is stored in the clear")
	}

	// The whole chain: the change row makes the indexer re-read the message, and
	// the words inside the file find it.
	for _, q := range []string{"zeppelin", "body:zeppelin", "attachment:zeppelin", `"zeppelin budget"`} {
		if got := r.found(q); len(got) != 1 || got[0] != msg {
			t.Errorf("%q found %v, want the message", q, got)
		}
	}

	// A flag change re-indexes the document; the text has to survive it.
	if _, err := h.super.Exec(context.Background(), `UPDATE app.messages SET is_seen = true WHERE id=$1`, msg.String()); err != nil {
		t.Fatal(err)
	}
	if err := h.api.store.UserTx(context.Background(), a.UserID, func(tx *store.UserTx) error {
		_, err := tx.AppendChange(context.Background(), store.ObjectEmail, msg, store.OpUpdated)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := r.found("zeppelin"); len(got) != 1 {
		t.Errorf("after an unrelated update the text is no longer searchable: %v", got)
	}

	// The progress the Settings line reads.
	st := call(t, h.api.attachmentSearchGetStatus, a.UserID, map[string]any{})
	if st["enabled"] != true || st["total"] != float64(1) || st["searched"] != float64(1) || st["extracted"] != float64(1) || st["pending"] != float64(0) {
		t.Errorf("status = %v", st)
	}
}

func TestHeldAndEncryptedAttachmentsAreNeverExtracted(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	r := newASRig(t, h, a)
	att := docxBytes(t, "held-and-secret-words")
	raw := rawWithOffice(att, "plan.docx", docxMIME)

	// CONTROL: the same bytes, clean, are extracted and the counter moved.
	ok := r.seed(raw, map[string]string{"2": "clean"})
	if _, err := r.w.ExtractMessage(context.Background(), a.UserID, ok); err != nil {
		t.Fatal(err)
	}
	if r.calls.Load() != 1 {
		t.Fatalf("CONTROL FAILED: extractor calls = %d, want 1", r.calls.Load())
	}

	for _, scan := range []string{"flagged", "unknown"} {
		msg := r.seed(raw, map[string]string{"2": scan})
		before := r.calls.Load()
		if _, err := r.w.ExtractMessage(context.Background(), a.UserID, msg); err != nil {
			t.Fatal(err)
		}
		if state, reason, _ := r.state(msg); state != "refused" || reason != "quarantined" {
			t.Errorf("%s: recorded %q/%q, want refused/quarantined", scan, state, reason)
		}
		if r.calls.Load() != before {
			t.Errorf("%s: the extractor ran on a held attachment", scan)
		}
	}

	// A program named .docx, and a macro-enabled claim: refused, never extracted.
	for _, c := range []struct{ name, ctype, reason string }{
		{"invoice.docx.exe", docxMIME, "risky"},
		{"macros.docm", "application/vnd.ms-word.document.macroEnabled.12", "macroEnabled"},
	} {
		msg := r.seed(rawWithOffice(att, c.name, c.ctype), nil)
		before := r.calls.Load()
		if _, err := r.w.ExtractMessage(context.Background(), a.UserID, msg); err != nil {
			t.Fatal(err)
		}
		if r.calls.Load() != before {
			t.Errorf("%s: the extractor ran", c.name)
		}
		if _, _, hash := r.state(msg); hash != nil {
			t.Errorf("%s: a text hash was written", c.name)
		}
	}

	// An encrypted message's parts are never read (ADR-037). The negative control:
	// the identical structure under multipart/mixed IS extracted.
	enc := strings.Replace(string(rawWithOffice(att, "plan.docx", docxMIME)),
		`multipart/mixed; boundary="bnd"`, `multipart/encrypted; protocol="application/pgp-encrypted"; boundary="bnd"`, 1)
	msg := r.seed([]byte(enc), nil)
	before := r.calls.Load()
	if _, err := r.w.ExtractMessage(context.Background(), a.UserID, msg); err != nil {
		t.Fatal(err)
	}
	if r.calls.Load() != before {
		t.Error("the extractor ran on a part of an encrypted message")
	}
	if state, reason, _ := r.state(msg); state != "refused" || reason != "unavailable" {
		t.Errorf("encrypted: recorded %q/%q, want refused/unavailable", state, reason)
	}
	for _, q := range []string{"held-and-secret-words"} {
		if got := r.found(q); len(got) != 1 || got[0] != ok {
			t.Errorf("%q found %v: only the clean copy may be searchable", q, got)
		}
	}
}

func TestSwitchingOffRemovesAttachmentTextFromTheIndexAndOnBringsItBack(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	r := newASRig(t, h, a)
	msg := r.seed(rawWithOffice(docxBytes(t, "zeppelin hangar"), "plan.docx", docxMIME), nil)
	ctx := context.Background()
	if _, err := r.w.ExtractMessage(ctx, a.UserID, msg); err != nil {
		t.Fatal(err)
	}
	if got := r.found("zeppelin"); len(got) != 1 {
		t.Fatalf("CONTROL FAILED: not searchable before switching off: %v", got)
	}

	set := func(on bool) {
		if err := h.api.store.UserTx(ctx, a.UserID, func(tx *store.UserTx) error {
			return tx.UpdateDeskPreferences(ctx, store.DeskPreferencesPatch{AttachmentSearchEnabled: &on})
		}); err != nil {
			t.Fatal(err)
		}
	}
	set(false)
	if got := r.found("zeppelin"); len(got) != 0 {
		t.Errorf("after switching off the words are still searchable: %v", got)
	}
	if got := r.found("quarterly OR report"); len(got) != 1 {
		t.Errorf("the message itself dropped out of the index: %v", got)
	}
	var n int
	if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.attachment_text WHERE user_id=$1`, a.UserID.String()).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d stored texts remain after switching off (%v)", n, err)
	}
	// While off, even a direct call extracts nothing.
	before := r.calls.Load()
	if _, err := r.w.ExtractMessage(ctx, a.UserID, msg); err != nil || r.calls.Load() != before {
		t.Errorf("extracted while off (calls %d -> %d, %v)", before, r.calls.Load(), err)
	}

	// On again: the backfill is queued, and running it brings the words back.
	set(true)
	var jobID string
	if err := h.super.QueryRow(ctx, `SELECT id FROM app.jobs WHERE user_id=$1 AND kind=$2 AND state='pending'`,
		a.UserID.String(), store.AttachmentBackfillJobKind).Scan(&jobID); err != nil {
		t.Fatalf("switching on queued no backfill: %v", err)
	}
	jid := store.NewULID()
	uid := a.UserID
	if err := r.w.HandleBackfill(ctx, store.Job{ID: jid, UserID: &uid, Kind: store.AttachmentBackfillJobKind}); err != nil {
		t.Fatal(err)
	}
	if got := r.found("zeppelin"); len(got) != 1 || got[0] != msg {
		t.Errorf("after switching on and one backfill tick: %v", got)
	}
	if _, _, hash := r.state(msg); hash == nil {
		t.Error("no text hash after the backfill")
	}
}

func TestOneUserCannotSeeOrTriggerAnothersAttachmentText(t *testing.T) {
	h := newComposeHarness(t)
	a, b := seedTwo(t, h.super)
	r := newASRig(t, h, a)
	msg := r.seed(rawWithOffice(docxBytes(t, "a-only-words"), "plan.docx", docxMIME), nil)
	ctx := context.Background()

	// B's worker is asked to extract A's message: it finds nothing pending under
	// B's identity, reads no blob, records nothing.
	rb := newASRig(t, h, b)
	res, err := rb.w.ExtractMessage(ctx, b.UserID, msg)
	if err != nil || res.Extracted+res.Refused+res.Transient != 0 || rb.calls.Load() != 0 {
		t.Fatalf("B triggered extraction of A's attachment: %+v %v calls=%d", res, err, rb.calls.Load())
	}
	if state, _, _ := r.state(msg); state != "" {
		t.Errorf("A's attachment was touched by B's request: %q", state)
	}
	// CONTROL: A's own request extracts.
	if res, err := r.w.ExtractMessage(ctx, a.UserID, msg); err != nil || res.Extracted != 1 {
		t.Fatalf("CONTROL FAILED: %+v %v", res, err)
	}
	// B's search and B's status see none of it.
	if got := rb.found("a-only-words"); len(got) != 0 {
		t.Errorf("B found A's attachment words: %v", got)
	}
	st := call(t, h.api.attachmentSearchGetStatus, b.UserID, map[string]any{})
	if st["total"] != float64(0) || st["extracted"] != float64(0) {
		t.Errorf("B's status counts A's attachments: %v", st)
	}
	// B's indexer source returns nothing for A's message even when asked by id.
	dekFn := mailDEKFixedScheme
	got, err := attachtext.NewIndexSource(h.api.store, dekFn, nil).Texts(ctx, b.UserID, []ulid.ULID{msg})
	if err != nil || len(got) != 0 {
		t.Errorf("B's text source returned A's text: %v %v", got, err)
	}
	if own, err := attachtext.NewIndexSource(h.api.store, dekFn, nil).Texts(ctx, a.UserID, []ulid.ULID{msg}); err != nil || !strings.Contains(own[msg], "a-only-words") {
		t.Errorf("CONTROL FAILED: A's own text source: %v %v", own, err)
	}
}

// Releasing a held attachment makes its words searchable: the refusal as held is
// cleared and the message queued in the release's transaction, and the job then
// extracts it. Controls: before the release it is refused and not found; with the
// setting off the release queues nothing.
func TestReleasingAHeldAttachmentMakesItSearchable(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	r := newASRig(t, h, a)
	ctx := context.Background()
	msg := r.seed(rawWithOffice(docxBytes(t, "released-zeppelin-words"), "plan.docx", docxMIME), map[string]string{"2": "flagged"})
	if _, err := r.w.ExtractMessage(ctx, a.UserID, msg); err != nil {
		t.Fatal(err)
	}
	if state, reason, _ := r.state(msg); state != "refused" || reason != "quarantined" {
		t.Fatalf("CONTROL FAILED: held attachment recorded %q/%q", state, reason)
	}
	if got := r.found("released-zeppelin-words"); len(got) != 0 {
		t.Fatalf("CONTROL FAILED: found while held: %v", got)
	}
	jobs := func() int {
		var n int
		if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.jobs WHERE user_id=$1 AND kind=$2 AND state='pending'`,
			a.UserID.String(), store.AttachmentExtractJobKind).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := jobs()
	release := func() {
		if err := h.api.store.UserTx(ctx, a.UserID, func(tx *store.UserTx) error {
			_, _, err := tx.ReleaseAttachment(ctx, msg, "2")
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	release()
	if state, _, _ := r.state(msg); state != "" {
		t.Errorf("after release the part is %q, want pending", state)
	}
	if jobs() != before+1 {
		t.Fatalf("release queued %d extract jobs, want 1", jobs()-before)
	}
	uid := a.UserID
	if err := r.w.HandleExtract(ctx, store.Job{UserID: &uid, Payload: []byte(`{"message_id":"` + msg.String() + `"}`)}); err != nil {
		t.Fatal(err)
	}
	if got := r.found("released-zeppelin-words"); len(got) != 1 || got[0] != msg {
		t.Errorf("after release and extraction: %v", got)
	}

	// Setting off: a release of another held attachment resets and queues nothing.
	off := false
	if err := h.api.store.UserTx(ctx, a.UserID, func(tx *store.UserTx) error {
		return tx.UpdateDeskPreferences(ctx, store.DeskPreferencesPatch{AttachmentSearchEnabled: &off})
	}); err != nil {
		t.Fatal(err)
	}
	msg2 := r.seed(rawWithOffice(docxBytes(t, "second-held-words"), "plan.docx", docxMIME), map[string]string{"2": "flagged"})
	before = jobs()
	if err := h.api.store.UserTx(ctx, a.UserID, func(tx *store.UserTx) error {
		_, _, err := tx.ReleaseAttachment(ctx, msg2, "2")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if jobs() != before {
		t.Error("a release queued extraction while the setting is off")
	}
}

// mailDEKFixedScheme is fakeKeys.MailDEK with the constant key-scheme id the real
// resolver returns (syncrunner.MailBlobSchemeV1): fakeKeys mints a fresh id on
// every call, and a sealed row's key id is meant to identify the scheme.
func mailDEKFixedScheme(ctx context.Context, u ulid.ULID) ([]byte, ulid.ULID, error) {
	dek, _, err := fakeKeys{}.MailDEK(ctx, u)
	return dek, ulid.MustParse("01ARZ3NDEKTSV4RRFFQ69G5FAV"), err
}
