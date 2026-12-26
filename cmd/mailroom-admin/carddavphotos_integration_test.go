// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/carddav"
	"mailroom/internal/store"
	"mailroom/internal/vcard"
)

var photoColors = map[string]color.RGBA{"red": {0xFF, 0, 0, 0xFF}, "green": {0, 0xFF, 0, 0xFF}, "blue": {0, 0, 0xFF, 0xFF}, "white": {0xFF, 0xFF, 0xFF, 0xFF}}

// picture is a PNG of one color, as someone else's program would have written it.
func picture(name string) []byte {
	m := image.NewRGBA(image.Rect(0, 0, 40, 40))
	for i := range 1600 {
		m.SetRGBA(i%40, i/40, photoColors[name])
	}
	var b bytes.Buffer
	_ = png.Encode(&b, m)
	return b.Bytes()
}

func photoLine(name string) string {
	return "PHOTO;ENCODING=b;TYPE=PNG:" + base64.StdEncoding.EncodeToString(picture(name))
}

const photoLink = "PHOTO;VALUE=uri:https://photos.example.com/a.jpg"

// colorOf names the color of a JPEG.
func colorOf(t *testing.T, b []byte) string {
	t.Helper()
	m, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("not a JPEG: %v", err)
	}
	r, g, bl, _ := m.At(20, 20).RGBA()
	best, by := "", uint32(1<<31)
	for n, c := range photoColors {
		cr, cg, cb, _ := c.RGBA()
		d := max(r, cr) - min(r, cr) + max(g, cg) - min(g, cg) + max(bl, cb) - min(bl, cb)
		if d < by {
			best, by = n, d
		}
	}
	return best
}

// photo is what a contact shows: a color, with * when it is their own, "link" or "".
func (b *carddavBook) photo(address string) (out string) {
	b.t.Helper()
	c := b.contact(address)
	// The filter says the same as the contact.
	b.in(func(tx *store.UserTx) error {
		yes := true
		ids, _, err := tx.QueryContacts(context.Background(), store.ContactQueryFilter{HasPhoto: &yes}, 100, true)
		if slices.Contains(ids, c.ID) != (c.Photo != nil) {
			b.t.Errorf("%s: the filter disagrees with the photo %v", address, c.Photo)
		}
		return err
	})
	if c.PhotoIsLink {
		out = "link"
	}
	if c.Photo == nil {
		return out
	}
	var ct []byte
	b.in(func(tx *store.UserTx) (err error) {
		ct, _, err = tx.ReadPhoto(context.Background(), c.Photo.ID)
		return err
	})
	raw, err := b.conn.OpenPhoto(context.Background(), b.f.uid, c.Photo.ID, ct)
	if err != nil {
		b.t.Fatal(err)
	}
	return out + colorOf(b.t, raw) + map[bool]string{true: "*"}[c.Photo.Own]
}

// choose sets a contact's photo, or removes it for "".
func (b *carddavBook) choose(address, name string) {
	b.t.Helper()
	var p *store.SealedPhoto
	digest := ""
	if name != "" {
		var err error
		if p, digest, err = b.conn.PreparePhoto(context.Background(), b.f.uid, picture(name)); err != nil {
			b.t.Fatal(err)
		}
	}
	id := b.contact(address).ID
	b.in(func(tx *store.UserTx) error { return tx.SetContactPhoto(context.Background(), id, p, digest) })
}

// photoThere is the photo of a card on the server.
func (b *carddavBook) photoThere(name string) string {
	b.t.Helper()
	card, err := b.f.server.Card(context.Background(), base+"empty/"+name)
	if err != nil || card.Gone {
		b.t.Fatal(err, card.Gone)
	}
	parsed, err := vcard.Parse(card.Raw)
	if err != nil {
		b.t.Fatal(err)
	}
	line, link := parsed.Photo()
	if link {
		return "link"
	}
	if line == nil {
		return ""
	}
	if m, err := png.Decode(bytes.NewReader(line)); err == nil {
		var j bytes.Buffer
		_ = jpeg.Encode(&j, m, nil)
		return colorOf(b.t, j.Bytes()) + " (the original)"
	}
	return colorOf(b.t, line)
}

type photoSteps struct {
	*carddavBook
	seq string
}

// is checks what the contact shows and what the card has ("-": no card), and that
// clients were told of the contact exactly when they had to be.
func (p *photoSteps) is(step, address, shows, card, there string, told bool) {
	p.t.Helper()
	if got := p.photo(address); got != shows {
		p.t.Errorf("%s: shows %q, want %q", step, got, shows)
	}
	if card != "" {
		if got := p.photoThere(card); got != there {
			p.t.Errorf("%s: the card has %q, want %q", step, got, there)
		}
	}
	seq := p.text(`SELECT max(seq)::text FROM app.change_log WHERE user_id = $1 AND object_type = 'Contact'`)
	if got := seq != p.seq; got != told {
		p.t.Errorf("%s: clients told: %v", step, got)
	}
	p.seq = seq
}

func (p *photoSteps) synced(step, address, shows, card, there string, told bool) {
	p.t.Helper()
	if _, err := p.sync(0); err != nil {
		p.t.Fatalf("%s: %v", step, err)
	}
	p.is(step, address, shows, card, there, told)
}

func TestCarddavPhotos(t *testing.T) {
	b := newCarddavBook(t)
	p := &photoSteps{carddavBook: b}
	const ann = "ann@example.com"
	lines := func(more ...string) []string {
		return append([]string{"FN:Ann", "UID:ann", "EMAIL:" + ann}, more...)
	}
	b.put("a.vcf", `"1"`, lines(photoLine("red"))...)
	p.synced("imported", ann, "red", "a.vcf", "red (the original)", true)
	p.synced("nothing new", ann, "red", "a.vcf", "red (the original)", false)
	b.put("a.vcf", `"2"`, lines(photoLine("green"))...)
	p.synced("another there", ann, "green", "a.vcf", "green (the original)", true)
	b.put("a.vcf", `"3"`, lines(photoLine("green"), "X-ODD:1")...)
	p.synced("the same photo in a new version", ann, "green", "a.vcf", "green (the original)", false)
	b.put("a.vcf", `"4"`, lines(photoLink)...)
	p.synced("only an address", ann, "link", "a.vcf", "link", true)
	b.put("a.vcf", `"5"`, lines("PHOTO;ENCODING=b:"+base64.StdEncoding.EncodeToString([]byte("<svg onload=alert(1)>")))...)
	p.synced("not a picture we read", ann, "", "", "", true)
	b.put("a.vcf", `"6"`, lines()...)
	p.synced("none", ann, "", "a.vcf", "", true)

	b.choose(ann, "blue")
	p.is("chosen here", ann, "blue*", "a.vcf", "", true)
	p.synced("sent", ann, "blue", "a.vcf", "blue", true)
	p.synced("quiet", ann, "blue", "a.vcf", "blue", false)
	b.put("a.vcf", `"7"`, lines(photoLine("red"))...)
	p.synced("a newer one from there shows", ann, "red", "a.vcf", "red (the original)", true)

	b.edit(ann, "Ann B")
	p.is("a name", ann, "red", "a.vcf", "red (the original)", true)
	p.synced("an edit of the name leaves the original", ann, "red", "a.vcf", "red (the original)", false)

	b.choose(ann, "")
	p.is("removed here", ann, "", "a.vcf", "red (the original)", true)
	p.synced("removed there", ann, "", "a.vcf", "", true)
	if n := b.text(`SELECT count(*)::text FROM app.contact_photos WHERE user_id = $1`); n != "0" {
		t.Errorf("%s photos are left", n)
	}
	b.choose(ann, "")
	p.is("nothing to remove", ann, "", "a.vcf", "", false)

	b.choose(ann, "red")
	b.choose(ann, "green")
	b.choose(ann, "blue")
	p.is("three in a row", ann, "blue*", "a.vcf", "", true)
	p.synced("the last goes out", ann, "blue", "a.vcf", "blue", true)

	// Both changed it.
	b.choose(ann, "green")
	b.put("a.vcf", `"20"`, lines(photoLine("red"))...)
	p.is("chosen", ann, "green*", "", "", true)
	p.synced("theirs stands", ann, "red", "a.vcf", "red (the original)", true)
	lost := b.lost()
	if len(lost) != 1 || lost[0].Lost.Photo == nil || lost[0].Reason != store.EditChangedThere || !lost[0].CanApply {
		t.Fatalf("lost: %+v", lost)
	}
	if err := b.apply(lost[0]); err != nil {
		t.Fatal(err)
	}
	p.is("applied again", ann, "green*", "a.vcf", "red (the original)", true)
	p.synced("and sent", ann, "green", "a.vcf", "green", true)

	// Again, and then another choice makes the lost one useless.
	b.choose(ann, "blue")
	b.put("a.vcf", `"30"`, lines(photoLine("red"))...)
	p.synced("lost again", ann, "red", "a.vcf", "red (the original)", true)
	b.choose(ann, "white")
	if err := b.apply(b.lost()[0]); !errors.Is(err, addressbook.ErrCantApply) {
		t.Errorf("a photo that was replaced was applied: %v", err)
	}
	p.synced("the newer choice", ann, "white", "a.vcf", "white", true)
	b.choose(ann, "blue")
	b.put("a.vcf", `"40"`, lines(photoLine("red"))...)
	p.synced("lost once more", ann, "red", "a.vcf", "red (the original)", true)
	for _, e := range b.lost() {
		b.in(func(tx *store.UserTx) error { return tx.DismissLostEdit(context.Background(), e.ID) })
	}
	p.is("let go", ann, "red", "a.vcf", "red (the original)", false)
	if n := b.text(`SELECT count(*)::text FROM app.contact_photos WHERE user_id = $1`); n != "1" {
		t.Errorf("%s photos are left", n)
	}

	b.del("a.vcf")
	p.synced("the card is deleted there", ann, "", "", "", true)
}

// cardFile is the file name of the only card on the server.
func (b *carddavBook) cardFile() string {
	b.t.Helper()
	for url := range b.f.server[base+"empty/"].cards {
		return strings.TrimPrefix(url, base+"empty/")
	}
	b.t.Fatal("no card on the server")
	return ""
}

// A contact without a card keeps its photo here, and takes it along to a book.
func TestCarddavPhotoGoesAlong(t *testing.T) {
	b := newCarddavBook(t)
	p := &photoSteps{carddavBook: b}
	const bo = "bo@example.com"
	b.make("Bo", bo)
	b.choose(bo, "red")
	p.synced("no card", bo, "red*", "", "", true)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(b.add(b.contact(bo).ID, bo))
	p.seq = ""
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	card := b.cardFile()
	p.is("added", bo, "red", card, "red", true)

	// The user deletes the card: what it showed stays, and goes along again.
	must(b.remove(bo))
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	p.is("the user deleted the card", bo, "red*", "", "", true)

	// Another choice while the card is being made.
	must(b.add(b.contact(bo).ID, bo))
	_, err := b.conn.Sync(context.Background(), b.f.h.store, b.f.uid, &meddling{fakeBook: b.f.server, then: func() { b.choose(bo, "green") }}, b.book, 0)
	must(err)
	p.is("another choice meanwhile", bo, "green*", "", "", true)
	p.synced("it follows", bo, "green", b.cardFile(), "green", true)
}

// Merging and separating move no photo, and a removed one stays removed.
func TestCarddavPhotosMerge(t *testing.T) {
	b := newCarddavBook(t)
	ctx := context.Background()
	const ann, bo = "ann@example.com", "bo@example.com"
	b.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:"+ann)
	b.put("b.vcf", `"1"`, "FN:Bo", "UID:bo", "EMAIL:"+bo, photoLine("red"))
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	is := func(step, a, bb string) {
		t.Helper()
		if got := b.photo(ann) + " " + b.photo(bo); got != a+" "+bb {
			t.Errorf("%s: %s, want %s %s", step, got, a, bb)
		}
	}
	into, from := b.contact(ann).ID, b.contact(bo).ID
	merge := func() {
		t.Helper()
		b.in(func(tx *store.UserTx) error { _, err := tx.MergeContacts(ctx, into, from); return err })
	}
	separate := func() {
		t.Helper()
		c := b.contact(bo)
		i := slices.IndexFunc(c.Addresses, func(a store.ContactAddress) bool { return a.Address == bo })
		b.in(func(tx *store.UserTx) error {
			_, err := tx.SeparateContact(ctx, into, []ulid.ULID{c.Addresses[i].ID}, nil)
			return err
		})
		from = b.contact(bo).ID
	}
	is("two contacts", "", "red")
	merge()
	is("merged: a card's photo", "red", "red")
	separate()
	is("separated", "", "red")
	b.choose(bo, "blue")
	merge()
	is("merged: one chosen here", "blue*", "blue*")
	b.choose(ann, "")
	is("removed: neither theirs nor the card's", "", "")
	b.choose(ann, "green")
	is("chosen for both", "green*", "green*")
	separate()
	is("separated, each their own", "green*", "blue*")
}

// A card that can't be written to: the user's choice stays in Mailroom.
func TestCarddavPhotoReadOnly(t *testing.T) {
	b := newCarddavBook(t)
	const ann = "ann@example.com"
	p := &photoSteps{carddavBook: b}
	b.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:"+ann, photoLine("red"))
	p.synced("imported", ann, "red", "", "", true)
	b.text(`WITH u AS (UPDATE app.address_books SET read_only = true WHERE user_id = $1 RETURNING 1) SELECT count(*)::text FROM u`)
	b.choose(ann, "")
	p.synced("none, whatever the card says", ann, "", "a.vcf", "red (the original)", true)
	b.choose(ann, "blue")
	p.synced("chosen", ann, "blue*", "a.vcf", "red (the original)", true)
	if q := b.queue(); q != "" {
		t.Errorf("queued: %s", q)
	}
}

// Disconnecting keeps the photos with the contacts, or takes them along.
func TestCarddavPhotosDisconnect(t *testing.T) {
	for _, remove := range []bool{false, true} {
		b := newCarddavBook(t)
		const ann, bo = "ann@example.com", "bo@example.com"
		b.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:"+ann, photoLine("red"))
		b.put("b.vcf", `"1"`, "FN:Bo", "UID:bo", "EMAIL:"+bo, photoLine("green"))
		if _, err := b.sync(0); err != nil {
			t.Fatal(err)
		}
		b.choose(bo, "blue")
		p := &photoSteps{carddavBook: b}
		p.is("before", ann, "red", "", "", true)
		told := func() string {
			return b.text(`SELECT count(*)::text FROM app.change_log WHERE user_id = $1 AND object_id = '` + b.contact(bo).ID.String() + `'`)
		}
		before := told()
		b.in(func(tx *store.UserTx) error {
			_, err := tx.DeleteAddressBookAccount(context.Background(), b.f.acct.ID, remove)
			return err
		})
		if told() == before {
			t.Errorf("remove %t: no client learns that Bo left the address book", remove)
		}
		p.is("after", ann, map[bool]string{false: "red*", true: ""}[remove], "", "", true)
		if got := b.photo(bo); got != "blue*" {
			t.Errorf("Bo's own: %s", got)
		}
	}
}

// The server refuses: the photo stays with the contact, as an edited name does.
func TestCarddavPhotoRefused(t *testing.T) {
	b := newCarddavBook(t)
	const ann = "ann@example.com"
	b.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:"+ann, photoLine("red"))
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	b.choose(ann, "blue")
	if _, err := b.conn.Sync(context.Background(), b.f.h.store, b.f.uid, refusing{b.f.server}, b.book, 0); err != nil {
		t.Fatal(err)
	}
	if got, lost := b.photo(ann), b.lost(); got != "blue*" || len(lost) != 1 || lost[0].Lost.Photo == nil {
		t.Fatalf("shows %s, lost %+v", got, lost)
	}
	if err := b.apply(b.lost()[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	if got := b.photo(ann) + " " + b.photoThere("a.vcf"); got != "blue blue" {
		t.Error(got)
	}
}

// A card with no room for it: the photo stays in Mailroom, and shows.
func TestCarddavPhotoNoRoom(t *testing.T) {
	b := newCarddavBook(t)
	p := &photoSteps{carddavBook: b}
	const ann = "ann@example.com"
	b.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:"+ann, "NOTE:"+strings.Repeat("x", vcard.MaxBytes-200))
	p.synced("imported", ann, "", "", "", true)
	b.choose(ann, "blue")
	p.synced("no room", ann, "blue*", "", "", true)
	lost := b.lost()
	if len(lost) != 1 || lost[0].Reason != store.EditCantHold || lost[0].Lost.Photo == nil {
		t.Fatalf("lost: %+v", lost)
	}
	b.put("a.vcf", `"2"`, "FN:Ann", "UID:ann", "EMAIL:"+ann)
	p.synced("room again", ann, "blue*", "a.vcf", "", false)
	b.choose(ann, "blue")
	p.seq = ""
	p.synced("sent", ann, "blue", "a.vcf", "blue", true)
}

// A server that calls every card changed at every sync makes no work of a photo that
// is the same, and one that did change is still read.
func TestCarddavPhotoReadOnce(t *testing.T) {
	b := newCarddavBook(t)
	const ann = "ann@example.com"
	b.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:"+ann, photoLine("red"))
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	id := b.contact(ann).Photo.ID
	b.put("a.vcf", `"2"`, "FN:Ann C", "UID:ann", "EMAIL:"+ann, photoLine("red"))
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	if c := b.contact(ann); c.UserDisplayName == nil || *c.UserDisplayName != "Ann C" || c.Photo == nil || c.Photo.ID != id {
		t.Errorf("the same photo in a new version: %+v", c)
	}
	b.put("a.vcf", `"3"`, "FN:Ann C", "UID:ann", "EMAIL:"+ann, photoLine("green"))
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	if got := b.photo(ann); got != "green" {
		t.Error(got)
	}
}

type refusing struct{ fakeBook }

func (refusing) Save(context.Context, carddav.Card, []byte) (carddav.Card, error) {
	return carddav.Card{}, &carddav.StatusError{Status: 403}
}

// Two cards, and the first can't be written to: once the other has the user's photo,
// theirs still shows, and not the first card's.
func TestCarddavPhotoTwoCards(t *testing.T) {
	b := newCarddavBook(t)
	const ann, bo = "ann@example.com", "bo@example.com"
	b.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:"+ann, photoLine("red"))
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	b.put("b.vcf", `"1"`, "FN:Bo", "UID:bo", "EMAIL:"+bo)
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	b.in(func(tx *store.UserTx) error {
		_, err := tx.MergeContacts(context.Background(), b.contact(ann).ID, b.contact(bo).ID)
		return err
	})
	b.text(`WITH u AS (UPDATE app.address_book_cards SET read_only = true WHERE user_id = $1 AND uid = 'ann' RETURNING 1) SELECT count(*)::text FROM u`)
	for _, step := range []struct{ choose, shows, there string }{{"blue", "blue*", "blue"}, {"", "", ""}, {"green", "green*", "green"}} {
		b.choose(ann, step.choose)
		if _, err := b.sync(0); err != nil {
			t.Fatal(err)
		}
		if got := b.photo(ann); got != step.shows {
			t.Errorf("chose %q: shows %q", step.choose, got)
		}
		if got := b.photoThere("b.vcf") + ", " + b.photoThere("a.vcf"); got != step.there+", red (the original)" {
			t.Errorf("chose %q: the cards have %s", step.choose, got)
		}
	}
}
