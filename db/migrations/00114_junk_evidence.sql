-- SPDX-License-Identifier: AGPL-3.0-only
--
-- JUNK EVIDENCE (ADR-064 section 2 and 8): the user's own Junk moves, recorded from now.
-- EXPAND-ONLY (ADR-008): one new table, nothing existing touched.
--

-- +goose Up

-- The user's own junk decisions, kept as evidence (ADR-064 section 2 and 8).
-- One row per move INTO Junk ('junk') or OUT of it ('notJunk') that the user
-- made on a browser session or a signed-in app device. Nothing reads these rows
-- yet: they are recorded from now so junk learning starts with history.
--
-- NOT JMAP-visible: no change_log row is appended for an insert here, on
-- purpose. The load-bearing invariant covers mutations of JMAP-visible objects
-- (messages, mailboxes, labels, threads, identities, contacts, submissions);
-- this table is private bookkeeping no client can query or sync.
CREATE TABLE app.junk_evidence (
  id         app.ulid PRIMARY KEY,
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  message_id app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  -- The message's From address, lowercased; '' when it has none.
  sender     text NOT NULL DEFAULT '',
  direction  text NOT NULL CHECK (direction IN ('junk', 'notJunk')),
  source     text NOT NULL CHECK (source IN ('markJunk', 'notJunk', 'move')),
  created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE app.junk_evidence ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.junk_evidence FORCE ROW LEVEL SECURITY;
CREATE POLICY junk_evidence_isolation ON app.junk_evidence
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
-- Append-only from the app: rows leave only with their account or message
-- (ON DELETE CASCADE), or the reset that comes with the learning build.
GRANT SELECT, INSERT ON app.junk_evidence TO mailroom_app;
CREATE INDEX junk_evidence_by_account
  ON app.junk_evidence (user_id, account_id, created_at);
-- Cascades from a message delete use this.
CREATE INDEX junk_evidence_by_message
  ON app.junk_evidence (user_id, message_id);

-- +goose Down
DROP TABLE app.junk_evidence;
