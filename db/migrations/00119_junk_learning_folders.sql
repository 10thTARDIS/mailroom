-- SPDX-License-Identifier: AGPL-3.0-only
--
-- JUNK FEEDBACK THROUGH LEARNING FOLDERS (#414). Some providers train their
-- junk filter only from folders the user names for it, never from a move or a
-- keyword. Two nullable pointers per account name those folders: the one a
-- message is COPIED into on Mark as junk, and the one on Not junk. The option is
-- on only when both are set. The server checks that each is a folder of this
-- account (and not Inbox, Junk or Trash); the foreign key only keeps the id
-- honest, and a folder that disappears clears its pointer, which turns the
-- option off.
--
-- EXPAND-ONLY (ADR-008): two nullable columns, no rewrite, no backfill. Both are
-- columns on app.accounts, which already has FORCE ROW LEVEL SECURITY and the
-- user_id isolation policy, so no new policy is needed.
--
-- NUMBERED 00119 because 00118 (the Inbox language setting) merges first.

-- +goose Up
ALTER TABLE app.accounts
  ADD COLUMN learn_junk_mailbox_id app.ulid REFERENCES app.mailboxes(id) ON DELETE SET NULL,
  ADD COLUMN learn_not_junk_mailbox_id app.ulid REFERENCES app.mailboxes(id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE app.accounts
  DROP COLUMN IF EXISTS learn_junk_mailbox_id,
  DROP COLUMN IF EXISTS learn_not_junk_mailbox_id;
