-- SPDX-License-Identifier: AGPL-3.0-only
--
-- "MARK AS READ WHEN ARCHIVING" (#393). A per-user DeskPreferences setting that
-- the clients' Archive verb reads: on, archiving also marks the message read.
-- Default ON, so existing users get the new behaviour on upgrade (a deliberate,
-- visible change; the release notes say so). The server's Email/set is
-- unchanged: the preference governs the client verb, not a move into Archive.
--
-- EXPAND-ONLY (ADR-008): one column with a constant default, no rewrite.

-- +goose Up
ALTER TABLE app.desk_preferences ADD COLUMN archive_marks_read boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE app.desk_preferences DROP COLUMN IF EXISTS archive_marks_read;
