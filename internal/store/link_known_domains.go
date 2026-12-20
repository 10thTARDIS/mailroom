// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
)

// LinkKnownDomains is the set of domains a link may be judged a lookalike of
// (ADR-063, #317; the rule #320 settles for senders): the domains the user
// OWNS, the domains they have WRITTEN TO, and the domains of contacts they have
// SAVED. It is never "every domain that sent me mail": receiving from a domain
// makes it known, so the lookalike that mailed you would be known itself.
//
//   - own: enabled identities (ownDomainsSQL, shared with SenderDomainsFor);
//   - written to: contact_addresses.outbound_count > 0, which ingest bumps when
//     a message from one of the user's identities names the address;
//   - saved: addresses of contacts with saved_at set that are not merged away.
//
// One read, domains lowercased, de-duplicated by the UNION. Order is not
// meaningful; linkcheck.NewKnown is order-independent.
func (tx *UserTx) LinkKnownDomains(ctx context.Context) ([]string, error) {
	rows, err := tx.tx.Query(ctx, ownDomainsSQL+`
		UNION
		SELECT 'written', lower(split_part(ca.address::text, '@', 2))
		  FROM app.contact_addresses ca
		 WHERE ca.user_id = $1 AND ca.outbound_count > 0
		UNION
		SELECT 'saved', lower(split_part(ca.address::text, '@', 2))
		  FROM app.contact_addresses ca
		  JOIN app.contacts c ON c.user_id = ca.user_id AND c.id = ca.contact_id
		 WHERE ca.user_id = $1 AND c.saved_at IS NOT NULL AND c.merged_into IS NULL`,
		tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: link known domains: %w", err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	var out []string
	for rows.Next() {
		var kind, domain string
		if err := rows.Scan(&kind, &domain); err != nil {
			return nil, fmt.Errorf("store: link known domain row: %w", err)
		}
		if domain != "" && !seen[domain] {
			seen[domain] = true
			out = append(out, domain)
		}
	}
	return out, rows.Err()
}
