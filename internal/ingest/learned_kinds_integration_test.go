// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package ingest

import (
	"context"
	"fmt"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/kind"
	"mailroom/internal/placement"
	"mailroom/internal/store"
)

// ONE ADDRESS, A NEWSLETTER AND SIGN-IN CODES (#627), end to end: what the user files
// teaches its own kind of mail, and so does a correction.
func TestLearnedSortingKeepsKindsApart(t *testing.T) {
	f := newFixture(t)
	areas := f.lpAreas(t)
	ctx := context.Background()
	const from = "paper@news.example"
	ingest := func(subject string, extra ...string) ulid.ULID {
		t.Helper()
		uid := lpUID.Add(1)
		res, err := f.ing.Ingest(ctx, f.userID, f.dek, f.dekID,
			rawFrom(from, subject, fmt.Sprintf("k-%d-%s@example.com", uid, f.userID), extra...), f.prov(f.mailboxA, uid, nil))
		if err != nil {
			t.Fatal(err)
		}
		return res.MessageID
	}
	letter := func() ulid.ULID {
		return ingest("The week in short", "List-Id: <weekly.news.example>", "List-Unsubscribe: <https://news.example/u>", "Precedence: list")
	}
	code := func() ulid.ULID { return ingest("Your sign-in code") }
	plain := func() ulid.ULID { return ingest("Hello") } // no known kind
	learned := func(id ulid.ULID, area, why string, want int) {
		t.Helper()
		if n := f.lpLabelBy(t, id, areas[area], store.LabelByLearned); n != want {
			t.Errorf("%s: learned %s label = %d, want %d", why, area, n, want)
		}
	}
	view := func(id ulid.ULID) store.LearnedSenderView {
		t.Helper()
		var v store.LearnedSenderView
		if err := f.st.UserTx(ctx, f.userID, func(tx *store.UserTx) (err error) {
			v, err = tx.LearnedSenderViewOfMessage(ctx, from, id, placement.NewSender(from, placement.FromHeaders{Fields: 1, Raw: []string{from}, Parsed: []string{from}}, nil))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return v
	}

	f.lpRefile(t, letter(), areas, "Promotions")
	learned(letter(), "Promotions", "the next newsletter", 1)
	first := code()
	learned(first, "Promotions", "a code, when only a newsletter was filed", 0)
	learned(plain(), "Promotions", "mail of no known kind goes by all filings", 1)
	if v := view(first); v.Kind != string(kind.Event) || v.Address.Verdict != placement.OtherKind || v.Address.Acting || v.DecidedBy != "address" {
		t.Errorf("the card of a code = %+v", v)
	}

	f.lpRefile(t, first, areas, "Forums")
	second := code()
	learned(second, "Forums", "the next code", 1)
	learned(letter(), "Promotions", "a newsletter, after a code was filed elsewhere", 1)
	learned(plain(), "Promotions", "no known kind, and the filings disagree", 0)

	// A correction of a code says nothing about the newsletter.
	f.lpUpdate(t, second, store.EmailUpdate{RemoveLabelIDs: []ulid.ULID{areas["Forums"].LabelID}})
	learned(code(), "Forums", "a code after the correction", 0)
	last := letter()
	learned(last, "Promotions", "a newsletter after the correction of a code", 1)
	if v := view(last); v.Kind != string(kind.Bulk) || !v.Address.Acting || v.Address.Filings != 1 {
		t.Errorf("the card of a newsletter = %+v", v)
	}
}
