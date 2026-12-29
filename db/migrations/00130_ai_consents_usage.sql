-- SPDX-License-Identifier: AGPL-3.0-only
--
-- THE OPTIONAL AI TIER (#353, ADR-068): what a person agreed to, and what was used.
--
-- app.ai_consents: a person turned AI help on, with one provider. At most one row per
-- person is in force (withdrawn_at IS NULL); no such row is off. It keeps the host and
-- the model the person was shown: for a provider outside the operator's network it
-- counts only while both are still the same.
--
-- app.ai_usage: one row per call to a provider, and what Activity lists. It is written
-- BEFORE the call with the tokens it may use, which is what keeps two calls from both
-- taking the last of the day's limit; the answer is filled in after. A row left
-- 'pending' means Mailroom stopped first, and its reservation stands. Never content.
--
-- Neither has change_log rows: they are private records of this server, not
-- JMAP-visible objects. app.ai_providers and users.quota_llm_daily_tokens, which
-- nothing ever used, are dropped in a later release.
--
-- EXPAND-ONLY (ADR-008).

-- +goose Up
CREATE TABLE app.ai_consents (
  id           app.ulid PRIMARY KEY,
  user_id      app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  provider     text NOT NULL CHECK (length(provider) BETWEEN 1 AND 60),
  host         text NOT NULL CHECK (length(host) BETWEEN 1 AND 260),
  model        text NOT NULL CHECK (length(model) BETWEEN 1 AND 200),
  is_external  boolean NOT NULL,
  given_at     timestamptz NOT NULL DEFAULT now(),
  withdrawn_at timestamptz
);
CREATE UNIQUE INDEX ai_consents_in_force ON app.ai_consents (user_id) WHERE withdrawn_at IS NULL;
ALTER TABLE app.ai_consents ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.ai_consents FORCE ROW LEVEL SECURITY;
CREATE POLICY ai_consents_isolation ON app.ai_consents
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
-- A record of what was agreed to: only its end is filled in.
GRANT SELECT, INSERT, UPDATE (withdrawn_at) ON app.ai_consents TO mailroom_app;

CREATE TABLE app.ai_usage (
  id           app.ulid PRIMARY KEY,
  user_id      app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  provider     text NOT NULL CHECK (length(provider) BETWEEN 1 AND 60),
  is_external  boolean NOT NULL,
  feature      text NOT NULL CHECK (length(feature) BETWEEN 1 AND 40),
  messages     integer NOT NULL CHECK (messages >= 0),
  tokens       bigint NOT NULL CHECK (tokens >= 0),
  outcome      text NOT NULL DEFAULT 'pending'
               CHECK (outcome IN ('pending', 'ok', 'failed', 'cancelled')),
  created_at   timestamptz NOT NULL DEFAULT now(),
  finished_at  timestamptz,
  CONSTRAINT ai_usage_finished CHECK ((outcome = 'pending') = (finished_at IS NULL))
);
CREATE INDEX ai_usage_by_user ON app.ai_usage (user_id, created_at DESC, id DESC);
ALTER TABLE app.ai_usage ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.ai_usage FORCE ROW LEVEL SECURITY;
CREATE POLICY ai_usage_isolation ON app.ai_usage
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT, UPDATE (tokens, outcome, finished_at) ON app.ai_usage TO mailroom_app;

-- +goose Down
DROP TABLE IF EXISTS app.ai_usage;
DROP TABLE IF EXISTS app.ai_consents;
