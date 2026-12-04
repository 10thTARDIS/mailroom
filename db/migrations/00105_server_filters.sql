-- SPDX-License-Identifier: AGPL-3.0-only
--
-- SERVER-SIDE FILTERS (#29, ADR-057): a structured list per mail account that
-- Mailroom compiles into the one Sieve script "mailroom", which it shares with
-- the out-of-office reply (internal/outofoffice, internal/serverfilter).
-- EXPAND-ONLY (ADR-008): four new tables and one new change-log object type;
-- nothing existing is touched and nothing is backfilled (an account with no
-- rows has no filters).
--
-- JMAP-visible as 'ServerFilters', ONE object per mail account whose id is the
-- ACCOUNT id (like 'OutOfOffice'), so every change to the list or to the
-- script's recorded state appends a change_log row in the same transaction.
-- ADR-057 §9 originally said "no change_log row"; it was amended: the API
-- exposes the list as an object with a change state, and the load-bearing
-- invariant covers every JMAP-visible object.
--
--   server_filters            one row per filter, in evaluation order
--                             (position). enabled is the user's switch;
--                             match_all is "all of" (true) or "any of".
--                             name is shown in Settings and NEVER rendered
--                             into the script.
--   server_filter_conditions  1..10 rows per filter. field is what is looked
--                             at; header_name is set only for field 'header'.
--   server_filter_actions     1..n rows per filter: move (mailbox_id and the
--                             server's folder_name as of the save), mark_read,
--                             flag, stop. There is deliberately no discard,
--                             reject or redirect kind (ADR-057 §3).
--                             mailbox_id has NO foreign key: a deleted folder
--                             must leave the filter in place, reported as
--                             "needs a folder", not delete the filter.
--   server_script             per account, the state of the one script as
--                             Mailroom last saw it: installed_sha256 is the
--                             SHA-256 of the exact script stored (drift is a
--                             comparison with it), legacy_sha256 the SHA-256
--                             of the old "mailroom-vacation" script until it is
--                             deleted (ADR-057 §1), legacy_kept that an edited
--                             old script was left in place, and server_state /
--                             server_detail / checked_at the last look.
--
-- Every key leads with user_id (RLS appends that predicate to every plan).

-- +goose Up

ALTER TYPE app.object_type ADD VALUE IF NOT EXISTS 'ServerFilters';

-- +goose StatementBegin
CREATE TABLE app.server_filters (
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  id         app.ulid NOT NULL,
  account_id app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  position   int NOT NULL CHECK (position >= 0),
  name       text NOT NULL DEFAULT '' CHECK (length(name) <= 400),
  enabled    boolean NOT NULL DEFAULT true,
  match_all  boolean NOT NULL DEFAULT true,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, id)
);
-- +goose StatementEnd
CREATE INDEX server_filters_by_account ON app.server_filters (user_id, account_id, position);

-- +goose StatementBegin
CREATE TABLE app.server_filter_conditions (
  user_id     app.ulid NOT NULL,
  filter_id   app.ulid NOT NULL,
  position    int NOT NULL CHECK (position >= 0 AND position < 10),
  field       text NOT NULL CHECK (field IN ('from', 'to_cc', 'subject', 'list_id', 'header')),
  header_name text NOT NULL DEFAULT '',
  op          text NOT NULL CHECK (op IN ('contains', 'is', 'ends_with')),
  value       text NOT NULL CHECK (length(value) BETWEEN 1 AND 2000),
  PRIMARY KEY (user_id, filter_id, position),
  FOREIGN KEY (user_id, filter_id) REFERENCES app.server_filters (user_id, id) ON DELETE CASCADE,
  CONSTRAINT server_filter_conditions_header CHECK ((field = 'header') = (header_name <> ''))
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE app.server_filter_actions (
  user_id     app.ulid NOT NULL,
  filter_id   app.ulid NOT NULL,
  position    int NOT NULL CHECK (position >= 0 AND position < 8),
  kind        text NOT NULL CHECK (kind IN ('move', 'mark_read', 'flag', 'stop')),
  mailbox_id  app.ulid,
  folder_name text NOT NULL DEFAULT '',
  PRIMARY KEY (user_id, filter_id, position),
  FOREIGN KEY (user_id, filter_id) REFERENCES app.server_filters (user_id, id) ON DELETE CASCADE,
  CONSTRAINT server_filter_actions_folder CHECK ((kind = 'move') = (mailbox_id IS NOT NULL))
);
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TABLE app.server_script (
  user_id          app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id       app.ulid NOT NULL UNIQUE REFERENCES app.accounts(id) ON DELETE CASCADE,
  installed_sha256 bytea CHECK (installed_sha256 IS NULL OR length(installed_sha256) = 32),
  legacy_sha256    bytea CHECK (legacy_sha256 IS NULL OR length(legacy_sha256) = 32),
  legacy_kept      boolean NOT NULL DEFAULT false,
  server_state     text NOT NULL DEFAULT 'off'
                   CHECK (server_state IN ('off', 'active', 'displaced', 'missing', 'modified', 'error', 'not_on_server')),
  server_detail    text NOT NULL DEFAULT '',
  checked_at       timestamptz,
  updated_at       timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, account_id)
);
-- +goose StatementEnd

ALTER TABLE app.server_filters ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.server_filters FORCE ROW LEVEL SECURITY;
CREATE POLICY server_filters_isolation ON app.server_filters
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

ALTER TABLE app.server_filter_conditions ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.server_filter_conditions FORCE ROW LEVEL SECURITY;
CREATE POLICY server_filter_conditions_isolation ON app.server_filter_conditions
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

ALTER TABLE app.server_filter_actions ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.server_filter_actions FORCE ROW LEVEL SECURITY;
CREATE POLICY server_filter_actions_isolation ON app.server_filter_actions
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

ALTER TABLE app.server_script ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.server_script FORCE ROW LEVEL SECURITY;
CREATE POLICY server_script_isolation ON app.server_script
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

GRANT SELECT, INSERT, UPDATE, DELETE ON
  app.server_filters, app.server_filter_conditions, app.server_filter_actions, app.server_script
TO mailroom_app;

-- +goose Down
DROP TABLE IF EXISTS app.server_script;
DROP TABLE IF EXISTS app.server_filter_actions;
DROP TABLE IF EXISTS app.server_filter_conditions;
DROP TABLE IF EXISTS app.server_filters;
