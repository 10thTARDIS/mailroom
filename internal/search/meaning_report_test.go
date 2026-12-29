// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"mailroom/internal/embed"
)

func TestMeaningReport(t *testing.T) {
	e := &wordEmbedder{id: "words/2", dims: embed.Dims}
	f := newVectorFixture(t, e)
	add := func(ms int64, subject, snippet, raw string) {
		m := msg(t, ms, subject, snippet)
		m.ContentHash = []byte{byte(ms)}
		if raw != "" {
			f.fs.raw[string(m.ContentHash)] = []byte("Subject: " + subject + "\r\n" + raw)
		}
		f.fs.put(f.user, m, "created")
	}
	text := "Content-Type: text/plain\r\n\r\n"
	add(1, "Short", "", text+"hello there")
	add(2, "Two", "", text+strings.Repeat("word ", 180))
	add(3, "All and no more", "", text+strings.Repeat("word ", 768)) // 96 words fit in a piece, with the subject
	add(4, "Long", "", text+strings.Repeat("word ", 2000))
	add(5, "Lost", "the preview", "")
	add(6, "Picture", "", "Content-Type: image/png\r\n\r\nxx")
	add(7, "", "", "Content-Type: image/png\r\n\r\nxx")
	add(8, "Secret", "", "Content-Type: multipart/encrypted; protocol=\"application/pgp-encrypted\"; boundary=b\r\n\r\n"+
		"--b\r\nContent-Type: application/pgp-encrypted\r\n\r\nVersion: 1\r\n--b\r\nContent-Type: application/octet-stream\r\n\r\nxx\r\n--b--\r\n")
	add(9, "Sealed", "", "Content-Type: application/pkcs7-mime; smime-type=enveloped-data\r\n\r\nxx")

	encrypted := func(raw []byte) bool {
		return bytes.Contains(raw, []byte("encrypted;")) || bytes.Contains(raw, []byte("pkcs7"))
	}
	for _, workers := range []int{1, 3} {
		got, err := ReportMeaning(t.Context(), f.fs, f.fs, e, encrypted, f.user, workers)
		if err != nil {
			t.Fatal(err)
		}
		if got.Took <= 0 {
			t.Error("no time was measured")
		}
		got.Took = 0
		want := MeaningReport{
			Messages: 9, Encrypted: 2, Unreadable: 1, NoBody: 1, Empty: 1,
			ByPieces: [maxPieces + 1]int{1: 5, 2: 1, 8: 2, 0: 1}, Longer: 1, Pieces: 23, Bytes: 23 * 280,
		}
		if got != want {
			t.Errorf("%d workers:\n got %+v\nwant %+v", workers, got, want)
		}
	}
	if got, err := ReportMeaning(t.Context(), f.fs, f.fs, nil, encrypted, f.user, 2); err != nil || got.Took != 0 || got.Pieces != 23 {
		t.Errorf("without a model: %+v, %v", got, err)
	}
	e.fail = errors.New("no")
	if _, err := ReportMeaning(t.Context(), f.fs, f.fs, e, encrypted, f.user, 2); !errors.Is(err, e.fail) {
		t.Errorf("a failure: %v", err)
	}
	e.fail = nil

	// What it says is what the index then has.
	if have, err := ReadMeaningIndex(f.root, f.user); err != nil || have.Exists || have.Messages != 0 {
		t.Errorf("before: %+v, %v", have, err)
	}
	f.sync()
	have, err := ReadMeaningIndex(f.root, f.user) // while the index is open
	if err != nil || have != (MeaningIndex{Model: MeaningModel(e), Messages: 8, Pieces: 23, Cursor: 9, Exists: true, Rebuilt: true}) {
		t.Errorf("after: %+v, %v", have, err)
	}
	if info, err := os.Stat(f.file()); err != nil || info.Size() != 23*280 {
		t.Errorf("the file: %v, %v", info, err)
	}

	f.open(nil)
	f.sync()
	if have, err := ReadMeaningIndex(f.root, f.user); err != nil || have.Model != "" || have.Messages != 0 || !have.Exists {
		t.Errorf("turned off: %+v, %v", have, err)
	}
}

// Stats says how far a rebuild is, which is all a person sees of it.
func TestStatsWhileVectorsAreMade(t *testing.T) {
	f := newVectorFixture(t, nil)
	for i := range int64(5) {
		f.fs.put(f.user, msg(t, i+1, "Hello", "there"), "created")
	}
	f.sync()
	if st := f.stats(); st.Meaning || st.Rebuilding || st.Rebuilt != 0 {
		t.Errorf("off: %+v", st)
	}
	e := words()
	f.open(e)
	first := f.ix.embedder
	gate := &pausing{Embedder: first, at: 3, reached: make(chan struct{}), resume: make(chan struct{})}
	f.ix.embedder = gate
	done := make(chan error)
	go func() { _, err := f.ix.Sync(t.Context(), f.user); done <- err }()
	<-gate.reached
	if st := f.stats(); st.Meaning || !st.Rebuilding || st.Rebuilt != 2 || st.Documents != 0 {
		// The memory engine starts empty, so there are no documents to serve.
		t.Errorf("during: %+v", st)
	}
	close(gate.resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if st := f.stats(); !st.Meaning || st.Rebuilding || st.Rebuilt != 0 || st.Embedded != 5 {
		t.Errorf("after: %+v", st)
	}
}
