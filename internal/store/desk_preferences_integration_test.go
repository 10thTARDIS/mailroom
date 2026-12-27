// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// Integration coverage for the desk's two settings surfaces (#442 increment 1,
// migration 00046): default materialization with a created change row, an
// actual update with exactly one updated row, a no-op with none, and an
// out-of-range value surfacing as a typed error without poisoning the
// transaction.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestDeskAndClientPreferencesMaterialiseAndUpdate(t *testing.T) {
	h := newHarness(t)
	s := h.appStore()
	ctx := context.Background()
	u := seedUser(t, h.super, "prefs-"+NewULID().String())
	userID := mustULID(t, u.ID)

	// The fixture seeds one row of each directly (so the RLS inventory has
	// one); delete both so the store's OWN materialization path — not the
	// fixture — is what this test actually exercises.
	if _, err := h.super.Exec(ctx, `DELETE FROM app.desk_preferences WHERE user_id = $1`, u.ID); err != nil {
		t.Fatalf("clear fixture desk preferences: %v", err)
	}
	if _, err := h.super.Exec(ctx, `DELETE FROM app.client_preferences WHERE user_id = $1`, u.ID); err != nil {
		t.Fatalf("clear fixture client preferences: %v", err)
	}

	// --- Desk preferences ---
	var deskBefore, deskAfterGet, deskAfterUpdate, deskAfterNoop int64
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		var e error
		if deskBefore, e = tx.ChangeState(ctx, ObjectDeskPreferences); e != nil {
			return e
		}
		got, e := tx.GetDeskPreferences(ctx)
		if e != nil {
			return e
		}
		if got.LineThreshold != 0.5 || got.DrawerDefaultDays != 30 || got.TrayNagDays != 7 {
			t.Errorf("materialised defaults = %+v, want the schema defaults", got)
		}
		if got.DrawerSweepEnabled {
			t.Error("DrawerSweepEnabled materialised true, want false — the drawer sweep's master " +
				"switch (migration 00048, #443) defaults OFF")
		}
		deskAfterGet, e = tx.ChangeState(ctx, ObjectDeskPreferences)
		return e
	}); err != nil {
		t.Fatalf("get desk preferences: %v", err)
	}
	if deskAfterGet-deskBefore != 1 {
		t.Errorf("materialising desk preferences appended %d change rows, want 1", deskAfterGet-deskBefore)
	}

	newThreshold := float32(0.7)
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		return tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{LineThreshold: &newThreshold})
	}); err != nil {
		t.Fatalf("update desk preferences: %v", err)
	}
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		var e error
		deskAfterUpdate, e = tx.ChangeState(ctx, ObjectDeskPreferences)
		return e
	}); err != nil {
		t.Fatalf("read state: %v", err)
	}
	if deskAfterUpdate-deskAfterGet != 1 {
		t.Errorf("update appended %d change rows, want 1", deskAfterUpdate-deskAfterGet)
	}

	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		return tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{LineThreshold: &newThreshold})
	}); err != nil {
		t.Fatalf("no-op update desk preferences: %v", err)
	}
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		var e error
		deskAfterNoop, e = tx.ChangeState(ctx, ObjectDeskPreferences)
		return e
	}); err != nil {
		t.Fatalf("read state: %v", err)
	}
	if deskAfterNoop != deskAfterUpdate {
		t.Errorf("a no-op patch appended %d change rows, want 0", deskAfterNoop-deskAfterUpdate)
	}

	badThreshold := float32(2.0)
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		e := tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{LineThreshold: &badThreshold})
		if !errors.Is(e, ErrDeskPreferencesInvalid) {
			return fmt.Errorf("out-of-range threshold: %v, want ErrDeskPreferencesInvalid", e)
		}
		// The transaction must still be usable: a real read in the SAME tx.
		_, e = tx.GetDeskPreferences(ctx)
		return e
	}); err != nil {
		t.Fatalf("invalid value recovery: %v", err)
	}

	// DrawerSweepEnabled round-trips the same way: an update flipping it
	// appends exactly one DeskPreferences updated row, and a no-op appends
	// none — the negative control that the master switch is a real,
	// change_log-visible field and not decoration (mailroom#443).
	sweepOn := true
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		return tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{DrawerSweepEnabled: &sweepOn})
	}); err != nil {
		t.Fatalf("enable drawer sweep: %v", err)
	}
	var deskAfterSweepOn int64
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		var e error
		deskAfterSweepOn, e = tx.ChangeState(ctx, ObjectDeskPreferences)
		return e
	}); err != nil {
		t.Fatalf("read state: %v", err)
	}
	if deskAfterSweepOn-deskAfterNoop != 1 {
		t.Errorf("enabling the drawer sweep appended %d change rows, want 1", deskAfterSweepOn-deskAfterNoop)
	}
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		got, e := tx.GetDeskPreferences(ctx)
		if e != nil {
			return e
		}
		if !got.DrawerSweepEnabled {
			t.Error("DrawerSweepEnabled after enabling = false, want true")
		}
		return nil
	}); err != nil {
		t.Fatalf("read desk preferences: %v", err)
	}

	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		return tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{DrawerSweepEnabled: &sweepOn})
	}); err != nil {
		t.Fatalf("no-op update drawer sweep: %v", err)
	}
	var deskAfterSweepNoop int64
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		var e error
		deskAfterSweepNoop, e = tx.ChangeState(ctx, ObjectDeskPreferences)
		return e
	}); err != nil {
		t.Fatalf("read state: %v", err)
	}
	if deskAfterSweepNoop != deskAfterSweepOn {
		t.Errorf("a no-op DrawerSweepEnabled patch appended %d change rows, want 0", deskAfterSweepNoop-deskAfterSweepOn)
	}

	// --- Client preferences ---
	var clientBefore, clientAfterGet, clientAfterUpdate, clientAfterNoop int64
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		var e error
		if clientBefore, e = tx.ChangeState(ctx, ObjectClientPreferences); e != nil {
			return e
		}
		got, e := tx.GetClientPreferences(ctx, ClientWeb)
		if e != nil {
			return e
		}
		if got.Theme != "system" || got.Density != "normal" || got.MessageOpens != "beside" || got.PaneSplitPct != 58 {
			t.Errorf("materialised defaults = %+v, want the schema defaults", got)
		}
		clientAfterGet, e = tx.ChangeState(ctx, ObjectClientPreferences)
		return e
	}); err != nil {
		t.Fatalf("get client preferences: %v", err)
	}
	if clientAfterGet-clientBefore != 1 {
		t.Errorf("materialising client preferences appended %d change rows, want 1", clientAfterGet-clientBefore)
	}

	newTheme := "dark"
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		return tx.UpdateClientPreferences(ctx, ClientWeb, ClientPreferencesPatch{Theme: &newTheme})
	}); err != nil {
		t.Fatalf("update client preferences: %v", err)
	}
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		var e error
		clientAfterUpdate, e = tx.ChangeState(ctx, ObjectClientPreferences)
		return e
	}); err != nil {
		t.Fatalf("read state: %v", err)
	}
	if clientAfterUpdate-clientAfterGet != 1 {
		t.Errorf("update appended %d change rows, want 1", clientAfterUpdate-clientAfterGet)
	}

	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		return tx.UpdateClientPreferences(ctx, ClientWeb, ClientPreferencesPatch{Theme: &newTheme})
	}); err != nil {
		t.Fatalf("no-op update client preferences: %v", err)
	}
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		var e error
		clientAfterNoop, e = tx.ChangeState(ctx, ObjectClientPreferences)
		return e
	}); err != nil {
		t.Fatalf("read state: %v", err)
	}
	if clientAfterNoop != clientAfterUpdate {
		t.Errorf("a no-op patch appended %d change rows, want 0", clientAfterNoop-clientAfterUpdate)
	}

	badPct := 5
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		e := tx.UpdateClientPreferences(ctx, ClientWeb, ClientPreferencesPatch{PaneSplitPct: &badPct})
		if !errors.Is(e, ErrClientPreferencesInvalid) {
			return fmt.Errorf("out-of-range pane split: %v, want ErrClientPreferencesInvalid", e)
		}
		_, e = tx.GetClientPreferences(ctx, ClientWeb)
		return e
	}); err != nil {
		t.Fatalf("invalid value recovery: %v", err)
	}
}

// ArchiveMarksRead (#393, migration 00113): materializes true, one change row
// for a real change, none for a repeat.
func TestDeskPreferencesArchiveMarksRead(t *testing.T) {
	h := newHarness(t)
	s := h.appStore()
	ctx := context.Background()
	u := seedUser(t, h.super, "archread-"+NewULID().String())
	userID := mustULID(t, u.ID)

	state := func() int64 {
		var n int64
		if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
			var e error
			n, e = tx.ChangeState(ctx, ObjectDeskPreferences)
			return e
		}); err != nil {
			t.Fatalf("state: %v", err)
		}
		return n
	}
	get := func() bool {
		var v bool
		if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
			p, e := tx.GetDeskPreferences(ctx)
			v = p.ArchiveMarksRead
			return e
		}); err != nil {
			t.Fatalf("get: %v", err)
		}
		return v
	}
	update := func(v bool) {
		if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
			return tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{ArchiveMarksRead: &v})
		}); err != nil {
			t.Fatalf("update: %v", err)
		}
	}
	if !get() {
		t.Fatal("ArchiveMarksRead defaults false, want true")
	}
	before := state()
	update(false)
	if get() {
		t.Error("ArchiveMarksRead still true after switching off")
	}
	if d := state() - before; d != 1 {
		t.Errorf("a real change appended %d change rows, want 1", d)
	}
	before = state()
	update(false)
	if d := state() - before; d != 0 {
		t.Errorf("a no-op appended %d change rows, want 0", d)
	}
}

// ReadReceiptPolicy (#417, migration 00117): materializes "never", one change
// row for a real change, none for a repeat, and the CHECK refuses other values
// without poisoning the transaction.
func TestDeskPreferencesReadReceiptPolicy(t *testing.T) {
	h := newHarness(t)
	s := h.appStore()
	ctx := context.Background()
	u := seedUser(t, h.super, "rcpt-"+NewULID().String())
	userID := mustULID(t, u.ID)

	state := func() int64 {
		var n int64
		if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
			var e error
			n, e = tx.ChangeState(ctx, ObjectDeskPreferences)
			return e
		}); err != nil {
			t.Fatalf("state: %v", err)
		}
		return n
	}
	get := func() string {
		var v string
		if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
			p, e := tx.GetDeskPreferences(ctx)
			v = p.ReadReceiptPolicy
			return e
		}); err != nil {
			t.Fatalf("get: %v", err)
		}
		return v
	}
	update := func(v string) error {
		return s.UserTx(ctx, userID, func(tx *UserTx) error {
			return tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{ReadReceiptPolicy: &v})
		})
	}
	if got := get(); got != ReadReceiptNever {
		t.Fatalf("ReadReceiptPolicy defaults %q, want never", got)
	}
	before := state()
	if err := update(ReadReceiptAsk); err != nil {
		t.Fatal(err)
	}
	if got := get(); got != ReadReceiptAsk {
		t.Errorf("ReadReceiptPolicy = %q after setting ask", got)
	}
	if d := state() - before; d != 1 {
		t.Errorf("a real change appended %d change rows, want 1", d)
	}
	before = state()
	if err := update(ReadReceiptAsk); err != nil {
		t.Fatal(err)
	}
	if d := state() - before; d != 0 {
		t.Errorf("a no-op appended %d change rows, want 0", d)
	}
	if err := update("always"); !errors.Is(err, ErrDeskPreferencesInvalid) {
		t.Errorf("update(always) = %v, want ErrDeskPreferencesInvalid", err)
	}
	if got := get(); got != ReadReceiptAsk {
		t.Errorf("a refused value changed the setting to %q", got)
	}
}

// Language (#298, migration 00118): NULL by default, one change row for a real
// change and none for a repeat, set back to NULL, DeskLanguage reads it without
// creating the row, the CHECK refuses a malformed tag without poisoning the
// transaction, and the pseudo-locale is allowed.
func TestDeskPreferencesLanguage(t *testing.T) {
	h := newHarness(t)
	s := h.appStore()
	ctx := context.Background()
	u := seedUser(t, h.super, "lang-"+NewULID().String())
	userID := mustULID(t, u.ID)

	state := func() int64 {
		var n int64
		if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
			var e error
			n, e = tx.ChangeState(ctx, ObjectDeskPreferences)
			return e
		}); err != nil {
			t.Fatalf("state: %v", err)
		}
		return n
	}
	deskLanguage := func() string {
		var v string
		if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
			var e error
			v, e = tx.DeskLanguage(ctx)
			return e
		}); err != nil {
			t.Fatalf("DeskLanguage: %v", err)
		}
		return v
	}
	set := func(v *string) error {
		return s.UserTx(ctx, userID, func(tx *UserTx) error {
			return tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{SetLanguage: true, Language: v})
		})
	}
	str := func(v string) *string { return &v }

	// No preferences row yet: the read says "none" and creates nothing. seedUser
	// writes a preferences row for every seeded user (the RLS suite needs rows
	// to probe), so remove it first; otherwise the premise is false.
	if _, err := h.super.Exec(ctx, `DELETE FROM app.desk_preferences WHERE user_id = $1`, userID.String()); err != nil {
		t.Fatalf("remove the seeded preferences row: %v", err)
	}
	before := state()
	if got := deskLanguage(); got != "" {
		t.Fatalf("DeskLanguage with no row = %q, want empty", got)
	}
	if d := state() - before; d != 0 {
		t.Errorf("reading the language appended %d change rows, want 0", d)
	}
	var created int
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		return tx.tx.QueryRow(ctx, `SELECT count(*) FROM app.desk_preferences WHERE user_id = $1`, userID.String()).Scan(&created)
	}); err != nil || created != 0 {
		t.Errorf("reading the language created %d rows (err %v), want none", created, err)
	}

	before = state()
	if err := set(str("pt-BR")); err != nil {
		t.Fatal(err)
	}
	if got := deskLanguage(); got != "pt-BR" {
		t.Errorf("DeskLanguage = %q after setting pt-BR", got)
	}
	// Materializing the row and the change are in one transaction: at most the
	// created row plus the update, never more.
	if d := state() - before; d < 1 || d > 2 {
		t.Errorf("setting the language appended %d change rows, want 1 (or 2 with the row's creation)", d)
	}
	before = state()
	if err := set(str("pt-BR")); err != nil {
		t.Fatal(err)
	}
	if d := state() - before; d != 0 {
		t.Errorf("a repeat appended %d change rows, want 0", d)
	}
	before = state()
	if err := set(nil); err != nil {
		t.Fatal(err)
	}
	if got := deskLanguage(); got != "" {
		t.Errorf("DeskLanguage = %q after clearing, want empty", got)
	}
	if d := state() - before; d != 1 {
		t.Errorf("clearing appended %d change rows, want 1", d)
	}
	if err := set(str("pseudo")); err != nil {
		t.Errorf("the pseudo-locale was refused: %v", err)
	}
	for _, bad := range []string{"english", "PT-br", "pt_BR", "", "x", "de de", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"} {
		if err := set(str(bad)); !errors.Is(err, ErrDeskPreferencesInvalid) {
			t.Errorf("set(%q) = %v, want ErrDeskPreferencesInvalid", bad, err)
		}
	}
	if got := deskLanguage(); got != "pseudo" {
		t.Errorf("a refused value changed the setting to %q", got)
	}
}

// Shortcuts (#368): the defaults, a round trip, one change row for a real change and
// none for a repeat (jsonb ignores key order), and a shape the CHECK refuses without
// costing the transaction.
func TestDeskPreferencesShortcuts(t *testing.T) {
	h := newHarness(t)
	s := h.appStore()
	ctx := context.Background()
	userID := mustULID(t, seedUser(t, h.super, "keys-"+NewULID().String()).ID)

	get := func() Shortcuts {
		var p DeskPreferences
		if err := s.UserTx(ctx, userID, func(tx *UserTx) (err error) {
			p, err = tx.GetDeskPreferences(ctx)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return p.Shortcuts
	}
	changes := func() (n int) {
		if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
			return tx.tx.QueryRow(ctx, `SELECT count(*) FROM app.change_log WHERE object_type = 'DeskPreferences'`).Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	set := func(v Shortcuts) error {
		return s.UserTx(ctx, userID, func(tx *UserTx) error {
			return tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{Shortcuts: &v})
		})
	}
	if got := get(); !got.SingleKey || len(got.Keys) != 0 {
		t.Fatalf("default shortcuts = %+v, want single keys on and nothing changed", got)
	}
	y := "y"
	before := changes()
	for range 2 {
		if err := set(Shortcuts{SingleKey: false, Keys: map[string]*string{"mail.mute": nil, "mail.archive": &y}}); err != nil {
			t.Fatal(err)
		}
	}
	if d := changes() - before; d != 1 {
		t.Errorf("a change and its repeat appended %d change rows, want 1", d)
	}
	got := get()
	mute, muteSet := got.Keys["mail.mute"]
	if got.SingleKey || len(got.Keys) != 2 || got.Keys["mail.archive"] == nil || *got.Keys["mail.archive"] != "y" || !muteSet || mute != nil {
		t.Errorf("shortcuts after the write = %+v", got)
	}
	if err := set(Shortcuts{SingleKey: true}); err != nil {
		t.Errorf("a reset with no map was refused: %v", err)
	}
	if got := get(); !got.SingleKey || len(got.Keys) != 0 {
		t.Errorf("shortcuts after a reset = %+v", got)
	}
	long := strings.Repeat("k", 9000)
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		if err := tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{Shortcuts: &Shortcuts{Keys: map[string]*string{long: nil}}}); !errors.Is(err, ErrDeskPreferencesInvalid) {
			t.Errorf("an oversized setting: %v, want ErrDeskPreferencesInvalid", err)
		}
		_, err := tx.GetDeskPreferences(ctx)
		return err
	}); err != nil {
		t.Errorf("the refused write cost the transaction: %v", err)
	}
}
