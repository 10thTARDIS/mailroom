-- SPDX-License-Identifier: AGPL-3.0-only
--
-- READ RECEIPTS THAT COME BACK (RFC 8098 / RFC 9007, v2.1).
-- EXPAND-ONLY (ADR-008): one new table; nothing existing is touched.
--
-- app.mdn_events records the Message Disposition Notifications a recipient's
-- mail program sent back about a message Mailroom sent: who answered, and what
-- they said (displayed, deleted unread, ...). It is the sibling of
-- app.dsn_events (delivery status), with the same shape and the same
-- guarantees:
--
--   * a row is written only when the MDN names a message this user SENT through
--     Mailroom (it links to a submission). It is `verified` only when the MDN's
--     From address was authenticated by the verdicts ingest already holds AND is
--     an address the submission was sent to AND the report's own recipient fields
--     agree. Anyone who knows a Message-ID can write an MDN, so everything else
--     is recorded as an unverified claim, and clients show it as one;
--   * mdn_message_id is unique per user, so a replayed delivery of the same MDN
--     records nothing the second time (and appends no change_log row);
--   * the MDN message itself stays ordinary mail. Deleting it (or the sent
--     message) only nulls the link; the record of the answer outlives both.
--
-- change_log: an MDN is metadata that attaches to a submission and to the sent
-- Email, not a JMAP object of its own, so a recorded one appends an
-- EmailSubmission `updated` and an Email `updated` (the sent message's
-- `receipts` property changed) in the same transaction, and none when nothing
-- was recorded.

-- +goose Up

CREATE TABLE app.mdn_events (
  id                   app.ulid PRIMARY KEY,
  user_id              app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  origin_message_id    app.ulid REFERENCES app.messages(id) ON DELETE SET NULL,   -- the message we sent
  origin_submission_id app.ulid REFERENCES app.submissions(id) ON DELETE SET NULL,
  mdn_message_id       app.ulid REFERENCES app.messages(id) ON DELETE SET NULL,   -- the MDN itself
  recipient            citext NOT NULL,       -- the envelope recipient it matched
  verified             boolean NOT NULL DEFAULT false, -- the From was authenticated AND is a recipient
  disposition          text NOT NULL,         -- RFC 8098 disposition type
  action_mode          text,                  -- manual-action | automatic-action, as the sender wrote it
  sending_mode         text,
  reported_at          timestamptz NOT NULL,  -- the MDN's Date, never later than ingest
  created_at           timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT mdn_events_disposition CHECK
    (disposition IN ('displayed', 'dispatched', 'processed', 'deleted', 'denied', 'failed'))
);
CREATE UNIQUE INDEX mdn_events_one_per_mdn ON app.mdn_events (user_id, mdn_message_id);
CREATE INDEX mdn_by_origin ON app.mdn_events (user_id, origin_message_id);
CREATE INDEX mdn_by_submission ON app.mdn_events (user_id, origin_submission_id);
ALTER TABLE app.mdn_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.mdn_events FORCE ROW LEVEL SECURITY;
CREATE POLICY mdn_events_isolation ON app.mdn_events
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON app.mdn_events TO mailroom_app;

-- +goose Down
DROP TABLE IF EXISTS app.mdn_events;
