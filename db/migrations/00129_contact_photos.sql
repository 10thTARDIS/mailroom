-- SPDX-License-Identifier: AGPL-3.0-only
--
-- CONTACT PHOTOS (#343, ADR-072): each a small JPEG of our own making, sealed.
--
-- A photo belongs to a card in an address book, or to a contact: that is one the
-- user chose in Mailroom, and with no bytes it is their choice to show none. Which
-- one a contact shows is worked out when it is read. is_link: the card only has an
-- address of a photo, which is never opened. lost: the address book's photo stands,
-- and this one waits for the user to apply it again or let it go.
--
-- The id names the bytes to clients, so another picture is another row.
--
-- client_preferences.row_photos: photos show in the message list too. Off for
-- everyone until they turn it on.
--
-- messages.from_verified: the From domain was vouched for as the message arrived, by
-- a trusted server's DMARC pass or Mailroom's own DKIM check. The message list shows
-- a photo only then: a familiar face beside a forged address would vouch for it.
-- NULL for older mail until `mailroom-admin backfill-from-verified --apply`.
--
-- EXPAND-ONLY (ADR-008): one table, one column with a default, one without.

-- +goose Up
CREATE TABLE app.contact_photos (
  id          app.ulid PRIMARY KEY,
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  card_id     app.ulid REFERENCES app.address_book_cards(id) ON DELETE CASCADE,
  contact_id  app.ulid REFERENCES app.contacts(id) ON DELETE CASCADE,
  is_link     boolean NOT NULL DEFAULT false,
  ct          bytea,
  dek         app.ulid,
  lost        boolean NOT NULL DEFAULT false,
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, card_id),
  UNIQUE (user_id, contact_id),
  CONSTRAINT contact_photos_owner CHECK (num_nonnulls(card_id, contact_id) = 1),
  CONSTRAINT contact_photos_sealed CHECK ((ct IS NULL) = (dek IS NULL)),
  CONSTRAINT contact_photos_card CHECK (card_id IS NULL OR is_link = (ct IS NULL) AND NOT lost),
  CONSTRAINT contact_photos_own CHECK (contact_id IS NULL OR NOT is_link)
);
ALTER TABLE app.contact_photos ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_photos FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_photos_isolation ON app.contact_photos
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON app.contact_photos TO mailroom_app;

ALTER TABLE app.client_preferences ADD COLUMN row_photos boolean NOT NULL DEFAULT false;
ALTER TABLE app.messages ADD COLUMN from_verified boolean;

-- +goose Down
ALTER TABLE app.messages DROP COLUMN IF EXISTS from_verified;
ALTER TABLE app.client_preferences DROP COLUMN IF EXISTS row_photos;
DROP TABLE IF EXISTS app.contact_photos;
