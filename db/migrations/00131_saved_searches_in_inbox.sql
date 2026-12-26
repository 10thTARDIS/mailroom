-- SPDX-License-Identifier: AGPL-3.0-only
--
-- SAVED SEARCHES IN THE INBOX (#361, ADR-069): whether a saved search is a block above
-- the Inbox list, where among the others, and whether it is folded to its heading.
--
-- inbox_position is a fraction on purpose: a block moves between two others by taking a
-- number between theirs, so a move changes one row and not every row after it.
--
-- EXPAND-ONLY (ADR-008): three columns with constant defaults.

-- +goose Up
ALTER TABLE app.saved_searches
  ADD COLUMN in_inbox        boolean NOT NULL DEFAULT false,
  ADD COLUMN inbox_position  double precision NOT NULL DEFAULT 0
    CONSTRAINT saved_searches_inbox_position_bounded CHECK (inbox_position BETWEEN -1e6 AND 1e6),
  ADD COLUMN inbox_collapsed boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE app.saved_searches
  DROP COLUMN in_inbox,
  DROP COLUMN inbox_position,
  DROP COLUMN inbox_collapsed;
