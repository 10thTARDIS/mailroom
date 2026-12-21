-- SPDX-License-Identifier: AGPL-3.0-only
--
-- BUNDLES: HOW AN AREA IS SHOWN, AND WHO BELONGS TO ONE (ADR-065, v2.2).
-- EXPAND-ONLY (ADR-008): two columns with constant defaults, one new table.
-- Nothing existing is touched and no existing row changes meaning.
--
-- A bundle is an ordinary area shown as a bundle (ADR-065 section 1), so it is
-- two properties of the Area object, not a new object:
--
--   * presentation: 'list' (the default, today's behaviour) or 'bundle'.
--   * notify: whether mail placed in this area notifies. Stored for every area,
--     but only a bundle ever reads it (ADR-065 section 4); nothing reads it yet.
--
-- Both are plain ADD COLUMNs with a constant default and no domain type, so
-- they are catalog-only (docs/migrations.md).
--
-- app.area_members is the durable list of who a bundle holds (ADR-065
-- section 2), keyed the way the clean-up assistant ranks senders:
--
--   * key_kind 'list': the normalized list key (the id inside the last <...> of
--     List-Id, lower-cased, '@' as '.', outer dots/angles/stars trimmed);
--   * key_kind 'address': the From address, lower-cased.
--
-- A key belongs to at most one bundle per user: UNIQUE (user_id, key_kind, key)
-- is that rule for every writer, and it doubles as the ingest lookup (#332),
-- which asks "which bundle holds this key" and leads with user_id as RLS
-- demands. The primary key serves the other access path: every member of one
-- bundle.
--
-- A member is part of the owning Area object for JMAP purposes, exactly as
-- app.area_feeds is: app.object_type gains no value, and the store appends the
-- Area change_log row of the OWNING area when a member is added or removed.
--
-- Members are inserted and deleted, never edited, so the app role gets no
-- UPDATE. Members of a deleted area go with it (ON DELETE CASCADE).

-- +goose Up

ALTER TABLE app.areas ADD COLUMN presentation text NOT NULL DEFAULT 'list'
  CONSTRAINT areas_presentation CHECK (presentation IN ('list', 'bundle'));
ALTER TABLE app.areas ADD COLUMN notify boolean NOT NULL DEFAULT false;

CREATE TABLE app.area_members (
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  area_id    app.ulid NOT NULL REFERENCES app.areas(id) ON DELETE CASCADE,
  key_kind   text NOT NULL CONSTRAINT area_members_kind CHECK (key_kind IN ('list', 'address')),
  key        text NOT NULL CONSTRAINT area_members_key CHECK (key <> '' AND length(key) <= 320),
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, area_id, key_kind, key),
  CONSTRAINT area_members_once UNIQUE (user_id, key_kind, key)
);
ALTER TABLE app.area_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.area_members FORCE ROW LEVEL SECURITY;
CREATE POLICY area_members_isolation ON app.area_members
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT, DELETE ON app.area_members TO mailroom_app;

-- +goose Down
DROP TABLE IF EXISTS app.area_members;
ALTER TABLE app.areas DROP COLUMN IF EXISTS notify;
ALTER TABLE app.areas DROP COLUMN IF EXISTS presentation;
