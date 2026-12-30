-- SPDX-License-Identifier: AGPL-3.0-only
--
-- DISPOSABLE ADDRESSES (#17, ADR-084): the services a person connected to make them, and the
-- addresses Mailroom made. Not JMAP-synced objects, like webhooks: no change_log row. An
-- identity made for one is, and has its own.
--
-- An identity made for one that mail was sent from can't be deleted. revoked_at says that the
-- right to send ended for good, and the CHECK keeps anything from turning it on again.
--
-- EXPAND-ONLY (ADR-008): two new tables and a nullable column.

-- +goose Up
ALTER TABLE app.identities ADD COLUMN revoked_at timestamptz;
ALTER TABLE app.identities ADD CONSTRAINT identities_revoked_is_off CHECK (revoked_at IS NULL OR NOT enabled);

CREATE TABLE app.disposable_services (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  -- The mail account its addresses deliver to. Only it may send as one of them.
  account_id    app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  kind          text NOT NULL CHECK (kind IN ('simplelogin', 'addy', 'fastmail', 'migadu')),
  -- Where a self-hosted one is; '' is the hosted one.
  url           text NOT NULL DEFAULT '',
  username      text NOT NULL DEFAULT '',
  mailbox       text NOT NULL DEFAULT '',
  -- The API key, sealed for this row.
  key_ct        bytea NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX disposable_services_by_user ON app.disposable_services (user_id, created_at);
CREATE INDEX disposable_services_by_account ON app.disposable_services (account_id);
ALTER TABLE app.disposable_services ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.disposable_services FORCE ROW LEVEL SECURITY;
CREATE POLICY disposable_services_isolation ON app.disposable_services
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.disposable_addresses (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id    app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  -- NULL: an address of the person's own domain, which no service knows about.
  service_id    app.ulid REFERENCES app.disposable_services(id) ON DELETE CASCADE,
  -- What the service calls it; '' without one.
  service_ref   text NOT NULL DEFAULT '',
  address       citext NOT NULL,
  note          text NOT NULL DEFAULT '' CHECK (char_length(note) <= 100),
  -- New mail to one that is off goes to Trash, whatever the service does with it.
  enabled       boolean NOT NULL DEFAULT true,
  -- The identity made for it, when the service lets the account send as it.
  identity_id   app.ulid REFERENCES app.identities(id) ON DELETE SET NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, address)
);
CREATE INDEX disposable_addresses_by_service ON app.disposable_addresses (service_id) WHERE service_id IS NOT NULL;
CREATE INDEX disposable_addresses_by_account ON app.disposable_addresses (account_id);
CREATE INDEX disposable_addresses_by_identity ON app.disposable_addresses (identity_id) WHERE identity_id IS NOT NULL;
ALTER TABLE app.disposable_addresses ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.disposable_addresses FORCE ROW LEVEL SECURITY;
CREATE POLICY disposable_addresses_isolation ON app.disposable_addresses
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

GRANT SELECT, INSERT, UPDATE, DELETE ON app.disposable_services TO mailroom_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.disposable_addresses TO mailroom_app;

-- +goose Down
DROP TABLE app.disposable_addresses;
DROP TABLE app.disposable_services;
ALTER TABLE app.identities DROP COLUMN revoked_at;
