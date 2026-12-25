-- SPDX-License-Identifier: AGPL-3.0-only
--
-- ADDRESS BOOK ACCOUNTS ARE JMAP-VISIBLE (#339, ADR-066): a user connects,
-- renames and disconnects them through AddressBookAccount/*, so their changes
-- need a type of their own in the change log. 'AddressBook' (00122) is one
-- collection in such an account.
--
-- EXPAND-ONLY (ADR-008): one new object type.

-- +goose Up
ALTER TYPE app.object_type ADD VALUE IF NOT EXISTS 'AddressBookAccount';

-- +goose Down
-- An enum value cannot be dropped; an unused one is harmless.
SELECT 1;
