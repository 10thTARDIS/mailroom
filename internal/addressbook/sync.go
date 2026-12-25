// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/crypto"
	"mailroom/internal/store"
	"mailroom/internal/vcard"
)

const (
	// More than manyCards deletions at once, that are also more than one in
	// manyShare of the book, wait for the user (ADR-066 section 4).
	manyCards = 10
	manyShare = 5
	// maxBookBytes bounds what one address book takes up: each card has a limit,
	// and ten thousand of the largest would be 20 GB.
	maxBookBytes = 1 << 30
)

var (
	// ErrManyGone: so many cards disappeared at once that the user is asked
	// first. None was removed. An emptied book, a restored server and a wrong
	// address all look like this.
	ErrManyGone = errors.New("addressbook: many cards disappeared at once")
	// ErrBookTooLarge: the cards take up more than Mailroom keeps for one book.
	ErrBookTooLarge = fmt.Errorf("addressbook: the address book is larger than %d MB", maxBookBytes>>20)
)

// Sync brings Mailroom in line with a book on the server: new cards are imported
// as FirstSync said, changed ones are read again, and deleted ones are unlinked.
// The user's own edits are sent first (send.go). Nothing else is.
//
// The user must have turned the book's sync on, and turning it off stops the run
// at the next step. An error part way leaves the finished steps, and the next run
// goes on from there. mayRemove is how many cards the user agreed to lose after
// ErrManyGone, or 0.
func (c *Connector) Sync(ctx context.Context, st *store.Store, userID ulid.ULID, server Book, book store.AddressBook, mayRemove int) (Report, error) {
	master, err := c.Keys.MasterKey(ctx)
	if err != nil {
		return Report{}, fmt.Errorf("addressbook: master key: %w", err)
	}
	defer crypto.Zero(master)
	s := &syncRun{st: st, master: master, userID: userID, server: server, book: book,
		byURL: map[string]store.StoredCard{}, gone: map[ulid.ULID]store.StoredCard{}, etags: map[string]string{}, limit: c.MaxBookBytes}
	err = s.run(ctx, mayRemove)
	return s.r, err
}

type syncRun struct {
	st     *store.Store
	master []byte
	userID ulid.ULID
	server Book
	book   store.AddressBook

	r     Report
	bytes int64
	limit int64 // of bytes; 0 means maxBookBytes
	// byURL are the cards Mailroom had when the run began, gone those that the
	// server seems not to have any more, and etags what the listing said.
	byURL map[string]store.StoredCard
	gone  map[ulid.ULID]store.StoredCard
	etags map[string]string
	// unsure: a card that seems gone could not be asked for, or a new version could
	// not be stored yet. The server names a change once, so the token must not move
	// on.
	unsure bool
}

func (s *syncRun) run(ctx context.Context, mayRemove int) error {
	var before store.AddressBookSync
	read := func() error {
		err := s.st.UserTx(ctx, s.userID, func(tx *store.UserTx) (err error) {
			before, err = tx.ReadAddressBookSync(ctx, s.book.ID)
			return err
		})
		s.bytes = before.Bytes
		return err
	}
	// Before sending, for the size limit: a card can come back larger. And after,
	// for the versions that were sent.
	if err := read(); err != nil {
		return err
	}
	if err := s.sendDeletes(ctx); err != nil {
		return err
	}
	// Edits before new cards: a contact that is added goes out as it is by then.
	if err := s.sendEdits(ctx); err != nil {
		return err
	}
	if err := s.sendNew(ctx); err != nil {
		return err
	}
	if err := read(); err != nil {
		return err
	}
	for _, c := range before.Cards {
		s.byURL[c.URL] = c
	}
	ch, err := s.server.Changes(ctx, s.book.Href, before.Token)
	if err != nil {
		return err
	}
	if before.Token == "" && !ch.Complete {
		return ErrIncomplete
	}
	s.r.Listed = len(ch.Cards)
	var fresh, changed []string
	listed := map[string]bool{}
	for _, ref := range ch.Cards {
		listed[ref.URL], s.etags[ref.URL] = true, ref.ETag
		switch had, ok := s.byURL[ref.URL]; {
		case !ok:
			fresh = append(fresh, ref.URL)
		case ref.ETag == "" || had.ETag != ref.ETag:
			changed = append(changed, ref.URL)
		default:
			s.r.AlreadyHere++
		}
	}
	for _, url := range ch.Gone {
		if c, ok := s.byURL[url]; ok {
			s.gone[c.ID] = c
		}
	}
	if ch.Complete {
		for url, c := range s.byURL {
			if !listed[url] {
				s.gone[c.ID] = c
			}
		}
	}
	if err := s.manyGone(ctx, mayRemove); err != nil {
		return err
	}

	if err := s.addNew(ctx, fresh); err != nil {
		return err
	}
	if err := s.server.Cards(ctx, s.book.Href, changed, func(c carddav.Card) error {
		had := s.byURL[c.URL]
		if !s.fetched(c) {
			return nil
		}
		s.r.Changed++
		return s.change(ctx, had.ID, c)
	}); err != nil {
		return err
	}
	// Again, for those that turned out to be gone when they were asked for.
	if err := s.manyGone(ctx, mayRemove); err != nil {
		return err
	}
	if err := s.removeGone(ctx); err != nil {
		return err
	}
	if err := s.r.addsUp(); err != nil {
		return err
	}
	token := &ch.Token
	if s.r.NotFetched > 0 || s.unsure {
		// The server names a change once. With the old token it names it again.
		token = nil
	}
	return s.finish(ctx, token, store.AddressBookOK, "")
}

func (s *syncRun) manyGone(ctx context.Context, allowed int) error {
	n := len(s.gone)
	if n <= allowed || n <= manyCards || n*manyShare <= len(s.byURL) {
		return nil
	}
	if err := s.finish(ctx, nil, store.AddressBookPaused, fmt.Sprintf("%d of %d", n, len(s.byURL))); err != nil {
		return err
	}
	return ErrManyGone
}

func (s *syncRun) finish(ctx context.Context, token *string, state, detail string) error {
	return s.locked(ctx, func(tx *store.UserTx) error {
		return tx.FinishAddressBookSync(ctx, s.book.ID, token, state, detail)
	})
}

func (s *syncRun) locked(ctx context.Context, fn func(*store.UserTx) error) error {
	return s.st.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		if err := tx.LockAddressBook(ctx, s.book.ID); err != nil {
			return err
		}
		return fn(tx)
	})
}

// fetched counts a card that did not come, and says whether this one did.
func (s *syncRun) fetched(c carddav.Card) bool {
	switch {
	case c.Gone:
		s.r.Gone++
		if had, ok := s.byURL[c.URL]; ok {
			s.gone[had.ID] = had
		}
	case c.Err != nil:
		s.r.NotFetched++
	default:
		return true
	}
	return false
}

// etag is the card's own, or the listing's when the answer had none. If the card
// changed in between, the listing's is out of date and it is read again.
func (s *syncRun) etag(c carddav.Card) string { return cmp.Or(c.ETag, s.etags[c.URL]) }

// grow counts what the book takes up when raw replaces old.
func (s *syncRun) grow(old, raw []byte) error {
	n := min(len(raw), vcard.MaxBytes) - len(old)
	if s.bytes += int64(n); n > 0 && s.bytes > cmp.Or(s.limit, maxBookBytes) {
		return ErrBookTooLarge
	}
	return nil
}

func (s *syncRun) addNew(ctx context.Context, urls []string) error {
	slices.Sort(urls)
	var batch []ReadCard
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		done, err := importCards(ctx, s.st, s.master, s.userID, s.book.ID, batch)
		if err != nil {
			return err
		}
		s.r.count(done)
		batch = batch[:0]
		return nil
	}
	if err := s.server.Cards(ctx, s.book.Href, urls, func(c carddav.Card) error {
		if !s.fetched(c) {
			return nil
		}
		c.ETag = s.etag(c)
		card, err := Read(c).withPicture(ctx, s.userID)
		if err != nil {
			return err
		}
		moved, wait, err := s.moved(ctx, card.UID())
		if err != nil {
			return err
		}
		if wait {
			s.r.NotFetched++
			return nil
		}
		if moved != nil {
			s.r.Moved++
			if err := s.locked(ctx, func(tx *store.UserTx) error { return tx.MoveCard(ctx, moved.ID, c.URL) }); err != nil {
				return err
			}
			return s.change(ctx, moved.ID, c)
		}
		if err := s.grow(nil, c.Raw); err != nil {
			return err
		}
		if batch = append(batch, card); len(batch) < importBatch {
			return nil
		}
		return flush()
	}); err != nil {
		return err
	}
	return flush()
}

// moved finds the card that disappeared and has the same UID as a new one: it is
// at another address now, and keeps its link. wait means that can't be told yet;
// importing the card now would make a second one of it.
func (s *syncRun) moved(ctx context.Context, uid string) (card *store.StoredCard, wait bool, err error) {
	if uid == "" {
		return nil, false, nil
	}
	for id, c := range s.gone {
		if c.UID != uid {
			continue
		}
		was := s.unsure
		s.unsure = false
		really, err := s.reallyGone(ctx, c)
		wait, s.unsure = s.unsure, s.unsure || was
		if err != nil || !really {
			return nil, wait, err
		}
		delete(s.gone, id)
		return &c, false, nil
	}
	return nil, false, nil
}

// reallyGone asks for the card itself: a listing alone never deletes.
func (s *syncRun) reallyGone(ctx context.Context, c store.StoredCard) (bool, error) {
	now, err := s.server.Card(ctx, c.URL)
	s.unsure = s.unsure || now.Err != nil
	return now.Gone, err
}

func (s *syncRun) removeGone(ctx context.Context) error {
	cards := make([]store.StoredCard, 0, len(s.gone))
	for _, c := range s.gone {
		cards = append(cards, c)
	}
	slices.SortFunc(cards, func(a, b store.StoredCard) int { return cmp.Compare(a.URL, b.URL) })
	for _, c := range cards {
		if really, err := s.reallyGone(ctx, c); err != nil {
			return err
		} else if !really {
			continue
		}
		if err := s.locked(ctx, func(tx *store.UserTx) error {
			now, found, err := tx.LockCard(ctx, c.ID)
			if err != nil || !found {
				return err
			}
			old, err := s.open(now)
			if err != nil {
				return err
			}
			return tx.RemoveCard(ctx, now, old.Name)
		}); err != nil {
			return err
		}
		s.r.Removed++
	}
	return nil
}

func (s *syncRun) open(c store.StoredCard) (ReadCard, error) { return openCard(s.master, s.userID, c) }

func openCard(master []byte, userID ulid.ULID, c store.StoredCard) (ReadCard, error) {
	raw, err := OpenCard(master, userID, c.ID, c.RawCT)
	if err != nil {
		return ReadCard{}, err
	}
	return Read(carddav.Card{URL: c.URL, ETag: c.ETag, Raw: raw}), nil
}

// change stores a new version of a card Mailroom has.
func (s *syncRun) change(ctx context.Context, id ulid.ULID, c carddav.Card) error {
	c.ETag = s.etag(c)
	now := Read(c)
	same, err := s.samePhoto(ctx, id, now)
	if err != nil {
		return err
	}
	if !same {
		if now, err = now.withPicture(ctx, s.userID); err != nil {
			return err
		}
	}
	again := false
	if err := s.locked(ctx, func(tx *store.UserTx) error {
		had, found, err := tx.LockCard(ctx, id)
		if err != nil || !found {
			return err
		}
		old, err := s.open(had)
		if err != nil {
			return err
		}
		if same && (had.State != store.CardLinked || old.Photo != now.Photo) {
			s.unsure = true // it changed meanwhile, and the photo was not read
			return nil
		}
		if had.State == store.CardGroup && (now.Unreadable != "" || now.Person.IsGroup) {
			// In place, so that a group that was renamed there stays the same group.
			if now.Unreadable != "" {
				return tx.KeepUnreadableCard(ctx, id, c.ETag)
			}
			if edits, err := tx.CardEdits(ctx, had); err != nil || len(edits) > 0 {
				s.unsure = true // as for a person's card, below
				return err
			}
			ch, err := s.version(had, old, now)
			if err != nil {
				return err
			}
			return tx.ChangeGroupCard(ctx, ch)
		}
		if had.State != store.CardLinked {
			// Linked to nothing, so nothing is lost by deciding afresh.
			if err := s.grow(old.Raw, c.Raw); err != nil {
				return err
			}
			again = true
			return tx.DropCard(ctx, id)
		}
		edits, err := tx.CardEdits(ctx, had)
		if err != nil {
			return err
		}
		if len(edits) > 0 {
			// Storing this version would undo in Mailroom what is on its way to the
			// server. Sending it takes in this version.
			s.unsure = true
			return nil
		}
		if now.Unreadable != "" || now.Person.IsGroup {
			return tx.KeepUnreadableCard(ctx, id, c.ETag)
		}
		return s.storeVersion(ctx, tx, had, old, now)
	}); err != nil || !again {
		return err
	}
	_, err = importCards(ctx, s.st, s.master, s.userID, s.book.ID, []ReadCard{now})
	return err
}

// samePhoto reports whether a linked card has the photo it had. Reading a photo
// again takes seconds, and a server can call every card changed at every sync.
func (s *syncRun) samePhoto(ctx context.Context, id ulid.ULID, now ReadCard) (same bool, err error) {
	if len(now.photoData) == 0 {
		return false, nil
	}
	err = s.locked(ctx, func(tx *store.UserTx) error {
		had, found, err := tx.LockCard(ctx, id)
		if err != nil || !found || had.State != store.CardLinked {
			return err
		}
		old, err := s.open(had)
		same = err == nil && old.Photo == now.Photo
		return err
	})
	return same, err
}

// storeVersion stores now over old, which is had opened, and brings the contact
// in line with it.
func (s *syncRun) storeVersion(ctx context.Context, tx *store.UserTx, had store.StoredCard, old, now ReadCard) error {
	ch, err := s.version(had, old, now)
	if err != nil {
		return err
	}
	if ch.PhotoChanged = old.Photo != now.Photo; ch.PhotoChanged {
		if ch.Photo, err = now.sealedPhoto(s.master, s.userID); err != nil {
			return err
		}
	}
	known, err := tx.MatchAddressBook(ctx, s.book.ID, now.Addresses)
	if err != nil {
		return err
	}
	for _, a := range now.Addresses {
		if !known.Own[a] {
			ch.Addresses = append(ch.Addresses, a)
		}
	}
	_, err = tx.ChangeCard(ctx, ch)
	return err
}

// version is now as the change of had that it is, without the addresses.
func (s *syncRun) version(had store.StoredCard, old, now ReadCard) (store.CardChange, error) {
	if err := s.grow(old.Raw, now.Raw); err != nil {
		return store.CardChange{}, err
	}
	ct, err := SealCard(s.master, s.userID, had.ID, now.Raw)
	return store.CardChange{Card: had, UID: now.UID(), ETag: now.ETag, RawCT: ct, ReadOnly: now.ReadOnly,
		OldName: old.Name, Name: now.Name, OldAddresses: old.Addresses, Details: now.Details, Groups: now.Groups}, err
}
