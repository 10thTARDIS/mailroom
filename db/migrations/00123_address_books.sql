-- SPDX-License-Identifier: AGPL-3.0-only
--
-- ADDRESS BOOKS (#338, ADR-066): where contact sync keeps what it knows about
-- another server. Nothing writes these tables until the sync client exists
-- (#339); a merge and a separate already carry a contact's cards.
--
--   address_book_accounts  a server the user signs in to. The password is
--                          sealed (credentials_ct) under its own purpose and
--                          bound to its row (internal/addressbook).
--   address_books          one collection there. sync_enabled starts off: the
--                          user turns each book on.
--   address_book_cards     one remote object, with the vCard exactly as it was
--                          received, sealed (raw_ct). It links to at most one
--                          contact; a contact may have several cards.
--   contact_intents        the user's edits on their way to a card.
--                          app.writeback_intents needs a mail account and a
--                          message, so these have their own table with the same
--                          states.
--
-- contact_details.card_id is the card a detail came from: unlinking a card
-- removes the details that came only from it.
--
-- An address book is JMAP-visible as 'AddressBook'. A card's link shows on its
-- contact, so linking rides with that contact's change row.
--
-- EXPAND-ONLY (ADR-008): one new object type, four new tables, one new
-- nullable column.

-- +goose Up
ALTER TYPE app.object_type ADD VALUE IF NOT EXISTS 'AddressBook';

CREATE TABLE app.address_book_accounts (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
  -- as the user typed it, https only.
  server_url    text NOT NULL CHECK (server_url LIKE 'https://%'),
  username      text NOT NULL,
  credentials_ct  bytea NOT NULL,
  credentials_dek app.ulid NOT NULL,                 -- key scheme, as on accounts
  envelope_ver  smallint NOT NULL DEFAULT 1,
  -- where discovery found the user's address books; '' until it has.
  home_url      text NOT NULL DEFAULT '',
  -- hosts outside server_url's own domain the user agreed to sign in to.
  allowed_hosts text[] NOT NULL DEFAULT '{}',
  state         text NOT NULL DEFAULT 'new'
                CHECK (state IN ('new', 'ok', 'needs_password', 'needs_host', 'error')),
  -- why, in words that never hold a password; for needs_host, the host.
  state_detail  text NOT NULL DEFAULT '',
  checked_at    timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, name)
);
ALTER TABLE app.address_book_accounts ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.address_book_accounts FORCE ROW LEVEL SECURITY;
CREATE POLICY address_book_accounts_isolation ON app.address_book_accounts
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.address_books (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id    app.ulid NOT NULL REFERENCES app.address_book_accounts(id) ON DELETE CASCADE,
  href          text NOT NULL,                       -- the whole URL, host included
  name          text NOT NULL DEFAULT '',
  sync_enabled  boolean NOT NULL DEFAULT false,
  read_only     boolean NOT NULL DEFAULT false,
  sync_token    text NOT NULL DEFAULT '',            -- RFC 6578; '' = list everything
  -- 'paused' waits for the user: too many cards vanished in one pass.
  state         text NOT NULL DEFAULT 'idle' CHECK (state IN ('idle', 'ok', 'paused', 'error')),
  state_detail  text NOT NULL DEFAULT '',
  last_synced_at timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, account_id, href)
);
ALTER TABLE app.address_books ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.address_books FORCE ROW LEVEL SECURITY;
CREATE POLICY address_books_isolation ON app.address_books
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.address_book_cards (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  book_id       app.ulid NOT NULL REFERENCES app.address_books(id) ON DELETE CASCADE,
  -- NULL while the card is not linked: waiting for the user, unreadable, or
  -- deleted on the server.
  contact_id    app.ulid REFERENCES app.contacts(id) ON DELETE SET NULL,
  href          text NOT NULL,
  uid           text NOT NULL DEFAULT '',
  etag          text NOT NULL DEFAULT '',            -- as sent, weak mark and quotes included
  -- the vCard as received, sealed. Never regenerated: an edit changes lines.
  raw_ct        bytea NOT NULL,
  raw_dek       app.ulid NOT NULL,
  envelope_ver  smallint NOT NULL DEFAULT 1,
  -- 'ask': matching needs the user's answer. 'unreadable': kept and shown,
  -- never written back. 'removed': gone from the server, kept for "Put back"
  -- until removed_at is 30 days old.
  state         text NOT NULL DEFAULT 'ask' CHECK (state IN ('linked', 'ask', 'unreadable', 'removed')),
  read_only     boolean NOT NULL DEFAULT false,      -- the reader does not fully understand it
  -- whether the contact was saved before the link, so unlinking can put it back.
  contact_was_saved boolean,
  -- the home contact this link was merged in from, as on contact_addresses.
  merged_from_contact app.ulid REFERENCES app.contacts(id) ON DELETE SET NULL,
  removed_at    timestamptz,
  linked_at     timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, book_id, href),
  CONSTRAINT address_book_cards_removed CHECK ((state = 'removed') = (removed_at IS NOT NULL)),
  -- one way only: a hard-deleted contact leaves its card 'linked' to nothing.
  CONSTRAINT address_book_cards_linked CHECK (contact_id IS NULL OR state = 'linked')
);
CREATE INDEX address_book_cards_by_contact ON app.address_book_cards (user_id, contact_id)
  WHERE contact_id IS NOT NULL;
CREATE INDEX address_book_cards_by_uid ON app.address_book_cards (user_id, book_id, uid);
ALTER TABLE app.address_book_cards ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.address_book_cards FORCE ROW LEVEL SECURITY;
CREATE POLICY address_book_cards_isolation ON app.address_book_cards
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.contact_intents (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  book_id       app.ulid NOT NULL REFERENCES app.address_books(id) ON DELETE CASCADE,
  card_id       app.ulid REFERENCES app.address_book_cards(id) ON DELETE CASCADE,
  contact_id    app.ulid REFERENCES app.contacts(id) ON DELETE SET NULL,
  op            text NOT NULL CHECK (op IN ('create', 'update', 'delete')),
  -- for each edited field, what it was and what the user made it: a conflict
  -- compares both with what the server has.
  payload       jsonb NOT NULL DEFAULT '{}',
  idempotency_key text NOT NULL,
  state         app.intent_state NOT NULL DEFAULT 'pending',
  attempts      int NOT NULL DEFAULT 0,
  last_error    text,
  dead_reason   text,                                -- shown to the user
  created_at    timestamptz NOT NULL DEFAULT now(),
  claimed_at    timestamptz,                         -- reclaims one a crash left 'inflight'
  applied_at    timestamptz,
  UNIQUE (user_id, idempotency_key),
  CONSTRAINT contact_intents_card CHECK (op = 'create' OR card_id IS NOT NULL)
);
-- the queue of one book, oldest first.
CREATE INDEX contact_intents_open ON app.contact_intents (user_id, book_id, id)
  WHERE state IN ('pending', 'inflight');
ALTER TABLE app.contact_intents ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_intents FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_intents_isolation ON app.contact_intents
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

ALTER TABLE app.contact_details
  ADD COLUMN card_id app.ulid REFERENCES app.address_book_cards(id) ON DELETE SET NULL;
CREATE INDEX contact_details_by_card ON app.contact_details (user_id, card_id)
  WHERE card_id IS NOT NULL;

GRANT SELECT, INSERT, UPDATE, DELETE ON
  app.address_book_accounts, app.address_books, app.address_book_cards, app.contact_intents
TO mailroom_app;

-- +goose Down
ALTER TABLE app.contact_details DROP COLUMN IF EXISTS card_id;
DROP TABLE IF EXISTS app.contact_intents;
DROP TABLE IF EXISTS app.address_book_cards;
DROP TABLE IF EXISTS app.address_books;
DROP TABLE IF EXISTS app.address_book_accounts;
