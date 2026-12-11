// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"
)

// THE GMAIL SETUP STATE AND THE CENSUS-FIRST RESULT (#3, ADR-047 §8; migration
// 00108). Operational state on app.account_sync_status, like the send-blocked
// flag: Account/getHealth reads it on demand and a write appends no change_log
// row, because none of it is a JMAP-visible object.

// SetGmailSetup records which of Gmail's system mailboxes the server did not
// list on this pass (gmaillabel setup codes; empty = all visible). It is
// rewritten on every Gmail pass, so a code clears itself on the first pass
// that no longer finds it, and it reports whether the stored set CHANGED.
func (tx *UserTx) SetGmailSetup(ctx context.Context, accountID ulid.ULID, codes []string, at time.Time) (bool, error) {
	if codes == nil {
		codes = []string{}
	}
	tag, err := tx.tx.Exec(ctx, `
		INSERT INTO app.account_sync_status (account_id, user_id, gmail_setup, gmail_setup_at)
		VALUES ($2, $1, $3, $4)
		ON CONFLICT (account_id) DO UPDATE SET
			gmail_setup    = $3,
			gmail_setup_at = $4,
			updated_at     = now()
		 WHERE app.account_sync_status.gmail_setup IS DISTINCT FROM $3`,
		tx.userID.String(), accountID.String(), codes, at.UTC())
	if err != nil {
		return false, fmt.Errorf("store: set gmail setup: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// SetGmailCensus records the size report taken before a Gmail account's first
// import (any JSON-encodable value; the API decodes it).
func (tx *UserTx) SetGmailCensus(ctx context.Context, accountID ulid.ULID, report any, at time.Time) error {
	raw, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("store: encode gmail census: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.account_sync_status (account_id, user_id, gmail_census, gmail_census_at)
		VALUES ($2, $1, $3, $4)
		ON CONFLICT (account_id) DO UPDATE SET
			gmail_census    = $3,
			gmail_census_at = $4,
			updated_at      = now()`,
		tx.userID.String(), accountID.String(), raw, at.UTC()); err != nil {
		return fmt.Errorf("store: set gmail census: %w", err)
	}
	return nil
}

// GmailCensusTaken reports whether a census-first report was ever recorded
// for the account.
func (tx *UserTx) GmailCensusTaken(ctx context.Context, accountID ulid.ULID) (bool, error) {
	var taken bool
	if err := tx.tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM app.account_sync_status
		                WHERE user_id = $1 AND account_id = $2 AND gmail_census IS NOT NULL)`,
		tx.userID.String(), accountID.String()).Scan(&taken); err != nil {
		return false, fmt.Errorf("store: gmail census taken: %w", err)
	}
	return taken, nil
}
