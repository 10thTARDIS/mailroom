-- SPDX-License-Identifier: AGPL-3.0-only
--
-- THE INCOMING READ-RECEIPT SETTING (#417). "Never" or "Ask me each time" used to
-- live in one browser's storage; it is now a per-user DeskPreferences setting, so
-- a choice made on one device holds on every device and app. The server does not
-- act on it: the clients read it to decide whether to show the receipt prompt.
-- Default 'never', the safe direction: a receipt is a tracking signal and is
-- never sent unless the user chose to be asked.
--
-- EXPAND-ONLY (ADR-008): one column with a constant default, no rewrite.

-- +goose Up
ALTER TABLE app.desk_preferences
  ADD COLUMN read_receipt_policy text NOT NULL DEFAULT 'never'
  CHECK (read_receipt_policy IN ('never', 'ask'));

-- +goose Down
ALTER TABLE app.desk_preferences DROP COLUMN IF EXISTS read_receipt_policy;
