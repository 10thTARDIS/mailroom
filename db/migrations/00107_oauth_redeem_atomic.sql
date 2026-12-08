-- SPDX-License-Identifier: AGPL-3.0-only
--
-- OAuth TOKEN ENDPOINT: VERIFY BEFORE YOU STAMP, AND STAMP WITH THE ISSUE (ADR-050
-- section 10, #210).
--
-- Two ordering flaws in the token endpoint:
--
--  1. app.oauth_code_consume marked a code used on its FIRST presentation,
--     before the client, redirect URI and PKCE verifier were checked. A leaked
--     code presented with a wrong verifier used the code up, and the real
--     client's redemption then read as a replay and revoked its family.
--  2. app.oauth_refresh_consume stamped the refresh token used in one
--     transaction and the new pair was inserted in a second. A fault between the
--     two made the client's retry look like refresh-token reuse.
--
-- The fix is a different shape, not a different order inside the same function:
-- the lookup and the stamp are separate steps now, and the stamp runs INSIDE the
-- user's own transaction, the same one that issues the new tokens.
--
--   oauth_presented_user(kind, hash)  names the owner of a presented secret (the
--                                     token endpoint has no user until it does)
--   oauth_code_redeem(...)            locks the code, verifies, stamps ONLY when
--                                     every check passed
--   oauth_refresh_redeem(hash)        locks the refresh token, stamps a live one
--
-- The two redeem functions require the caller's identity to be the row's owner
-- (app.current_user_id()), so another user's transaction finds nothing. Called
-- inside a user transaction that then fails, the stamp rolls back with it.
--
-- EXPAND-ONLY (ADR-008): three new functions. oauth_code_consume and
-- oauth_refresh_consume are LEFT IN PLACE and no longer called by this release;
-- an older binary that is still running during a rolling deploy calls them. They
-- are dropped in a later contract step.

-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION app.oauth_presented_user(p_kind text, p_hash bytea)
RETURNS app.ulid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT c.user_id FROM app.oauth_codes c WHERE p_kind = 'code' AND c.code_hash = p_hash
  UNION ALL
  SELECT t.user_id FROM app.oauth_tokens t WHERE p_kind = 'refresh' AND t.kind = 'refresh' AND t.token_hash = p_hash
  LIMIT 1
$$;
REVOKE ALL ON FUNCTION app.oauth_presented_user(text, bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.oauth_presented_user(text, bytea) TO mailroom_app;
ALTER FUNCTION app.oauth_presented_user(text, bytea) OWNER TO mailroom_owner;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION app.oauth_code_redeem(p_hash bytea, p_client_id text, p_redirect_uri text, p_challenge text)
RETURNS TABLE (id app.ulid, user_id app.ulid, api_key_id app.ulid, resource text, scopes text[], status text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  r app.oauth_codes%ROWTYPE;
  v_ok boolean;
  v_status text;
BEGIN
  SELECT * INTO r FROM app.oauth_codes c
   WHERE c.code_hash = p_hash AND c.user_id = app.current_user_id() FOR UPDATE;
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
REVOKE ALL ON FUNCTION app.oauth_code_redeem(bytea, text, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.oauth_code_redeem(bytea, text, text, text) TO mailroom_app;
ALTER FUNCTION app.oauth_code_redeem(bytea, text, text, text) OWNER TO mailroom_owner;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION app.oauth_refresh_redeem(p_hash bytea)
RETURNS TABLE (id app.ulid, user_id app.ulid, api_key_id app.ulid, family_id app.ulid, resource text,
               scopes text[], expires_at timestamptz, revoked boolean, reuse boolean, user_ok boolean,
               stamped boolean)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  r app.oauth_tokens%ROWTYPE;
  v_ok boolean;
  v_stamp boolean;
BEGIN
  SELECT * INTO r FROM app.oauth_tokens t
   WHERE t.token_hash = p_hash AND t.kind = 'refresh' AND t.user_id = app.current_user_id() FOR UPDATE;
  IF NOT FOUND THEN
    RETURN;
  END IF;
  SELECT (u.disabled_at IS NULL AND u.deleted_at IS NULL) INTO v_ok FROM app.users u WHERE u.id = r.user_id;
  v_stamp := COALESCE(v_ok, false) AND r.revoked_at IS NULL AND r.used_at IS NULL AND r.expires_at > now();
  IF v_stamp THEN
    UPDATE app.oauth_tokens t SET used_at = now() WHERE t.id = r.id;
  END IF;
  RETURN QUERY SELECT r.id, r.user_id, r.api_key_id, r.family_id, r.resource, r.scopes, r.expires_at,
                      r.revoked_at IS NOT NULL, r.used_at IS NOT NULL, COALESCE(v_ok, false), v_stamp;
END
$$;
REVOKE ALL ON FUNCTION app.oauth_refresh_redeem(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.oauth_refresh_redeem(bytea) TO mailroom_app;
ALTER FUNCTION app.oauth_refresh_redeem(bytea) OWNER TO mailroom_owner;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION IF EXISTS app.oauth_refresh_redeem(bytea);
DROP FUNCTION IF EXISTS app.oauth_code_redeem(bytea, text, text, text);
DROP FUNCTION IF EXISTS app.oauth_presented_user(text, bytea);
