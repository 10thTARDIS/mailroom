// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package outofoffice

// The filters through the manager, against a real Postgres and the fake
// ManageSieve server: one script for both features, refusal saves the list as
// "not on the server", the migration from "mailroom-vacation", drift, folders
// that vanish, and the size and extension refusals.

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/serverfilter"
	"mailroom/internal/sieve/sievetest"
	"mailroom/internal/store"
)

func (h *harness) folder(t *testing.T, userID, accountID ulid.ULID, name string) ulid.ULID {
	t.Helper()
	id := store.NewULID()
	h.exec(t, `INSERT INTO app.mailboxes (id, user_id, account_id, imap_name, display_name) VALUES ($1, $2, $3, $4, $4)`,
		id.String(), userID.String(), accountID.String(), name)
	return id
}

func (h *harness) scriptChangeRows(t *testing.T, userID ulid.ULID) int {
	return h.count(t, `SELECT count(*) FROM app.change_log WHERE user_id = $1 AND object_type = 'ServerFilters'`, userID.String())
}

func moveFilter(mailbox ulid.ULID, from string) serverfilter.Filter {
	return serverfilter.Filter{
		Name: "File " + from, Enabled: true, Match: serverfilter.MatchAll,
		Conditions: []serverfilter.Condition{{Field: serverfilter.FieldFrom, Op: serverfilter.OpContains, Value: from}},
		Actions: []serverfilter.Action{
			{Kind: serverfilter.ActionMove, MailboxID: mailbox},
			{Kind: serverfilter.ActionMarkRead}, {Kind: serverfilter.ActionFlag}, {Kind: serverfilter.ActionStop},
		},
	}
}

func shaOf(b string) []byte { s := sha256.Sum256([]byte(b)); return s[:] }

func TestFiltersInstallOneScriptAndSaveOnlyWhatTheServerAccepted(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	f := newFakeServer(t)
	m := h.manager(f, c)
	userID, accountID := h.seed(t, "migadu")
	ctx := context.Background()
	news := h.folder(t, userID, accountID, "News")

	v, err := m.SetFilters(ctx, userID, accountID, []serverfilter.Filter{moveFilter(news, "news@example.com")})
	if err != nil {
		t.Fatalf("SetFilters: %v", err)
	}
	sc, ok := ours(f)
	if !ok || !sc.Active || !strings.Contains(sc.Body, `fileinto "News"`) || strings.Contains(sc.Body, "vacation") {
		t.Fatalf("script on the server: %+v (present %v)", sc, ok)
	}
	if v.ServerState != "active" || len(v.Filters) != 1 || v.Filters[0].NeedsFolder || v.Filters[0].ID == (ulid.ULID{}) {
		t.Fatalf("view = %+v", v)
	}
	if !strings.Contains(v.Script, `fileinto "News"`) {
		t.Errorf("view script: %q", v.Script)
	}
	row := h.count(t, `SELECT count(*) FROM app.server_script WHERE account_id = $1 AND installed_sha256 = $2`, accountID.String(), shaOf(sc.Body))
	if row != 1 {
		t.Fatal("the installed SHA-256 is not stored")
	}
	// Filters alone do not create an out-of-office row.
	if h.count(t, `SELECT count(*) FROM app.out_of_office WHERE account_id = $1`, accountID.String()) != 0 || h.changeRows(t, userID) != 0 {
		t.Fatal("saving filters touched the out-of-office object")
	}
	if n := h.scriptChangeRows(t, userID); n != 1 {
		t.Fatalf("change rows = %d, want 1", n)
	}
	assertImportedUntouched(t, f)
	// An identical save appends nothing.
	if _, err := m.SetFilters(ctx, userID, accountID, v.filtersAsInput()); err != nil {
		t.Fatal(err)
	}
	if n := h.scriptChangeRows(t, userID); n != 1 {
		t.Fatalf("an identical save appended change rows: %d", n)
	}
}

func (v FiltersView) filtersAsInput() []serverfilter.Filter {
	var out []serverfilter.Filter
	for _, f := range v.Filters {
		out = append(out, f.Filter)
	}
	return out
}

// TestReplyAndFiltersShareTheScript: turning the reply on keeps the filters,
// turning it off keeps them too, and the reply is always first.
func TestReplyAndFiltersShareTheScript(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	f := newFakeServer(t)
	m := h.manager(f, c)
	userID, accountID := h.seed(t, "migadu")
	ctx := context.Background()
	news := h.folder(t, userID, accountID, "News")
	fv, err := m.SetFilters(ctx, userID, accountID, []serverfilter.Filter{moveFilter(news, "news@example.com")})
	if err != nil {
		t.Fatal(err)
	}
	ov, err := m.Set(ctx, userID, accountID, onInput(c))
	if err != nil {
		t.Fatalf("Set: %v", err)
	}
	sc, _ := ours(f)
	i, j := strings.Index(sc.Body, "vacation :days"), strings.Index(sc.Body, "# Filter 1")
	if i < 0 || j < 0 || i > j || strings.Count(sc.Body, `fileinto "`) != 1 {
		t.Fatalf("combined script:\n%s", sc.Body)
	}
	if string(ov.InstalledSHA256) != string(shaOf(sc.Body)) || ov.ServerState != "active" {
		t.Fatalf("the reply's row mirrors the shared script: %+v", ov.OutOfOffice)
	}
	// Turning the reply off rewrites the script without it; the filter stays.
	off := onInput(c)
	off.Enabled = false
	if _, err := m.Set(ctx, userID, accountID, off); err != nil {
		t.Fatal(err)
	}
	sc, ok := ours(f)
	if !ok || !sc.Active || strings.Contains(sc.Body, "vacation") || !strings.Contains(sc.Body, "fileinto") {
		t.Fatalf("after the reply went off: %+v", sc)
	}
	// And the filter still saves with the reply off; deleting it empties the server.
	if _, err := m.SetFilters(ctx, userID, accountID, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := ours(f); ok {
		t.Fatal("the script is still on the server with no reply and no filter")
	}
	for _, s := range f.Scripts() {
		if s.Active {
			t.Fatalf("%q is active after everything was turned off", s.Name)
		}
	}
	assertImportedUntouched(t, f)
	_ = fv
}

// TestFiltersRefusedWhileAForeignScriptIsActive: the list is saved and marked
// not on the server; nothing is written there; once the user's script is gone,
// Check says so and a Save puts the list on the server.
func TestFiltersRefusedWhileAForeignScriptIsActive(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	f := newFakeServer(t, sievetest.Script{Name: "webmail", Body: "keep;\r\n", Active: true})
	m := h.manager(f, c)
	userID, accountID := h.seed(t, "migadu")
	ctx := context.Background()
	news := h.folder(t, userID, accountID, "News")
	in := []serverfilter.Filter{moveFilter(news, "news@example.com")}

	v, err := m.SetFilters(ctx, userID, accountID, in)
	if err != nil {
		t.Fatalf("a refusal is a saved list, not an error: %v", err)
	}
	if v.ServerState != "not_on_server" || !strings.Contains(v.ServerDetail, `"webmail"`) || len(v.Filters) != 1 {
		t.Fatalf("view = %+v", v)
	}
	if f.WriteAttempts() != 0 {
		t.Fatalf("the refusal wrote to the server %d times", f.WriteAttempts())
	}
	if _, ok := ours(f); ok {
		t.Fatal("a script of ours is on the server")
	}
	if sc, _ := get(f, "webmail"); !sc.Active || sc.Body != "keep;\r\n" {
		t.Fatalf("the user's script changed: %+v", sc)
	}
	got, _ := m.GetFilters(ctx, userID, accountID)
	if got.ServerState != "not_on_server" || len(got.Filters) != 1 {
		t.Fatalf("the list was not kept: %+v", got)
	}

	// Still in the way.
	got, err = m.CheckFilters(ctx, userID, accountID)
	if err != nil || got.ServerState != "not_on_server" || !strings.Contains(got.ServerDetail, `"webmail"`) {
		t.Fatalf("check while blocked: %+v %v", got, err)
	}
	// The user deactivates it. Check says what to do; it writes nothing.
	f.Activate("")
	writes := f.WriteAttempts()
	got, _ = m.CheckFilters(ctx, userID, accountID)
	if got.ServerState != "not_on_server" || !strings.Contains(got.ServerDetail, "no longer active") {
		t.Fatalf("check after it was cleared: %+v", got)
	}
	if f.WriteAttempts() != writes {
		t.Fatal("Check wrote to the server")
	}
	got, err = m.SetFilters(ctx, userID, accountID, got.filtersAsInput())
	if err != nil || got.ServerState != "active" {
		t.Fatalf("save after clearing: %+v %v", got, err)
	}
}

// TestFolderGoneMarksTheFilterNeedsAFolder: deleted or renamed, the filter is
// kept, reported, and absent from the script; the rest of the list still saves.
func TestFolderGoneMarksTheFilterNeedsAFolder(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	f := newFakeServer(t)
	m := h.manager(f, c)
	userID, accountID := h.seed(t, "migadu")
	ctx := context.Background()
	news := h.folder(t, userID, accountID, "News")
	bills := h.folder(t, userID, accountID, "Bills")
	v, err := m.SetFilters(ctx, userID, accountID, []serverfilter.Filter{
		moveFilter(news, "news@example.com"), moveFilter(bills, "bills@example.com")})
	if err != nil {
		t.Fatal(err)
	}
	// Rename one folder and delete the other.
	h.exec(t, `UPDATE app.mailboxes SET imap_name = 'Newsletters' WHERE id = $1`, news.String())
	h.exec(t, `DELETE FROM app.mailboxes WHERE id = $1`, bills.String())
	got, _ := m.GetFilters(ctx, userID, accountID)
	if !got.Filters[0].NeedsFolder || !got.Filters[1].NeedsFolder {
		t.Fatalf("needsFolder = %v %v, want both", got.Filters[0].NeedsFolder, got.Filters[1].NeedsFolder)
	}
	if strings.Contains(got.Script, "fileinto") {
		t.Errorf("a filter that needs a folder is in the script view:\n%s", got.Script)
	}
	// Saving the list again: the renamed folder's filter is re-pointed at the
	// folder's current name (saving is the user's confirmation); the deleted
	// folder's filter stays "needs a folder" and is not rendered; a new filter
	// beside them goes in. The rest of the list is not held up by the one gone.
	other := h.folder(t, userID, accountID, "Other")
	list := append(v.filtersAsInput(), moveFilter(other, "other@example.com"))
	got, err = m.SetFilters(ctx, userID, accountID, list)
	if err != nil {
		t.Fatalf("SetFilters with a filter that needs a folder: %v", err)
	}
	if len(got.Filters) != 3 || got.Filters[0].NeedsFolder || !got.Filters[1].NeedsFolder || got.Filters[2].NeedsFolder {
		t.Fatalf("views: %+v", got.Filters)
	}
	sc, _ := ours(f)
	if strings.Count(sc.Body, `fileinto "`) != 2 || !strings.Contains(sc.Body, `fileinto "Newsletters"`) ||
		!strings.Contains(sc.Body, `fileinto "Other"`) || strings.Contains(sc.Body, "Bills") {
		t.Fatalf("server script:\n%s", sc.Body)
	}
	// Pointing a filter at a folder that never existed is refused.
	bad := []serverfilter.Filter{moveFilter(store.NewULID(), "x@example.com")}
	if _, err := m.SetFilters(ctx, userID, accountID, bad); !errors.Is(err, serverfilter.ErrInvalid) {
		t.Fatalf("a new filter naming a nonexistent folder: %v", err)
	}
}

// legacyReply installs the reply the pre-ADR-057 way: a "mailroom-vacation"
// script, its SHA-256 on the out-of-office row, no script row.
func (h *harness) legacyReply(t *testing.T, f *sievetest.Server, userID, accountID ulid.ULID, body string) {
	t.Helper()
	h.exec(t, `INSERT INTO app.out_of_office (user_id, account_id, enabled, subject, body, reply_days, from_address,
	           installed_sha256, server_state)
	           VALUES ($1, $2, true, 'Away', 'I am away.', 3, 'me@example.com', $3, 'active')`,
		userID.String(), accountID.String(), shaOf(body))
}

const oldReplyBody = "require [\"vacation\"];\r\nvacation :days 3 :subject \"Away\" :from \"me@example.com\" :addresses [\"me@example.com\"] \"I am away.\";\r\n"

// TestMigrationOnTheFirstFilterWrite: until the first write the old reply is
// untouched (a Check writes nothing); the first filter save moves everything to
// "mailroom", keeps the reply working, and deletes the old script only because
// it is exactly what Mailroom stored.
func TestMigrationOnTheFirstFilterWrite(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	f := newFakeServer(t, sievetest.Script{Name: LegacyScriptName, Body: oldReplyBody, Active: true})
	m := h.manager(f, c)
	userID, accountID := h.seed(t, "migadu")
	ctx := context.Background()
	h.legacyReply(t, f, userID, accountID, oldReplyBody)

	// Before any write: the reply is checked in place and nothing is written.
	ov, err := m.Check(ctx, userID, accountID)
	if err != nil || ov.ServerState != "active" {
		t.Fatalf("legacy check: %+v %v", ov.OutOfOffice, err)
	}
	if f.WriteAttempts() != 0 {
		t.Fatalf("a check wrote to the server %d times", f.WriteAttempts())
	}
	if _, ok := ours(f); ok {
		t.Fatal("the new script appeared before any write")
	}
	if err := m.Reconcile(ctx, userID, accountID); err != nil || f.WriteAttempts() != 0 {
		t.Fatalf("a timer before the first write: %v, %d writes", err, f.WriteAttempts())
	}

	news := h.folder(t, userID, accountID, "News")
	v, err := m.SetFilters(ctx, userID, accountID, []serverfilter.Filter{moveFilter(news, "news@example.com")})
	if err != nil || v.ServerState != "active" || v.LegacyKept {
		t.Fatalf("migrating write: %+v %v", v, err)
	}
	sc, ok := ours(f)
	if !ok || !sc.Active || !strings.Contains(sc.Body, "vacation :days 3") || !strings.Contains(sc.Body, "fileinto") {
		t.Fatalf("new script lacks the reply or the filter:\n%s", sc.Body)
	}
	if strings.Index(sc.Body, "vacation") > strings.Index(sc.Body, "# Filter 1") {
		t.Error("the reply must come first")
	}
	if _, there := get(f, LegacyScriptName); there {
		t.Fatal("the old script was not deleted although it was exactly what Mailroom stored")
	}
	assertImportedUntouched(t, f)
	if h.count(t, `SELECT count(*) FROM app.out_of_office WHERE account_id = $1 AND installed_sha256 = $2 AND server_state = 'active'`,
		accountID.String(), shaOf(sc.Body)) != 1 {
		t.Error("the reply's row does not point at the new script")
	}
	if h.count(t, `SELECT count(*) FROM app.server_script WHERE account_id = $1 AND legacy_sha256 IS NULL AND NOT legacy_kept`, accountID.String()) != 1 {
		t.Error("the script row still carries the old SHA-256")
	}
}

// TestMigrationLeavesAnEditedOldScriptInPlace: edited outside Mailroom, it is
// left in place, inactive, and the view says so.
func TestMigrationLeavesAnEditedOldScriptInPlace(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	edited := oldReplyBody + "# my own tweak\r\n"
	f := newFakeServer(t, sievetest.Script{Name: LegacyScriptName, Body: edited, Active: true})
	m := h.manager(f, c)
	userID, accountID := h.seed(t, "migadu")
	ctx := context.Background()
	h.legacyReply(t, f, userID, accountID, oldReplyBody) // recorded: the unedited body
	news := h.folder(t, userID, accountID, "News")

	// The reply drifted: Check says "modified" and still writes nothing.
	if ov, _ := m.Check(ctx, userID, accountID); ov.ServerState != "modified" {
		t.Fatalf("edited legacy script: %+v", ov.OutOfOffice)
	}
	v, err := m.SetFilters(ctx, userID, accountID, []serverfilter.Filter{moveFilter(news, "news@example.com")})
	if err != nil || !v.LegacyKept {
		t.Fatalf("view = %+v, %v", v, err)
	}
	old, there := get(f, LegacyScriptName)
	if !there || old.Active || old.Body != edited {
		t.Fatalf("the edited script: %+v present %v", old, there)
	}
	if sc, _ := ours(f); !sc.Active {
		t.Fatal("the new script is not active")
	}
	// The reply's own object reports it too.
	ov, _ := m.Get(ctx, userID, accountID)
	if !ov.LegacyKept {
		t.Error("the out-of-office view does not report the kept script")
	}
}

// TestFiltersTooLargeSavesNothing: over MAXSCRIPTSIZE the save is refused with
// the byte counts, nothing is put on the server and the stored list is unchanged.
func TestFiltersTooLargeSavesNothing(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	f := sievetest.New(t, sievetest.Options{
		Username: "me@example.com", Password: "pw", AllowWrites: true, MaxScriptSize: 900,
		Scripts: []sievetest.Script{{Name: "imported", Body: importedBody}},
	})
	m := h.manager(f, c)
	userID, accountID := h.seed(t, "migadu")
	ctx := context.Background()
	news := h.folder(t, userID, accountID, "News")

	if _, err := m.SetFilters(ctx, userID, accountID, []serverfilter.Filter{moveFilter(news, "a@example.com")}); err != nil {
		t.Fatalf("a small list: %v", err)
	}
	var big []serverfilter.Filter
	for i := 0; i < 8; i++ {
		big = append(big, moveFilter(news, fmt.Sprintf("sender-number-%d@example.com", i)))
	}
	puts := f.VerbCount("PUTSCRIPT")
	_, err := m.SetFilters(ctx, userID, accountID, big)
	if !errors.Is(err, ErrFiltersTooLarge) || !strings.Contains(err.Error(), "the server allows 900") {
		t.Fatalf("err = %v", err)
	}
	if f.VerbCount("PUTSCRIPT") != puts {
		t.Fatal("an oversize script reached PUTSCRIPT")
	}
	got, _ := m.GetFilters(ctx, userID, accountID)
	if len(got.Filters) != 1 {
		t.Fatalf("the stored list changed: %d filters", len(got.Filters))
	}
}

// TestFiltersNeedTheServersExtensions: no imap4flags, no save, in a sentence.
func TestFiltersNeedTheServersExtensions(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	f := sievetest.New(t, sievetest.Options{
		Username: "me@example.com", Password: "pw", AllowWrites: true, Sieve: "fileinto vacation",
		Scripts: []sievetest.Script{{Name: "imported", Body: importedBody}},
	})
	m := h.manager(f, c)
	userID, accountID := h.seed(t, "migadu")
	news := h.folder(t, userID, accountID, "News")
	_, err := m.SetFilters(context.Background(), userID, accountID, []serverfilter.Filter{moveFilter(news, "a@example.com")})
	if !errors.Is(err, ErrUnsupportedExtension) || !strings.Contains(err.Error(), "imap4flags") {
		t.Fatalf("err = %v", err)
	}
	if f.WriteAttempts() != 0 || h.count(t, `SELECT count(*) FROM app.server_filters WHERE account_id = $1`, accountID.String()) != 0 {
		t.Fatal("something was written or saved")
	}
}

// TestFilterDriftIsRecordedNotRepaired.
func TestFilterDriftIsRecordedNotRepaired(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	f := newFakeServer(t)
	m := h.manager(f, c)
	userID, accountID := h.seed(t, "migadu")
	ctx := context.Background()
	news := h.folder(t, userID, accountID, "News")
	if _, err := m.SetFilters(ctx, userID, accountID, []serverfilter.Filter{moveFilter(news, "a@example.com")}); err != nil {
		t.Fatal(err)
	}
	f.Replace(ScriptName, "keep;\r\n")
	v, err := m.CheckFilters(ctx, userID, accountID)
	if err != nil || v.ServerState != "modified" || v.ServerDetail == "" {
		t.Fatalf("after an edit: %+v %v", v, err)
	}
	f.Activate("imported")
	writes := f.WriteAttempts()
	v, _ = m.CheckFilters(ctx, userID, accountID)
	if v.ServerState != "displaced" || !strings.Contains(v.ServerDetail, `"imported"`) {
		t.Fatalf("after a switch: %+v", v)
	}
	f.Activate("")
	if v, _ = m.CheckFilters(ctx, userID, accountID); v.ServerState != "missing" {
		t.Fatalf("after deactivation: %+v", v)
	}
	if f.WriteAttempts() != writes {
		t.Fatal("a check wrote to the server")
	}
}

// TestReplyWindowEndKeepsTheFilters: when the reply's window closes the script
// is rewritten without the reply, and the filters keep running.
func TestReplyWindowEndKeepsTheFilters(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	f := newFakeServer(t)
	m := h.manager(f, c)
	userID, accountID := h.seed(t, "migadu")
	ctx := context.Background()
	news := h.folder(t, userID, accountID, "News")
	if _, err := m.SetFilters(ctx, userID, accountID, []serverfilter.Filter{moveFilter(news, "a@example.com")}); err != nil {
		t.Fatal(err)
	}
	in := onInput(c)
	if _, err := m.Set(ctx, userID, accountID, in); err != nil {
		t.Fatal(err)
	}
	c.t = *in.To
	if err := m.Reconcile(ctx, userID, accountID); err != nil {
		t.Fatal(err)
	}
	sc, ok := ours(f)
	if !ok || !sc.Active || strings.Contains(sc.Body, "vacation") || !strings.Contains(sc.Body, "fileinto") {
		t.Fatalf("after the window: %+v", sc)
	}
	ov, _ := m.Get(ctx, userID, accountID)
	if ov.Enabled || ov.ServerState != "off" {
		t.Fatalf("reply row after the window: %+v", ov.OutOfOffice)
	}
	fv, _ := m.GetFilters(ctx, userID, accountID)
	if fv.ServerState != "active" {
		t.Fatalf("filters state after the window: %s", fv.ServerState)
	}
}

// TestReplyWindowEndWhileDisplacedWritesNothing: the reply and filters are in
// our script, then the user activates their own webmail script. At the end of
// the window the timer must not install, activate or retry for ever: it records
// what it found, turns the reply off, and leaves the server alone (the script's
// own date guard already stops the reply).
func TestReplyWindowEndWhileDisplacedWritesNothing(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	f := newFakeServer(t, sievetest.Script{Name: "webmail", Body: "keep;\r\n"})
	m := h.manager(f, c)
	userID, accountID := h.seed(t, "migadu")
	ctx := context.Background()
	news := h.folder(t, userID, accountID, "News")
	if _, err := m.SetFilters(ctx, userID, accountID, []serverfilter.Filter{moveFilter(news, "a@example.com")}); err != nil {
		t.Fatal(err)
	}
	in := onInput(c)
	if _, err := m.Set(ctx, userID, accountID, in); err != nil {
		t.Fatal(err)
	}
	f.Activate("webmail")
	writes := f.WriteAttempts()
	c.t = *in.To
	if err := m.Reconcile(ctx, userID, accountID); err != nil {
		t.Fatalf("a displaced script is recorded, not an error to retry: %v", err)
	}
	if f.WriteAttempts() != writes {
		t.Fatalf("the timer wrote to the server: %v", f.Verbs())
	}
	if sc, _ := get(f, "webmail"); !sc.Active {
		t.Fatal("the user's script is no longer active")
	}
	if sc, _ := ours(f); sc.Active {
		t.Fatal("the timer activated our script")
	}
	ov, _ := m.Get(ctx, userID, accountID)
	if ov.Enabled {
		t.Fatalf("the reply outlived its window: %+v", ov.OutOfOffice)
	}
	fv, _ := m.GetFilters(ctx, userID, accountID)
	if fv.ServerState != "displaced" {
		t.Fatalf("filters state = %s, want displaced", fv.ServerState)
	}
}

// TestReplyWindowEndNeverActivatesFiltersSavedWhileBlocked: filters saved while
// another script was active are "not on the server". The user then switches that
// script off but does not save again. The window's end must not put the filters
// live: only a Save does that (ADR-057 §7).
func TestReplyWindowEndNeverActivatesFiltersSavedWhileBlocked(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	f := newFakeServer(t, sievetest.Script{Name: "webmail", Body: "keep;\r\n"})
	m := h.manager(f, c)
	userID, accountID := h.seed(t, "migadu")
	ctx := context.Background()
	news := h.folder(t, userID, accountID, "News")
	in := onInput(c)
	if _, err := m.Set(ctx, userID, accountID, in); err != nil {
		t.Fatal(err)
	}
	f.Activate("webmail")
	v, err := m.SetFilters(ctx, userID, accountID, []serverfilter.Filter{moveFilter(news, "a@example.com")})
	if err != nil || v.ServerState != "not_on_server" {
		t.Fatalf("save while blocked: %+v %v", v, err)
	}
	f.Activate("")
	setActive := f.VerbCount("SETACTIVE")
	writes := f.WriteAttempts()
	c.t = *in.To
	if err := m.Reconcile(ctx, userID, accountID); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if f.VerbCount("SETACTIVE") != setActive || f.WriteAttempts() != writes {
		t.Fatalf("the timer wrote or activated: %v", f.Verbs())
	}
	if sc, _ := ours(f); sc.Active {
		t.Fatal("the filters went live without a Save")
	}
	ov, _ := m.Get(ctx, userID, accountID)
	if ov.Enabled {
		t.Fatalf("the reply outlived its window: %+v", ov.OutOfOffice)
	}
}

// TestEmptyListClearsAStaleRefusal: a list that was refused and is now emptied
// no longer reports the old "script X is active" sentence.
func TestEmptyListClearsAStaleRefusal(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	f := newFakeServer(t, sievetest.Script{Name: "webmail", Body: "keep;\r\n", Active: true})
	m := h.manager(f, c)
	userID, accountID := h.seed(t, "migadu")
	ctx := context.Background()
	news := h.folder(t, userID, accountID, "News")
	if v, err := m.SetFilters(ctx, userID, accountID, []serverfilter.Filter{moveFilter(news, "a@example.com")}); err != nil || v.ServerState != "not_on_server" {
		t.Fatalf("save while blocked: %+v %v", v, err)
	}
	v, err := m.SetFilters(ctx, userID, accountID, []serverfilter.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if v.ServerState != "off" || v.ServerDetail != "" {
		t.Fatalf("after emptying: state=%s detail=%q", v.ServerState, v.ServerDetail)
	}
	if f.WriteAttempts() != 0 {
		t.Fatalf("emptying a list that was never on the server wrote to it: %v", f.Verbs())
	}
}

// TestFiltersIsolation: another user's account is "not found", and /check never
// dials its provider.
func TestFiltersIsolation(t *testing.T) {
	h := newHarness(t)
	c := &clock{t: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)}
	f := newFakeServer(t)
	m := h.manager(f, c)
	a, aAcct := h.seed(t, "migadu")
	b, _ := h.seed(t, "migadu")
	ctx := context.Background()
	if _, err := m.GetFilters(ctx, b, aAcct); !errors.Is(err, store.ErrAccountNotFound) {
		t.Errorf("get: %v", err)
	}
	if _, err := m.CheckFilters(ctx, b, aAcct); !errors.Is(err, store.ErrAccountNotFound) {
		t.Errorf("check: %v", err)
	}
	if _, err := m.SetFilters(ctx, b, aAcct, nil); !errors.Is(err, store.ErrAccountNotFound) {
		t.Errorf("set: %v", err)
	}
	if len(f.Verbs()) != 0 {
		t.Errorf("the server was contacted: %v", f.Verbs())
	}
	list, _ := m.ListFilters(ctx, b)
	if len(list) != 1 || list[0].AccountID == aAcct {
		t.Errorf("list: %+v", list)
	}
	_ = a
}
