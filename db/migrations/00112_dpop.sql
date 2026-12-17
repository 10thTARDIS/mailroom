-- SPDX-License-Identifier: AGPL-3.0-only
--
-- SENDER-CONSTRAINED APP TOKENS: DPoP (ADR-062, RFC 9449), server side.
--
-- EXPAND-ONLY (ADR-008): new nullable columns, one new table, a widened CHECK
-- and replaced function bodies that an older binary running mid-deploy cannot
-- trip over (it never writes dpop_jkt, so every old-shape row still satisfies
-- the new constraints, and it reads app.device_access_for_token's first three
-- columns by name).
--
--   1. app.sessions.dpop_jkt: the RFC 7638 thumbprint of the public key a device
--      was bound to at sign-in; NULL for an unbound device (and for a browser
--      session, which is never bound). One new revoked_reason, 'dpop_mismatch':
--      a refresh token presented with another key.
--   2. app.oauth_requests.dpop_jkt: the thumbprint the authorization request
--      carried (RFC 9449 section 10), read when the code is redeemed.
--   3. app.dpop_proofs: the replay cache, (user_id, jkt, jti) with a five-minute
--      expiry. user_id-led, FORCE RLS: the application role sees and writes its
--      own rows only; the sweep's owner policy sees expired rows only.
--   4. app.device_access_for_token also returns the device's dpop_jkt, so the
--      bearer gate knows whether a token needs a proof; app.sweep_sessions
--      reports the new reason, and app.sweep_oauth deletes expired proofs.
--
-- No change_log rows: sessions, requests and proofs are operational data, not
-- JMAP-visible objects (ADR-048 section 2).

-- +goose Up

-- 1. The device's key.
ALTER TABLE app.sessions ADD COLUMN dpop_jkt text;
ALTER TABLE app.sessions
  ADD CONSTRAINT sessions_dpop_jkt_app CHECK (dpop_jkt IS NULL OR (kind = 'app' AND char_length(dpop_jkt) = 43)),
  DROP CONSTRAINT sessions_revoked_reason_check,
  ADD CONSTRAINT sessions_revoked_reason_check CHECK (revoked_reason IN
    ('signed_out', 'signed_out_elsewhere', 'replaced', 'refused', 'expired', 'refresh_reuse', 'code_replay',
     'dpop_mismatch'));

-- 2. The authorization request's dpop_jkt.
ALTER TABLE app.oauth_requests ADD COLUMN dpop_jkt text;
ALTER TABLE app.oauth_requests
  ADD CONSTRAINT oauth_requests_dpop_jkt_shape CHECK (dpop_jkt IS NULL OR char_length(dpop_jkt) = 43);

-- 3. The replay cache.
CREATE TABLE app.dpop_proofs (
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  jkt        text NOT NULL,
  jti        text NOT NULL,
  expires_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, jkt, jti),
  CONSTRAINT dpop_proofs_shape CHECK (char_length(jkt) = 43 AND char_length(jti) BETWEEN 1 AND 256)
);
-- The sweep scans by age across users; it is not a request-path query.
CREATE INDEX dpop_proofs_by_expiry ON app.dpop_proofs (expires_at);
ALTER TABLE app.dpop_proofs ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.dpop_proofs FORCE ROW LEVEL SECURITY;
CREATE POLICY dpop_proofs_isolation ON app.dpop_proofs
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT ON app.dpop_proofs TO mailroom_app;
-- The sweep (app.sweep_oauth, a definer run with no identity) may see and delete
-- expired rows, and nothing else.
CREATE POLICY dpop_proofs_sweep_select ON app.dpop_proofs
  FOR SELECT TO mailroom_owner
  USING (expires_at < now());
CREATE POLICY dpop_proofs_sweep_delete ON app.dpop_proofs
  FOR DELETE TO mailroom_owner
  USING (expires_at < now());
GRANT SELECT, DELETE ON app.dpop_proofs TO mailroom_owner;

-- 4. The definers.

-- The bearer lookup now also says which key the device is bound to ('' for an
-- unbound device). A new column changes the return type, so the function is
-- replaced rather than altered; the grants and the owner are restated.
DROP FUNCTION app.device_access_for_token(bytea);
-- +goose StatementBegin
CREATE FUNCTION app.device_access_for_token(p_hash bytea)
RETURNS TABLE (session_id app.ulid, user_id app.ulid, last_checked_at timestamptz, dpop_jkt text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT s.id, s.user_id, s.last_checked_at, COALESCE(s.dpop_jkt, '')
    FROM app.device_tokens t
    JOIN app.sessions s ON s.id = t.session_id AND s.user_id = t.user_id
    JOIN app.users u ON u.id = t.user_id
   WHERE t.token_hash = p_hash
     AND t.kind = 'access'
     AND t.revoked_at IS NULL
     AND t.expires_at > now()
     AND s.kind = 'app'
     AND s.revoked_at IS NULL
     AND u.disabled_at IS NULL
     AND u.deleted_at IS NULL
     AND EXISTS (SELECT 1 FROM app.device_tokens r
                  WHERE r.session_id = s.id AND r.user_id = s.user_id AND r.kind = 'refresh'
                    AND r.revoked_at IS NULL AND r.expires_at > now())
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.device_access_for_token(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_access_for_token(bytea) TO mailroom_app;
ALTER FUNCTION app.device_access_for_token(bytea) OWNER TO mailroom_owner;

-- The session sweep reports the new reason too, zero included.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.sweep_sessions(p_now timestamptz)
RETURNS TABLE (reason text, deleted bigint)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  v_push_unseen  bigint;
  v_push_revoked bigint;
BEGIN
  -- Push subscriptions first, while their sessions still exist: counted apart,
  -- so "sessions swept" and "subscriptions swept" are never one number.
  -- push_unseen: the session was live and unseen for 45 days. push_revoked: a
  -- leftover of a session revoked before sign-out deleted its subscriptions.
  WITH gone AS (
    DELETE FROM app.push_subscriptions p USING app.sessions s
     WHERE p.session_id = s.id
       AND ((s.revoked_at IS NOT NULL AND s.revoked_at < p_now - interval '7 days')
         OR (s.revoked_at IS NULL AND s.last_seen_at < p_now - interval '45 days'))
    RETURNING (s.revoked_at IS NULL) AS unseen
  )
  SELECT count(*) FILTER (WHERE unseen), count(*) FILTER (WHERE NOT unseen)
    INTO v_push_unseen, v_push_revoked FROM gone;

  RETURN QUERY
  WITH gone AS (
    DELETE FROM app.sessions s
     WHERE (s.revoked_at IS NOT NULL AND s.revoked_at < p_now - interval '7 days')
        OR (s.revoked_at IS NULL AND s.last_seen_at < p_now - interval '45 days')
    RETURNING CASE WHEN s.revoked_at IS NULL THEN 'unseen' ELSE s.revoked_reason END AS why
  )
  SELECT k.why, count(g.why)::bigint
    FROM (VALUES ('signed_out'), ('signed_out_elsewhere'), ('replaced'),
                 ('refused'), ('expired'), ('refresh_reuse'), ('code_replay'), ('dpop_mismatch'), ('unseen')) AS k(why)
    LEFT JOIN gone g ON g.why = k.why
   GROUP BY k.why
  UNION ALL SELECT 'push_unseen', v_push_unseen
  UNION ALL SELECT 'push_revoked', v_push_revoked
  ORDER BY 1;
END
$$;
-- +goose StatementEnd

-- The OAuth sweep also deletes expired DPoP replay rows (one more kind, zero
-- included).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.sweep_oauth(p_now timestamptz, p_grace interval, p_limit int)
RETURNS TABLE (what text, deleted bigint)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  v_tokens   bigint;
  v_codes    bigint;
  v_requests bigint;
  v_cimd     bigint;
  v_clients  bigint;
  v_device   bigint;
  v_retry    bigint;
  v_dpop     bigint;
BEGIN
  WITH gone AS (
    DELETE FROM app.oauth_tokens t
     WHERE t.id IN (SELECT x.id FROM app.oauth_tokens x
                     WHERE x.expires_at < p_now - p_grace OR x.revoked_at < p_now - p_grace
                     LIMIT p_limit FOR UPDATE SKIP LOCKED)
    RETURNING 1)
  SELECT count(*) INTO v_tokens FROM gone;

  WITH gone AS (
    DELETE FROM app.device_tokens t
     WHERE t.id IN (SELECT x.id FROM app.device_tokens x
                     WHERE x.expires_at < p_now - p_grace OR x.revoked_at < p_now - p_grace
                     LIMIT p_limit)
    RETURNING 1)
  SELECT count(*) INTO v_device FROM gone;

  WITH erased AS (
    UPDATE app.device_tokens t SET retry_ct = NULL
     WHERE t.id IN (SELECT x.id FROM app.device_tokens x
                     WHERE x.retry_ct IS NOT NULL AND x.used_at < p_now - interval '60 seconds'
                     LIMIT p_limit)
    RETURNING 1)
  SELECT count(*) INTO v_retry FROM erased;

  -- DPoP replay rows past their five minutes. The owner policy shows only rows
  -- already expired at the wall clock, whatever p_now says.
  WITH gone AS (
    DELETE FROM app.dpop_proofs d
     WHERE (d.user_id, d.jkt, d.jti) IN (SELECT x.user_id, x.jkt, x.jti FROM app.dpop_proofs x
                                          WHERE x.expires_at < p_now
                                          LIMIT p_limit)
    RETURNING 1)
  SELECT count(*) INTO v_dpop FROM gone;

  WITH gone AS (
    DELETE FROM app.oauth_codes c
     WHERE c.id IN (SELECT x.id FROM app.oauth_codes x
                     WHERE x.expires_at < p_now - p_grace
                     LIMIT p_limit FOR UPDATE SKIP LOCKED)
    RETURNING 1)
  SELECT count(*) INTO v_codes FROM gone;

  WITH gone AS (
    DELETE FROM app.oauth_requests q
     WHERE q.id IN (SELECT x.id FROM app.oauth_requests x
                     WHERE x.expires_at < p_now - p_grace
                     LIMIT p_limit FOR UPDATE SKIP LOCKED)
    RETURNING 1)
  SELECT count(*) INTO v_requests FROM gone;

  WITH gone AS (
    DELETE FROM app.oauth_cimd_cache m
     WHERE m.client_id IN (SELECT x.client_id FROM app.oauth_cimd_cache x
                            WHERE x.expires_at < p_now
                            LIMIT p_limit FOR UPDATE SKIP LOCKED)
    RETURNING 1)
  SELECT count(*) INTO v_cimd FROM gone;

  -- A registration (unauthenticated, ADR-050 section 4) that no live grant used
  -- within 24 hours. One a live grant names is kept for as long as it lives.
  WITH gone AS (
    DELETE FROM app.oauth_clients c
     WHERE c.id IN (SELECT x.id FROM app.oauth_clients x
                     WHERE x.kind = 'registered'
                       AND x.created_at < p_now - interval '24 hours'
                       AND NOT EXISTS (SELECT 1 FROM app.api_keys k
                                        WHERE k.kind = 'oauth' AND k.revoked_at IS NULL AND k.oauth_client_id = x.id)
                     LIMIT p_limit FOR UPDATE SKIP LOCKED)
    RETURNING 1)
  SELECT count(*) INTO v_clients FROM gone;

  RETURN QUERY VALUES ('tokens'::text, v_tokens), ('codes'::text, v_codes),
                      ('requests'::text, v_requests), ('cimd'::text, v_cimd),
                      ('clients'::text, v_clients), ('device_tokens'::text, v_device),
                      ('device_retry'::text, v_retry), ('dpop_proofs'::text, v_dpop);
END
$$;
-- +goose StatementEnd

-- +goose Down
-- Forward-only (ADR-008); this exists for a clean test database. Devices ended
-- for a key mismatch are deleted so the narrower CHECK can be restored.
DROP FUNCTION IF EXISTS app.device_access_for_token(bytea);
-- +goose StatementBegin
CREATE FUNCTION app.device_access_for_token(p_hash bytea)
RETURNS TABLE (session_id app.ulid, user_id app.ulid, last_checked_at timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT s.id, s.user_id, s.last_checked_at
    FROM app.device_tokens t
    JOIN app.sessions s ON s.id = t.session_id AND s.user_id = t.user_id
    JOIN app.users u ON u.id = t.user_id
   WHERE t.token_hash = p_hash
     AND t.kind = 'access'
     AND t.revoked_at IS NULL
     AND t.expires_at > now()
     AND s.kind = 'app'
     AND s.revoked_at IS NULL
     AND u.disabled_at IS NULL
     AND u.deleted_at IS NULL
     AND EXISTS (SELECT 1 FROM app.device_tokens r
                  WHERE r.session_id = s.id AND r.user_id = s.user_id AND r.kind = 'refresh'
                    AND r.revoked_at IS NULL AND r.expires_at > now())
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.device_access_for_token(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_access_for_token(bytea) TO mailroom_app;
ALTER FUNCTION app.device_access_for_token(bytea) OWNER TO mailroom_owner;
DROP TABLE IF EXISTS app.dpop_proofs;
ALTER TABLE app.oauth_requests DROP CONSTRAINT IF EXISTS oauth_requests_dpop_jkt_shape,
  DROP COLUMN IF EXISTS dpop_jkt;
ALTER TABLE app.sessions NO FORCE ROW LEVEL SECURITY;
DELETE FROM app.sessions WHERE revoked_reason = 'dpop_mismatch';
ALTER TABLE app.sessions FORCE ROW LEVEL SECURITY;
ALTER TABLE app.sessions DROP CONSTRAINT IF EXISTS sessions_dpop_jkt_app,
  DROP CONSTRAINT IF EXISTS sessions_revoked_reason_check,
  ADD CONSTRAINT sessions_revoked_reason_check CHECK (revoked_reason IN
    ('signed_out', 'signed_out_elsewhere', 'replaced', 'refused', 'expired', 'refresh_reuse', 'code_replay')),
  DROP COLUMN IF EXISTS dpop_jkt;
