// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/filingeval"
	"mailroom/internal/kind"
	"mailroom/internal/store"
)

func TestFilingKindReport(t *testing.T) {
	news, updates := ulid.ULID{1}, ulid.ULID{2}
	names := map[ulid.ULID]string{news: "News\x1b[31m", updates: "Updates"}
	mail := map[ulid.ULID]kindMail{}
	var raw []filingeval.Filing
	add := func(sender string, s kind.Stream, by string, area ulid.ULID) {
		id := ulid.ULID{9, byte(len(mail))}
		mail[id] = kindMail{sender: sender, stream: s}
		if by != "" {
			raw = append(raw, filingeval.Filing{Message: id, Sender: sender, Area: area, By: by})
		}
	}
	// One address with a newsletter and codes. The newsletter was filed, and learned
	// sorting took the codes along.
	for range 3 {
		add("paper@x.example", kind.Bulk, "user", news)
		add("paper@x.example", kind.Event, store.LabelByLearned, news)
	}
	add("paper@x.example", kind.Bulk, store.LabelByLearned, news)
	add("paper@x.example", kind.NoStream, store.LabelByLearned, news)
	// Filed into two areas, and the kind tells them apart.
	add("shop@x.example", kind.Bulk, "user", news)
	add("shop@x.example", kind.Event, "user", updates)
	// One kind only, and one that went by its domain.
	for range 5 {
		add("list@x.example", kind.Bulk, "user", news)
	}
	add("other@x.example", kind.Bulk, store.LabelByLearned, news)

	var b strings.Builder
	printFilingKindReport(&b, mail, raw, names, ulid.ULID{})
	flat := strings.Join(strings.Fields(b.String()), " ")
	for _, l := range []string{
		"16 message(s) from 4 sender(s)",
		"1 of 2 sender(s) with at least four messages have two or more of at least two kinds",
		"they sent 8 message(s), and 3 of these are not of the sender's most common kind",
		"10 message(s), from 3 sender(s): 2 always into one area, 1 into several",
		"the kind alone tells the areas apart for 1 of the 1",
		"ALL 6 1 1 3 1",
		"no longer follow them: 1 sender(s) and kinds",
	} {
		if !strings.Contains(flat, l) {
			t.Errorf("the report does not say %q:\n%s", l, b.String())
		}
	}
	if strings.Contains(b.String(), "@") || strings.Contains(b.String(), "\x1b") {
		t.Errorf("an address or a control character is printed:\n%s", b.String())
	}
}

// Every kind has a stream, or is known to have none.
func TestEveryKindHasAStream(t *testing.T) {
	for _, k := range kind.Kinds() {
		if (kind.StreamOf(k) == kind.NoStream) != (k == kind.Unknown) {
			t.Errorf("%s has the stream %q", k, kind.StreamOf(k))
		}
	}
}
