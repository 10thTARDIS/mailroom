// SPDX-License-Identifier: AGPL-3.0-only

package syncrunner

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/mailsync"
	"mailroom/internal/oauthmail"
	"mailroom/internal/onboarding"
	"mailroom/internal/store"
)

func gmailOAuthAccount(t *testing.T, master []byte, userID ulid.ULID) store.Account {
	t.Helper()
	ct, err := onboarding.SealCredentials(master, userID, onboarding.Credentials{
		IMAPUsername: "you@example.com",
		OAuth:        &onboarding.OAuthSecret{Provider: "google", RefreshToken: "1//refresh"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return store.Account{ID: ulid.Make(), Name: "gmail", IMAPHost: "imap.gmail.com", IMAPPort: 993,
		AuthKind: "oauth2", ProviderProfile: "gmail", AuthState: store.OAuthStateActive,
		CredentialsCT: ct, SyncEnabled: true}
}

func liftedHold(string, string) (string, string, bool) { return "", "", false }

// heldHold is the Gmail sync hold as it stood before v1.108, injected.
func heldHold(authKind, profile string) (string, string, bool) {
	if authKind == "oauth2" && profile == "gmail" {
		return oauthmail.SyncHoldGmailPending, oauthmail.SyncHoldGmailPendingMessage, true
	}
	return "", "", false
}

// THE GMAIL SYNC HOLD IS LIFTED (#3, ADR-047 §8, v1.108). With the shipped
// default resolver a Gmail OAuth account is prepared on the Gmail sync model:
// the daily budget, the label sweep, and the census-first first pass. The hold
// machinery stays behind the one switch, so a hold injected with WithSyncHold
// is still refused where every dial is prepared (ErrSyncHeld). Writeback is a
// separate switch and is STILL held: that is pinned here too, so lifting sync
// cannot silently lift it.
func TestResolverGmailHoldAndModel(t *testing.T) {
	if !oauthmail.GmailSyncReady {
		t.Fatal("this release ships Gmail sync (GmailSyncReady=true)")
	}
	if oauthmail.GmailWritebackReady || store.GmailWritebackReady {
		t.Fatal("Gmail sync is live but writeback must stay held (GmailWritebackReady=false in oauthmail and store)")
	}
	master := testMasterKey()
	userID := ulid.Make()
	acct := gmailOAuthAccount(t, master, userID)
	tokens := &fakeTokens{tok: "ya29.access"}

	// The default resolver: the hold is lifted, the account gets the model.
	req, err := NewCredentialResolver(fakeKeys{master}, WithAccessTokens(tokens)).
		Prepare(context.Background(), userID, acct)
	if err != nil {
		t.Fatalf("default resolver, Gmail sync ready: %v", err)
	}
	if req.Gmail == nil {
		t.Fatal("a Gmail OAuth account did not get the Gmail sync model")
	}
	if !req.Gmail.CensusFirst {
		t.Error("the census-first gate is off for a Gmail account: its first import would download before the size is shown")
	}

	// The switch is still wired through the last door: an injected hold refuses.
	_, err = NewCredentialResolver(fakeKeys{master}, WithAccessTokens(tokens), WithSyncHold(heldHold)).
		Prepare(context.Background(), userID, acct)
	if !errors.Is(err, ErrSyncHeld) {
		t.Fatalf("injected hold: Prepare = %v, want ErrSyncHeld", err)
	}
	if req.Gmail.DailyBudgetBytes != mailsync.DefaultGmailDailyBudget || req.Gmail.LabelSweepInterval != mailsync.DefaultGmailLabelSweepInterval {
		t.Errorf("defaults = %+v", *req.Gmail)
	}
	req, _ = NewCredentialResolver(fakeKeys{master}, WithAccessTokens(tokens), WithSyncHold(liftedHold),
		WithGmailSync(123, 0)).Prepare(context.Background(), userID, acct)
	if req.Gmail.DailyBudgetBytes != 123 || req.Gmail.LabelSweepInterval != 0 {
		t.Errorf("configured = %+v", *req.Gmail)
	}
	// There is no unbudgeted Gmail: a non-positive budget keeps the default.
	req, _ = NewCredentialResolver(fakeKeys{master}, WithAccessTokens(tokens), WithSyncHold(liftedHold),
		WithGmailSync(0, time.Hour)).Prepare(context.Background(), userID, acct)
	if req.Gmail.DailyBudgetBytes != mailsync.DefaultGmailDailyBudget {
		t.Errorf("a zero budget disabled the budget: %+v", *req.Gmail)
	}

	// A Gmail account added with an app password stays on the generic path.
	pw := acct
	pw.AuthKind = "password"
	pw.CredentialsCT, _ = onboarding.SealCredentials(master, userID, onboarding.Credentials{IMAPUsername: "u", IMAPPassword: "p"})
	req, err = NewCredentialResolver(fakeKeys{master}).Prepare(context.Background(), userID, pw)
	if err != nil || req.Gmail != nil {
		t.Errorf("password Gmail: err=%v gmail=%v", err, req.Gmail)
	}
}

// A HELD Gmail account (the hold injected) that reaches the runner is never
// handed to the engine, and with the shipped default — Gmail sync ready — it is.
func TestRunnerSyncsGmailOnlyWhileNotHeld(t *testing.T) {
	master := testMasterKey()
	userID := ulid.Make()
	acct := gmailOAuthAccount(t, master, userID)
	syncer := &fakeSyncer{}
	resolver := NewCredentialResolver(fakeKeys{master}, WithAccessTokens(&fakeTokens{tok: "x"}), WithSyncHold(heldHold))
	r := New(&fakeLister{accts: []store.Account{acct}}, syncer, resolver.Prepare)
	sum, _ := r.SyncOnce(context.Background(), userID)
	if syncer.callCount() != 0 {
		t.Errorf("the engine was called %d time(s) for a held Gmail account", syncer.callCount())
	}
	if sum.Failed != 1 || len(sum.Errors) != 1 || !errors.Is(sum.Errors[0].Err, ErrSyncHeld) {
		t.Errorf("summary = %+v", sum)
	}

	// Control: the same account with the shipped default (hold lifted) IS
	// synced, so the zero above is the hold, not a runner that syncs nothing.
	resolver = NewCredentialResolver(fakeKeys{master}, WithAccessTokens(&fakeTokens{tok: "x"}))
	r = New(&fakeLister{accts: []store.Account{acct}}, syncer, resolver.Prepare)
	if _, err := r.SyncOnce(context.Background(), userID); err != nil {
		t.Fatal(err)
	}
	if syncer.callCount() != 1 {
		t.Errorf("lifted hold: engine called %d time(s), want 1", syncer.callCount())
	}
}
