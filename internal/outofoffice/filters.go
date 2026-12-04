// SPDX-License-Identifier: AGPL-3.0-only

package outofoffice

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/serverfilter"
	"mailroom/internal/store"
)

// FilterView is one filter as the API shows it.
type FilterView struct {
	serverfilter.Filter
	// NeedsFolder: the folder this filter moves mail to was deleted or renamed
	// after the filter was saved. The filter is kept, and NOT put in the script
	// until it is saved again with a folder (ADR-057 §9).
	NeedsFolder bool
}

// FiltersView is one account's server filters as the API shows them.
type FiltersView struct {
	AccountID   ulid.ULID
	AccountName string
	// Stored is false until the first save.
	Stored bool
	// Supported is false when the provider has no ManageSieve service.
	Supported   bool
	Unsupported string
	Filters     []FilterView
	// ServerState is what the last look at the server found: off, active,
	// displaced, missing, modified, error, or not_on_server (the list is saved
	// in Mailroom but the server refused it because another script is active).
	ServerState  string
	ServerDetail string
	CheckedAt    *time.Time
	// LegacyKept: the old "mailroom-vacation" script was edited outside
	// Mailroom, so it was left on the server, inactive.
	LegacyKept bool
	// Script is the Sieve the filters render to, read-only, for Settings to
	// show. It holds the filters only; the reply, if any, goes before them.
	Script string
}

func (m *Manager) filtersView(a account) FiltersView {
	_, ok, why := m.endpoint(a.acct.ProviderProfile, a.acct.IMAPHost)
	v := FiltersView{
		AccountID: a.acct.ID, AccountName: a.acct.Name, Stored: a.script.Stored || len(a.filters) > 0,
		Supported: ok, Unsupported: why,
		ServerState: a.script.ServerState, ServerDetail: a.script.ServerDetail, CheckedAt: a.script.CheckedAt,
		LegacyKept: a.script.LegacyKept,
		Filters:    []FilterView{},
	}
	if v.ServerState == "" {
		v.ServerState = string(StateOff)
	}
	for _, f := range a.filters {
		v.Filters = append(v.Filters, FilterView{Filter: f, NeedsFolder: needsFolder(f, a.folders)})
	}
	if b, err := BuildScript(ScriptInput{Filters: rules(a.filters, a.folders)}, 0); err == nil {
		v.Script = b.Script
	}
	return v
}

// ListFilters returns every account's filters, stored or empty.
func (m *Manager) ListFilters(ctx context.Context, userID ulid.ULID) ([]FiltersView, error) {
	var (
		accts   []store.Account
		all     map[ulid.ULID][]serverfilter.Filter
		scripts []store.ServerScript
		folders = map[ulid.ULID]map[ulid.ULID]string{}
	)
	if err := m.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		if accts, e = tx.ListAccounts(ctx); e != nil {
			return e
		}
		if all, e = tx.ListAllServerFilters(ctx); e != nil {
			return e
		}
		if scripts, e = tx.ListServerScripts(ctx); e != nil {
			return e
		}
		for _, ac := range accts {
			if folders[ac.ID], e = tx.AccountMailboxNames(ctx, ac.ID); e != nil {
				return e
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	scriptOf := map[ulid.ULID]store.ServerScript{}
	for _, sc := range scripts {
		scriptOf[sc.AccountID] = sc
	}
	out := make([]FiltersView, 0, len(accts))
	for _, ac := range accts {
		out = append(out, m.filtersView(account{acct: ac, script: scriptOf[ac.ID], filters: all[ac.ID], folders: folders[ac.ID]}))
	}
	return out, nil
}

// GetFilters returns one account's filters.
func (m *Manager) GetFilters(ctx context.Context, userID, accountID ulid.ULID) (FiltersView, error) {
	a, err := m.load(ctx, userID, accountID)
	if err != nil {
		return FiltersView{}, err
	}
	return m.filtersView(a), nil
}

// CheckFilters asks the server what it holds now and records it.
func (m *Manager) CheckFilters(ctx context.Context, userID, accountID ulid.ULID) (FiltersView, error) {
	defer m.lock(accountID)()
	a, err := m.load(ctx, userID, accountID)
	if err != nil {
		return FiltersView{}, err
	}
	if err := m.recheck(ctx, userID, &a); err != nil {
		return FiltersView{}, err
	}
	return m.filtersView(a), nil
}

// prepareFilters validates a submitted list and fills what the server owns: ids
// (a submitted id is kept only if it is one of THIS account's stored filters,
// so a client cannot collide with another account's filter) and each move
// target's server folder name. A folder that no longer exists is refused for a
// new or changed target; an unchanged target of a stored filter is kept and
// the filter stays "needs a folder" (so one deleted folder does not stop the
// rest of the list from being saved).
func prepareFilters(a account, in []serverfilter.Filter) ([]serverfilter.Filter, error) {
	stored := map[ulid.ULID]serverfilter.Filter{}
	for _, f := range a.filters {
		stored[f.ID] = f
	}
	used := map[ulid.ULID]bool{}
	out := make([]serverfilter.Filter, 0, len(in))
	for i, f := range in {
		prev, known := stored[f.ID]
		if !known || used[f.ID] {
			f.ID, prev, known = store.NewULID(), serverfilter.Filter{}, false
		}
		used[f.ID] = true
		f.Name = strings.TrimSpace(f.Name)
		f.Conditions = append([]serverfilter.Condition(nil), f.Conditions...)
		f.Actions = append([]serverfilter.Action(nil), f.Actions...)
		for j, act := range f.Actions {
			if act.Kind != serverfilter.ActionMove {
				f.Actions[j].FolderName = ""
				continue
			}
			if name, ok := a.folders[act.MailboxID]; ok {
				f.Actions[j].FolderName = name
				continue
			}
			keep := false
			if known {
				for _, pa := range prev.Actions {
					if pa.Kind == serverfilter.ActionMove && pa.MailboxID == act.MailboxID {
						f.Actions[j].FolderName, keep = pa.FolderName, true
					}
				}
			}
			if !keep {
				return nil, fmt.Errorf("%w: filter %d: the folder it moves mail to does not exist in this account",
					serverfilter.ErrInvalid, i+1)
			}
		}
		out = append(out, f)
	}
	if err := serverfilter.ValidateList(out); err != nil {
		return nil, err
	}
	return out, nil
}

// activeReply is the reply as it should be in the script right now: on, and its
// window not over. nil means no reply block.
func (a account) activeReply(now time.Time) *Input {
	r := a.row
	if !r.Enabled || (r.To != nil && !now.Before(*r.To)) {
		return nil
	}
	return &Input{Enabled: true, From: r.From, To: r.To, Subject: r.Subject, Body: r.Body,
		ReplyDays: r.ReplyDays, FromAddress: r.FromAddress, ContactsOnly: r.ContactsOnly}
}

// SetFilters saves an account's whole filter list. The server is written FIRST
// and the list saved only if the server accepted it (nothing unreachable,
// invalid, too large or unsupported is ever half-saved), with ONE exception:
// when another script is active, the server is not touched, the list IS saved
// and marked not_on_server, and the refusal's sentence is in the returned
// view's ServerDetail (ADR-057 §5) so nothing the user typed is lost.
func (m *Manager) SetFilters(ctx context.Context, userID, accountID ulid.ULID, in []serverfilter.Filter) (FiltersView, error) {
	defer m.lock(accountID)()
	a, err := m.load(ctx, userID, accountID)
	if err != nil {
		return FiltersView{}, err
	}
	filters, err := prepareFilters(a, in)
	if err != nil {
		return FiltersView{}, err
	}
	now := m.now().UTC()
	reply := a.activeReply(now)

	ap, err := m.apply(ctx, userID, a, reply, filters)
	var foreign *ForeignActiveError
	var script store.ServerScript
	scriptp := &script
	switch {
	case errors.As(err, &foreign):
		script = a.script
		script.AccountID = a.acct.ID
		script.ServerState, script.ServerDetail, script.CheckedAt = string(StateNotOnServer), foreign.Error(), &now
	case err != nil:
		return FiltersView{}, err
	default:
		script = scriptAfter(a, ap, now)
		if !ap.contacted {
			scriptp = nil
			if len(filters) == 0 && reply == nil && a.script.ServerState == string(StateNotOnServer) {
				// Nothing was ever put on the server and now there is nothing to
				// put: the old refusal no longer describes anything.
				script = a.script
				script.AccountID = a.acct.ID
				script.ServerState, script.ServerDetail, script.CheckedAt = string(StateOff), "", &now
				scriptp = &script
			}
		}
	}
	var rowp *store.OutOfOffice
	if a.row.Stored && scriptp != nil {
		row := a.row
		if ap.contacted {
			row.InstalledSHA256 = nil
			if ap.installed {
				row.ContactsIncluded, row.ContactsTotal = contactCounts(row.ContactsOnly, ap.built)
			}
		}
		row = mirror(row, script)
		rowp = &row
	}
	if err := m.save(ctx, userID, accountID, rowp, scriptp, &filters, nil); err != nil {
		return FiltersView{}, err
	}
	a.filters = filters
	if scriptp != nil {
		a.script = script
		a.script.Stored = true
	}
	if rowp != nil {
		a.row = *rowp
		a.row.Stored = true
	}
	return m.filtersView(a), nil
}
