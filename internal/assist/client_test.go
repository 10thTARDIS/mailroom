// SPDX-License-Identifier: AGPL-3.0-only

package assist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"mailroom/internal/assist/assisttest"
	"mailroom/internal/egress"
)

func ask(t *testing.T, m *assisttest.Model) (Answer, string, error) {
	t.Helper()
	var heard strings.Builder
	a, err := newOpenAI(m.Local(t, "Here")).Ask(context.Background(),
		Prompt{System: "Be brief.", User: "mail text", MaxTokens: 50}, func(s string) { heard.WriteString(s) })
	return a, heard.String(), err
}

func TestAskStreams(t *testing.T) {
	m := assisttest.New(t)
	a, heard, err := ask(t, m)
	if err != nil || a.Text != "An answer." || heard != a.Text || a.Cut || !a.Connected || a.Tokens == nil || *a.Tokens != 42 {
		t.Fatalf("got %+v, heard %q, %v", a, heard, err)
	}
	reqs := m.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/v1/chat/completions" || reqs[0].Authorization != "" {
		t.Fatalf("requests: %+v", reqs)
	}
	b := reqs[0].Body
	if b["model"] != "test-model" || b["max_tokens"] != 50.0 || b["stream"] != true {
		t.Errorf("body: %v", b)
	}
	for _, k := range []string{"tools", "functions", "tool_choice", "user"} {
		if _, ok := b[k]; ok {
			t.Errorf("the request has %q", k)
		}
	}
}

func TestAskSendsTheKeyAndTheNewerName(t *testing.T) {
	m := assisttest.New(t)
	p := m.Local(t, "Here")
	p.APIKey, p.MaxCompletionTokens = "k", true
	p.Extra = map[string]json.RawMessage{"chat_template_kwargs": json.RawMessage(`{"enable_thinking": false}`)}
	if _, err := newOpenAI(p).Ask(context.Background(), Prompt{MaxTokens: 50}, nil); err != nil {
		t.Fatal(err)
	}
	r := m.Requests()[0]
	if fmt.Sprint(r.Body["chat_template_kwargs"]) != "map[enable_thinking:false]" {
		t.Errorf("extra settings: %v", r.Body)
	}
	_, old := r.Body["max_tokens"]
	_, temp := r.Body["temperature"]
	if r.Authorization != "Bearer k" || r.Body["max_completion_tokens"] != 50.0 || old || temp {
		t.Errorf("request: %+v", r)
	}
}

// An answer that did not finish must not look like one that did, and no error may
// repeat what the provider said: that can be the mail.
func TestAskFailures(t *testing.T) {
	const secret = "the mail itself"
	say := func(typ string, status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", typ)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	}
	for name, setup := range map[string]func(*assisttest.Model){
		"ended early":      func(m *assisttest.Model) { m.Finish = "-" },
		"empty":            func(m *assisttest.Model) { m.Chunks = []string{"\n"}; m.Finish = "length" },
		"filtered":         func(m *assisttest.Model) { m.Finish = "content_filter" },
		"asked for a tool": func(m *assisttest.Model) { m.Finish = "tool_calls" },
		"refused":          func(m *assisttest.Model) { m.Handler = say("application/json", 400, secret) },
		"not streamed":     func(m *assisttest.Model) { m.Handler = say("application/json", 200, secret) },
		"not JSON":         func(m *assisttest.Model) { m.Handler = say("text/event-stream", 200, "data: "+secret+"\n\n") },
		"error in stream": func(m *assisttest.Model) {
			m.Handler = say("text/event-stream", 200, `data: {"error": {"message": "`+secret+`"}}`+"\n\n")
		},
		"redirect": func(m *assisttest.Model) {
			m.Handler = func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := assisttest.New(t)
			setup(m)
			_, _, err := ask(t, m)
			if !errors.Is(err, ErrProvider) || strings.Contains(err.Error(), secret) {
				t.Errorf("got %v", err)
			}
			if n := len(m.Requests()); n != 1 {
				t.Errorf("%d requests, want 1", n)
			}
		})
	}
	m := assisttest.New(t)
	m.Finish = "length"
	if a, _, err := ask(t, m); err != nil || !a.Cut {
		t.Errorf("cut answer: %+v, %v", a, err)
	}
}

// A provider declared local is held to private addresses, and any other to public ones,
// when the connection is made.
func TestAskIsHeldToItsNetwork(t *testing.T) {
	m := assisttest.New(t)
	outside := m.Local(t, "There")
	outside.Local = false
	outside.URL = strings.Replace(outside.URL, "http://", "https://", 1)
	public := m.Local(t, "Here")
	public.URL = "http://192.0.2.1/v1"
	for name, p := range map[string]*openAI{"outside at a private address": newOpenAI(outside), "local at a public address": newOpenAI(public)} {
		a, err := p.Ask(context.Background(), Prompt{MaxTokens: 5}, nil)
		if !errors.Is(err, egress.ErrBlockedAddress) || a.Connected {
			t.Errorf("%s: %+v, %v", name, a, err)
		}
	}
	if n := len(m.Requests()); n != 0 {
		t.Errorf("%d requests, want none", n)
	}
}

func TestEstimateTokensIsHigh(t *testing.T) {
	// Counts of common tokenizers: about 10, and about 7.
	for s, atLeast := range map[string]int64{
		"The meeting moved to Thursday at three.": 10,
		"会議は木曜日の三時です":                             7,
	} {
		if n := EstimateTokens(s); n < atLeast {
			t.Errorf("%q: %d, want at least %d", s, n, atLeast)
		}
	}
}
