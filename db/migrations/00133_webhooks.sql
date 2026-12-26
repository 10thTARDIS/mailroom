-- SPDX-License-Identifier: AGPL-3.0-only
--
-- WEBHOOKS (#371, ADR-076): where a user's API key has Mailroom send word of new mail,
-- and what became of the last requests. Not JMAP-synced objects, like the keys they
-- belong to: no change_log row.
--
-- EXPAND-ONLY (ADR-008): two new tables.

-- +goose Up
CREATE TABLE app.webhooks (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  key_id        app.ulid NOT NULL REFERENCES app.api_keys(id) ON DELETE CASCADE,
  name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
  -- The whole address, sealed: its path or query is often the receiver's only password.
  -- host is what lists, logs and Activity show.
  address_ct    bytea NOT NULL,
  host          text NOT NULL,
  events        text[] NOT NULL CHECK (cardinality(events) > 0
                  AND events <@ ARRAY['mail.received', 'mail.changed', 'mail.deleted']::text[]),
  -- sender and subject of each message, too (ADR-076 section 3).
  include_details boolean NOT NULL DEFAULT false,
  -- 'new' until a test to this address was accepted.
  state         text NOT NULL DEFAULT 'new' CHECK (state IN ('new', 'on', 'off')),
  off_reason    text CHECK (off_reason IN ('user', 'failures', 'gone')),
  secret_ct     bytea NOT NULL,
  -- The secret before the last change also signs until then.
  old_secret_ct    bytea,
  old_secret_until timestamptz,
  -- The last Email change (change_log.seq) that was delivered or needs no delivery.
  position      bigint NOT NULL DEFAULT 0,
  -- Changes were missed: mail.resync goes first.
  resync        boolean NOT NULL DEFAULT false,
  -- What is being told now: the changes after position up to delivery_to, one request for
  -- each event. delivery_event is the one being tried, or with no delivery_id the last one
  -- that is done. All three stay the same on a retry.
  delivery_to   bigint,
  delivery_event text CHECK (delivery_event IN ('mail.received', 'mail.changed', 'mail.deleted', 'mail.resync')),
  delivery_id   app.ulid,
  attempts      int NOT NULL DEFAULT 0,
  next_attempt_at timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, name),
  CONSTRAINT webhooks_off_reason CHECK ((state = 'off') = (off_reason IS NOT NULL)),
  CONSTRAINT webhooks_old_secret CHECK ((old_secret_ct IS NULL) = (old_secret_until IS NULL)),
  CONSTRAINT webhooks_delivery CHECK ((delivery_event IS NULL) = (delivery_to IS NULL)
    AND (delivery_id IS NULL OR delivery_event IS NOT NULL))
);
CREATE INDEX webhooks_by_key ON app.webhooks (user_id, key_id);
ALTER TABLE app.webhooks ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.webhooks FORCE ROW LEVEL SECURITY;
CREATE POLICY webhooks_isolation ON app.webhooks
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- One row for each attempt, for the webhook's page: the last 50 of a webhook and at most
-- 30 days. No subject, no sender, no message id, and nothing the receiver answered.
CREATE TABLE app.webhook_attempts (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  webhook_id    app.ulid NOT NULL REFERENCES app.webhooks(id) ON DELETE CASCADE,
  delivery_id   app.ulid NOT NULL,
  at            timestamptz NOT NULL DEFAULT now(),
  event         text NOT NULL CHECK (event IN ('mail.received', 'mail.changed', 'mail.deleted',
                  'mail.resync', 'webhook.test')),
  messages      int NOT NULL DEFAULT 0 CHECK (messages >= 0),
  -- NULL when it was accepted; otherwise why not, from a fixed list.
  reason        text CHECK (reason IN ('status', 'gone', 'redirect', 'notAllowed', 'timeout',
                  'certificate', 'noConnection')),
  status        int CHECK (status BETWEEN 100 AND 999)
);
CREATE INDEX webhook_attempts_by_webhook ON app.webhook_attempts (user_id, webhook_id, id DESC);
ALTER TABLE app.webhook_attempts ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.webhook_attempts FORCE ROW LEVEL SECURITY;
CREATE POLICY webhook_attempts_isolation ON app.webhook_attempts
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

GRANT SELECT, INSERT, UPDATE, DELETE ON app.webhooks TO mailroom_app;
GRANT SELECT, INSERT, DELETE ON app.webhook_attempts TO mailroom_app;

-- +goose Down
DROP TABLE app.webhook_attempts;
DROP TABLE app.webhooks;
