// SPDX-License-Identifier: AGPL-3.0-only

//go:build tantivy && cgo

package tantivy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/search"
)

// Index schema v4 (ADR-058 §9): the extracted text of Office and OpenDocument
// attachments, against the REAL engine. The in-memory backend answers the same
// cases in internal/search/attachment_text_test.go; these are the ones that depend
// on the engine: the English analyser's stemming across the new field, the phrase
// over it, the BM25 weights (an attachment match below a subject match), the size
// of text the analyser will take, and the upgrade from an index written by v3.

func v4id(ms int64, tag string) ulid.ULID {
	return ulid.MustNew(uint64(ms), strings.NewReader(tag+"0123456789abcdefghijklmnop"))
}

func TestTantivyV4AttachmentText(t *testing.T) {
	ctx := context.Background()
	b, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	at := time.Date(2026, 7, 12, 9, 0, 0, 0, time.UTC)
	// Every document has the same number of tokens in every field, so BM25's
	// length normalisation cannot decide the order: only the field weights can.
	const filler = "alpha beta gamma delta epsilon zeta eta theta iota"
	docs := []search.Document{
		{ID: v4id(1, "ATT"), Subject: "one two three", Body: filler, ReceivedAt: at,
			AttachText: "the zeppelin budgets are approved for the third quarter"},
		{ID: v4id(2, "SUB"), Subject: "zeppelin schedule today", Body: filler, ReceivedAt: at, AttachText: filler},
		{ID: v4id(3, "BOD"), Subject: "four five six", ReceivedAt: at, AttachText: filler,
			Body: "the zeppelin hangar is open for business today"},
		{ID: v4id(5, "NON"), Subject: "seven eight nine", Body: filler, ReceivedAt: at, AttachText: filler},
	}
	if err := b.Upsert(ctx, docs); err != nil {
		t.Fatal(err)
	}
	ids := func(q string) []ulid.ULID {
		res, err := b.Search(ctx, search.Query{Root: search.Parse(q, search.ParseOptions{}).Root, Limit: 50})
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		var out []ulid.ULID
		for _, h := range res.Hits {
			out = append(out, h.ID)
		}
		return out
	}
	// Stemming: "budget" finds "budgets", through the bare word, body: and attachment:.
	for _, q := range []string{"budget", "body:budget", "attachment:budget", `attachment:"third quarter"`, "attachment:budg*"} {
		if got := ids(q); len(got) != 1 || got[0] != docs[0].ID {
			t.Errorf("%q found %v, want only the message whose attachment says it", q, got)
		}
	}
	// attachment: reads the file only: the subject and the mail body are not it.
	if got := ids("attachment:hangar"); len(got) != 0 {
		t.Errorf("attachment:hangar matched mail body text: %v", got)
	}
	// Ranking, with the lengths equal: a subject match, then a body match, then the
	// attachment-only match (weights 3, 1 and 0.5).
	got := ids("zeppelin")
	if len(got) != 3 || got[0] != docs[1].ID || got[1] != docs[2].ID || got[2] != docs[0].ID {
		t.Errorf("zeppelin ranked %v, want subject, body, attachment", got)
	}
	has := func(got []ulid.ULID, id ulid.ULID) bool {
		for _, g := range got {
			if g == id {
				return true
			}
		}
		return false
	}
	if !has(ids("-attachment:budget"), docs[3].ID) {
		t.Error("-attachment:budget lost an unrelated message")
	}
}

// The analyser takes a whole capped attachment text: a word at the end of the
// largest text the index accepts is found.
func TestTantivyV4TextNearTheCapIsAnalysedToItsEnd(t *testing.T) {
	ctx := context.Background()
	b, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	big := strings.Repeat("filler ", (search.MaxAttachTextBytes-200)/7) + " needleattheend"
	d := search.Document{ID: v4id(4, "BIG"), Subject: "Large", AttachText: big, ReceivedAt: time.Now()}
	if err := b.Upsert(ctx, []search.Document{d}); err != nil {
		t.Fatal(err)
	}
	res, err := b.Search(ctx, search.Query{Root: search.Parse("attachment:needleattheend", search.ParseOptions{}).Root, Limit: 5})
	if err != nil || len(res.Hits) != 1 {
		t.Errorf("text near the cap was not indexed: hits=%d err=%v", len(res.Hits), err)
	}
}

// A real v3 index (every field but attachtext) is served while it is rebuilt: free
// text and body: keep answering, attachment: says the index is upgrading, and the
// rebuilt index finds the words.
func TestSchemaV3IndexIsServedThenRebuiltWithAttachmentText(t *testing.T) {
	ctx := context.Background()
	user := ulid.Make()
	src := &upgradeSource{
		msg: search.Message{
			ID: ulid.Make(), Subject: "Quarterly invoice", HasAttachment: true,
			FromAddress: "orders@mail.shop.example", ReceivedAt: time.Now().UTC(),
			AttachmentText: "the zeppelin budget",
		},
		raw: []byte("From: orders@mail.shop.example\r\nSubject: Quarterly invoice\r\n\r\nbody\r\n"),
	}
	root := t.TempDir()
	live := filepath.Join(root, user.String(), "live")
	if err := os.MkdirAll(live, 0o700); err != nil {
		t.Fatal(err)
	}
	writeOldIndex(t, live, 3, src.msg.ID, map[string]string{
		string(search.FieldID):      src.msg.ID.String(),
		string(search.FieldSubject): src.msg.Subject,
		string(search.FieldBody):    "the invoice is attached",
		string(search.FieldPeople):  src.msg.FromAddress,
		string(search.FieldFlag):    search.FlagUnread,
	})
	old, err := Open(ctx, live)
	if err != nil {
		t.Fatalf("a v3 index must still open under the v4 schema: %v", err)
	}
	for _, q := range []string{"invoice", "body:invoice", "is:unread invoice"} {
		if res, err := old.Search(ctx, search.Query{Root: search.Parse(q, search.ParseOptions{}).Root, Limit: 10}); err != nil || len(res.Hits) != 1 {
			t.Errorf("the v3 index should still answer %q: hits=%d err=%v", q, len(res.Hits), err)
		}
	}
	if _, err := old.Search(ctx, search.Query{Root: search.Parse("attachment:zeppelin", search.ParseOptions{}).Root}); !errors.Is(err, search.ErrIndexUpgrading) {
		t.Fatalf("attachment: on a v3 index = %v, want ErrIndexUpgrading", err)
	}
	if err := old.Upsert(ctx, []search.Document{{ID: ulid.Make(), Subject: "x", AttachText: "ignored"}}); err != nil {
		t.Errorf("upsert into a v3 index: %v", err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	ix, err := search.NewIndexer(root, Open, src, src,
		search.WithAttachmentTexts(textsOf{src.msg.ID: src.msg.AttachmentText}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ix.Close() }()
	prog, err := ix.Sync(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	if !prog.Rebuilt {
		t.Fatal("the schema bump did not trigger a rebuild")
	}
	for _, q := range []string{"zeppelin", "body:zeppelin", "attachment:zeppelin"} {
		if res, err := ix.Search(ctx, user, search.Parse(q, search.ParseOptions{})); err != nil || res.Total != 1 {
			t.Errorf("%q after the rebuild: total=%d err=%v, want 1", q, res.Total, err)
		}
	}
}

type textsOf map[ulid.ULID]string

func (t textsOf) Texts(_ context.Context, _ ulid.ULID, ids []ulid.ULID) (map[ulid.ULID]string, error) {
	out := map[ulid.ULID]string{}
	for _, id := range ids {
		if s, ok := t[id]; ok {
			out[id] = s
		}
	}
	return out, nil
}
