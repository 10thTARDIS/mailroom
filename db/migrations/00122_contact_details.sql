-- SPDX-License-Identifier: AGPL-3.0-only
--
-- CONTACT DETAILS (#338, ADR-066): phones, postal addresses, links, birthday
-- and the like on a contact. One row per detail, in the order the user keeps
-- them. A detail belongs to a contact as an address does: a merge moves it and
-- records its home, a separate gives it back.
--
-- No change_log rows of its own: details are part of the Contact object, and
-- every write rides with that contact's change row.
--
-- EXPAND-ONLY (ADR-008): one new table.

-- +goose Up
CREATE TABLE app.contact_details (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  contact_id    app.ulid NOT NULL REFERENCES app.contacts(id) ON DELETE CASCADE,
  kind          text NOT NULL CHECK (kind IN ('phone', 'address', 'url', 'organization',
                                              'title', 'birthday', 'nickname', 'note')),
  label         text NOT NULL DEFAULT '',
  -- what is shown; for an address, its parts on one line.
  value         text NOT NULL,
  -- an address's seven parts in vCard ADR order (PO box, extended, street,
  -- locality, region, postal code, country); NULL for every other kind.
  parts         text[],
  position      int NOT NULL,
  -- the home contact this detail was merged in from (now a tombstone), as on
  -- contact_addresses; NULL while it is in its home contact.
  merged_from_contact app.ulid REFERENCES app.contacts(id) ON DELETE SET NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT contact_details_label_length CHECK (char_length(label) <= 60),
  CONSTRAINT contact_details_value_length CHECK (char_length(value) BETWEEN 1 AND 4000),
  CONSTRAINT contact_details_parts CHECK ((kind = 'address') = (parts IS NOT NULL)
                                          AND (parts IS NULL OR cardinality(parts) = 7))
);
CREATE INDEX contact_details_by_contact ON app.contact_details (user_id, contact_id, position);
ALTER TABLE app.contact_details ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_details FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_details_isolation ON app.contact_details
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON app.contact_details TO mailroom_app;

-- +goose Down
DROP TABLE IF EXISTS app.contact_details;
