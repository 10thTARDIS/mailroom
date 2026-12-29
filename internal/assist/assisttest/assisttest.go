// SPDX-License-Identifier: AGPL-3.0-only

// Package assisttest is a language model for tests: a server that answers the chat
// completions API with what the test tells it to.
package assisttest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"mailroom/internal/config"
)

// Request is one the server received.
type Request struct {
	Path, Authorization string
	Body                map[string]any
	Raw                 string
}

// Model is the server. Set the fields before the first request.
type Model struct {
	URL string
	// Chunks are the parts of the answer, streamed one by one.
	Chunks []string
	// Finish is the finish_reason, "stop" when empty; "-" sends none.
	Finish string
	// Tokens is the usage reported; 0 reports none.
	Tokens int64
	// Handler answers instead, when set.
	Handler http.HandlerFunc
	// Hold, when set, keeps an answer open after its first part until it is closed.
	Hold chan struct{}

	mu   sync.Mutex
	reqs []Request
}

// New starts a server, which stops with the test.
func New(t testing.TB) *Model {
	m := &Model{Chunks: []string{"An ", "answer."}, Tokens: 42}
	srv := httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(srv.Close)
	m.URL = srv.URL + "/v1"
	return m
}

// Requests is what arrived so far.
func (m *Model) Requests() []Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Request(nil), m.reqs...)
}

// Local is the settings of this server as a local provider.
func (m *Model) Local(t testing.TB, name string) config.AIProvider {
	t.Helper()
	return Provider(t, map[string]any{"name": name, "url": m.URL, "model": "test-model", "local": true})
}

// Provider parses one provider the way the settings file is parsed.
func Provider(t testing.TB, p map[string]any) config.AIProvider {
	t.Helper()
	doc, err := json.Marshal(map[string]any{"providers": []any{p}})
	if err != nil {
		t.Fatal(err)
	}
	ps, err := config.ParseAIProviders(doc)
	if err != nil {
		t.Fatal(err)
	}
	return ps[0]
}

func (m *Model) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	req := Request{Path: r.URL.Path, Authorization: r.Header.Get("Authorization"), Raw: string(raw)}
	_ = json.Unmarshal(raw, &req.Body)
	m.mu.Lock()
	m.reqs = append(m.reqs, req)
	m.mu.Unlock()
	if m.Handler != nil {
		m.Handler(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	event := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
		w.(http.Flusher).Flush()
	}
	for i, c := range m.Chunks {
		event(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": c}, "finish_reason": nil}}})
		if i == 0 && m.Hold != nil {
			select {
			case <-m.Hold:
			case <-r.Context().Done():
				return
			}
		}
	}
	finish := m.Finish
	if finish == "" {
		finish = "stop"
	}
	if finish != "-" {
		event(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": finish}}})
	}
	if m.Tokens > 0 {
		event(map[string]any{"choices": []any{}, "usage": map[string]any{"total_tokens": m.Tokens}})
	}
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}
