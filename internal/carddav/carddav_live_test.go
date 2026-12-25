// SPDX-License-Identifier: AGPL-3.0-only

//go:build carddavlive

package carddav

// Against a real Radicale (scripts/carddav-live-test.sh): an independent
// implementation, so what it answers is not our own idea of the protocol. The
// server is the REAL guarded transport's target, over TLS, at a private address
// its name is listed for. A missing server fails these tests, never skips them.

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func liveServer(t *testing.T) string {
	t.Helper()
	s := os.Getenv("MAILROOM_TEST_CARDDAV_SERVER")
	if s == "" {
		t.Fatal("MAILROOM_TEST_CARDDAV_SERVER is not set: run scripts/carddav-live-test.sh")
	}
	return s
}

func liveDiscover(t *testing.T, server, password string, private ...string) (Discovery, error) {
	t.Helper()
	c, err := NewClient(NewTransport(private), server, "ada", password, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c.Discover(context.Background())
}

func TestLiveDiscover(t *testing.T) {
	server := liveServer(t)
	base := "https://" + server
	// From the host alone, and from the address of one book.
	d, err := liveDiscover(t, server, "right-password", "radicale")
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(d.Books, func(a, b Book) int { return strings.Compare(a.URL, b.URL) })
	want := []Book{
		{URL: base + "/ada/company/", Name: "Company", ReadOnly: true},
		{URL: base + "/ada/friends/", Name: "Freunde & Familie"},
		{URL: base + "/ada/groups/", Name: "Groups"},
		{URL: base + "/ada/phone/", Name: "Phone"},
	}
	if d.Home != base+"/ada/" || !slices.Equal(d.Books, want) {
		t.Errorf("discovered %+v, want %+v (and not the calendar)", d, want)
	}
	d, err = liveDiscover(t, server+"/ada/friends/", "right-password", "radicale")
	if err != nil || !slices.Contains(d.Books, want[1]) {
		t.Errorf("from a book's own address: %+v, %v", d, err)
	}
}

func TestLiveRefusals(t *testing.T) {
	server := liveServer(t)
	_, err := liveDiscover(t, server, "wrong-password", "radicale")
	if !errors.Is(err, ErrPassword) || strings.Contains(err.Error(), "wrong-password") {
		t.Errorf("a wrong password: %v, want ErrPassword", err)
	}
	if _, err := liveDiscover(t, server, "right-password"); !errors.Is(err, ErrPrivateAddress) {
		t.Errorf("not on the operator's list: %v, want ErrPrivateAddress", err)
	}
}

func liveDo(t *testing.T, c *Client, method, url, body string) string {
	t.Helper()
	u, err := c.address(url)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.do(context.Background(), method, u, map[string]string{"Content-Type": "text/vcard"}, []byte(body))
	if err != nil || r.status >= 300 {
		t.Fatalf("%s %s: %+v, %v", method, url, r, err)
	}
	return r.header.Get("ETag")
}

func TestLiveSync(t *testing.T) {
	ctx := context.Background()
	c, err := NewClient(NewTransport([]string{"radicale"}), liveServer(t), "ada", "right-password", nil)
	if err != nil {
		t.Fatal(err)
	}
	book := "https://" + liveServer(t) + "/ada/friends/"
	person := func(uid, name string) string {
		return "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:" + uid + "\r\nFN:" + name + "\r\nN:" + name + ";;;;\r\nEMAIL:" + uid + "@example.com\r\nEND:VCARD\r\n"
	}
	a, b := book+"a%40x.vcf", book+"b.vcf"
	liveDo(t, c, "PUT", a, person("a", "Åse & Co"))
	liveDo(t, c, "PUT", b, person("b", "Bo"))

	all, err := c.Changes(ctx, book, "")
	if err != nil || !all.Complete || len(all.Token) < 64 || len(all.Cards) != 2 || len(all.Gone) != 0 {
		t.Fatalf("the whole book: %+v, %v", all, err)
	}
	urls := []string{all.Cards[0].URL, all.Cards[1].URL}
	n := 0
	err = c.Cards(ctx, book, urls, func(got Card) error {
		n++
		own, err := c.Card(ctx, got.URL)
		if err != nil || own.Err != nil || got.Err != nil || string(own.Raw) != string(got.Raw) || own.ETag != got.ETag || own.ETag == "" {
			t.Errorf("together %+v (%s)\nalone %+v (%s), %v", got, got.Raw, own, own.Raw, err)
		}
		if !strings.Contains(string(got.Raw), "FN:Åse & Co\r\n") && !strings.Contains(string(got.Raw), "FN:Bo\r\n") {
			t.Errorf("card: %q", got.Raw)
		}
		if !slices.Contains(all.Cards, Ref{URL: got.URL, ETag: got.ETag}) {
			t.Errorf("%s has ETag %s, and the listing says %+v", got.URL, got.ETag, all.Cards)
		}
		return nil
	})
	if err != nil || n != 2 {
		t.Errorf("%d cards, %v", n, err)
	}
	u, _ := c.address(book)
	got, err := c.multiget(ctx, u, urls)
	if err != nil || len(got) != 2 {
		t.Errorf("multiget itself gave %d cards, %v: the test above only proved the fallback", len(got), err)
	}

	if ch, err := c.Changes(ctx, book, all.Token); err != nil || ch.Complete || len(ch.Cards)+len(ch.Gone) != 0 {
		t.Errorf("nothing changed: %+v, %v", ch, err)
	}
	liveDo(t, c, "PUT", a, person("a", "Åse Berg"))
	liveDo(t, c, "DELETE", b, "")
	ch, err := c.Changes(ctx, book, all.Token)
	if err != nil || ch.Complete || len(ch.Cards) != 1 || len(ch.Gone) != 1 || !strings.HasSuffix(ch.Gone[0], "/b.vcf") {
		t.Errorf("one changed, one deleted: %+v, %v", ch, err)
	}
	if card, err := c.Card(ctx, b); err != nil || !card.Gone {
		t.Errorf("the deleted card: %+v, %v", card, err)
	}
	// A token it never gave means the whole book again.
	if ch, err := c.Changes(ctx, book, all.Token[:len(all.Token)-64]+strings.Repeat("0", 64)); err != nil || !ch.Complete || len(ch.Cards) != 1 {
		t.Errorf("an unknown token: %+v, %v", ch, err)
	}
	if ch, err := c.list(ctx, u); err != nil || !ch.Complete || len(ch.Cards) != 1 {
		t.Errorf("the plain listing: %+v, %v", ch, err)
	}
}

// Our own writes, against a server that is not ours.
func TestLiveWrites(t *testing.T) {
	ctx := context.Background()
	c, err := NewClient(NewTransport([]string{"radicale"}), liveServer(t), "ada", "right-password", nil)
	if err != nil {
		t.Fatal(err)
	}
	book := "https://" + liveServer(t) + "/ada/friends/"
	card := func(name string) []byte {
		return []byte("BEGIN:VCARD\r\nVERSION:3.0\r\nUID:w\r\nFN:" + name + "\r\nN:" + name + ";;;;\r\nX-ODD;A=b:kept\r\nEND:VCARD\r\n")
	}
	made, err := c.Create(ctx, book, "w 1.vcf", card("One"))
	if err != nil || made.ETag == "" || !strings.Contains(string(made.Raw), "FN:One") {
		t.Fatalf("create: %+v, %v", made, err)
	}
	if _, err := c.Create(ctx, book, "w 1.vcf", card("Again")); !errors.Is(err, ErrChanged) {
		t.Errorf("create over it: %v", err)
	}
	two, err := c.Save(ctx, made, card("Two"))
	if err != nil || two.ETag == made.ETag || !strings.Contains(string(two.Raw), "FN:Two") || !strings.Contains(string(two.Raw), "X-ODD;A=b:kept") {
		t.Fatalf("save: %+v (%s), %v", two, two.Raw, err)
	}
	if _, err := c.Save(ctx, made, card("Late")); !errors.Is(err, ErrChanged) {
		t.Errorf("save over a newer version: %v", err)
	}
	if err := c.Delete(ctx, made); !errors.Is(err, ErrChanged) {
		t.Errorf("delete a newer version: %v", err)
	}
	if now, err := c.Card(ctx, made.URL); err != nil || !strings.Contains(string(now.Raw), "FN:Two") {
		t.Errorf("after the refusals: %+v, %v", now, err)
	}
	if err := c.Delete(ctx, two); err != nil {
		t.Errorf("delete: %v", err)
	}
	if now, err := c.Card(ctx, made.URL); err != nil || !now.Gone {
		t.Errorf("deleted: %+v, %v", now, err)
	}
}
