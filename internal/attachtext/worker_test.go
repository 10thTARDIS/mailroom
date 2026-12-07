// SPDX-License-Identifier: AGPL-3.0-only

package attachtext

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/jobs"
	"mailroom/internal/officetext"
	"mailroom/internal/store"
)

// ---- fixtures: real packages, real MIME, a fake ledger -----------------------

const (
	docxMIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	docmMIME = "application/vnd.ms-word.document.macroEnabled.12"
)

// docx builds a real .docx package. extra adds entries (a vbaProject.bin makes a
// macro-enabled package that still claims to be a plain .docx).
func docx(t testing.TB, text string, extra map[string]string) []byte {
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
	for n, b := range extra {
		put(n, b)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type attSpec struct {
	name, ctype string
	data        []byte
}

// message builds a multipart message with the given root type and attachments.
func message(root string, atts ...attSpec) []byte {
	var b strings.Builder
	b.WriteString("From: Alice <alice@example.com>\r\nTo: You <you@example.com>\r\nSubject: Report\r\nMIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: " + root + "; boundary=\"bnd\"\r\n\r\n")
	b.WriteString("--bnd\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nSee attached.\r\n")
	for _, a := range atts {
		enc := base64.StdEncoding.EncodeToString(a.data)
		b.WriteString("--bnd\r\n")
		fmt.Fprintf(&b, "Content-Type: %s; name=\"%s\"\r\n", a.ctype, a.name)
		fmt.Fprintf(&b, "Content-Disposition: attachment; filename=\"%s\"\r\n", a.name)
		b.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
		for len(enc) > 76 {
			b.WriteString(enc[:76] + "\r\n")
			enc = enc[76:]
		}
		b.WriteString(enc + "\r\n")
	}
	b.WriteString("--bnd--\r\n")
	return []byte(b.String())
}

// fakeLedger is an in-memory Ledger with the store's rules: only pending parts
// are offered, only an enabled user is read, a recorded state is final.
type fakeLedger struct {
	mu         sync.Mutex
	enabled    bool
	msgs       map[ulid.ULID]*fakeMsg
	recorded   []ulid.ULID // message ids in the order outcomes were written
	reschedule []time.Time
	changes    int // Email change rows the store would have appended
}

type fakeMsg struct {
	received time.Time
	hash     []byte
	parts    []*fakePart
}

type fakePart struct {
	store.TextPart
	state, reason string
	sealed        []byte
}

func newLedger() *fakeLedger { return &fakeLedger{enabled: true, msgs: map[ulid.ULID]*fakeMsg{}} }

func (l *fakeLedger) add(received time.Time, atts ...attSpec) ulid.ULID {
	id := store.NewULID()
	m := &fakeMsg{received: received, hash: []byte(id.String())}
	for _, a := range atts {
		m.parts = append(m.parts, &fakePart{TextPart: store.TextPart{
			AttachmentID: store.NewULID(), PartPath: fmt.Sprint(len(m.parts) + 2), Filename: a.name, ContentType: a.ctype}})
	}
	l.msgs[id] = m
	return id
}

func (l *fakeLedger) Pending(_ context.Context, _, id ulid.ULID) (bool, []store.TextPart, []byte, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	m, ok := l.msgs[id]
	if !ok {
		return l.enabled, nil, nil, false, nil
	}
	if !l.enabled {
		return false, nil, nil, true, nil
	}
	var out []store.TextPart
	for _, p := range m.parts {
		if p.state == "" {
			out = append(out, p.TextPart)
		}
	}
	return true, out, m.hash, true, nil
}

func (l *fakeLedger) NextMessages(_ context.Context, _ ulid.ULID, limit int) (bool, []ulid.ULID, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.enabled {
		return false, nil, nil
	}
	var ids []ulid.ULID
	for id, m := range l.msgs {
		for _, p := range m.parts {
			if p.state == "" {
				ids = append(ids, id)
				break
			}
		}
	}
	sort.Slice(ids, func(i, j int) bool { return l.msgs[ids[i]].received.After(l.msgs[ids[j]].received) })
	if len(ids) > limit {
		ids = ids[:limit]
	}
	return true, ids, nil
}

func (l *fakeLedger) Record(_ context.Context, _, id ulid.ULID, outcomes []store.TextOutcome) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.enabled {
		return false, nil
	}
	l.recorded = append(l.recorded, id)
	stored := false
	for _, o := range outcomes {
		for _, p := range l.msgs[id].parts {
			if p.AttachmentID != o.AttachmentID || p.state != "" {
				continue
			}
			switch {
			case o.State == store.TextExtracted:
				p.state, p.sealed = store.TextExtracted, o.Sealed
				stored = true
			case o.State == store.TextRefused:
				p.state, p.reason = store.TextRefused, o.Reason
			}
		}
	}
	if stored {
		l.changes++
	}
	return stored, nil
}

func (l *fakeLedger) Reschedule(_ context.Context, _ ulid.ULID, at time.Time, _ ulid.ULID) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reschedule = append(l.reschedule, at)
	return nil
}

func (l *fakeLedger) part(id ulid.ULID, i int) *fakePart { return l.msgs[id].parts[i] }

// rawByHash serves the raw message for a ledger hash.
type rawByHash struct {
	mu    sync.Mutex
	raws  map[string][]byte
	err   error
	reads int
}

func (r *rawByHash) Raw(_ context.Context, _ ulid.ULID, hash []byte) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads++
	if r.err != nil {
		return nil, r.err
	}
	return r.raws[string(hash)], nil
}

type rig struct {
	t       *testing.T
	led     *fakeLedger
	raw     *rawByHash
	w       *Worker
	calls   int
	user    ulid.ULID
	blocked map[string]string // part path -> state ("unknown"/"flagged")
	gate    *Gate
}

func newRig(t *testing.T, cfg Config) *rig {
	t.Helper()
	r := &rig{t: t, led: newLedger(), raw: &rawByHash{raws: map[string][]byte{}}, user: store.NewULID(), blocked: map[string]string{}}
	gate := &Gate{
		Quarantine: func(_ context.Context, _, _ ulid.ULID, part string) (bool, string, error) {
			s, ok := r.blocked[part]
			return ok, s, nil
		},
		Extract: func(rd io.ReaderAt, size int64, ct, name string) (officetext.Result, error) {
			r.calls++
			return officetext.Extract(rd, size, ct, name)
		},
	}
	r.gate = gate
	dek := bytes.Repeat([]byte{7}, 32)
	r.w = NewWorkerWithLedger(r.led, r.raw, func(context.Context, ulid.ULID) ([]byte, ulid.ULID, error) {
		return append([]byte(nil), dek...), testScheme, nil
	},
		gate, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return r
}

// put registers a message and its raw bytes.
func (r *rig) put(received time.Time, root string, atts ...attSpec) ulid.ULID {
	id := r.led.add(received, atts...)
	r.raw.raws[string(r.led.msgs[id].hash)] = message(root, atts...)
	return id
}

func (r *rig) opened(id ulid.ULID, i int) string {
	r.t.Helper()
	p := r.led.part(id, i)
	text, err := Open(KeyForScheme(bytes.Repeat([]byte{7}, 32), testScheme), r.user, p.AttachmentID, p.sealed)
	if err != nil {
		r.t.Fatalf("open stored text: %v", err)
	}
	return text
}

var testScheme = ulid.MustParse("01ARZ3NDEKTSV4RRFFQ69G5FAV")

var t0 = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// ---- the gate sequence -------------------------------------------------------

// A held, flagged, risky, macro or encrypted attachment is NEVER handed to the
// extractor, counted with a stub that wraps the real one. The positive control
// (the clean .docx beside them) proves the counter can move: without it, "0 calls"
// could be a rig that never reaches the extractor at all.
func TestGateNeverExtractsWhatItMustNot(t *testing.T) {
	good := docx(t, "quarterly-forecast", nil)
	macro := docx(t, "macro-body", map[string]string{"word/vbaProject.bin": "x"})
	exe := append([]byte("\x7fELF\x02\x01\x01\x00"), make([]byte, 200)...)

	cases := []struct {
		name       string
		root       string
		att        attSpec
		block      string // quarantine state for the part
		wantState  string
		wantReason string
		wantCalls  int
	}{
		{"CONTROL clean docx", "multipart/mixed", attSpec{"a.docx", docxMIME, good}, "", store.TextExtracted, "", 1},
		{"held (unknown)", "multipart/mixed", attSpec{"a.docx", docxMIME, good}, "unknown", store.TextRefused, ReasonQuarantined, 0},
		{"held (flagged)", "multipart/mixed", attSpec{"a.docx", docxMIME, good}, "flagged", store.TextRefused, ReasonQuarantined, 0},
		{"risky: a program named .docx", "multipart/mixed", attSpec{"a.docx", docxMIME, exe}, "", store.TextRefused, ReasonRisky, 0},
		{"macro-enabled by its claims (.docm)", "multipart/mixed", attSpec{"a.docm", docmMIME, macro}, "", store.TextRefused, string(officetext.ReasonMacroEnabled), 0},
		{"macro found in a package that claims .docx", "multipart/mixed", attSpec{"a.docx", docxMIME, macro}, "", store.TextRefused, string(officetext.ReasonMacroEnabled), 1},
		{"part of an encrypted message", "multipart/encrypted; protocol=\"application/pgp-encrypted\"", attSpec{"a.docx", docxMIME, good}, "", store.TextRefused, ReasonUnavailable, 0},
		{"legacy .doc by its claims", "multipart/mixed", attSpec{"a.doc", "application/msword", good}, "", store.TextRefused, string(officetext.ReasonLegacyFormat), 0},
		{"a PDF the pre-filter let through", "multipart/mixed", attSpec{"a.docx.pdf", "application/pdf", good}, "", store.TextRefused, string(officetext.ReasonUnsupported), 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, Config{})
			id := r.put(t0, tc.root, tc.att)
			if tc.block != "" {
				r.blocked["2"] = tc.block
			}
			res, err := r.w.ExtractMessage(context.Background(), r.user, id)
			if err != nil {
				t.Fatalf("ExtractMessage: %v", err)
			}
			p := r.led.part(id, 0)
			if p.state != tc.wantState || p.reason != tc.wantReason {
				t.Errorf("recorded %q/%q, want %q/%q (result %+v)", p.state, p.reason, tc.wantState, tc.wantReason, res)
			}
			if r.calls != tc.wantCalls {
				t.Errorf("the extractor was called %d times, want %d", r.calls, tc.wantCalls)
			}
			if tc.wantState == store.TextExtracted {
				if got := r.opened(id, 0); !strings.Contains(got, "quarterly-forecast") {
					t.Errorf("stored text %q lacks the document's words", got)
				}
				if r.led.changes != 1 {
					t.Errorf("a stored text must be announced with one change row, saw %d", r.led.changes)
				}
			} else {
				if r.led.changes != 0 || p.sealed != nil {
					t.Errorf("a refusal stored text or announced a change (changes=%d)", r.led.changes)
				}
			}
		})
	}
}

// The gate order is the control: a part that is both held and a program is
// refused as held, and the bytes are never read for it. Reading is observable:
// the raw message is read once per VISIT, after the claims pass.
func TestGateRunOrder(t *testing.T) {
	var order []string
	g := &Gate{
		Rescan: rescannerFunc(func() { order = append(order, "rescan") }),
		Quarantine: func(context.Context, ulid.ULID, ulid.ULID, string) (bool, string, error) {
			order = append(order, "quarantine")
			return false, "", nil
		},
		Acquire: func(context.Context) (func(), bool) { order = append(order, "slot"); return func() {}, true },
		Extract: func(rd io.ReaderAt, size int64, ct, name string) (officetext.Result, error) {
			order = append(order, "extract")
			return officetext.Extract(rd, size, ct, name)
		},
	}
	_, err := g.Run(context.Background(), Request{
		UserID: store.NewULID(), MessageID: store.NewULID(), PartPath: "2",
		Load: func(context.Context) (Part, error) {
			order = append(order, "load")
			return Part{Data: docx(t, "x", nil), ContentType: docxMIME, Name: "a.docx"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(order, ","), "rescan,quarantine,slot,load,extract"; got != want {
		t.Errorf("gate order = %s, want %s", got, want)
	}
}

type rescannerFunc func()

func (f rescannerFunc) BeforeServe(context.Context, ulid.ULID, ulid.ULID, string) { f() }

// A gate that is asked about a decrypted part answers before it does anything.
func TestDecryptedPartIsRefusedFirst(t *testing.T) {
	touched := false
	g := &Gate{
		Rescan: rescannerFunc(func() { touched = true }),
		Quarantine: func(context.Context, ulid.ULID, ulid.ULID, string) (bool, string, error) {
			touched = true
			return false, "", nil
		},
		Acquire: func(context.Context) (func(), bool) { touched = true; return func() {}, true },
	}
	out, err := g.Run(context.Background(), Request{Decrypted: true, Load: func(context.Context) (Part, error) { touched = true; return Part{}, nil }})
	if err != nil || out.Refusal == nil || out.Refusal.Reason != ReasonUnavailable {
		t.Fatalf("got %+v, %v; want an unavailable refusal", out, err)
	}
	if touched {
		t.Error("a decrypted part reached a later gate")
	}
}

// ---- the setting, the backfill, refusals -------------------------------------

func TestSettingOffExtractsNothing(t *testing.T) {
	r := newRig(t, Config{})
	id := r.put(t0, "multipart/mixed", attSpec{"a.docx", docxMIME, docx(t, "words", nil)})
	r.led.enabled = false
	if _, err := r.w.ExtractMessage(context.Background(), r.user, id); err != nil {
		t.Fatal(err)
	}
	if err := r.w.HandleBackfill(context.Background(), store.Job{ID: store.NewULID(), UserID: &r.user}); err != nil {
		t.Fatal(err)
	}
	if r.calls != 0 || r.raw.reads != 0 || len(r.led.recorded) != 0 || len(r.led.reschedule) != 0 {
		t.Errorf("switched off, yet calls=%d reads=%d recorded=%d rescheduled=%d", r.calls, r.raw.reads, len(r.led.recorded), len(r.led.reschedule))
	}
	// CONTROL: the same rig with the switch on does the work.
	r.led.enabled = true
	if _, err := r.w.ExtractMessage(context.Background(), r.user, id); err != nil || r.calls != 1 {
		t.Fatalf("CONTROL FAILED: switched on, calls=%d err=%v", r.calls, err)
	}
}

// Newest first, PerMinute messages a tick, a reschedule one Interval later, and
// the chain ends by itself when nothing is left.
func TestBackfillOrderAndRate(t *testing.T) {
	r := newRig(t, Config{PerMinute: 4, Interval: time.Minute})
	now := t0
	r.w.cfg.Now = func() time.Time { return now }
	ids := make([]ulid.ULID, 10)
	for i := range ids { // i is the age rank: 0 is the OLDEST
		ids[i] = r.put(t0.Add(time.Duration(i)*time.Hour), "multipart/mixed",
			attSpec{"a.docx", docxMIME, docx(t, fmt.Sprintf("doc-%02d", i), nil)})
	}
	job := store.Job{ID: store.NewULID(), UserID: &r.user}

	var visited []int
	tick := func() {
		now = now.Add(DefaultGlobalGap + time.Second) // ticks are a gap apart, as the process-wide spacing requires
		before := len(r.led.recorded)
		if err := r.w.HandleBackfill(context.Background(), job); err != nil {
			t.Fatal(err)
		}
		for _, id := range r.led.recorded[before:] {
			for i, x := range ids {
				if x == id {
					visited = append(visited, i)
				}
			}
		}
	}
	tick()
	if want := []int{9, 8, 7, 6}; fmt.Sprint(visited) != fmt.Sprint(want) {
		t.Fatalf("first tick visited %v, want the newest four %v in order", visited, want)
	}
	if len(r.led.reschedule) != 1 || !r.led.reschedule[0].Equal(now.Add(time.Minute)) {
		t.Fatalf("rescheduled %v, want one tick a minute away", r.led.reschedule)
	}
	tick()
	tick() // 2 left
	if want := []int{9, 8, 7, 6, 5, 4, 3, 2, 1, 0}; fmt.Sprint(visited) != fmt.Sprint(want) {
		t.Fatalf("visited %v, want strictly newest to oldest %v", visited, want)
	}
	n := len(r.led.reschedule)
	tick() // nothing left
	if len(r.led.reschedule) != n {
		t.Error("an empty tick scheduled another: the chain never ends")
	}
}

// The tick stops early when its time budget is spent, but always does one message.
func TestBackfillTickBudget(t *testing.T) {
	r := newRig(t, Config{PerMinute: 10, TickBudget: 10 * time.Second})
	clock := t0
	r.w.cfg.Now = func() time.Time { clock = clock.Add(6 * time.Second); return clock }
	for i := 0; i < 6; i++ {
		r.put(t0.Add(time.Duration(i)*time.Hour), "multipart/mixed", attSpec{"a.docx", docxMIME, docx(t, "w", nil)})
	}
	if err := r.w.HandleBackfill(context.Background(), store.Job{ID: store.NewULID(), UserID: &r.user}); err != nil {
		t.Fatal(err)
	}
	if got := len(r.led.recorded); got < 1 || got >= 6 {
		t.Errorf("visited %d messages; the budget should stop the tick early but not before the first", got)
	}
}

// A refusal is recorded with its reason and the file is not read again.
func TestRefusalRecordedAndNotRetried(t *testing.T) {
	r := newRig(t, Config{})
	id := r.put(t0, "multipart/mixed", attSpec{"broken.docx", docxMIME, []byte("PK\x03\x04 not really a zip")})
	if _, err := r.w.ExtractMessage(context.Background(), r.user, id); err != nil {
		t.Fatal(err)
	}
	p := r.led.part(id, 0)
	if p.state != store.TextRefused || p.reason != string(officetext.ReasonMalformed) {
		t.Fatalf("recorded %q/%q, want refused/malformed", p.state, p.reason)
	}
	calls, reads := r.calls, r.raw.reads
	for i := 0; i < 3; i++ {
		if _, err := r.w.ExtractMessage(context.Background(), r.user, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.w.HandleBackfill(context.Background(), store.Job{ID: store.NewULID(), UserID: &r.user}); err != nil {
		t.Fatal(err)
	}
	if r.calls != calls || r.raw.reads != reads {
		t.Errorf("a recorded refusal was retried: extractor %d->%d, reads %d->%d", calls, r.calls, reads, r.raw.reads)
	}
}

// A fault that says nothing about the document is not a verdict on it: the part
// stays pending, the error comes back so the dispatcher backs off, and no text or
// change row is written.
func TestTransientFaultIsNotARefusal(t *testing.T) {
	r := newRig(t, Config{})
	id := r.put(t0, "multipart/mixed", attSpec{"a.docx", docxMIME, docx(t, "w", nil)})
	r.raw.err = errors.New("blob store down")
	res, err := r.w.ExtractMessage(context.Background(), r.user, id)
	if err == nil || res.Transient != 1 {
		t.Fatalf("got %+v, %v; want a transient fault reported as an error", res, err)
	}
	if p := r.led.part(id, 0); p.state != "" || r.led.changes != 0 {
		t.Errorf("a transient fault left state %q (changes %d)", p.state, r.led.changes)
	}
	r.raw.err = nil
	if _, err := r.w.ExtractMessage(context.Background(), r.user, id); err != nil || r.led.part(id, 0).state != store.TextExtracted {
		t.Fatalf("the part was not read once the fault cleared (err %v)", err)
	}
}

// The extraction slots are shared and bounded: with all four held, the worker
// gives the message back without recording anything against it.
func TestNoSlotRecordsNothing(t *testing.T) {
	r := newRig(t, Config{SlotWait: 30 * time.Millisecond})
	id := r.put(t0, "multipart/mixed", attSpec{"a.docx", docxMIME, docx(t, "w", nil)})
	var rel []func()
	for i := 0; i < cap(ExtractSlots); i++ {
		f, ok := AcquireSlot(context.Background(), time.Second)
		if !ok {
			t.Fatal("could not take a slot to fill the pool")
		}
		rel = append(rel, f)
	}
	_, err := r.w.ExtractMessage(context.Background(), r.user, id)
	for _, f := range rel {
		f()
	}
	if !errors.Is(err, ErrNoSlot) {
		t.Fatalf("got %v, want ErrNoSlot", err)
	}
	if r.led.part(id, 0).state != "" || r.raw.reads != 0 {
		t.Errorf("busy slots cost the message something: state %q, reads %d", r.led.part(id, 0).state, r.raw.reads)
	}
	if len(ExtractSlots) != 0 {
		t.Errorf("%d slots leaked", len(ExtractSlots))
	}
}

// ---- sealed storage ----------------------------------------------------------

func TestSealOpenBindsUserAndAttachment(t *testing.T) {
	dek := bytes.Repeat([]byte{9}, 32)
	u, a := store.NewULID(), store.NewULID()
	keyFor := KeyForScheme(dek, testScheme)
	text := strings.Repeat("quarterly figures é 数据 ", 5000)
	sealed, err := Seal(dek, testScheme, u, a, text)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("quarterly")) {
		t.Error("the stored form contains the plaintext")
	}
	if len(sealed) > len(text)/2 {
		t.Errorf("sealed %d bytes for %d of text: it is not being compressed", len(sealed), len(text))
	}
	if id, err := crypto.KeyID(sealed); err != nil || !bytes.Equal(id, testScheme[:]) {
		t.Errorf("the envelope's key id is %x (%v), want the mail key scheme", id, err)
	}
	got, err := Open(keyFor, u, a, sealed)
	if err != nil || got != text {
		t.Fatalf("round trip failed: %v", err)
	}
	if _, err := Open(KeyForScheme(dek, store.NewULID()), u, a, sealed); err == nil {
		t.Error("a row sealed under one key scheme opened under another")
	}
	if _, err := Open(keyFor, u, store.NewULID(), sealed); err == nil {
		t.Error("another attachment's id opened it")
	}
	if _, err := Open(keyFor, store.NewULID(), a, sealed); err == nil {
		t.Error("another user's id opened it")
	}
	if _, err := Open(KeyForScheme(bytes.Repeat([]byte{1}, 32), testScheme), u, a, sealed); err == nil {
		t.Error("another key opened it")
	}
	tampered := append([]byte(nil), sealed...)
	tampered[len(tampered)-1] ^= 1
	if _, err := Open(keyFor, u, a, tampered); err == nil {
		t.Error("a tampered row opened")
	}
	if h := Hash("abc"); len(h) != 32 || fmt.Sprintf("%x", h)[:8] != "ba7816bf" {
		t.Errorf("Hash is not SHA-256 of the text: %x", h)
	}
}

// ---- the report's classification ---------------------------------------------

func TestStatusClassifiesByClaimsAndCountsPerState(t *testing.T) {
	c := store.TextCensus{Enabled: true, PendingMessages: 25, BackfillQueued: true, Rows: []store.TextCensusRow{
		{ContentType: docxMIME, Ext: "docx", State: store.TextExtracted, N: 7},
		{ContentType: docxMIME, Ext: "docx", State: store.TextRefused, Reason: "quarantined", N: 2},
		{ContentType: docxMIME, Ext: "docx", N: 11},
		{ContentType: "application/octet-stream", Ext: "xlsx", State: store.TextFailed, Reason: "readError", N: 1},
		{ContentType: docmMIME, Ext: "docm", State: store.TextRefused, Reason: "macroEnabled", N: 3},
		{ContentType: "application/pdf", Ext: "pdf", N: 99}, // pre-filter over-inclusion: not counted
	}}
	s := statusFrom(c, 10)
	if s.Candidates != 24 || s.Extracted != 7 || s.Refused != 5 || s.Failed != 1 || s.Pending != 11 || s.Searched != 13 {
		t.Errorf("totals wrong: %+v", s)
	}
	if s.RefusedByReason["quarantined"] != 2 || s.RefusedByReason["macroEnabled"] != 3 {
		t.Errorf("refused by reason wrong: %v", s.RefusedByReason)
	}
	got := map[string]int64{}
	for _, f := range s.ByFormat {
		got[f.Format] = f.Eligible
	}
	if got["docx"] != 20 || got["xlsx"] != 1 || got["macro-enabled"] != 3 || len(got) != 3 {
		t.Errorf("formats wrong: %v", got)
	}
	if s.EstimatedMinutes != 3 { // 25 messages at 10 a minute
		t.Errorf("estimate %d minutes, want 3", s.EstimatedMinutes)
	}
}

// ---- the dispatcher is shared: bounded aggregate and per-message work --------

type fakeQueue struct {
	jobs []store.Job
	done int
}

func (q *fakeQueue) DequeueDue(context.Context, string, int) ([]store.Job, error) {
	j := q.jobs
	q.jobs = nil
	return j, nil
}
func (q *fakeQueue) Complete(context.Context, ulid.ULID, string) (bool, error) {
	q.done++
	return true, nil
}
func (q *fakeQueue) Fail(context.Context, ulid.ULID, string, string, time.Time) (store.JobState, error) {
	return store.JobPending, nil
}
func (q *fakeQueue) CountDue(context.Context) (int64, error) { return 0, nil }

// Several users' backfill ticks are due in the same dispatcher pass as a send.
// At most ONE of them may do work before the send runs; the rest put themselves
// off without reading anything. (Before the process-wide gate they ran in file
// order, each up to its whole budget, ahead of the send.)
func TestManyDueTicksDoNotHoldUpASend(t *testing.T) {
	r := newRig(t, Config{})
	clock := t0
	r.w.cfg.Now = func() time.Time { return clock }
	for i := 0; i < 5; i++ {
		r.put(t0.Add(time.Duration(i)*time.Hour), "multipart/mixed", attSpec{"a.docx", docxMIME, docx(t, "w", nil)})
	}
	var events []string
	led := &countingLedger{fakeLedger: r.led, onNext: func() { events = append(events, "tick-work") }}
	r.w.led = led

	var due []store.Job
	for i := 0; i < 4; i++ {
		u := store.NewULID()
		due = append(due, store.Job{ID: store.NewULID(), UserID: &u, Kind: store.AttachmentBackfillJobKind})
	}
	send := store.Job{ID: store.NewULID(), Kind: "submit"}
	due = append(due, send) // due in the same pass, behind the four ticks
	q := &fakeQueue{jobs: due}
	d := jobs.New(q, jobs.Config{})
	d.Register(store.AttachmentBackfillJobKind, r.w.HandleBackfill)
	d.Register("submit", func(context.Context, store.Job) error { events = append(events, "SEND"); return nil })
	d.RunOnce(context.Background())

	work := 0
	for _, e := range events {
		if e == "SEND" {
			break
		}
		if e == "tick-work" {
			work++
		}
	}
	if work != 1 {
		t.Fatalf("%d ticks did work before the send (events %v), want exactly 1", work, events)
	}
	if got := len(r.led.reschedule); got != 4 {
		t.Errorf("%d ticks were rescheduled, want all 4 (one after its work, three put off)", got)
	}
	// CONTROL: once the gap has passed another tick may work.
	clock = clock.Add(DefaultGlobalGap + time.Second)
	events = nil
	u := store.NewULID()
	if err := r.w.HandleBackfill(context.Background(), store.Job{ID: store.NewULID(), UserID: &u}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Errorf("CONTROL FAILED: after the gap a tick did not work (%v)", events)
	}
}

type countingLedger struct {
	*fakeLedger
	onNext func()
}

func (c *countingLedger) NextMessages(ctx context.Context, u ulid.ULID, n int) (bool, []ulid.ULID, error) {
	c.onNext()
	return c.fakeLedger.NextMessages(ctx, u, n)
}

// One message with many slow parts does not hold the dispatcher: the visit stops
// at its budget, the rest stay pending (not recorded, not failed), and a backfill
// is queued to read them.
func TestSlowPartsStopAtTheMessageBudget(t *testing.T) {
	r := newRig(t, Config{MessageBudget: 30 * time.Second})
	clock := t0
	r.w.cfg.Now = func() time.Time { return clock }
	r.gate.Extract = func(rd io.ReaderAt, size int64, ct, name string) (officetext.Result, error) {
		r.calls++
		clock = clock.Add(10 * time.Second) // each part "takes" 10 s
		return officetext.Extract(rd, size, ct, name)
	}
	var atts []attSpec
	for i := 0; i < 12; i++ {
		atts = append(atts, attSpec{fmt.Sprintf("d%d.docx", i), docxMIME, docx(t, fmt.Sprintf("w%d", i), nil)})
	}
	id := r.put(t0, "multipart/mixed", atts...)
	u := r.user
	err := r.w.HandleExtract(context.Background(), store.Job{ID: store.NewULID(), UserID: &u,
		Payload: []byte(`{"message_id":"` + id.String() + `"}`)})
	if err != nil {
		t.Fatal(err)
	}
	done, pending := 0, 0
	for _, p := range r.led.msgs[id].parts {
		if p.state == "" {
			pending++
		} else {
			done++
		}
	}
	if done < 1 || done > 4 || pending != 12-done {
		t.Fatalf("done %d pending %d: the visit should stop near 30 s (3-4 parts at 10 s) and leave the rest pending", done, pending)
	}
	if len(r.led.reschedule) != 1 {
		t.Errorf("no backfill was queued for the parts left (%d reschedules)", len(r.led.reschedule))
	}
}

// A message of hundreds of parts is read a slice at a time.
func TestPartsPerVisitAreCapped(t *testing.T) {
	r := newRig(t, Config{MaxPartsPerVisit: 5})
	var atts []attSpec
	for i := 0; i < 12; i++ {
		atts = append(atts, attSpec{fmt.Sprintf("d%d.docx", i), docxMIME, docx(t, fmt.Sprintf("w%d", i), nil)})
	}
	id := r.put(t0, "multipart/mixed", atts...)
	res, err := r.w.ExtractMessage(context.Background(), r.user, id)
	if err != nil || res.Extracted != 5 || res.Left != 7 || r.calls != 5 {
		t.Fatalf("got %+v, calls %d, err %v; want 5 read and 7 left", res, r.calls, err)
	}
	// The next visit takes the next slice.
	res, _ = r.w.ExtractMessage(context.Background(), r.user, id)
	if res.Extracted != 5 || res.Left != 2 {
		t.Errorf("second visit %+v, want 5 more and 2 left", res)
	}
}
