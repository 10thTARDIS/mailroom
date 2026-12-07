// SPDX-License-Identifier: AGPL-3.0-only

package attachtext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/mime"
	"mailroom/internal/officetext"
	"mailroom/internal/pgpmail"
	"mailroom/internal/pgpmime"
	"mailroom/internal/store"
)

// Throttle numbers (ADR-058 §9). They are constants of the design, not knobs: a
// knob would be a way to starve the dispatcher that live sync, sends and
// snoozes share.
const (
	// DefaultPerMinute is how many MESSAGES one user's backfill visits per tick.
	// A tick is a minute apart, so a user's mailbox is read at most this many
	// documents' messages a minute whatever the queue holds.
	DefaultPerMinute = 10
	// DefaultInterval is the gap between a user's ticks.
	DefaultInterval = time.Minute
	// DefaultTickBudget stops a tick early: the dispatcher runs one handler at a
	// time, so a tick that held it for minutes would hold up every other job.
	DefaultTickBudget = 20 * time.Second
	// DefaultGlobalGap is the least time between the END of one user's backfill
	// tick and the START of any other's, process-wide. The dispatcher claims every
	// due job in file order and runs them one after another, so U users' ticks all
	// due together would otherwise run back to back (U x 20 s) ahead of a send or a
	// snooze that is due in the same pass. With the gap, one tick does work per
	// pass and the rest put themselves off without reading anything.
	DefaultGlobalGap = 10 * time.Second
	// DefaultMessageBudget bounds one message's visit (and so one extract job):
	// the time after which the remaining parts are left pending, not read.
	DefaultMessageBudget = 30 * time.Second
	// DefaultMaxPartsPerVisit bounds how many parts of one message a visit reads;
	// a message built of hundreds of documents is read in slices over several ticks.
	DefaultMaxPartsPerVisit = 20
	// DefaultSlotWait is how long the worker waits for an extraction slot (the
	// same four the previews use) before giving the message back to retry. A
	// preview holds a slot for at most one extraction (5 s), so this is three of
	// them, and short enough that a busy minute cannot hold the dispatcher.
	DefaultSlotWait = 15 * time.Second
)

// ErrNoSlot is returned when no extraction slot came free: a transient fault
// (the message is tried again), never a verdict on the document.
var ErrNoSlot = errors.New("attachtext: no extraction slot was free")

// RawReader reads a message's raw RFC 5322 bytes from the blob store.
type RawReader interface {
	Raw(ctx context.Context, userID ulid.ULID, contentHash []byte) ([]byte, error)
}

// DEKFunc resolves a user's mail key (the one the message blobs are sealed with).
// The caller owns key policy; this package borrows the bytes and zeroes them.
type DEKFunc func(ctx context.Context, userID ulid.ULID) (dek []byte, scheme ulid.ULID, err error)

// Config tunes the worker. Zero values take the defaults above.
type Config struct {
	PerMinute  int
	Interval   time.Duration
	TickBudget time.Duration
	SlotWait   time.Duration
	Now        func() time.Time
	// GlobalGap, MessageBudget and MaxPartsPerVisit: see their Default constants.
	GlobalGap        time.Duration
	MessageBudget    time.Duration
	MaxPartsPerVisit int
}

func (c Config) withDefaults() Config {
	if c.PerMinute <= 0 {
		c.PerMinute = DefaultPerMinute
	}
	if c.Interval <= 0 {
		c.Interval = DefaultInterval
	}
	if c.TickBudget <= 0 {
		c.TickBudget = DefaultTickBudget
	}
	if c.SlotWait <= 0 {
		c.SlotWait = DefaultSlotWait
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.GlobalGap <= 0 {
		c.GlobalGap = DefaultGlobalGap
	}
	if c.MessageBudget <= 0 {
		c.MessageBudget = DefaultMessageBudget
	}
	if c.MaxPartsPerVisit <= 0 {
		c.MaxPartsPerVisit = DefaultMaxPartsPerVisit
	}
	return c
}

// Ledger is the store surface the worker needs, so the worker's decisions (what
// it reads, what it refuses, what it records, how fast it goes) are testable with
// no database. StoreLedger is the production implementation, every method one
// RLS-scoped transaction under the user's own identity.
type Ledger interface {
	// Pending reports the user's switch and, for one message, the parts still to
	// visit and the message's content hash. found=false: the message is gone.
	Pending(ctx context.Context, userID, messageID ulid.ULID) (enabled bool, parts []store.TextPart, contentHash []byte, found bool, err error)
	// NextMessages reports the switch and the next backfill batch, newest first.
	NextMessages(ctx context.Context, userID ulid.ULID, limit int) (enabled bool, ids []ulid.ULID, err error)
	// Record writes a message's outcomes in one transaction (and, when any text
	// was stored, the Email change row), reporting whether text was stored.
	Record(ctx context.Context, userID, messageID ulid.ULID, outcomes []store.TextOutcome) (stored bool, err error)
	// Reschedule queues the user's next backfill tick, unless one is queued.
	Reschedule(ctx context.Context, userID ulid.ULID, at time.Time, excludeJob ulid.ULID) error
}

// StoreLedger is the Ledger over the store.
type StoreLedger struct{ St *store.Store }

var _ Ledger = StoreLedger{}

func (l StoreLedger) Pending(ctx context.Context, userID, messageID ulid.ULID) (on bool, parts []store.TextPart, hash []byte, found bool, err error) {
	found = true
	err = l.St.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		if on, e = tx.AttachmentSearchEnabled(ctx); e != nil || !on {
			return e
		}
		if parts, e = tx.PendingTextParts(ctx, messageID); e != nil || len(parts) == 0 {
			return e
		}
		ref, e := tx.MessageRef(ctx, messageID)
		if errors.Is(e, store.ErrMessageNotFound) {
			found = false
			return nil
		}
		hash = ref.ContentHash
		return e
	})
	return on, parts, hash, found, err
}

func (l StoreLedger) NextMessages(ctx context.Context, userID ulid.ULID, limit int) (on bool, ids []ulid.ULID, err error) {
	err = l.St.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		if on, e = tx.AttachmentSearchEnabled(ctx); e != nil || !on {
			return e
		}
		ids, e = tx.PendingTextMessages(ctx, limit)
		return e
	})
	return on, ids, err
}

func (l StoreLedger) Record(ctx context.Context, userID, messageID ulid.ULID, outcomes []store.TextOutcome) (stored bool, err error) {
	err = l.St.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		stored, e = tx.RecordTextOutcomes(ctx, messageID, outcomes)
		return e
	})
	return stored, err
}

func (l StoreLedger) Reschedule(ctx context.Context, userID ulid.ULID, at time.Time, excludeJob ulid.ULID) error {
	return l.St.UserTx(ctx, userID, func(tx *store.UserTx) error {
		_, e := tx.EnsureAttachmentBackfill(ctx, at, excludeJob)
		return e
	})
}

// Worker runs the two job kinds: attachment_extract (one message, queued by
// ingest) and attachment_backfill (a rate-limited stream over older mail).
type Worker struct {
	led  Ledger
	raw  RawReader
	dek  DEKFunc
	gate *Gate
	cfg  Config
	log  *slog.Logger

	// tickMu guards lastTickEnd: the process-wide spacing of backfill ticks.
	tickMu      sync.Mutex
	lastTickEnd time.Time
}

// NewWorker builds the worker. gate carries the store, the optional re-scanner
// and the extractor; the worker supplies the slot itself.
func NewWorker(st *store.Store, raw RawReader, dek DEKFunc, gate *Gate, cfg Config, log *slog.Logger) *Worker {
	return NewWorkerWithLedger(StoreLedger{St: st}, raw, dek, gate, cfg, log)
}

// NewWorkerWithLedger is NewWorker over any Ledger (tests supply a fake).
func NewWorkerWithLedger(led Ledger, raw RawReader, dek DEKFunc, gate *Gate, cfg Config, log *slog.Logger) *Worker {
	if log == nil {
		log = slog.Default()
	}
	return &Worker{led: led, raw: raw, dek: dek, gate: gate, cfg: cfg.withDefaults(), log: log}
}

// PerMinute is the backfill rate, for the report's estimate.
func (w *Worker) PerMinute() int { return w.cfg.PerMinute }

// MessageResult counts what one message's visit came to. Counts only.
type MessageResult struct {
	Extracted int
	Refused   int
	Transient int
	// Left is how many parts were NOT visited because the message's budget or the
	// per-visit part cap ran out. They stay pending.
	Left int
}

func (r *MessageResult) add(o MessageResult) {
	r.Extracted += o.Extracted
	r.Refused += o.Refused
	r.Transient += o.Transient
	r.Left += o.Left
}

// HandleExtract is the attachment_extract handler: one message, queued at arrival.
// A transient fault returns an error so the dispatcher retries with its backoff;
// each fault is also counted against the attachment, so a part that can never be
// read ends as "failed" instead of retrying for ever.
func (w *Worker) HandleExtract(ctx context.Context, job store.Job) error {
	if job.UserID == nil {
		return errors.New("attachtext: extract job has no user")
	}
	var p store.AttachmentExtractPayload
	if err := json.Unmarshal(job.Payload, &p); err != nil {
		return fmt.Errorf("attachtext: bad payload: %w", err)
	}
	messageID, err := ulid.Parse(p.MessageID)
	if err != nil {
		return fmt.Errorf("attachtext: bad message id: %w", err)
	}
	// The job is bounded in time as a whole: the dispatcher runs one handler at a
	// time and a job that held it for minutes would hold up every send and snooze.
	jctx, cancel := context.WithTimeout(ctx, 2*w.cfg.MessageBudget)
	defer cancel()
	res, err := w.ExtractMessage(jctx, *job.UserID, messageID)
	if err != nil {
		return err
	}
	if res.Left > 0 {
		// Parts left pending by the budget or the cap: the backfill reads them,
		// so make sure one is on its way (a no-op when one is queued).
		if rerr := w.led.Reschedule(ctx, *job.UserID, w.cfg.Now().UTC().Add(w.cfg.Interval), ulid.ULID{}); rerr != nil {
			return rerr
		}
	}
	if res.Transient > 0 {
		return fmt.Errorf("attachtext: %d part(s) could not be read this time", res.Transient)
	}
	return nil
}

// HandleBackfill is the attachment_backfill handler: one tick of one user's
// stream. It visits at most PerMinute messages, newest first, for at most
// TickBudget, then schedules the next tick a minute away; when nothing is left
// (or the switch is off) it does not schedule one, and the chain ends.
func (w *Worker) HandleBackfill(ctx context.Context, job store.Job) error {
	if job.UserID == nil {
		return errors.New("attachtext: backfill job has no user")
	}
	userID := *job.UserID
	// PROCESS-WIDE SPACING. Every user's tick is a job on the one dispatcher, which
	// claims whatever is due and runs it in order; without this, N users' ticks due
	// together run N x TickBudget ahead of a send or snooze due in the same pass.
	// A tick that finds another ran lately puts itself off, WITHOUT reading
	// anything, by a minute plus a random half-minute so the users do not queue up
	// in step again.
	if !w.claimTick() {
		jitter := time.Duration(rand.Int64N(int64(w.cfg.Interval/2) + 1))
		return w.led.Reschedule(ctx, userID, w.cfg.Now().UTC().Add(w.cfg.Interval+jitter), job.ID)
	}
	defer w.releaseTick()

	on, msgs, err := w.led.NextMessages(ctx, userID, w.cfg.PerMinute)
	if err != nil {
		return err
	}
	if !on || len(msgs) == 0 {
		return nil // nothing to do, or switched off: the chain ends here
	}

	// The tick is bounded by a real deadline, not only by a check between messages:
	// a single message can hold many parts.
	ctx, cancelTick := context.WithTimeout(ctx, w.cfg.TickBudget)
	defer cancelTick()
	deadline := w.cfg.Now().Add(w.cfg.TickBudget)
	var total MessageResult
	visited := 0
	for _, m := range msgs {
		if ctx.Err() != nil {
			break
		}
		if visited > 0 && w.cfg.Now().After(deadline) {
			break
		}
		res, err := w.ExtractMessage(ctx, userID, m)
		visited++
		total.add(res)
		if err != nil {
			// Counted against the attachments already (RecordTextOutcomes); the
			// next tick moves on, and a part that keeps failing becomes "failed".
			w.log.Warn("attachment text: a message could not be read this time",
				"user_id", userID.String(), "message_id", m.String(), "err", err)
		}
	}
	w.log.Info("attachment text backfill tick",
		"user_id", userID.String(), "messages", visited,
		"extracted", total.Extracted, "refused", total.Refused, "transient", total.Transient)

	// The tick's own deadline has passed by now (that is its job); rescheduling
	// is not under it, or a tick that used its whole budget would never be queued
	// again.
	return w.led.Reschedule(context.WithoutCancel(ctx), userID, w.cfg.Now().UTC().Add(w.cfg.Interval), job.ID)
}

// claimTick reports whether a backfill tick may do work now: no other tick ended
// less than GlobalGap ago. The slot is held (lastTickEnd pushed far out) until
// releaseTick, so two ticks can never overlap either.
func (w *Worker) claimTick() bool {
	w.tickMu.Lock()
	defer w.tickMu.Unlock()
	now := w.cfg.Now()
	if now.Before(w.lastTickEnd.Add(w.cfg.GlobalGap)) {
		return false
	}
	w.lastTickEnd = now.Add(24 * time.Hour)
	return true
}

func (w *Worker) releaseTick() {
	w.tickMu.Lock()
	w.lastTickEnd = w.cfg.Now()
	w.tickMu.Unlock()
}

// ExtractMessage visits one message's pending Office/ODF attachments and records
// what became of each, in one transaction. It is the single path both job kinds
// take, so ingest-time and backfill extraction cannot differ.
func (w *Worker) ExtractMessage(ctx context.Context, userID, messageID ulid.ULID) (MessageResult, error) {
	var res MessageResult
	on, parts, hash, found, err := w.led.Pending(ctx, userID, messageID)
	if err != nil {
		return res, err
	}
	if !on || len(parts) == 0 || !found {
		return res, nil
	}

	// What the claims alone decide needs no bytes and no gate: a part that names no
	// Office format, or names a macro-enabled, legacy or self-contradicting one, is
	// recorded refused without being opened.
	var outcomes []store.TextOutcome
	var todo []store.TextPart
	for _, p := range parts {
		_, reason, ok := officetext.Candidate(p.ContentType, p.Filename)
		switch {
		case !ok:
			outcomes = append(outcomes, refusedOutcome(p.AttachmentID, string(officetext.ReasonUnsupported)))
		case reason != "":
			outcomes = append(outcomes, refusedOutcome(p.AttachmentID, string(reason)))
		default:
			todo = append(todo, p)
		}
	}

	// A message built of hundreds of documents is read in slices: the rest stay
	// pending and are visited by a later tick.
	if len(todo) > w.cfg.MaxPartsPerVisit {
		res.Left += len(todo) - w.cfg.MaxPartsPerVisit
		todo = todo[:w.cfg.MaxPartsPerVisit]
	}
	var runErr error
	if len(todo) > 0 {
		var more []store.TextOutcome
		var left int
		more, left, runErr = w.visit(ctx, userID, messageID, hash, todo)
		res.Left += left
		outcomes = append(outcomes, more...)
	}

	for _, o := range outcomes {
		switch {
		case o.State == store.TextExtracted:
			res.Extracted++
		case o.State == store.TextRefused:
			res.Refused++
		case o.Transient:
			res.Transient++
		}
	}
	// Written under its own short deadline, not the caller's: a tick or job that ran
	// out of time must still record what it did read.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if _, err := w.led.Record(rctx, userID, messageID, outcomes); err != nil {
		return res, err
	}
	return res, runErr
}

func refusedOutcome(id ulid.ULID, reason string) store.TextOutcome {
	return store.TextOutcome{AttachmentID: id, State: store.TextRefused, Reason: reason}
}

func transientOutcome(id ulid.ULID, reason string) store.TextOutcome {
	return store.TextOutcome{AttachmentID: id, Transient: true, Reason: reason}
}

// visit runs the gate sequence over the parts that need bytes. It holds one
// extraction slot for the whole message, taken BEFORE the raw message is read
// (the dispatcher runs one handler at a time, so this is the only message in
// memory on this side; the previews share the same four slots).
func (w *Worker) visit(ctx context.Context, userID, messageID ulid.ULID, hash []byte, todo []store.TextPart) ([]store.TextOutcome, int, error) {
	transient := func(reason string) []store.TextOutcome {
		out := make([]store.TextOutcome, 0, len(todo))
		for _, p := range todo {
			out = append(out, transientOutcome(p.AttachmentID, reason))
		}
		return out
	}

	release, ok := AcquireSlot(ctx, w.cfg.SlotWait)
	if !ok {
		// Nothing is recorded: a full house of previews says nothing about these
		// documents, and must not use up their attempts.
		return nil, 0, ErrNoSlot
	}
	defer release()

	raw, err := w.raw.Raw(ctx, userID, hash)
	if err != nil {
		return transient("readError"), 0, fmt.Errorf("attachtext: read message: %w", err)
	}
	parsed, _ := mime.ParseBytes(raw)
	if parsed == nil || parsed.Structure == nil {
		out := make([]store.TextOutcome, 0, len(todo))
		for _, p := range todo {
			out = append(out, refusedOutcome(p.AttachmentID, "malformed"))
		}
		return out, 0, nil
	}
	nodes := map[string]*mime.Structure{}
	for _, ap := range parsed.AttachmentParts() {
		nodes[ap.Path] = ap.Node
	}
	// A message that is encrypted is read by nobody here: ADR-037 keeps decrypted
	// content out of every store, and the index is one. Its parts are refused as a
	// whole, before any gate or extractor sees them.
	encrypted := messageIsEncrypted(raw, parsed.Structure)

	var (
		dek    []byte
		scheme ulid.ULID
		err2   error
	)
	defer func() { crypto.Zero(dek) }()

	// The gate's own slot logic is bypassed (SlotHeld): this function holds it.
	gate := *w.gate
	var outcomes []store.TextOutcome
	// The message's own clock: the parts after it runs out are NOT read and not
	// recorded, so they stay pending for a later visit. Checked before every part,
	// because each part can cost up to the extractor's own 5 s.
	deadline := w.cfg.Now().Add(w.cfg.MessageBudget)
	for i, p := range todo {
		if ctx.Err() != nil || w.cfg.Now().After(deadline) {
			return outcomes, len(todo) - i, nil
		}
		node, found := nodes[p.PartPath]
		if !found && !encrypted {
			outcomes = append(outcomes, refusedOutcome(p.AttachmentID, "missing"))
			continue
		}
		out, gerr := gate.Run(ctx, Request{
			UserID: userID, MessageID: messageID, PartPath: p.PartPath,
			Decrypted: encrypted, SlotHeld: true,
			Load: func(context.Context) (Part, error) {
				return Part{Data: node.Data, ContentType: node.ContentType, Name: node.Filename}, nil
			},
		})
		switch {
		case gerr != nil:
			outcomes = append(outcomes, transientOutcome(p.AttachmentID, "gateError"))
			w.log.Warn("attachment text: the gate could not decide; trying again later",
				"user_id", userID.String(), "message_id", messageID.String(), "err", gerr)
		case out.Refusal != nil:
			outcomes = append(outcomes, refusedOutcome(p.AttachmentID, out.Refusal.Reason))
		default:
			if dek == nil {
				if dek, scheme, err2 = w.dek(ctx, userID); err2 != nil {
					outcomes = append(outcomes, transientOutcome(p.AttachmentID, "keyError"))
					dek = nil
					continue
				}
			}
			sealed, serr := Seal(dek, scheme, userID, p.AttachmentID, out.Result.Text)
			if serr != nil {
				outcomes = append(outcomes, transientOutcome(p.AttachmentID, "sealError"))
				continue
			}
			outcomes = append(outcomes, store.TextOutcome{
				AttachmentID: p.AttachmentID, State: store.TextExtracted,
				Sealed: sealed, Chars: out.Result.Characters, Bytes: len(out.Result.Text), TextHash: Hash(out.Result.Text),
			})
		}
	}
	return outcomes, 0, nil
}

// messageIsEncrypted reports whether any node of the message is encrypted content
// (PGP/MIME, a bare OpenPGP part, S/MIME enveloped data) or the top-level type
// says so. It is deliberately broad: refusing a part that was not encrypted costs
// one unsearchable file; reading one that was is the thing ADR-037 forbids.
func messageIsEncrypted(raw []byte, root *mime.Structure) bool {
	if pgpmime.IsEncrypted(raw) {
		return true
	}
	var walk func(n *mime.Structure) bool
	walk = func(n *mime.Structure) bool {
		if n == nil {
			return false
		}
		if pgpmail.EncryptedNode(n) {
			return true
		}
		for _, c := range n.SubParts {
			if walk(c) {
				return true
			}
		}
		return false
	}
	return walk(root)
}

// EnsureScheduled seeds the user's backfill at boot (and is what makes the
// feature work on mail that was stored before it existed): one tick, now, when the
// switch is on and no tick is outstanding. Idempotent across restarts. A user who
// has switched the feature off gets none, and a user with nothing left to read
// gets a tick that finds nothing and ends.
//
// fireAt is spread by up to a minute at random, so a restart does not make every
// user's first tick due in the same instant.
func EnsureScheduled(ctx context.Context, st *store.Store, userID ulid.ULID, fireAt time.Time) (bool, error) {
	fireAt = fireAt.Add(time.Duration(rand.Int64N(int64(DefaultInterval) + 1)))
	var scheduled bool
	err := st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		on, e := tx.AttachmentSearchEnabled(ctx)
		if e != nil || !on {
			return e
		}
		scheduled, e = tx.EnsureAttachmentBackfill(ctx, fireAt, ulid.ULID{})
		return e
	})
	return scheduled, err
}
