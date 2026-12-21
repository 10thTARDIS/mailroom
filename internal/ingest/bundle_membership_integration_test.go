// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package ingest

// BUNDLE MEMBERSHIP at ingest (ADR-065 sections 3 and 4): new mail from a
// bundle's member lands in that bundle as the bundle area's own label, after
// block, after the user's rules, before learned placement, and keeps out of the
// push unless the bundle notifies or the sender is a VIP.
//
// PROBE (the issue's negative control): in ingest.go move the
// applyBundleMembershipAtIngest call ABOVE applyRules, or delete the
// `r.ByLabel` check in store.bundleMembership. TestBundleNeverOverARulesPlacement
// goes red: the bundle's own label lands on mail a rule filed in Forums.

import (
	"context"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/rules"
	"mailroom/internal/store"
)

// bundle creates a bundle area with the given members and returns its view.
func (f *fixture) bundle(t *testing.T, name string, notify bool, members ...store.AreaMember) store.AreaView {
	t.Helper()
	ctx := context.Background()
	var out store.AreaView
	if err := f.st.UserTx(ctx, f.userID, func(tx *store.UserTx) error {
		id, err := tx.CreateArea(ctx, store.AreaRow{
			Name: name, Position: 50, Presentation: store.AreaPresentationBundle, Notify: notify, Members: members,
		})
		if err != nil {
			return err
		}
		views, err := tx.ListAreas(ctx)
		if err != nil {
			return err
		}
		for _, v := range views {
			if v.ID == id {
				out = v
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("create bundle %s: %v", name, err)
	}
	if out.Name != name {
		t.Fatalf("bundle %s not listed", name)
	}
	return out
}

func addrMember(a string) store.AreaMember {
	return store.AreaMember{Kind: store.AreaMemberAddress, Key: a}
}
func listMember(k string) store.AreaMember {
	return store.AreaMember{Kind: store.AreaMemberList, Key: k}
}

// bundleOwn counts msgID's rows for area's own label, any attribution.
func (f *fixture) bundleOwn(t *testing.T, msgID ulid.ULID, area store.AreaView) int {
	t.Helper()
	return f.scalar(t, `SELECT count(*) FROM app.message_labels WHERE message_id=$1 AND label_id=$2`,
		msgID.String(), area.LabelID.String())
}

// resolved returns the resolver's area for msgID and the stored messages.area_id.
func (f *fixture) resolved(t *testing.T, msgID ulid.ULID) (resolver *ulid.ULID, stored string) {
	t.Helper()
	ctx := context.Background()
	if err := f.st.UserTx(ctx, f.userID, func(tx *store.UserTx) error {
		res, err := tx.ResolveAreas(ctx, []ulid.ULID{msgID})
		resolver = res[msgID].AreaID
		return err
	}); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if err := f.super.QueryRow(ctx, `SELECT COALESCE(area_id::text, '') FROM app.messages WHERE id=$1`,
		msgID.String()).Scan(&stored); err != nil {
		t.Fatalf("stored area: %v", err)
	}
	return resolver, stored
}

// ingestBundled live-ingests one plain message from `from` with optional extra headers.
func (f *fixture) ingestBundled(t *testing.T, from string, extra ...string) Result {
	t.Helper()
	uid := lpUID.Add(1)
	res, err := f.ing.Ingest(context.Background(), f.userID, f.dek, f.dekID,
		rawFrom(from, "Note", "bundle-"+ulid.Make().String()+"@example.com", extra...), f.prov(f.mailboxA, uid, nil))
	if err != nil {
		t.Fatalf("ingest from %s: %v", from, err)
	}
	if !res.Created {
		t.Fatalf("ingest from %s: not a new message", from)
	}
	return res
}

// makeVIP seeds a contact for the address (a message into Archive) and marks it VIP.
func (f *fixture) makeVIP(t *testing.T, from string) {
	t.Helper()
	ctx := context.Background()
	if _, err := f.ing.Ingest(ctx, f.userID, f.dek, f.dekID,
		rawFrom(from, "first contact", "vip-seed-"+ulid.Make().String()+"@example.com"), f.prov(f.mailboxB, 9500+int64(len(from)), nil)); err != nil {
		t.Fatalf("seed contact: %v", err)
	}
	if err := f.st.UserTx(ctx, f.userID, func(tx *store.UserTx) error {
		ids, _, err := tx.QueryContacts(ctx, store.ContactQueryFilter{Address: from}, 0, false)
		if err != nil {
			return err
		}
		if len(ids) != 1 {
			t.Fatalf("contact for %s: %d, want 1", from, len(ids))
		}
		vip := true
		_, err = tx.SetContactMarkers(ctx, ids[0], store.ContactMarkersPatch{VIP: &vip})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// ⚠ THE HEADLINE: a member's message lands in its bundle, as the area's own
// label, with the stored area_id equal to the resolver's, exactly one Email
// `created` change row and no writeback; a non-member beside it does not.
func TestBundleMemberMessageLandsInItsBundle(t *testing.T) {
	f := newFixture(t)
	shop := f.bundle(t, "Shopping", false, addrMember("shop@example.com"))

	before := f.changeCount(t, "Email", "created")
	res := f.ingestBundled(t, "Shop <SHOP@example.com>")
	if n := f.bundleOwn(t, res.MessageID, shop); n != 1 {
		t.Fatalf("bundle own label rows = %d, want 1", n)
	}
	if n := f.scalar(t, `SELECT count(*) FROM app.message_labels WHERE message_id=$1 AND label_id=$2 AND applied_by='bundle'`,
		res.MessageID.String(), shop.LabelID.String()); n != 1 {
		t.Errorf("bundle label attributed to 'bundle' = %d, want 1", n)
	}
	resolver, stored := f.resolved(t, res.MessageID)
	if resolver == nil || *resolver != shop.ID {
		t.Fatalf("resolver area = %v, want the bundle %s", resolver, shop.ID)
	}
	if stored != shop.ID.String() {
		t.Errorf("stored messages.area_id = %q, want the resolver's %s", stored, shop.ID)
	}
	if got := f.changeCount(t, "Email", "created") - before; got != 1 {
		t.Errorf("Email created rows = %d, want 1 (the label rides it)", got)
	}
	if n := f.scalar(t, `SELECT count(*) FROM app.change_log WHERE object_type='Email' AND object_id=$1 AND op='updated'`,
		res.MessageID.String()); n != 0 {
		t.Errorf("Email updated rows = %d, want 0", n)
	}
	// NEVER A PROVIDER MOVE at ingest: nothing queued for the server.
	if n := f.scalar(t, `SELECT count(*) FROM app.writeback_intents WHERE message_id=$1`, res.MessageID.String()); n != 0 {
		t.Errorf("writeback intents = %d, want 0 (membership never moves mail on the server)", n)
	}
	if !res.BundleQuiet {
		t.Error("Result.BundleQuiet = false for a bundle with notify off and no VIP")
	}

	// Control: a sender that is not a member is not in the bundle.
	other := f.ingestBundled(t, "other@example.com")
	if n := f.bundleOwn(t, other.MessageID, shop); n != 0 {
		t.Errorf("a non-member carries the bundle label (%d)", n)
	}
	if other.BundleQuiet {
		t.Error("a non-member reported BundleQuiet")
	}
}

// A bulk archive import is history, not an arrival: no membership step.
func TestBundleMembershipSkipsArchiveImport(t *testing.T) {
	f := newFixture(t)
	shop := f.bundle(t, "Shopping", false, addrMember("shop@example.com"))
	res, err := f.ing.IngestArchive(context.Background(), f.userID, f.dek, f.dekID,
		rawFrom("shop@example.com", "old", "bundle-arch-1@example.com"), Archive{MailboxID: f.mailboxB})
	if err != nil {
		t.Fatal(err)
	}
	if n := f.bundleOwn(t, res.MessageID, shop); n != 0 {
		t.Errorf("archive-imported member mail carries the bundle label (%d), want 0", n)
	}
}

// Block decides first and instead: a blocked member goes to Junk and never into the bundle.
func TestBundleNeverOverABlock(t *testing.T) {
	f, junk, _ := blockFixture(t)
	const from = "pest@spam.example"
	shop := f.bundle(t, "Shopping", true, addrMember(from))
	f.block(t, from, store.BlockToJunk)

	res := f.ingestFrom(t, from, "bundle-blocked-1@spam.example", f.mailboxA, 12)
	if !res.Blocked {
		t.Error("Result.Blocked = false")
	}
	if got := f.placement(t, res.MessageID); got != junk.String() {
		t.Errorf("moved_mailbox_id = %q, want Junk %q", got, junk.String())
	}
	if n := f.bundleOwn(t, res.MessageID, shop); n != 0 {
		t.Errorf("a blocked member's message carries the bundle label (%d), want 0", n)
	}
	if res.BundleQuiet {
		t.Error("a blocked message reported BundleQuiet")
	}
}

// ⚠ THE ISSUE'S NEGATIVE CONTROL: a rule's placement wins. The control is the
// same sender with no rule, which the bundle does take.
func TestBundleNeverOverARulesPlacement(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	areas := f.lpAreas(t)
	shop := f.bundle(t, "Shopping", false, addrMember("shop@example.com"))

	// Control first: with no rule the bundle takes the message.
	if c := f.ingestBundled(t, "shop@example.com"); f.bundleOwn(t, c.MessageID, shop) != 1 {
		t.Fatal("control: the bundle did not take a member's message with no rule in play")
	}

	if err := f.st.UserTx(ctx, f.userID, func(tx *store.UserTx) error {
		_, err := tx.CreateRule(ctx, store.RuleRow{
			Name: "shop-to-forums", Enabled: true,
			Conditions: rules.Condition{Field: rules.FieldFrom, Op: rules.OpEquals, Value: "shop@example.com"},
			Actions:    []rules.Action{{Type: rules.ActionAddLabel, Label: areas["Forums"].LabelID.String()}},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	res := f.ingestBundled(t, "shop@example.com")
	if n := f.lpLabelBy(t, res.MessageID, areas["Forums"], store.LabelByRule); n != 1 {
		t.Fatalf("rule's Forums label = %d, want 1 (fixture: the rule must fire)", n)
	}
	if n := f.bundleOwn(t, res.MessageID, shop); n != 0 {
		t.Errorf("bundle label over a rule's placement = %d, want 0", n)
	}
	if resolver, _ := f.resolved(t, res.MessageID); resolver == nil || *resolver != areas["Forums"].ID {
		t.Errorf("resolved area = %v, want Forums (the rule's)", resolver)
	}
	if res.BundleQuiet {
		t.Error("a rule-placed message reported BundleQuiet: it did not enter a bundle")
	}
}

// The list key wins over the address when they name different bundles; an
// address-only message goes to the address's bundle.
func TestBundleListKeyBeatsAddress(t *testing.T) {
	f := newFixture(t)
	byAddr := f.bundle(t, "By address", false, addrMember("shop@example.com"))
	byList := f.bundle(t, "By list", false, listMember("news.example.com"))

	res := f.ingestBundled(t, "shop@example.com", "List-Id: Store news <news.example.com>")
	if n := f.bundleOwn(t, res.MessageID, byList); n != 1 {
		t.Errorf("list bundle label = %d, want 1 (the list key wins)", n)
	}
	if n := f.bundleOwn(t, res.MessageID, byAddr); n != 0 {
		t.Errorf("address bundle label = %d, want 0", n)
	}
	// Control: the same address without the list goes to the address's bundle.
	plain := f.ingestBundled(t, "shop@example.com")
	if n := f.bundleOwn(t, plain.MessageID, byAddr); n != 1 {
		t.Errorf("address bundle label (no list) = %d, want 1", n)
	}
	if n := f.bundleOwn(t, plain.MessageID, byList); n != 0 {
		t.Errorf("list bundle label (no list header) = %d, want 0", n)
	}
}

// Membership is explicit and learned placement is inferred: an inferred
// placement never overrides it. The control is a sender learned placement DOES
// file, so the zero below is not "learned placement never ran".
func TestBundleBeatsLearnedPlacement(t *testing.T) {
	f := newFixture(t)
	areas := f.lpAreas(t)
	f.lpFile(t, "alice@example.com", 2, areas, "Updates")
	f.lpFile(t, "bob@example.com", 2, areas, "Updates")
	shop := f.bundle(t, "Shopping", false, addrMember("alice@example.com"))

	// Control: bob is not a member; learned placement files him in Updates.
	ctl := f.lpIngest(t, "bob@example.com")
	if n := f.lpLabelBy(t, ctl, areas["Updates"], store.LabelByLearned); n != 1 {
		t.Fatalf("control: learned label for a non-member = %d, want 1 (fixture: learned placement must act)", n)
	}

	msg := f.lpIngest(t, "alice@example.com")
	if n := f.bundleOwn(t, msg, shop); n != 1 {
		t.Fatalf("bundle label = %d, want 1", n)
	}
	if n := f.lpLabelBy(t, msg, shop, store.LabelByBundle); n != 1 {
		t.Errorf("bundle label applied_by = 'bundle' rows = %d, want 1", n)
	}
	if n := f.lpLabelBy(t, msg, areas["Updates"], store.LabelByLearned); n != 0 {
		t.Errorf("learned label over the bundle = %d, want 0", n)
	}
	if n := f.lpPlacements(t, msg); n != 0 {
		t.Errorf("learned placement rows over the bundle = %d, want 0", n)
	}
}

// The push decision (ADR-065 section 4): quiet when notify is off, not when it is
// on, and never for a VIP. Mail that did not enter a bundle is unaffected.
func TestBundleQuietDecision(t *testing.T) {
	f := newFixture(t)
	f.bundle(t, "Quiet", false, addrMember("quiet@example.com"), addrMember("vip@example.com"))
	f.bundle(t, "Loud", true, addrMember("loud@example.com"))
	f.makeVIP(t, "vip@example.com")

	cases := []struct {
		from string
		want bool
		why  string
	}{
		{"quiet@example.com", true, "notify off: no push"},
		{"loud@example.com", false, "notify on: pushes"},
		{"vip@example.com", false, "a VIP pushes even when the bundle does not notify"},
		{"nobody@example.com", false, "not in a bundle: unaffected"},
	}
	for _, tc := range cases {
		if got := f.ingestBundled(t, tc.from).BundleQuiet; got != tc.want {
			t.Errorf("%s: BundleQuiet = %v, want %v (%s)", tc.from, got, tc.want, tc.why)
		}
	}
}
