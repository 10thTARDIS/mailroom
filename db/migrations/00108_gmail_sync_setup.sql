-- SPDX-License-Identifier: AGPL-3.0-only
--
-- GMAIL SYNC GOES LIVE: SETUP STATE AND THE CENSUS-FIRST RESULT (#3, ADR-047 §8).
--
-- EXPAND-ONLY (ADR-008). Four columns appended to app.account_sync_status
-- (catalog-only: a constant default, the rest nullable).
--
-- gmail_setup / gmail_setup_at: which of Gmail's system mailboxes the server
-- did not list on the account's last Gmail pass, as stable codes
-- ('gmail_all_mail_hidden' blocks the sync, 'gmail_trash_hidden' and
-- 'gmail_spam_hidden' warn), and when that was checked. Rewritten every pass,
-- so a code clears itself once the person turns "Show in IMAP" on.
--
-- gmail_census / gmail_census_at: the size report taken BEFORE a newly enabled
-- Gmail account's first import downloads a byte (messages, bytes, days at the
-- daily budget, per mailbox), as JSON, and when. Account/getHealth shows it.
--
-- Like the rest of this table it is OPERATIONAL state, not a JMAP-visible
-- object: a write appends no change_log row.

-- +goose Up
ALTER TABLE app.account_sync_status ADD COLUMN gmail_setup text[] NOT NULL DEFAULT '{}';
ALTER TABLE app.account_sync_status ADD COLUMN gmail_setup_at timestamptz;
ALTER TABLE app.account_sync_status ADD COLUMN gmail_census jsonb;
ALTER TABLE app.account_sync_status ADD COLUMN gmail_census_at timestamptz;

-- +goose Down
ALTER TABLE app.account_sync_status DROP COLUMN gmail_census_at;
ALTER TABLE app.account_sync_status DROP COLUMN gmail_census;
ALTER TABLE app.account_sync_status DROP COLUMN gmail_setup_at;
ALTER TABLE app.account_sync_status DROP COLUMN gmail_setup;
