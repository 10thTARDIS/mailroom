-- SPDX-License-Identifier: AGPL-3.0-only
--
-- ONE-CLICK UNSUBSCRIBE REQUESTS (#390, ADR-070): one row for each request
-- Mailroom sent to an address out of a message, because a person asked. It is
-- what Activity lists, and what says "already sent" when the button is pressed
-- again within a day.
--
-- `host`, never the address: the address is often a key to the subscription.
-- The sender and the host live here and not in app.audit_log, because the audit
-- log survives a hard delete and an address must not (as for
-- app.learned_sender_events). message_id has no foreign key: the record outlives
-- the message, which people often delete right after unsubscribing.
--
-- The row is written BEFORE the request, as 'pending', so two presses at once
-- can't send two; the answer is filled in after. A row left 'pending' means
-- Mailroom stopped before it could record the answer.
--
-- No change_log row: a private activity record, not a JMAP-visible object.
-- EXPAND-ONLY (ADR-008).

-- +goose Up
CREATE TABLE app.unsubscribe_requests (
  id          app.ulid PRIMARY KEY,
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id  app.ulid NOT NULL,
  sender      text NOT NULL CHECK (length(sender) <= 320),
  host        text NOT NULL CHECK (length(host) BETWEEN 1 AND 253),
  outcome     text NOT NULL DEFAULT 'pending'
              CHECK (outcome IN ('pending', 'accepted', 'refused', 'unreachable')),
  status      integer CHECK (status BETWEEN 100 AND 999),
  created_at  timestamptz NOT NULL DEFAULT now(),
  answered_at timestamptz,
  CONSTRAINT unsubscribe_requests_answered
    CHECK ((outcome = 'pending') = (answered_at IS NULL)),
  CONSTRAINT unsubscribe_requests_status
    CHECK ((outcome IN ('accepted', 'refused')) = (status IS NOT NULL))
);
CREATE INDEX unsubscribe_requests_by_user ON app.unsubscribe_requests (user_id, created_at DESC, id DESC);
ALTER TABLE app.unsubscribe_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.unsubscribe_requests FORCE ROW LEVEL SECURITY;
CREATE POLICY unsubscribe_requests_isolation ON app.unsubscribe_requests
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
-- Written once; only the answer is filled in.
GRANT SELECT, INSERT, UPDATE (outcome, status, answered_at) ON app.unsubscribe_requests TO mailroom_app;

-- +goose Down
DROP TABLE IF EXISTS app.unsubscribe_requests;
