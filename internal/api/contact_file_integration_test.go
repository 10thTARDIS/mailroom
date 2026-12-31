// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/color"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/auth"
	"mailroom/internal/store"
)

func uploadAs(t *testing.T, a *API, u ulid.ULID, raw []byte) string {
	t.Helper()
	rec := httptest.NewRecorder()
	auth.DevAuth(a.Handler(), u).ServeHTTP(rec, httptest.NewRequest("POST", "/jmap/upload/"+u.String()+"/", bytes.NewReader(raw)))
	var res struct{ BlobID string }
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || res.BlobID == "" {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	return res.BlobID
}

// fileRun asks until the answer is there.
func fileRun(t *testing.T, fn methodFn, user ulid.ULID, args map[string]any) map[string]any {
	t.Helper()
	res := call(t, fn, user, args)
	delete(args, "refresh")
	for range 600 {
		if res["status"] != "running" {
			return res
		}
		time.Sleep(20 * time.Millisecond)
		res = call(t, fn, user, args)
	}
	t.Fatal("it never ended")
	return nil
}

func reportOf(t *testing.T, res map[string]any) map[string]any {
	t.Helper()
	r, ok := res["report"].(map[string]any)
	if !ok {
		t.Fatalf("no report: %v", res)
	}
	return r
}

func expect(t *testing.T, step string, r map[string]any, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if fmt.Sprint(r[k]) != fmt.Sprint(v) {
			t.Errorf("%s: %s is %v, want %v", step, k, r[k], v)
		}
	}
}

func TestContactFile(t *testing.T) {
	h := newComposeHarness(t)
	WithAddressBooks(&addressbook.Connector{Keys: fakeMasterKeys{}})(h.api)
	a, b := seedTwo(t, h.super)
	run := strings.ToLower(store.NewULID().String())
	at := func(who string) string { return who + "-" + run + "@corp.test" }
	for _, who := range []string{"known", "one", "two"} {
		seedContact(t, h.apiHarness, a.UserID, who, at(who), "")
	}
	own := at("me")
	if _, err := h.super.Exec(t.Context(), `INSERT INTO app.identities (id, user_id, account_id, kind, address, display_name, enabled) VALUES ($1, $2, $3, 'fixed', $4, 'Me', true)`,
		store.NewULID().String(), a.UserID.String(), a.AccountID.String(), own); err != nil {
		t.Fatal(err)
	}
	count := func(what, sql string, want int, args ...any) {
		t.Helper()
		var n int
		if err := h.super.QueryRow(t.Context(), sql, append([]any{a.UserID.String()}, args...)...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("%s: %d, want %d", what, n, want)
		}
	}
	const saved = `SELECT count(*) FROM app.contacts WHERE user_id = $1 AND merged_into IS NULL AND saved_at IS NOT NULL`
	const changes = `SELECT count(*) FROM app.change_log WHERE user_id = $1`
	changed := func() (n int) {
		t.Helper()
		if err := h.super.QueryRow(t.Context(), changes, a.UserID.String()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	card := func(lines ...string) string {
		return "BEGIN:VCARD\r\nVERSION:3.0\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCARD\r\n"
	}
	picture := base64.StdEncoding.EncodeToString(pngOf(color.RGBA{0xFF, 0, 0, 0xFF}, 20, 20))
	var file strings.Builder
	file.WriteString(card("FN:Known Person", "EMAIL:"+at("known"), "TEL:1", "CATEGORIES:Family") +
		card("FN:New Person", "EMAIL:"+at("new"), "BDAY:1990-03-04", "PHOTO;ENCODING=b:"+picture, "CATEGORIES:Family,Team") +
		card("FN:Two In One", "EMAIL:"+at("one"), "EMAIL:"+at("two"), "TEL:2") +
		card("FN:Me", "EMAIL:"+own) +
		"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Broken\r\n")
	// Over the size of a batch.
	for i := range 120 {
		file.WriteString(card(fmt.Sprintf("FN:Person %d", i), fmt.Sprintf("TEL:%d", 1000+i)))
	}
	blob := uploadAs(t, h.api, a.UserID, []byte(file.String()))
	want := map[string]any{"entries": 125, "newContacts": 121, "updated": 1, "alreadyHere": 0, "ask": 1, "self": 1, "unreadable": 1,
		"photos": 1, "groups": []string{"Family", "Team"}, "joined": 0}

	before := changed()
	look := reportOf(t, fileRun(t, h.api.contactFilePreview, a.UserID, map[string]any{"blobId": blob}))
	expect(t, "preview", look, want)
	count("saved by a preview", saved, 0)
	if n := changed(); n != before {
		t.Errorf("a preview wrote %d changes", n-before)
	}
	question := look["questions"].([]any)[0].(map[string]any)
	if question["name"] != "Two In One" || question["entry"] != float64(2) || len(question["contactIds"].([]any)) != 2 {
		t.Errorf("question: %v", question)
	}

	// The import says what the preview said, and does it.
	did := reportOf(t, fileRun(t, h.api.contactFileImport, a.UserID, map[string]any{"blobId": blob}))
	expect(t, "import", did, want)
	count("saved", saved, 122)
	count("photos", `SELECT count(*) FROM app.contact_photos WHERE user_id = $1 AND ct IS NOT NULL`, 1)
	count("in Family", `SELECT count(*) FROM app.contact_group_members m JOIN app.contact_groups g ON g.id = m.group_id WHERE m.user_id = $1 AND g.name = 'Family'`, 2)
	count("details from no card", `SELECT count(*) FROM app.contact_details WHERE user_id = $1 AND card_id IS NULL`, 122)
	count("one's name", `SELECT count(*) FROM app.contacts c JOIN app.contact_addresses x ON x.contact_id = c.id WHERE c.user_id = $1 AND x.address = $2 AND c.user_display_name IS NULL`, 1, at("one"))
	count("changes for each new contact", `SELECT count(*) FROM app.contacts c WHERE c.user_id = $1 AND c.saved_at IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM app.change_log l WHERE l.user_id = $1 AND l.object_id = c.id)`, 0)

	// Again: nobody twice, and nothing to tell the clients.
	before = changed()
	again := map[string]any{"newContacts": 0, "updated": 0, "alreadyHere": 122, "ask": 1, "photos": 0, "groups": []string{}}
	expect(t, "a second preview", reportOf(t, fileRun(t, h.api.contactFilePreview, a.UserID, map[string]any{"blobId": blob, "refresh": true})), again)
	expect(t, "a second import", reportOf(t, fileRun(t, h.api.contactFileImport, a.UserID, map[string]any{"blobId": blob, "refresh": true})), again)
	count("saved after a second import", saved, 122)
	if n := changed(); n != before {
		t.Errorf("a second import wrote %d changes", n-before)
	}

	// Someone else's file is no file.
	if _, mErr := h.api.contactFilePreview(t.Context(), b.UserID, mustJSON(t, map[string]any{"blobId": blob})); mErr == nil || mErr.Type != errInvalidArguments {
		t.Errorf("another account's upload: %v", mErr)
	}

	// The user says that they are one person. With no question left the upload goes.
	did = reportOf(t, fileRun(t, h.api.contactFileImport, a.UserID, map[string]any{"blobId": blob, "refresh": true,
		"onePerson": map[string]any{"2": question["contactIds"]}}))
	expect(t, "with an answer", did, map[string]any{"ask": 0, "joined": 1, "updated": 1, "alreadyHere": 122})
	count("saved after the answer", saved, 123)
	if one, two := contactIDFor(t, h.apiHarness, a.UserID, at("one")), contactIDFor(t, h.apiHarness, a.UserID, at("two")); one != two {
		t.Error("they are not one contact")
	}
	if _, mErr := h.api.contactFilePreview(t.Context(), a.UserID, mustJSON(t, map[string]any{"blobId": blob})); mErr == nil {
		t.Error("the upload is still there")
	}
	if res := call(t, h.api.contactFileImport, a.UserID, map[string]any{"blobId": blob}); res["status"] != "done" {
		t.Errorf("the answer went with the upload: %v", res)
	}

	for want, raw := range map[string]string{"notContacts": "hello\nyou", "columns": "Vorname,Nachname\nAnn,Example\n"} {
		res := fileRun(t, h.api.contactFilePreview, a.UserID, map[string]any{"blobId": uploadAs(t, h.api, a.UserID, []byte(raw+run))})
		if res["status"] != "failed" || res["reason"] != want {
			t.Errorf("%s: %v", want, res)
		}
	}
	for why, args := range map[string]map[string]any{
		"no upload": {"blobId": strings.Repeat("ab", 32)}, "nonsense": {"blobId": "x"}, "one contact": {"blobId": blob, "onePerson": map[string]any{"2": []string{a.UserID.String()}}},
		"no number": {"blobId": blob, "onePerson": map[string]any{"x": question["contactIds"]}},
	} {
		if _, mErr := h.api.contactFileImport(t.Context(), a.UserID, mustJSON(t, args)); mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("%s: %v", why, mErr)
		}
	}
}

// probeContactFile is for the isolation tests: A names B's upload. That B's own call
// reads it shows that the probe could have.
func probeContactFile(method string) func(*testing.T, *rlsHarness, rlsUser, rlsUser) {
	return func(t *testing.T, h *rlsHarness, a, b rlsUser) {
		blob := uploadAs(t, h.api, b.UserID, []byte("Name,Email\n"+rlsSentinel+","+strings.ToLower(store.NewULID().String())+"@corp.test\n"))
		args := map[string]any{"blobId": blob}
		res, mErr := invokeAs(t, h, method, a.UserID, args)
		if mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("%s of B's file: %v, %+v", method, res, mErr)
		}
		for range 600 {
			if res, mErr = invokeAs(t, h, method, b.UserID, args); mErr != nil || res["status"] != "running" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if mErr != nil || res["status"] != "done" || reportOf(t, res)["newContacts"] != float64(1) {
			t.Fatalf("CONTROL FAILED: B can't read B's own file (%v, %+v)", res, mErr)
		}
	}
}

// Nothing of a file goes to an address book.
func TestContactFileLeavesAddressBooksAlone(t *testing.T) {
	h := newComposeHarness(t)
	WithAddressBooks(&addressbook.Connector{Keys: fakeMasterKeys{}})(h.api)
	a, _ := seedTwo(t, h.super)
	ctx := t.Context()
	book, card, who := ulid.ULID{}, store.NewULID(), store.NewULID()
	if err := h.store.UserTx(ctx, a.UserID, func(tx *store.UserTx) error {
		acct := store.AddressBookAccount{ID: store.NewULID(), ServerURL: "https://dav.example.com/", Username: "ada", CredentialsCT: []byte("x"), CredentialsDEK: store.NewULID()}
		if err := tx.CreateAddressBookAccount(ctx, acct, "dav", []store.FoundAddressBook{{Href: "https://dav.example.com/f/", Name: "Friends"}}); err != nil {
			return err
		}
		all, err := tx.ListAddressBooks(ctx)
		book = all[0].ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.super.Exec(ctx, `UPDATE app.address_books SET sync_enabled = true WHERE id = $1`, book.String()); err != nil {
		t.Fatal(err)
	}
	if err := h.store.UserTx(ctx, a.UserID, func(tx *store.UserTx) error {
		return tx.ImportCard(ctx, store.NewCard{ID: card, BookID: book, URL: "https://dav.example.com/f/1.vcf", UID: "1", ETag: `"1"`, RawCT: []byte("x"), RawDEK: store.NewULID(),
			State: store.CardLinked, Contact: who, Make: true, Name: "Ann", Addresses: []string{"ann@corp.test"}, Groups: store.CardGroups{Names: []string{"Family"}}})
	}); err != nil {
		t.Fatal(err)
	}
	picture := base64.StdEncoding.EncodeToString(pngOf(color.RGBA{0xFF, 0, 0, 0xFF}, 20, 20))
	file := "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Ann\r\nEMAIL:ann@corp.test\r\nEMAIL:other@corp.test\r\nTEL:1\r\nPHOTO;ENCODING=b:" + picture + "\r\nCATEGORIES:Team\r\nEND:VCARD\r\n" +
		"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Bob\r\nEMAIL:bob@corp.test\r\nCATEGORIES:Family\r\nEND:VCARD\r\n"
	r := reportOf(t, fileRun(t, h.api.contactFileImport, a.UserID, map[string]any{"blobId": uploadAs(t, h.api, a.UserID, []byte(file))}))
	expect(t, "import", r, map[string]any{"updated": 1, "newContacts": 1, "photos": 0, "groups": []string{"Team"}, "groupsInBook": []string{"Family"}})
	var queued int
	if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.contact_intents WHERE user_id = $1`, a.UserID.String()).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 0 {
		t.Errorf("%d edits wait for the address book", queued)
	}
	// The same change made by hand is sent, so the count above can see one.
	call(t, h.api.contactSet, a.UserID, map[string]any{"update": map[string]any{who.String(): map[string]any{"userName": "Annie"}}})
	if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.contact_intents WHERE user_id = $1`, a.UserID.String()).Scan(&queued); err != nil || queued == 0 {
		t.Errorf("control: an edit by hand queued %d, %v", queued, err)
	}
}
