-- SPDX-License-Identifier: AGPL-3.0-only
--
-- WHOSE A DELETED CARD WAS (#341, ADR-066 section 4), so that putting it back links
-- it to that contact again. By its email addresses alone, a card without one would
-- come back as a second contact.
--
-- EXPAND-ONLY (ADR-008): one nullable column. The table is empty before 2.3.

-- +goose Up
ALTER TABLE app.address_book_cards
  ADD COLUMN removed_from app.ulid REFERENCES app.contacts(id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE app.address_book_cards DROP COLUMN IF EXISTS removed_from;
