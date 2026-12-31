// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"net/mail"
	"slices"
	"strings"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
	"mailroom/internal/vcard"
)

// Case is what first sync does with a card (ADR-066 section 2).
type Case int

// The cases, in the order they are reported.
const (
	// CaseNew: none of its addresses is known, so it becomes a new contact.
	CaseNew Case = iota
	// CaseNoAddress: a new contact too, with nothing to match it by.
	CaseNoAddress
	// CaseLink: its known addresses belong to one contact, which it is linked to.
	CaseLink
	// CaseSeveral: they belong to several contacts. The user is asked.
	CaseSeveral
	// CaseSecond: another card of this book has that contact. The user is asked:
	// the same person, or two who share an address?
	CaseSecond
	// CaseGroup: a list of other cards and not a person.
	CaseGroup
	// CaseUnreadable: kept and shown, never written back.
	CaseUnreadable
	caseCount
)

// maxCardAddresses is how many of a card's addresses are used, as many as a
// contact the user writes may have.
const maxCardAddresses = store.MaxContactCreateAddresses

// maxMemberUID is what the store takes, as for a card's own.
const maxMemberUID = 500

// ReadCard is what matching needs of a fetched card.
type ReadCard struct {
	URL, ETag string
	Person    vcard.Person
	// Raw is what the server sent.
	Raw []byte
	// Name is the card's name as a contact has it.
	Name string
	// Details are what else the card says of the person. LeftOut counts values
	// that can't be shown, which stay in Raw.
	Details []store.ContactDetail
	LeftOut int
	// Groups is what the card says of groups. LeftOut counts here too.
	Groups store.CardGroups
	// Photo tells its photo from another: a digest of the data, linkedPhoto, or ""
	// for none. picture is the photo made again (withPicture).
	Photo     string
	photoData []byte
	picture   []byte
	// Unreadable says why the card could not be read; "" when it could.
	Unreadable string
	// ReadOnly: it was read, and must not be written to.
	ReadOnly bool
	// Addresses are its email addresses as contacts have them, each once.
	Addresses []string
	// BadAddresses counts those that are not usable, or over the limit.
	BadAddresses int
}

// UID is the card's own name for itself, as it is stored.
func (c ReadCard) UID() string { return store.CleanLearnedContactName(c.Person.UID) }

// Read reads a fetched card.
func Read(c carddav.Card) ReadCard {
	out := ReadCard{URL: c.URL, ETag: c.ETag, Raw: c.Raw}
	card, err := vcard.Parse(c.Raw)
	if err != nil {
		out.Unreadable = err.Error()
		return out
	}
	out.Person, out.ReadOnly = card.Person(), card.NotUnderstood != ""
	out.usePerson()
	out.Groups = groups(card, &out)
	if !out.Person.IsGroup {
		data, link := card.Photo()
		if out.photoData, out.Photo = data, photoDigest(data); link {
			out.Photo = linkedPhoto
		}
	}
	if out.Name == "" && len(out.Addresses) == 0 && len(out.Details) == 0 && !out.Person.IsGroup {
		out.Unreadable = "nothing in it to tell a person by"
	}
	return out
}

// usePerson works out what a contact can have of Person.
func (c *ReadCard) usePerson() {
	seen := map[string]bool{}
	for _, e := range c.Person.Emails {
		a := store.NormalizeAddress(e.Value)
		if seen[a] {
			continue
		}
		seen[a] = true
		parsed, err := mail.ParseAddress(a)
		if err != nil || parsed.Address != a || store.AddressDomain(a) == "" || len(c.Addresses) == maxCardAddresses {
			c.BadAddresses++
			continue
		}
		c.Addresses = append(c.Addresses, a)
	}
	c.Name = store.CleanLearnedContactName(c.Person.Name)
	c.Details, c.LeftOut = details(c.Person)
}

// groups is what a card says of groups. What can't be stored stays in the card, and
// is counted.
func groups(card *vcard.Card, c *ReadCard) store.CardGroups {
	out := store.CardGroups{IsGroup: c.Person.IsGroup}
	names := []string{c.Person.Name}
	if !out.IsGroup {
		names = card.Categories()
	}
	for _, n := range names {
		if n, ok := store.CleanGroupName(n); ok && len(out.Names) < store.MaxCardGroups {
			out.Names = append(out.Names, n)
		} else {
			c.LeftOut++
		}
	}
	if !out.IsGroup {
		return out
	}
	for _, m := range card.Members() {
		// As UID has it, so that the two compare.
		if m = store.CleanLearnedContactName(m); m != "" && len(m) <= maxMemberUID && len(out.Members) < store.MaxGroupMembers {
			out.Members = append(out.Members, m)
		} else {
			c.LeftOut++
		}
	}
	return out
}

// Outcome is what first sync does with one card.
type Outcome struct {
	Card ReadCard
	Case Case
	// Addresses are the card's, without the user's own.
	Addresses []string
	// Contact is the one linked to or made, and zero in the other cases.
	Contact ulid.ULID
	// Ask are the contacts the user is asked about.
	Ask []ulid.ULID
	// Own counts the card's addresses that are the user's own. They are never
	// contacts, so nothing is matched or made by them.
	Own int
	// KeepsName: the user named the contact, and the card says something else.
	// Theirs stays.
	KeepsName bool
	// Saves: the contact was not saved before.
	Saves bool
}

// Match decides what happens to each card. It writes nothing, and the report and
// the import both use it, so that one says what the other does.
//
// ONLY AN ADDRESS IN THE CARD MATCHES, never a name: two people share a name
// more often than an address book admits. And no card ever joins two contacts.
//
// A card sees what the cards before it did, so the order is fixed: by address on
// the server.
func Match(cards []ReadCard, known store.AddressBookMatching) []Outcome {
	cards = slices.Clone(cards)
	slices.SortFunc(cards, func(a, b ReadCard) int { return strings.Compare(a.URL, b.URL) })
	holder := map[string]ulid.ULID{}
	for a, id := range known.Holder {
		holder[a] = id
	}
	linked := map[ulid.ULID]bool{}
	for id := range known.Linked {
		linked[id] = true
	}
	out := make([]Outcome, 0, len(cards))
	for _, c := range cards {
		o := Outcome{Card: c}
		var found []ulid.ULID
		for _, a := range c.Addresses {
			if known.Own[a] {
				o.Own++
				continue
			}
			o.Addresses = append(o.Addresses, a)
			if id, ok := holder[a]; ok && !slices.Contains(found, id) {
				found = append(found, id)
			}
		}
		switch {
		case c.Unreadable != "":
			o.Case = CaseUnreadable
		case c.Person.IsGroup:
			o.Case = CaseGroup
		case len(found) > 1:
			o.Case, o.Ask = CaseSeveral, found
		case len(found) == 1 && linked[found[0]]:
			o.Case, o.Ask = CaseSecond, found
		case len(found) == 1:
			o.Case, o.Contact = CaseLink, found[0]
			// A contact made earlier in this pass is linked, so it is not here.
			info := known.Contacts[found[0]]
			o.Saves = !info.Saved
			o.KeepsName = info.UserName != "" && c.Name != "" && info.UserName != c.Name
		default:
			o.Case, o.Contact, o.Saves = CaseNew, store.NewULID(), true
			if len(o.Addresses) == 0 {
				o.Case = CaseNoAddress
			}
		}
		if o.Contact != (ulid.ULID{}) {
			linked[o.Contact] = true
			for _, a := range o.Addresses {
				holder[a] = o.Contact
			}
		}
		out = append(out, o)
	}
	return out
}
