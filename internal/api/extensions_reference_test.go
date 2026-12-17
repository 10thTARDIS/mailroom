// SPDX-License-Identifier: AGPL-3.0-only

package api

// THE EXTENSIONS REFERENCE IS CHECKED AGAINST THE SERVER (ADR-060 section 5).
//
// docs/api/ is written by hand, one page per urn:mailroom:* capability, with a
// JSON Schema file per capability beside it (docs/api/schema/). Hand-written
// documentation drifts silently, and an app developer reading it would build
// against the drift, so this test holds it to the code in both directions:
//
//   - every Mailroom capability the server advertises has a page, and the page's
//     stability and revision are the server's (capabilityStability,
//     capabilityRevision);
//   - every method gated by a Mailroom capability has a "### Method/name"
//     section on that capability's page and an entry, with argument and response
//     schemas, in its schema file;
//   - no page or schema documents a method or capability the server does not
//     have;
//   - the general pages exist (index, deviations, compatibility, authentication).
//
// A method added without documentation is a red build. The IETF capabilities
// are documented by their RFCs; Mailroom's departures from them are on the
// deviations page.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const refDir = "../../docs/api"

// refSlug is a capability's page name: the URN's last segment.
func refSlug(urn string) string { return urn[strings.LastIndex(urn, ":")+1:] }

type refPage struct {
	urn, stability string
	revision       int
	methods        map[string]bool
}

var (
	refFrontMatter = regexp.MustCompile(`(?s)\A---\n(.*?)\n---\n`)
	refField       = regexp.MustCompile(`(?m)^(urn|stability|revision):\s*(\S+)\s*$`)
	refMethod      = regexp.MustCompile("(?m)^### `?([A-Z][A-Za-z]*/[a-z][A-Za-z]*)`?\\s*$")
)

func readRefPage(t *testing.T, path string) (refPage, bool) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		return refPage{}, false
	}
	p := refPage{methods: map[string]bool{}}
	fm := refFrontMatter.FindSubmatch(raw)
	if fm == nil {
		t.Errorf("%s: no front matter (---, urn, stability, revision, ---)", path)
		return p, true
	}
	for _, m := range refField.FindAllSubmatch(fm[1], -1) {
		switch string(m[1]) {
		case "urn":
			p.urn = string(m[2])
		case "stability":
			p.stability = string(m[2])
		case "revision":
			p.revision, _ = strconv.Atoi(string(m[2]))
		}
	}
	for _, m := range refMethod.FindAllSubmatch(raw, -1) {
		p.methods[string(m[1])] = true
	}
	return p, true
}

type refSchema struct {
	Capability string `json:"capability"`
	Methods    map[string]struct {
		Arguments json.RawMessage `json:"arguments"`
		Response  json.RawMessage `json:"response"`
	} `json:"methods"`
}

func TestExtensionsReferenceMatchesServer(t *testing.T) {
	for _, page := range []string{"README.md", "deviations.md", "compatibility.md", "authentication.md"} {
		if _, err := os.Stat(filepath.Join(refDir, page)); err != nil {
			t.Errorf("docs/api/%s is missing", page)
		}
	}
	byCap := map[string][]string{}
	for method, urn := range methodCapabilities {
		if strings.HasPrefix(urn, "urn:mailroom:") {
			byCap[urn] = append(byCap[urn], method)
		}
	}
	documented := map[string]bool{}
	for urn := range capabilityObjects() {
		if !strings.HasPrefix(urn, "urn:mailroom:") {
			continue
		}
		slug := refSlug(urn)
		documented[slug] = true
		page, ok := readRefPage(t, filepath.Join(refDir, slug+".md"))
		if !ok {
			t.Errorf("%s has no page (docs/api/%s.md)", urn, slug)
			continue
		}
		if page.urn != urn {
			t.Errorf("docs/api/%s.md: urn %q, want %q", slug, page.urn, urn)
		}
		if want := capabilityStability[urn]; page.stability != want {
			t.Errorf("docs/api/%s.md: stability %q, but the server says %q", slug, page.stability, want)
		}
		wantRev := capabilityRevision[urn]
		if wantRev == 0 {
			wantRev = 1
		}
		if page.revision != wantRev {
			t.Errorf("docs/api/%s.md: revision %d, but the server is at %d", slug, page.revision, wantRev)
		}
		var schema refSchema
		raw, err := os.ReadFile(filepath.Join(refDir, "schema", slug+".json"))
		if err != nil {
			t.Errorf("%s has no schema file (docs/api/schema/%s.json)", urn, slug)
		} else if err := json.Unmarshal(raw, &schema); err != nil {
			t.Errorf("docs/api/schema/%s.json: %v", slug, err)
		} else if schema.Capability != urn {
			t.Errorf("docs/api/schema/%s.json: capability %q, want %q", slug, schema.Capability, urn)
		}
		for _, method := range byCap[urn] {
			if !page.methods[method] {
				t.Errorf("%s is not documented: docs/api/%s.md has no \"### %s\" section", method, slug, method)
			}
			m, ok := schema.Methods[method]
			if !ok {
				t.Errorf("%s has no schema in docs/api/schema/%s.json", method, slug)
				continue
			}
			for part, s := range map[string]json.RawMessage{"arguments": m.Arguments, "response": m.Response} {
				var obj map[string]any
				if json.Unmarshal(s, &obj) != nil || obj["type"] != "object" {
					t.Errorf("docs/api/schema/%s.json %s: %s is not an object schema", slug, method, part)
				}
			}
		}
		for method := range page.methods {
			if methodCapabilities[method] != urn {
				t.Errorf("docs/api/%s.md documents %s, which %s does not gate", slug, method, urn)
			}
		}
		for method := range schema.Methods {
			if methodCapabilities[method] != urn {
				t.Errorf("docs/api/schema/%s.json describes %s, which %s does not gate", slug, method, urn)
			}
		}
	}
	entries, _ := os.ReadDir(refDir)
	general := map[string]bool{"README": true, "deviations": true, "compatibility": true, "authentication": true}
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".md")
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") && !general[name] && !documented[name] {
			t.Errorf("docs/api/%s documents a capability the server does not advertise", e.Name())
		}
	}
}
