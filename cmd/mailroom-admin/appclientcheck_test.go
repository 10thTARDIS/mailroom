// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type oneDocument string

func (d oneDocument) Do(r *http.Request) (*http.Response, error) {
	resp := &http.Response{StatusCode: 404, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}
	if r.URL.Path == "/app.json" {
		resp.StatusCode, resp.Body = 200, io.NopCloser(strings.NewReader(string(d)))
	}
	return resp, nil
}

func TestAppClientCheck(t *testing.T) {
	const id = "https://apps.example.com/app.json"
	doc := oneDocument(`{"client_id":"` + id + `","client_name":"Mine","application_type":"native","redirect_uris":["com.example.apps:/cb"]}`)
	run := func(entry string) (string, error) {
		var b strings.Builder
		err := checkApp(t.Context(), &b, doc, entry, true)
		return b.String(), err
	}
	out, err := run(id)
	if err != nil || !strings.Contains(out, "name: Mine") || !strings.Contains(out, "MAILROOM_APP_CLIENTS="+id+"#sha256=") {
		t.Fatalf("%v\n%s", err, out)
	}
	_, line, _ := strings.Cut(out, "MAILROOM_APP_CLIENTS=")
	entry, _, _ := strings.Cut(line, "\n")
	if _, err := run(entry); err != nil { // what it prints is accepted as it is
		t.Errorf("%s: %v", entry, err)
	}
	if out, err := run(id + "#sha256=" + strings.Repeat("a", 64)); err == nil || !strings.Contains(out, "don't match the pin") {
		t.Errorf("another pin: %v\n%s", err, out)
	}
	if _, err := run("http://apps.example.com/app.json"); err == nil {
		t.Error("an address without https is accepted")
	}
	var b strings.Builder
	if err := checkApp(t.Context(), &b, doc, id, false); err == nil || !strings.Contains(b.String(), "WRONG") {
		t.Errorf("a scheme of its own without the switch: %v\n%s", err, b.String())
	}
}
