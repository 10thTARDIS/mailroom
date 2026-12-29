// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"log/slog"
	"os"
	"strings"
	"testing"

	"mailroom/internal/config"
)

func TestSearchModel(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	missing := t.TempDir()
	if m := searchModel(&config.Config{SearchModelDir: missing}, logger); m != nil || logs.Len() != 0 {
		t.Errorf("off: %v, %s", m, logs.String())
	}
	// It must be nil itself: a nil model inside the interface would count as one.
	if m := searchModel(&config.Config{SearchByMeaning: true, SearchModelDir: missing}, logger); m != nil {
		t.Errorf("without a model: %v", m)
	}
	if out := logs.String(); !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "MAILROOM_SEARCH_BY_MEANING") {
		t.Errorf("the operator isn't told: %s", out)
	}
	if dir := os.Getenv("MAILROOM_TEST_SEARCH_MODEL_DIR"); dir != "" {
		if m := searchModel(&config.Config{SearchByMeaning: true, SearchModelDir: dir}, logger); m == nil {
			t.Error("the model did not load")
		}
	}
}
