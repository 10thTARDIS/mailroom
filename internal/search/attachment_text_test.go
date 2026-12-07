// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/oklog/ulid/v2"
)

// Attachment text in the index (ADR-058 §9): the text reaches the index through
// the indexer, a bare word, body: and attachment: find the message, it ranks
// below a subject or body match, and a message whose text is gone (the setting
// was switched off) is no longer found by it.

// fakeTexts is the AttachmentTexts the indexer is given: a mutable map, so a test
// can "switch the setting off" by emptying it and write the change row the store
// would write with it.
type fakeTexts struct {
	mu    sync.Mutex
	byMsg map[ulid.ULID]string
	calls int
}

func (f *fakeTexts) Texts(_ context.Context, _ ulid.ULID, ids []ulid.ULID) (map[ulid.ULID]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	out := map[ulid.ULID]string{}
	for _, id := range ids {
		if t, ok := f.byMsg[id]; ok {
			out[id] = t
		}
	}
	return out, nil
}

func withAttachments(m Message) Message {
	m.HasAttachment = true
	m.Attachments = []Attachment{{Filename: "plan.docx", ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document"}}
	return m
}

func newAttachIndexer(t *testing.T, src Source, texts AttachmentTexts) *Indexer {
	t.Helper()
	ix, err := NewIndexer(t.TempDir(), MemoryFactory, src, nil, WithBatch(10), WithAttachmentTexts(texts))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	return ix
}

func hitIDs(t *testing.T, ix *Indexer, user ulid.ULID, q string) []ulid.ULID {
	t.Helper()
	res, err := ix.Search(context.Background(), user, Parse(q, ParseOptions{}))
	if err != nil {
		t.Fatalf("search %q: %v", q, err)
	}
	var ids []ulid.ULID
	for _, h := range res.Hits {
		ids = append(ids, h.ID)
	}
	return ids
}

func TestAttachmentTextReachesTheIndex(t *testing.T) {
	ctx := context.Background()
	user := testUser(t)
	fs := newFakeStore()
	withText := withAttachments(msg(t, 1, "Plan", "see attached"))
	without := withAttachments(msg(t, 2, "Other", "nothing here"))
	fs.put(user, withText, "created")
	fs.put(user, without, "created")
	texts := &fakeTexts{byMsg: map[ulid.ULID]string{withText.ID: "The zeppelin budget is approved for Q3."}}
	ix := newAttachIndexer(t, fs, texts)
	if _, err := ix.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{"zeppelin", "body:zeppelin", "attachment:zeppelin", `"zeppelin budget"`, "attachment:zeppel*"} {
		if got := hitIDs(t, ix, user, q); len(got) != 1 || got[0] != withText.ID {
			t.Errorf("%q found %v, want exactly the message with the attachment text", q, got)
		}
	}
	// CONTROL: the words are not in the subject or the mail body, so only the
	// attachment field can have matched; and a word that is nowhere finds nothing.
	if got := hitIDs(t, ix, user, "subject:zeppelin"); len(got) != 0 {
		t.Errorf("subject:zeppelin found %v: the control is wrong, the word is not in the subject", got)
	}
	if got := hitIDs(t, ix, user, "nonexistentword"); len(got) != 0 {
		t.Errorf("found %v for a word that is nowhere", got)
	}
	// The mail body is still what body-only operators other than body: read.
	if got := hitIDs(t, ix, user, "attachment:attached"); len(got) != 0 {
		t.Errorf("attachment: matched the mail body %v: it must read the attachment text only", got)
	}
}

func TestAttachmentMatchRanksBelowBodyAndSubject(t *testing.T) {
	ctx := context.Background()
	user := testUser(t)
	fs := newFakeStore()
	// The ids are chosen so a TIE would put the attachment match first (the
	// backends break ties by ascending id): only the weights can produce this order.
	inFile := withAttachments(msg(t, 1, "Report", "see attached"))
	inBody := withAttachments(msg(t, 2, "Notes", "the penguin colony moved"))
	inSubject := withAttachments(msg(t, 3, "Penguin migration", "x"))
	for _, m := range []Message{inSubject, inBody, inFile} {
		fs.put(user, m, "created")
	}
	texts := &fakeTexts{byMsg: map[ulid.ULID]string{inFile.ID: "penguin penguin penguin"}}
	ix := newAttachIndexer(t, fs, texts)
	if _, err := ix.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	got := hitIDs(t, ix, user, "penguin")
	if len(got) != 3 || got[0] != inSubject.ID || got[1] != inBody.ID || got[2] != inFile.ID {
		t.Errorf("order %v, want subject, body, attachment", got)
	}
}

// Switching the setting off deletes the stored text and the store appends an Email
// change row for each message that had some; the indexer then re-reads the message
// and the text is gone from the index. Switching it on again brings it back the
// same way.
func TestRemovedAttachmentTextLeavesTheIndex(t *testing.T) {
	ctx := context.Background()
	user := testUser(t)
	fs := newFakeStore()
	m := withAttachments(msg(t, 1, "Plan", "see attached"))
	fs.put(user, m, "created")
	texts := &fakeTexts{byMsg: map[ulid.ULID]string{m.ID: "The zeppelin budget"}}
	ix := newAttachIndexer(t, fs, texts)
	if _, err := ix.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	if len(hitIDs(t, ix, user, "zeppelin")) != 1 {
		t.Fatal("CONTROL FAILED: the text was not searchable before it was removed")
	}
	texts.mu.Lock()
	texts.byMsg = map[ulid.ULID]string{}
	texts.mu.Unlock()
	fs.put(user, m, "updated") // the change row purgeAttachmentText appends
	if _, err := ix.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	if got := hitIDs(t, ix, user, "zeppelin"); len(got) != 0 {
		t.Errorf("the text is still searchable after it was removed: %v", got)
	}
	if got := hitIDs(t, ix, user, "plan"); len(got) != 1 {
		t.Errorf("the message itself is no longer found by its subject: %v", got)
	}
}

// An unrelated change (a read flag) re-indexes the whole document; the text must
// still be there afterwards, which is why it is stored and not only indexed.
func TestAttachmentTextSurvivesAnUnrelatedUpdate(t *testing.T) {
	ctx := context.Background()
	user := testUser(t)
	fs := newFakeStore()
	m := withAttachments(msg(t, 1, "Plan", "see attached"))
	fs.put(user, m, "created")
	texts := &fakeTexts{byMsg: map[ulid.ULID]string{m.ID: "zeppelin"}}
	ix := newAttachIndexer(t, fs, texts)
	if _, err := ix.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	m.Seen = true
	fs.put(user, m, "updated")
	if _, err := ix.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	if got := hitIDs(t, ix, user, "zeppelin"); len(got) != 1 {
		t.Errorf("a flag change dropped the attachment text: %v", got)
	}
}

// Only messages that have attachments are asked about, and the text is bounded.
func TestAttachmentTextIsBoundedAndOnlyAskedForAttachmentMail(t *testing.T) {
	ctx := context.Background()
	user := testUser(t)
	fs := newFakeStore()
	plain := msg(t, 1, "Plain", "no files")
	big := withAttachments(msg(t, 2, "Big", "x"))
	fs.put(user, plain, "created")
	fs.put(user, big, "created")
	huge := strings.Repeat("filler ", MaxAttachTextBytes/7+10) + " lasttoken"
	asked := map[ulid.ULID]bool{}
	texts := &recordingTexts{asked: asked, text: map[ulid.ULID]string{big.ID: huge}}
	ix := newAttachIndexer(t, fs, texts)
	if _, err := ix.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	if asked[plain.ID] || !asked[big.ID] {
		t.Errorf("asked %v: mail without attachments must not be looked up, mail with must", asked)
	}
	d := buildDocument(Message{ID: big.ID, AttachmentText: huge}, nil)
	if got := len(d.Values(FieldAttachText)[0]); got > MaxAttachTextBytes {
		t.Errorf("indexed %d bytes of attachment text, cap is %d", got, MaxAttachTextBytes)
	}
	if got := hitIDs(t, ix, user, "lasttoken"); len(got) != 0 {
		t.Errorf("text past the cap was indexed: %v", got)
	}
}

type recordingTexts struct {
	asked map[ulid.ULID]bool
	text  map[ulid.ULID]string
}

func (r *recordingTexts) Texts(_ context.Context, _ ulid.ULID, ids []ulid.ULID) (map[ulid.ULID]string, error) {
	out := map[ulid.ULID]string{}
	for _, id := range ids {
		r.asked[id] = true
		if t, ok := r.text[id]; ok {
			out[id] = t
		}
	}
	return out, nil
}

// An index still on the old schema is asked only what it can answer.
func TestExpandForOldSchemaDropsTheAttachmentBranch(t *testing.T) {
	has := func(n Node, f Field) bool { return UsesField(n, f) }
	q := Parse("invoice body:plan", ParseOptions{})
	if !has(Expand(q), FieldAttachText) {
		t.Error("CONTROL FAILED: a current index is not asked for attachment text")
	}
	if has(ExpandFor(q, 3), FieldAttachText) {
		t.Error("an index at schema 3 was asked to read a field it does not have")
	}
	if RequiredSchemaVersion(ExpandFor(Parse("attachment:x", ParseOptions{}), 3)) != 4 {
		t.Error("attachment: must refuse on an old index (ErrIndexUpgrading), not answer 'nothing'")
	}
}

func TestAttachmentOperatorParses(t *testing.T) {
	q := Parse("attachment:budget", ParseOptions{})
	tm, ok := q.Root.(Term)
	if !ok || tm.Field != FieldAttachText || tm.Value != "budget" {
		t.Errorf("attachment:budget parsed to %#v", q.Root)
	}
	if q := Parse(`attachment:"zeppelin budget"`, ParseOptions{}); q.Root.(Term).Match != MatchPhrase {
		t.Errorf("a quoted attachment: value must be a phrase, got %#v", q.Root)
	}
}

// A fault in the text source (the store, the key) is not a verdict on the
// messages: the page is retried, not indexed without its text for good. Before
// this the indexer logged and carried on, and those messages were never re-read.
func TestTextSourceFaultRetriesThePage(t *testing.T) {
	ctx := context.Background()
	user := testUser(t)
	fs := newFakeStore()
	m := withAttachments(msg(t, 1, "Plan", "see attached"))
	fs.put(user, m, "created")
	flaky := &flakyTexts{fail: true, text: "zeppelin"}
	ix := newAttachIndexer(t, fs, flaky)
	if _, err := ix.Sync(ctx, user); err == nil {
		t.Fatal("a failing text source did not fail the pass")
	}
	flaky.fail = false
	if _, err := ix.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	if got := hitIDs(t, ix, user, "zeppelin"); len(got) != 1 {
		t.Errorf("after the fault cleared the message is not searchable by its attachment: %v", got)
	}
}

type flakyTexts struct {
	fail bool
	text string
}

func (f *flakyTexts) Texts(_ context.Context, _ ulid.ULID, ids []ulid.ULID) (map[ulid.ULID]string, error) {
	if f.fail {
		return nil, errors.New("store unavailable")
	}
	out := map[ulid.ULID]string{}
	for _, id := range ids {
		out[id] = f.text
	}
	return out, nil
}
