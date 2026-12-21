// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// BUNDLE MEMBERSHIP (ADR-065 sections 1 and 2, migration 00116).
//
// A bundle is an ordinary area whose Presentation is AreaPresentationBundle.
// Its members are the senders and lists whose mail it holds, keyed the way the
// clean-up assistant ranks senders: the normalized LIST key when the mail has
// one, else the lower-cased From ADDRESS. A key belongs to at most one bundle
// per user (area_members_once).
//
// A MEMBER IS PART OF THE OWNING AREA, exactly as an area_feeds row is: no
// object type of its own, and every real change to the member set folds into
// the ONE Area change row UpdateArea / CreateArea already appends. Nothing here
// appends a change row itself, so there is no path that changes members without
// going through that single, same-transaction append.

// Presentation values (ADR-065 section 1).
const (
	AreaPresentationList   = "list"
	AreaPresentationBundle = "bundle"
)

// AreaMemberKind says what an AreaMember key is.
type AreaMemberKind string

// The member kinds. They are the area_members_kind CHECK, in Go.
const (
	// AreaMemberList is the normalized list key (NormalizeListKey).
	AreaMemberList AreaMemberKind = "list"
	// AreaMemberAddress is a lower-cased From address.
	AreaMemberAddress AreaMemberKind = "address"
)

// areaMaxMembers bounds one bundle's member set per write, so a single Area
// object stays a size a client can hold and a replace-all can be diffed in one
// round trip. The key length bound (320) is the area_members_key CHECK.
const (
	areaMaxMembers   = 2000
	areaMemberMaxLen = 320
)

// AreaMember is one member of a bundle.
type AreaMember struct {
	Kind AreaMemberKind
	Key  string
}

var (
	// ErrAreaPresentationInvalid is returned for a presentation that is neither
	// "list" nor "bundle".
	ErrAreaPresentationInvalid = errors.New("store: presentation must be \"list\" or \"bundle\"")
	// ErrAreaMemberInvalid is returned for a member whose kind is unknown or
	// whose key is empty, too long, not an address (kind address), or contains
	// whitespace or control characters; or for too many members.
	ErrAreaMemberInvalid = errors.New("store: invalid bundle member")
	// ErrAreaMemberTaken is returned when a key already belongs to a DIFFERENT
	// bundle of the same user.
	ErrAreaMemberTaken = errors.New("store: member already belongs to another bundle")
	// ErrAreaMembersNeedBundle is returned when members are set on an area whose
	// presentation is not "bundle".
	ErrAreaMembersNeedBundle = errors.New("store: members are only allowed on a bundle")
	// ErrAreaBundleHasMembers is returned when a bundle that still holds members
	// would become a list, which holds none.
	ErrAreaBundleHasMembers = errors.New("store: a bundle that holds members cannot become a list; remove its members first")
)

func validateAreaPresentation(p string) error {
	if p != AreaPresentationList && p != AreaPresentationBundle {
		return fmt.Errorf("%w: %q", ErrAreaPresentationInvalid, p)
	}
	return nil
}

// NormalizeListKey is senderKeySQL(SenderByList) in Go: the id inside the LAST
// <...> when there is one, else the raw value; trimmed; lower-cased; '@' as '.';
// '<', '>', '*', spaces and outer dots trimmed. An empty result is no list. A
// drift test (CI) compares it with the SQL on the same inputs.
func NormalizeListKey(raw string) string {
	v := raw
	if i := strings.LastIndexByte(v, '<'); i >= 0 {
		if j := strings.IndexByte(v[i+1:], '>'); j >= 0 {
			v = v[i+1 : i+1+j]
		}
	}
	v = strings.ToLower(strings.Trim(v, " "))
	v = strings.ReplaceAll(v, "@", ".")
	return strings.Trim(v, ".<>* ")
}

// NormalizeAreaMember validates one member and returns it in stored form: an
// address is trimmed and lower-cased (and must look like one); a list key goes
// through NormalizeListKey.
func NormalizeAreaMember(m AreaMember) (AreaMember, error) {
	var key string
	switch m.Kind {
	case AreaMemberAddress:
		key = strings.ToLower(strings.TrimSpace(m.Key))
		at := strings.IndexByte(key, '@')
		if at <= 0 || at == len(key)-1 || strings.Count(key, "@") != 1 {
			return AreaMember{}, fmt.Errorf("%w: %q is not an address", ErrAreaMemberInvalid, m.Key)
		}
	case AreaMemberList:
		key = NormalizeListKey(m.Key)
	default:
		return AreaMember{}, fmt.Errorf("%w: kind must be \"list\" or \"address\", got %q", ErrAreaMemberInvalid, m.Kind)
	}
	if key == "" {
		return AreaMember{}, fmt.Errorf("%w: the %s key is empty", ErrAreaMemberInvalid, m.Kind)
	}
	if utf8.RuneCountInString(key) > areaMemberMaxLen || len(key) > areaMemberMaxLen {
		return AreaMember{}, fmt.Errorf("%w: a key is at most %d characters", ErrAreaMemberInvalid, areaMemberMaxLen)
	}
	for _, r := range key {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return AreaMember{}, fmt.Errorf("%w: a key has no spaces or control characters", ErrAreaMemberInvalid)
		}
	}
	return AreaMember{Kind: m.Kind, Key: key}, nil
}

// normalizeAreaMembers normalizes, dedupes and orders a member set.
func normalizeAreaMembers(in []AreaMember) ([]AreaMember, error) {
	if len(in) > areaMaxMembers {
		return nil, fmt.Errorf("%w: at most %d members", ErrAreaMemberInvalid, areaMaxMembers)
	}
	seen := make(map[AreaMember]bool, len(in))
	out := make([]AreaMember, 0, len(in))
	for _, m := range in {
		n, err := NormalizeAreaMember(m)
		if err != nil {
			return nil, err
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Key < out[j].Key
	})
	return out, nil
}

// replaceAreaMembers makes areaID's member set exactly desired (already
// normalized), reporting whether anything changed. Every statement runs against
// exec, the caller's open SAVEPOINT, so the caller can roll the WHOLE mutation
// back on a conflict. It appends NO change row: the caller does, once, for the
// whole Area mutation.
//
// An insert that hits area_members_once is a key some bundle already holds. It
// is never this area's own (those are skipped as already present), so it is
// ErrAreaMemberTaken. ON CONFLICT DO NOTHING keeps the transaction usable so the
// owner can be read for the message.
func (tx *UserTx) replaceAreaMembers(ctx context.Context, exec pgx.Tx, areaID ulid.ULID, desired []AreaMember) (changed bool, err error) {
	rows, err := exec.Query(ctx,
		`SELECT key_kind, key FROM app.area_members WHERE user_id = $1 AND area_id = $2`,
		tx.userID.String(), areaID.String())
	if err != nil {
		return false, fmt.Errorf("store: read area members: %w", err)
	}
	have := map[AreaMember]bool{}
	for rows.Next() {
		var k, key string
		if err := rows.Scan(&k, &key); err != nil {
			rows.Close()
			return false, fmt.Errorf("store: scan area member: %w", err)
		}
		have[AreaMember{Kind: AreaMemberKind(k), Key: key}] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("store: read area members: %w", err)
	}

	want := make(map[AreaMember]bool, len(desired))
	for _, m := range desired {
		want[m] = true
	}
	for m := range have {
		if want[m] {
			continue
		}
		if _, err := exec.Exec(ctx, `
			DELETE FROM app.area_members
			 WHERE user_id = $1 AND area_id = $2 AND key_kind = $3 AND key = $4`,
			tx.userID.String(), areaID.String(), string(m.Kind), m.Key); err != nil {
			return false, fmt.Errorf("store: remove area member: %w", err)
		}
		changed = true
	}
	for _, m := range desired {
		if have[m] {
			continue
		}
		tag, err := exec.Exec(ctx, `
			INSERT INTO app.area_members (user_id, area_id, key_kind, key)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT DO NOTHING`,
			tx.userID.String(), areaID.String(), string(m.Kind), m.Key)
		if err != nil {
			return changed, fmt.Errorf("store: add area member: %w", err)
		}
		if tag.RowsAffected() == 0 {
			var owner string
			if oerr := exec.QueryRow(ctx, `
				SELECT a.name FROM app.area_members m
				  JOIN app.areas a ON a.user_id = m.user_id AND a.id = m.area_id
				 WHERE m.user_id = $1 AND m.key_kind = $2 AND m.key = $3`,
				tx.userID.String(), string(m.Kind), m.Key).Scan(&owner); oerr != nil {
				return changed, fmt.Errorf("store: find area member owner: %w", oerr)
			}
			return changed, fmt.Errorf("%w: %s %q is already in %q", ErrAreaMemberTaken, m.Kind, m.Key, owner)
		}
		changed = true
	}
	return changed, nil
}
