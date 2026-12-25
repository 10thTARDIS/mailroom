// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"sort"
)

// The domain sets behind the sender warnings (#397, spec §11).
//
// Two questions, and they are genuinely different:
//
//   - **Which domains are MINE?** A stranger claiming one of them, from
//     outside, without authenticating, is spoofing the user to themselves.
//   - **Which domains do I correspond with?** A domain that RENDERS like one of
//     those, and is not it, is imitating a relationship the user has.
//
// ⚠ "KNOWN" IS #320's DEFINITION, THE SAME ONE LINKS USE (LinkKnownDomains):
// the user's own domains, domains they have WRITTEN TO, and domains of contacts
// they have SAVED. It is NOT "every domain that sent me mail": every inbound
// From becomes a contact on arrival, so that definition contains the very
// lookalike that mailed the user, and the warning gets pointed at the wrong
// party (#411).

// SenderDomains is the user's own domains and the domains they know.
type SenderDomains struct {
	// Own comes from app.identities: a fixed identity's domain, and a
	// domain_wildcard's whole domain.
	Own []string
	// Known is LinkKnownDomains less the own domains: written to or saved,
	// never merely "sent me mail". Sorted, so a caller's output is stable.
	Known []string
}

// ownDomainsSQL is THE definition of "the user's own domains": a fixed
// identity's domain and a domain_wildcard's whole domain, enabled identities
// only, for user $1. Shared by SenderDomainsFor (the selfSpoof warning) and
// ownIdentityDomains (learned placement's domain-fallback block, #714), so the
// two cannot disagree about which domains are the user's.
const ownDomainsSQL = `
		SELECT 'own' AS kind, lower(domain) AS domain
		  FROM app.identities
		 WHERE user_id = $1 AND enabled AND domain IS NOT NULL
		UNION
		SELECT 'own', lower(split_part(address::text, '@', 2))
		  FROM app.identities
		 WHERE user_id = $1 AND enabled AND address IS NOT NULL`

// ownIdentityDomains returns ownDomainsSQL's set.
func (tx *UserTx) ownIdentityDomains(ctx context.Context) (map[string]bool, error) {
	rows, err := tx.tx.Query(ctx, ownDomainsSQL, tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: own domains: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var kind, domain string
		if err := rows.Scan(&kind, &domain); err != nil {
			return nil, fmt.Errorf("store: own domain row: %w", err)
		}
		if domain != "" {
			out[domain] = true
		}
	}
	return out, rows.Err()
}

// SenderDomainsFor reads both sets. The known set is LinkKnownDomains itself
// (one definition for links and senders, #320), so the two cannot drift.
func (tx *UserTx) SenderDomainsFor(ctx context.Context) (SenderDomains, error) {
	var out SenderDomains
	own, err := tx.ownIdentityDomains(ctx)
	if err != nil {
		return out, err
	}
	known, err := tx.LinkKnownDomains(ctx)
	if err != nil {
		return out, err
	}
	for d := range own {
		out.Own = append(out.Own, d)
	}
	for _, d := range known {
		if !own[d] {
			out.Known = append(out.Known, d)
		}
	}
	sort.Strings(out.Own)
	sort.Strings(out.Known)
	return out, nil
}
