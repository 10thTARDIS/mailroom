// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"net/netip"
	"strings"
	"testing"

	"mailroom/internal/assist"
	"mailroom/internal/assist/assisttest"
)

type fixedAddress string

func (a fixedAddress) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr(string(a))}, nil
}

func TestAIHelpReport(t *testing.T) {
	here := assisttest.Provider(t, map[string]any{"name": "Here", "url": "http://ollama:11434/v1", "model": "m", "local": true})
	there := assisttest.Provider(t, map[string]any{"name": "There", "url": "https://ai.example.com/v1", "model": "m"})
	there.APIKey = "s3cret"
	const no = "Mailroom will not connect to it"
	for name, c := range map[string]struct {
		text  string
		print func(*bytes.Buffer)
		has   bool
	}{
		"local at a private address": {no, func(b *bytes.Buffer) { printAIModel(t.Context(), b, here, 2, fixedAddress("10.0.0.5")) }, false},
		"local at a public address":  {no, func(b *bytes.Buffer) { printAIModel(t.Context(), b, here, 2, fixedAddress("8.8.8.8")) }, true},
		"outside at a public one":    {no, func(b *bytes.Buffer) { printAIModel(t.Context(), b, there, 2, fixedAddress("8.8.8.8")) }, false},
		"outside at a private one":   {no, func(b *bytes.Buffer) { printAIModel(t.Context(), b, there, 2, fixedAddress("10.0.0.5")) }, true},
		"the key":                    {"s3cret", func(b *bytes.Buffer) { printAIModel(t.Context(), b, there, 2, fixedAddress("8.8.8.8")) }, false},
	} {
		var b bytes.Buffer
		c.print(&b)
		if strings.Contains(b.String(), c.text) != c.has {
			t.Errorf("%s: %q in the report should be %v:\n%s", name, c.text, c.has, &b)
		}
	}

	m := assisttest.New(t)
	m.Chunks = []string{"It is ", "Tuesday."}
	answer := func() string {
		var b bytes.Buffer
		p := m.Local(t, "Here")
		printAIAnswer(t.Context(), &b, assist.ProviderFor(p), p.Timeout())
		return b.String()
	}
	if s := answer(); !strings.Contains(s, "the answer is right") || strings.Contains(s, "⚠") {
		t.Errorf("right answer: %s", s)
	}
	m.Chunks, m.Tokens = []string{"Friday."}, 0
	if s := answer(); !strings.Contains(s, "⚠ and the answer is wrong") || !strings.Contains(s, "does not say how many tokens") {
		t.Errorf("wrong answer: %s", s)
	}
	m.Finish = "-"
	if s := answer(); !strings.Contains(s, "⚠ asked a test question") {
		t.Errorf("half an answer: %s", s)
	}
}
