-- SPDX-License-Identifier: AGPL-3.0-only
--
-- STUCK CHANGES CAN BE RETRIED OR DISMISSED (#216).
--
-- A writeback intent that gives up ('dead') is listed in the account health
-- panel as a stuck change and marks the account "Needs attention". Until now
-- nothing could take it out of that state, so a provider outage from months ago
-- warned for ever. The panel now offers Retry and Dismiss, and the panel needs
-- two facts the row did not record:
--
--   failed_at     when the intent gave up, so the panel can say "10 weeks ago".
--                 Rows that died before this migration have NULL and are read as
--                 COALESCE(failed_at, claimed_at, created_at): the last attempt
--                 (claimed_at) is the best the row ever knew.
--   discarded_at  when a person dismissed it, and
--   discarded_by  who decided: 'user' (the owner dismissed it from the panel) or
--                 'retry_check' (a retry found the change already done, for
--                 example a move whose target already holds the message, so it was
--                 resolved rather than re-queued). NULL on every other row,
--                 including the ledger rows an operator discards (ADR-028 A3),
--                 which are a different decision made through a different door.
--
-- 'discarded' itself already exists (migration 00099), is terminal and is never
-- claimed. dead_reason is kept on a dismissed row: it is the record of what
-- went wrong.
--
-- EXPAND-ONLY (ADR-008): three nullable columns and one CHECK over a NULLable
-- column, no backfill and no rewrite. No RLS change: the table's policy covers
-- the new columns.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE app.writeback_intents
  ADD COLUMN failed_at    timestamptz,
  ADD COLUMN discarded_at timestamptz,
  ADD COLUMN discarded_by text,
  ADD CONSTRAINT writeback_intents_discarded_by_known CHECK (
    discarded_by IS NULL OR discarded_by IN ('user', 'retry_check'));
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE app.writeback_intents
  DROP CONSTRAINT writeback_intents_discarded_by_known,
  DROP COLUMN discarded_by,
  DROP COLUMN discarded_at,
  DROP COLUMN failed_at;
-- +goose StatementEnd
