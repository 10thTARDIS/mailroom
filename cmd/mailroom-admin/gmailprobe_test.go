// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"mailroom/internal/gmailprobe"
	"mailroom/internal/sync"
	"mailroom/internal/sync/gmailtest"
)

const (
	probeTestUser    = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	probeTestAccount = "01ARZ3NDEKTSV4RRFFQ69G5FAW"
)

// --write alone is refused, and refused FIRST: before configuration is loaded
// or anything is dialled (this test has no database and no environment, so a
// run that got past the refusal would fail differently).
func TestGmailProbeWriteNeedsTheSecondFlag(t *testing.T) {
	err := runGmailProbe(context.Background(), []string{"--user-id", probeTestUser, "--account-id", probeTestAccount, "--write"})
	if !errors.Is(err, gmailprobe.ErrNeedsConfirmation) {
		t.Fatalf("--write alone: err = %v, want ErrNeedsConfirmation", err)
	}
	if !strings.Contains(err.Error(), "--i-own-this-throwaway-account") {
		t.Errorf("the refusal does not name the flag: %v", err)
	}
	// Negative control: with both flags the refusal is gone (it then proceeds
	// to load configuration, which fails differently in this environment).
	pa, perr := parseGmailProbeArgs([]string{"--user-id", probeTestUser, "--account-id", probeTestAccount, "--write", "--i-own-this-throwaway-account"})
	if perr != nil || !pa.write || !pa.confirm {
		t.Fatalf("both flags: %+v, %v", pa, perr)
	}
	// And the default is read-only.
	pa, perr = parseGmailProbeArgs([]string{"--user-id", probeTestUser, "--account-id", probeTestAccount})
	if perr != nil || pa.write || pa.confirm {
		t.Fatalf("default flags: %+v, %v", pa, perr)
	}
}

func TestGmailProbeCommandSeamReadOnly(t *testing.T) {
	g := gmailtest.New(t)
	g.StandardMailboxes()
	g.Append("[Gmail]/All Mail", &gmailtest.Message{MsgID: 1, Body: []byte("Subject: a\r\n\r\nhello"), Labels: []string{`\Inbox`, "Work"}})
	cfg := g.Listen(sync.TLSInsecure)
	var out bytes.Buffer
	err := gmailProbe(context.Background(), &out, gmailprobe.Options{
		Address: "you@example.com",
		Dial:    func(ctx context.Context) (sync.ProbeSession, error) { return sync.DialProbe(ctx, cfg) },
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"READ-ONLY", "gmail_probe.capability.condstore=yes", "STATE: NEEDS --write", "gmail_probe.download_limit=not measured"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if m := g.MutatingCommands(); len(m) != 0 {
		t.Errorf("a read-only probe mutated: %v", m)
	}
}

// A write run whose write path stops early still prints its report, and exits
// non-zero.
func TestGmailProbeStoppedRunPrintsAndErrors(t *testing.T) {
	g := gmailtest.New(t)
	g.StandardMailboxes()
	g.NoMove = true // the probe refuses to write without MOVE
	cfg := g.Listen(sync.TLSInsecure)
	var out bytes.Buffer
	err := gmailProbe(context.Background(), &out, gmailprobe.Options{
		Address: "you@example.com", Write: true, ConfirmThrowaway: true, SkipSMTP: true,
		Dial: func(ctx context.Context) (sync.ProbeSession, error) { return sync.DialProbe(ctx, cfg) },
	})
	if err == nil || !strings.Contains(err.Error(), "stopped early") {
		t.Fatalf("err = %v, want a stopped-early error", err)
	}
	if !strings.Contains(out.String(), "== SUMMARY") {
		t.Errorf("the report was not printed:\n%s", out.String())
	}
	if m := g.MutatingCommands(); len(m) != 0 {
		t.Errorf("mutations despite the refusal: %v", m)
	}
}
