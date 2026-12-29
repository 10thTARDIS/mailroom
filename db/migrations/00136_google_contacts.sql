-- SPDX-License-Identifier: AGPL-3.0-only
--
-- GOOGLE CONTACTS (#344, ADR-081). An address book account can sign in with a mail
-- account's Google sign-in instead of a password.
--
-- app.address_book_accounts.mail_account_id: that mail account. NULL for one with a
-- password, and once the mail account is deleted: the contacts stay, and the address book
-- can't sign in any more.
-- app.oauth_flows.contacts: the person was asked for their contacts, so coming back
-- without them is a refusal.
--
-- EXPAND-ONLY (ADR-008): a nullable column, and one with a constant default.

-- +goose Up
ALTER TABLE app.address_book_accounts
  ADD COLUMN mail_account_id app.ulid REFERENCES app.accounts(id) ON DELETE SET NULL;
CREATE INDEX address_book_accounts_by_mail_account ON app.address_book_accounts (mail_account_id) WHERE mail_account_id IS NOT NULL;
ALTER TABLE app.oauth_flows
  ADD COLUMN contacts boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE app.oauth_flows DROP COLUMN contacts;
ALTER TABLE app.address_book_accounts DROP COLUMN mail_account_id;
