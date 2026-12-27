-- SPDX-License-Identifier: AGPL-3.0-only
--
-- CONTACT GROUPS (#342, ADR-071): one group for each name, wherever it is kept.
--
--   contact_groups         the group. made_here: the user made it in Mailroom,
--                          so it stays when no address book has it. shown is a
--                          digest of what clients were last told (its name, who
--                          is in it and where it is kept), so that every way
--                          the answer can change ends in one comparison.
--   contact_group_places   a card that keeps the group: the group's own card,
--                          or, by_category, the card of one person in it.
--   contact_group_uids     the UIDs a group's own card lists. One that no card
--                          of that address book has is kept, and is nobody.
--   contact_group_members  those the user put in it in Mailroom. One who was
--                          merged into another counts as that one.
--
-- Who is in a group is worked out from the last three when it is read, so
-- linking, merging or deleting a card needs no second copy brought in line.
--
-- A group is JMAP-visible as 'ContactGroup'.
--
-- EXPAND-ONLY (ADR-008): one object type, four tables, one generated column on
-- a table that is new in the same release.

-- +goose Up
ALTER TYPE app.object_type ADD VALUE IF NOT EXISTS 'ContactGroup';

-- The card's UID for comparing, as vcard.MemberKey has it.
ALTER TABLE app.address_book_cards
  ADD COLUMN member_key text NOT NULL GENERATED ALWAYS AS (regexp_replace(lower(btrim(uid)), '^urn:uuid:', '')) STORED;
CREATE INDEX address_book_cards_by_member_key ON app.address_book_cards (user_id, book_id, member_key)
  WHERE state = 'linked';

CREATE TABLE app.contact_groups (
  id          app.ulid PRIMARY KEY,
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
  name_key    text NOT NULL CHECK (name_key <> ''),
  made_here   boolean NOT NULL DEFAULT false,
  shown       text NOT NULL DEFAULT '',
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, name_key)
);
ALTER TABLE app.contact_groups ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_groups FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_groups_isolation ON app.contact_groups
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.contact_group_places (
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  group_id    app.ulid NOT NULL REFERENCES app.contact_groups(id) ON DELETE CASCADE,
  card_id     app.ulid NOT NULL REFERENCES app.address_book_cards(id) ON DELETE CASCADE,
  by_category boolean NOT NULL,
  PRIMARY KEY (user_id, group_id, card_id)
);
CREATE INDEX contact_group_places_by_card ON app.contact_group_places (user_id, card_id);
ALTER TABLE app.contact_group_places ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_group_places FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_group_places_isolation ON app.contact_group_places
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.contact_group_uids (
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  card_id     app.ulid NOT NULL REFERENCES app.address_book_cards(id) ON DELETE CASCADE,
  uid         text NOT NULL CHECK (octet_length(uid) BETWEEN 1 AND 500),
  PRIMARY KEY (user_id, card_id, uid)
);
ALTER TABLE app.contact_group_uids ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_group_uids FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_group_uids_isolation ON app.contact_group_uids
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.contact_group_members (
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  group_id    app.ulid NOT NULL REFERENCES app.contact_groups(id) ON DELETE CASCADE,
  contact_id  app.ulid NOT NULL REFERENCES app.contacts(id) ON DELETE CASCADE,
  PRIMARY KEY (user_id, group_id, contact_id)
);
CREATE INDEX contact_group_members_by_contact ON app.contact_group_members (user_id, contact_id);
ALTER TABLE app.contact_group_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_group_members FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_group_members_isolation ON app.contact_group_members
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

GRANT SELECT, INSERT, UPDATE, DELETE ON
  app.contact_groups, app.contact_group_places, app.contact_group_uids, app.contact_group_members
TO mailroom_app;

-- +goose Down
DROP TABLE IF EXISTS app.contact_group_members;
DROP TABLE IF EXISTS app.contact_group_uids;
DROP TABLE IF EXISTS app.contact_group_places;
DROP TABLE IF EXISTS app.contact_groups;
ALTER TABLE app.address_book_cards DROP COLUMN IF EXISTS member_key;
