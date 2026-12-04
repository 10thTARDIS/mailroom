// SPDX-License-Identifier: AGPL-3.0-only

//go:build sievelive

package outofoffice

// The enable/disable sequences against a REAL Dovecot Pigeonhole
// (scripts/sieve-live-test.sh). The fake copies Pigeonhole's bytes; this is
// what proves the generated script COMPILES on a real server (CHECKSCRIPT and
// PUTSCRIPT accept it), that GETSCRIPT returns it byte-for-byte (which is what
// drift detection compares), and that the operator's rules hold there too.
// It fails rather than skips without a server.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"mailroom/internal/serverfilter"
	"mailroom/internal/sieve"
)

func liveWriter(t *testing.T, user string) *sieve.WriteSession {
	t.Helper()
	host := os.Getenv("MAILROOM_TEST_SIEVE_HOST")
	port, _ := strconv.Atoi(os.Getenv("MAILROOM_TEST_SIEVE_PORT"))
	if host == "" || port == 0 {
		t.Fatal("MAILROOM_TEST_SIEVE_HOST/PORT unset: run via scripts/sieve-live-test.sh")
	}
	w, err := sieve.OpenWrite(context.Background(), sieve.Config{
		Host: host, Port: port, Username: user, Password: "pass", AllowPrivateHosts: true,
		TLSConfig: &tls.Config{InsecureSkipVerify: true}, // the stock image's self-signed certificate
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func liveUser() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "oof" + hex.EncodeToString(b)
}

func liveScripts(t *testing.T, w *sieve.WriteSession) map[string]bool {
	t.Helper()
	list, err := w.ListScripts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, s := range list {
		out[s.Name] = s.Active
	}
	return out
}

// fullScript is every feature at once: the window, contacts-only, a subject
// and body that need escaping and dot-stuffing.
func fullScript(t *testing.T) string {
	from := time.Now().UTC().Add(-time.Hour)
	to := from.Add(48 * time.Hour)
	s := baseSettings()
	s.From, s.To = &from, &to
	s.Subject = `Out "of" office \ until Monday`
	s.Body = "Hello,\n.\n..I am away.\n"
	s.ContactsOnly = true
	for i := 0; i < 50; i++ {
		s.Contacts = append(s.Contacts, fmt.Sprintf("c%d@example.net", i))
	}
	return mustBuild(t, s, 49152).Script
}

func TestLiveEnableDisableAndInactiveScriptsUntouched(t *testing.T) {
	ctx := context.Background()
	user := liveUser()
	w := liveWriter(t, user)
	// The production picture: one inactive script the user made elsewhere.
	if err := w.PutScript(ctx, "imported", importedBody); err != nil {
		t.Fatal(err)
	}

	body := fullScript(t)
	if _, err := Install(ctx, w, body, nil); err != nil {
		t.Fatalf("Install on real Pigeonhole: %v", err)
	}
	if got := liveScripts(t, w); !got[ScriptName] || got["imported"] {
		t.Fatalf("after Install: %v", got)
	}
	// GETSCRIPT returns exactly what was stored, so drift detection can trust
	// a SHA-256 comparison.
	stored, err := w.GetScript(ctx, ScriptName)
	if err != nil || stored != body {
		t.Fatalf("Pigeonhole did not return the script byte-for-byte (%v)", err)
	}
	sum := sha256.Sum256([]byte(body))
	if ins, err := Inspect(ctx, w, ScriptName, sum[:]); err != nil || ins.State != StateActive {
		t.Fatalf("Inspect: %+v %v", ins, err)
	}

	res, err := Remove(ctx, w, nil)
	out := res.Outcome
	if err != nil || out != RemovedActive {
		t.Fatalf("Remove: %v %v", out, err)
	}
	got := liveScripts(t, w)
	if _, still := got[ScriptName]; still || got["imported"] || len(got) != 1 {
		t.Fatalf("after Remove: %v", got)
	}
	if b, err := w.GetScript(ctx, "imported"); err != nil || b != importedBody {
		t.Fatalf("the inactive script changed: %q %v", b, err)
	}
}

func TestLiveRefusalWhileAForeignScriptIsActive(t *testing.T) {
	ctx := context.Background()
	w := liveWriter(t, liveUser())
	if err := w.PutScript(ctx, "webmail", "keep;\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := w.SetActive(ctx, "webmail"); err != nil {
		t.Fatal(err)
	}
	_, err := Install(ctx, w, fullScript(t), nil)
	var fe *ForeignActiveError
	if !errors.As(err, &fe) || fe.Script != "webmail" {
		t.Fatalf("err = %v, want a refusal naming webmail", err)
	}
	got := liveScripts(t, w)
	if _, stored := got[ScriptName]; stored || !got["webmail"] {
		t.Fatalf("after the refusal: %v", got)
	}
}

// TestLiveRealServerRejectsABrokenScript: CHECKSCRIPT is a real compile, so a
// script Mailroom got wrong would be stopped before it is stored.
func TestLiveRealServerRejectsABrokenScript(t *testing.T) {
	ctx := context.Background()
	w := liveWriter(t, liveUser())
	_, err := Install(ctx, w, "require \"vacation\";\r\nvacation :days \"x\";\r\n", nil)
	if err == nil {
		t.Fatal("Pigeonhole accepted a broken script")
	}
	if got := liveScripts(t, w); len(got) != 0 {
		t.Fatalf("a rejected script was stored: %v", got)
	}
}

// TestLiveEmitScriptsForTheInterpreter writes three generated scripts (the
// window now, already ended, not yet started) to MAILROOM_SIEVE_EMIT_DIR for
// scripts/sieve-behaviour.sh, which runs them through Pigeonhole's sieve-test
// in the dovecot container and asserts who gets a reply.
func TestLiveEmitScriptsForTheInterpreter(t *testing.T) {
	dir := os.Getenv("MAILROOM_SIEVE_EMIT_DIR")
	if dir == "" {
		t.Fatal("MAILROOM_SIEVE_EMIT_DIR unset: run via scripts/sieve-live-test.sh")
	}
	now := time.Now().UTC()
	windows := map[string][2]time.Time{
		"current": {now.Add(-time.Hour), now.Add(48 * time.Hour)},
		"expired": {now.Add(-96 * time.Hour), now.Add(-time.Hour)},
		"future":  {now.Add(24 * time.Hour), now.Add(96 * time.Hour)},
	}
	for name, w := range windows {
		from, to := w[0], w[1]
		s := baseSettings()
		s.From, s.To = &from, &to
		s.ContactsOnly = true
		s.Contacts = []string{"friend@example.net", "someone@example.net"}
		b := mustBuild(t, s, 49152)
		if err := os.WriteFile(dir+"/"+name+".sieve", []byte(b.Script), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// liveRule is a filter rule that moves mail from a sender to a folder.
func liveRule(n byte, cond serverfilter.Condition, folder string, actions ...serverfilter.Action) serverfilter.Rule {
	return serverfilter.Rule{
		Folder: folder,
		Filter: serverfilter.Filter{
			ID: mbid(n), Enabled: true, Match: serverfilter.MatchAll,
			Conditions: []serverfilter.Condition{cond}, Actions: actions,
		},
	}
}

func move(n byte) serverfilter.Action {
	return serverfilter.Action{Kind: serverfilter.ActionMove, MailboxID: mbid(n)}
}

func act(k serverfilter.ActionKind) serverfilter.Action { return serverfilter.Action{Kind: k} }

// hostileSubject is a value that would be several commands if it ever stopped
// being data.
const hostileSubject = `a"; discard; redirect "x@example.test"; "\\ \*`

// liveFilterRules is every kind of condition and action at once, including the
// values that must stay data.
func liveFilterRules() []serverfilter.Rule {
	return []serverfilter.Rule{
		liveRule(1, serverfilter.Condition{Field: serverfilter.FieldFrom, Op: serverfilter.OpEndsWith, Value: "@news.example.com"},
			"News", move(1), act(serverfilter.ActionMarkRead), act(serverfilter.ActionFlag), act(serverfilter.ActionStop)),
		liveRule(2, serverfilter.Condition{Field: serverfilter.FieldSubject, Op: serverfilter.OpContains, Value: hostileSubject},
			"Odd \"name\"", move(2)),
		liveRule(3, serverfilter.Condition{Field: serverfilter.FieldListID, Op: serverfilter.OpIs, Value: "<list.example.com>"},
			"Lists", move(3)),
		liveRule(4, serverfilter.Condition{Field: serverfilter.FieldToCc, Op: serverfilter.OpContains, Value: "team@example.com"},
			"", act(serverfilter.ActionFlag)),
		liveRule(5, serverfilter.Condition{Field: serverfilter.FieldHeader, Header: "X-Priority", Op: serverfilter.OpIs, Value: "1"},
			"", act(serverfilter.ActionMarkRead)),
		liveRule(6, serverfilter.Condition{Field: serverfilter.FieldSubject, Op: serverfilter.OpEndsWith, Value: "*"},
			"Stars", move(6)),
	}
}

func liveBoth(t *testing.T) Built {
	s := baseSettings()
	return mustScript(t, ScriptInput{Reply: &s, Filters: liveFilterRules()}, 49152)
}

// TestLiveFilterScriptCompilesAndRoundTrips: Pigeonhole's own compiler accepts
// the script with every kind of filter and the reply in it, with the hostile
// values, and returns it byte for byte (so drift detection can trust the hash).
// The extension names Mailroom requires are the ones Pigeonhole advertises.
func TestLiveFilterScriptCompilesAndRoundTrips(t *testing.T) {
	ctx := context.Background()
	w := liveWriter(t, liveUser())
	b := liveBoth(t)
	if err := CheckExtensions(b.Extensions, w.Capabilities()); err != nil {
		t.Fatalf("Pigeonhole does not advertise what Mailroom requires (%v): %v", b.Extensions, err)
	}
	if _, err := Install(ctx, w, b.Script, nil); err != nil {
		t.Fatalf("Install on real Pigeonhole: %v\n%s", err, b.Script)
	}
	stored, err := w.GetScript(ctx, ScriptName)
	if err != nil || stored != b.Script {
		t.Fatalf("Pigeonhole did not return the script byte-for-byte (%v)", err)
	}
	if ins, err := Inspect(ctx, w, ScriptName, b.SHA256[:]); err != nil || ins.State != StateActive {
		t.Fatalf("Inspect: %+v %v", ins, err)
	}
}

// TestLiveMigrationFromTheOldScript: the first write after upgrade on a real
// server. The old script is switched off by the new one's activation and
// deleted only because it is exactly what was stored in it.
func TestLiveMigrationFromTheOldScript(t *testing.T) {
	ctx := context.Background()
	w := liveWriter(t, liveUser())
	if err := w.PutScript(ctx, "imported", importedBody); err != nil {
		t.Fatal(err)
	}
	old := script(t) // the reply as ADR-034 stored it
	if err := w.PutScript(ctx, LegacyScriptName, old); err != nil {
		t.Fatal(err)
	}
	if err := w.SetActive(ctx, LegacyScriptName); err != nil {
		t.Fatal(err)
	}
	got, err := Install(ctx, w, liveBoth(t).Script, shaOnly(old))
	if err != nil || got != LegacyDeleted {
		t.Fatalf("Install = %v, %v", got, err)
	}
	scripts := liveScripts(t, w)
	if len(scripts) != 2 || !scripts[ScriptName] || scripts["imported"] {
		t.Fatalf("after the migration: %v", scripts)
	}
	if b, err := w.GetScript(ctx, "imported"); err != nil || b != importedBody {
		t.Fatalf("the inactive script changed: %q %v", b, err)
	}
}

func shaOnly(b string) []byte { s := sha256.Sum256([]byte(b)); return s[:] }

// TestLiveMigrationLeavesAnEditedOldScript: edited outside Mailroom, the old
// script stays, inactive, byte for byte.
func TestLiveMigrationLeavesAnEditedOldScript(t *testing.T) {
	ctx := context.Background()
	w := liveWriter(t, liveUser())
	old := script(t)
	edited := old + "# my own change\r\n"
	if err := w.PutScript(ctx, LegacyScriptName, edited); err != nil {
		t.Fatal(err)
	}
	if err := w.SetActive(ctx, LegacyScriptName); err != nil {
		t.Fatal(err)
	}
	got, err := Install(ctx, w, liveBoth(t).Script, shaOnly(old))
	if err != nil || got != LegacyKept {
		t.Fatalf("Install = %v, %v", got, err)
	}
	scripts := liveScripts(t, w)
	active, there := scripts[LegacyScriptName]
	if !there || active || !scripts[ScriptName] {
		t.Fatalf("after the migration: %v", scripts)
	}
	if b, err := w.GetScript(ctx, LegacyScriptName); err != nil || b != edited {
		t.Fatalf("the edited script changed: %q %v", b, err)
	}
}

// TestLiveFiltersRefusedWhileAForeignScriptIsActive: the refusal names the
// script, and the server holds nothing of Mailroom's afterwards.
func TestLiveFiltersRefusedWhileAForeignScriptIsActive(t *testing.T) {
	ctx := context.Background()
	w := liveWriter(t, liveUser())
	if err := w.PutScript(ctx, "webmail", "keep;\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := w.SetActive(ctx, "webmail"); err != nil {
		t.Fatal(err)
	}
	_, err := Install(ctx, w, liveBoth(t).Script, nil)
	var fe *ForeignActiveError
	if !errors.As(err, &fe) || fe.Script != "webmail" {
		t.Fatalf("err = %v, want a refusal naming webmail", err)
	}
	if got := liveScripts(t, w); len(got) != 1 || !got["webmail"] {
		t.Fatalf("after the refusal: %v", got)
	}
}

// TestLiveFiltersTooLargeIsRefusedBeforeAnythingIsSent: with a limit the
// filters exceed, nothing reaches the server. If the real server advertises
// its own MAXSCRIPTSIZE that is used too.
func TestLiveFiltersTooLargeIsRefusedBeforeAnythingIsSent(t *testing.T) {
	ctx := context.Background()
	w := liveWriter(t, liveUser())
	rules := liveFilterRules()
	for i := 0; i < 60; i++ {
		rules = append(rules, liveRule(byte(10+i), serverfilter.Condition{Field: serverfilter.FieldFrom, Op: serverfilter.OpIs,
			Value: fmt.Sprintf("sender-%02d@example.com", i)}, "Folder", move(9)))
	}
	whole := mustScript(t, ScriptInput{Filters: rules}, 0)
	limit := len(whole.Script) / 2
	if real := w.Capabilities().MaxScriptSize(); real > 0 {
		t.Logf("the real server advertises MAXSCRIPTSIZE %d", real)
	}
	if _, err := BuildScript(ScriptInput{Filters: rules}, limit); !errors.Is(err, ErrFiltersTooLarge) {
		t.Fatalf("err = %v, want ErrFiltersTooLarge", err)
	}
	if got := liveScripts(t, w); len(got) != 0 {
		t.Fatalf("something reached the server: %v", got)
	}
	// And a list that does fit, at exactly the limit, is accepted by the server.
	b := mustScript(t, ScriptInput{Filters: rules}, len(whole.Script))
	if _, err := Install(ctx, w, b.Script, nil); err != nil {
		t.Fatalf("a script at its limit was refused: %v", err)
	}
}

// TestLiveEmitFilterScriptsForTheInterpreter writes the generated scripts to
// MAILROOM_SIEVE_EMIT_DIR for scripts/sieve-behaviour.sh, which runs them with
// Pigeonhole's sieve-test and asserts what each does to real messages.
func TestLiveEmitFilterScriptsForTheInterpreter(t *testing.T) {
	dir := os.Getenv("MAILROOM_SIEVE_EMIT_DIR")
	if dir == "" {
		t.Fatal("MAILROOM_SIEVE_EMIT_DIR unset: run via scripts/sieve-live-test.sh")
	}
	write := func(name, body string) {
		if err := os.WriteFile(dir+"/"+name+".sieve", []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Filters only: the first stops, so the later ones never see its mail.
	write("filters", mustScript(t, ScriptInput{Filters: liveFilterRules()}, 49152).Script)
	// A filter that moves AND stops, with the reply before it: the reply must
	// still answer the mail the filter moved.
	s := baseSettings()
	s.ContactsOnly, s.Contacts = true, []string{"friend@example.net"}
	write("both", mustScript(t, ScriptInput{Reply: &s, Filters: []serverfilter.Rule{
		liveRule(1, serverfilter.Condition{Field: serverfilter.FieldFrom, Op: serverfilter.OpIs, Value: "friend@example.net"},
			"Friends", move(1), act(serverfilter.ActionStop))}}, 49152).Script)
}
