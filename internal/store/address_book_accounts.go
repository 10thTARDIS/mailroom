// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// ADDRESS BOOK ACCOUNTS (#339, ADR-066 sections 1 and 7): the servers a user
// signs in to for contacts, and the address books found there. The store keeps
// the password only as the sealed bytes it is given.

// Limits per user. MaxSyncedAddressBooks is ADR-066 section 6's.
const (
	MaxAddressBookAccounts = 10
	MaxSyncedAddressBooks  = 20
)

// Address book account states (address_book_accounts.state).
const (
	AddressBookAccountOK            = "ok"
	AddressBookAccountNeedsPassword = "needs_password"
	AddressBookAccountNeedsHost     = "needs_host"
	AddressBookAccountError         = "error"
)

var (
	// ErrAddressBookAccountName: the user has another one with that name.
	ErrAddressBookAccountName = errors.New("store: an address book account with that name already exists")
	// ErrAddressBookLimit: one more would pass a limit above.
	ErrAddressBookLimit = errors.New("store: too many address books")
)

// AddressBookAccountExistsError: the user is already signed in there with the
// same user name. A second copy would only import everyone twice.
type AddressBookAccountExistsError struct{ ID ulid.ULID }

func (e *AddressBookAccountExistsError) Error() string {
	return "store: that address book account is already connected"
}

// AddressBookAccount is one server a user signs in to.
type AddressBookAccount struct {
	ID             ulid.ULID
	Name           string
	ServerURL      string
	Username       string
	CredentialsCT  []byte
	CredentialsDEK ulid.ULID
	HomeURL        string
	AllowedHosts   []string
	State          string
	StateDetail    string
	CheckedAt      *time.Time
	// MailAccountID is the mail account whose sign-in this one uses (ADR-081). Nil for
	// one with a password.
	MailAccountID *ulid.ULID
}

// AddressBook is one collection there.
type AddressBook struct {
	ID           ulid.ULID
	AccountID    ulid.ULID
	Href         string
	Name         string
	SyncEnabled  bool
	ReadOnly     bool
	State        string
	StateDetail  string
	LastSyncedAt *time.Time
	// Missing is how many cards were gone when the sync paused, and 0 when it is
	// not paused.
	Missing int
	// MayRemove is how many the user has since agreed to remove.
	MayRemove int
}

// FoundAddressBook is an address book as the server lists it.
type FoundAddressBook struct {
	Href     string
	Name     string
	ReadOnly bool
}

// ListAddressBookAccounts returns the user's accounts, by name.
func (tx *UserTx) ListAddressBookAccounts(ctx context.Context) ([]AddressBookAccount, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT id, name, server_url, username, credentials_ct, credentials_dek, home_url,
		       allowed_hosts, state, state_detail, checked_at, mail_account_id
		  FROM app.address_book_accounts WHERE user_id = $1 ORDER BY lower(name), id`, tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: list address book accounts: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (AddressBookAccount, error) {
		var (
			a       AddressBookAccount
			id, dek string
			mail    *string
		)
		if err := row.Scan(&id, &a.Name, &a.ServerURL, &a.Username, &a.CredentialsCT, &dek, &a.HomeURL,
			&a.AllowedHosts, &a.State, &a.StateDetail, &a.CheckedAt, &mail); err != nil {
			return a, err
		}
		var err error
		if mail != nil {
			m, err := ulid.Parse(*mail)
			if err != nil {
				return a, err
			}
			a.MailAccountID = &m
		}
		if a.ID, err = ulid.Parse(id); err != nil {
			return a, err
		}
		a.CredentialsDEK, err = ulid.Parse(dek)
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: list address book accounts: %w", err)
	}
	return out, nil
}

// GetAddressBookAccount returns one account, and false if the user has no such
// account.
func (tx *UserTx) GetAddressBookAccount(ctx context.Context, id ulid.ULID) (AddressBookAccount, bool, error) {
	all, err := tx.ListAddressBookAccounts(ctx)
	if err != nil {
		return AddressBookAccount{}, false, err
	}
	for _, a := range all {
		if a.ID == id {
			return a, true, nil
		}
	}
	return AddressBookAccount{}, false, nil
}

// ListAddressBooks returns every address book of the user, by account and name.
func (tx *UserTx) ListAddressBooks(ctx context.Context) ([]AddressBook, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT id, account_id, href, name, sync_enabled, read_only, state, state_detail, last_synced_at
		  FROM app.address_books WHERE user_id = $1 ORDER BY account_id, lower(name), id`, tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: list address books: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (AddressBook, error) {
		var (
			b        AddressBook
			id, acct string
		)
		if err := row.Scan(&id, &acct, &b.Href, &b.Name, &b.SyncEnabled, &b.ReadOnly, &b.State,
			&b.StateDetail, &b.LastSyncedAt); err != nil {
			return b, err
		}
		var err error
		if b.ID, err = ulid.Parse(id); err != nil {
			return b, err
		}
		switch {
		case b.State == AddressBookPaused:
			_, _ = fmt.Sscanf(b.StateDetail, "%d of", &b.Missing)
		case b.State == addressBookIdle && b.StateDetail != "":
			_, _ = fmt.Sscanf(b.StateDetail, mayRemove, &b.MayRemove)
			b.StateDetail = ""
		}
		b.AccountID, err = ulid.Parse(acct)
		return b, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: list address books: %w", err)
	}
	return out, nil
}

// CreateAddressBookAccount stores an account that signed in, with the address
// books found there, none of them syncing. The caller chose a.ID, because the
// password is sealed to it. An empty a.Name takes fallbackName, numbered when
// that is taken.
func (tx *UserTx) CreateAddressBookAccount(ctx context.Context, a AddressBookAccount, fallbackName string, books []FoundAddressBook) error {
	have, err := tx.ListAddressBookAccounts(ctx)
	if err != nil {
		return err
	}
	names := map[string]bool{}
	for _, h := range have {
		if h.Username == a.Username && (h.HomeURL == a.HomeURL || a.MailAccountID != nil && h.ServerURL == a.ServerURL) {
			return &AddressBookAccountExistsError{ID: h.ID}
		}
		names[h.Name] = true
	}
	if len(have) >= MaxAddressBookAccounts {
		return fmt.Errorf("%w: at most %d accounts", ErrAddressBookLimit, MaxAddressBookAccounts)
	}
	if a.Name == "" {
		a.Name = fallbackName
		for n := 2; names[a.Name]; n++ {
			a.Name = fmt.Sprintf("%s (%d)", fallbackName, n)
		}
	}
	return tx.addressBookSavepoint(ctx, "create", func(sp pgx.Tx) error {
		if _, err := sp.Exec(ctx, `
			INSERT INTO app.address_book_accounts
			  (id, user_id, name, server_url, username, credentials_ct, credentials_dek, home_url,
			   allowed_hosts, state, checked_at, mail_account_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, now(), $11)`,
			a.ID.String(), tx.userID.String(), a.Name, a.ServerURL, a.Username, a.CredentialsCT,
			a.CredentialsDEK.String(), a.HomeURL, nonNilStrings(a.AllowedHosts), AddressBookAccountOK, ulidPtrString(a.MailAccountID)); err != nil {
			return err
		}
		if _, err := tx.AppendChange(ctx, ObjectAddressBookAccount, a.ID, OpCreated); err != nil {
			return err
		}
		return tx.saveFoundAddressBooks(ctx, sp, a.ID, books)
	})
}

// ResumeAddressBooksOf lets the address book accounts that sign in with a mail account go
// on: the person has just signed in to it again.
func (tx *UserTx) ResumeAddressBooksOf(ctx context.Context, mailAccount ulid.ULID) error {
	all, err := tx.ListAddressBookAccounts(ctx)
	if err != nil {
		return err
	}
	for _, a := range all {
		if a.MailAccountID != nil && *a.MailAccountID == mailAccount && a.State != AddressBookAccountOK {
			if err := tx.SetAddressBookAccountState(ctx, a.ID, a.CredentialsCT, AddressBookAccountOK, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

// releaseAddressBooksOf takes a mail account that is about to be deleted out of the address
// book accounts that sign in with it. The foreign key would do it without a change row.
func (tx *UserTx) releaseAddressBooksOf(ctx context.Context, mailAccount ulid.ULID) error {
	rows, err := tx.tx.Query(ctx, `
		UPDATE app.address_book_accounts SET mail_account_id = NULL, state = $3, state_detail = ''
		 WHERE user_id = $1 AND mail_account_id = $2 RETURNING id`,
		tx.userID.String(), mailAccount.String(), AddressBookAccountNeedsPassword)
	if err != nil {
		return fmt.Errorf("store: release address books of a mail account: %w", err)
	}
	ids, err := collectULIDs(rows)
	if err != nil {
		return fmt.Errorf("store: release address books of a mail account: %w", err)
	}
	return tx.AppendChanges(ctx, ObjectAddressBookAccount, ids, OpUpdated)
}

// RenameAddressBookAccount reports false when the user has no such account.
func (tx *UserTx) RenameAddressBookAccount(ctx context.Context, id ulid.ULID, name string) (found bool, err error) {
	err = tx.addressBookSavepoint(ctx, "rename", func(sp pgx.Tx) error {
		tag, err := sp.Exec(ctx, `UPDATE app.address_book_accounts SET name = $3 WHERE user_id = $1 AND id = $2`,
			tx.userID.String(), id.String(), name)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		found = true
		_, err = tx.AppendChange(ctx, ObjectAddressBookAccount, id, OpUpdated)
		return err
	})
	return found, err
}

// ReconnectAddressBookAccount stores what a new sign-in to an existing account
// used and found. An address book the server no longer lists is removed only if
// it was never synced; one that was synced stays, marked, because its cards are
// not deleted on the word of a list (ADR-066 section 4).
func (tx *UserTx) ReconnectAddressBookAccount(ctx context.Context, a AddressBookAccount, books []FoundAddressBook) (found bool, err error) {
	err = tx.addressBookSavepoint(ctx, "reconnect", func(sp pgx.Tx) error {
		tag, err := sp.Exec(ctx, `
			UPDATE app.address_book_accounts
			   SET credentials_ct = $3, credentials_dek = $4, home_url = $5, allowed_hosts = $6,
			       state = $7, state_detail = '', checked_at = now(), mail_account_id = $8
			 WHERE user_id = $1 AND id = $2`,
			tx.userID.String(), a.ID.String(), a.CredentialsCT, a.CredentialsDEK.String(), a.HomeURL,
			nonNilStrings(a.AllowedHosts), AddressBookAccountOK, ulidPtrString(a.MailAccountID))
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		found = true
		if _, err := tx.AppendChange(ctx, ObjectAddressBookAccount, a.ID, OpUpdated); err != nil {
			return err
		}
		return tx.saveFoundAddressBooks(ctx, sp, a.ID, books)
	})
	return found, err
}

// AddressBookNotListed is state_detail for a synced address book the server stopped listing.
const AddressBookNotListed = "the server no longer lists this address book"

// saveFoundAddressBooks makes the account's rows match what the server lists,
// touching only the rows that differ.
func (tx *UserTx) saveFoundAddressBooks(ctx context.Context, sp pgx.Tx, account ulid.ULID, books []FoundAddressBook) error {
	tx.noteGroups() // one can become read-only
	hrefs, names, readOnly := make([]string, len(books)), make([]string, len(books)), make([]bool, len(books))
	ids := make([]string, len(books))
	for i, b := range books {
		hrefs[i], names[i], readOnly[i], ids[i] = b.Href, b.Name, b.ReadOnly, NewULID().String()
	}
	for _, q := range []struct {
		op   ChangeOp
		sql  string
		args []any
	}{
		{OpDestroyed, `
			DELETE FROM app.address_books b
			 WHERE user_id = $1 AND account_id = $2 AND NOT href = ANY($3::text[]) AND NOT sync_enabled
			   AND NOT EXISTS (SELECT 1 FROM app.address_book_cards c WHERE c.user_id = $1 AND c.book_id = b.id)
			RETURNING id`, []any{hrefs}},
		{OpUpdated, `
			UPDATE app.address_books SET state = 'error', state_detail = $4
			 WHERE user_id = $1 AND account_id = $2 AND NOT href = ANY($3::text[]) AND state_detail <> $4
			RETURNING id`, []any{hrefs, AddressBookNotListed}},
		{OpUpdated, `
			UPDATE app.address_books b
			   SET name = f.name, read_only = f.read_only,
			       state = CASE WHEN b.state_detail = $6 THEN 'idle' ELSE b.state END,
			       state_detail = CASE WHEN b.state_detail = $6 THEN '' ELSE b.state_detail END
			  FROM unnest($3::text[], $4::text[], $5::bool[]) AS f(href, name, read_only)
			 WHERE b.user_id = $1 AND b.account_id = $2 AND b.href = f.href
			   AND (b.name <> f.name OR b.read_only <> f.read_only OR b.state_detail = $6)
			RETURNING b.id`, []any{hrefs, names, readOnly, AddressBookNotListed}},
		{OpCreated, `
			INSERT INTO app.address_books (id, user_id, account_id, href, name, read_only)
			SELECT f.id, $1, $2, f.href, f.name, f.read_only
			  FROM unnest($3::text[], $4::text[], $5::bool[], $6::text[]) AS f(href, name, read_only, id)
			ON CONFLICT (user_id, account_id, href) DO NOTHING
			RETURNING id`, []any{hrefs, names, readOnly, ids}},
	} {
		rows, err := sp.Query(ctx, q.sql, append([]any{tx.userID.String(), account.String()}, q.args...)...)
		if err != nil {
			return err
		}
		changed, err := collectULIDs(rows)
		if err != nil {
			return err
		}
		if err := tx.AppendChanges(ctx, ObjectAddressBook, changed, q.op); err != nil {
			return err
		}
	}
	return nil
}

// collectULIDs reads rows of one id each.
func collectULIDs(rows pgx.Rows) ([]ulid.ULID, error) {
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	return parseULIDs(ids)
}

// SetAddressBookSync turns one address book's sync on or off. It reports false
// when the user has no such address book.
func (tx *UserTx) SetAddressBookSync(ctx context.Context, id ulid.ULID, on bool) (found bool, err error) {
	books, err := tx.ListAddressBooks(ctx)
	if err != nil {
		return false, err
	}
	syncing, was := 0, false
	for _, b := range books {
		if b.SyncEnabled {
			syncing++
		}
		if b.ID == id {
			found, was = true, b.SyncEnabled
		}
	}
	if !found || was == on {
		return found, nil
	}
	if on && syncing >= MaxSyncedAddressBooks {
		return true, fmt.Errorf("%w: at most %d can sync", ErrAddressBookLimit, MaxSyncedAddressBooks)
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE app.address_books SET sync_enabled = $3 WHERE user_id = $1 AND id = $2`,
		tx.userID.String(), id.String(), on); err != nil {
		return true, fmt.Errorf("store: set address book sync: %w", err)
	}
	_, err = tx.AppendChange(ctx, ObjectAddressBook, id, OpUpdated)
	return true, err
}

// DeleteAddressBookAccount removes the account, its password and its address
// books from Mailroom. Nothing is sent to the server. The contacts stay; what was
// imported into them stays too, unless removeImported.
func (tx *UserTx) DeleteAddressBookAccount(ctx context.Context, id ulid.ULID, removeImported bool) (found bool, err error) {
	err = tx.addressBookSavepoint(ctx, "delete", func(sp pgx.Tx) error {
		rows, err := sp.Query(ctx, `SELECT id FROM app.address_books WHERE user_id = $1 AND account_id = $2`,
			tx.userID.String(), id.String())
		if err != nil {
			return err
		}
		books, err := collectULIDs(rows)
		if err != nil {
			return err
		}
		if removeImported {
			if err := tx.removeImported(ctx, sp, id); err != nil {
				return err
			}
		} else if err := tx.keepGroupsHere(ctx, id, true); err != nil {
			return err
		} else {
			// Their list of address books changes, and maybe the photo they show.
			rows, err := sp.Query(ctx, `
				SELECT DISTINCT c.contact_id FROM app.address_book_cards c JOIN app.address_books b ON b.user_id = c.user_id AND b.id = c.book_id
				 WHERE c.user_id = $1 AND b.account_id = $2 AND c.contact_id IS NOT NULL`, tx.userID.String(), id.String())
			if err != nil {
				return err
			}
			linked, err := collectULIDs(rows)
			if err != nil {
				return err
			}
			if err := tx.keepPhotosHere(ctx, id); err != nil {
				return err
			}
			if err := tx.AppendChanges(ctx, ObjectContact, linked, OpUpdated); err != nil {
				return err
			}
		}
		tx.noteGroups()
		tag, err := sp.Exec(ctx, `DELETE FROM app.address_book_accounts WHERE user_id = $1 AND id = $2`,
			tx.userID.String(), id.String())
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		found = true
		if err := tx.AppendChanges(ctx, ObjectAddressBook, books, OpDestroyed); err != nil {
			return err
		}
		_, err = tx.AppendChange(ctx, ObjectAddressBookAccount, id, OpDestroyed)
		return err
	})
	return found, err
}

// addressBookSavepoint runs fn so that a refusal leaves the transaction usable
// for the other objects of the same call.
func (tx *UserTx) addressBookSavepoint(ctx context.Context, what string, fn func(pgx.Tx) error) error {
	sp, err := tx.tx.Begin(ctx) // SAVEPOINT
	if err != nil {
		return fmt.Errorf("store: %s address book account (savepoint): %w", what, err)
	}
	if err := fn(sp); err != nil {
		_ = sp.Rollback(ctx)
		if isUniqueViolation(err) {
			return ErrAddressBookAccountName
		}
		return fmt.Errorf("store: %s address book account: %w", what, err)
	}
	if err := sp.Commit(ctx); err != nil {
		return fmt.Errorf("store: %s address book account (release): %w", what, err)
	}
	return nil
}

// removeImported takes the details that came from an account's cards off their
// contacts, and unsaves the contacts that only its import had saved. Names stay:
// a contact without one would be hard to find again. It is one statement per
// step, since an account can have thousands of cards.
func (tx *UserTx) removeImported(ctx context.Context, sp pgx.Tx, account ulid.ULID) error {
	const cards = `SELECT c.id FROM app.address_book_cards c JOIN app.address_books b ON b.user_id = c.user_id AND b.id = c.book_id
	                WHERE c.user_id = $1 AND b.account_id = $2`
	var changed []ulid.ULID
	for _, sql := range []string{
		`WITH gone AS (DELETE FROM app.contact_details d WHERE d.user_id = $1 AND d.card_id IN (` + cards + `) RETURNING d.contact_id)
		 SELECT DISTINCT contact_id FROM gone`,
		`WITH gone AS (DELETE FROM app.contact_photos p WHERE p.user_id = $1 AND p.card_id IN (` + cards + `) RETURNING p.card_id)
		 SELECT DISTINCT k.contact_id FROM app.address_book_cards k JOIN gone ON gone.card_id = k.id WHERE k.user_id = $1 AND k.contact_id IS NOT NULL`,
		// Another account's card keeps the contact saved, and then is what did:
		// "not saved before" passes to it, as when a single card is deleted.
		`WITH mine AS (SELECT DISTINCT contact_id FROM app.address_book_cards
		                WHERE user_id = $1 AND id IN (` + cards + `) AND contact_id IS NOT NULL AND contact_was_saved = false),
		      passed AS (UPDATE app.address_book_cards o SET contact_was_saved = false FROM mine
		                  WHERE o.user_id = $1 AND o.contact_id = mine.contact_id AND o.id NOT IN (` + cards + `)
		                 RETURNING o.contact_id)
		 UPDATE app.contacts c SET saved_at = NULL FROM mine
		  WHERE c.user_id = $1 AND c.id = mine.contact_id AND c.saved_at IS NOT NULL
		    AND c.id NOT IN (SELECT contact_id FROM passed)
		 RETURNING c.id`,
	} {
		rows, err := sp.Query(ctx, sql, tx.userID.String(), account.String())
		if err != nil {
			return err
		}
		ids, err := collectULIDs(rows)
		if err != nil {
			return err
		}
		changed = append(changed, ids...)
	}
	slices.SortFunc(changed, ulid.ULID.Compare)
	return tx.AppendChanges(ctx, ObjectContact, slices.Compact(changed), OpUpdated)
}
