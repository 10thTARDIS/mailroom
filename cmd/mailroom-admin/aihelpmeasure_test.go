// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"mailroom/internal/assist"
	"mailroom/internal/assist/assisttest"
	"mailroom/internal/config"
)

func TestAIHelpMeasure(t *testing.T) {
	m := assisttest.New(t)
	m.Chunks = []string{`{"starred":`, `true}`}
	var b bytes.Buffer
	if err := measureAI(t.Context(), &b, io.Discard, m.Local(t, "Test"), assist.FeatureSearch, "tuning", 4, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Test (test-model)", "40 questions", "  readable     40/40", "  exact         1/40", "missed exact: is:starred, want from:clara@name.example"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("no %q in:\n%s", want, b.String())
		}
	}
	if n := len(m.Requests()); n != 40 {
		t.Errorf("%d questions", n)
	}
	// A model that is down is an error, not a bad mark.
	m.Finish = "-"
	if err := measureAI(t.Context(), io.Discard, io.Discard, m.Local(t, "Test"), assist.FeatureSearch, "tuning", 4, false); err == nil {
		t.Error("no answer at all, and no error")
	}

	two := []config.AIProvider{{Name: "A"}, {Name: "B"}}
	if _, err := pickAIModel(two, ""); err == nil || !strings.Contains(err.Error(), "A, B") {
		t.Errorf("two models and no name: %v", err)
	}
	if got, err := pickAIModel(two, "B"); err != nil || got.Name != "B" {
		t.Errorf("%v, %v", got.Name, err)
	}
	if _, err := pickAIModel(nil, ""); err == nil {
		t.Error("no model, and no error")
	}
}
