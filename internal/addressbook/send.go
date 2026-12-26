// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
	"mailroom/internal/vcard"
)

// SENDING EDITS TO THE CARDS (ADR-066 section 3). Every try starts from the card
// as the server has it now, fetched by itself, and never from what is stored. So
// a change made on a phone meanwhile is kept, and an edit whose answer was lost is
// found done.

const (
	// saveRounds is how often a card that keeps changing under an edit is fetched
	// again at once.
	saveRounds = 5
	// maxEditTries is how often trouble with one card is tried again, once a sync.
	maxEditTries = 5
)

// sendEdits sends the waiting edits of the book. The error is about the server or
// our database; trouble with one card is recorded with its edits.
func (s *syncRun) sendEdits(ctx context.Context) error {
	if s.st.WritebackDisabled() {
		return nil // ingest-only: edits from before it wait
	}
	var cards []ulid.ULID
	if err := s.st.UserTx(ctx, s.userID, func(tx *store.UserTx) (err error) {
		cards, err = tx.CardsWithEdits(ctx, s.book.ID)
		return err
	}); err != nil {
		return err
	}
	for _, id := range cards {
		if err := s.sendCard(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *syncRun) sendCard(ctx context.Context, id ulid.ULID) error {
	var had store.StoredCard
	var old ReadCard
	var edits []store.CardEdit
	var pic []byte
	if err := s.locked(ctx, func(tx *store.UserTx) error {
		var found bool
		var err error
		if had, found, err = tx.LockCard(ctx, id); err != nil {
			return err
		}
		if !found {
			had = store.StoredCard{ID: id} // deleted there since
		}
		if edits, err = tx.CardEdits(ctx, had); err != nil {
			return err
		}
		if had.Contact == nil && had.State != store.CardGroup {
			return end(ctx, tx, edits, store.EditDeletedThere)
		}
		if old, err = s.open(had); err == nil && had.State == store.CardGroup {
			ownName(old.Name, edits)
		}
		if err == nil && had.Contact != nil {
			if want, _, _ := photoEdits("", edits); want != "" {
				pic, err = ownPhoto(ctx, tx, s.master, s.userID, *had.Contact, want)
			}
		}
		return err
	}); err != nil || len(edits) == 0 || had.Contact == nil && had.State != store.CardGroup {
		return err
	}

	var now carddav.Card
	var done merged
	err := carddav.ErrChanged
	for round := 0; round < saveRounds && errors.Is(err, carddav.ErrChanged); round++ {
		if now, err = s.server.Card(ctx, had.URL); err != nil {
			return err
		}
		if now.Err != nil {
			err = now.Err
			break
		}
		if now.Gone {
			return s.endAll(ctx, edits, store.EditDeletedThere)
		}
		if done, err = mergeEdits(now.Raw, storedCard{old.Name, old.Photo, pic}, edits, time.Now()); err != nil {
			return s.endAll(ctx, edits, store.EditReadOnly)
		}
		if done.changed {
			now, err = s.server.Save(ctx, now, done.raw)
		}
	}
	switch {
	case err == nil:
		return s.sent(ctx, id, now, edits, done)
	case carddav.Refused(err):
		return s.endAll(ctx, edits, store.EditRefused)
	case !cardTrouble(err):
		return err
	}
	return s.locked(ctx, func(tx *store.UserTx) error {
		for _, e := range edits {
			if e.Attempts+1 >= maxEditTries {
				err := tx.FinishCardEdit(ctx, e.ID, store.EditTrouble, e.Fields)
				if err != nil {
					return err
				}
			} else if e := tx.RetryCardEdit(ctx, e.ID, err.Error()); e != nil {
				return e
			}
		}
		return nil
	})
}

// cardTrouble reports whether an error is about one card: the account's other
// work goes on, and its state stays.
func cardTrouble(err error) bool {
	var se *carddav.StatusError
	return errors.Is(err, carddav.ErrChanged) || errors.Is(err, carddav.ErrResponse) || errors.Is(err, carddav.ErrRedirects) ||
		errors.As(err, &se) && se.Status != 429 && se.Status != 503
}

func end(ctx context.Context, tx *store.UserTx, edits []store.CardEdit, reason string) error {
	for _, e := range edits {
		if err := tx.FinishCardEdit(ctx, e.ID, reason, e.Fields); err != nil {
			return err
		}
	}
	return nil
}

func (s *syncRun) endAll(ctx context.Context, edits []store.CardEdit, reason string) error {
	return s.locked(ctx, func(tx *store.UserTx) error { return end(ctx, tx, edits, reason) })
}

// sent stores the card as the server now has it, and brings the contact in line.
func (s *syncRun) sent(ctx context.Context, id ulid.ULID, c carddav.Card, edits []store.CardEdit, done merged) error {
	now, err := Read(c).withPicture(ctx, s.userID)
	if err != nil {
		return err
	}
	return s.locked(ctx, func(tx *store.UserTx) error {
		had, found, err := tx.LockCard(ctx, id)
		if err != nil || !found || had.Contact == nil && had.State != store.CardGroup {
			return err
		}
		waiting, err := tx.CardEdits(ctx, had)
		if err != nil {
			return err
		}
		if len(waiting) != len(edits) {
			// The user went on editing. Storing this version would undo that in
			// Mailroom, so all the edits are gone through again: those that are in
			// the card are found done.
			return nil
		}
		old, err := s.open(had)
		if err != nil {
			return err
		}
		if done.name != "" {
			// What the contact shows by now, so that the card's name replaces it if
			// the server's won.
			old.Name = done.name
		}
		switch {
		case now.Unreadable != "" || now.Person.IsGroup != (had.State == store.CardGroup):
			err = tx.KeepUnreadableCard(ctx, id, now.ETag)
		case now.Person.IsGroup:
			var ch store.CardChange
			if ch, err = s.version(had, old, now); err == nil {
				err = tx.ChangeGroupCard(ctx, ch)
			}
		default:
			added := slices.DeleteFunc(done.added, func(d store.EditedDetail) bool {
				return !slices.ContainsFunc(now.Details, func(n store.ContactDetail) bool { return n.Kind == d.Kind && n.Value == d.Value })
			})
			if err = tx.AdoptCardDetails(ctx, *had.Contact, id, added); err == nil {
				err = s.storeVersion(ctx, tx, had, old, now)
			}
		}
		if err != nil {
			return err
		}
		for i, e := range edits {
			if err := tx.FinishCardEdit(ctx, e.ID, done.reasons[i], done.lost[i]); err != nil {
				return err
			}
		}
		s.r.Sent++
		if _, _, at := photoEdits("", edits); at >= 0 && had.Contact != nil && now.Unreadable == "" {
			lost := done.lost[at].Photo != nil
			if lost && done.reasons[at] != store.EditChangedThere {
				return nil // the card can't hold it, so it stays in Mailroom
			}
			return tx.SettleContactPhoto(ctx, *had.Contact, lost)
		}
		return nil
	})
}

// merged is a card with edits made to it.
type merged struct {
	raw     []byte
	changed bool
	// For each edit, why part of it was left out ("" when none was), and that part.
	reasons []string
	lost    []store.CardFields
	// name is the last name the user gave, if the card's was the contact's.
	name string
	// added are details the card may have now: those not yet the card's in Mailroom
	// become so.
	added []store.EditedDetail
}

// storedCard is what mergeEdits needs of the stored card, and of the contact:
// picture is the photo the user chose.
type storedCard struct {
	name, photo string
	picture     []byte
}

// chain is what a run of edits did to one field. The card may have any version of
// it that the user made, when some of the edits were sent before.
type chain[T any] struct {
	was  []T // what the user saw, then each version they made but the last
	now  *T  // nil: removed
	own  bool
	edit int // the last edit in it
}

func nameChain(stored string, edits []store.CardEdit) *chain[string] {
	var out *chain[string]
	for i, e := range edits {
		// A contact whose name was not the card's keeps it, and so does the card.
		if n := e.Fields.Name; n != nil && n.Was == stored && n.Now != "" {
			if out == nil {
				out = &chain[string]{}
			}
			stored = n.Now
			out.was, out.now, out.edit = append(out.was, n.Was), &n.Now, i
		}
	}
	return out
}

// ownName makes the first new name of a group's card a change of the name the card
// has. Two address books can write one group's name in two ways.
func ownName(stored string, edits []store.CardEdit) {
	for _, e := range edits {
		if e.Fields.Name != nil {
			e.Fields.Name.Was = stored
			return
		}
	}
}

func sameEdited(a, b *store.EditedDetail) bool {
	return a != nil && b != nil && a.Kind == b.Kind && a.Label == b.Label && a.Value == b.Value && slices.Equal(a.Parts, b.Parts)
}

func detailChains(edits []store.CardEdit) (out []*chain[store.EditedDetail]) {
	for i, e := range edits {
		// Only those of earlier edits go on: within one, two details may swap.
		before := slices.Clone(out)
		for _, d := range e.Fields.Details {
			at := slices.IndexFunc(before, func(c *chain[store.EditedDetail]) bool { return c.edit < i && sameEdited(c.now, d.Was) })
			if at < 0 {
				c := &chain[store.EditedDetail]{now: d.Now, own: d.Own, edit: i}
				if d.Was != nil {
					c.was = append(c.was, *d.Was)
				}
				out = append(out, c)
				continue
			}
			c := before[at]
			c.was, c.now, c.edit = append(c.was, *c.now), d.Now, i
		}
	}
	return out
}

// mergeEdits makes the edits to raw, the card as the server has it, field by
// field. Where the server still has what the user saw, theirs goes in. Where it
// has something else, that was changed there too and stays (spec section 4a).
//
// stored is the card as Mailroom last had it.
func mergeEdits(raw []byte, stored storedCard, edits []store.CardEdit, at time.Time) (merged, error) {
	out := merged{raw: raw, reasons: make([]string, len(edits)), lost: make([]store.CardFields, len(edits))}
	card, err := vcard.Parse(raw)
	if err != nil {
		return out, err
	}
	if card.NotUnderstood != "" {
		return out, vcard.ErrReadOnly
	}
	loseName := func(c *chain[string], why string) {
		out.reasons[c.edit] = why
		out.lost[c.edit].Name = &store.NameEdit{Was: c.was[0], Now: *c.now}
	}
	lose := func(c *chain[store.EditedDetail], why string) {
		d := store.DetailEdit{Now: c.now, Own: c.own}
		if len(c.was) > 0 {
			d.Was = &c.was[0]
		}
		out.reasons[c.edit] = why
		out.lost[c.edit].Details = append(out.lost[c.edit].Details, d)
	}

	var name *string
	if c := nameChain(stored.name, edits); c != nil {
		out.name = *c.now
		switch there := store.CleanLearnedContactName(card.Person().Name); {
		case there == *c.now:
		case !slices.Contains(c.was, there):
			loseName(c, store.EditChangedThere)
		default:
			if _, err := card.Edit(c.now, nil, at); err != nil {
				loseName(c, store.EditCantHold)
				break
			}
			name = c.now
		}
	}
	items := card.Items()
	used := map[int]bool{}
	var changes []vcard.Change
	for _, c := range detailChains(edits) {
		ch, ok := detailChange(items, used, c)
		if !ok {
			lose(c, store.EditChangedThere)
			continue
		}
		if ch != nil {
			// By itself first, so that one bad value costs only itself.
			if _, err := card.Edit(nil, []vcard.Change{*ch}, at); err != nil {
				lose(c, store.EditCantHold)
				continue
			}
			changes = append(changes, *ch)
		}
		if c.now != nil {
			out.added = append(out.added, *c.now)
		}
	}
	if name != nil || len(changes) > 0 {
		if out.raw, err = card.Edit(name, changes, at); err != nil {
			return out, err
		}
		out.changed = true
	}
	if err := mergePhoto(&out, card, stored, edits, at); err != nil {
		return out, err
	}
	return out, mergeGroups(&out, edits, at)
}

// mergePhoto puts the photo the user chose into out, or takes the card's away. there
// is the card without the other edits.
func mergePhoto(out *merged, there *vcard.Card, stored storedCard, edits []store.CardEdit, at time.Time) error {
	want, seen, last := photoEdits(stored.photo, edits)
	if last < 0 {
		return nil
	}
	lose := func(why string) error {
		out.reasons[last], out.lost[last].Photo = why, &store.PhotoEdit{Now: want}
		return nil
	}
	data, link := there.Photo()
	has := photoDigest(data)
	if link {
		has = linkedPhoto
	}
	switch {
	case has == want:
		return nil
	case !slices.Contains(seen, has):
		return lose(store.EditChangedThere)
	case want != "" && stored.picture == nil:
		return lose(store.EditCantHold)
	}
	card, err := vcard.Parse(out.raw)
	if err != nil {
		return err
	}
	var pic []byte
	if want != "" {
		pic = stored.picture
	}
	raw, err := card.EditPhoto(pic, at)
	if err != nil {
		return lose(store.EditCantHold)
	}
	out.raw, out.changed = raw, true
	return nil
}

// mergeGroups makes the edits of groups to out. Each is about one membership, so
// what was changed there meanwhile stays.
func mergeGroups(out *merged, edits []store.CardEdit, at time.Time) error {
	card, err := vcard.Parse(out.raw)
	if err != nil {
		return err
	}
	edit, key := card.EditCategories, vcard.GroupKey
	if card.Person().IsGroup {
		edit, key = card.EditMembers, vcard.MemberKey
	}
	want := map[string]*string{} // nil: out
	var order []string
	put := func(vals []string, in bool) {
		for _, v := range vals {
			k := key(v)
			if _, ok := want[k]; !ok {
				order = append(order, k)
			}
			if want[k] = nil; in {
				want[k] = &v
			}
		}
	}
	for _, e := range edits {
		if g := e.Fields.Group; g != nil {
			put(g.Remove, false)
			put(g.Add, true)
		}
	}
	if len(order) == 0 {
		return nil
	}
	var add, remove []string
	for _, k := range order {
		if v := want[k]; v != nil {
			add = append(add, *v)
		} else {
			remove = append(remove, k)
		}
	}
	raw, err := edit(add, remove, at)
	if err != nil {
		for i, e := range edits {
			if e.Fields.Group != nil {
				out.reasons[i], out.lost[i].Group = store.EditCantHold, e.Fields.Group
			}
		}
		return nil
	}
	out.changed = out.changed || !bytes.Equal(raw, out.raw)
	out.raw = raw
	return nil
}

// detailChange is what a run of edits of one detail does to the card: nil when it
// is there already. ok is false when the server's version stands.
func detailChange(items []vcard.Item, used map[int]bool, c *chain[store.EditedDetail]) (ch *vcard.Change, ok bool) {
	find := func(want store.EditedDetail) int {
		at := -1
		for i, it := range items {
			got, fits := itemDetail(it)
			if used[i] || !fits || got.Kind != want.Kind || got.Value != want.Value {
				continue
			}
			if got.Label == want.Label {
				return i
			}
			if at < 0 {
				at = i
			}
		}
		return at
	}
	at, seen := -1, store.EditedDetail{}
	for i := len(c.was) - 1; i >= 0 && at < 0; i-- {
		at, seen = find(c.was[i]), c.was[i]
	}
	if at < 0 {
		if c.now == nil {
			return nil, true // gone already
		}
		if n := find(*c.now); n >= 0 {
			used[n] = true
			return nil, true
		}
		if c.own {
			return nil, true // it never was in the card
		}
		if len(c.was) > 0 {
			return nil, false
		}
		add, fits := detailItem(*c.now)
		return &vcard.Change{New: &add}, fits
	}
	used[at] = true
	old := items[at]
	if c.now == nil {
		return &vcard.Change{Old: &old}, true
	}
	now, fits := detailItem(*c.now)
	there, _ := itemDetail(old)
	switch {
	case !fits:
		return nil, false
	case there.Label == c.now.Label || there.Label == seen.Label:
	case c.now.Label == seen.Label:
		now.Label = old.Label // changed only there
	default:
		return nil, false
	}
	if there.Value == c.now.Value && now.Label == there.Label {
		return nil, true
	}
	return &vcard.Change{Old: &old, New: &now}, true
}

var itemKinds = map[vcard.Kind]string{vcard.Email: store.DetailEmail, vcard.Phone: store.DetailPhone, vcard.Address: store.DetailAddress, vcard.URL: store.DetailURL,
	vcard.Organization: store.DetailOrganization, vcard.Title: store.DetailTitle, vcard.Nickname: store.DetailNickname,
	vcard.Note: store.DetailNote, vcard.Birthday: store.DetailBirthday}

// itemDetail is a value of a card as a contact shows it, and false when a contact
// can't hold it. It goes the way of the import, so both say the same.
func itemDetail(i vcard.Item) (store.ContactDetail, bool) {
	var p vcard.Person
	e := []vcard.Entry{{Label: i.Label, Value: i.Value}}
	switch i.Kind {
	case vcard.Email:
		return store.ContactDetail{Kind: store.DetailEmail, Label: i.Label, Value: store.NormalizeAddress(i.Value)}, true
	case vcard.Phone:
		p.Phones = e
	case vcard.Address:
		p.Addresses = []vcard.PostalAddress{{Label: i.Label, Parts: i.Parts}}
	case vcard.URL:
		p.URLs = e
	case vcard.Organization:
		p.Organizations = []string{i.Value}
	case vcard.Title:
		p.Titles = []string{i.Value}
	case vcard.Nickname:
		p.Nicknames = []string{i.Value}
	case vcard.Note:
		p.Notes = []string{i.Value}
	case vcard.Birthday:
		p.Birthday = i.Value
	}
	if ds, _ := details(p); len(ds) == 1 {
		return ds[0], true
	}
	return store.ContactDetail{}, false
}

func detailItem(d store.EditedDetail) (vcard.Item, bool) {
	for k, name := range itemKinds {
		if name != d.Kind {
			continue
		}
		i := vcard.Item{Kind: k, Value: d.Value}
		if slices.Contains([]vcard.Kind{vcard.Phone, vcard.Address, vcard.URL}, k) {
			i.Label = d.Label
		}
		if k == vcard.Address {
			if i.Value = ""; len(d.Parts) != len(i.Parts) {
				return i, false
			}
			copy(i.Parts[:], d.Parts)
		}
		return i, true
	}
	return vcard.Item{}, false
}
