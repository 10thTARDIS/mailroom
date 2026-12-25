// SPDX-License-Identifier: AGPL-3.0-only

package outofoffice

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"mailroom/internal/sieve"
)

// Writer is the ManageSieve surface the out-of-office sequences need
// (*sieve.WriteSession implements it; tests substitute a recorder).
type Writer interface {
	Capabilities() sieve.Capabilities
	ListScripts(ctx context.Context) ([]sieve.Script, error)
	GetScript(ctx context.Context, name string) (string, error)
	CheckScript(ctx context.Context, body string) error
	PutScript(ctx context.Context, name, body string) error
	SetActive(ctx context.Context, name string) error
	DeleteScript(ctx context.Context, name string) error
	Logout(ctx context.Context) error
	Close() error
}

var _ Writer = (*sieve.WriteSession)(nil)

// ForeignActiveError is the refusal: a script Mailroom did not write is the
// active one, and the provider runs only one. Activating ours would switch it
// off, so Mailroom does not.
type ForeignActiveError struct{ Script string }

func (e *ForeignActiveError) Error() string {
	return fmt.Sprintf("Nothing was put on your mail server: the filter script %q is active there, "+
		"and the server runs only one script at a time. Activating Mailroom's script would switch %q off. "+
		"Deactivate it in your provider's webmail first, or leave out of office and mail server rules off.",
		sieve.Printable(e.Script), sieve.Printable(e.Script))
}

// isOurs: the two script names Mailroom owns (ADR-057 §1).
func isOurs(name string) bool { return name == ScriptName || name == LegacyScriptName }

// activeOther returns the name of the active script if it is not ours.
func activeOther(scripts []sieve.Script) string {
	for _, sc := range scripts {
		if sc.Active && !isOurs(sc.Name) {
			return sc.Name
		}
	}
	return ""
}

func find(scripts []sieve.Script, name string) (sieve.Script, bool) {
	for _, sc := range scripts {
		if sc.Name == name {
			return sc, true
		}
	}
	return sieve.Script{}, false
}

// LegacyOutcome says what became of the old "mailroom-vacation" script.
type LegacyOutcome int

const (
	// LegacyAbsent: there is no such script (the usual case).
	LegacyAbsent LegacyOutcome = iota
	// LegacyDeleted: it held exactly what Mailroom stored there, so it was
	// deleted after the new script took over.
	LegacyDeleted
	// LegacyKept: it is still on the server, inactive, because it does not
	// carry the SHA-256 Mailroom recorded (it was edited outside Mailroom, or
	// Mailroom has no record of it). Mailroom never deletes what it cannot
	// prove it wrote.
	LegacyKept
)

// settleLegacy deals with the old reply script after the new one is active or
// the account is switched off: delete it only when its body hashes to
// legacySHA. scripts is a listing taken after the new state was reached.
func settleLegacy(ctx context.Context, w Writer, scripts []sieve.Script, legacySHA []byte) LegacyOutcome {
	if _, ok := find(scripts, LegacyScriptName); !ok {
		return LegacyAbsent
	}
	if legacySHA == nil {
		return LegacyKept
	}
	body, err := w.GetScript(ctx, LegacyScriptName)
	if err != nil {
		return LegacyKept
	}
	sum := sha256.Sum256([]byte(body))
	if string(sum[:]) != string(legacySHA) {
		return LegacyKept
	}
	if err := w.DeleteScript(ctx, LegacyScriptName); err != nil {
		return LegacyKept
	}
	return LegacyDeleted
}

// Install is the write sequence (#50, ADR-034, ADR-057 §1):
//
//  1. LISTSCRIPTS: if any script other than ours is active, refuse.
//  2. CHECKSCRIPT: the server compiles the script without storing it.
//  3. PUTSCRIPT mailroom: stored, not yet active.
//  4. LISTSCRIPTS again: if something else became active meanwhile, take our
//     just-stored script back out (if it was not there before) and refuse.
//  5. SETACTIVE mailroom.
//  6. Migration: if the old "mailroom-vacation" is still there, DELETESCRIPT
//     it, but only when it hashes to legacySHA (what Mailroom stored in it).
//     Otherwise it stays, inactive, and the result says so.
//
// Inactive scripts that are not ours are never read, written or deleted.
func Install(ctx context.Context, w Writer, script string, legacySHA []byte) (LegacyOutcome, error) {
	before, err := w.ListScripts(ctx)
	if err != nil {
		return LegacyAbsent, err
	}
	if other := activeOther(before); other != "" {
		return LegacyAbsent, &ForeignActiveError{Script: other}
	}
	_, existed := find(before, ScriptName)
	if err := w.CheckScript(ctx, script); err != nil {
		return LegacyAbsent, fmt.Errorf("the mail server rejected the script: %w", err)
	}
	if err := w.PutScript(ctx, ScriptName, script); err != nil {
		return LegacyAbsent, fmt.Errorf("the mail server would not store the script: %w", err)
	}
	after, err := w.ListScripts(ctx)
	if err != nil {
		return LegacyAbsent, err
	}
	if other := activeOther(after); other != "" {
		if !existed {
			// Ours is inactive (another script is active), so it can go.
			_ = w.DeleteScript(ctx, ScriptName)
		}
		return LegacyAbsent, &ForeignActiveError{Script: other}
	}
	if err := w.SetActive(ctx, ScriptName); err != nil {
		return LegacyAbsent, err
	}
	// SETACTIVE has switched the legacy script off if it was the active one.
	return settleLegacy(ctx, w, after, legacySHA), nil
}

// RemoveOutcome says what Remove found and did.
type RemoveOutcome int

const (
	// RemovedNothing: our script was not on the server.
	RemovedNothing RemoveOutcome = iota
	// RemovedActive: ours was active; nothing is active now, and ours is gone.
	RemovedActive
	// RemovedInactive: ours was inactive with no script active; it is gone.
	RemovedInactive
	// RemovedLeftOther: another script had been activated since; it was left
	// active, and only our inactive script was deleted.
	RemovedLeftOther
)

// RemoveResult is what Remove did.
type RemoveResult struct {
	Outcome RemoveOutcome
	// Other is the other script's name for RemovedLeftOther (and, for
	// RemovedNothing, the foreign active script if there is one).
	Other  string
	Legacy LegacyOutcome
}

// Remove is the switch-everything-off sequence. There was no active script
// before Mailroom installed its own (Install refuses otherwise), so turning
// ours off restores exactly that: SETACTIVE "" and then DELETESCRIPT. If the
// user has activated another script since, it is left alone and only our
// inactive script goes. The old "mailroom-vacation" is deleted only when it
// hashes to legacySHA, and otherwise left inactive and reported.
func Remove(ctx context.Context, w Writer, legacySHA []byte) (RemoveResult, error) {
	scripts, err := w.ListScripts(ctx)
	if err != nil {
		return RemoveResult{}, err
	}
	ours, haveOurs := find(scripts, ScriptName)
	legacy, haveLegacy := find(scripts, LegacyScriptName)
	other := activeOther(scripts)
	if !haveOurs && !haveLegacy {
		return RemoveResult{Outcome: RemovedNothing, Other: other}, nil
	}
	res := RemoveResult{}
	wasActive := (haveOurs && ours.Active) || (haveLegacy && legacy.Active)
	if wasActive {
		if err := w.SetActive(ctx, ""); err != nil {
			return RemoveResult{}, err
		}
	}
	if haveOurs {
		if err := w.DeleteScript(ctx, ScriptName); err != nil {
			if wasActive {
				return RemoveResult{Outcome: RemovedActive}, fmt.Errorf("the script was switched off but could not be deleted: %w", err)
			}
			return RemoveResult{}, err
		}
	}
	if haveLegacy {
		res.Legacy = settleLegacy(ctx, w, scripts, legacySHA)
	}
	switch {
	case wasActive:
		res.Outcome = RemovedActive
	case other != "":
		res.Outcome, res.Other = RemovedLeftOther, other
	default:
		res.Outcome = RemovedInactive
	}
	return res, nil
}

// ServerState is what Inspect found, as stored and shown.
type ServerState string

const (
	StateOff       ServerState = "off"       // nothing of ours installed (as expected when disabled)
	StateActive    ServerState = "active"    // ours, active, exactly what we installed
	StateDisplaced ServerState = "displaced" // ours installed, but another script is active
	StateMissing   ServerState = "missing"   // we installed it, and it is gone or inactive
	StateModified  ServerState = "modified"  // ours active, but its body is not what we installed
	StateError     ServerState = "error"     // the server could not be asked
	// StateNotOnServer: the filters are saved in Mailroom but were refused by
	// the server's single-active-script rule; nothing of Mailroom's runs.
	StateNotOnServer ServerState = "not_on_server"
)

// Inspection is the server's view of our script.
type Inspection struct {
	State ServerState
	// Other is the active script's name when it is not ours.
	Other string
}

// Inspect compares the server with what Mailroom installed under name (wantSHA
// nil: nothing installed). name is ScriptName, or LegacyScriptName for a reply
// installed before the first write after upgrade. It reads only that script's
// body.
func Inspect(ctx context.Context, w Writer, name string, wantSHA []byte) (Inspection, error) {
	scripts, err := w.ListScripts(ctx)
	if err != nil {
		return Inspection{}, err
	}
	other := activeOther(scripts)
	ours, ok := find(scripts, name)
	switch {
	case wantSHA == nil && !ok:
		return Inspection{State: StateOff, Other: other}, nil
	case wantSHA == nil:
		// A script of ours exists that the database does not know about (a
		// crash between PUTSCRIPT and the database write): drift.
		if ours.Active {
			return Inspection{State: StateModified, Other: other}, nil
		}
		return Inspection{State: StateMissing, Other: other}, nil
	case other != "":
		return Inspection{State: StateDisplaced, Other: other}, nil
	case !ok || !ours.Active:
		return Inspection{State: StateMissing}, nil
	}
	body, err := w.GetScript(ctx, name)
	if err != nil {
		var se *sieve.ServerError
		if errors.As(err, &se) {
			return Inspection{State: StateMissing}, nil
		}
		return Inspection{}, err
	}
	sum := sha256.Sum256([]byte(body))
	if string(sum[:]) != string(wantSHA) {
		return Inspection{State: StateModified}, nil
	}
	return Inspection{State: StateActive}, nil
}
