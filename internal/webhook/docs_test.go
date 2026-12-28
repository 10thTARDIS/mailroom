// SPDX-License-Identifier: AGPL-3.0-only

package webhook

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The receiver in docs/webhooks.md is what people copy. It runs here as printed, and gets
// a real request.
func TestTheDocumentedReceiverWorks(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("no python3: the documented receiver would go untested")
		}
		t.Skip("no python3")
	}
	doc, err := os.ReadFile("../../docs/webhooks.md")
	if err != nil {
		t.Fatal(err)
	}
	_, code, found := strings.Cut(string(doc), "```python\n")
	code, _, closed := strings.Cut(code, "\n```\n")
	if !found || !closed {
		t.Fatal("docs/webhooks.md has no python block")
	}
	file := filepath.Join(t.TempDir(), "receiver.py")
	if err := os.WriteFile(file, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()

	secret, err := NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", file)
	cmd.Env = append(os.Environ(), "WEBHOOK_SECRET="+secret, "PORT="+port)
	var errs bytes.Buffer
	cmd.Stderr = &errs
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	for {
		c, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err == nil {
			_ = c.Close()
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("it does not listen: %s", errs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}

	s := NewSender([]string{"localhost:" + port})
	r := Request{Address: "http://localhost:" + port + "/", ID: "01J0A", Body: []byte(`{"type":"mail.received","timestamp":"2026-12-26T09:30:00Z","data":{"emailIds":["01J0M"]}}`), Secrets: []string{secret}}
	send := func(what string, r Request, want int) {
		t.Helper()
		if res, err := s.Send(ctx, r); err != nil || res.Status != want {
			t.Errorf("%s: %+v, %v; want %d", what, res, err, want)
		}
	}
	other, _ := NewSecret()
	forged, both, second := r, r, r
	forged.Secrets = []string{other}
	both.Secrets = []string{other, secret} // as after New secret, before the receiver was changed
	both.ID, second.ID = "01J0B", "01J0C"
	second.Body = []byte(`{"type":"mail.resync","timestamp":"2026-12-26T09:30:00Z","data":{}}`)
	send("another secret", forged, 401)
	send("a real one", r, 204)
	send("the same again", r, 204)
	send("two signatures", both, 204)
	send("a resync", second, 204)

	// The same request with one changed byte, and an old one, each with its own signature.
	raw := func(what string, at time.Time, body string) {
		t.Helper()
		sig, err := Sign([]string{secret}, "01J0D", at, r.Body)
		if err != nil {
			t.Fatal(err)
		}
		q, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:"+port+"/", strings.NewReader(body))
		q.Header.Set("webhook-id", "01J0D")
		q.Header.Set("webhook-timestamp", strconv.FormatInt(at.Unix(), 10))
		q.Header.Set("webhook-signature", sig)
		resp, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if want := map[bool]int{true: 204, false: 401}[what == "unchanged"]; resp.StatusCode != want {
			t.Errorf("%s: %d, want %d", what, resp.StatusCode, want)
		}
	}
	raw("changed", time.Now(), strings.Replace(string(r.Body), "01J0M", "01J0X", 1))
	raw("too old", time.Now().Add(-6*time.Minute), string(r.Body))
	raw("unchanged", time.Now(), string(r.Body))

	// A body it must not wait for, and one connection that says nothing: the next request
	// is answered all the same.
	idle, err := net.Dial("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = idle.Close() }()
	for _, length := range []string{"-1", "99999999", "x"} {
		c, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = c.Write([]byte("POST / HTTP/1.1\r\nHost: x\r\nContent-Length: " + length + "\r\n\r\n"))
		line, err := bufio.NewReader(c).ReadString('\n')
		if err != nil || !strings.Contains(line, " 413 ") {
			t.Errorf("a body of length %s: %q, %v", length, line, err)
		}
		_ = c.Close()
	}

	// It answers first and prints afterwards, each request on a thread of its own, so two lines can
	// change places.
	want := []string{"mail.received ['01J0M']", "mail.received ['01J0M']", "mail.received ['01J0M']", "mail.resync []"}
	var got []string
	for lines := bufio.NewScanner(out); len(got) < len(want) && lines.Scan(); {
		got = append(got, lines.Text())
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("it says %q, want %q; %s", got, want, errs.String())
	}
}
