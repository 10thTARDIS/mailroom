// SPDX-License-Identifier: AGPL-3.0-only

package assist

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"

	"mailroom/internal/config"
	"mailroom/internal/egress"
)

// maxAnswerBytes bounds what is read of one answer, with everything around the text.
const maxAnswerBytes = 8 << 20

// maxEventBytes bounds one line of a streamed answer.
const maxEventBytes = 1 << 20

// Prompt is what a model is asked. There is no way to offer it a tool (ADR-068 section 4).
type Prompt struct {
	// System is Mailroom's own instruction, User the mail it is about.
	System, User string
	// MaxTokens bounds the answer.
	MaxTokens int
}

// Answer is what came back.
type Answer struct {
	Text string
	// Cut: the model stopped because the answer reached MaxTokens.
	Cut bool
	// Tokens is what the provider says the call used, question and answer, or nil.
	Tokens *int64
	// Connected: the provider was reached, so it can have counted the call.
	Connected bool
}

// Provider is a language model.
type Provider interface {
	// Ask sends a prompt and hands the answer's text to onText as it arrives. It is
	// called from one goroutine. The Answer is meaningful with an error too.
	Ask(ctx context.Context, p Prompt, onText func(string)) (Answer, error)
}

// ErrProvider: the provider could not be reached or its answer was no use. The text of
// the error never holds what the provider said, because that can repeat the mail.
var ErrProvider = errors.New("assist: the language model did not answer")

// doer performs one request. *egress.Client satisfies it.
type doer interface {
	Do(*http.Request) (*http.Response, error)
}

// openAI speaks the chat completions API that most model servers and companies offer.
type openAI struct {
	conf config.AIProvider
	http doer
}

// newOpenAI returns a client held to one address: no redirects, and private addresses
// for a local provider or public ones for any other, checked at each connection.
func newOpenAI(p config.AIProvider) *openAI {
	return &openAI{conf: p, http: egress.New(policyFor(p))}
}

func policyFor(p config.AIProvider) egress.Policy {
	policy := egress.Policy{Timeout: p.Timeout(), MaxBytes: maxAnswerBytes, MaxRedirects: -1}
	if p.Local {
		policy.PrivateOnly = true
		policy.Schemes = []string{"https", "http"}
	}
	return policy
}

// Blocked says why p could not be connected to at these addresses, or nil. It is for a
// report: each connection checks for itself.
func Blocked(p config.AIProvider, addrs []netip.Addr) error {
	for _, a := range addrs {
		if err := policyFor(p).CheckURL(&url.URL{Scheme: "https", Host: netip.AddrPortFrom(a.Unmap().WithZone(""), 443).String()}); err != nil {
			return err
		}
	}
	return nil
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func (o *openAI) Ask(ctx context.Context, p Prompt, onText func(string)) (Answer, error) {
	var a Answer
	ask := map[string]any{
		"model": o.conf.Model,
		"messages": []chatMessage{
			{Role: "system", Content: p.System},
			{Role: "user", Content: p.User},
		},
		"stream":         true,
		"stream_options": map[string]bool{"include_usage": true},
	}
	if o.conf.MaxCompletionTokens {
		ask["max_completion_tokens"] = p.MaxTokens
	} else {
		ask["max_tokens"], ask["temperature"] = p.MaxTokens, 0
	}
	for k, v := range o.conf.Extra {
		ask[k] = v
	}
	body, err := json.Marshal(ask)
	if err != nil {
		return a, fmt.Errorf("%w: %w", ErrProvider, err)
	}
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.conf.URL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return a, fmt.Errorf("%w: %w", ErrProvider, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if o.conf.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.conf.APIKey.Reveal())
	}
	resp, err := o.http.Do(req)
	a.Connected = connected.Load()
	if err != nil {
		return a, fmt.Errorf("%w: %w", ErrProvider, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return a, fmt.Errorf("%w: status %d", ErrProvider, resp.StatusCode)
	}
	if t, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); t != "text/event-stream" {
		return a, fmt.Errorf("%w: it did not stream its answer", ErrProvider)
	}
	err = readStream(bufio.NewScanner(resp.Body), &a, onText)
	return a, err
}

// readStream reads server-sent events into a. An answer that stops before the provider
// says it is finished is an error: half an answer reads like a whole one.
func readStream(lines *bufio.Scanner, a *Answer, onText func(string)) error {
	lines.Buffer(make([]byte, 0, 64<<10), maxEventBytes)
	var text strings.Builder
	defer func() { a.Text = text.String() }()
	finished := false
	for lines.Scan() {
		data, ok := strings.CutPrefix(lines.Text(), "data:")
		if !ok {
			continue // a comment, an event name or an empty line
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			break
		}
		var ev struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				Total int64 `json:"total_tokens"`
			} `json:"usage"`
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal([]byte(data), &ev) != nil {
			return fmt.Errorf("%w: its answer could not be read", ErrProvider)
		}
		if len(ev.Error) > 0 && string(ev.Error) != "null" {
			return fmt.Errorf("%w: it reported an error", ErrProvider)
		}
		if ev.Usage != nil && ev.Usage.Total > 0 {
			total := ev.Usage.Total
			a.Tokens = &total
		}
		for _, c := range ev.Choices {
			if c.Delta.Content != "" {
				text.WriteString(c.Delta.Content)
				if onText != nil {
					onText(c.Delta.Content)
				}
			}
			switch c.FinishReason {
			case "":
			case "length":
				finished, a.Cut = true, true
			case "stop":
				finished = true
			default: // a filter, or a tool it was never offered
				return fmt.Errorf("%w: it stopped without an answer", ErrProvider)
			}
		}
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrProvider, err)
	}
	if finished && strings.TrimSpace(text.String()) == "" {
		// Usually a model that thinks first and used up its answer on that.
		return fmt.Errorf("%w: its answer was empty (cut short: %t)", ErrProvider, a.Cut)
	}
	if !finished {
		return fmt.Errorf("%w: its answer ended early", ErrProvider)
	}
	return nil
}

// EstimateTokens is a guess, on the high side, at how many tokens s is.
func EstimateTokens(s string) int64 {
	var ascii, other int64
	for _, r := range s {
		if r < 0x80 {
			ascii++
		} else {
			other++
		}
	}
	return ascii/3 + other*2 + 1
}

// ProviderFor is the client for one provider, for tests and for the operator's report.
// A person's mail goes only through Service.Ask.
func ProviderFor(p config.AIProvider) Provider { return newOpenAI(p) }
