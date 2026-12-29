// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/filingeval"
	"mailroom/internal/search"
)

// reads is an embedder that keeps what it is given.
type reads struct{ texts []string }

func (*reads) ModelID() string { return "test" }
func (*reads) Dims() int       { return 2 }
func (r *reads) Embed(_ context.Context, texts []string) ([][]float32, error) {
	r.texts = append(r.texts, texts...)
	return slices.Repeat([][]float32{{3, 4}}, len(texts)), nil
}

// A word that is only inside encryption never reaches a model, and neither does
// anything about an attachment that no scan found clean.
func TestNothingEncryptedReachesTheContentModels(t *testing.T) {
	has := func(c *filingeval.Content, word string) bool {
		_, ok := slices.BinarySearch(c.Terms, filingeval.NewTerms([]string{word})[0])
		return ok
	}
	head := "From: a@x.example\r\nSubject: Outside\r\nMIME-Version: 1.0\r\n"
	pgp := "-----BEGIN PGP MESSAGE-----\r\n\r\nmarkerword\r\n-----END PGP MESSAGE-----\r\n"
	for name, raw := range map[string]string{
		"PGP/MIME": head + "Content-Type: multipart/encrypted; protocol=\"application/pgp-encrypted\"; boundary=e\r\n\r\n" +
			"--e\r\nContent-Type: application/pgp-encrypted\r\n\r\nVersion: 1\r\n--e\r\nContent-Type: text/plain\r\n\r\nmarkerword\r\n--e--\r\n",
		"inline": head + "Content-Type: text/plain\r\n\r\nmarkerword\r\n" + pgp,
		"forwarded": head + "Content-Type: multipart/mixed; boundary=o\r\n\r\n--o\r\nContent-Type: text/plain\r\n\r\nmarkerword\r\n" +
			"--o\r\nContent-Type: message/rfc822\r\n\r\nSubject: In\r\n\r\n" + pgp + "--o--\r\n",
		"S/MIME": head + "Content-Type: application/pkcs7-mime; smime-type=enveloped-data\r\n\r\nmarkerword\r\n",
		"clear":  head + "Content-Type: text/plain\r\n\r\nA markerword here.\r\n",
	} {
		model := &reads{}
		m := search.Message{Subject: "Outside", Snippet: "markerword", AttachmentText: "attachedword",
			Attachments: []search.Attachment{{Filename: "secretname.pdf", ContentType: "application/pdf"}, {ContentType: "image/png"}}}
		c, encrypted, err := contentOf(t.Context(), m, []byte(raw), []string{"image/png"}, model)
		if err != nil {
			t.Fatal(err)
		}
		clear := name == "clear"
		seen := has(c, "markerword") || strings.Contains(strings.Join(model.texts, " "), "markerword")
		if encrypted == clear || seen != clear {
			t.Errorf("%s: encrypted %t, the word was seen: %t (%q)", name, encrypted, seen, model.texts)
		}
		if !has(c, "subject:outside") || !has(c, "attachment:image/png") || c.Vector[0] != 0.6 {
			t.Errorf("%s: the subject, the clean attachment or the length is wrong: %v", name, c.Vector)
		}
		if has(c, "attachment:application/pdf") || has(c, "secretname") || has(c, "attachedword") {
			t.Errorf("%s: something of an attachment that was not found clean is used", name)
		}
	}
}

func TestFilingContentReport(t *testing.T) {
	from := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	bills, news := ulid.ULID{1}, ulid.ULID{2}
	names := map[ulid.ULID]string{bills: "Bills\x1b[31m", news: "News"}
	var raw []filingeval.Filing
	print := func(meaning bool) string {
		var b strings.Builder
		if err := printFilingContentReport(&b, filingeval.NewSet(raw), names, contentRead{messages: len(raw), encrypted: 3, attachmentsLeftOut: 7}, meaning, from, from.AddDate(0, 0, 28)); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(b.String(), "@") || strings.Contains(b.String(), "\x1b") || strings.Contains(b.String(), "secretword") {
			t.Errorf("an address, a word or a control character is printed:\n%s", b.String())
		}
		return strings.Join(strings.Fields(b.String()), " ")
	}
	want := func(out string, lines ...string) {
		t.Helper()
		for _, l := range lines {
			if !strings.Contains(out, l) {
				t.Errorf("the report does not say %q:\n%s", l, out)
			}
		}
	}
	want(print(true), "Nothing to score: 0 first messages of new senders, from 0 filed in all")

	for i := range 160 { // a new sender every time, and the text says which area
		at := from.Add(time.Duration(i-120) * 12 * time.Hour)
		area, word := bills, "secretword"
		if i%2 == 0 {
			area, word = news, "other"
		}
		raw = append(raw, filingeval.Filing{Message: ulid.ULID{9, byte(i)}, Sender: fmt.Sprintf("s%d@x.example", i), Area: area, By: "user",
			At: at.Add(time.Hour), Arrived: at, Content: &filingeval.Content{Terms: filingeval.NewTerms([]string{word}), Vector: []float32{1}}})
	}
	out := print(false)
	want(out, "only words are compared", "the text is encrypted: 3", "no scan found them clean: 7", "replayed: 4 week(s) from 2026-06-01", "120 filing(s) in the first week",
		"the first message of each new sender, 40 in all", "taught shuffled areas: passed", "taught the answers: passed",
		"is right 20 of 40", "by its words: right 40 of 40 answered, of 40 asked", "News 20 20 20 0 1.000 0.839 good enough to act on")
	if strings.Contains(out, "by its meaning") {
		t.Error("meaning is reported without a model")
	}
}
