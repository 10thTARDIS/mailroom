-- SPDX-License-Identifier: AGPL-3.0-only
--
-- NOTIFICATIONS A PHONE FETCHES (#308, ADR-075 section 1). A phone with nothing that can
-- carry a push asks for its notifications from time to time. They wait here, already
-- decided and worded, exactly as another phone would have been sent them.
--
-- app.push_subscriptions.collects: this device fetches. Its endpoint is a name of its
-- own, never an address, and it has no keys.
-- app.push_waiting: what it has not fetched yet. The last 20 of each class for a device,
-- for at most three days (store/push_waiting.go). It goes with the registration, so with the
-- sign-out too. Not a JMAP-synced object, like the registration: no change_log row.
--
-- EXPAND-ONLY (ADR-008): one column with a constant default, and a new table.

-- +goose Up
ALTER TABLE app.push_subscriptions
  ADD COLUMN collects boolean NOT NULL DEFAULT false;

CREATE TABLE app.push_waiting (
  id              app.ulid PRIMARY KEY,
  user_id         app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  subscription_id app.ulid NOT NULL REFERENCES app.push_subscriptions(id) ON DELETE CASCADE,
  -- What it is about. A second one about the same takes the place of the first.
  topic           text NOT NULL CHECK (char_length(topic) BETWEEN 1 AND 100),
  -- Each class has a limit of its own, so that a lot of mail, or an API key that asks for
  -- a lot of approvals, cannot push out a security alert.
  class           text NOT NULL CHECK (class IN ('mail', 'notice', 'alert')),
  -- The message it names. NULL for a count and for what is not about mail.
  message_id      app.ulid REFERENCES app.messages(id) ON DELETE CASCADE,
  -- How many new messages it counts, for the next one to add to.
  messages        int NOT NULL DEFAULT 0 CHECK (messages >= 0),
  payload         jsonb NOT NULL,
  created_at      timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, subscription_id, topic)
);
CREATE INDEX push_waiting_by_message ON app.push_waiting (message_id) WHERE message_id IS NOT NULL;
CREATE INDEX push_waiting_by_subscription ON app.push_waiting (subscription_id);
ALTER TABLE app.push_waiting ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.push_waiting FORCE ROW LEVEL SECURITY;
CREATE POLICY push_waiting_isolation ON app.push_waiting
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON app.push_waiting TO mailroom_app;

-- +goose Down
DROP TABLE app.push_waiting;
ALTER TABLE app.push_subscriptions NO FORCE ROW LEVEL SECURITY;
DELETE FROM app.push_subscriptions WHERE collects;
ALTER TABLE app.push_subscriptions FORCE ROW LEVEL SECURITY;
ALTER TABLE app.push_subscriptions DROP COLUMN collects;
