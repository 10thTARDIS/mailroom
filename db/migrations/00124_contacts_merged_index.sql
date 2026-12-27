-- SPDX-License-Identifier: AGPL-3.0-only
--
-- MERGED CONTACTS OF A CONTACT (#338): Contact/get lists the contacts merged
-- into each one it returns that brought no address, and it runs on every
-- autocomplete keystroke. Merged contacts are few among thousands.
--
-- EXPAND-ONLY (ADR-008): one new partial index.

-- +goose Up
CREATE INDEX contacts_user_merged ON app.contacts (user_id, merged_into) WHERE merged_into IS NOT NULL;

-- +goose Down
DROP INDEX app.contacts_user_merged;
