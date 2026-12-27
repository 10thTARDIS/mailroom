// SPDX-License-Identifier: AGPL-3.0-only

package provider

import (
	"context"
	"strings"
	"testing"
	"time"

	"mailroom/internal/xoauth2"
)

// mailFromLine returns the MAIL command the server saw, and fails if there was
// not exactly one.
func mailFromLine(t *testing.T, req SendRequest) string {
	t.Helper()
	srv, host, port := startXOAuth2SMTP(t, "LOGIN XOAUTH2", func(ir string) bool { return ir == wantIR("you@example.com") }, false)
	req.Host, req.Port = host, port
	req.Auth = XOAuth2Auth("you@example.com", xoauth2.StaticToken(smtpTestToken))
	req.RcptTo = []string{"them@example.net"}
	req.Data = []byte("Subject: t\r\n\r\nx\r\n")
	req.Timeout = 5 * time.Second
	req.AllowInsecureNoTLS = true
	if _, err := loopbackSender.Send(context.Background(), req); err != nil {
		t.Fatalf("Send: %v", err)
	}
	_, _, cmds := srv.snapshot()
	var got []string
	for _, c := range cmds {
		if strings.HasPrefix(strings.ToUpper(c), "MAIL") {
			got = append(got, c)
		}
	}
	if len(got) != 1 {
		t.Fatalf("server saw %d MAIL commands (%q), want 1", len(got), cmds)
	}
	return got[0]
}

// RFC 8098 section 2.1: a receipt goes out with the null reverse-path, and an
// ordinary message does not (the negative control: the field is not sticky and
// the ordinary path still names its sender).
func TestNullSenderSendsEmptyReversePath(t *testing.T) {
	if got := mailFromLine(t, SendRequest{MailFrom: "you@example.com", NullSender: true}); !strings.HasPrefix(got, "MAIL FROM:<>") {
		t.Errorf("receipt MAIL command = %q, want MAIL FROM:<>", got)
	}
	if got := mailFromLine(t, SendRequest{MailFrom: "you@example.com"}); !strings.HasPrefix(got, "MAIL FROM:<you@example.com>") {
		t.Errorf("ordinary MAIL command = %q, want MAIL FROM:<you@example.com>", got)
	}
}

// An empty MailFrom is still an error: a null sender is reachable only through
// the typed field.
func TestEmptyMailFromWithoutNullSenderIsRefused(t *testing.T) {
	_, err := loopbackSender.Send(context.Background(), SendRequest{RcptTo: []string{"them@example.net"}, Data: []byte("x")})
	if err == nil || !strings.Contains(err.Error(), "no MAIL FROM") {
		t.Fatalf("err = %v, want the no MAIL FROM refusal", err)
	}
}
