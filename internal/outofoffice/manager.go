// SPDX-License-Identifier: AGPL-3.0-only

package outofoffice

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/onboarding"
	"mailroom/internal/provider"
	"mailroom/internal/serverfilter"
	"mailroom/internal/sieve"
	"mailroom/internal/store"
)

// JobKind is the out-of-office timer: it fires at the start and the end of the
// window and, for a contacts-only reply, once a day to refresh the list. Its
// payload is the account id and nothing else (store.jobPayloadKeys).
const JobKind = "out_of_office_sync"

// refreshInterval is how often a contacts-only reply rebuilds its list.
const refreshInterval = 24 * time.Hour

// Credentials opens an account's sealed credentials.
type Credentials interface {
	OpenAccountCredentials(ctx context.Context, userID ulid.ULID, ct []byte) (onboarding.Credentials, error)
}

// KeyCredentials opens credentials with the instance master key, the same way
// mailroom-admin's reports do.
type KeyCredentials struct{ Keys crypto.KeyProvider }

// OpenAccountCredentials implements Credentials.
func (k KeyCredentials) OpenAccountCredentials(ctx context.Context, userID ulid.ULID, ct []byte) (onboarding.Credentials, error) {
	master, err := k.Keys.MasterKey(ctx)
	if err != nil {
		return onboarding.Credentials{}, err
	}
	defer crypto.Zero(master)
	return onboarding.OpenCredentials(master, userID, ct)
}

// Manager runs the out-of-office reply AND the server filters for every
// account (ADR-057: they share one script, so one place writes it): it
// validates the forms, talks to the provider's ManageSieve server through
// Install / Remove / Inspect, and keeps app.out_of_office, app.server_filters
// and app.server_script in step with what the server holds.
type Manager struct {
	store        *store.Store
	creds        Credentials
	allowPrivate bool
	log          *slog.Logger
	now          func() time.Time
	open         func(context.Context, sieve.Config) (Writer, error)
	tlsConfig    *tls.Config
	endpoint     func(profile, imapHost string) (provider.SieveEndpoint, bool, string)

	mu    sync.Mutex
	locks map[ulid.ULID]*sync.Mutex
}

// Option configures a Manager.
type Option func(*Manager)

// WithAllowPrivateHosts is MAILROOM_ALLOW_PRIVATE_ACCOUNT_HOSTS (#527).
func WithAllowPrivateHosts(v bool) Option { return func(m *Manager) { m.allowPrivate = v } }

// WithLogger sets the logger.
func WithLogger(l *slog.Logger) Option { return func(m *Manager) { m.log = l } }

// WithClock replaces time.Now (tests).
func WithClock(now func() time.Time) Option { return func(m *Manager) { m.now = now } }

// WithOpener replaces the ManageSieve dial (tests).
func WithOpener(f func(context.Context, sieve.Config) (Writer, error)) Option {
	return func(m *Manager) { m.open = f }
}

// WithTLSConfig sets the TLS configuration for the ManageSieve dial (tests
// trust their fake server's CA; production leaves it nil).
func WithTLSConfig(c *tls.Config) Option { return func(m *Manager) { m.tlsConfig = c } }

// WithEndpoint replaces the provider-profile endpoint lookup (tests point it
// at a fake server).
func WithEndpoint(f func(profile, imapHost string) (provider.SieveEndpoint, bool, string)) Option {
	return func(m *Manager) { m.endpoint = f }
}

// NewManager builds a Manager.
func NewManager(st *store.Store, creds Credentials, opts ...Option) *Manager {
	m := &Manager{
		store:    st,
		creds:    creds,
		log:      slog.Default(),
		now:      time.Now,
		open:     func(ctx context.Context, c sieve.Config) (Writer, error) { return sieve.OpenWrite(ctx, c) },
		endpoint: provider.ManageSieveEndpoint,
		locks:    map[ulid.ULID]*sync.Mutex{},
	}
	for _, o := range opts {
		o(m)
	}
	return m
}

func (m *Manager) lock(account ulid.ULID) func() {
	m.mu.Lock()
	l, ok := m.locks[account]
	if !ok {
		l = &sync.Mutex{}
		m.locks[account] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// Input is a save from the form.
type Input struct {
	Enabled      bool
	From, To     *time.Time
	Subject      string
	Body         string
	ReplyDays    int
	FromAddress  string
	ContactsOnly bool
}

// View is one account's out-of-office object as the API shows it.
type View struct {
	store.OutOfOffice
	AccountName string
	// Addresses are the account's own fixed addresses: the reply's From must be
	// one of them, and the reply goes only to mail that names one in To or Cc.
	Addresses []string
	// Supported is false when the provider has no ManageSieve service.
	Supported   bool
	Unsupported string
	// LegacyKept: the old "mailroom-vacation" script was edited outside
	// Mailroom, so it was left on the server, inactive (ADR-057 §1).
	LegacyKept bool
}

// ErrUnsupported is returned when the provider has no ManageSieve service.
var ErrUnsupported = errors.New("this provider has no ManageSieve service, so Mailroom cannot set an out-of-office reply there")

// account is everything a sequence needs about one account.
type account struct {
	acct      store.Account
	row       store.OutOfOffice
	addresses []string
	// script is the state of the one shared script; filters and folders are
	// the account's filter list and its mailboxes' server names.
	script  store.ServerScript
	filters []serverfilter.Filter
	folders map[ulid.ULID]string
}

func (m *Manager) load(ctx context.Context, userID, accountID ulid.ULID) (account, error) {
	var a account
	err := m.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		if a.acct, e = tx.GetAccount(ctx, accountID); e != nil {
			return e
		}
		if a.row, e = tx.GetOutOfOffice(ctx, accountID); e != nil {
			return e
		}
		if a.script, e = tx.GetServerScript(ctx, accountID); e != nil {
			return e
		}
		if a.filters, e = tx.ListServerFilters(ctx, accountID); e != nil {
			return e
		}
		if a.folders, e = tx.AccountMailboxNames(ctx, accountID); e != nil {
			return e
		}
		ids, e := tx.ListIdentities(ctx)
		if e != nil {
			return e
		}
		a.addresses = accountAddresses(accountID, ids)
		return nil
	})
	return a, err
}

func accountAddresses(accountID ulid.ULID, ids []store.Identity) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		if id.AccountID != accountID || id.Kind != store.IdentityFixed || !id.Enabled {
			continue
		}
		a := strings.ToLower(strings.TrimSpace(id.Address))
		if a != "" && !seen[a] && checkAddress(a) == nil {
			seen[a] = true
			out = append(out, a)
		}
	}
	return out
}

func (m *Manager) view(a account) View {
	_, ok, why := m.endpoint(a.acct.ProviderProfile, a.acct.IMAPHost)
	return View{OutOfOffice: a.row, AccountName: a.acct.Name, Addresses: a.addresses, Supported: ok, Unsupported: why,
		LegacyKept: a.script.LegacyKept}
}

// List returns every account's out-of-office object, stored or default.
func (m *Manager) List(ctx context.Context, userID ulid.ULID) ([]View, error) {
	var (
		accts   []store.Account
		rows    []store.OutOfOffice
		ids     []store.Identity
		scripts []store.ServerScript
	)
	if err := m.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		if accts, e = tx.ListAccounts(ctx); e != nil {
			return e
		}
		if rows, e = tx.ListOutOfOffice(ctx); e != nil {
			return e
		}
		if scripts, e = tx.ListServerScripts(ctx); e != nil {
			return e
		}
		ids, e = tx.ListIdentities(ctx)
		return e
	}); err != nil {
		return nil, err
	}
	byAcct := map[ulid.ULID]store.OutOfOffice{}
	for _, r := range rows {
		byAcct[r.AccountID] = r
	}
	scriptOf := map[ulid.ULID]store.ServerScript{}
	for _, sc := range scripts {
		scriptOf[sc.AccountID] = sc
	}
	out := make([]View, 0, len(accts))
	for _, ac := range accts {
		row, ok := byAcct[ac.ID]
		if !ok {
			row = store.DefaultOutOfOffice(ac.ID)
		}
		out = append(out, m.view(account{acct: ac, row: row, addresses: accountAddresses(ac.ID, ids), script: scriptOf[ac.ID]}))
	}
	return out, nil
}

// Get returns one account's object.
func (m *Manager) Get(ctx context.Context, userID, accountID ulid.ULID) (View, error) {
	a, err := m.load(ctx, userID, accountID)
	if err != nil {
		return View{}, err
	}
	return m.view(a), nil
}

func (m *Manager) dial(ctx context.Context, userID ulid.ULID, acct store.Account) (Writer, error) {
	ep, ok, why := m.endpoint(acct.ProviderProfile, acct.IMAPHost)
	if !ok {
		return nil, fmt.Errorf("%w (%s)", ErrUnsupported, why)
	}
	creds, err := m.creds.OpenAccountCredentials(ctx, userID, acct.CredentialsCT)
	if err != nil {
		return nil, fmt.Errorf("outofoffice: open credentials: %w", err)
	}
	return m.open(ctx, sieve.Config{
		Host: ep.Host, Port: ep.Port, ImplicitTLS: ep.ImplicitTLS,
		Username: creds.IMAPUsername, Password: creds.IMAPPassword,
		AllowPrivateHosts: m.allowPrivate, TLSConfig: m.tlsConfig,
	})
}

func closeWriter(ctx context.Context, w Writer) {
	if err := w.Logout(ctx); err != nil {
		_ = w.Close()
	}
}

// validate checks a save and fills the defaults; it returns the cleaned input.
func (m *Manager) validate(in Input, a account) (Input, error) {
	if in.ReplyDays == 0 {
		in.ReplyDays = 7
	}
	if in.ReplyDays < MinReplyDays || in.ReplyDays > MaxReplyDays {
		return in, fmt.Errorf("%w: reply interval must be %d to %d days", ErrInvalid, MinReplyDays, MaxReplyDays)
	}
	if in.From != nil && in.To != nil && !in.From.Before(*in.To) {
		return in, fmt.Errorf("%w: the last day must be after the first day", ErrInvalid)
	}
	in.Subject = oneLine(in.Subject)
	if len(in.Subject) > 998 {
		return in, fmt.Errorf("%w: the subject is too long", ErrInvalid)
	}
	in.FromAddress = strings.ToLower(strings.TrimSpace(in.FromAddress))
	if in.FromAddress == "" && len(a.addresses) > 0 {
		in.FromAddress = a.addresses[0]
	}
	if in.FromAddress != "" {
		found := false
		for _, ad := range a.addresses {
			if ad == in.FromAddress {
				found = true
			}
		}
		if !found {
			return in, fmt.Errorf("%w: the reply can only come from one of this account's addresses", ErrInvalid)
		}
	}
	if in.Enabled {
		if in.To != nil && !m.now().Before(*in.To) {
			return in, fmt.Errorf("%w: the last day has already passed", ErrInvalid)
		}
		if strings.TrimSpace(in.Body) == "" {
			return in, fmt.Errorf("%w: write the reply before turning it on", ErrInvalid)
		}
	}
	return in, nil
}

// legacySHA is the SHA-256 Mailroom stored in the old "mailroom-vacation"
// script, while that script may still exist: recorded on the shared script's
// row once migrated, or on the out-of-office row before the first write after
// upgrade.
func (a account) legacySHA() []byte {
	if a.script.LegacySHA256 != nil {
		return a.script.LegacySHA256
	}
	if a.script.InstalledSHA256 == nil && a.row.InstalledSHA256 != nil {
		return a.row.InstalledSHA256
	}
	return nil
}

// onLegacy: the reply is installed the pre-ADR-057 way and nothing has been
// written since the upgrade, so "mailroom-vacation" is what runs.
func (a account) onLegacy() bool {
	return a.script.InstalledSHA256 == nil && a.row.InstalledSHA256 != nil
}

// scriptKnown: Mailroom has, or believes it has, something on this account's
// server, so turning everything off must go and look.
func (a account) scriptKnown() bool {
	return a.row.Enabled || a.row.InstalledSHA256 != nil || a.script.InstalledSHA256 != nil ||
		a.script.LegacySHA256 != nil || drifted(a.row.ServerState) || drifted(a.script.ServerState)
}

// needsFolder: a move target is gone or was renamed since the filter was saved
// (ADR-057 §9), so the filter is kept, shown as "needs a folder", and not
// rendered.
func needsFolder(f serverfilter.Filter, folders map[ulid.ULID]string) bool {
	for _, act := range f.Actions {
		if act.Kind != serverfilter.ActionMove {
			continue
		}
		cur, ok := folders[act.MailboxID]
		if !ok || cur != act.FolderName {
			return true
		}
	}
	return false
}

// rules resolves the filters' folders to the server's CURRENT names. A filter
// that needs a folder is passed on disabled, which the renderer skips.
func rules(filters []serverfilter.Filter, folders map[ulid.ULID]string) []serverfilter.Rule {
	out := make([]serverfilter.Rule, 0, len(filters))
	for _, f := range filters {
		r := serverfilter.Rule{Filter: f}
		for _, act := range f.Actions {
			if act.Kind == serverfilter.ActionMove {
				r.Folder = folders[act.MailboxID]
			}
		}
		if needsFolder(f, folders) {
			r.Filter.Enabled = false
		}
		out = append(out, r)
	}
	return out
}

// applied is what apply did on the server.
type applied struct {
	// contacted: the server was asked at all.
	contacted bool
	// built is the script put on the server (zero when removed or untouched).
	built     Built
	installed bool
	legacy    LegacyOutcome
	removed   RemoveResult
}

// apply puts the account's server in the state its settings call for: ONE
// script holding the reply (nil: none) and the filters, or no script of
// Mailroom's if there is nothing to hold. It touches the server only when
// there is something to write or something of ours to take down, and it saves
// nothing: the caller saves once the server has agreed.
func (m *Manager) apply(ctx context.Context, userID ulid.ULID, a account, reply *Input, filters []serverfilter.Filter) (applied, error) {
	rs := rules(filters, a.folders)
	if reply == nil && serverfilter.Count(rs) == 0 {
		if !a.scriptKnown() {
			return applied{}, nil
		}
		w, err := m.dial(ctx, userID, a.acct)
		if err != nil {
			return applied{}, err
		}
		res, err := Remove(ctx, w, a.legacySHA())
		closeWriter(ctx, w)
		if err != nil {
			return applied{}, err
		}
		return applied{contacted: true, removed: res, legacy: res.Legacy}, nil
	}
	w, err := m.dial(ctx, userID, a.acct)
	if err != nil {
		return applied{}, err
	}
	built, err := m.build(ctx, userID, w, a, reply, rs)
	if err != nil {
		closeWriter(ctx, w)
		return applied{}, err
	}
	legacy, err := Install(ctx, w, built.Script, a.legacySHA())
	closeWriter(ctx, w)
	if err != nil {
		return applied{}, err
	}
	return applied{contacted: true, built: built, installed: true, legacy: legacy}, nil
}

// scriptAfter is the shared script's row once apply has succeeded.
func scriptAfter(a account, ap applied, now time.Time) store.ServerScript {
	next := a.script
	next.AccountID = a.acct.ID
	if !ap.contacted {
		return next
	}
	next.CheckedAt = &now
	next.LegacySHA256, next.LegacyKept = a.legacySHA(), false
	switch ap.legacy {
	case LegacyAbsent, LegacyDeleted:
		next.LegacySHA256 = nil
	case LegacyKept:
		next.LegacyKept = true
	}
	if ap.installed {
		next.InstalledSHA256 = ap.built.SHA256[:]
		next.ServerState, next.ServerDetail = string(StateActive), ""
		return next
	}
	next.InstalledSHA256 = nil
	next.ServerState, next.ServerDetail = string(StateOff), removeDetail(ap.removed.Outcome, ap.removed.Other)
	return next
}

// mirror records the shared script's state on the out-of-office row, which
// shows it beside the reply. Before the first write after upgrade the row's
// own state (about "mailroom-vacation") stands.
func mirror(row store.OutOfOffice, script store.ServerScript) store.OutOfOffice {
	if script.InstalledSHA256 == nil && row.InstalledSHA256 != nil {
		return row
	}
	// The reply's own row keeps the script's hash while the reply is in it.
	row.InstalledSHA256 = nil
	if row.Enabled {
		row.InstalledSHA256 = script.InstalledSHA256
	}
	if !row.Enabled {
		row.ServerState, row.ServerDetail = string(StateOff), ""
		if script.ServerState == string(StateOff) {
			row.ServerDetail = script.ServerDetail
		}
		row.CheckedAt = script.CheckedAt
		return row
	}
	st := script.ServerState
	if st == string(StateNotOnServer) {
		st = string(StateDisplaced)
	}
	row.ServerState, row.ServerDetail, row.CheckedAt = st, script.ServerDetail, script.CheckedAt
	return row
}

// Set saves the form. Turning the reply ON installs and activates the script
// first and saves only if the server accepted it; a refusal (another script is
// active) is returned as *ForeignActiveError and nothing is saved. Turning it
// OFF takes the reply out of the script (or removes the script if no filter is
// left) first and saves only once the server agreed.
func (m *Manager) Set(ctx context.Context, userID, accountID ulid.ULID, in Input) (View, error) {
	defer m.lock(accountID)()
	a, err := m.load(ctx, userID, accountID)
	if err != nil {
		return View{}, err
	}
	in, err = m.validate(in, a)
	if err != nil {
		return View{}, err
	}
	now := m.now().UTC()
	next := a.row
	next.Enabled, next.From, next.To = in.Enabled, in.From, in.To
	next.Subject, next.Body, next.ReplyDays = in.Subject, in.Body, in.ReplyDays
	next.FromAddress, next.ContactsOnly = in.FromAddress, in.ContactsOnly

	var jobs []time.Time
	var script store.ServerScript
	scriptp := &script // nil: a settings-only save leaves the script's row alone
	switch {
	case in.Enabled:
		ap, err := m.apply(ctx, userID, a, &in, a.filters)
		if err != nil {
			return View{}, err
		}
		script = scriptAfter(a, ap, now)
		next.InstalledSHA256 = nil // the old script's SHA lives on the script row now
		next.ContactsIncluded, next.ContactsTotal = contactCounts(in.ContactsOnly, ap.built)
		if in.From != nil && in.From.After(now) {
			jobs = append(jobs, *in.From)
		}
		if in.To != nil {
			jobs = append(jobs, *in.To)
		}
		if in.ContactsOnly {
			jobs = append(jobs, now.Add(refreshInterval))
		}
	case a.scriptKnown():
		ap, err := m.apply(ctx, userID, a, nil, a.filters)
		if err != nil {
			return View{}, err
		}
		script = scriptAfter(a, ap, now)
		next.InstalledSHA256 = nil
		next.ContactsIncluded, next.ContactsTotal = nil, nil
	default:
		// Off and nothing installed: a settings-only save, no server contact.
		script, scriptp = a.script, nil
		next.InstalledSHA256 = nil
	}
	next = a.mirrorInto(next, script)
	if err := m.save(ctx, userID, a.acct.ID, &next, scriptp, nil, jobs); err != nil {
		return View{}, err
	}
	a.row, a.script = next, script
	a.row.Stored = true
	return m.view(a), nil
}

// mirrorInto is mirror, except that a settings-only save of a reply that is off
// and never was installed keeps the row's own defaults.
func (a account) mirrorInto(row store.OutOfOffice, script store.ServerScript) store.OutOfOffice {
	if !script.Stored && script.ServerState == string(StateOff) && !row.Enabled {
		return row
	}
	return mirror(row, script)
}

func drifted(state string) bool {
	switch ServerState(state) {
	case StateDisplaced, StateMissing, StateModified:
		return true
	}
	return false
}

func contactCounts(contactsOnly bool, b Built) (*int, *int) {
	if !contactsOnly || b.ContactsTotal == 0 && b.ContactsIncluded == 0 {
		return nil, nil
	}
	inc, tot := b.ContactsIncluded, b.ContactsTotal
	return &inc, &tot
}

func removeDetail(o RemoveOutcome, other string) string {
	if o == RemovedLeftOther {
		return fmt.Sprintf("The filter script %q had been made active on the server since; Mailroom left it active and deleted only its own inactive script.",
			sieve.Printable(other))
	}
	return ""
}

// build gathers the contacts (if any), renders the one script against the
// server's size limit and checks the server has every extension it needs.
func (m *Manager) build(ctx context.Context, userID ulid.ULID, w Writer, a account, reply *Input, rs []serverfilter.Rule) (Built, error) {
	in := ScriptInput{Filters: rs}
	var total int
	if reply != nil {
		if len(a.addresses) == 0 {
			return Built{}, fmt.Errorf("%w: this account has no address of its own to reply from", ErrInvalid)
		}
		var contacts []string
		if reply.ContactsOnly {
			if err := m.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
				var e error
				contacts, total, e = tx.OutOfOfficeContacts(ctx, MaxContacts)
				return e
			}); err != nil {
				return Built{}, err
			}
		}
		s := m.settings(*reply, a, contacts)
		in.Reply = &s
	}
	b, err := BuildScript(in, w.Capabilities().MaxScriptSize())
	if err != nil {
		return Built{}, err
	}
	if reply != nil && reply.ContactsOnly {
		b.ContactsTotal = total // the whole set, not only the first MaxContacts
	}
	if err := CheckExtensions(b.Extensions, w.Capabilities()); err != nil {
		return Built{}, err
	}
	return b, nil
}

func (m *Manager) settings(in Input, a account, contacts []string) ScriptSettings {
	return ScriptSettings{
		From: in.From, To: in.To, Subject: in.Subject, Body: in.Body, Days: in.ReplyDays,
		FromAddress: in.FromAddress, Addresses: a.addresses, ContactsOnly: in.ContactsOnly, Contacts: contacts,
	}
}

// save writes whatever is non-nil (one change_log row per changed object) and
// schedules the timers, in one transaction.
func (m *Manager) save(ctx context.Context, userID, accountID ulid.ULID, row *store.OutOfOffice, script *store.ServerScript,
	filters *[]serverfilter.Filter, jobs []time.Time) error {
	payload, err := json.Marshal(map[string]string{"account_id": accountID.String()})
	if err != nil {
		return err
	}
	return m.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		if row != nil {
			if _, err := tx.PutOutOfOffice(ctx, *row); err != nil {
				return err
			}
		}
		if script != nil || filters != nil {
			if _, err := tx.SaveServerFilters(ctx, accountID, filters, script); err != nil {
				return err
			}
		}
		for _, at := range jobs {
			key := fmt.Sprintf("oof:%s:%d:%s", accountID, at.Unix(), store.NewULID())
			if _, err := tx.EnqueueJob(ctx, JobKind, at, payload, key); err != nil {
				return err
			}
		}
		return nil
	})
}

// Check asks the server what it holds now and records it.
func (m *Manager) Check(ctx context.Context, userID, accountID ulid.ULID) (View, error) {
	defer m.lock(accountID)()
	a, err := m.load(ctx, userID, accountID)
	if err != nil {
		return View{}, err
	}
	if err := m.recheck(ctx, userID, &a); err != nil {
		return View{}, err
	}
	return m.view(a), nil
}

// recheck inspects the server and records what it found on a.
func (m *Manager) recheck(ctx context.Context, userID ulid.ULID, a *account) error {
	row, script := m.inspect(ctx, userID, *a)
	var rowp *store.OutOfOffice
	if a.row.Stored {
		rowp = &row
	}
	if err := m.save(ctx, userID, a.acct.ID, rowp, &script, nil, nil); err != nil {
		return err
	}
	a.script = script
	if rowp != nil {
		a.row = row
		a.row.Stored = true
	}
	return nil
}

// inspect returns the rows with the server's current state recorded on them. A
// failure to reach the server is recorded as StateError, not returned.
func (m *Manager) inspect(ctx context.Context, userID ulid.ULID, a account) (store.OutOfOffice, store.ServerScript) {
	row, script := a.row, a.script
	script.AccountID = a.acct.ID
	now := m.now().UTC()
	script.CheckedAt, row.CheckedAt = &now, &now
	fail := func(err error) (store.OutOfOffice, store.ServerScript) {
		row.ServerState, row.ServerDetail = string(StateError), sieve.Printable(err.Error())
		script.ServerState, script.ServerDetail = row.ServerState, row.ServerDetail
		return row, script
	}
	w, err := m.dial(ctx, userID, a.acct)
	if err != nil {
		return fail(err)
	}
	defer closeWriter(ctx, w)

	if a.onLegacy() {
		// Nothing has been written since the upgrade: the reply is still the
		// old script, and that is what is compared.
		ins, err := Inspect(ctx, w, LegacyScriptName, a.row.InstalledSHA256)
		if err != nil {
			return fail(err)
		}
		row.ServerState, row.ServerDetail = string(ins.State), inspectDetail(ins)
		return row, a.script
	}
	if a.script.ServerState == string(StateNotOnServer) && a.script.InstalledSHA256 == nil {
		// Saved in Mailroom, refused by the server's one-script rule. Say
		// whether that still stands.
		scripts, err := w.ListScripts(ctx)
		if err != nil {
			return fail(err)
		}
		script.ServerState = string(StateNotOnServer)
		if other := activeOther(scripts); other != "" {
			script.ServerDetail = (&ForeignActiveError{Script: other}).Error()
		} else {
			script.ServerDetail = "The script that was in the way is no longer active. Save your filters again to put them on the mail server."
		}
		return row, script
	}
	ins, err := Inspect(ctx, w, ScriptName, a.script.InstalledSHA256)
	if err != nil {
		return fail(err)
	}
	script.ServerState, script.ServerDetail = string(ins.State), inspectDetail(ins)
	return a.mirrorInto(row, script), script
}

func inspectDetail(ins Inspection) string {
	switch ins.State {
	case StateDisplaced:
		return fmt.Sprintf("The filter script %q is now the active script on the server, so Mailroom's filters and reply are not running. Mailroom does not switch it off.",
			sieve.Printable(ins.Other))
	case StateMissing:
		return "Mailroom's script is no longer active on the server: it was deactivated or deleted outside Mailroom. Save again to reinstall it."
	case StateModified:
		return "Mailroom's script on the server is not the one Mailroom installed: it was changed outside Mailroom."
	}
	return ""
}

// HandleJob is the dispatcher handler for JobKind.
func (m *Manager) HandleJob(ctx context.Context, job store.Job) error {
	if job.UserID == nil {
		return errors.New("outofoffice: job has no user")
	}
	var p struct {
		AccountID string `json:"account_id"`
	}
	if err := json.Unmarshal(job.Payload, &p); err != nil {
		return fmt.Errorf("outofoffice: job payload: %w", err)
	}
	accountID, err := ulid.Parse(p.AccountID)
	if err != nil {
		return fmt.Errorf("outofoffice: job account id: %w", err)
	}
	return m.Reconcile(ctx, *job.UserID, accountID)
}

// Reconcile is what every timer does: end the reply once its window has
// closed (the filters, if any, stay); otherwise check the server and, for a
// contacts-only reply that is still exactly ours and active, refresh the list.
// It never activates a script and never touches another one: drift is
// recorded, not repaired.
func (m *Manager) Reconcile(ctx context.Context, userID, accountID ulid.ULID) error {
	defer m.lock(accountID)()
	a, err := m.load(ctx, userID, accountID)
	if errors.Is(err, store.ErrAccountNotFound) {
		return nil // the account was deleted; the row went with it
	}
	if err != nil {
		return err
	}
	if !a.row.Enabled {
		return nil
	}
	now := m.now().UTC()
	next := a.row

	if a.row.To != nil && !now.Before(*a.row.To) {
		if serverfilter.Count(rules(a.filters, a.folders)) > 0 && !a.onLegacy() {
			return m.endReplyKeepFilters(ctx, userID, a, now)
		}
		// The window is over and no filter is left: take Mailroom's script down
		// (Remove leaves another active script alone and says so). Retried on
		// failure: the reply must not outlive its window.
		ap, err := m.apply(ctx, userID, a, nil, a.filters)
		if err != nil {
			m.recordError(ctx, userID, a, err)
			return err
		}
		script := scriptAfter(a, ap, now)
		next.Enabled, next.InstalledSHA256 = false, nil
		next.ContactsIncluded, next.ContactsTotal = nil, nil
		next = mirror(next, script)
		return m.save(ctx, userID, accountID, &next, &script, nil, nil)
	}

	next, script := m.inspect(ctx, userID, a)
	var jobs []time.Time
	if next.ServerState == string(StateActive) && a.row.ContactsOnly {
		refreshed, rscript, err := m.refresh(ctx, userID, a)
		if err != nil {
			next.ServerState, next.ServerDetail = string(StateError), sieve.Printable(err.Error())
			script.ServerState, script.ServerDetail = next.ServerState, next.ServerDetail
		} else {
			next, script = refreshed, rscript
		}
	}
	if a.row.ContactsOnly {
		at := now.Add(refreshInterval)
		if a.row.To == nil || at.Before(*a.row.To) {
			jobs = append(jobs, at)
		}
	}
	return m.save(ctx, userID, accountID, &next, &script, nil, jobs)
}

// endReplyKeepFilters ends the reply at the close of its window while filters
// remain. A TIMER NEVER ACTIVATES A SCRIPT (ADR-034 §4, ADR-057 §7), so this is
// not apply: Install would PUTSCRIPT and SETACTIVE, which would put filters live
// that the user saved while another script was in the way, or fail for ever
// against the user's own active script. Instead:
//
//   - ours is the active script and exactly what Mailroom installed: replace it
//     in place with the filters only (CHECKSCRIPT, PUTSCRIPT; nothing is
//     activated). A failure here is returned, so the job retries.
//   - anything else (another script active, ours missing, inactive or edited,
//     the filters not on the server): write nothing and record what was found.
//     The reply still stops on time, because the script carries its own
//     currentdate guard on the window's end (ADR-034 §5).
func (m *Manager) endReplyKeepFilters(ctx context.Context, userID ulid.ULID, a account, now time.Time) error {
	_, script := m.inspect(ctx, userID, a)
	if script.ServerState == string(StateError) {
		// The server could not be asked: retry rather than give up on taking
		// the reply out of the script (the guard already stops it replying).
		err := errors.New(script.ServerDetail)
		m.recordError(ctx, userID, a, err)
		return err
	}
	if script.ServerState == string(StateActive) {
		w, err := m.dial(ctx, userID, a.acct)
		if err != nil {
			m.recordError(ctx, userID, a, err)
			return err
		}
		built, err := m.build(ctx, userID, w, a, nil, rules(a.filters, a.folders))
		if err == nil && string(built.SHA256[:]) != string(a.script.InstalledSHA256) {
			if err = w.CheckScript(ctx, built.Script); err == nil {
				err = w.PutScript(ctx, ScriptName, built.Script)
			}
		}
		closeWriter(ctx, w)
		if err != nil {
			m.recordError(ctx, userID, a, err)
			return err
		}
		script.InstalledSHA256 = built.SHA256[:]
		script.ServerState, script.ServerDetail = string(StateActive), ""
	}
	next := a.row
	next.Enabled, next.InstalledSHA256 = false, nil
	next.ContactsIncluded, next.ContactsTotal = nil, nil
	next = mirror(next, script)
	return m.save(ctx, userID, a.acct.ID, &next, &script, nil, nil)
}

// refresh rebuilds a contacts-only script and replaces ours in place if the
// list changed. Called only while ours is active and unmodified.
func (m *Manager) refresh(ctx context.Context, userID ulid.ULID, a account) (store.OutOfOffice, store.ServerScript, error) {
	w, err := m.dial(ctx, userID, a.acct)
	if err != nil {
		return a.row, a.script, err
	}
	defer closeWriter(ctx, w)
	in := Input{Enabled: true, From: a.row.From, To: a.row.To, Subject: a.row.Subject, Body: a.row.Body,
		ReplyDays: a.row.ReplyDays, FromAddress: a.row.FromAddress, ContactsOnly: true}
	if a.onLegacy() {
		// Nothing has been written since the upgrade, and a timer does not
		// migrate (ADR-057 §1): the old script is refreshed in place, as it
		// always was, and stays the old script.
		built, err := m.build(ctx, userID, w, a, &in, nil)
		if err != nil {
			return a.row, a.script, err
		}
		next := a.row
		now := m.now().UTC()
		next.CheckedAt = &now
		next.ContactsIncluded, next.ContactsTotal = contactCounts(true, built)
		if string(built.SHA256[:]) == string(a.row.InstalledSHA256) {
			return next, a.script, nil
		}
		if err := w.CheckScript(ctx, built.Script); err != nil {
			return a.row, a.script, err
		}
		if err := w.PutScript(ctx, LegacyScriptName, built.Script); err != nil {
			return a.row, a.script, err
		}
		next.InstalledSHA256 = built.SHA256[:]
		return next, a.script, nil
	}
	for _, f := range a.filters {
		if f.Enabled && needsFolder(f, a.folders) {
			// A timer does not change which filters are live (ADR-057 §7): with a
			// filter whose folder went away, a rebuild would silently drop it from
			// the server. Leave the script as it is and say why; the next Save
			// settles it.
			next, script := a.row, a.script
			now := m.now().UTC()
			next.CheckedAt, script.CheckedAt = &now, &now
			detail := "The contacts list was not refreshed: a filter's folder was renamed or deleted. Open your mail server rules and save them to update both."
			next.ServerDetail, script.ServerDetail = detail, detail
			return next, script, nil
		}
	}
	built, err := m.build(ctx, userID, w, a, &in, rules(a.filters, a.folders))
	if err != nil {
		return a.row, a.script, err
	}
	next, script := a.row, a.script
	now := m.now().UTC()
	next.CheckedAt, script.CheckedAt = &now, &now
	script.ServerState, script.ServerDetail = string(StateActive), ""
	next.ServerState, next.ServerDetail = string(StateActive), ""
	next.ContactsIncluded, next.ContactsTotal = contactCounts(true, built)
	if string(built.SHA256[:]) == string(a.script.InstalledSHA256) {
		return next, script, nil
	}
	// Ours is the active script (inspect said so a moment ago): CHECKSCRIPT,
	// then PUTSCRIPT replaces it in place. Nothing is activated.
	if err := w.CheckScript(ctx, built.Script); err != nil {
		return a.row, a.script, err
	}
	if err := w.PutScript(ctx, ScriptName, built.Script); err != nil {
		return a.row, a.script, err
	}
	script.InstalledSHA256 = built.SHA256[:]
	return next, script, nil
}

func (m *Manager) recordError(ctx context.Context, userID ulid.ULID, a account, cause error) {
	now := m.now().UTC()
	row, script := a.row, a.script
	script.AccountID = a.acct.ID
	row.ServerState, row.ServerDetail, row.CheckedAt = string(StateError), sieve.Printable(cause.Error()), &now
	script.ServerState, script.ServerDetail, script.CheckedAt = row.ServerState, row.ServerDetail, &now
	if err := m.save(ctx, userID, a.acct.ID, &row, &script, nil, nil); err != nil {
		m.log.Warn("out of office: could not record a server error", "err", err)
	}
}
