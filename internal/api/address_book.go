// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/carddav"
	"mailroom/internal/oauthmail"
	"mailroom/internal/store"
)

// ADDRESS BOOKS ON OTHER SERVERS (#339, ADR-066): an AddressBookAccount is a
// server the user signs in to, an AddressBook one collection found there.
//
// The password is write-only: sealed before it is stored, never returned, never
// logged, and only ever sent where internal/carddav allows. The server address
// and user name cannot be changed on an existing account, so a stored password
// has no way to a server the user did not type it for.

// AddressBookConnector signs in to address book servers and seals passwords
// (internal/addressbook).
type AddressBookConnector interface {
	Discover(ctx context.Context, server, username, password string, allowedHosts []string) (carddav.Discovery, error)
	// GoogleEnabled and DiscoverGoogle are for accounts that sign in with a Google mail
	// account (ADR-081).
	GoogleEnabled() bool
	DiscoverGoogle(ctx context.Context, userID, mailAccountID ulid.ULID) (carddav.Discovery, error)
	SealPassword(ctx context.Context, userID, accountID ulid.ULID, password string) (ct []byte, scheme ulid.ULID, err error)
	OpenPassword(ctx context.Context, userID, accountID ulid.ULID, ct []byte) (string, error)
	Preview(ctx context.Context, st *store.Store, userID ulid.ULID, a store.AddressBookAccount, book store.AddressBook) (addressbook.Report, error)
	Questions(ctx context.Context, st *store.Store, userID, book ulid.ULID, limit int) ([]addressbook.Question, int, error)
	Answer(ctx context.Context, st *store.Store, userID, card ulid.ULID, contacts []ulid.ULID) (ulid.ULID, error)
	MissingAddresses(ctx context.Context, st *store.Store, userID, contact ulid.ULID) ([]addressbook.MissingAddresses, error)
	AddAddresses(ctx context.Context, st *store.Store, userID, card ulid.ULID, addresses []string) error
	Detach(ctx context.Context, st *store.Store, userID, card ulid.ULID) (contact ulid.ULID, err error)
	DeletedCards(ctx context.Context, st *store.Store, userID ulid.ULID, limit int) ([]addressbook.DeletedCard, int, error)
	ApplyLostEdit(ctx context.Context, st *store.Store, userID, edit ulid.ULID) error
	PreparePhoto(ctx context.Context, userID ulid.ULID, raw []byte) (p *store.SealedPhoto, digest string, err error)
	OpenPhoto(ctx context.Context, userID, id ulid.ULID, ct []byte) ([]byte, error)
	PreviewFile(ctx context.Context, st *store.Store, userID ulid.ULID, file []byte) (addressbook.FileReport, error)
	ImportFile(ctx context.Context, st *store.Store, userID ulid.ULID, file []byte, onePerson map[int][]ulid.ULID) (addressbook.FileReport, error)
}

// WithAddressBooks enables connecting to address books. Without it
// AddressBookAccount/set refuses to connect.
func WithAddressBooks(c AddressBookConnector) Option { return func(a *API) { a.addressBooks = c } }

const (
	// addressBookSignInTimeout bounds all the sign-ins of one call together.
	addressBookSignInTimeout = 50 * time.Second

	maxAddressBookName     = 200
	maxAddressBookUsername = 320
	maxAddressBookPassword = 1024
	maxAllowedHosts        = 10
	// maxAddressBookSignIns bounds how many servers one call can contact.
	maxAddressBookSignIns = store.MaxAddressBookAccounts
)

// addressBookStates are the wire names of address_book_accounts.state.
var addressBookStates = map[string]string{
	store.AddressBookAccountNeedsPassword: "needsPassword",
	store.AddressBookAccountNeedsHost:     "needsHost",
}

func addressBookAccountObject(a store.AddressBookAccount) map[string]any {
	state := a.State
	if s, ok := addressBookStates[state]; ok {
		state = s
	}
	return map[string]any{
		"id": a.ID.String(), "name": a.Name, "serverUrl": a.ServerURL, "username": a.Username,
		"allowedHosts": a.AllowedHosts, "state": state, "stateDetail": a.StateDetail,
		"checkedAt": timeOrNull(a.CheckedAt), "mailAccountId": idOrNull(a.MailAccountID),
	}
}

func (a *API) googleContacts() bool {
	return a.oauth != nil && a.addressBooks != nil && a.addressBooks.GoogleEnabled()
}

func addressBookObject(b store.AddressBook) map[string]any {
	return map[string]any{
		"id": b.ID.String(), "addressBookAccountId": b.AccountID.String(), "name": b.Name, "url": b.Href,
		"syncEnabled": b.SyncEnabled, "isReadOnly": b.ReadOnly, "state": b.State,
		"stateDetail": b.StateDetail, "missingCards": b.Missing, "lastSyncedAt": timeOrNull(b.LastSyncedAt),
	}
}

func timeOrNull(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

func (a *API) addressBookAccountGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.addressBooksGet(ctx, userID, rawArgs, store.ObjectAddressBookAccount, func(tx *store.UserTx) ([]map[string]any, error) {
		all, err := tx.ListAddressBookAccounts(ctx)
		return mapObjects(all, addressBookAccountObject), err
	})
}

func (a *API) addressBookGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.addressBooksGet(ctx, userID, rawArgs, store.ObjectAddressBook, func(tx *store.UserTx) ([]map[string]any, error) {
		all, err := tx.ListAddressBooks(ctx)
		return mapObjects(all, addressBookObject), err
	})
}

func mapObjects[T any](in []T, object func(T) map[string]any) []map[string]any {
	out := make([]map[string]any, len(in))
	for i, v := range in {
		out[i] = object(v)
	}
	return out
}

// addressBooksGet is /get over a list short enough to read whole.
func (a *API) addressBooksGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage, typ store.ObjectType, read func(*store.UserTx) ([]map[string]any, error)) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string   `json:"accountId"`
		IDs       []string `json:"ids"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	var (
		state int64
		all   []map[string]any
	)
	if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		if state, err = tx.ChangeState(ctx, typ); err != nil {
			return err
		}
		all, err = read(tx)
		return err
	}); err != nil {
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	list, notFound := all, []string{}
	if args.IDs != nil {
		list = []map[string]any{}
		for _, id := range args.IDs {
			i := slices.IndexFunc(all, func(o map[string]any) bool { return o["id"] == id })
			if i < 0 {
				notFound = append(notFound, id)
				continue
			}
			list = append(list, all[i])
		}
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "state": encodeState(state),
		"list": list, "notFound": notFound}), nil
}

func (a *API) addressBookAccountChanges(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.handleChanges(ctx, userID, rawArgs, store.ObjectAddressBookAccount)
}

func (a *API) addressBookChanges(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.handleChanges(ctx, userID, rawArgs, store.ObjectAddressBook)
}

// addressBookWrite is what a client may send; a pointer is nil when absent.
type addressBookWrite struct {
	Name         *string  `json:"name"`
	ServerURL    *string  `json:"serverUrl"`
	Username     *string  `json:"username"`
	Password     *string  `json:"password"`
	AllowedHosts []string `json:"allowedHosts"`
	// MailAccountID takes the place of the server, the user name and the password.
	MailAccountID *string `json:"mailAccountId"`
	// Link takes their place too, for a calendar (calendars.go).
	Link *string `json:"link"`
}

// addressBookReady is one create or update after its sign-in, ready to store.
type addressBookReady struct {
	err     *SetError
	account store.AddressBookAccount
	name    *string
	// connected: a sign-in happened, and books is what it found.
	connected bool
	books     []store.FoundAddressBook
}

func refuse(e SetError) addressBookReady { return addressBookReady{err: &e} }

func invalidProp(prop, why string) SetError {
	return SetError{Type: setInvalidProps, Description: why, Properties: []string{prop}}
}

// decodeAddressBookWrite reads and checks raw, refusing any property not in may.
func decodeAddressBookWrite(raw json.RawMessage, may ...string) (addressBookWrite, *SetError) {
	var w addressBookWrite
	var props map[string]json.RawMessage
	if err := json.Unmarshal(raw, &props); err != nil {
		return w, &SetError{Type: setInvalidPatch, Description: "expected an object"}
	}
	for p := range props {
		if !slices.Contains(may, p) {
			e := invalidProp(p, p+" cannot be set here")
			return w, &e
		}
		// The decoder's own error could quote the value, and one is a password.
		one, _ := json.Marshal(map[string]json.RawMessage{p: props[p]})
		if json.Unmarshal(one, &w) != nil {
			e := invalidProp(p, p+" has the wrong type")
			return w, &e
		}
	}
	bad := func(p, why string) (addressBookWrite, *SetError) { e := invalidProp(p, why); return w, &e }
	if w.Name != nil {
		*w.Name = strings.TrimSpace(*w.Name)
		if n := utf8.RuneCountInString(*w.Name); n == 0 || n > maxAddressBookName || hasControl(*w.Name) {
			return bad("name", "a name is 1 to 200 characters")
		}
	}
	// A user name with a colon cannot be sent: everything after it would be read
	// as the password (RFC 7617).
	if w.Username != nil && (*w.Username == "" || len(*w.Username) > maxAddressBookUsername ||
		strings.Contains(*w.Username, ":") || hasControl(*w.Username)) {
		return bad("username", "that is not a user name the server could accept")
	}
	if w.Password != nil && (*w.Password == "" || len(*w.Password) > maxAddressBookPassword || hasControl(*w.Password)) {
		return bad("password", "that is not a password the server could accept")
	}
	if len(w.AllowedHosts) > maxAllowedHosts {
		return bad("allowedHosts", "too many hosts")
	}
	for i, h := range w.AllowedHosts {
		u, err := carddav.ParseServer(h)
		if err != nil || u.Path != "/" || strings.Contains(h, "/") {
			return bad("allowedHosts", "each entry is a host name, with its port unless that is 443")
		}
		w.AllowedHosts[i] = u.Host
	}
	return w, nil
}

func hasControl(s string) bool { return strings.ContainsFunc(s, unicode.IsControl) }

// prepareAddressBookCreate signs in and lists the address books. Nothing is
// stored unless that worked, so a typing mistake leaves nothing behind.
func (a *API) prepareAddressBookCreate(ctx context.Context, userID ulid.ULID, raw json.RawMessage) addressBookReady {
	w, serr := decodeAddressBookWrite(raw, "name", "serverUrl", "username", "password", "allowedHosts", "mailAccountId")
	if serr != nil {
		return addressBookReady{err: serr}
	}
	if w.MailAccountID != nil {
		for p, given := range map[string]bool{"serverUrl": w.ServerURL != nil, "username": w.Username != nil,
			"password": w.Password != nil, "allowedHosts": w.AllowedHosts != nil} {
			if given {
				return refuse(invalidProp(p, p+" does not go with mailAccountId"))
			}
		}
		acct := store.AddressBookAccount{ID: store.NewULID(), ServerURL: carddav.GoogleServer}
		if w.Name != nil {
			acct.Name = *w.Name
		}
		return a.signInToGoogleContacts(ctx, userID, acct, *w.MailAccountID)
	}
	for p, missing := range map[string]bool{"serverUrl": w.ServerURL == nil, "username": w.Username == nil, "password": w.Password == nil} {
		if missing {
			return refuse(invalidProp(p, p+" is required"))
		}
	}
	server, err := carddav.ParseServer(*w.ServerURL)
	if err != nil {
		return refuse(invalidProp("serverUrl", "that is not a server address: use a host name or an https:// address"))
	}
	if g, _ := url.Parse(carddav.GoogleServer); server.Hostname() == g.Hostname() {
		return refuse(addressBookSignInError(ctx, carddav.ErrAuthMethod)) // Google takes no password there
	}
	acct := store.AddressBookAccount{ID: store.NewULID(), ServerURL: server.String(), Username: *w.Username, AllowedHosts: w.AllowedHosts}
	if w.Name != nil {
		acct.Name = *w.Name
	}
	return a.signInToAddressBooks(ctx, userID, acct, *w.Password)
}

// prepareAddressBookUpdate signs in again when the password or the agreed hosts
// change; a new name alone needs no sign-in.
func (a *API) prepareAddressBookUpdate(ctx context.Context, userID ulid.ULID, id string, raw json.RawMessage) addressBookReady {
	w, serr := decodeAddressBookWrite(raw, "name", "password", "allowedHosts", "mailAccountId")
	if serr != nil {
		return addressBookReady{err: serr}
	}
	aid, err := ulid.Parse(id)
	if err != nil {
		return refuse(SetError{Type: setNotFound})
	}
	var (
		acct  store.AddressBookAccount
		found bool
	)
	if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		acct, found, err = tx.GetAddressBookAccount(ctx, aid)
		return err
	}); err != nil {
		return refuse(SetError{Type: errServerFail, Description: "the account could not be read"})
	}
	if !found {
		return refuse(SetError{Type: setNotFound})
	}
	if google := acct.ServerURL == carddav.GoogleServer; google || w.MailAccountID != nil {
		switch {
		case !google:
			return refuse(invalidProp("mailAccountId", "this account signs in with a password"))
		case w.Password != nil:
			return refuse(invalidProp("password", "this account signs in with a mail account"))
		case w.AllowedHosts != nil:
			return refuse(invalidProp("allowedHosts", "this account signs in with a mail account"))
		case w.MailAccountID != nil:
			r := a.signInToGoogleContacts(ctx, userID, acct, *w.MailAccountID)
			r.name = w.Name
			return r
		}
	}
	if w.Password == nil && w.AllowedHosts == nil {
		return addressBookReady{account: acct, name: w.Name}
	}
	password := ""
	if w.Password != nil {
		password = *w.Password
	} else {
		// The stored password goes to one more host only when the account is
		// waiting for exactly that answer.
		for _, h := range w.AllowedHosts {
			asked := acct.State == store.AddressBookAccountNeedsHost && acct.StateDetail == h
			if !asked && !slices.Contains(acct.AllowedHosts, h) {
				return refuse(invalidProp("password", "enter the password to sign in to another host"))
			}
		}
		if a.addressBooks == nil {
			return refuse(SetError{Type: setNotImplemented})
		}
		if password, err = a.addressBooks.OpenPassword(ctx, userID, aid, acct.CredentialsCT); err != nil {
			slog.ErrorContext(ctx, "address book: stored password could not be opened", "address_book_account_id", id, "error", err)
			return refuse(invalidProp("password", "enter the password again"))
		}
	}
	if w.AllowedHosts != nil {
		acct.AllowedHosts = w.AllowedHosts
	}
	r := a.signInToAddressBooks(ctx, userID, acct, password)
	r.name = w.Name
	return r
}

func (a *API) signInToAddressBooks(ctx context.Context, userID ulid.ULID, acct store.AddressBookAccount, password string) addressBookReady {
	if a.addressBooks == nil {
		return refuse(SetError{Type: setNotImplemented})
	}
	d, err := a.addressBooks.Discover(ctx, acct.ServerURL, acct.Username, password, acct.AllowedHosts)
	if err != nil {
		return refuse(addressBookSignInError(ctx, err))
	}
	if acct.CredentialsCT, acct.CredentialsDEK, err = a.addressBooks.SealPassword(ctx, userID, acct.ID, password); err != nil {
		slog.ErrorContext(ctx, "address book: password could not be sealed", "error", err)
		return refuse(SetError{Type: errServerFail, Description: "the password could not be stored"})
	}
	return foundAddressBooks(acct, d)
}

func foundAddressBooks(acct store.AddressBookAccount, d carddav.Discovery) addressBookReady {
	acct.HomeURL = d.Home
	r := addressBookReady{account: acct, connected: true}
	for _, b := range d.Books {
		r.books = append(r.books, store.FoundAddressBook{Href: b.URL, Name: b.Name, ReadOnly: b.ReadOnly})
	}
	return r
}

// signInToGoogleContacts lists the contacts of one of the user's Google mail accounts
// with the sign-in it has. A sign-in that does not cover the contacts is the reason
// "permission": the client then asks for them with Account/oauthStart. An existing acct
// stays with the Google account it was made for.
func (a *API) signInToGoogleContacts(ctx context.Context, userID ulid.ULID, acct store.AddressBookAccount, mailAccount string) addressBookReady {
	if !a.googleContacts() {
		return refuse(SetError{Type: setNotImplemented, Description: "this server does not read Google contacts"})
	}
	id, err := ulid.Parse(mailAccount)
	var grant store.OAuthGrant
	if err == nil {
		err = a.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
			grant, err = tx.OAuthGrant(ctx, id)
			return err
		})
		if err != nil && !errors.Is(err, store.ErrOAuthGrantNotFound) {
			return refuse(SetError{Type: errServerFail, Description: "the account could not be read"})
		}
	}
	if err != nil || grant.Provider != oauthmail.ProviderGoogle {
		return refuse(invalidProp("mailAccountId", "that is not a connected Google account"))
	}
	if acct.Username != "" && !strings.EqualFold(acct.Username, grant.Address) {
		return refuse(invalidProp("mailAccountId", "that is another Google account"))
	}
	if !oauthmail.GrantsGoogleContacts(grant) {
		return refuse(addressBookSignInError(ctx, carddav.ErrNotAllowed))
	}
	d, err := a.addressBooks.DiscoverGoogle(ctx, userID, id)
	if err != nil {
		return refuse(addressBookSignInError(ctx, err))
	}
	acct.Username, acct.MailAccountID, acct.AllowedHosts = grant.Address, &id, nil
	// The column is for a password, and there is none.
	if acct.CredentialsCT, acct.CredentialsDEK, err = a.addressBooks.SealPassword(ctx, userID, acct.ID, ""); err != nil {
		slog.ErrorContext(ctx, "address book: empty password could not be sealed", "error", err)
		return refuse(SetError{Type: errServerFail, Description: "the account could not be stored"})
	}
	return foundAddressBooks(acct, d)
}

// addressBookSignInError turns a failed sign-in into a reason a client can act
// on. What the network said goes to the log and not to the user, who could
// otherwise use it to map what the server can reach.
func addressBookSignInError(ctx context.Context, err error) SetError {
	e := SetError{Type: setValidationFailed}
	var host *carddav.HostError
	switch {
	case errors.As(err, &host):
		e.Reason, e.Host = "host", host.Host
		e.Description = "the server sends you to another host, " + host.Host + "; agree to it to sign in there"
	case errors.Is(err, carddav.ErrPassword):
		e.Reason, e.Description = "password", "the server refused the user name or password"
	case errors.Is(err, carddav.ErrNotAllowed):
		e.Reason, e.Description = "permission", "Google does not let Mailroom read the contacts"
	case errors.Is(err, carddav.ErrAuthMethod):
		e.Reason, e.Description = "authMethod", "the server does not accept a password sign-in"
	case errors.Is(err, carddav.ErrPrivateAddress):
		e.Reason, e.Description = "privateAddress",
			"the server has a private network address; an administrator can allow its name in "+carddav.PrivateHostsSetting
	case errors.Is(err, carddav.ErrNotFound):
		e.Reason, e.Description = "notFound", "no address books were found at that address"
	case errors.Is(err, carddav.ErrInsecure):
		e.Reason, e.Description = "insecure", "the server redirected to an address that is not https"
	default:
		slog.WarnContext(ctx, "address book: sign-in failed", "error", err)
		e.Reason, e.Description = "unreachable", "the server could not be reached, or its answer could not be read"
	}
	return e
}

func (a *API) addressBookAccountSet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	// The sign-ins happen before the transaction, which must not wait on them.
	creates, updates := map[string]addressBookReady{}, map[string]addressBookReady{}
	prepare := func(args emailSetArgs) *MethodError {
		if len(args.Create)+len(args.Update) > maxAddressBookSignIns {
			return &MethodError{Type: errRequestTooLarge, Description: "too many accounts in one call"}
		}
		sctx, cancel := context.WithTimeout(ctx, addressBookSignInTimeout)
		defer cancel()
		for cid, raw := range args.Create {
			creates[cid] = a.prepareAddressBookCreate(sctx, userID, raw)
		}
		for id, raw := range args.Update {
			updates[id] = a.prepareAddressBookUpdate(sctx, userID, id, raw)
		}
		return nil
	}
	return a.addressBooksSet(ctx, userID, rawArgs, store.ObjectAddressBookAccount, prepare, func(tx *store.UserTx, args emailSetArgs, res *setResult) error {
		for cid := range args.Create {
			r := creates[cid]
			if r.err == nil {
				serr, err := addressBookStoreError(tx.CreateAddressBookAccount(ctx, r.account, fallbackAddressBookName(r.account), r.books))
				if err != nil {
					return err
				}
				r.err = serr
			}
			if r.err != nil {
				res.NotCreated[cid] = *r.err
				continue
			}
			acct, _, err := tx.GetAddressBookAccount(ctx, r.account.ID)
			if err != nil {
				return err
			}
			res.Created[cid] = addressBookAccountObject(acct)
		}
		for id := range args.Update {
			r, found := updates[id], true
			if r.err == nil && r.name != nil {
				var err error
				found, err = tx.RenameAddressBookAccount(ctx, r.account.ID, *r.name)
				if r.err, err = addressBookStoreError(err); err != nil {
					return err
				}
			}
			if r.err == nil && found && r.connected {
				var err error
				if found, err = tx.ReconnectAddressBookAccount(ctx, r.account, r.books); err != nil {
					return err
				}
			}
			switch {
			case r.err != nil:
				res.NotUpdated[id] = *r.err
			case !found:
				res.NotUpdated[id] = SetError{Type: setNotFound}
			default:
				res.Updated[id] = nil
			}
		}
		for _, id := range args.Destroy {
			aid, err := ulid.Parse(id)
			found := false
			if err == nil {
				if found, err = tx.DeleteAddressBookAccount(ctx, aid, args.RemoveImported); err != nil {
					return err
				}
			}
			if !found {
				res.NotDestroyed[id] = SetError{Type: setNotFound}
				continue
			}
			res.Destroyed = append(res.Destroyed, id)
		}
		return nil
	})
}

func fallbackAddressBookName(a store.AddressBookAccount) string {
	if a.MailAccountID != nil {
		return a.Username
	}
	return serverName(a.ServerURL)
}

// serverName is what an account is called until the user names it.
func serverName(serverURL string) string {
	if u, err := url.Parse(serverURL); err == nil {
		return u.Hostname()
	}
	return serverURL
}

// addressBookStoreError separates what the user can act on from a failure.
func addressBookStoreError(err error) (*SetError, error) {
	var exists *store.AddressBookAccountExistsError
	switch {
	case errors.As(err, &exists):
		return &SetError{Type: setAlreadyExists, Description: "you are already connected to that server with this user name",
			ExistingID: exists.ID.String()}, nil
	case errors.Is(err, store.ErrAddressBookAccountName):
		e := invalidProp("name", "another address book account has that name")
		return &e, nil
	case errors.Is(err, store.ErrAddressBookLimit):
		return &SetError{Type: setOverQuota, Description: strings.TrimPrefix(err.Error(), "store: ")}, nil
	}
	return nil, err
}

// addressBookSet turns the sync of single address books on and off, and takes the
// user's yes to removing the cards that are missing from a paused one. Which ones
// exist is the server's to say.
func (a *API) addressBookSet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.addressBooksSet(ctx, userID, rawArgs, store.ObjectAddressBook, nil, func(tx *store.UserTx, args emailSetArgs, res *setResult) error {
		forbidden := SetError{Type: setForbidden, Description: "address books are made and removed on their own server"}
		for cid := range args.Create {
			res.NotCreated[cid] = forbidden
		}
		for _, id := range args.Destroy {
			res.NotDestroyed[id] = forbidden
		}
		for id, raw := range args.Update {
			var patch map[string]any
			if err := json.Unmarshal(raw, &patch); err != nil {
				res.NotUpdated[id] = SetError{Type: setInvalidPatch, Description: "expected an object"}
				continue
			}
			if n, ok := patch["removeMissing"].(float64); ok && len(patch) == 1 {
				allowed := false
				if bid, err := ulid.Parse(id); err == nil && n == float64(int(n)) {
					if allowed, err = tx.AllowAddressBookRemovals(ctx, bid, int(n)); err != nil {
						return err
					}
				}
				if !allowed {
					res.NotUpdated[id] = invalidProp("removeMissing", "the address book is not paused over that many missing cards")
					continue
				}
				res.Updated[id] = nil
				continue
			}
			on, ok := patch["syncEnabled"].(bool)
			if !ok || len(patch) != 1 {
				res.NotUpdated[id] = invalidProp("syncEnabled", "set either syncEnabled, true or false, or removeMissing, the number in missingCards or 0")
				continue
			}
			found := false
			if bid, err := ulid.Parse(id); err == nil {
				found, err = tx.SetAddressBookSync(ctx, bid, on)
				serr, err := addressBookStoreError(err)
				if err != nil {
					return err
				}
				if serr != nil {
					res.NotUpdated[id] = *serr
					continue
				}
			}
			if !found {
				res.NotUpdated[id] = SetError{Type: setNotFound}
				continue
			}
			res.Updated[id] = nil
		}
		return nil
	})
}

// addressBooksSet is the frame of both /set methods: arguments, ifInState, and
// one transaction around apply. prepare, if any, runs before the transaction.
func (a *API) addressBooksSet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage, typ store.ObjectType,
	prepare func(emailSetArgs) *MethodError, apply func(*store.UserTx, emailSetArgs, *setResult) error) (json.RawMessage, *MethodError) {
	var args emailSetArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "the arguments could not be read"}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	if prepare != nil {
		if mErr := prepare(args); mErr != nil {
			return nil, mErr
		}
	}
	res := setResult{AccountID: userID.String(), Created: map[string]any{}, Updated: map[string]any{}, Destroyed: []string{},
		NotCreated: map[string]SetError{}, NotUpdated: map[string]SetError{}, NotDestroyed: map[string]SetError{}}
	var stateErr *MethodError
	err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		oldState, err := tx.ChangeState(ctx, typ)
		if err != nil {
			return err
		}
		res.OldState = encodeState(oldState)
		if args.IfInState != nil && *args.IfInState != res.OldState {
			stateErr = &MethodError{Type: errStateMismatch}
			return errMethodRollback
		}
		if err := apply(tx, args, &res); err != nil {
			return err
		}
		newState, err := tx.ChangeState(ctx, typ)
		res.NewState = encodeState(newState)
		return err
	})
	if stateErr != nil {
		return nil, stateErr
	}
	if err != nil {
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	return mustMarshal(res), nil
}
