-- SPDX-License-Identifier: AGPL-3.0-only
--
-- A MESSAGE THAT KEEPS FAILING IS SET ASIDE, NOT RETRIED FOR EVER (#228).
--
-- When one message in a mailbox could not be ingested, the fetch command that
-- carried it failed and the mailbox cursor stayed where it was, so every later
-- pass fetched the same batch again and failed on the same message. On Gmail
-- each of those passes also re-downloaded the batch, and within hours the
-- import's share of the daily download budget was gone: the import stopped,
-- with no error left to show for it.
--
-- Now a failed message is recorded here and stepped over, so the rest of the
-- batch is ingested and the cursor moves on. The gap check (MissingUIDs) finds
-- the stepped-over message again and retries it on its own; each failure
-- counts one attempt. After the third the row is 'set_aside' and the gap check
-- stops asking for it. The account health panel lists set-aside messages with
-- the reason, and Retry puts one back to 'retrying' with its attempts reset.
-- Dismiss ('dismissed') stops it being shown or retried.
--
-- A row is keyed by the server's coordinates of the copy (mailbox, generation,
-- UID): there is no message row yet, because the message is what could not be
-- stored. A new UIDVALIDITY is a new generation and starts clean. A row is
-- deleted when the message is finally ingested, and with its mailbox.
--
-- last_error is the ingest error text, clipped; it names the failure, never the
-- message's content.
--
-- EXPAND-ONLY (ADR-008): a new table, no backfill.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE app.ingest_failures (
  user_id         app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id      app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  mailbox_id      app.ulid NOT NULL REFERENCES app.mailboxes(id) ON DELETE CASCADE,
  uidvalidity     bigint NOT NULL CHECK (uidvalidity > 0),
  uid             bigint NOT NULL CHECK (uid > 0),
  state           text NOT NULL DEFAULT 'retrying'
                    CONSTRAINT ingest_failures_state_known
                    CHECK (state IN ('retrying', 'set_aside', 'dismissed')),
  attempts        integer NOT NULL DEFAULT 1 CHECK (attempts >= 0),
  last_error      text NOT NULL,
  first_failed_at timestamptz NOT NULL DEFAULT now(),
  last_failed_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, mailbox_id, uidvalidity, uid)
);
CREATE INDEX ingest_failures_by_account ON app.ingest_failures (user_id, account_id)
  WHERE state <> 'dismissed';
ALTER TABLE app.ingest_failures ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.ingest_failures FORCE ROW LEVEL SECURITY;
CREATE POLICY ingest_failures_isolation ON app.ingest_failures
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON app.ingest_failures TO mailroom_app;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS app.ingest_failures;
-- +goose StatementEnd
