// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
)

// The language models AI help may use (ADR-068 section 1). The operator declares them
// in a JSON file, which MAILROOM_AI_PROVIDERS_FILE names; people choose among them and
// cannot add one. No file, or an empty list, is the normal state: AI help is then not
// offered anywhere.
//
//	{
//	  "providers": [
//	    {
//	      "name": "Model on this server",
//	      "url": "http://ollama:11434/v1",
//	      "model": "example-model",
//	      "local": true
//	    },
//	    {
//	      "name": "Example AI",
//	      "url": "https://api.example.com/v1",
//	      "model": "example-large",
//	      "api_key_file": "/run/secrets/example_ai_key"
//	    }
//	  ]
//	}
//
// Parsing is strict, as for the accounts file.

// Defaults of the AI settings.
const (
	DefaultAIDailyTokens  = 100_000
	DefaultAIMaxCalls     = 2
	defaultAIContext      = 8192
	defaultAIAnswer       = 1024
	defaultAITimeout      = 2 * time.Minute
	maxAIProviders        = 20
	maxAIProviderNameLen  = 60
	maxAIProviderModelLen = 200
)

// AIProvider is one declared model.
type AIProvider struct {
	// Name is what people see and choose, and what their choice is recorded under.
	Name string `json:"name"`
	// URL is the base of an OpenAI-compatible API: "/chat/completions" is added to it.
	URL   string `json:"url"`
	Model string `json:"model"`
	// Local says that the model runs on the operator's own network and passes nothing
	// on to a company. Every address its host has must then be private. Without it the
	// provider is an outside one: https only, and each person has to agree first.
	Local bool `json:"local"`
	// APIKeyFile is a file with the key, or empty when the model needs none.
	APIKeyFile string `json:"api_key_file"`
	// ContextTokens is how much the model reads at once, question and answer together.
	ContextTokens int `json:"context_tokens"`
	// MaxAnswerTokens bounds one answer.
	MaxAnswerTokens int `json:"max_answer_tokens"`
	TimeoutSeconds  int `json:"timeout_seconds"`
	// MaxCompletionTokens sends the bound under that newer name and leaves out the
	// temperature. Some companies' newer models refuse a request without this; many
	// other servers know only the older name.
	MaxCompletionTokens bool `json:"max_completion_tokens"`
	// Extra is added to each request, for settings that only some servers have. Only
	// the names in aiExtras: anything else could give the model a tool, or send more
	// than people agreed to.
	Extra map[string]json.RawMessage `json:"extra"`

	// APIKey is what APIKeyFile holds.
	APIKey Secret `json:"-"`
	// Host is the URL's host, with the port when it is not the usual one.
	Host string `json:"-"`
}

// Timeout bounds one call.
func (p AIProvider) Timeout() time.Duration { return time.Duration(p.TimeoutSeconds) * time.Second }

// LoadAIProviders reads the file at path. An empty path means none. A file that is
// named and cannot be read is an error, unlike for the accounts file: nothing sets
// this path unless the operator does.
func LoadAIProviders(path string) ([]AIProvider, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", EnvAIProvidersFile, err)
	}
	return ParseAIProviders(data)
}

// ParseAIProviders reads the document itself.
func ParseAIProviders(data []byte) ([]AIProvider, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var doc struct {
		Providers []AIProvider `json:"providers"`
	}
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("config: %s: invalid JSON: %w", EnvAIProvidersFile, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("config: %s: unexpected trailing content after the JSON document", EnvAIProvidersFile)
	}
	if len(doc.Providers) > maxAIProviders {
		return nil, fmt.Errorf("config: %s: more than %d providers", EnvAIProvidersFile, maxAIProviders)
	}
	seen := map[string]bool{}
	for i := range doc.Providers {
		p := &doc.Providers[i]
		if err := p.complete(); err != nil {
			return nil, fmt.Errorf("config: %s: provider %d (%q): %w", EnvAIProvidersFile, i+1, p.Name, err)
		}
		key := strings.ToLower(p.Name)
		if seen[key] {
			return nil, fmt.Errorf("config: %s: two providers are named %q", EnvAIProvidersFile, p.Name)
		}
		seen[key] = true
	}
	return doc.Providers, nil
}

// aiExtras are ways to make a model think less or more, and to steady its answers.
var aiExtras = []string{"chat_template_kwargs", "min_p", "reasoning", "reasoning_effort", "seed", "temperature", "think", "thinking", "top_k", "top_p", "verbosity"}

func plainLine(s string, max int) bool {
	return s != "" && len(s) <= max && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (p *AIProvider) complete() error {
	p.Name, p.Model = strings.TrimSpace(p.Name), strings.TrimSpace(p.Model)
	if !plainLine(p.Name, maxAIProviderNameLen) {
		return fmt.Errorf("name must be 1 to %d characters", maxAIProviderNameLen)
	}
	if !plainLine(p.Model, maxAIProviderModelLen) {
		return fmt.Errorf("model must be 1 to %d characters", maxAIProviderModelLen)
	}
	u, err := url.Parse(strings.TrimSpace(p.URL))
	// The parser's own error quotes the address, and an address can hold a key.
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("url must be an http or https address")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("url must have no user name, ? or #; put a key in api_key_file")
	}
	if !p.Local && u.Scheme != "https" {
		return fmt.Errorf(`url must be https, unless the provider is "local": true`)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	p.URL = u.String()
	p.Host = strings.ToLower(u.Host)
	if port := u.Port(); (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		p.Host = strings.TrimSuffix(p.Host, ":"+port)
	}

	for _, n := range []struct {
		name          string
		v             *int
		def, min, max int
	}{
		{"context_tokens", &p.ContextTokens, defaultAIContext, 2048, 2_000_000},
		{"max_answer_tokens", &p.MaxAnswerTokens, defaultAIAnswer, 128, 32_768},
		{"timeout_seconds", &p.TimeoutSeconds, int(defaultAITimeout / time.Second), 5, 900},
	} {
		if *n.v == 0 {
			*n.v = n.def
		}
		if *n.v < n.min || *n.v > n.max {
			return fmt.Errorf("%s must be from %d to %d", n.name, n.min, n.max)
		}
	}
	if p.MaxAnswerTokens > p.ContextTokens/2 {
		return fmt.Errorf("max_answer_tokens must be at most half of context_tokens (%d)", p.ContextTokens)
	}

	for k := range p.Extra {
		if !slices.Contains(aiExtras, k) {
			return fmt.Errorf("extra can't set %q; it can set %s", k, strings.Join(aiExtras, ", "))
		}
	}

	if p.APIKeyFile != "" {
		data, err := os.ReadFile(p.APIKeyFile)
		if err != nil {
			return fmt.Errorf("read api_key_file: %w", err)
		}
		key := strings.TrimSpace(string(data))
		if !plainLine(key, 8192) {
			return fmt.Errorf("api_key_file must hold one line with the key")
		}
		p.APIKey = Secret(key)
	}
	return nil
}
