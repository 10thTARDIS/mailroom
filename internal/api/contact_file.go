// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/contactfile"
	"mailroom/internal/store"
)

// ContactFile/preview and ContactFile/import (#641, ADR-086): contacts from a file
// that another program exported. The file is an upload. Reading and writing thousands
// of people can take minutes, so both run apart from the call, as AddressBook/preview
// does: the first call starts it, and later ones ask for the answer. An answer that a
// restart loses costs another look: importing a file twice adds nothing twice.

const (
	contactFileTimeout = 30 * time.Minute
	contactFileKeep    = 15 * time.Minute
	// A file and what is read of it are held in memory.
	maxContactFileRuns = 4
	// maxContactFileQuestions is how many entries that need an answer are listed.
	maxContactFileQuestions = 200
	maxContactFileJoins     = 1000
)

type contactFileKey struct {
	user   ulid.ULID
	hash   string
	writes bool
}

type contactFileRun struct {
	done   bool
	at     time.Time // when it was done
	report addressbook.FileReport
	reason string // why it failed, or ""
}

type contactFileRuns struct {
	mu  sync.Mutex
	all map[contactFileKey]*contactFileRun
}

// start returns the run for k, and whether the caller must do it. ok is false when too
// many run already, or another of this user's.
func (p *contactFileRuns) start(k contactFileKey, again bool, now time.Time) (found contactFileRun, run, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	running, mine := 0, false
	for key, v := range p.all {
		switch {
		case v.done && now.Sub(v.at) > contactFileKeep:
			delete(p.all, key)
		case !v.done:
			running++
			mine = mine || key.user == k.user
		}
	}
	if v := p.all[k]; v != nil && (!v.done || !again) {
		return *v, false, true
	}
	if running >= maxContactFileRuns || mine {
		return contactFileRun{}, false, false
	}
	if p.all == nil {
		p.all = map[contactFileKey]*contactFileRun{}
	}
	p.all[k] = &contactFileRun{}
	if k.writes {
		// What it said is not so any more.
		delete(p.all, contactFileKey{k.user, k.hash, false})
	}
	return contactFileRun{}, true, true
}

func (p *contactFileRuns) finish(k contactFileKey, r addressbook.FileReport, reason string, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.all[k] = &contactFileRun{done: true, at: now, report: r, reason: reason}
}

func (a *API) contactFilePreview(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.contactFile(ctx, userID, rawArgs, false)
}

func (a *API) contactFileImport(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.contactFile(ctx, userID, rawArgs, true)
}

func (a *API) contactFile(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage, writes bool) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string              `json:"accountId"`
		BlobID    string              `json:"blobId"`
		Refresh   bool                `json:"refresh"`
		OnePerson map[string][]string `json:"onePerson"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "the arguments could not be read"}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	join, ok := onePerson(args.OnePerson)
	if !ok || !writes && len(join) > 0 {
		return nil, &MethodError{Type: errInvalidArguments, Description: "onePerson has, by the number of an entry, the ids of its contacts; ContactFile/import takes it"}
	}
	answer := func(p contactFileRun) (json.RawMessage, *MethodError) {
		res := map[string]any{"accountId": userID.String(), "blobId": args.BlobID, "status": "running", "reason": nil, "report": nil}
		switch {
		case p.done && p.reason != "":
			res["status"], res["reason"] = "failed", p.reason
		case p.done:
			res["status"], res["report"] = "done", contactFileObject(p.report)
		}
		return mustMarshal(res), nil
	}
	ref, err := parseBlobID(args.BlobID)
	if err != nil || ref.part != "" {
		return nil, &MethodError{Type: errInvalidArguments, Description: "blobId names no upload of this account"}
	}
	if a.blobs == nil || a.addressBooks == nil {
		return answer(contactFileRun{done: true, reason: "unavailable"})
	}
	k := contactFileKey{userID, string(ref.hash), writes}
	// The answer to an import is asked for after its file is gone.
	if p, found := a.contactFiles.get(k); found && (!p.done || !args.Refresh) {
		return answer(p)
	}
	size, found := int64(0), false
	if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		size, found, err = tx.UploadSize(ctx, ref.hash)
		return err
	}); err != nil {
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	switch {
	case !found:
		return nil, &MethodError{Type: errInvalidArguments, Description: "blobId names no upload of this account"}
	case size > contactfile.MaxBytes:
		return answer(contactFileRun{done: true, reason: "tooLarge"})
	}
	p, run, ok := a.contactFiles.start(k, args.Refresh, time.Now())
	if !ok {
		return answer(contactFileRun{done: true, reason: "busy"})
	}
	if run {
		go a.runContactFile(k, ref.hash, join)
	}
	return answer(p)
}

func (p *contactFileRuns) get(k contactFileKey) (contactFileRun, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if v := p.all[k]; v != nil && (!v.done || time.Since(v.at) <= contactFileKeep) {
		return *v, true
	}
	return contactFileRun{}, false
}

func (a *API) runContactFile(k contactFileKey, hash []byte, join map[int][]ulid.ULID) {
	reason := "failed"
	var r addressbook.FileReport
	// Whatever happens, the entry must not stay "running".
	defer func() {
		if p := recover(); p != nil { // what is in a file must not end the process
			slog.Error("contact file: panicked", "panic", p, "stack", string(debug.Stack()))
			r, reason = addressbook.FileReport{}, "failed"
		}
		a.contactFiles.finish(k, r, reason, time.Now())
	}()
	// Not the call's context: it ends with the call.
	ctx, cancel := context.WithTimeout(a.baseCtx, contactFileTimeout)
	defer cancel()
	raw, err := a.blobs.ReadRaw(ctx, k.user, hash)
	switch {
	case err != nil:
	case k.writes:
		if r, err = a.addressBooks.ImportFile(ctx, a.store, k.user, raw, join); err == nil && len(r.Questions) == 0 {
			// It has done its work, and it is full of other people's details.
			if e := a.store.UserTx(ctx, k.user, func(tx *store.UserTx) error { return a.dropUpload(ctx, tx, hash) }); e != nil {
				slog.Warn("contact file: could not delete the upload", "error", e)
			}
		}
	default:
		r, err = a.addressBooks.PreviewFile(ctx, a.store, k.user, raw)
	}
	reason = contactFileFailure(err)
	if reason == "failed" {
		slog.Error("contact file: failed", "error", err)
	}
}

func contactFileFailure(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, contactfile.ErrTooLarge):
		return "tooLarge"
	case errors.Is(err, contactfile.ErrTooMany):
		return "tooMany"
	case errors.Is(err, contactfile.ErrColumns):
		return "columns"
	case errors.Is(err, contactfile.ErrNotContacts):
		return "notContacts"
	}
	return "failed"
}

func onePerson(in map[string][]string) (map[int][]ulid.ULID, bool) {
	if len(in) > maxContactFileJoins {
		return nil, false
	}
	out := make(map[int][]ulid.ULID, len(in))
	for k, ids := range in {
		n, err := strconv.Atoi(k)
		if err != nil || n < 0 || len(ids) < 2 || len(ids) > store.MaxContactCreateAddresses {
			return nil, false
		}
		for _, s := range ids {
			id, err := ulid.ParseStrict(s)
			if err != nil {
				return nil, false
			}
			out[n] = append(out[n], id)
		}
	}
	return out, true
}

func contactFileObject(r addressbook.FileReport) map[string]any {
	questions := make([]map[string]any, 0, len(r.Questions))
	for _, q := range r.Questions[:min(len(r.Questions), maxContactFileQuestions)] {
		ids := make([]string, len(q.Contacts))
		for i, id := range q.Contacts {
			ids[i] = id.String()
		}
		questions = append(questions, map[string]any{"entry": q.Entry, "name": q.Name, "addresses": q.Addresses, "contactIds": ids})
	}
	list := func(in []string) []string { return append([]string{}, in...) }
	return map[string]any{
		"entries":          r.Entries,
		"newContacts":      r.Count(addressbook.FileNew),
		"updated":          r.Count(addressbook.FileAdds),
		"alreadyHere":      r.Count(addressbook.FileSame),
		"ask":              r.Count(addressbook.FileAsk),
		"questions":        questions,
		"self":             r.Count(addressbook.FileSelf),
		"unreadable":       r.Count(addressbook.FileUnreadable),
		"joined":           r.Joined,
		"keepsName":        r.KeepsName,
		"photos":           r.Photos,
		"groups":           list(r.Groups),
		"groupsInBook":     list(r.GroupsInBook),
		"ownAddresses":     r.OwnAddresses,
		"sharedAddresses":  r.SharedAddresses,
		"badAddresses":     r.BadAddresses,
		"leftOut":          r.LeftOut,
		"columnsNotUsed":   list(r.NotUsed),
		"unclearBirthdays": r.UnclearBirthdays,
	}
}
