// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package ingest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/blob"
	"mailroom/internal/ml"
	"mailroom/internal/store"
)

// SIGN-IN CODES (#628), end to end: what arrives, where it goes and how it is ranked.
func TestSignInCodesAreImportantAndGoToUpdates(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	areas := f.lpAreas(t)
	f.lpAddIdentity(t, "me@mine.example")
	blobs, err := blob.NewFSBlobStore(t.TempDir(), randomKey(t))
	if err != nil {
		t.Fatal(err)
	}
	f.ing = New(f.st, blobs, WithTrustedAuthservIDs([]string{"mx.trusted.example"}), WithScorer(ml.NewScorer(ml.NewRegistry(f.st, blobs, nil))))

	type mail struct {
		from, subject string
		age           time.Duration
		unproven      bool
		extra         []string
	}
	arrive := func(m mail) ulid.ULID {
		t.Helper()
		uid := lpUID.Add(1)
		if !m.unproven {
			d := store.AddressDomain(m.from)
			m.extra = append(m.extra, "Authentication-Results: mx.trusted.example; dkim=pass header.d="+d+"; dmarc=pass header.from="+d)
		}
		p := f.prov(f.mailboxA, uid, nil)
		p.InternalDate = time.Now().Add(-m.age).UTC()
		res, err := f.ing.Ingest(ctx, f.userID, f.dek, f.dekID, rawFrom(m.from, m.subject, fmt.Sprintf("s-%d-%s@example.com", uid, f.userID), m.extra...), p)
		if err != nil {
			t.Fatal(err)
		}
		return res.MessageID
	}
	score := func(id ulid.ULID) float64 {
		t.Helper()
		var s float64
		if err := f.super.QueryRow(ctx, `SELECT score FROM app.triage_scores WHERE user_id = $1 AND message_id = $2`, f.userID.String(), id.String()).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	check := func(why string, m mail, important bool) ulid.ULID {
		t.Helper()
		id := arrive(m)
		if s := score(id); (s >= 0.9) != important {
			t.Errorf("%s: score %.2f, want important = %v", why, s, important)
		}
		return id
	}
	tab := func(why string, id ulid.ULID, want string) {
		t.Helper()
		var got string
		if err := f.super.QueryRow(ctx, `SELECT COALESCE(classified_tab::text, '') FROM app.messages WHERE id = $1`, id.String()).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: in %q, want %q", why, got, want)
		}
	}
	const paper = "paper@news.example"
	bulk := []string{"List-Id: <weekly.news.example>", "List-Unsubscribe: <https://news.example/u>", "Precedence: list"}
	code := mail{from: paper, subject: "482913 is your sign-in code"}

	first := check("a code from an address that never wrote", code, true)
	tab("a code", first, "updates")
	listed := code
	listed.extra = bulk
	tab("a code sent like a newsletter", check("a code sent like a newsletter", listed, true), "updates")
	letter := check("the newsletter", mail{from: paper, subject: "The week in short", extra: bulk}, false)
	tab("the newsletter", letter, "forums")

	// What the user teaches about the newsletter leaves the codes alone.
	f.lpRefile(t, letter, areas, "Promotions")
	next := check("a code after the newsletter was filed", code, true)
	if n := f.lpLabelBy(t, next, areas["Promotions"], store.LabelByLearned); n != 0 {
		t.Error("a code went where the newsletter was filed")
	}
	f.lpRefile(t, next, areas, "Forums")
	if n := f.lpLabelBy(t, arrive(code), areas["Forums"], store.LabelByLearned); n != 1 {
		t.Error("a code did not go where the user filed one")
	}

	unproven := code
	unproven.unproven = true
	check("a code nobody vouched for", unproven, false)
	failed := unproven
	failed.extra = []string{"Authentication-Results: mx.trusted.example; dkim=fail; spf=fail; dmarc=fail header.from=news.example"}
	check("a faked code", failed, false)
	check("a look-alike of the user's own domain", mail{from: "it@rnine.example", subject: "482913 is your sign-in code"}, false)
	old := code
	old.age = 48 * time.Hour
	check("a code from two days ago", old, false)

	link := mail{from: "accounts@new.example", subject: "Verify your account"}
	check("a link from an address that never wrote", link, false)
	earlier := link
	earlier.subject, earlier.age = "Welcome", 3*time.Hour
	arrive(earlier)
	check("the same link from an address that wrote before", link, true)

	// Ranking a newsletter lower says nothing about codes. Ranking a code lower does.
	side := func(id ulid.ULID, s store.LineSide) {
		t.Helper()
		if err := f.st.UserTx(ctx, f.userID, func(tx *store.UserTx) error { return tx.SetLineSide(ctx, id, s) }); err != nil {
			t.Fatal(err)
		}
	}
	side(letter, store.LineSideDrawer)
	last := check("a code after a newsletter was ranked lower", code, true)
	side(last, store.LineSideDrawer)
	last = check("a code after a code was ranked lower", code, false)
	check("another sender's code", mail{from: "login@shop.example", subject: "482913 is your sign-in code"}, true)
	side(last, store.LineSideSurface)
	check("a code after a code was ranked higher", code, true)
}
