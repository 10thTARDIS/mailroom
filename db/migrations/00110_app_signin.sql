-- SPDX-License-Identifier: AGPL-3.0-only
--
-- FIRST-PARTY APP SIGN-IN AND DEVICE TOKENS (ADR-061, increment 1).
--
-- A device is a row in app.sessions with kind = 'app' whose credential is a
-- rotating pair of opaque tokens (app.device_tokens) instead of a cookie. This
-- migration adds only what that needs, and it is EXPAND-ONLY (ADR-008): new
-- nullable or defaulted columns, one new table, new functions, and widened
-- CHECKs / replaced function bodies that an older binary running mid-deploy
-- cannot trip over (it never writes an app row, a device token or an
-- app-class request or code, and every old-shape row still satisfies the new
-- constraints).
--
--   1. app.sessions.kind ('browser' | 'app'), token_hash nullable for an app
--      row (CHECK: kind = 'browser' exactly when there is a cookie hash), the
--      app row's client and device columns, and two new revoked_reason values.
--   2. app.session_for_token now also requires kind = 'browser': a device
--      session can never be presented as a cookie.
--   3. app.device_tokens: hashed mrd_ / mrdr_ tokens, user_id-led, FORCE RLS,
--      with the usual isolation policy for mailroom_app and NARROW policies
--      for mailroom_owner (not ADR-050's USING (true)): one per definer.
--   4. app.oauth_requests / app.oauth_codes learn a client class ('agent' or
--      'app'), and a request holds the device's own sealed provider tokens
--      until the code is redeemed. A code of class 'app' has no API key.
--   5. Definers (each narrow, owner-bound, documented where it is defined):
--        device_access_for_token   bearer resolution of an mrd_ token
--        device_presented_user     names the owner of a presented token
--        device_refresh_lock       locks a refresh token, WITHOUT stamping it
--        device_refresh_stamp      stamps it, once the caller has issued the pair
--        device_code_redeem        verify-before-burn for a class-'app' code
--        device_code_attach        records which device a redeemed code made
--        device_request_orphans / device_request_clear
--                                  provider tokens of requests nobody redeemed
--      and the replaced app.oauth_code_redeem (agent codes only),
--      app.sweep_sessions (two more reasons) and app.sweep_oauth (device
--      tokens).
--
-- No change_log rows: sessions, tokens, requests and codes are operational
-- data, not JMAP-visible objects (ADR-048 section 2).

-- +goose Up

-- 1. The session kind and the app row's columns.
ALTER TABLE app.sessions
  ADD COLUMN kind        text NOT NULL DEFAULT 'browser',
  ADD COLUMN client_id   text,
  ADD COLUMN client_name text,
  ADD COLUMN client_host text,
  ADD COLUMN device_name text,
  ADD COLUMN platform    text;
ALTER TABLE app.sessions ALTER COLUMN token_hash DROP NOT NULL;
ALTER TABLE app.sessions
  ADD CONSTRAINT sessions_kind_valid CHECK (kind IN ('browser', 'app')),
  ADD CONSTRAINT sessions_cookie_by_kind CHECK ((kind = 'browser') = (token_hash IS NOT NULL)),
  ADD CONSTRAINT sessions_app_columns CHECK (
    (kind = 'browser' AND client_id IS NULL AND client_name IS NULL AND client_host IS NULL
       AND device_name IS NULL AND platform IS NULL)
    OR (kind = 'app' AND client_id IS NOT NULL AND client_name IS NOT NULL AND client_host IS NOT NULL
       AND device_name IS NOT NULL AND platform IS NOT NULL
       AND char_length(client_id) <= 2048 AND char_length(client_name) <= 200
       AND char_length(client_host) <= 255 AND char_length(device_name) <= 100
       AND platform IN ('ios', 'android', 'macos', 'windows', 'linux', 'other'))),
  DROP CONSTRAINT sessions_revoked_reason_check,
  ADD CONSTRAINT sessions_revoked_reason_check CHECK (revoked_reason IN
    ('signed_out', 'signed_out_elsewhere', 'replaced', 'refused', 'expired', 'refresh_reuse', 'code_replay'));

-- 2. A device session is never a cookie session.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.session_for_token(p_hash bytea)
RETURNS TABLE (session_id app.ulid, user_id app.ulid, last_checked_at timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT s.id, s.user_id, s.last_checked_at
    FROM app.sessions s
    JOIN app.users u ON u.id = s.user_id
   WHERE s.token_hash = p_hash
     AND s.kind = 'browser'
     AND s.revoked_at IS NULL
     AND u.disabled_at IS NULL
     AND u.deleted_at IS NULL
$$;
-- +goose StatementEnd

-- 3. The device tokens.
CREATE TABLE app.device_tokens (
  id          app.ulid PRIMARY KEY,
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  session_id  app.ulid NOT NULL REFERENCES app.sessions(id) ON DELETE CASCADE,
  kind        text NOT NULL CHECK (kind IN ('access', 'refresh')),
  token_hash  bytea NOT NULL UNIQUE,
  expires_at  timestamptz NOT NULL,
  -- Refresh tokens only: when and from where it was used, the client's
  -- attempt_id, the new pair sealed for an idempotent retry (60 s, erased as
  -- soon as the successor is used), and the refresh token it was exchanged for.
  used_at      timestamptz,
  used_addr    text,
  attempt_id   text,
  retry_ct     bytea,
  successor_id app.ulid,
  revoked_at   timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT device_tokens_hash_is_sha256 CHECK (octet_length(token_hash) = 32),
  CONSTRAINT device_tokens_attempt_bounded CHECK (attempt_id IS NULL OR char_length(attempt_id) BETWEEN 16 AND 128),
  CONSTRAINT device_tokens_use_is_refresh CHECK (kind = 'refresh'
    OR (used_at IS NULL AND used_addr IS NULL AND attempt_id IS NULL AND retry_ct IS NULL AND successor_id IS NULL))
);
CREATE INDEX device_tokens_by_session ON app.device_tokens (user_id, session_id, kind, expires_at);
-- The sweep scans by age across users; it is not a request-path query.
CREATE INDEX device_tokens_by_expiry ON app.device_tokens (expires_at);
ALTER TABLE app.device_tokens ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.device_tokens FORCE ROW LEVEL SECURITY;
-- The application role: its own rows, and a new row only for one of its own
-- device (kind = 'app') sessions.
CREATE POLICY device_tokens_isolation ON app.device_tokens
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id()
    AND EXISTS (SELECT 1 FROM app.sessions s
                 WHERE s.id = device_tokens.session_id AND s.user_id = device_tokens.user_id AND s.kind = 'app'));
GRANT SELECT, INSERT ON app.device_tokens TO mailroom_app;
GRANT UPDATE (revoked_at, retry_ct) ON app.device_tokens TO mailroom_app;
-- The definers run as mailroom_owner, which FORCE binds too. Each policy below
-- is the row set ONE definer may touch, and no wider (the api_keys_token_lookup
-- pattern; ADR-050's USING (true) is deliberately not copied):
--   access lookup  device_access_for_token: a live access token of a live app row
--   refresh        device_refresh_lock / _stamp / the sweep's retry erasure: an
--                  unrevoked refresh token, SELECT and UPDATE
--   sweep          sweep_oauth: tokens past their grace, SELECT and DELETE (the
--                  SELECT policy is what lets the DELETE see any row)
-- There is no INSERT policy for the owner: the pair is inserted by the
-- application role, under its own isolation policy.
CREATE POLICY device_tokens_access_lookup ON app.device_tokens
  FOR SELECT TO mailroom_owner
  USING (kind = 'access' AND revoked_at IS NULL AND expires_at > now()
         AND EXISTS (SELECT 1 FROM app.sessions s
                      WHERE s.id = device_tokens.session_id AND s.kind = 'app' AND s.revoked_at IS NULL));
CREATE POLICY device_tokens_refresh_select ON app.device_tokens
  FOR SELECT TO mailroom_owner
  USING (kind = 'refresh' AND revoked_at IS NULL);
CREATE POLICY device_tokens_refresh_update ON app.device_tokens
  FOR UPDATE TO mailroom_owner
  USING (kind = 'refresh' AND revoked_at IS NULL)
  WITH CHECK (kind = 'refresh' AND revoked_at IS NULL);
CREATE POLICY device_tokens_sweep_select ON app.device_tokens
  FOR SELECT TO mailroom_owner
  USING (expires_at < now() - interval '7 days' OR revoked_at < now() - interval '7 days');
CREATE POLICY device_tokens_sweep_delete ON app.device_tokens
  FOR DELETE TO mailroom_owner
  USING (expires_at < now() - interval '7 days' OR revoked_at < now() - interval '7 days');
GRANT SELECT, UPDATE, DELETE ON app.device_tokens TO mailroom_owner;

-- 4. Request and code classes, and the device's own provider tokens.
ALTER TABLE app.oauth_requests
  ADD COLUMN client_class        text NOT NULL DEFAULT 'agent',
  ADD COLUMN device_name         text,
  ADD COLUMN platform            text,
  ADD COLUMN provider_checked_at timestamptz,
  ADD COLUMN provider_refresh_ct bytea,
  ADD COLUMN provider_id_token_ct bytea;
ALTER TABLE app.oauth_requests
  ADD CONSTRAINT oauth_requests_class_valid CHECK (client_class IN ('agent', 'app'));
GRANT UPDATE (provider_checked_at, provider_refresh_ct, provider_id_token_ct)
  ON app.oauth_requests TO mailroom_app;

ALTER TABLE app.oauth_codes ALTER COLUMN api_key_id DROP NOT NULL;
ALTER TABLE app.oauth_codes
  ADD COLUMN client_class text NOT NULL DEFAULT 'agent',
  ADD COLUMN request_id   app.ulid,
  ADD COLUMN session_id   app.ulid REFERENCES app.sessions(id) ON DELETE SET NULL;
ALTER TABLE app.oauth_codes
  ADD CONSTRAINT oauth_codes_class_valid CHECK (client_class IN ('agent', 'app')),
  ADD CONSTRAINT oauth_codes_key_by_class CHECK ((client_class = 'agent') = (api_key_id IS NOT NULL));

-- An agent redemption never sees a code of class 'app' (and an app code has no
-- API key to return).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION app.oauth_code_redeem(p_hash bytea, p_client_id text, p_redirect_uri text, p_challenge text)
RETURNS TABLE (id app.ulid, user_id app.ulid, api_key_id app.ulid, resource text, scopes text[], status text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  r app.oauth_codes%ROWTYPE;
  v_ok boolean;
  v_status text;
BEGIN
  SELECT * INTO r FROM app.oauth_codes c
   WHERE c.code_hash = p_hash AND c.user_id = app.current_user_id() AND c.client_class = 'agent' FOR UPDATE;
  IF NOT FOUND THEN
    RETURN;
  END IF;
  SELECT (u.disabled_at IS NULL AND u.deleted_at IS NULL) INTO v_ok FROM app.users u WHERE u.id = r.user_id;
  IF r.used_at IS NOT NULL THEN
    v_status := 'replay';
  ELSIF r.expires_at <= now() THEN
    v_status := 'expired';
  ELSIF NOT COALESCE(v_ok, false) THEN
    v_status := 'user';
  ELSIF r.client_id <> p_client_id THEN
    v_status := 'client';
  ELSIF r.redirect_uri <> p_redirect_uri THEN
    v_status := 'redirect';
  ELSIF r.code_challenge <> p_challenge THEN
    v_status := 'verifier';
  ELSE
    -- Every check passed: only now is the code used up.
    UPDATE app.oauth_codes c SET used_at = now() WHERE c.id = r.id;
    v_status := 'redeemed';
  END IF;
  RETURN QUERY SELECT r.id, r.user_id, r.api_key_id, r.resource, r.scopes, v_status;
END
$$;
-- +goose StatementEnd

-- 5. The device definers.

-- Bearer authentication for an mrd_ access token (ADR-061 section 3): the
-- api_key_for_token shape. Before any identity exists, the SHA-256 of a
-- presented token maps to (session_id, user_id, last_checked_at) for an access
-- token that is unrevoked and unexpired, whose session is an APP session that is
-- unrevoked and not expired (an unrevoked, unexpired refresh token exists: "the
-- newest refresh token is expired or revoked" means the device is over), and
-- whose user can still sign in. Nothing else leaves.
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

-- Names the owner (and device) of a presented live device token, either kind,
-- so /oauth/revoke and the refresh grant can open the user's own transaction.
-- Read-only; ids and the token's kind, nothing else.
-- +goose StatementBegin
CREATE FUNCTION app.device_presented_user(p_hash bytea)
RETURNS TABLE (user_id app.ulid, session_id app.ulid, kind text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT t.user_id, t.session_id, t.kind
    FROM app.device_tokens t
   WHERE t.token_hash = p_hash
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.device_presented_user(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_presented_user(bytea) TO mailroom_app;
ALTER FUNCTION app.device_presented_user(bytea) OWNER TO mailroom_owner;

-- Locks one of the CALLER'S refresh tokens FOR UPDATE and classifies it,
-- WITHOUT stamping it (ADR-061 section 4): the caller checks the provider
-- first, and stamps with device_refresh_stamp in the same transaction. Status:
--   live     unused, unexpired, device and user fine
--   retry    used, but presented again with the SAME attempt_id within 60 seconds
--            while the pair it produced is still unused: the caller returns the
--            sealed pair (retry_ct)
--   reuse    used, anything else: the caller revokes the whole device
--   expired  past its 30 days
--   revoked  the device is not a live app session
--   user     the user can no longer sign in
-- Only unrevoked refresh tokens are visible (the policy), so an unknown and a
-- revoked token are both "no row".
-- +goose StatementBegin
CREATE FUNCTION app.device_refresh_lock(p_hash bytea, p_attempt text)
RETURNS TABLE (token_id app.ulid, user_id app.ulid, session_id app.ulid, expires_at timestamptz,
               used_at timestamptz, used_addr text, retry_ct bytea, last_checked_at timestamptz, status text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  r app.device_tokens%ROWTYPE;
  s app.sessions%ROWTYPE;
  v_ok boolean;
  v_status text;
  v_retry bytea;
BEGIN
  SELECT * INTO r FROM app.device_tokens t
   WHERE t.token_hash = p_hash AND t.kind = 'refresh' AND t.user_id = app.current_user_id() FOR UPDATE;
  IF NOT FOUND THEN
    RETURN;
  END IF;
  SELECT * INTO s FROM app.sessions x WHERE x.id = r.session_id AND x.user_id = r.user_id AND x.kind = 'app';
  SELECT (u.disabled_at IS NULL AND u.deleted_at IS NULL) INTO v_ok FROM app.users u WHERE u.id = r.user_id;
  IF s.id IS NULL OR s.revoked_at IS NOT NULL THEN
    v_status := 'revoked';
  ELSIF NOT COALESCE(v_ok, false) THEN
    v_status := 'user';
  ELSIF r.used_at IS NOT NULL THEN
    IF p_attempt IS NOT NULL AND r.attempt_id = p_attempt
       AND r.used_at > now() - interval '60 seconds' AND r.retry_ct IS NOT NULL
       AND EXISTS (SELECT 1 FROM app.device_tokens n
                    WHERE n.id = r.successor_id AND n.user_id = r.user_id AND n.used_at IS NULL AND n.revoked_at IS NULL) THEN
      v_status := 'retry';
      v_retry := r.retry_ct;
    ELSE
      v_status := 'reuse';
    END IF;
  ELSIF r.expires_at <= now() THEN
    v_status := 'expired';
  ELSE
    v_status := 'live';
  END IF;
  -- A session that is not visible (revoked) has no last_checked_at: say "never".
  RETURN QUERY SELECT r.id, r.user_id, r.session_id, r.expires_at, r.used_at, r.used_addr, v_retry,
                      COALESCE(s.last_checked_at, 'epoch'::timestamptz), v_status;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.device_refresh_lock(bytea, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_refresh_lock(bytea, text) TO mailroom_app;
ALTER FUNCTION app.device_refresh_lock(bytea, text) OWNER TO mailroom_owner;

-- Stamps the refresh token device_refresh_lock returned as 'live', in the same
-- transaction that issued its successor pair: used_at, the client's attempt_id,
-- the address, the sealed pair for a retry and the successor's id. It also erases
-- the predecessor's retry_ct, which is no longer redeemable once its successor is
-- used. Returns false (and writes nothing) unless the token is still the
-- caller's, unrevoked, unused and unexpired, on a live app session.
-- +goose StatementBegin
CREATE FUNCTION app.device_refresh_stamp(p_id app.ulid, p_attempt text, p_addr text, p_retry_ct bytea, p_successor app.ulid)
RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  v_n bigint;
BEGIN
  UPDATE app.device_tokens t
     SET used_at = now(), attempt_id = p_attempt, used_addr = p_addr, retry_ct = p_retry_ct, successor_id = p_successor
   WHERE t.id = p_id AND t.user_id = app.current_user_id() AND t.kind = 'refresh'
     AND t.used_at IS NULL AND t.revoked_at IS NULL AND t.expires_at > now()
     AND EXISTS (SELECT 1 FROM app.sessions s
                  WHERE s.id = t.session_id AND s.user_id = t.user_id AND s.kind = 'app' AND s.revoked_at IS NULL);
  GET DIAGNOSTICS v_n = ROW_COUNT;
  IF v_n <> 1 THEN
    RETURN false;
  END IF;
  UPDATE app.device_tokens p SET retry_ct = NULL
   WHERE p.user_id = app.current_user_id() AND p.successor_id = p_id AND p.retry_ct IS NOT NULL;
  RETURN true;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.device_refresh_stamp(app.ulid, text, text, bytea, app.ulid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_refresh_stamp(app.ulid, text, text, bytea, app.ulid) TO mailroom_app;
ALTER FUNCTION app.device_refresh_stamp(app.ulid, text, text, bytea, app.ulid) OWNER TO mailroom_owner;

-- Redeems a code of class 'app', verify-before-burn (ADR-050 section 11, ADR-061
-- section 4): the same checks and statuses as oauth_code_redeem, stamped only
-- when every one passed, matching only the caller's own class-'app' codes. A
-- replay also returns the device the first redemption created, so the caller can
-- revoke it.
-- +goose StatementBegin
CREATE FUNCTION app.device_code_redeem(p_hash bytea, p_client_id text, p_redirect_uri text, p_challenge text)
RETURNS TABLE (id app.ulid, user_id app.ulid, request_id app.ulid, session_id app.ulid, resource text, status text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  r app.oauth_codes%ROWTYPE;
  v_ok boolean;
  v_status text;
BEGIN
  SELECT * INTO r FROM app.oauth_codes c
   WHERE c.code_hash = p_hash AND c.user_id = app.current_user_id() AND c.client_class = 'app' FOR UPDATE;
  IF NOT FOUND THEN
    RETURN;
  END IF;
  SELECT (u.disabled_at IS NULL AND u.deleted_at IS NULL) INTO v_ok FROM app.users u WHERE u.id = r.user_id;
  IF r.used_at IS NOT NULL THEN
    v_status := 'replay';
  ELSIF r.expires_at <= now() THEN
    v_status := 'expired';
  ELSIF NOT COALESCE(v_ok, false) THEN
    v_status := 'user';
  ELSIF r.client_id <> p_client_id THEN
    v_status := 'client';
  ELSIF r.redirect_uri <> p_redirect_uri THEN
    v_status := 'redirect';
  ELSIF r.code_challenge <> p_challenge THEN
    v_status := 'verifier';
  ELSE
    UPDATE app.oauth_codes c SET used_at = now() WHERE c.id = r.id;
    v_status := 'redeemed';
  END IF;
  RETURN QUERY SELECT r.id, r.user_id, r.request_id, r.session_id, r.resource, v_status;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.device_code_redeem(bytea, text, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_code_redeem(bytea, text, text, text) TO mailroom_app;
ALTER FUNCTION app.device_code_redeem(bytea, text, text, text) OWNER TO mailroom_owner;

-- Records which device a redeemed code created, so a replay can end it. Only the
-- caller's own class-'app' code, already used, not yet attached.
-- +goose StatementBegin
CREATE FUNCTION app.device_code_attach(p_code app.ulid, p_session app.ulid)
RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  v_n bigint;
BEGIN
  UPDATE app.oauth_codes c SET session_id = p_session
   WHERE c.id = p_code AND c.user_id = app.current_user_id() AND c.client_class = 'app'
     AND c.used_at IS NOT NULL AND c.session_id IS NULL;
  GET DIAGNOSTICS v_n = ROW_COUNT;
  RETURN v_n = 1;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.device_code_attach(app.ulid, app.ulid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_code_attach(app.ulid, app.ulid) TO mailroom_app;
ALTER FUNCTION app.device_code_attach(app.ulid, app.ulid) OWNER TO mailroom_owner;

-- Authorization requests of class 'app' that were never redeemed but still hold
-- the device's sealed provider refresh token (ADR-061 section 1 step 8): expired
-- more than five minutes ago (a code lives 60 seconds past the request, so a
-- redeemable one is never listed). The sweep revokes each at the provider
-- (RFC 7009), then clears it with device_request_clear. Ids and ciphertext.
-- +goose StatementBegin
CREATE FUNCTION app.device_request_orphans(p_now timestamptz, p_limit int)
RETURNS TABLE (request_id app.ulid, user_id app.ulid, refresh_ct bytea)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT q.id, q.user_id, q.provider_refresh_ct
    FROM app.oauth_requests q
   WHERE q.client_class = 'app' AND q.provider_refresh_ct IS NOT NULL
     AND q.expires_at < p_now - interval '5 minutes'
     AND q.expires_at < now() - interval '5 minutes'
   ORDER BY q.expires_at
   LIMIT p_limit
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.device_request_orphans(timestamptz, int) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_request_orphans(timestamptz, int) TO mailroom_app;
ALTER FUNCTION app.device_request_orphans(timestamptz, int) OWNER TO mailroom_owner;

-- +goose StatementBegin
CREATE FUNCTION app.device_request_clear(p_request app.ulid)
RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  v_n bigint;
BEGIN
  UPDATE app.oauth_requests q SET provider_refresh_ct = NULL, provider_id_token_ct = NULL
   WHERE q.id = p_request AND q.client_class = 'app' AND q.expires_at < now() - interval '5 minutes';
  GET DIAGNOSTICS v_n = ROW_COUNT;
  RETURN v_n = 1;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION app.device_request_clear(app.ulid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_request_clear(app.ulid) TO mailroom_app;
ALTER FUNCTION app.device_request_clear(app.ulid) OWNER TO mailroom_owner;

-- The session sweep reports the two new reasons too, zero included.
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
                 ('refused'), ('expired'), ('refresh_reuse'), ('code_replay'), ('unseen')) AS k(why)
    LEFT JOIN gone g ON g.why = k.why
   GROUP BY k.why
  UNION ALL SELECT 'push_unseen', v_push_unseen
  UNION ALL SELECT 'push_revoked', v_push_revoked
  ORDER BY 1;
END
$$;
-- +goose StatementEnd

-- The OAuth sweep also deletes device tokens past the grace period and erases
-- the sealed pair of a refresh token used more than 60 seconds ago (the
-- idempotent-retry window is enforced by device_refresh_lock's predicate; this
-- erases the ciphertext). Two more kinds, zero included.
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
                      ('device_retry'::text, v_retry);
END
$$;
-- +goose StatementEnd

-- +goose Down
-- Not reversible once an app row exists: a Down that restored NOT NULL on
-- token_hash would have to delete the device sessions first. Mailroom's
-- migrations are forward-only (ADR-008); this exists for a clean test database.
DROP FUNCTION IF EXISTS app.device_request_clear(app.ulid);
DROP FUNCTION IF EXISTS app.device_request_orphans(timestamptz, int);
DROP FUNCTION IF EXISTS app.device_code_attach(app.ulid, app.ulid);
DROP FUNCTION IF EXISTS app.device_code_redeem(bytea, text, text, text);
DROP FUNCTION IF EXISTS app.device_refresh_stamp(app.ulid, text, text, bytea, app.ulid);
DROP FUNCTION IF EXISTS app.device_refresh_lock(bytea, text);
DROP FUNCTION IF EXISTS app.device_presented_user(bytea);
DROP FUNCTION IF EXISTS app.device_access_for_token(bytea);
DROP TABLE IF EXISTS app.device_tokens;
ALTER TABLE app.sessions NO FORCE ROW LEVEL SECURITY;
DELETE FROM app.sessions WHERE kind = 'app';
ALTER TABLE app.sessions FORCE ROW LEVEL SECURITY;
ALTER TABLE app.oauth_codes NO FORCE ROW LEVEL SECURITY;
DELETE FROM app.oauth_codes WHERE client_class = 'app';
ALTER TABLE app.oauth_codes FORCE ROW LEVEL SECURITY;
ALTER TABLE app.oauth_requests NO FORCE ROW LEVEL SECURITY;
DELETE FROM app.oauth_requests WHERE client_class = 'app';
ALTER TABLE app.oauth_requests FORCE ROW LEVEL SECURITY;
ALTER TABLE app.oauth_codes DROP CONSTRAINT IF EXISTS oauth_codes_key_by_class,
  DROP CONSTRAINT IF EXISTS oauth_codes_class_valid,
  DROP COLUMN IF EXISTS session_id, DROP COLUMN IF EXISTS request_id, DROP COLUMN IF EXISTS client_class;
ALTER TABLE app.oauth_codes ALTER COLUMN api_key_id SET NOT NULL;
ALTER TABLE app.oauth_requests DROP CONSTRAINT IF EXISTS oauth_requests_class_valid,
  DROP COLUMN IF EXISTS provider_id_token_ct, DROP COLUMN IF EXISTS provider_refresh_ct,
  DROP COLUMN IF EXISTS provider_checked_at, DROP COLUMN IF EXISTS platform,
  DROP COLUMN IF EXISTS device_name, DROP COLUMN IF EXISTS client_class;
ALTER TABLE app.sessions DROP CONSTRAINT IF EXISTS sessions_app_columns,
  DROP CONSTRAINT IF EXISTS sessions_cookie_by_kind, DROP CONSTRAINT IF EXISTS sessions_kind_valid,
  DROP CONSTRAINT IF EXISTS sessions_revoked_reason_check,
  ADD CONSTRAINT sessions_revoked_reason_check CHECK (revoked_reason IN
    ('signed_out', 'signed_out_elsewhere', 'replaced', 'refused', 'expired'));
ALTER TABLE app.sessions ALTER COLUMN token_hash SET NOT NULL;
ALTER TABLE app.sessions DROP COLUMN IF EXISTS platform, DROP COLUMN IF EXISTS device_name,
  DROP COLUMN IF EXISTS client_host, DROP COLUMN IF EXISTS client_name, DROP COLUMN IF EXISTS client_id,
  DROP COLUMN IF EXISTS kind;
