-- SPDX-License-Identifier: AGPL-3.0-only
--
-- CALENDARS (#15, ADR-085): the servers and subscription links a person connected, the calendars
-- there, and a copy of their events. The original stays where it is.
--
-- CalendarAccount and Calendar are JMAP-visible. An event is part of its calendar: whatever
-- changes one appends a row for the calendar, one for a whole batch of a sync.
--
-- EXPAND-ONLY (ADR-008): three new tables and two object types.

-- +goose Up
ALTER TYPE app.object_type ADD VALUE IF NOT EXISTS 'CalendarAccount';
ALTER TYPE app.object_type ADD VALUE IF NOT EXISTS 'Calendar';

CREATE TABLE app.calendar_accounts (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  -- 'caldav' is a server the person signs in to; 'link' is a subscription, which is read only.
  kind          text NOT NULL CHECK (kind IN ('caldav', 'link')),
  name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
  -- As typed, https only. Of a link, only the host: whoever has the rest can read the calendar.
  server_url    text NOT NULL CHECK (server_url LIKE 'https://%'),
  username      text NOT NULL DEFAULT '',
  -- The password, or the whole link, sealed for this row.
  secret_ct     bytea NOT NULL,
  -- Where the calendars were found; '' for a link.
  home_url      text NOT NULL DEFAULT '',
  -- Hosts outside server_url's own domain that the person agreed to sign in to.
  allowed_hosts text[] NOT NULL DEFAULT '{}',
  state         text NOT NULL DEFAULT 'ok'
                CHECK (state IN ('ok', 'needs_password', 'needs_host', 'error')),
  -- Why, in words that never hold a password or a link; for needs_host, the host.
  state_detail  text NOT NULL DEFAULT '',
  checked_at    timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, name)
);
ALTER TABLE app.calendar_accounts ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.calendar_accounts FORCE ROW LEVEL SECURITY;
CREATE POLICY calendar_accounts_isolation ON app.calendar_accounts
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.calendars (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id    app.ulid NOT NULL REFERENCES app.calendar_accounts(id) ON DELETE CASCADE,
  -- The whole URL, host included; '' for a link's one calendar.
  href          text NOT NULL,
  name          text NOT NULL DEFAULT '',
  color         text NOT NULL DEFAULT '' CHECK (color ~ '^(#[0-9a-f]{6})?$'),
  -- Mailroom keeps a copy of it. Off removes the copy.
  sync_enabled  boolean NOT NULL DEFAULT false,
  -- Its events are drawn. One that isn't still counts as busy.
  shown         boolean NOT NULL DEFAULT true,
  read_only     boolean NOT NULL DEFAULT false,
  -- RFC 6578 for a server; for a link, what the last answer was marked with. '' = read it all.
  sync_token    text NOT NULL DEFAULT '',
  -- Goes up when the copy is removed, so a sync that began before can't add to the next one.
  generation    integer NOT NULL DEFAULT 0,
  state         text NOT NULL DEFAULT 'idle' CHECK (state IN ('idle', 'ok', 'error')),
  state_detail  text NOT NULL DEFAULT '',
  last_synced_at timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, account_id, href)
);
CREATE INDEX calendars_by_account ON app.calendars (account_id);
ALTER TABLE app.calendars ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.calendars FORCE ROW LEVEL SECURITY;
CREATE POLICY calendars_isolation ON app.calendars
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.calendar_objects (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  calendar_id   app.ulid NOT NULL REFERENCES app.calendars(id) ON DELETE CASCADE,
  -- The whole URL; of an event from a link, a digest of its UID.
  href          text NOT NULL,
  uid           text NOT NULL DEFAULT '',
  etag          text NOT NULL DEFAULT '',            -- as sent, weak mark and quotes included
  -- One event with its changed occurrences, sealed: as received, less any line too long to show.
  -- An edit reads it from the server again.
  raw_ct        bytea NOT NULL,
  -- A calendar can hold tasks and notes as well. They are remembered, to not fetch them again.
  is_event      boolean NOT NULL DEFAULT true,
  -- Nothing in it happens outside of these. No first_at: it can't be read, and is only counted.
  -- No last_at: it repeats without an end.
  first_at      timestamptz,
  last_at       timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, calendar_id, href),
  CHECK (last_at IS NULL OR (first_at IS NOT NULL AND last_at >= first_at))
);
CREATE INDEX calendar_objects_by_calendar ON app.calendar_objects (calendar_id);
CREATE INDEX calendar_objects_by_time ON app.calendar_objects (user_id, first_at, last_at);
CREATE INDEX calendar_objects_by_uid ON app.calendar_objects (user_id, uid);
ALTER TABLE app.calendar_objects ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.calendar_objects FORCE ROW LEVEL SECURITY;
CREATE POLICY calendar_objects_isolation ON app.calendar_objects
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

GRANT SELECT, INSERT, UPDATE, DELETE ON app.calendar_accounts TO mailroom_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.calendars TO mailroom_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.calendar_objects TO mailroom_app;

-- +goose Down
DROP TABLE app.calendar_objects;
DROP TABLE app.calendars;
DROP TABLE app.calendar_accounts;
-- An enum value cannot be dropped; an unused one is harmless.
