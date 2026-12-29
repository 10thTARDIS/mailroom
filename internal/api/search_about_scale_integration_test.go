// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/embed"
	"mailroom/internal/search"
	"mailroom/internal/search/tantivy"
)

// TestAboutAtScale measures Email/query with about: from end to end, on the real
// engine and model, against ADR-067's budget: p95 under 100 ms for 100,000 messages of
// four pieces. It takes minutes and its verdict depends on the machine, so it runs only
// when MAILROOM_ABOUT_SCALE says how many messages to make.
func TestAboutAtScale(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("MAILROOM_ABOUT_SCALE"))
	if n == 0 {
		t.Skip("MAILROOM_ABOUT_SCALE is not set")
	}
	model, err := embed.Load(os.Getenv("MAILROOM_TEST_SEARCH_MODEL_DIR"))
	if err != nil {
		t.Fatal(err)
	}
	if !tantivy.Available() {
		t.Fatal("this needs the real engine: -tags tantivy")
	}
	h := newAPIHarness(t)
	a, _ := seedTwo(t, h.super)
	ctx := context.Background()
	user, account, inbox, thread := a.UserID.String(), a.AccountID.String(), a.InboxID.String(), a.ThreadID.String()
	// content_hash starts with the number of the message, which is what its text is
	// made from. One message in 100 is unread, one in 10,000 is from the rare sender.
	const id = `'01J' || lpad(i::text, 7, '0') || '0123456789ABCDEF'`
	const hash = `int8send(i::bigint) || decode(repeat('00', 24), 'hex')`
	for _, q := range []string{
		`INSERT INTO app.blobs (user_id, content_hash, size_plain, size_stored, dek_id)
		 SELECT $1, ` + hash + `, 100, 132, '01J00000000123456789ABCDEF' FROM generate_series(1, $2::int) i`,
		`INSERT INTO app.messages (id, user_id, content_hash, thread_id, subject, snippet, from_name, from_address, received_at, size_bytes, is_seen)
		 SELECT ` + id + `, $1, ` + hash + `, '` + thread + `', 'Message ' || i, '', 'Sender',
		   CASE WHEN i % 10000 = 7 THEN 'rare@example.com' ELSE 's' || i % 500 || '@example.com' END,
		   now() - i * interval '10 minutes', 4000, i % 100 <> 0 FROM generate_series(1, $2::int) i`,
		`INSERT INTO app.message_provenance (id, user_id, message_id, account_id, mailbox_id, uid, uidvalidity)
		 SELECT '01K' || lpad(i::text, 7, '0') || '0123456789ABCDEF', $1, ` + id + `, '` + account + `', '` + inbox + `', 5000 + i, 1
		 FROM generate_series(1, $2::int) i`,
	} {
		if _, err := h.super.Exec(ctx, q, user, n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.super.Exec(ctx, `ANALYZE app.messages, app.message_provenance`); err != nil {
		t.Fatal(err)
	}

	ix, err := search.NewIndexer(t.TempDir(), tantivy.Open, search.NewStoreSource(h.store), longText{}, search.WithEmbedder(model))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	start := time.Now()
	if _, err := ix.Reindex(ctx, a.UserID); err != nil {
		t.Fatal(err)
	}
	st, err := ix.Stats(ctx, a.UserID)
	if err != nil || st.Pieces < 4*n {
		t.Fatalf("%+v, %v", st, err)
	}
	t.Logf("indexed %d messages, %d pieces, in %s", st.Documents, st.Pieces, time.Since(start).Round(time.Second))
	var mu sync.Mutex
	scans := map[search.TimingKind][]time.Duration{}
	h.api.SetSearch(search.NewService(ix, search.NewStoreResolver(h.store), search.WithSearchTiming(func(k search.TimingKind, d time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		scans[k] = append(scans[k], d)
	})))

	p := func(d []time.Duration, q float64) time.Duration {
		slices.Sort(d)
		return d[int(q*float64(len(d)-1))].Round(100 * time.Microsecond)
	}
	var all []time.Duration
	// The same words without about:, to see what of it is about:.
	for _, q := range []string{"", " is:unread", " after:2020-01-01", " is:important"} {
		var took []time.Duration
		for i := range 40 {
			start := time.Now()
			call(t, h.api.methods["Email/query"], a.UserID, map[string]any{"filter": map[string]any{"query": topic(uint64(i)+1<<40) + q},
				"sort": []any{map[string]any{"property": "relevance"}}, "limit": 50})
			took = append(took, time.Since(start))
		}
		t.Logf("ordinary:%-23s p50 %8s  p95 %8s  max %8s", q, p(took, 0.5), p(took, 0.95), p(took, 1))
	}
	for _, filter := range []string{"", " is:unread", " from:s7@example.com", " after:2020-01-01", " -from:s7@example.com", " from:rare@example.com", " after:2020-01-01 is:pinned", " from:nobody@example.com", " is:important"} {
		var took []time.Duration
		found := 0
		for i := range 40 {
			q := fmt.Sprintf(`about:"%s"`, topic(uint64(i)+1<<40)) + filter
			raw := mustJSON(t, map[string]any{"filter": map[string]any{"query": q}, "sort": []any{map[string]any{"property": "relevance"}}, "limit": 50, "calculateTotal": true})
			start := time.Now()
			_, mErr := h.api.methods["Email/query"](ctx, a.UserID, raw)
			took = append(took, time.Since(start))
			if mErr != nil {
				t.Fatalf("%s: %+v", q, mErr)
			}
			if i == 0 {
				found = len(call(t, h.api.methods["Email/query"], a.UserID, map[string]any{"filter": map[string]any{"query": q}})["ids"].([]any))
			}
		}
		all = append(all, took...)
		t.Logf("about:%-26s p50 %8s  p95 %8s  max %8s  (%d on the first page)", filter, p(took, 0.5), p(took, 0.95), p(took, 1), found)
	}
	for k, d := range scans {
		t.Logf("%-8s p50 %8s  p95 %8s", k, p(d, 0.5), p(d, 0.95))
	}
	if got := p(all, 0.95); got > 100*time.Millisecond {
		t.Errorf("p95 of all is %s, over 100 ms", got)
	}
}

// longText gives each message about 3,900 characters of its own.
type longText struct{}

func (longText) Raw(_ context.Context, _ ulid.ULID, hash []byte) ([]byte, error) {
	return []byte("Content-Type: text/plain\r\n\r\n" + words(binary.BigEndian.Uint64(hash), 640) + "\r\n"), nil
}

var wordList = strings.Fields(`time year people way day man thing woman life child world school state family
	student group country problem hand part place case week company system program question work government number
	night point home water room mother area money story fact month lot right study book eye job word business issue
	side kind head house service friend father power hour game line end member law car city community name president
	team minute idea kid body information back parent face others level office door health person art war history
	party result change morning reason research girl guy moment air teacher force education foot boy age policy
	music invoice flight garden doctor kitchen holiday insurance ticket birthday lunch train passport`)

// words makes up text: one word in twenty from the list, which is what is searched for,
// and the rest from 20,000 others, so that a word is in as many messages as a real one.
func words(seed uint64, n int) string {
	r := rand.New(rand.NewPCG(seed, 2)) //nolint:gosec // made-up text
	out := make([]string, n)
	for i := range out {
		if r.IntN(20) == 0 {
			out[i] = wordList[r.IntN(len(wordList))]
		} else {
			w := r.IntN(20000)
			out[i] = string([]byte{byte('b' + w%20), "aeiou"[w/20%5], byte('b' + w/100%20), "aeiou"[w/2000%5], byte('n' + w/10000)})
		}
	}
	return strings.Join(out, " ")
}

func topic(seed uint64) string {
	r := rand.New(rand.NewPCG(seed, 3)) //nolint:gosec // made-up text
	out := make([]string, 4)
	for i := range out {
		out[i] = wordList[r.IntN(len(wordList))]
	}
	return strings.Join(out, " ")
}
