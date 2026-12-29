// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"mailroom/internal/config"
	"mailroom/internal/embed"
	"mailroom/internal/search"
)

func TestPrintMeaningReport(t *testing.T) {
	r := search.MeaningReport{Messages: 100, Encrypted: 3, NoBody: 4, Unreadable: 5, Empty: 6,
		ByPieces: [9]int{6, 50, 20, 10, 14}, Longer: 9, Pieces: 176, Bytes: 49280, Took: 1500 * time.Millisecond}
	var b bytes.Buffer
	printMeaningReport(&b, r, search.MeaningIndex{Model: "m/1", Messages: 90, Exists: true, Rebuilt: true}, 2, nil)
	out := strings.Join(strings.Fields(b.String()), " ")
	for _, want := range []string{
		"messages read 100", "encrypted: only the subject 3", "no text: only the subject 4",
		"file unreadable: subject and preview 5", "no subject or text: never found 6",
		"1 50 2 20 3 10 4 14 5 0 6 0 7 0 8 0 longer than that: the rest is unused 9",
		"unknown without the model", "messages found by meaning 90 of 94", "changes not in the index yet 2",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, b.String())
		}
	}

	b.Reset()
	printMeaningReport(&b, search.MeaningReport{}, search.MeaningIndex{}, 0, nil)
	if out := b.String(); !strings.Contains(out, "no search index for this user yet") || !strings.Contains(out, "nothing for search by meaning") {
		t.Errorf("without an index:\n%s", out)
	}

	b.Reset()
	printMeaningSetup(&b, &config.Config{SearchByMeaning: true, SearchDisabled: true}, embed.ErrUnavailable)
	if out := b.String(); !strings.Contains(out, "(MAILROOM_SEARCH_BY_MEANING): on") || !strings.Contains(out, "NOT USABLE") || !strings.Contains(out, "MAILROOM_SEARCH_DISABLED") {
		t.Errorf("setup:\n%s", out)
	}
}

func TestTextIsEncrypted(t *testing.T) {
	for raw, want := range map[string]bool{
		"Content-Type: multipart/encrypted; protocol=\"application/pgp-encrypted\"; boundary=b\r\n\r\n--b\r\nContent-Type: application/pgp-encrypted\r\n\r\nVersion: 1\r\n--b--\r\n": true,
		"Content-Type: application/pkcs7-mime; smime-type=enveloped-data\r\n\r\nxx":                                                                                                  true,
		"Content-Type: text/plain\r\n\r\n-----BEGIN PGP MESSAGE-----\r\n\r\nxx\r\n-----END PGP MESSAGE-----\r\n":                                                                     true,
		"Content-Type: text/plain\r\n\r\nabout encrypted mail":                                                                                                                       false,
	} {
		if got := textIsEncrypted([]byte(raw)); got != want {
			t.Errorf("%v for %.60q", got, raw)
		}
	}
}
