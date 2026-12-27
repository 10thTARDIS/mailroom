-- SPDX-License-Identifier: AGPL-3.0-only
--
-- THE USER'S KEYBOARD SHORTCUTS (#368): the keys they changed, and whether
-- single-character shortcuts are on at all (WCAG 2.1.4). It is a payload the
-- clients read whole, never queried by its parts, hence JSONB:
--
--   {"singleKey": true, "keys": {"mail.archive": "y", "mail.mute": null}}
--
-- `keys` holds only what differs from the defaults; null means "no key". The API
-- validates it fully. This CHECK is the backstop for the shape and the size.
--
-- EXPAND-ONLY (ADR-008): one column with a constant default, no rewrite.

-- +goose Up
ALTER TABLE app.desk_preferences
  ADD COLUMN shortcuts jsonb NOT NULL DEFAULT '{"singleKey": true, "keys": {}}'
  CHECK (jsonb_typeof(shortcuts) = 'object'
    AND jsonb_typeof(shortcuts->'singleKey') IS NOT DISTINCT FROM 'boolean'
    AND jsonb_typeof(shortcuts->'keys') IS NOT DISTINCT FROM 'object'
    AND octet_length(shortcuts::text) <= 8192);

-- +goose Down
ALTER TABLE app.desk_preferences DROP COLUMN IF EXISTS shortcuts;
