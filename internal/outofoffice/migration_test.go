// SPDX-License-Identifier: AGPL-3.0-only

package outofoffice

import (
	"context"
	"crypto/sha256"
	"strings"
	"testing"

	"mailroom/internal/sieve/sievetest"
)

// The migration decision table (ADR-057 §1): on the first write after upgrade
// the new script takes over, and the old "mailroom-vacation" is deleted ONLY
// when its body is exactly what Mailroom stored in it.

const legacyBody = "require [\"vacation\"];\r\nvacation :days 7 \"I am away\";\r\n"

func sum(b string) []byte {
	s := sha256.Sum256([]byte(b))
	return s[:]
}

func TestMigrationDecisionTable(t *testing.T) {
	cases := []struct {
		name       string
		legacy     *sievetest.Script // what is on the server
		recorded   []byte            // the SHA Mailroom stored
		want       LegacyOutcome
		wantThere  bool // mailroom-vacation still on the server
		wantRead   int  // GETSCRIPTs sent
		wantDelete int
	}{
		{"matches: deleted", &sievetest.Script{Name: LegacyScriptName, Body: legacyBody, Active: true}, sum(legacyBody), LegacyDeleted, false, 1, 1},
		{"matches while inactive: deleted", &sievetest.Script{Name: LegacyScriptName, Body: legacyBody}, sum(legacyBody), LegacyDeleted, false, 1, 1},
		{"edited: kept", &sievetest.Script{Name: LegacyScriptName, Body: legacyBody + "# edited\r\n", Active: true}, sum(legacyBody), LegacyKept, true, 1, 0},
		{"no record of it: kept, not even read", &sievetest.Script{Name: LegacyScriptName, Body: legacyBody, Active: true}, nil, LegacyKept, true, 0, 0},
		{"absent: nothing to do", nil, sum(legacyBody), LegacyAbsent, false, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var extra []sievetest.Script
			if c.legacy != nil {
				extra = append(extra, *c.legacy)
			}
			f := fake(t, extra...)
			body := script(t)
			got, err := Install(context.Background(), open(t, f), body, c.recorded)
			if err != nil {
				t.Fatalf("Install: %v", err)
			}
			if got != c.want {
				t.Errorf("outcome = %v, want %v", got, c.want)
			}
			ours, _ := get(f, ScriptName)
			if !ours.Active || ours.Body != body {
				t.Errorf("the new script is not active: %+v", ours)
			}
			old, there := get(f, LegacyScriptName)
			if there != c.wantThere {
				t.Fatalf("mailroom-vacation present = %v, want %v", there, c.wantThere)
			}
			if there && (old.Active || old.Body != c.legacy.Body) {
				t.Errorf("the kept script was changed or is still active: %+v", old)
			}
			if n := f.VerbCount("GETSCRIPT"); n != c.wantRead {
				t.Errorf("GETSCRIPT x%d, want %d", n, c.wantRead)
			}
			if n := f.VerbCount("DELETESCRIPT"); n != c.wantDelete {
				t.Errorf("DELETESCRIPT x%d, want %d", n, c.wantDelete)
			}
			assertImportedUntouched(t, f)
			if strings.Contains(string(f.Raw()), `GETSCRIPT "imported"`) {
				t.Error("the foreign script was read")
			}
		})
	}
}

// TestMigrationDeletesOnlyAfterTheNewScriptIsActive: the order is the point. A
// failure before SETACTIVE must leave the old reply running.
func TestMigrationDeletesOnlyAfterTheNewScriptIsActive(t *testing.T) {
	f := fake(t, sievetest.Script{Name: LegacyScriptName, Body: legacyBody, Active: true})
	if _, err := Install(context.Background(), open(t, f), script(t), sum(legacyBody)); err != nil {
		t.Fatal(err)
	}
	var seq []string
	for _, v := range f.Verbs() {
		switch v {
		case "LISTSCRIPTS", "CHECKSCRIPT", "PUTSCRIPT", "SETACTIVE", "GETSCRIPT", "DELETESCRIPT":
			seq = append(seq, v)
		}
	}
	want := "LISTSCRIPTS,CHECKSCRIPT,PUTSCRIPT,LISTSCRIPTS,SETACTIVE,GETSCRIPT,DELETESCRIPT"
	if strings.Join(seq, ",") != want {
		t.Errorf("sequence = %v, want %s", seq, want)
	}
}

// TestMigrationRefusedLeavesTheOldReplyRunning: a foreign active script blocks
// the migration like any install, and the old script is left exactly as it was.
func TestMigrationRefusedLeavesTheOldReplyRunning(t *testing.T) {
	// "imported" is active and ours is inactive: the user switched scripts.
	f := fake(t, sievetest.Script{Name: LegacyScriptName, Body: legacyBody})
	f.Activate("imported")
	_, err := Install(context.Background(), open(t, f), script(t), sum(legacyBody))
	if _, ok := err.(*ForeignActiveError); !ok {
		t.Fatalf("err = %v", err)
	}
	if old, ok := get(f, LegacyScriptName); !ok || old.Body != legacyBody {
		t.Errorf("the old script changed: %+v", old)
	}
	if _, ok := get(f, ScriptName); ok {
		t.Error("the new script was stored despite the refusal")
	}
	if f.VerbCount("DELETESCRIPT") != 0 {
		t.Error("something was deleted")
	}
}

func TestRemoveTakesDownTheLegacyScriptOnlyIfItIsOurs(t *testing.T) {
	// Not yet migrated, reply turned off: the old script is the one running.
	f := fake(t, sievetest.Script{Name: LegacyScriptName, Body: legacyBody, Active: true})
	res, err := Remove(context.Background(), open(t, f), sum(legacyBody))
	if err != nil || res.Outcome != RemovedActive || res.Legacy != LegacyDeleted {
		t.Fatalf("Remove = %+v %v", res, err)
	}
	if _, ok := get(f, LegacyScriptName); ok {
		t.Error("the matching old script is still there")
	}
	for _, sc := range f.Scripts() {
		if sc.Active {
			t.Errorf("%q is still active", sc.Name)
		}
	}

	// Edited outside Mailroom: switched off (nothing of Mailroom's may run)
	// but left in place and reported.
	f = fake(t, sievetest.Script{Name: LegacyScriptName, Body: legacyBody + "# mine\r\n", Active: true})
	res, err = Remove(context.Background(), open(t, f), sum(legacyBody))
	if err != nil || res.Legacy != LegacyKept {
		t.Fatalf("Remove = %+v %v", res, err)
	}
	if old, ok := get(f, LegacyScriptName); !ok || old.Active || !strings.HasSuffix(old.Body, "# mine\r\n") {
		t.Errorf("the edited script: %+v present %v", old, ok)
	}
}

func TestInspectWatchesTheScriptThatIsRunning(t *testing.T) {
	f := fake(t, sievetest.Script{Name: LegacyScriptName, Body: legacyBody, Active: true})
	ctx := context.Background()
	if ins, err := Inspect(ctx, open(t, f), LegacyScriptName, sum(legacyBody)); err != nil || ins.State != StateActive {
		t.Errorf("legacy, unchanged: %+v %v", ins, err)
	}
	// Looking for the NEW script while only the old one exists: it is missing,
	// not active, whatever is active.
	if ins, err := Inspect(ctx, open(t, f), ScriptName, sum("x")); err != nil || ins.State != StateMissing {
		t.Errorf("new script absent: %+v %v", ins, err)
	}
	// Both names are Mailroom's: neither counts as a foreign active script.
	if _, err := Install(ctx, open(t, f), script(t), nil); err != nil {
		t.Errorf("an active mailroom-vacation was treated as foreign: %v", err)
	}
}
