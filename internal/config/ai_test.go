// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAIProviders(t *testing.T) {
	key := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(key, []byte("s3cret-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ps, err := ParseAIProviders([]byte(`{"providers": [
		{"name": " Here ", "url": "http://ollama:11434/v1/", "model": "m", "local": true, "timeout_seconds": 30},
		{"name": "There", "url": "https://API.example.com:443/v1", "model": "big", "api_key_file": "` + key + `"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	here, there := ps[0], ps[1]
	if here.Name != "Here" || here.Host != "ollama:11434" || here.URL != "http://ollama:11434/v1" ||
		here.Timeout() != 30*time.Second || here.MaxAnswerTokens != defaultAIAnswer || here.ContextTokens != defaultAIContext {
		t.Errorf("local provider: %+v", here)
	}
	if there.Host != "api.example.com" || there.Local || there.APIKey.Reveal() != "s3cret-key" {
		t.Errorf("outside provider: %+v", there)
	}
	if s := fmt.Sprintf("%+v %#v", there, there); strings.Contains(s, "s3cret") {
		t.Error("printing a provider shows its key")
	}
}

func TestAIProvidersRefused(t *testing.T) {
	one := func(fields string) string {
		return `{"providers": [{"name": "A", "model": "m", ` + fields + `}]}`
	}
	for name, c := range map[string]struct{ doc, want string }{
		"plain http outside":  {one(`"url": "http://api.example.com/v1"`), "must be https"},
		"password in address": {one(`"url": "https://u:hunter2@api.example.com"`), "no user name"},
		"key in the query":    {one(`"url": "https://api.example.com/?key=hunter2"`), "no user name"},
		"not an address":      {one(`"url": "api.example.com"`), "http or https"},
		"unknown setting":     {one(`"url": "https://api.example.com", "externl": true`), "unknown field"},
		"missing key file":    {one(`"url": "https://api.example.com", "api_key_file": "/nonexistent"`), "api_key_file"},
		"answer over half":    {one(`"url": "https://api.example.com", "context_tokens": 2048, "max_answer_tokens": 1500`), "at most half"},
		"a tool in extra":     {one(`"url": "https://api.example.com", "extra": {"tools": []}`), "can't set \"tools\""},
		"no model":            {`{"providers": [{"name": "A", "url": "https://api.example.com"}]}`, "model must be"},
		"same name twice": {`{"providers": [{"name": "A", "url": "https://a.example.com", "model": "m"},
			{"name": "a", "url": "https://b.example.com", "model": "m"}]}`, "two providers"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseAIProviders([]byte(c.doc))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want an error with %q", err, c.want)
			}
			if err != nil && strings.Contains(err.Error(), "hunter2") {
				t.Error("the error shows the key")
			}
		})
	}
	if ps, err := LoadAIProviders(""); err != nil || ps != nil {
		t.Errorf("no file: %v, %v", ps, err)
	}
	if _, err := LoadAIProviders(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("a named file that is missing is not an error")
	}
}
