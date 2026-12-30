-- SPDX-License-Identifier: AGPL-3.0-only

-- ============================================================================
-- Mailroom — canonical Postgres schema (v0.1, targets spec v0.4)
-- ============================================================================
-- Assumptions:
--   * PostgreSQL 16+ (identity columns, FORCE RLS, jsonb, citext).
--   * IDs are ULIDs generated app-side (26-char Crockford base32), per ADR D7.
--   * All timestamps are timestamptz, UTC.
--   * This file is the reference DDL; the migration tool (ADR D8) owns the
--     real evolution history. CI must apply this file to a clean PG 16 and
--     run the RLS negative-test suite against it.
--   * NOT YET VALIDATED against a live server (authored offline) — the first
--     CI job to write is "psql -f schema.sql on scratch DB".
--
-- Invariants enforced by convention + tests (not expressible in pure DDL):
--   * Every mutation of a JMAP-visible object (messages, mailboxes, labels,
--     threads, identities, contacts, submissions) MUST append a change_log
--     row in the same transaction. Enforced by the store layer + tests;
--     optional hardening later via constraint triggers.
--   * The app obtains connections only through the tx wrapper, which SETs
--     mailroom.user_id (see app.current_user_id below).
-- ============================================================================

BEGIN;

CREATE EXTENSION IF NOT EXISTS citext;

-- ----------------------------------------------------------------------------
-- 0. Roles
-- ----------------------------------------------------------------------------
-- mailroom_owner : owns all objects; used ONLY by migrations. Never the app.
--
--                  ⚠ IT CAN LOG IN, WHATEVER THE `NOLOGIN` BELOW SUGGESTS
--                  (#309). Migrations connect AS this role, so every real
--                  deployment does `ALTER ROLE mailroom_owner LOGIN PASSWORD …`
--                  once, and the guarded CREATE ROLE below never re-applies —
--                  so the attribute sticks forever. Live: rolcanlogin = t.
--                  scripts/integration-test.sh creates it WITH LOGIN for
--                  exactly that reason, which is the honest shape.
--
--                  WHAT ACTUALLY PROTECTS THIS ROLE is therefore NOT the
--                  absence of a login. It is that mailroom_owner is
--                  NOT a superuser and does NOT hold BYPASSRLS, so FORCE ROW
--                  LEVEL SECURITY binds it like anyone else, and the only
--                  policies written FOR it are the two narrow ones the definer
--                  functions need (users_subject_lookup, jobs_dispatcher_owner).
--                  A credential-holder connecting as this role gets those two
--                  surfaces and nothing more — no mail content, because no
--                  policy on any mail table names mailroom_owner.
--
-- mailroom_app   : the application role. NOT the owner, no BYPASSRLS, so
--                  FORCE ROW LEVEL SECURITY applies to it.
-- mailroom_admin : admin-plane role. Gets privileges on user management and
--                  operational tables ONLY — deliberately NO grants on mail
--                  content tables. "Admin can't read mail" (spec §10) is
--                  implemented as the absence of grants + RLS, and audited.
-- mailroom_wkd   : owns ONE function — the anonymous WKD lookup — and NOTHING
--                  else. It exists precisely so that it owns no tables: a
--                  SECURITY DEFINER running as a table OWNER can never be
--                  narrowed, because an owner must keep full privileges or
--                  foreign-key cascades fail. See migration 00035 / #266 for
--                  the three attempts that established this the hard way.
--
-- (CREATE ROLE is cluster-level; guarded so the file is re-runnable.)
DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'mailroom_owner') THEN
    -- NOLOGIN is the SEED value, not a property of the installation: a fresh
    -- cluster gets a role with no password and no way in, and the deployment
    -- then grants it LOGIN so migrations can connect. See the note above — this
    -- statement runs exactly once, so it never takes LOGIN back.
    CREATE ROLE mailroom_owner NOLOGIN;
  END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'mailroom_app') THEN
    CREATE ROLE mailroom_app NOLOGIN;
  END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'mailroom_admin') THEN
    CREATE ROLE mailroom_admin NOLOGIN;
  END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'mailroom_wkd') THEN
    CREATE ROLE mailroom_wkd NOLOGIN;
  END IF;
  -- ALTER FUNCTION ... OWNER TO requires the current owner to hold SET
  -- membership of the target role (see the WKD block near app.user_keys).
  -- ⚠ Creating the role is NOT enough: in PostgreSQL 16 a CREATEROLE role gets
  -- ADMIN OPTION on what it creates, not SET membership, so this GRANT is
  -- load-bearing and must be attempted every time. Only insufficient_privilege
  -- is swallowed — the case where a superuser pre-created the role, which is
  -- what docs/backup-restore-runbook.md instructs before a pg_restore. See
  -- migration 00035 for both failures this shape prevents.
  BEGIN
    EXECUTE 'GRANT mailroom_wkd TO mailroom_owner';
  EXCEPTION WHEN insufficient_privilege THEN
    NULL;
  END;
END $$;

-- ----------------------------------------------------------------------------
-- 1. Schema, domains, helper functions
-- ----------------------------------------------------------------------------
CREATE SCHEMA IF NOT EXISTS app AUTHORIZATION mailroom_owner;

-- ⚠ NO FUNCTION IN app IS BORN PUBLIC-EXECUTABLE (migration 00037, #309).
--
-- PostgreSQL grants EXECUTE to PUBLIC on every new function by default. All
-- eight SECURITY DEFINERs in this file carry their own `REVOKE ALL ON FUNCTION
-- … FROM PUBLIC` immediately after their definition, and every one of them was
-- verified present — but that is a convention enforced by review. A NINTH
-- definer written without the boilerplate would be executable by anyone who can
-- connect, and nothing would say so.
--
-- This default ACL makes it structural instead: the boilerplate below each
-- function becomes belt-and-braces rather than the only control.
--
-- ⚠ THERE IS NO `IN SCHEMA app` HERE, AND ITS ABSENCE IS THE WHOLE STATEMENT.
-- The schema-scoped spelling — `ALTER DEFAULT PRIVILEGES FOR ROLE … IN SCHEMA
-- app REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC` — is a SILENT NO-OP on
-- PostgreSQL 16. Measured, not assumed: it records nothing in pg_default_acl,
-- and a function created afterwards still comes out with proacl NULL and
-- has_function_privilege('public', …) = true. A schema-scoped default ACL is
-- purely ADDITIVE — it is merged on top of acldefault(), which for functions
-- always contains PUBLIC EXECUTE — so a revoke has nothing to subtract from.
-- The GLOBAL form is the one PostgreSQL's own documentation shows, and it is
-- the one that works: pg_default_acl gets a defaclnamespace = 0 row and the
-- next function is born {mailroom_owner=X/mailroom_owner}, PUBLIC absent.
--
-- FOR ROLE mailroom_owner explicitly, not "the current role": migrations run as
-- mailroom_owner in production and scripts/integration-test.sh applies this file
-- as mailroom_owner, but scripts/migrate-check.sh applies it as the bootstrap
-- superuser. Naming the role pins WHOSE default this is in all three, instead of
-- silently attaching it to whoever happened to run the file. (It follows that in
-- a superuser-applied database the default does not bind, because the functions
-- are then owned by that superuser — the same CI blind spot #266 was about, and
-- the reason the assertion for this lives in the integration lane, which applies
-- this file as mailroom_owner.)
--
-- ⚠ ORDERING IS LOAD-BEARING AND IT IS DELIBERATE THAT THIS COMES FIRST. It
-- applies to functions created AFTER it, so putting it at the end of the file
-- would leave everything above born PUBLIC-executable and a schema.sql-built
-- database would disagree with a migrations-built one — a divergence pg_dump
-- --no-privileges cannot show, so migrate-check would never catch it. Placing it
-- here costs one explicit grant, immediately below.
ALTER DEFAULT PRIVILEGES FOR ROLE mailroom_owner
  REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;

-- ULID: 26 chars, Crockford base32 (no I, L, O, U).
CREATE DOMAIN app.ulid AS text
  CHECK (VALUE ~ '^[0-9A-HJKMNP-TV-Z]{26}$');

-- SHA-256 content hash, raw bytes.
CREATE DOMAIN app.sha256 AS bytea
  CHECK (octet_length(VALUE) = 32);

-- The RLS anchor. Reads the per-transaction setting installed by the tx
-- wrapper. missing_ok=true => NULL when unset => every policy evaluates to
-- NULL => row invisible. FAIL CLOSED: no identity, no rows.
CREATE OR REPLACE FUNCTION app.current_user_id() RETURNS app.ulid
LANGUAGE sql STABLE PARALLEL SAFE AS $$
  SELECT NULLIF(current_setting('mailroom.user_id', true), '')::app.ulid
$$;
-- ⚠ THE ONE FUNCTION THAT MUST BE EXECUTABLE BY THE ROLES THAT RUN QUERIES, and
-- the reason the default-privilege revoke above needs an explicit exception.
-- Almost every RLS policy in this file calls it, and a policy expression is
-- evaluated with the privileges of the role running the query — so without these
-- grants EVERY policy fails with `permission denied for function
-- current_user_id` and the application cannot read one row. Named roles rather
-- than PUBLIC: a role added later must be granted deliberately, and the failure
-- if it is not is immediate, total and loud rather than subtle.
--
-- It is SECURITY INVOKER (no DEFINER here, correctly): it reads one GUC the
-- caller itself set and fails closed to NULL, so it grants no visibility of its
-- own — the grant is a calling right, not a privilege.
REVOKE ALL ON FUNCTION app.current_user_id() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.current_user_id()
  TO mailroom_owner, mailroom_app, mailroom_admin, mailroom_wkd;

-- ⚠ FOREIGN KEYS AND RLS: A SINGLE-COLUMN FK IS A CROSS-USER EXISTENCE ORACLE.
-- Read this before adding one (Forgejo #311 item 3).
--
-- PostgreSQL runs a foreign key's referential-integrity check with the
-- privileges of the REFERENCED table's owner, and that check BYPASSES RLS. So
-- for an FK that names only `(id)`:
--
--   * user A inserts a child row carrying `user_id = A`, which satisfies the
--     WITH CHECK on the child table, but naming a parent id that belongs to B;
--   * the RI check looks for that parent WITHOUT the RLS predicate, finds B's
--     row, and PERMITS the insert.
--
-- The difference between "insert succeeded" and SQLSTATE 23503 therefore tells
-- the caller whether an id exists in SOME tenant. 42 FKs in this file have that
-- shape today — messages.thread_id, attachments.message_id,
-- message_labels.{message_id,label_id,applied_by_rule_id},
-- message_provenance.{message_id,account_id,mailbox_id},
-- identities.default_key_id, and others.
--
-- WHY THIS IS ACCEPTED RATHER THAN FIXED. It leaks the existence of a SPECIFIC,
-- ALREADY-KNOWN id and never any content. Ids are 128-bit crypto/rand ULIDs
-- (internal/store/store.go), so they cannot be enumerated — an attacker who can
-- already name a foreign id has learned nothing they did not have. Closing it
-- means composite FKs including user_id everywhere, a very wide migration for a
-- leak with no practical reach.
--
-- CONTRAST, and the shape to copy when it matters: app.attachments references
-- app.blobs on the COMPOSITE `(user_id, content_hash)`. That FK cannot be an
-- oracle, because the parent lookup is already scoped to the caller's own rows.
--
-- So: single-column FK = deliberate, and the property above is what you are
-- choosing. If a new table's ids are ever guessable, or the parent's existence
-- is itself sensitive, use the composite form.

-- Enumerations ---------------------------------------------------------------
CREATE TYPE app.user_role        AS ENUM ('user', 'admin');
CREATE TYPE app.identity_kind    AS ENUM ('fixed', 'domain_wildcard');
CREATE TYPE app.object_type      AS ENUM ('Email', 'Mailbox', 'Thread',
                                          'Identity', 'EmailSubmission',
                                          'Contact', 'Label', 'Rule', 'Key',
                                          'Account', 'RemoteAllow',
                                          'ComposeSnippet', 'SavedSearch',
                                          'CategoryTab',
                                          'Area', 'DeskPreferences',
                                          'ClientPreferences', 'SetupRun',
                                          'OutOfOffice', 'ServerFilters',
                                          'AddressBook', 'AddressBookAccount',
                                          'ContactGroup',
                                          'CalendarAccount', 'Calendar');
-- The Gmail-style category tabs (migration 00028, #219). A closed vocabulary:
-- a tab is only useful if something can decide it and the decider is code, so a
-- sixth tab needs a release regardless of how it is stored.
CREATE TYPE app.category_tab   AS ENUM ('primary', 'social', 'promotions',
                                        'updates', 'forums');
-- Which surface asked (migration 00046, #442's client_preferences). A closed
-- vocabulary for the same reason app.category_tab is one.
CREATE TYPE app.client_family AS ENUM ('web', 'phone', 'desktop');
CREATE TYPE app.change_op        AS ENUM ('created', 'updated', 'destroyed');
CREATE TYPE app.job_state        AS ENUM ('pending', 'running', 'done',
                                          'failed', 'dead');
-- 'suppressed' (ADR-028, migration 00056) is TERMINAL and never claimed: it is
-- what an intent becomes on an ingest-only account, forming a countable ledger
-- of every change Mailroom would have made to a mailbox it must not touch.
-- Lifting the mode does NOT drain it; replay is an explicit --apply command.
-- 'discarded' (ADR-028 A3, migration 00099) is the operator's decision never to
-- replay a ledger row: TERMINAL, never claimed, and not a failure ('dead' is).
CREATE TYPE app.intent_state     AS ENUM ('pending', 'inflight', 'applied',
                                          'dead', 'suppressed', 'discarded');
CREATE TYPE app.key_kind         AS ENUM ('pgp', 'smime');
CREATE TYPE app.dsn_action       AS ENUM ('failed', 'delayed', 'delivered',
                                          'relayed', 'expanded');
CREATE TYPE app.provenance_state AS ENUM ('live', 'stale_uidvalidity');

-- ----------------------------------------------------------------------------
-- 2. Users (admin-plane table — the ONE table mailroom_admin can write)
-- ----------------------------------------------------------------------------
CREATE TABLE app.users (
  id            app.ulid PRIMARY KEY,
  oidc_subject  text NOT NULL UNIQUE,          -- Authentik subject claim
  email         citext NOT NULL UNIQUE,        -- login/display email
  display_name  text NOT NULL DEFAULT '',
  role          app.user_role NOT NULL DEFAULT 'user',
  -- quotas: enforced defaults (spec §10); admin UI may lag
  quota_storage_bytes   bigint NOT NULL DEFAULT 107374182400, -- 100 GiB
  quota_sync_connections int   NOT NULL DEFAULT 4,
  quota_llm_daily_tokens bigint NOT NULL DEFAULT 0,           -- 0 = disabled
  created_at    timestamptz NOT NULL DEFAULT now(),
  disabled_at   timestamptz,
  deleted_at    timestamptz                     -- soft; hard delete is a job
);
ALTER TABLE app.users ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.users FORCE ROW LEVEL SECURITY;

-- App plane: a user sees exactly their own row.
CREATE POLICY users_self ON app.users
  FOR SELECT TO mailroom_app
  USING (id = app.current_user_id());
-- Admin plane: full management, but via the admin role only.
CREATE POLICY users_admin_all ON app.users
  FOR ALL TO mailroom_admin
  USING (true) WITH CHECK (true);

-- Login-time subject → user id lookup (mailroom#19). RLS blocks a lookup by
-- oidc_subject as mailroom_app before any identity is set (no identity ⇒ no
-- rows), so login resolves the user through this narrow SECURITY DEFINER — the
-- SAME pattern as app.dequeue_due_jobs (data-model §5): an owner-run function
-- with a tight signature that exposes exactly one id, never mail content.
--
-- The definer runs as its owner mailroom_owner, and FORCE ROW LEVEL SECURITY
-- applies to the owner too, so without a policy for it the function would see
-- zero rows and no one could ever log in (the same subtlety as
-- jobs_dispatcher_owner, mailroom#16). users_subject_lookup IS that narrow
-- surface made explicit: SELECT visibility of app.users for mailroom_owner.
--
-- ⚠ THIS COMMENT USED TO SAY mailroom_owner WAS "a NOLOGIN role reachable only
-- through the definer function", AND THAT IS FALSE OF EVERY DEPLOYMENT (#309):
-- migrations connect as it, so it has LOGIN. The policy below is therefore
-- reachable by anyone holding that credential, not only through this function.
-- That is acceptable, and it is worth saying WHY rather than restating the
-- wrong reassurance: what this policy exposes is app.users — ids, subjects,
-- emails, quotas — and NOT ONE mail-content table names mailroom_owner in any
-- policy, so the role's reach ends here and at jobs_dispatcher_owner. The
-- protection is the narrowness of these two policies plus the role being
-- non-superuser and non-BYPASSRLS, never the absence of a login.
CREATE POLICY users_subject_lookup ON app.users
  FOR SELECT TO mailroom_owner
  USING (true);

-- The DELETE half of that owner surface (migration 00040, #54).
--
-- ⚠ WITHOUT THIS A HARD DELETE IS A SILENT NO-OP. An owner holds DELETE
-- implicitly — which is why information_schema reports a grant this file never
-- writes — so nothing raises a permission error; FORCE ROW LEVEL SECURITY just
-- filters the statement to zero rows and DELETE reports success.
--
-- ⚠ AND IT IS LOAD-BEARING ONLY TOGETHER WITH users_subject_lookup ABOVE. A
-- `DELETE ... WHERE` needs its rows SELECTABLE under RLS, not merely deletable:
-- with this policy and no owner SELECT policy, the delete removes zero rows
-- again. Narrowing users_subject_lookup silently breaks hard delete, which is
-- why internal/store/delete_policy_integration_test.go asserts the pair on
-- app.users itself.
CREATE POLICY users_owner_delete ON app.users
  FOR DELETE TO mailroom_owner
  USING (true);

COMMENT ON POLICY users_owner_delete ON app.users IS
  'Lets the table owner actually delete a user. Without it FORCE ROW LEVEL '
  'SECURITY filters the statement to zero rows and DELETE reports success — a '
  'silent no-op, because an owner holds DELETE implicitly and no permission '
  'error is raised. Works only in combination with users_subject_lookup, which '
  'gives the owner the SELECT visibility a DELETE ... WHERE requires (#54).';

-- ⚠ `SET search_path = app, pg_temp` — THE TERMINATOR IS THE POINT, and it is on
-- all eight definers in this file (migration 00037, #309).
--
-- PostgreSQL searches pg_temp FIRST for any relation that is not
-- schema-qualified, whatever the search_path says, UNLESS pg_temp appears in the
-- path explicitly — in which case it is searched exactly where it is written.
-- Putting it LAST therefore demotes it behind app. mailroom_app can create
-- temporary objects (PUBLIC holds TEMP on the database, `datacl` includes
-- `=Tc/postgres`), so without this a definer body containing one unqualified
-- `FROM users` would read the caller's `pg_temp.users` instead — the classic
-- definer hijack.
--
-- Zero-risk today, and that is exactly why it is worth closing: every relation
-- reference in all eight bodies IS schema-qualified, verified against the live
-- `pg_get_functiondef`. But that is a property enforced by review, and one
-- future unqualified reference reintroduces the whole class. With the terminator
-- it is enforced by the planner instead. (Unqualified FUNCTIONS and OPERATORS —
-- `now()`, `lower()`, `split_part()` — were never at risk: pg_temp is never
-- implicitly searched for those.)
CREATE OR REPLACE FUNCTION app.user_id_for_subject(p_subject text)
RETURNS app.ulid
LANGUAGE sql SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT id FROM app.users
   WHERE oidc_subject = p_subject
     AND disabled_at IS NULL
     AND deleted_at IS NULL
$$;
REVOKE ALL ON FUNCTION app.user_id_for_subject(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.user_id_for_subject(text) TO mailroom_app;
-- Pin the definer deterministically (same reason as app.dequeue_due_jobs): if a
-- superuser applied the schema, an unpinned function would be owned by that
-- superuser and bypass RLS, hiding the production semantics where the definer is
-- the non-superuser mailroom_owner and IS subject to RLS.
ALTER FUNCTION app.user_id_for_subject(text) OWNER TO mailroom_owner;
-- mailroom_owner holds this implicitly in production (it owns app.users); the
-- explicit grant makes the definer path work in CI/dev where the table is owned
-- by the bootstrap superuser instead.
GRANT SELECT ON app.users TO mailroom_owner;

-- Boot-time operator provisioning (mailroom#24). mailroom_app has SELECT on
-- app.users and nothing else — scoped by users_self to its own row — so it
-- cannot INSERT a user, and at boot there is no identity to scope anything to
-- anyway. The server provisions its single configured operator through this one
-- narrow SECURITY DEFINER, run inside a SystemTx.
--
-- users_provision_insert is the INSERT half of the owner surface that
-- users_subject_lookup opened for SELECT: without it, FORCE ROW LEVEL SECURITY
-- would silently reject the definer's INSERT (the definer runs as mailroom_owner
-- and is itself subject to RLS — the jobs_dispatcher_owner subtlety again).
--
-- The candidate id is generated APP-side (ADR-007) and passed in; the function
-- returns the pre-existing id when the subject is already known, so calling it
-- on every boot is idempotent — it never duplicates a user and never mutates an
-- existing row (no email rewrite, no un-disabling). Get-or-create, nothing more.
--
-- Privilege note: this lets mailroom_app create a users row (role defaults to
-- 'user'; the signature offers no way to request 'admin') and learn one id. It is
-- not an escalation — mailroom_app can already assume any user id it knows via
-- SET mailroom.user_id — and it exposes no mail content.
CREATE POLICY users_provision_insert ON app.users
  FOR INSERT TO mailroom_owner
  WITH CHECK (true);

CREATE OR REPLACE FUNCTION app.provision_user(p_id app.ulid, p_subject text, p_email text)
RETURNS app.ulid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  v_id app.ulid;
BEGIN
  SELECT id INTO v_id FROM app.users WHERE oidc_subject = p_subject;
  IF v_id IS NOT NULL THEN
    RETURN v_id;
  END IF;

  INSERT INTO app.users (id, oidc_subject, email)
       VALUES (p_id, p_subject, p_email)
  ON CONFLICT (oidc_subject) DO NOTHING
    RETURNING id INTO v_id;

  -- Lost a race with a concurrent provision of the same subject: the row now
  -- exists and its id — not our candidate — is the user's identity.
  IF v_id IS NULL THEN
    SELECT id INTO v_id FROM app.users WHERE oidc_subject = p_subject;
  END IF;

  RETURN v_id;
END;
$$;
REVOKE ALL ON FUNCTION app.provision_user(app.ulid, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.provision_user(app.ulid, text, text) TO mailroom_app;
-- Pin the definer deterministically (same reason as app.user_id_for_subject).
ALTER FUNCTION app.provision_user(app.ulid, text, text) OWNER TO mailroom_owner;
-- Implicit in production (mailroom_owner owns app.users); explicit so the
-- definer path also works in CI/dev, where the bootstrap superuser owns it.
GRANT INSERT ON app.users TO mailroom_owner;

-- OIDC multi-user provisioning (mailroom#98). App-binding is the access gate:
-- ANY subject that completes the OIDC flow is provisioned on first login, and its
-- role is re-evaluated on EVERY login from the token's group membership.
-- app.upsert_login is that get-or-create-and-refresh (app.provision_user stays for
-- the boot-time dev-auth operator). It FAILS CLOSED on a disabled/soft-deleted
-- subject — returns NULL, mutates nothing — so such a user cannot log back in, the
-- same rule app.user_id_for_subject enforces. Its role argument is the one place
-- role is set from a verified token, which is deliberate and not an RLS escalation
-- (mailroom_app can already assume any user id via SET mailroom.user_id, and the
-- admin role governs the app plane, never RLS).
--
-- users_login_update is the UPDATE half of the owner surface that
-- users_provision_insert opened for INSERT and users_subject_lookup for SELECT:
-- without it, FORCE ROW LEVEL SECURITY silently rejects the definer's UPDATE (the
-- definer runs as mailroom_owner and is itself subject to RLS).
CREATE POLICY users_login_update ON app.users
  FOR UPDATE TO mailroom_owner
  USING (true) WITH CHECK (true);

CREATE OR REPLACE FUNCTION app.upsert_login(
  p_id app.ulid, p_subject text, p_email text, p_display_name text, p_role text
) RETURNS app.ulid
LANGUAGE plpgsql SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  v_id       app.ulid;
  v_disabled timestamptz;
  v_deleted  timestamptz;
BEGIN
  SELECT id, disabled_at, deleted_at
    INTO v_id, v_disabled, v_deleted
    FROM app.users
   WHERE oidc_subject = p_subject;

  IF v_id IS NOT NULL THEN
    -- A disabled or soft-deleted user may not log in: refuse (NULL) and leave
    -- the row untouched.
    IF v_disabled IS NOT NULL OR v_deleted IS NOT NULL THEN
      RETURN NULL;
    END IF;
    -- Existing, enabled user: refresh the identity fields and re-apply the role
    -- so group changes take effect on this login.
    UPDATE app.users
       SET email        = p_email,
           display_name = p_display_name,
           role         = p_role::app.user_role
     WHERE id = v_id;
    RETURN v_id;
  END IF;

  INSERT INTO app.users (id, oidc_subject, email, display_name, role)
       VALUES (p_id, p_subject, p_email, p_display_name, p_role::app.user_role)
  ON CONFLICT (oidc_subject) DO NOTHING
    RETURNING id INTO v_id;

  -- Lost a race with a concurrent first login of the same subject: the row now
  -- exists and its id — not our candidate — is the user's identity. Honor the
  -- disabled/deleted rule on that row too.
  IF v_id IS NULL THEN
    SELECT id INTO v_id FROM app.users
     WHERE oidc_subject = p_subject
       AND disabled_at IS NULL
       AND deleted_at IS NULL;
  END IF;

  RETURN v_id;
END;
$$;
REVOKE ALL ON FUNCTION app.upsert_login(app.ulid, text, text, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.upsert_login(app.ulid, text, text, text, text) TO mailroom_app;
-- Pin the definer deterministically (same reason as app.user_id_for_subject).
ALTER FUNCTION app.upsert_login(app.ulid, text, text, text, text) OWNER TO mailroom_owner;
-- Implicit in production (mailroom_owner owns app.users); explicit so the definer
-- path also works in CI/dev, where the bootstrap superuser owns it.
GRANT UPDATE ON app.users TO mailroom_owner;

-- Per-user fan-out of the background loops (sync, indexer, Trash purge) needs the
-- set of enabled users. RLS blocks mailroom_app from listing app.users (users_self
-- scopes it to one row; a SystemTx has no identity), so it comes through this
-- narrow definer, exposing user IDS only — never mail. Same owner-pinned pattern.
CREATE OR REPLACE FUNCTION app.active_user_ids()
RETURNS SETOF app.ulid
LANGUAGE sql SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT id FROM app.users
   WHERE disabled_at IS NULL
     AND deleted_at IS NULL
   ORDER BY id
$$;
REVOKE ALL ON FUNCTION app.active_user_ids() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.active_user_ids() TO mailroom_app;
ALTER FUNCTION app.active_user_ids() OWNER TO mailroom_owner;

-- Disable / re-enable a user (migration 00091): the one supported way to set
-- app.users.disabled_at. The outcome is a closed set the operator CLI prints:
-- not_found, disabled, already_disabled, enabled, already_enabled, last_enabled
-- (the last enabled user is never disabled). p_ref is a user id or an email.
CREATE OR REPLACE FUNCTION app.set_user_disabled(p_ref text, p_disabled boolean)
RETURNS TABLE (out_id app.ulid, out_email text, outcome text)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  v_id       app.ulid;
  v_email    text;
  v_disabled timestamptz;
  v_others   int;
BEGIN
  PERFORM pg_advisory_xact_lock(hashtext('mailroom.set_user_disabled'));

  SELECT u.id, u.email::text, u.disabled_at
    INTO v_id, v_email, v_disabled
    FROM app.users u
   -- An id is matched as an id (any case, as ulid.Parse accepts), anything
   -- else as an email; each side is unique, so at most one row can match.
   WHERE (CASE WHEN upper(btrim(p_ref)) ~ '^[0-9A-HJKMNP-TV-Z]{26}$'
               THEN u.id::text = upper(btrim(p_ref))
               ELSE lower(u.email::text) = lower(btrim(p_ref)) END)
     AND u.deleted_at IS NULL;

  IF v_id IS NULL THEN
    RETURN QUERY SELECT NULL::app.ulid, NULL::text, 'not_found'::text;
    RETURN;
  END IF;

  IF p_disabled THEN
    IF v_disabled IS NOT NULL THEN
      RETURN QUERY SELECT v_id, v_email, 'already_disabled'::text;
      RETURN;
    END IF;
    SELECT count(*) INTO v_others FROM app.users u
     WHERE u.id <> v_id AND u.disabled_at IS NULL AND u.deleted_at IS NULL;
    IF v_others = 0 THEN
      RETURN QUERY SELECT v_id, v_email, 'last_enabled'::text;
      RETURN;
    END IF;
    UPDATE app.users u SET disabled_at = now() WHERE u.id = v_id;
    RETURN QUERY SELECT v_id, v_email, 'disabled'::text;
  ELSE
    IF v_disabled IS NULL THEN
      RETURN QUERY SELECT v_id, v_email, 'already_enabled'::text;
      RETURN;
    END IF;
    UPDATE app.users u SET disabled_at = NULL WHERE u.id = v_id;
    RETURN QUERY SELECT v_id, v_email, 'enabled'::text;
  END IF;
END;
$$;
REVOKE ALL ON FUNCTION app.set_user_disabled(text, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.set_user_disabled(text, boolean) TO mailroom_app;
ALTER FUNCTION app.set_user_disabled(text, boolean) OWNER TO mailroom_owner;

-- ----------------------------------------------------------------------------
-- 3. Per-user change sequencing (drives JMAP state strings)
-- ----------------------------------------------------------------------------
-- One counter row per (user, type). Writers take a row lock via
-- UPDATE ... RETURNING, which serializes sequence allocation per user+type —
-- correct and plenty fast at ≤ ~24 users. (A per-user hot row is the known
-- cost; revisit only if contention is ever measured.)
CREATE TABLE app.change_seq (
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  object_type app.object_type NOT NULL,
  last_seq    bigint NOT NULL DEFAULT 0,
  PRIMARY KEY (user_id, object_type)
);
ALTER TABLE app.change_seq ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.change_seq FORCE ROW LEVEL SECURITY;
CREATE POLICY change_seq_isolation ON app.change_seq
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- The change log itself: the single ordered stream consumed by JMAP /changes,
-- the search indexer, and client sync cursors (spec §13/§14).
CREATE TABLE app.change_log (
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  object_type app.object_type NOT NULL,
  seq         bigint NOT NULL,
  object_id   app.ulid NOT NULL,
  op          app.change_op NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  -- A Mailbox `updated` row that only says the mailbox's counts may have moved
  -- (migration 00090, ADR-052, #115): Mailbox/changes names just the count
  -- properties in `updatedProperties` when every row for a mailbox in the
  -- window is one. Declared last to match the column order the migration
  -- produces (ADD COLUMN appends); migrate-check diffs the two schemas.
  counts_only boolean NOT NULL DEFAULT false,
  PRIMARY KEY (user_id, object_type, seq)
);
-- /changes scans: (user, type, seq > since) — covered by the PK.
-- Collapse step needs per-object lookups within the scanned range only.
ALTER TABLE app.change_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.change_log FORCE ROW LEVEL SECURITY;
CREATE POLICY change_log_isolation ON app.change_log
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- Compaction floor: /changes requests with sinceState older than this floor
-- return cannotCalculateChanges (client refetches via /query). One row per
-- (user, type), advanced by the compaction job.
CREATE TABLE app.change_floor (
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  object_type app.object_type NOT NULL,
  floor_seq   bigint NOT NULL DEFAULT 0,
  PRIMARY KEY (user_id, object_type)
);
ALTER TABLE app.change_floor ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.change_floor FORCE ROW LEVEL SECURITY;
CREATE POLICY change_floor_isolation ON app.change_floor
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- ----------------------------------------------------------------------------
-- 4. Accounts, identities, mailboxes
-- ----------------------------------------------------------------------------
CREATE TABLE app.accounts (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  name          text NOT NULL,
  provider_profile text NOT NULL DEFAULT 'generic',  -- 'migadu', 'gmail', ...
  imap_host     text NOT NULL,
  imap_port     int  NOT NULL DEFAULT 993,
  smtp_host     text NOT NULL,
  smtp_port     int  NOT NULL DEFAULT 465,
  auth_kind     text NOT NULL DEFAULT 'password',    -- 'password' | 'oauth2'
  -- credentials: AEAD blob under the user's credentials DEK (spec §9)
  credentials_ct  bytea NOT NULL,
  credentials_dek app.ulid NOT NULL,                 -- key id in crypto svc
  envelope_ver  smallint NOT NULL DEFAULT 1,
  -- outbound ledger configuration (spec §5): provider daily cap
  outbound_daily_quota int NOT NULL DEFAULT 100,
  sync_enabled  boolean NOT NULL DEFAULT true,
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- presentation: user-chosen color for a unified inbox (NULL = none), spec §12
  color         text,
  -- INGEST-ONLY MODE (ADR-028, #521). false = this account syncs normally but
  -- Mailroom never constructs an IMAPWriter for it, so it CANNOT mutate the
  -- remote mailbox. Orthogonal to sync_enabled above (which gates the whole
  -- pass, ingest included) and to mailboxes.sync_scope (per-mailbox, pull-side
  -- only, and never read by the writeback path).
  --
  -- ⚠ KEEP THIS LAST. `ALTER TABLE ... ADD COLUMN` appends (migration 00056),
  -- and scripts/migrate-check.sh compares column ORDER between this file and
  -- the migration chain. Moving it up beside sync_enabled, where it reads
  -- better, is a DRIFT failure whose diff is one line moving.
  writeback_enabled boolean NOT NULL DEFAULT true,
  -- PER-ACCOUNT PUSH (#59, migration 00061): false = new mail in this account
  -- sends no Web Push to any device. KEEP LAST, for writeback_enabled's reason.
  notify_push   boolean NOT NULL DEFAULT true,
  UNIQUE (user_id, name)
);
ALTER TABLE app.accounts ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.accounts FORCE ROW LEVEL SECURITY;
CREATE POLICY accounts_isolation ON app.accounts
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- Per-account sync-health telemetry (spec §12 account-health panel). One row per
-- account records the sync runner's last-pass outcome. Like app.outbound_ledger
-- this is OPERATIONAL state, NOT a JMAP-visible object: a write here appends no
-- change_log row and it is read on demand (Account/getHealth), never synced.
CREATE TABLE app.account_sync_status (
  account_id           app.ulid PRIMARY KEY REFERENCES app.accounts(id) ON DELETE CASCADE,
  user_id              app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  last_attempt_at      timestamptz,
  last_success_at      timestamptz,
  last_error           text,
  last_error_at        timestamptz,
  consecutive_failures int NOT NULL DEFAULT 0,
  updated_at           timestamptz NOT NULL DEFAULT now(),
  -- The download budget's meter (#52, ADR-047, migration 00079): a rolling
  -- 24 hours, as a ring of 25 one-hour buckets of message-body bytes
  -- (hour-since-epoch mod 25; 25 so the window is conservative by up to one
  -- hour, never short) and the start of the hour last written.
  -- Declared last to match the column order migration 00079 produces.
  download_hour        timestamptz,
  download_hours       bigint[],
  -- Receive-only (#52 increment 6, migration 00080): the provider refuses to
  -- take mail from the account as a policy ('smtp_auth_disabled' = Microsoft
  -- 5.7.139) and since when; NULL = it can send. Declared last to match the
  -- column order migration 00080 produces.
  send_blocked_code    text,
  send_blocked_at      timestamptz,
  -- Gmail sync setup and the census-first result (#3, migration 00108): the
  -- system mailboxes Gmail did not list on the last pass (stable codes, rewritten
  -- every pass) and the size report taken before the first import. Declared
  -- last to match the column order migration 00108 produces.
  gmail_setup          text[] NOT NULL DEFAULT '{}',
  gmail_setup_at       timestamptz,
  gmail_census         jsonb,
  gmail_census_at      timestamptz
);
ALTER TABLE app.account_sync_status ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.account_sync_status FORCE ROW LEVEL SECURITY;
CREATE POLICY account_sync_status_isolation ON app.account_sync_status
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX account_sync_status_user ON app.account_sync_status (user_id, account_id);

CREATE TABLE app.identities (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id    app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  kind          app.identity_kind NOT NULL DEFAULT 'fixed',
  -- fixed:           address = 'me@example.com', domain = NULL
  -- domain_wildcard: address = NULL, domain = 'example.com'
  --                  (validates any derived From under that domain — spec §5)
  address       citext,
  domain        citext,
  display_name  text NOT NULL DEFAULT '',
  signature_html text NOT NULL DEFAULT '',
  default_key_id app.ulid,                    -- FK added after app.user_keys
  enabled       boolean NOT NULL DEFAULT true,
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- LAST, because migration 00031 adds it with ALTER TABLE ADD COLUMN and
  -- pg_dump emits columns in physical order — a tidier position here would
  -- read as drift to scripts/migrate-check.sh.
  wkd_hash      text,
  -- The right to send ended for good (#17, ADR-084). Set only for an identity made for a
  -- disposable address, or one that followed from it.
  revoked_at    timestamptz,
  CONSTRAINT identities_revoked_is_off CHECK (revoked_at IS NULL OR NOT enabled),
  CHECK ( (kind = 'fixed'           AND address IS NOT NULL AND domain IS NULL)
       OR (kind = 'domain_wildcard' AND address IS NULL     AND domain IS NOT NULL) )
);
ALTER TABLE app.identities ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.identities FORCE ROW LEVEL SECURITY;
CREATE POLICY identities_isolation ON app.identities
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE UNIQUE INDEX identities_fixed_uq
  ON app.identities (user_id, address) WHERE kind = 'fixed';
-- WKD publication (migration 00031, #48). See that migration for why the hash
-- is a stored column and why this index does not lead with user_id.
CREATE INDEX identities_wkd_hash ON app.identities (wkd_hash) WHERE wkd_hash IS NOT NULL;
-- TO mailroom_wkd, not mailroom_owner (migration 00035, #266): the definer now
-- runs as a role that owns no tables, which is what makes its column grants
-- mean anything. FORCE ROW LEVEL SECURITY applies to it the same way.
CREATE POLICY identities_wkd_lookup ON app.identities
  FOR SELECT TO mailroom_wkd
  USING (wkd_hash IS NOT NULL AND enabled);

COMMENT ON COLUMN app.identities.wkd_hash IS
  'z-base-32(SHA-1(lowercased local part)) of this identity''s address, per '
  'draft-koch-openpgp-webkey-service rev 21. Computed by internal/wkd and set '
  'when the identity''s key is PUBLISHED. NULL means not published, which is '
  'also what makes the row invisible to the anonymous WKD lookup policy.';
CREATE UNIQUE INDEX identities_wildcard_uq
  ON app.identities (user_id, domain) WHERE kind = 'domain_wildcard';

CREATE TABLE app.mailboxes (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id    app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  imap_name     text NOT NULL,                -- raw IMAP mailbox name (UTF-7 decoded)
  display_name  text NOT NULL,
  special_use   text,                         -- RFC 6154: \Sent, \Trash, ... or manual mapping
  uidvalidity   bigint NOT NULL DEFAULT 0,
  last_seen_uid bigint NOT NULL DEFAULT 0,
  highest_modseq bigint NOT NULL DEFAULT 0,
  -- PERMANENTFLAGS probe (spec §6): can this mailbox store user keywords?
  -- Recorded ONLY from a read-write SELECT (the writeback session's), because
  -- a server answers the sync pass's EXAMINE with an empty PERMANENTFLAGS
  -- (#740). false until Mailroom has written to the mailbox at least once.
  accepts_keywords boolean NOT NULL DEFAULT false,
  subscribed    boolean NOT NULL DEFAULT true,
  -- 'full' = poll, verify and reap this mailbox; 'off' = do not look at it at all.
  -- An 'off' mailbox is skipped before SELECT (internal/mailsync/engine.go) and is
  -- therefore never a reap candidate either, so its already-synced mail is FROZEN
  -- rather than deleted: "we are not looking" must never become "the mailbox is
  -- empty". A third value 'headers' was advertised here for a long time and never
  -- implemented — it behaved as 'full', i.e. as its own opposite — and is now
  -- refused by the CHECK below; implementing it needs an ADR, because a
  -- headers-only message has no raw bytes and so cannot have a content hash
  -- (ADR-001). See migration 00026.
  sync_scope    text NOT NULL DEFAULT 'full'
                  CONSTRAINT mailboxes_sync_scope_known CHECK (sync_scope IN ('full', 'off')),
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- Cadence cursor for the expunge reaper (mailroom#86, internal/mailsync): when
  -- this mailbox's live UID set was last diffed against its provenance rows.
  -- NULL = never reaped. Internal sync bookkeeping like the cursors above, NOT a
  -- JMAP-visible Mailbox property, so writing it appends no change_log row.
  last_reaped_at timestamptz,
  -- "FOLDERS FEED THE DESK" (migration 00046, #446): mail with live provenance
  -- here counts as unactioned exactly like INBOX, for AreaSummary's live-mail
  -- predicate (areas_resolve.go). A Mailbox property rather than an areas-side
  -- table, because it answers a question about THIS MAILBOX that has nothing
  -- to do with which area a message falls into once it counts.
  --
  -- Declared last to match the column order migration 00046 produces (ADD
  -- COLUMN appends); migrate-check diffs the two schemas and order counts.
  feeds_desk    boolean NOT NULL DEFAULT false,
  -- SKIP-UNCHANGED BASELINES (migration 00058, #620). LIST-STATUS reports each
  -- folder's UIDVALIDITY, UIDNEXT, MESSAGES and HIGHESTMODSEQ in the one LIST a
  -- pass already sends; these are what the engine compares them against.
  --   poll_*      — UIDNEXT/MESSAGES as the POLL's SELECT saw them (beside the
  --                 uidvalidity/highest_modseq cursors above): equal => the
  --                 SELECT would find nothing, so it is skipped.
  --   observed_*  — the four numbers as the last LIVE-UID OBSERVATION saw them,
  --                 written only in the transaction that stamps a real one.
  --                 ⚠ The observation's baseline, NOT the poll's: a poll whose
  --                 FETCH silently lost a message still advances the poll
  --                 cursors, and the observation is what finds that loss (#93).
  --   last_observed_full_at — the last REAL observation; a skipped one re-stamps
  --                 last_reaped_at but not this, so it bounds skipping to 24 h.
  -- NULL = unknown = do the work. Internal bookkeeping, no change_log row.
  --
  -- Declared last to match the column order migration 00058 produces (ADD
  -- COLUMN appends); migrate-check diffs the two schemas and order counts.
  poll_uidnext            bigint,
  poll_messages           bigint,
  observed_uidvalidity    bigint,
  observed_uidnext        bigint,
  observed_messages       bigint,
  observed_highest_modseq bigint,
  last_observed_full_at   timestamptz,
  -- The Gmail read path (#52, ADR-047, migration 00079). backfill_floor_uid:
  -- the newest-first import's floor — every UID from it up to last_seen_uid
  -- has been fetched, history below it has not; NULL = no floor (oldest-first,
  -- every non-Gmail mailbox). Also the lower bound of a #93 gap, so the gap
  -- backfill cannot read un-imported history as gaps. labels_swept_at: when
  -- the X-GM-LABELS sweep last read this mailbox; label_sweep_next_uid: where
  -- an interrupted sweep resumes (NULL = none). Bookkeeping, no change_log.
  -- Declared last to match the column order migration 00079 produces.
  backfill_floor_uid      bigint,
  labels_swept_at         timestamptz,
  label_sweep_next_uid    bigint,
  UNIQUE (account_id, imap_name)
);
ALTER TABLE app.mailboxes ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.mailboxes FORCE ROW LEVEL SECURITY;
CREATE POLICY mailboxes_isolation ON app.mailboxes
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX mailboxes_user_account ON app.mailboxes (user_id, account_id);

-- ----------------------------------------------------------------------------
-- 5. Blobs, messages, provenance, threads, attachments
-- ----------------------------------------------------------------------------
-- Content-addressed encrypted blob metadata (spec §9/§14). The bytes live in
-- the BlobStore at a path derived from HMAC(server_key, user_id)/hash — the
-- path is derivable, so it is not stored.
CREATE TABLE app.blobs (
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  content_hash  app.sha256 NOT NULL,          -- hash of PLAINTEXT bytes
  size_plain    bigint NOT NULL,
  size_stored   bigint NOT NULL,              -- ciphertext incl. envelope
  dek_id        app.ulid NOT NULL,            -- per-user DEK reference
  envelope_ver  smallint NOT NULL DEFAULT 1,  -- AEAD envelope format version
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- WHOSE BYTES THESE ARE (migration 00038, ADR-026, #55). 'mail' is the user's
  -- own — bodies, attachments, model artifacts — and is what every row was
  -- before the image proxy existed, so the default is a statement of fact.
  -- 'proxy_cache' is a third-party image fetched on the user's behalf.
  --
  -- ⚠ IT IS LOAD-BEARING FOR THE STORAGE QUOTA. StorageQuota sums size_stored
  -- over this table; without this column a stranger's marketing images would
  -- consume the quota that bounds the user's own mail, and a user pushed over it
  -- stops being able to receive or send. The exclusion lives in quota.go.
  --
  -- ⚠ AND FOR THE RECLAIM GUARD. A 'proxy_cache' row is referenced by
  -- app.proxy_image_cache, which reclaimUnreferencedBlobs must name explicitly —
  -- there is no foreign key, exactly as with attachments and ml_models.
  --
  -- LAST, after created_at, because migrate-check diffs pg_dump output and
  -- ALTER TABLE ADD COLUMN appends: a tidier position here would read as drift.
  kind          text NOT NULL DEFAULT 'mail',
  CONSTRAINT blobs_kind_known CHECK (kind IN ('mail', 'proxy_cache')),
  PRIMARY KEY (user_id, content_hash)
);
ALTER TABLE app.blobs ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.blobs FORCE ROW LEVEL SECURITY;
CREATE POLICY blobs_isolation ON app.blobs
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
-- Partial index over just the cache rows: eviction and "how much of this store
-- is not the user's" both scan only this class.
CREATE INDEX blobs_proxy_cache ON app.blobs (user_id, created_at)
  WHERE kind = 'proxy_cache';

-- ONE CACHED PROXIED IMAGE (migration 00038, ADR-026 §4 step 4).
--
-- The cache is the ONLY thing that hides WHEN a message was opened, and only
-- from the second open onwards: without it every re-read re-pings the sender.
--
-- Keyed by the URL's HASH, not by (message, image), because the same image
-- genuinely recurs across messages — a publisher's logo appears in every issue —
-- and not holding it twice is the point of a content-addressed store.
--
-- ⚠ THE URL ITSELF IS NOT STORED. A proxied image URL usually carries a
-- per-recipient token in its path or query (in practice a large share of a
-- mailbox's images carry a `token-hash`), so the URL identifies the reader. The hash is enough
-- to find the entry again and cannot be turned back into the token.
CREATE TABLE app.proxy_image_cache (
  user_id      app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  url_hash     app.sha256 NOT NULL,          -- SHA-256 of the image URL
  content_hash app.sha256 NOT NULL,          -- blob ref (no FK, like attachments)
  content_type text NOT NULL,                -- already narrowed to the endpoint's allowlist
  size_bytes   bigint NOT NULL,
  fetched_at   timestamptz NOT NULL DEFAULT now(),
  -- Advanced on every hit so eviction is least-recently-USED rather than
  -- least-recently-fetched: an image nobody has looked at in months is the right
  -- one to drop even if it was fetched recently.
  last_used_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, url_hash)
);
ALTER TABLE app.proxy_image_cache ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.proxy_image_cache FORCE ROW LEVEL SECURITY;
CREATE POLICY proxy_image_cache_isolation ON app.proxy_image_cache
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX proxy_image_cache_lru ON app.proxy_image_cache (user_id, last_used_at);
CREATE INDEX proxy_image_cache_by_content ON app.proxy_image_cache (user_id, content_hash);

-- Canonical messages. Identity = (user_id, content_hash) per ADR D1.
CREATE TABLE app.messages (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  content_hash  app.sha256 NOT NULL,          -- SHA-256 of raw RFC 5322 bytes
  thread_id     app.ulid,                     -- FK added after app.threads
  -- envelope projection (for list views; authoritative data is the blob)
  subject       text NOT NULL DEFAULT '',
  snippet       text NOT NULL DEFAULT '',
  from_name     text NOT NULL DEFAULT '',
  from_address  citext,
  sent_at       timestamptz,                  -- Date header (may be absent/lying)
  received_at   timestamptz NOT NULL,         -- earliest INTERNALDATE seen
  size_bytes    bigint NOT NULL,
  has_attachments boolean NOT NULL DEFAULT false,
  -- threading hints (NEVER identity — spec §4)
  message_id_hint text,                       -- Message-ID header, verbatim
  in_reply_to   text,
  references_ids text[] NOT NULL DEFAULT '{}',
  -- alias story: which identity this message was addressed to (spec §5)
  addressed_identity_id app.ulid REFERENCES app.identities(id) ON DELETE SET NULL,
  addressed_address citext,                   -- the literal derived alias
  -- canonical flags (merged across provenance; JMAP keywords model)
  is_seen       boolean NOT NULL DEFAULT false,
  is_flagged    boolean NOT NULL DEFAULT false,
  is_answered   boolean NOT NULL DEFAULT false,
  is_draft      boolean NOT NULL DEFAULT false,
  is_junk       boolean NOT NULL DEFAULT false, -- mirror of provider verdict
  keywords      text[] NOT NULL DEFAULT '{}', -- non-label IMAP keywords
  -- deletion lifecycle (ADR D9)
  trashed_at    timestamptz,
  purge_after   timestamptz,                  -- set when trashed; job hard-deletes
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- Locally-authored messages that are not on the IMAP server YET (drafts and
  -- freshly-composed sends, spec §5) have no message_provenance row, because a
  -- provenance row is a (mailbox, uidvalidity, uid) coordinate and the server
  -- has not assigned one. local_mailbox_id is where such a message displays
  -- until the APPEND round-trips and real provenance arrives (whereupon the
  -- content-hash dedup, ADR-001, attaches it to THIS row). NULL for anything
  -- that came from the server.
  local_mailbox_id app.ulid REFERENCES app.mailboxes(id) ON DELETE SET NULL,
  -- CANONICAL PLACEMENT: the mailbox the USER moved this message to (archive,
  -- trash, or any folder), applied in the same transaction as the Email/set that
  -- asked for it. It OVERRIDES message_provenance for JMAP mailbox membership.
  --
  -- Provenance is a (mailbox, uidvalidity, uid) coordinate the IMAP server
  -- assigns, and it must stay pointing at where the bytes physically are until
  -- the writeback engine has actually moved them (that is how the engine finds
  -- them). So it cannot express "the user moved this" — and, with no
  -- VANISHED/expunge reconciliation, the source folder's row does not go away
  -- even after the move lands. Without a canonical column, an archived message
  -- therefore reappears in the inbox on the next poll and stays there.
  moved_mailbox_id app.ulid REFERENCES app.mailboxes(id) ON DELETE SET NULL,
  -- RETRACTABLE DELETION: set when the expunge reaper (mailroom#86) concludes
  -- this message is gone from every synced location and soft-deletes it
  -- (trashed_at, ADR-009). The reaper infers "no live provenance anywhere ⇒ gone
  -- everywhere", and that inference races with another client MOVING a message
  -- between two folders (we can poll the destination before the move and reap the
  -- source after it). vanished_at is what makes the inference withdrawable: when
  -- ingest later attaches a new live provenance row to a message that carries it,
  -- the message is demonstrably back and trashed_at/purge_after/vanished_at are
  -- all cleared (store.UserTx.RetractVanished). A message the USER trashed has
  -- vanished_at IS NULL and is never resurrected by that path.
  vanished_at   timestamptz,
  -- Pin (spec §6, #51). A TIMESTAMP, not a boolean: "when did I pin this" is
  -- orderable, which pinned-first list ordering needs, and NULL is a cheaper
  -- partial-index predicate than `= false`. JMAP-visible, so a change here
  -- appends an Email change_log row. Local-only — IMAP has no \Pinned.
  --
  -- Declared LAST to match migration 00012: ALTER TABLE ... ADD COLUMN appends,
  -- and migrate-check diffs the two dumps column-for-column, order included.
  pinned_at     timestamptz,
  -- Snooze (spec §6, #51), migration 00013. The wake TIME is the whole state:
  -- snoozed exactly while this is set and in the future, so waking is one UPDATE
  -- to NULL and "snoozed with no wake time" is unrepresentable. JMAP-visible;
  -- local-only (no IMAP move — see the migration for why). The wake rides the
  -- durable job model as kind 'snooze_wake'.
  snoozed_until timestamptz,
  -- When a snooze last returned this message (migration 00015, mailroom#152).
  -- Lets a list order by "effective arrival" — COALESCE(snooze_woke_at,
  -- received_at) — so mail comes back at the TOP rather than at the position its
  -- age dictates, WITHOUT rewriting received_at, which is the server's fact
  -- about when the mail arrived and is not ours to edit.
  snooze_woke_at timestamptz,
  -- Bulk/priority signals projected off the message BLOB (migration 00016,
  -- mailroom#157). They exist so the SERVE path and the TRAINING path see the
  -- same facts: before this, ml.factsFromRow left them permanently false, so the
  -- model could never learn that bulk mail is unimportant. They are also the
  -- discriminator automatic classification needs (#156) to separate a retailer's
  -- promotion from its receipt. Values, not booleans — rules match them as text.
  list_id          text,
  list_unsubscribe text,
  recipient_count  int,
  -- The conservative VERDICT of ml.AuthResultsFail over possibly many
  -- Authentication-Results hops, not a header: re-deriving it in SQL would mean
  -- re-implementing that parser.
  auth_fail        boolean NOT NULL DEFAULT false,
  -- RE-DELIVERY DEDUP (migration 00023, #206, ADR-018). content_hash above is
  -- IDENTITY and cannot see a re-delivery: each delivery is stamped with its own
  -- trace metadata, so the same message arriving twice hashes twice. dedup_hash is
  -- SHA-256 over an ALLOWLIST — Message-ID, Date, From, To, Cc, Subject and the
  -- body (ingest.DedupHash) — which was chosen because the measurement showed the
  -- bodies byte-identical in all 18 real duplicate groups while nine per-delivery
  -- header fields varied across two providers. Subtracting a denylist of those
  -- would rot on the next provider.
  --
  -- Nullable: backfilled online by `mailroom-admin backfill-dedup-hash` (it must
  -- decrypt each blob, so it is not a SQL UPDATE). NULL means "does not
  -- participate", which is how every message behaved before 00023. NOT unique —
  -- two rows sharing it is the condition this detects, and the collapse of the
  -- existing ones is a separate step (#206 part 3); until then ingest's lookup is
  -- what enforces it, and a lost race duplicates rather than failing a delivery.
  dedup_hash       bytea,
  -- FUNCTION SIGNALS, THE REST OF kind.Facts (migration 00027, mailroom#156).
  -- The other six header-only fields the deterministic kind classifier reads,
  -- alongside list_id/list_unsubscribe/recipient_count above: sender-
  -- independent by construction, so a replay can judge a message from a
  -- sender it has never seen. RAW header values, never a derived verdict —
  -- see the migration for why (a verdict ages with the classifier; a raw
  -- value can be re-scored under next month's weights without touching the
  -- database again). NULL collapses "header absent" and "not yet extracted"
  -- into one state, exactly like list_id/list_unsubscribe above and for the
  -- same reason: nothing downstream reads the difference.
  list_unsubscribe_post text,  -- List-Unsubscribe-Post (RFC 8058 one-click)
  auto_submitted        text,  -- Auto-Submitted (RFC 3834)
  precedence            text,  -- pre-standard bulk/list marker
  feedback_id           text,  -- presence alone means a high-volume ESP
  dkim_domains          text[], -- DKIM-Signature d= domains: the sending
                                 -- infrastructure, the highest-value signal
  return_path           text,  -- envelope sender (VERP/bounce-tracking tell)
  -- THE TAB CLASSIFIER'S VERDICT (migration 00029, #228, ADR-022) — NOT the
  -- message's tab. The tab stays derived:
  --     resolved_tab := COALESCE(mapping_tab, classified_tab)
  -- with mapping_tab read live through the label→tab join, so re-pointing a
  -- label still moves its mail on the next read with no backfill (ADR-021).
  -- Only the classifier's opinion is stored, because Email/query filters in SQL
  -- while the classifier is a Go decision list, and re-expressing those rules in
  -- SQL would be two implementations of one thing (#155).
  --
  -- classifier_version is per row so staleness is DETECTABLE: the set a
  -- re-classify must visit is exactly `classifier_version IS DISTINCT FROM
  -- $current`. NULL classified_tab on a message with no mapped label is
  -- invisible to a tab filter — the honest cost of a nullable column, which is
  -- why `mailroom-admin tabs` reports the NULL count.
  --
  -- Declared last to match the column order migration 00029 produces (ADD COLUMN
  -- appends); migrate-check diffs the two schemas and order counts.
  classified_tab        app.category_tab,
  classifier_version    int,
  -- When the flag last flipped false->true, or NULL when not flagged (#444,
  -- migration 00047): the in-tray's "waiting since". Set on whichever side
  -- flips is_flagged first — the user through JMAP, a rule at ingest, or an
  -- inbound flag seen on sync — and cleared back to NULL on unflag, so the two
  -- columns can never disagree about whether a message is flagged. Plain type
  -- (catalog-only ADD COLUMN, docs/migrations.md), unlike a domain-typed one.
  --
  -- Declared last to match migration 00047 (ADD COLUMN appends); migrate-check
  -- diffs the two schemas and order counts.
  flagged_at             timestamptz,
  -- THE LINE OVERRIDE (#464, migration 00049): which side of the desk's line
  -- the USER put this message on, and when. NULL is no override at all — the
  -- score decides, exactly as it did before this column existed — so nothing
  -- needed backfilling. 'surface' and 'drawer' are the user's own placement,
  -- written by Triage/correct (store.UserTx.SetLineSide) in the same
  -- transaction as the feedback event and the Email change_log row.
  --
  -- A USER'S PLACEMENT OUTRANKS THE MODEL AND IS NEVER CLEARED BY A
  -- RESCORING: no scoring path writes these columns, and Triage/set (the
  -- model reset/rollback valve) deliberately leaves them alone. Exactly ONE
  -- SQL expression consults them — store.lineSideSQL, shared by AreaSummary's
  -- counts, Email/query's `onSurface` and the drawer sweep — so the desk's
  -- counts, its lists and what the sweep archives cannot disagree about which
  -- side a message is on.
  --
  -- Declared last to match migration 00049 (ADD COLUMN appends); migrate-check
  -- diffs the two schemas and order counts.
  line_side              text CHECK (line_side IN ('surface','drawer')),
  line_side_at           timestamptz,
  -- "ARCHIVED IN MAILROOM" (#446, migration 00050): the message is OFF THE
  -- DESK while its bytes stay exactly where the provider has them. Day-one
  -- setup labels mail older than the window and then sets this — NOTHING MOVES
  -- ON THE SERVER, which is the promise the whole of #446 turns on.
  --
  -- Distinct from moved_mailbox_id (a REAL move, with a writeback intent) and
  -- from app.drawer_archives (also a real move, and keyed to an area and a
  -- dwell period). Read by exactly ONE SQL expression, store.deskLiveSQL, so
  -- AreaSummary counts, Email/query onDesk and the drawer sweep candidate scan
  -- cannot disagree about it — the sweep especially, which must never
  -- server-move mail day-one archived precisely because day-one promised
  -- nothing would move.
  --
  -- No index: only ever read as IS NULL inside a per-row predicate already
  -- bounded by user_id and a provenance EXISTS.
  --
  -- Declared last to match migration 00050 (ADD COLUMN appends); migrate-check
  -- diffs the two schemas and column order counts.
  desk_archived_at       timestamptz,
  -- The message's RESOLVED AREA, stored (ADR-049, migration 00086): a cache of
  -- the resolver's answer (areaJoinSQL), NULL = Needs sorting, kept correct by
  -- triggers. FK added after app.areas. Declared last to match ADD COLUMN.
  area_id                app.ulid,
  -- SEARCHABLE RECIPIENTS AND LIST-ID (ADR-055, migration 00095): the stored form
  -- Email/query's to/cc/bcc filters, `to` sort and List-Id `header` filter read.
  -- Lowercased names and addresses one per line (bounded), the first To's display
  -- name else address, and the id inside List-Id's angle brackets. NULL = not
  -- filled yet (the backfill's candidate set); '' = filled, nothing there. Set
  -- together at ingest and by `mailroom-admin backfill-recipients`. Declared last
  -- to match ADD COLUMN order.
  rcpt_to                text,
  rcpt_cc                text,
  rcpt_bcc               text,
  rcpt_to_sort           text,
  list_id_key            text,
  -- The From domain was vouched for as the message arrived (#343, migration 00129):
  -- a DMARC pass by a server the operator trusts, or Mailroom's own DKIM check.
  -- NULL is a message from before the column. Only ever a reason to show less
  -- when it is not true. Declared last to match ADD COLUMN order.
  from_verified          boolean,
  -- What the program that made this draft calls it, so that a repeated create gets
  -- this draft and does not make another (#306, migration 00134). NULL for all other
  -- mail. Never shown. Declared last to match ADD COLUMN order.
  create_key             text
    CONSTRAINT messages_create_key_bounded CHECK (length(create_key) BETWEEN 8 AND 200),
  UNIQUE (user_id, content_hash),
  FOREIGN KEY (user_id, content_hash)
    REFERENCES app.blobs (user_id, content_hash)
);
ALTER TABLE app.messages ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.messages FORCE ROW LEVEL SECURITY;
CREATE POLICY messages_isolation ON app.messages
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
-- Hot paths (every index leads with user_id — RLS adds that predicate anyway):
CREATE INDEX messages_user_received  ON app.messages (user_id, received_at DESC);
CREATE INDEX messages_user_thread    ON app.messages (user_id, thread_id);
CREATE INDEX messages_user_msgid     ON app.messages (user_id, message_id_hint);
CREATE INDEX messages_user_trash     ON app.messages (user_id, purge_after)
  WHERE trashed_at IS NOT NULL;
CREATE INDEX messages_user_local_mbox ON app.messages (user_id, local_mailbox_id)
  WHERE local_mailbox_id IS NOT NULL;
CREATE INDEX messages_user_moved_mbox ON app.messages (user_id, moved_mailbox_id)
  WHERE moved_mailbox_id IS NOT NULL;
CREATE INDEX messages_user_pinned ON app.messages (user_id, pinned_at DESC)
  WHERE pinned_at IS NOT NULL;
CREATE INDEX messages_user_snoozed ON app.messages (user_id, snoozed_until)
  WHERE snoozed_until IS NOT NULL;
CREATE INDEX messages_user_woke ON app.messages (user_id, snooze_woke_at DESC)
  WHERE snooze_woke_at IS NOT NULL;
CREATE INDEX messages_user_bulk ON app.messages (user_id, from_address)
  WHERE list_unsubscribe IS NOT NULL OR list_id IS NOT NULL;
-- Re-delivery dedup (#206). Partial because only populated rows are looked up, and
-- while the backfill is still running that is most of the table.
CREATE INDEX messages_user_dedup_hash ON app.messages (user_id, dedup_hash)
  WHERE dedup_hash IS NOT NULL;
-- The tray reads "flagged, oldest first" per user (#444, migration 00047).
CREATE INDEX messages_flagged_since ON app.messages (user_id, flagged_at)
  WHERE is_flagged;
-- The desk asks "which side is this on" for the caller's mail on every render;
-- only overridden rows are interesting, so partial (#464, migration 00049).
CREATE INDEX messages_line_side ON app.messages (user_id, line_side)
  WHERE line_side IS NOT NULL;
-- One draft for each create key (#306, migration 00134).
CREATE UNIQUE INDEX messages_user_create_key
  ON app.messages (user_id, create_key)
  WHERE create_key IS NOT NULL;

-- WHICH MESSAGES KEEP A CACHED PROXIED IMAGE ALIVE (migration 00081, #922,
-- ADR-026 amendment of 2026-10-27). One row = "this message shows the image
-- cached under this url_hash" (app.proxy_image_cache above). A cached image
-- with any row here is exempt from both the cache's unread TTL and its size
-- cap; it lives until the last referencing message is DELETED from
-- app.messages, and the cascade turns that into "released" with no sweep to
-- remember. Trash does not release: Trash is restorable. No FK to
-- app.proxy_image_cache, deliberately (see the migration). Operational, not
-- JMAP-visible: a write appends no change_log row.
CREATE TABLE app.proxy_image_refs (
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  url_hash   app.sha256 NOT NULL,          -- app.proxy_image_cache.url_hash
  message_id app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, url_hash, message_id)
);
ALTER TABLE app.proxy_image_refs ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.proxy_image_refs FORCE ROW LEVEL SECURITY;
CREATE POLICY proxy_image_refs_isolation ON app.proxy_image_refs
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX proxy_image_refs_by_message ON app.proxy_image_refs (user_id, message_id);

CREATE TABLE app.threads (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  -- membership lives on messages.thread_id and is RECOMPUTABLE (spec §4);
  -- denormalized rollups for list views:
  subject       text NOT NULL DEFAULT '',
  message_count int NOT NULL DEFAULT 0,
  last_received_at timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- Mute (spec §6, #51). Thread-scoped, because "stop bothering me about this
  -- conversation" is a property of the conversation, not of one message in it.
  -- JMAP-visible, so a change appends a THREAD change_log row — app.object_type
  -- already carries 'Thread', and Thread/get + Thread/changes already give it a
  -- sync channel. Local-only: IMAP has no thread-level mute.
  --
  -- Declared LAST to match migration 00012 (see pinned_at above).
  muted_at      timestamptz
);
ALTER TABLE app.threads ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.threads FORCE ROW LEVEL SECURITY;
CREATE POLICY threads_isolation ON app.threads
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX threads_user_recent ON app.threads (user_id, last_received_at DESC);
CREATE INDEX threads_user_muted ON app.threads (user_id)
  WHERE muted_at IS NOT NULL;

ALTER TABLE app.messages
  ADD CONSTRAINT messages_thread_fk
  FOREIGN KEY (thread_id) REFERENCES app.threads(id) ON DELETE SET NULL;

-- Where each canonical message physically lives (spec §4).
CREATE TABLE app.message_provenance (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id    app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  account_id    app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  mailbox_id    app.ulid NOT NULL REFERENCES app.mailboxes(id) ON DELETE CASCADE,
  uid           bigint NOT NULL,
  uidvalidity   bigint NOT NULL,              -- generation this row belongs to
  state         app.provenance_state NOT NULL DEFAULT 'live',
  gm_msgid      text,                         -- Gmail X-GM-MSGID, metadata only
  remote_flags  text[] NOT NULL DEFAULT '{}', -- last flags seen on the server
  first_seen_at timestamptz NOT NULL DEFAULT now(),
  -- Gmail (#52, ADR-047, migration 00079): the X-GM-LABELS last reported for
  -- this copy, decoded; label changes are diffed against it. NULL = never
  -- observed. gm_thrid is X-GM-THRID, in gm_msgid's text form. Declared last
  -- to match the column order migration 00079 produces.
  gm_labels     text[],
  gm_thrid      text
);
ALTER TABLE app.message_provenance ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.message_provenance FORCE ROW LEVEL SECURITY;
CREATE POLICY provenance_isolation ON app.message_provenance
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
-- A UID is unique within a mailbox generation; stale generations keep history.
CREATE UNIQUE INDEX provenance_live_uq
  ON app.message_provenance (mailbox_id, uidvalidity, uid);
CREATE INDEX provenance_user_message ON app.message_provenance (user_id, message_id);
-- X-GM-THRID threading hint (#52, migration 00079): Gmail copies only.
CREATE INDEX provenance_gm_thrid ON app.message_provenance (user_id, account_id, gm_thrid)
  WHERE gm_thrid IS NOT NULL;

CREATE TABLE app.attachments (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id    app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  part_path     text NOT NULL,                -- MIME part path, e.g. '2.1'
  filename      text,
  content_type  text NOT NULL DEFAULT 'application/octet-stream',
  size_bytes    bigint NOT NULL,
  content_hash  app.sha256,                   -- present once extracted to blob
  extracted_text_hash app.sha256,             -- opt-in search extraction (§7)
  -- ADR-027 §5's states, MINUS ONE. 'unknown' means a scan was attempted or
  -- deliberately skipped, and carries the SAME enforcement as 'flagged' (§5b) —
  -- otherwise an attacker never has to beat the scanner, only avoid it.
  --
  -- ⚠ 'released' IS NOT A VALUE THIS COLUMN TAKES, though §5 modelled it as one.
  -- It moved to app.attachment_releases in migration 00044; see that table for
  -- the three reasons. Nothing ever wrote it here, so nothing had to be moved.
  --
  -- Deliberately not a CHECK constraint: the vocabulary belongs to the
  -- application, and a constraint here would turn adding a state into a
  -- migration on a table the reclaim guard reads.
  scan_status   text NOT NULL DEFAULT 'unscanned', -- 'unscanned'|'clean'|'flagged'|'unknown'
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- Verdict freshness (migration 00043, #395, ADR-027 §5c): a verdict is a claim
  -- with a timestamp, not a fact about a file.
  --
  -- ⚠ DECLARED AFTER created_at BECAUSE ALTER TABLE ADD COLUMN APPENDS. This
  -- file and db/migrations/*.sql must produce byte-identical schemas, and CI's
  -- migrate-check diffs them — including column ORDER. Writing these in the
  -- position that reads best put them before created_at here and after it
  -- there, which is a drift the job caught and no local run could: schema-apply
  -- and the integration suite both apply THIS file, so only the job that walks
  -- both paths can see the difference.
  --
  -- ⚠ ALL THREE NULLABLE, AND THE NULL IS A TRAP FOR THE RE-SCAN PREDICATE.
  -- §13 specifies `WHERE scanned_db_version < current`, which matches NOTHING
  -- for a never-scanned row (NULL < n is NULL, not true) — it would skip the
  -- entire backlog while logging success. Write
  -- `(scanned_db_version IS NULL OR scanned_db_version < $1)`.
  --
  -- ⚠ The DB's PUBLICATION timestamp is deliberately absent: it is a property of
  -- the daemon's current database, readable live from clamd's VERSION, and
  -- belongs in the health envelope rather than in one copy per row.
  scanned_at             timestamptz,
  scanned_db_version     integer,
  scanned_engine_version text,
  -- CONTENT IDENTITY for the part's decoded bytes (migration 00044, #396,
  -- ADR-027 §8): the key a quarantine and a release act on, because both are
  -- claims about BYTES and the same attachment sits on N different messages
  -- (measured: most rows, upper bound, in groups).
  --
  -- ⚠ NOT content_hash ABOVE, AND THE DISTINCTION IS LOAD-BEARING. That column
  -- is a BLOB REFERENCE — blobreclaim.go reads it to decide whether a blob is
  -- still in use — and attachproj leaves it NULL on purpose, because a part is a
  -- slice of the message blob and there is no per-attachment blob to name.
  -- Putting a part digest there would arm the reclaim guard against blobs that
  -- do not exist. This column is read by nothing but the quarantine.
  --
  -- ⚠ DECLARED AFTER THE OTHERS BECAUSE ALTER TABLE ADD COLUMN APPENDS (see above).
  part_hash              app.sha256,
  -- WHEN A PASS LAST VISITED THIS ROW, whatever came of it (migration 00045,
  -- #409/#407/#415). Distinct from scanned_at above, and the distinction is the
  -- whole point of the pair.
  --
  -- ⚠ scanned_at MEANS "WHEN THIS VERDICT WAS MADE" AND MUST KEEP MEANING THAT.
  -- ADR-027 §1a makes the age of a verdict what justifies the `> 6 months` tier
  -- never being re-scanned, and attachment-report prints it. A pass that read a
  -- blob and got nothing, or sent bytes and got an error, has not made a
  -- verdict — refreshing scanned_at for it would claim freshness in the one
  -- surface that exists to stop that claim being made. So it records the
  -- ATTEMPT here instead.
  --
  -- ⚠ THIS IS WHAT MAKES THE RE-SCAN PREDICATE TERMINATE. Without it, a part
  -- that decoded to zero bytes can never acquire a part_hash (attachscan.PartHash
  -- returns nil for it by design) and so never leaves the digest arm — and since
  -- MessagesDueForRescan is `ORDER BY m.id LIMIT 50`, fifty such rows at the head
  -- of the queue starve everything behind them forever while the job logs
  -- `messages=50` every thirty seconds. See store/rescan.go's rescanDueSQL.
  attempted_at           timestamptz,
  attempted_db_version   integer,
  -- SEARCH-INSIDE-ATTACHMENTS RECORD (migration 00106, ADR-058 §9): what became
  -- of this part's text extraction. NULL text_state = pending; 'extracted';
  -- 'refused' (text_reason says why); 'failed' (transient faults exhausted).
  -- Declared LAST (ADD COLUMN append order; migrate-check diffs it).
  text_state             text,
  text_reason            text,
  text_attempts          smallint NOT NULL DEFAULT 0,
  text_at                timestamptz,
  UNIQUE (message_id, part_path)
);
ALTER TABLE app.attachments ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.attachments FORCE ROW LEVEL SECURITY;
CREATE POLICY attachments_isolation ON app.attachments
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX attachments_user_message ON app.attachments (user_id, message_id);
-- The re-scan job's predicate (migration 00043). Anticipatory at 257 rows; the
-- query grows with the mailbox rather than with usage.
CREATE INDEX attachments_user_scanned_version ON app.attachments (user_id, scanned_db_version);
-- The quarantine's content key (migration 00044). Partial because only
-- populated rows are ever looked up, the same shape as messages_user_dedup_hash.
CREATE INDEX attachments_user_part_hash ON app.attachments (user_id, part_hash)
  WHERE part_hash IS NOT NULL;
-- The re-scan predicate's leading factor (migration 00045): "we have not already
-- tried this row at this signature version". Not partial — the IS NULL arm is
-- the one that matches every row no pass has ever visited.
CREATE INDEX attachments_user_attempted_version ON app.attachments (user_id, attempted_db_version);
-- The extraction queue: only parts that could be an Office or OpenDocument file
-- AND have not been visited. Small by construction (it empties as the backfill
-- runs), so "what is left to do" costs the work left and not the mailbox. The
-- predicate is repeated verbatim by store.textCandidateSQL; the planner matches
-- them structurally, so change both or neither.
CREATE INDEX attachments_user_text_pending ON app.attachments (user_id, message_id)
  WHERE text_state IS NULL
    AND (filename ~* '\.(docx|xlsx|pptx|odt|ods|odp|docm|dotm|xlsm|xltm|xlam|pptm|potm|ppsm|ppam|sldm|doc|dot|xls|xlt|xla|ppt|pps|pot|xlsb)$'
         OR content_type ~* 'opendocument|openxmlformats|macroenabled|msword|ms-excel|ms-powerpoint');

-- A human's override of a quarantine, keyed on CONTENT (migration 00044, #396,
-- ADR-027 §8). ⚠ THIS IS WHERE §5'S FIFTH STATE MOVED: `released` was modelled
-- as a value of scan_status above, and three things were wrong with that. A
-- release is about BYTES, so as a column value it is an N-row write that a
-- later-arriving copy never receives; writing it over `flagged` DESTROYED the
-- verdict it overrode, which §5's own stability table says would never come
-- back; and the `IS DISTINCT FROM 'released'` guard protecting it was
-- remembered at each call site rather than structural. Here the verdict stays
-- and keeps being refreshed, every copy is covered by construction, and nothing
-- a scanner writes can reach this table. `released` is consequently NOT a value
-- scan_status ever takes; no data migration was needed because no code ever
-- wrote it.
CREATE TABLE app.attachment_releases (
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  -- The released CONTENT. Not a foreign key to anything: it names bytes, and the
  -- rows carrying those bytes come and go independently of the decision.
  part_hash   app.sha256 NOT NULL,
  released_at timestamptz NOT NULL DEFAULT now(),
  -- Where the user was standing when they decided. Audit only, hence SET NULL:
  -- deleting the message you released from does not un-release the bytes.
  released_from_message_id app.ulid REFERENCES app.messages(id) ON DELETE SET NULL,
  released_from_part       text,
  PRIMARY KEY (user_id, part_hash)
);
ALTER TABLE app.attachment_releases ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.attachment_releases FORCE ROW LEVEL SECURITY;
CREATE POLICY attachment_releases_isolation ON app.attachment_releases
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- ----------------------------------------------------------------------------
-- 6. Labels & keyword mapping
-- ----------------------------------------------------------------------------
CREATE TABLE app.labels (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  name          text NOT NULL,
  color         text,                          -- '#rrggbb' or named token
  parent_id     app.ulid REFERENCES app.labels(id) ON DELETE SET NULL,
  mirror_to_imap boolean NOT NULL DEFAULT true, -- spec §6 default
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- WHICH CATEGORY TAB THIS LABEL'S MAIL BELONGS TO (migration 00028, #219), or
  -- NULL for "not mapped" — which falls through to the tab classifier exactly as
  -- an unlabelled message does. A property of the label, like its colour: a join
  -- table would need its own cascade handling and could outlive the label it
  -- maps. JMAP-visible for free, since UpdateLabel already appends the Label
  -- change_log row for any field change.
  --
  -- Declared last to match the column order migration 00028 produces (ADD COLUMN
  -- appends); migrate-check diffs the two schemas and order counts.
  tab           app.category_tab,
  UNIQUE (user_id, name)
);
ALTER TABLE app.labels ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.labels FORCE ROW LEVEL SECURITY;
CREATE POLICY labels_isolation ON app.labels
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.message_labels (
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id    app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  label_id      app.ulid NOT NULL REFERENCES app.labels(id) ON DELETE CASCADE,
  applied_by    text NOT NULL DEFAULT 'user',  -- 'user'|'rule'|'ml'|'agent'|'desk'|'setup'|'learned'
  -- 'learned' (#714, migration 00060, ADR-032): learned placement filed a new
  -- message into this area's own label at ingest, from the user's own filings
  -- on its sender. Never counted as evidence (only 'user' rows are). Comment
  -- only, like 'desk': there is no CHECK on this column.
  -- 'desk' (#442 increment 3): the desk applied its own area's label because
  -- the message's tab verdict placed it there ("areas are labels"). Comment
  -- only — pg_dump ignores comments, so this needed no migration; see
  -- internal/store/label_source.go's LabelByDesk for the full reasoning.
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- WHICH rule applied it, when applied_by = 'rule' (#155). FK added after
  -- app.rules. ON DELETE SET NULL, never CASCADE: deleting a rule must not
  -- unlabel the mail it labelled — the attribution is disposable, the
  -- user-visible label is not.
  --
  -- Declared last to match the column order migration 00017 produces (ADD COLUMN
  -- appends); migrate-check diffs the two schemas and order counts.
  applied_by_rule_id app.ulid,
  PRIMARY KEY (user_id, message_id, label_id)
);
ALTER TABLE app.message_labels ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.message_labels FORCE ROW LEVEL SECURITY;
CREATE POLICY message_labels_isolation ON app.message_labels
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX message_labels_by_label ON app.message_labels (user_id, label_id);
CREATE INDEX message_labels_by_rule ON app.message_labels (user_id, applied_by_rule_id)
  WHERE applied_by_rule_id IS NOT NULL;
-- Learned placement's evidence (#714, migration 00060): the user's own filings
-- only. Partial, because the desk's own rows are ~96% of this table and the
-- evidence query must not walk them at every ingest.
CREATE INDEX message_labels_user_filings ON app.message_labels (user_id, label_id)
  WHERE applied_by = 'user';

-- Persisted label↔IMAP-keyword mapping (spec §6): NEVER re-derived from the
-- label name — renames must not orphan keywords.
CREATE TABLE app.label_keyword_map (
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  label_id      app.ulid NOT NULL REFERENCES app.labels(id) ON DELETE CASCADE,
  keyword_atom  text NOT NULL,                 -- e.g. 'MailroomLabel-invoices-2'
  created_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, label_id),
  UNIQUE (user_id, keyword_atom),
  CHECK (keyword_atom ~ '^[!#-''*+\--9;-Z^-~]+$')  -- IMAP atom charset, no specials
);
ALTER TABLE app.label_keyword_map ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.label_keyword_map FORCE ROW LEVEL SECURITY;
CREATE POLICY label_keyword_map_isolation ON app.label_keyword_map
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- CATEGORY TABS (migration 00028, #219): which of the five Gmail-style tabs this
-- user has switched on, and how they are arranged. The other half of the feature
-- — where each label goes — is app.labels.tab above.
--
-- Rows are materialised LAZILY on first read (store.ListCategoryTabs), not by a
-- seed here: there is no Go-side user-provisioning step to hang one off (login
-- runs through app.upsert_login, a SECURITY DEFINER), and a migration-time
-- INSERT would create JMAP-visible rows with no change_log row.
--
-- A message's tab is DERIVED at read time — labels through the mapping, the rest
-- from the function signals (00027) — and is deliberately not a column on
-- app.messages. A stored tab would need re-deriving over the whole mailbox every
-- time the operator moved one label.
CREATE TABLE app.category_tabs (
  -- A ULID PK even though (user_id, tab) identifies the row: change_log.object_id
  -- is app.ulid NOT NULL, so the natural key alone could not append a change row.
  id         app.ulid PRIMARY KEY,
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  tab        app.category_tab NOT NULL,
  enabled    boolean NOT NULL DEFAULT true,
  position   int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  -- Primary is not disableable: a disabled tab's mail folds into Primary, so a
  -- disabled Primary would be switched off and still holding every folded
  -- message. Unrepresentable rather than handled.
  CONSTRAINT category_tabs_primary_always_enabled CHECK (tab <> 'primary' OR enabled),
  UNIQUE (user_id, tab)
);
ALTER TABLE app.category_tabs ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.category_tabs FORCE ROW LEVEL SECURITY;
CREATE POLICY category_tabs_isolation ON app.category_tabs
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
-- No further index: UNIQUE (user_id, tab) already leads with user_id, over at
-- most five rows per user.

-- ----------------------------------------------------------------------------
-- 7. Writeback intents (spec §4a) and durable jobs (spec §16)
-- ----------------------------------------------------------------------------
-- Intent DELTAS, never target states. Replay-safe via idempotency_key.
CREATE TABLE app.writeback_intents (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id    app.ulid REFERENCES app.messages(id) ON DELETE CASCADE,
  account_id    app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  op            text NOT NULL,                 -- '+flag','-flag','+kw','-kw','move','append','expunge'
  payload       jsonb NOT NULL DEFAULT '{}',   -- op arguments (target mailbox, flag name, ...)
  idempotency_key text NOT NULL,
  state         app.intent_state NOT NULL DEFAULT 'pending',
  attempts      int NOT NULL DEFAULT 0,
  last_error    text,
  dead_reason   text,                          -- populated when state='dead'; SURFACED to user
  created_at    timestamptz NOT NULL DEFAULT now(),
  applied_at    timestamptz,
  -- When the row was moved to 'inflight'. Read by the reclaim arm of
  -- ClaimPendingIntents, which is what stops a crash between claim and
  -- completion stranding the intent forever (#520; app.jobs.locked_at is the
  -- same idea, migration 00041).
  claimed_at    timestamptz,
  -- What ASKED for this intent (#554 item 3, #555, migration 00057). Not who
  -- it will be applied to, and not why it later failed — `dead_reason` is the
  -- post-hoc failure explanation, this is the antecedent.
  --
  -- The vocabulary deliberately reuses app.message_labels.applied_by's strings
  -- where they mean the same thing, so 'rule' means the same actor in both
  -- tables, plus two subsystem values for the paths no person initiates:
  --   'user','rule','ml','agent','desk','setup'  -- see internal/store/label_source.go
  --   'purge'  -- the Trash purge sweep, phase 1 (internal/purge)
  --   'draft'  -- draft autosave / retirement (internal/store/drafts.go)
  --
  -- ⚠ NULLABLE, AND NULL IS NOT 'user'. NULL means "enqueued before 00057, and
  -- the actor is unrecoverable" (app.user_keys.origin uses NULL the same way).
  -- The idempotency key proves which PATH a historical row came from, never
  -- which ACTOR: a rule-applied label and a hand-applied one are byte-identical
  -- down enqueueEmailIntent. Backfilling those as 'user' is exactly the
  -- falsehood label_source.go was written to end -- "every row said 'user' by
  -- default, including the ones a rule created". Measured before deciding: on a
  -- live instance most rows were '+kw', all of which would have been mislabelled.
  -- It costs nothing to leave them NULL, because every pre-00057 row is already
  -- in a terminal state and source is only read for 'pending'/'suppressed'.
  --
  -- ⚠ KEEP THIS LAST. `ALTER TABLE ... ADD COLUMN` appends, and
  -- scripts/migrate-check.sh compares column ORDER between this file and the
  -- migration chain; moving it next to created_at/applied_at where it reads
  -- better is a DRIFT failure whose diff is one line moving. (claimed_at held
  -- this spot until 00057; the warning moved down with the new last column.)
  source        text,
  -- STUCK CHANGES (migration 00109, #216). failed_at: when the intent gave up
  -- (NULL on rows that died earlier; read as COALESCE(failed_at, claimed_at,
  -- created_at)). discarded_at / discarded_by: a person dismissed it from the
  -- account health panel ('user'), or a retry found it already done
  -- ('retry_check'). NULL on every other row.
  failed_at     timestamptz,
  discarded_at  timestamptz,
  discarded_by  text,
  UNIQUE (user_id, idempotency_key),
  CONSTRAINT writeback_intents_discarded_by_known CHECK (
    discarded_by IS NULL OR discarded_by IN ('user', 'retry_check')),
  CONSTRAINT writeback_intents_source_known CHECK (
    source IS NULL OR source IN
      ('user', 'rule', 'ml', 'agent', 'desk', 'setup', 'purge', 'draft'))
);
ALTER TABLE app.writeback_intents ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.writeback_intents FORCE ROW LEVEL SECURITY;
CREATE POLICY writeback_intents_isolation ON app.writeback_intents
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX writeback_pending ON app.writeback_intents (account_id, created_at)
  WHERE state IN ('pending', 'inflight');
CREATE INDEX writeback_dead ON app.writeback_intents (user_id, created_at)
  WHERE state = 'dead';
-- The ingest-only ledger (ADR-028 A6, migration 00098): SuppressedIntentCount
-- runs on every Account/getHealth poll and the writeback-ledger report reads
-- the same rows. Leads with user_id; the predicate must match the queries'.
CREATE INDEX writeback_suppressed ON app.writeback_intents (user_id, account_id)
  WHERE state = 'suppressed';

-- Messages a sync could not ingest (#228, migration 00110): stepped over so the
-- rest of the mailbox imports, retried by the gap check, set aside after the
-- third failure and listed in account health. Keyed by the copy's server
-- coordinates: there is no message row, because the message could not be stored.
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

-- One durable job table for every timer in the product (spec §16):
-- snooze wake-ups, delayed submission (Undo Send / send-later), trash purge,
-- DEK lazy re-encryption, model snapshots, change-log compaction.
CREATE TABLE app.jobs (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid REFERENCES app.users(id) ON DELETE CASCADE, -- NULL = system job
  kind          text NOT NULL,                 -- 'snooze_wake','submit','purge_trash',...
  fire_at       timestamptz NOT NULL,
  payload       jsonb NOT NULL DEFAULT '{}',
  -- Unique only while the job is OUTSTANDING — see jobs_live_idempotency_key.
  idempotency_key text NOT NULL,
  state         app.job_state NOT NULL DEFAULT 'pending',
  attempts      int NOT NULL DEFAULT 0,
  max_attempts  int NOT NULL DEFAULT 5,
  locked_by     text,                          -- dispatcher instance id
  locked_at     timestamptz,
  last_error    text,
  created_at    timestamptz NOT NULL DEFAULT now(),
  completed_at  timestamptz
);
-- Jobs are dispatched by a system worker (runs as mailroom_app with a system
-- context), but user rows remain user-visible for e.g. "scheduled sends" UI.
ALTER TABLE app.jobs ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.jobs FORCE ROW LEVEL SECURITY;
CREATE POLICY jobs_user_visible ON app.jobs
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id() OR
         (user_id IS NULL AND app.current_user_id() IS NULL))
  WITH CHECK (user_id = app.current_user_id() OR
              (user_id IS NULL AND app.current_user_id() IS NULL));
-- Dispatcher scan path. The dispatcher fires timers across all users; it runs
-- in a SystemTx ('mailroom.user_id' UNSET) and reaches other users' jobs ONLY
-- through the SECURITY DEFINER app.dequeue_due_jobs below. Jobs are the ONE
-- deliberate, narrow cross-user surface — the function exposes job rows, never
-- mail content.
--
-- That definer runs as the function owner, mailroom_owner (pinned below). In
-- production mailroom_owner owns app.jobs and FORCE ROW LEVEL SECURITY applies
-- to the owner too, so without a policy for it the definer would silently see
-- zero rows and no timer would ever fire (mailroom#16). This policy IS that
-- narrow surface, made explicit: full visibility of job rows for mailroom_owner.
--
-- ⚠ NOT "a NOLOGIN role reachable only through the definer function", which is
-- what this said until #309 checked: mailroom_owner has LOGIN in every
-- deployment (migrations connect as it), so this ALL policy is reachable
-- directly with that credential. The containment is what a job row IS — a kind,
-- a schedule, a state and an ID-shaped payload — which is the same property the
-- EnqueueJob contract states and the reason app.jobs is the one deliberate
-- cross-user surface. See the role notes at the top of this file.
CREATE POLICY jobs_dispatcher_owner ON app.jobs
  FOR ALL TO mailroom_owner
  USING (true) WITH CHECK (true);
CREATE INDEX jobs_due ON app.jobs (fire_at) WHERE state = 'pending';
-- Idempotency keys are unique among OUTSTANDING jobs, not for all time
-- (mailroom#357). Jobs are never deleted, so an unqualified UNIQUE consumed the
-- key for the lifetime of the database — including for a job that DEAD-LETTERED
-- and would therefore never run. That silently defeated snooze's boot repair
-- path, which re-derives the same minute-truncated key from the same unwoken
-- message and so collided with the dead row forever. Every ON CONFLICT on this
-- key asks "is one already outstanding?", and these two states are the answer;
-- they are the same pair EnsureRecurringUserJob treats as outstanding.
-- ⚠ A caller inferring this arbiter must repeat the predicate in its ON CONFLICT
-- target (see internal/store/snooze.go); a bare column list raises 42P10.
-- See db/migrations/00042 for the full sequence.
CREATE UNIQUE INDEX jobs_live_idempotency_key ON app.jobs (idempotency_key)
  WHERE state IN ('pending', 'running');

-- A DISABLED (or soft-deleted) user's jobs are left pending, untouched: enabling the
-- user again resumes them (migration 00091).
CREATE OR REPLACE FUNCTION app.dequeue_due_jobs(p_worker text, p_limit int)
RETURNS SETOF app.jobs
LANGUAGE sql SECURITY DEFINER SET search_path = app, pg_temp AS $$
  UPDATE app.jobs j SET state = 'running', locked_by = p_worker, locked_at = now(),
                        attempts = attempts + 1
  WHERE j.id IN (
    SELECT jj.id FROM app.jobs jj
    WHERE ((jj.state = 'pending' AND jj.fire_at <= now())
       -- Stranded by a process that died holding the lock (#351 B3); see
       -- db/migrations/00041 for the lease trade-off.
       OR (jj.state = 'running' AND jj.locked_at IS NOT NULL
           AND jj.locked_at < now() - interval '15 minutes'))
      AND (jj.user_id IS NULL OR EXISTS (
            SELECT 1 FROM app.users u
             WHERE u.id = jj.user_id AND u.disabled_at IS NULL AND u.deleted_at IS NULL))
    ORDER BY jj.fire_at
    FOR UPDATE OF jj SKIP LOCKED
    LIMIT p_limit
  )
  RETURNING j.*;
$$;
REVOKE ALL ON FUNCTION app.dequeue_due_jobs(text, int) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.dequeue_due_jobs(text, int) TO mailroom_app;
-- Pin the definer deterministically. Applied by a superuser (as in CI/dev), the
-- function would otherwise be owned by that superuser and bypass RLS entirely,
-- hiding the production semantics where the definer is the non-superuser
-- mailroom_owner and IS subject to RLS. Forcing the owner makes CI exercise the
-- real path (mailroom#16).
ALTER FUNCTION app.dequeue_due_jobs(text, int) OWNER TO mailroom_owner;
-- mailroom_owner holds these implicitly in production (it owns every object);
-- the explicit grant is what makes the definer path work in CI/dev, where the
-- tables are owned by the bootstrap superuser instead.
GRANT SELECT, UPDATE ON app.jobs TO mailroom_owner;

-- Job-queue BACKLOG, for the mailroom_job_queue_depth gauge (#524). A tenth
-- SECURITY DEFINER, and a strictly smaller surface than dequeue_due_jobs beside
-- it: that one hands the same caller whole job rows across every user, this one
-- returns a single bigint that cannot name a user, a job or a payload.
--
-- It needs the definer for the same reason dequeue does. The dispatcher runs in
-- a SystemTx where app.current_user_id() is NULL, so the app.jobs policy matches
-- SYSTEM rows only and a plain count silently UNDERCOUNTS by every per-user job
-- (purge_trash, ml_train, snooze_wake, submit) — a plausible-looking wrong
-- number rather than an error.
--
-- DUE, not merely pending: app.jobs holds rows scheduled far in the future (a
-- snooze for next week), and counting those would make the gauge climb with
-- normal use. Jobs stranded in 'running' are excluded too — migration 00041's
-- lease returns them to the claimable set on their own, so counting them here
-- would double-count them as backlog while they are being reclaimed.
-- See db/migrations/00054 for the full argument.
CREATE OR REPLACE FUNCTION app.count_due_jobs()
RETURNS bigint
LANGUAGE sql SECURITY DEFINER STABLE SET search_path = app, pg_temp AS $$
  SELECT count(*) FROM app.jobs jj
   WHERE jj.state = 'pending' AND jj.fire_at <= now()
     AND (jj.user_id IS NULL OR EXISTS (
           SELECT 1 FROM app.users u
            WHERE u.id = jj.user_id AND u.disabled_at IS NULL AND u.deleted_at IS NULL));
$$;
REVOKE ALL ON FUNCTION app.count_due_jobs() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.count_due_jobs() TO mailroom_app;
ALTER FUNCTION app.count_due_jobs() OWNER TO mailroom_owner;

-- Job-state transitions for the dispatcher (mailroom#13). Same narrow
-- cross-user surface as dequeue: SECURITY DEFINER owned by mailroom_owner,
-- guarded so only the worker that claimed a job (locked_by) can transition it
-- out of 'running' — this prevents a second dispatcher from completing or
-- failing a job it does not own.
--
-- complete_job: 'running' -> 'done'. Returns true when it transitioned a row,
-- NULL when the guard did not match (lost lock / already terminal).
CREATE OR REPLACE FUNCTION app.complete_job(p_id app.ulid, p_worker text)
RETURNS boolean
LANGUAGE sql SECURITY DEFINER SET search_path = app, pg_temp AS $$
  UPDATE app.jobs SET state = 'done', completed_at = now(),
                      locked_by = NULL, locked_at = NULL
  WHERE id = p_id AND locked_by = p_worker AND state = 'running'
  RETURNING true;
$$;
REVOKE ALL ON FUNCTION app.complete_job(app.ulid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.complete_job(app.ulid, text) TO mailroom_app;
ALTER FUNCTION app.complete_job(app.ulid, text) OWNER TO mailroom_owner;

-- fail_job: a claimed job errored. If it still has attempts left it goes back
-- to 'pending' with fire_at = p_retry_at (caller-computed backoff) and its lock
-- released; once attempts have reached max_attempts it goes to 'dead' (the
-- surfaced dead-letter state). attempts was already incremented at dequeue, so
-- the comparison is on the current value. Returns the resulting state, or NULL
-- when the guard did not match.
-- A dead row records when it died, in completed_at (migration 00084), so the
-- job sweep can age it.
CREATE OR REPLACE FUNCTION app.fail_job(p_id app.ulid, p_worker text,
                                        p_error text, p_retry_at timestamptz)
RETURNS app.job_state
LANGUAGE sql SECURITY DEFINER SET search_path = app, pg_temp AS $$
  UPDATE app.jobs SET
    state     = CASE WHEN attempts >= max_attempts THEN 'dead'::app.job_state
                     ELSE 'pending'::app.job_state END,
    fire_at   = CASE WHEN attempts >= max_attempts THEN fire_at
                     ELSE p_retry_at END,
    completed_at = CASE WHEN attempts >= max_attempts THEN now()
                        ELSE completed_at END,
    last_error = p_error,
    locked_by = NULL, locked_at = NULL
  WHERE id = p_id AND locked_by = p_worker AND state = 'running'
  RETURNING state;
$$;
REVOKE ALL ON FUNCTION app.fail_job(app.ulid, text, text, timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.fail_job(app.ulid, text, text, timestamptz) TO mailroom_app;
ALTER FUNCTION app.fail_job(app.ulid, text, text, timestamptz) OWNER TO mailroom_owner;

-- The job sweep (migration 00084): finished rows are deleted after a retention
-- window, 'done' and 'dead' separately, at most p_limit of each per call, by the
-- daily timer in cmd/mailroom. 'pending' and 'running' are never candidates, so
-- a live idempotency key is never freed. app.job_census is the read-only report
-- behind `mailroom-admin jobs-report`.
CREATE OR REPLACE FUNCTION app.sweep_terminal_jobs(p_now timestamptz,
    p_done_keep interval, p_dead_keep interval, p_limit int)
RETURNS TABLE (state text, deleted bigint)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  v_done bigint;
  v_dead bigint;
BEGIN
  WITH gone AS (
    DELETE FROM app.jobs j
     WHERE j.id IN (SELECT id FROM app.jobs
                     WHERE app.jobs.state = 'done'
                       AND app.jobs.completed_at < p_now - p_done_keep
                     LIMIT p_limit
                     FOR UPDATE SKIP LOCKED)
    RETURNING 1)
  SELECT count(*) INTO v_done FROM gone;

  WITH gone AS (
    DELETE FROM app.jobs j
     WHERE j.id IN (SELECT id FROM app.jobs
                     WHERE app.jobs.state = 'dead'
                       AND COALESCE(app.jobs.completed_at, app.jobs.locked_at, app.jobs.created_at)
                           < p_now - p_dead_keep
                     LIMIT p_limit
                     FOR UPDATE SKIP LOCKED)
    RETURNING 1)
  SELECT count(*) INTO v_dead FROM gone;

  -- One row per state, zero included: a run that deleted nothing must read
  -- differently from a report that cannot see a state at all.
  RETURN QUERY VALUES ('done'::text, v_done), ('dead'::text, v_dead);
END;
$$;
REVOKE ALL ON FUNCTION app.sweep_terminal_jobs(timestamptz, interval, interval, int) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.sweep_terminal_jobs(timestamptz, interval, interval, int) TO mailroom_app;
ALTER FUNCTION app.sweep_terminal_jobs(timestamptz, interval, interval, int) OWNER TO mailroom_owner;

CREATE OR REPLACE FUNCTION app.job_census(p_now timestamptz,
    p_done_keep interval, p_dead_keep interval)
RETURNS TABLE (kind text, state text, total bigint, sweepable bigint, oldest_finished timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT j.kind, j.state::text, count(*),
         count(*) FILTER (WHERE
           (j.state = 'done' AND j.completed_at < p_now - p_done_keep) OR
           (j.state = 'dead' AND COALESCE(j.completed_at, j.locked_at, j.created_at) < p_now - p_dead_keep)),
         min(CASE WHEN j.state = 'dead' THEN COALESCE(j.completed_at, j.locked_at, j.created_at)
                  ELSE j.completed_at END)
    FROM app.jobs j
   GROUP BY j.kind, j.state
   ORDER BY j.kind, j.state;
$$;
REVOKE ALL ON FUNCTION app.job_census(timestamptz, interval, interval) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.job_census(timestamptz, interval, interval) TO mailroom_app;
ALTER FUNCTION app.job_census(timestamptz, interval, interval) OWNER TO mailroom_owner;


-- ----------------------------------------------------------------------------
-- 8. Sending: submissions, outbound ledger, DSNs
-- ----------------------------------------------------------------------------
-- EmailSubmission (JMAP) + the delayed-submission engine (spec §5).
CREATE TABLE app.submissions (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id    app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  identity_id   app.ulid NOT NULL REFERENCES app.identities(id),
  -- ON DELETE CASCADE (migration 00014, mailroom#148): without it a message with
  -- a send record can never be hard-deleted — the Trash purge and account
  -- deletion both fail on it. What is worth keeping outlives the message
  -- independently (dsn_events SET NULLs; outbound_ledger is per-account).
  message_id    app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE, -- the draft/built message
  from_address  citext NOT NULL,               -- validated against identity (spec §5)
  envelope_to   citext[] NOT NULL,
  send_at       timestamptz NOT NULL DEFAULT now(), -- future = undo window / send-later
  -- ON DELETE SET NULL (migration 00084): the job sweep deletes finished job
  -- rows, and nothing reads a finished submission's job_id.
  job_id        app.ulid REFERENCES app.jobs(id) ON DELETE SET NULL,
  state         text NOT NULL DEFAULT 'scheduled', -- 'scheduled'|'canceled'|'sending'|'sent'|'failed'
  smtp_response text,
  created_at    timestamptz NOT NULL DEFAULT now(),
  sent_at       timestamptz,
  -- RETRY SAFETY for the offline send queue (migration 00025, #62). A send is not
  -- idempotent the way an Email/set patch is: without this, replaying a submission
  -- after a lost RESPONSE (dropped connection, closed laptop, proxy timeout) creates
  -- a second submission and mails the recipient twice. The client generates one key
  -- per queued action; a repeat returns the SUBMISSION THAT ALREADY EXISTS.
  --
  -- Deliberately NOT a constraint on message_id: that would forbid a legitimate
  -- re-send after an Undo Send cancellation, and it answers "has this draft been
  -- sent?" when a retry needs to know "is this the same attempt I already made?".
  -- Same shape as app.jobs.idempotency_key.
  --
  -- Nullable: pre-00025 rows have none, and a caller that supplies none (the CLI) is
  -- legal — it is simply not retry-safe, which is how everything behaved before.
  --
  -- LAST in the table on purpose: migration 00025 ADDs it, and ADD COLUMN appends, so
  -- declaring it mid-table here would make this file disagree with what the migration
  -- actually produces (migrate-check compares the two dumps and says so).
  idempotency_key text,
  CONSTRAINT submissions_idempotency_key_bounded
    CHECK (idempotency_key IS NULL OR length(idempotency_key) BETWEEN 8 AND 200),
  -- SEND & ARCHIVE (migration 00059, #648): the messages to archive WHEN AND
  -- ONLY WHEN this submission is actually sent. The send worker reads it in the
  -- transaction that marks the row 'sent'; a failed, cancelled or exhausted
  -- submission never reaches that point, so it archives nothing. Not a foreign
  -- key (no element FKs; a named message may be deleted before the send), so
  -- the worker re-resolves each id under RLS and skips what it cannot see.
  -- NULL = archive nothing.
  --
  -- LAST in the table on purpose, like idempotency_key above: 00059 ADDs it and
  -- ADD COLUMN appends, so declaring it anywhere else here would make this file
  -- disagree with what the migration chain produces (migrate-check).
  archive_on_success app.ulid[],
  CONSTRAINT submissions_archive_on_success_bounded
    CHECK (archive_on_success IS NULL OR cardinality(archive_on_success) BETWEEN 1 AND 100),
  -- DISMISSING A FAILED SEND (migration 00059): when the user took a
  -- permanently failed submission off the Outbox (EmailSubmission/set update
  -- `dismissed: true`). Nothing is deleted — not this record, not the draft —
  -- the Outbox simply stops listing it. The CHECK makes it unrepresentable on
  -- any state but 'failed', so a dismissed row is never a send still pending.
  -- LAST, after archive_on_success, in the order 00059 ADDs them (ADD COLUMN
  -- appends; migrate-check compares column order).
  dismissed_at timestamptz,
  CONSTRAINT submissions_dismissed_only_failed
    CHECK (dismissed_at IS NULL OR state = 'failed'),
  -- THE API KEY THAT MADE THIS SEND (migration 00076, #49), NULL for a
  -- person. ArchiveAfterSend reads it so a key's Send & archive is the key's
  -- and keeps no learned placement on the user's behalf. Provenance, not a
  -- foreign key (a key is revoked, never deleted). LAST, in ADD COLUMN order.
  api_key_id app.ulid
);
ALTER TABLE app.submissions ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.submissions FORCE ROW LEVEL SECURITY;
CREATE POLICY submissions_isolation ON app.submissions
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX submissions_user_state ON app.submissions (user_id, state, send_at);
-- Retry safety for the offline send queue (#62). Partial so the many NULL rows do not
-- collide, and per-user so two clients generating the same key cannot.
CREATE UNIQUE INDEX submissions_user_idempotency_key
  ON app.submissions (user_id, idempotency_key)
  WHERE idempotency_key IS NOT NULL;

-- Per-account, per-day outbound spend vs. provider caps (spec §5).
CREATE TABLE app.outbound_ledger (
  account_id    app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  day           date NOT NULL,
  sent_count    int NOT NULL DEFAULT 0,
  PRIMARY KEY (account_id, day)
);
ALTER TABLE app.outbound_ledger ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.outbound_ledger FORCE ROW LEVEL SECURITY;
CREATE POLICY outbound_ledger_isolation ON app.outbound_ledger
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- Parsed RFC 3464 DSNs / bounces, linked to the originating message (spec §4).
CREATE TABLE app.dsn_events (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  origin_message_id app.ulid REFERENCES app.messages(id) ON DELETE SET NULL,
  origin_submission_id app.ulid REFERENCES app.submissions(id) ON DELETE SET NULL,
  dsn_message_id app.ulid REFERENCES app.messages(id) ON DELETE SET NULL, -- the DSN itself
  recipient     citext NOT NULL,
  action        app.dsn_action NOT NULL,
  status_code   text,                          -- '5.1.1' etc.
  diagnostic    text,
  created_at    timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE app.dsn_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.dsn_events FORCE ROW LEVEL SECURITY;
CREATE POLICY dsn_events_isolation ON app.dsn_events
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX dsn_by_origin ON app.dsn_events (user_id, origin_message_id);

-- Read receipts (MDNs) that came back about mail we sent (migration 00115,
-- RFC 8098). The sibling of dsn_events: a row exists only when the MDN names a
-- message sent through Mailroom; `verified` says whether its From was
-- authenticated and is an address the message went to.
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

-- ----------------------------------------------------------------------------
-- 9. Triage & ML
-- ----------------------------------------------------------------------------
CREATE TABLE app.triage_scores (
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id    app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  score         real NOT NULL,                 -- 0..1 priority
  model_version text NOT NULL,
  top_features  jsonb NOT NULL DEFAULT '[]',   -- explainability (spec §8)
  scored_at     timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, message_id)
);
ALTER TABLE app.triage_scores ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.triage_scores FORCE ROW LEVEL SECURITY;
CREATE POLICY triage_scores_isolation ON app.triage_scores
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.feedback_events (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id    app.ulid REFERENCES app.messages(id) ON DELETE CASCADE,
  action        text NOT NULL,                 -- 'open','reply','archive_unread','star',...
  context       jsonb NOT NULL DEFAULT '{}',   -- reply latency, surface, etc.
  created_at    timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE app.feedback_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.feedback_events FORCE ROW LEVEL SECURITY;
CREATE POLICY feedback_events_isolation ON app.feedback_events
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX feedback_user_time ON app.feedback_events (user_id, created_at);
-- The clean-up ranking's neglect set (#53, migration 00062): the caller's
-- archive_unread events by message, without walking every other action.
CREATE INDEX feedback_archive_unread ON app.feedback_events (user_id, message_id)
  WHERE action = 'archive_unread';

-- Model registry: artifacts live in the blob store under blob discipline;
-- snapshots + lineage for rollback/reset (spec §8).
CREATE TABLE app.ml_models (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  model_kind    text NOT NULL,                 -- 'priority','labeler'
  version       int NOT NULL,
  parent_id     app.ulid REFERENCES app.ml_models(id),
  artifact_hash app.sha256 NOT NULL,           -- blob ref
  active        boolean NOT NULL DEFAULT false,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, model_kind, version)
);
ALTER TABLE app.ml_models ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.ml_models FORCE ROW LEVEL SECURITY;
CREATE POLICY ml_models_isolation ON app.ml_models
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE UNIQUE INDEX ml_models_one_active
  ON app.ml_models (user_id, model_kind) WHERE active;

CREATE TABLE app.rules (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  name          text NOT NULL,
  priority      int NOT NULL DEFAULT 100,
  conditions    jsonb NOT NULL,                -- T0 condition tree (spec §8)
  actions       jsonb NOT NULL,
  enabled       boolean NOT NULL DEFAULT true,
  system_suggested boolean NOT NULL DEFAULT false,
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- Optional message-kind binding (migration 00092): NULL = any kind, otherwise one
  -- of the internal/kind values. Validated in Go, not by a CHECK.
  kind          text,
  UNIQUE (user_id, name)
);
ALTER TABLE app.rules ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.rules FORCE ROW LEVEL SECURITY;
CREATE POLICY rules_isolation ON app.rules
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- Where the per-label classifier's ABSTENTIONS land (spec §8, #169): a queue of
-- "I do not know" for a human to answer. These are NOT labels — nothing here
-- affects mailbox membership, keywords or what any other client sees. Stored
-- rather than derived so the review queue cannot silently change under the
-- reader when a model retrains. Migration 00018 explains the rest.
CREATE TABLE app.label_suggestions (
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id  app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  label_id    app.ulid NOT NULL REFERENCES app.labels(id) ON DELETE CASCADE,
  -- ⚠ WHAT THIS MEANS DEPENDS ON `source` (migration 00036, #242). For a 'model'
  -- row it is the classifier's probability, in [0,1] and within the abstention
  -- band. For a 'rule' row it is rules.EvidenceConfidence(n) — a pure ORDERING
  -- RANK over how many messages the user filed under the label, with no
  -- probability semantics at all. It is NOT NULL, so a rule row has to put
  -- something here, and a constant would collapse the needs-a-category ORDER BY
  -- (jmap_email.go) to its date tie-break for every rule-sourced suggestion.
  confidence  double precision NOT NULL,
  model_version int NOT NULL DEFAULT 0,
  created_at  timestamptz NOT NULL DEFAULT now(),
  -- WHY (migration 00019, #176): the raw []ml.FeatureContribution behind the
  -- confidence, in the SAME shape as app.triage_scores.top_features so both
  -- "why?" panels render through one function. Nullable with no default: NULL is
  -- "no record of why" (a suggestion older than the column, or a model that
  -- could not explain itself) and '[]' is "the model explained and had nothing
  -- to say" — a default would turn the first into a claim of the second.
  --
  -- A rule-sourced row fills it with the same shape, using the `text` field
  -- (ml.FeatureContribution.Text) to carry a literal rendered condition —
  -- "alias is shop@example.com" — instead of a feature key, plus a trailing
  -- entry naming the evidence count. Weights are 0 there and that is deliberate:
  -- an AND rule's conjuncts are each individually necessary, so no per-conjunct
  -- weight exists to report and inventing one would be a fabricated number.
  --
  -- LAST, after created_at, because migrate-check diffs pg_dump output and
  -- ALTER TABLE ADD COLUMN appends: a tidier position here would read as drift.
  reasons     jsonb,
  -- WHICH SYSTEM ASKED (migration 00036, #242): 'model' = the per-label
  -- classifier via ingest's classifyMessage; 'rule' = an induced rule's
  -- `suggestLabel` action via applyRules. The client BRANCHES on this to decide
  -- whether confidence may be rendered as a percentage — for a rule row it may
  -- not, and the evidence count in `reasons` is shown instead. DEFAULT 'model' is
  -- a statement of fact, not an assumption: classifyMessage was the only writer
  -- this table ever had before #242.
  --
  -- After `reasons` for the same reason `reasons` is after `created_at`.
  source      text NOT NULL DEFAULT 'model',
  CONSTRAINT label_suggestions_source_known CHECK (source IN ('model', 'rule')),
  PRIMARY KEY (user_id, message_id, label_id)
);
ALTER TABLE app.label_suggestions ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.label_suggestions FORCE ROW LEVEL SECURITY;
CREATE POLICY label_suggestions_isolation ON app.label_suggestions
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX label_suggestions_by_confidence
  ON app.label_suggestions (user_id, confidence DESC, message_id);

-- "This message does not need a category" (migration 00019, #176). The queue is
-- everything nothing has categorised — an open suggestion OR no label at all —
-- so a dismissal cannot be expressed by deleting suggestion rows: the message
-- would still be unlabelled and still queued. This is the tombstone that lets
-- the queue actually reach empty, and that stops a future retrain re-asking a
-- question the user already declined. It records NOTHING about a label being
-- wrong.
CREATE TABLE app.category_dismissals (
  user_id      app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id   app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  dismissed_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, message_id)
);
ALTER TABLE app.category_dismissals ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.category_dismissals FORCE ROW LEVEL SECURITY;
CREATE POLICY category_dismissals_isolation ON app.category_dismissals
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- Content hashes a message USED to have, before its bytes were replaced in
-- place (migration 00033, #260). Today that happens in exactly one place:
-- compose-time PGP signing at submit (#47 increment 5).
--
-- ⚠ It exists because signing broke an assumption dedup relied on. The copy
-- already APPENDed to IMAP Drafts holds the pre-signature bytes, and once the
-- local row's hash moves, a sync that reads Drafts before the expunge lands
-- ingests that stale copy as a NEW message — a stray unsigned draft for a
-- message the user has already sent. Observed on a real send, not predicted:
-- sync beat the expunge by seven seconds.
--
-- The tombstone maps to the message id rather than being a bare denylist,
-- because the message was mutated IN PLACE and its id is still correct — so
-- ingest records the stale delivery as provenance against the real message,
-- exactly as the other dedup paths do (#206), instead of discarding it.
CREATE TABLE app.superseded_content (
  user_id      app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  content_hash bytea NOT NULL,
  message_id   app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  created_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, content_hash)
);
COMMENT ON TABLE app.superseded_content IS
  'Content hashes a message USED to have, after its bytes were replaced in '
  'place (currently only compose-time PGP signing). Ingest consults this so a '
  'stale IMAP copy of the pre-replacement bytes is recognised as the same '
  'message rather than ingested as a new one (#260).';
ALTER TABLE app.superseded_content ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.superseded_content FORCE ROW LEVEL SECURITY;
CREATE POLICY superseded_content_isolation ON app.superseded_content
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

ALTER TABLE app.message_labels
  ADD CONSTRAINT message_labels_applied_by_rule_fk
  FOREIGN KEY (applied_by_rule_id) REFERENCES app.rules(id) ON DELETE SET NULL;

-- When a user takes back what a rule did (migration 00020, #170). Removing a
-- label is a DELETE, so the attribution goes with it and the rule keeps firing
-- forever with nothing recording that a human disagreed. ONE row per (rule,
-- message, label), not per event: a user who removes the same label twice has
-- been wronged about one message twice, and counting events would measure how
-- stubborn a rule is rather than how wrong. Evidence only — nothing here
-- disables or edits a rule; it enables the OFFER to narrow one.
CREATE TABLE app.rule_corrections (
  user_id      app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  rule_id      app.ulid NOT NULL REFERENCES app.rules(id) ON DELETE CASCADE,
  message_id   app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  label_id     app.ulid NOT NULL REFERENCES app.labels(id) ON DELETE CASCADE,
  corrected_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, rule_id, message_id, label_id)
);
ALTER TABLE app.rule_corrections ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.rule_corrections FORCE ROW LEVEL SECURITY;
CREATE POLICY rule_corrections_isolation ON app.rule_corrections
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX rule_corrections_by_rule
  ON app.rule_corrections (user_id, rule_id);

-- Remembering "show remote content", per sender (#202, migration 00021).
--
-- Remote images are blocked by default (spec §11) and the affordance that loads
-- them was per-message and did NOT persist, because "I trusted this one newsletter
-- once" must not become "this sender may track me forever". That is right about a
-- BLANKET allow; what it left missing was anywhere to record a NARROW one, so the
-- only choices were asking every time and never asking — and asking every time
-- about the same newsletter is how a safe default becomes something users route
-- around.
--
-- TWO MATCHERS, ONE CONCEPT: 'address' is exactly this From, 'domain' is anyone at
-- example.com. A person is an address; a publisher is a domain (one sender can reach
-- a mailbox from both mail.vendor.example and email.vendor-alt.example), so an
-- address-only allow would ask repeatedly about one decision.
--
-- NOT a flag on app.contacts: those rows are auto-created from received mail
-- (ADR-014), so a flag there mixes an explicit human decision into machine-made
-- rows, and a domain is not a contact. One table = one revocation path = one list
-- to audit, and auditability is load-bearing: an allow nobody can see or revoke is
-- the permanent consent the original comment feared, moved into a database.
--
-- NO GLOBAL ROW, by construction: the CHECK admits no kind='all' and there is no
-- wildcard value, so the schema cannot express "load everything" and no future UI
-- can accidentally offer it.
--
-- The SERVER still parks every remote URL unconditionally (internal/api/sanitize.go
-- never branches on a preference). This table is read by the CLIENT to decide what
-- to un-park — docs/hostile-content.md §2.3.
CREATE TABLE app.remote_allows (
  id         app.ulid PRIMARY KEY,
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  kind       text NOT NULL CHECK (kind IN ('address', 'domain')),
  value      citext NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, kind, value)
);
ALTER TABLE app.remote_allows ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.remote_allows FORCE ROW LEVEL SECURITY;
CREATE POLICY remote_allows_isolation ON app.remote_allows
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX remote_allows_user_created
  ON app.remote_allows (user_id, created_at DESC);

-- Signatures and templates: named, reusable compose text (#56, migration 00022).
--
-- ONE TABLE FOR BOTH because they are the same thing wearing two hats — a named
-- piece of body text the user wrote once and reuses. A signature is appended and may
-- belong to an identity; a template seeds a whole message and never does. Everything
-- else (name, both bodies, which is default, editing, deleting) is identical, and
-- two tables would mean two JMAP objects and two settings surfaces for one question.
--
-- identities.signature_html STAYS and keeps working: it holds exactly one signature
-- per identity, is read by the JMAP Identity object's htmlSignature that clients
-- already use, and is treated as that identity's default when this table has nothing
-- for it. #56 only adds the ability to have SEVERAL and pick.
--
-- identity_id nullable, and the states differ: a signature with an identity is
-- offered when sending as that address (spec §5 — the signature for shop@ is not the
-- one for work@); with NULL it is offered for any. A template is CHECKed to never
-- have one. At most one default per (user, kind, identity), enforced by partial
-- unique indexes rather than application code, because two defaults is a state no UI
-- can render honestly.
CREATE TABLE app.compose_snippets (
  id          app.ulid PRIMARY KEY,
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  kind        text NOT NULL CHECK (kind IN ('signature', 'template')),
  identity_id app.ulid REFERENCES app.identities(id) ON DELETE CASCADE,
  CONSTRAINT compose_snippets_template_has_no_identity
    CHECK (kind <> 'template' OR identity_id IS NULL),
  name        text NOT NULL,
  body_html   text NOT NULL DEFAULT '',
  body_text   text NOT NULL DEFAULT '',
  CONSTRAINT compose_snippets_has_a_body
    CHECK (body_html <> '' OR body_text <> ''),
  is_default  boolean NOT NULL DEFAULT false,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, kind, name)
);
ALTER TABLE app.compose_snippets ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.compose_snippets FORCE ROW LEVEL SECURITY;
CREATE POLICY compose_snippets_isolation ON app.compose_snippets
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE UNIQUE INDEX compose_snippets_one_default_per_identity
  ON app.compose_snippets (user_id, kind, identity_id)
  WHERE is_default AND identity_id IS NOT NULL;
CREATE UNIQUE INDEX compose_snippets_one_default_no_identity
  ON app.compose_snippets (user_id, kind)
  WHERE is_default AND identity_id IS NULL;
CREATE INDEX compose_snippets_user_kind ON app.compose_snippets (user_id, kind, name);

-- SAVED SEARCHES / SMART FOLDERS (migration 00024, #57). A named query, plus a
-- boolean for whether it is pinned to the sidebar — the matrix lists "saved
-- searches" and "smart folders" as two rows, but they are one feature and a flag.
--
-- The query is the OPERATOR STRING as typed, not a parsed filter tree, so a saved
-- search runs through exactly the same path as typing it: there is no second
-- interpretation that could disagree with the first. It is also what the user can
-- read back and edit. The accepted cost is that an invalid query (a label deleted
-- later) fails when it RUNS rather than when it was saved — the same failure typing
-- it by hand gives, so not a new class of surprise.
--
-- Local Mailroom state only: there is no IMAP concept to mirror, nothing is written
-- back, and it syncs between the user's own devices through the change log.
CREATE TABLE app.saved_searches (
  id         app.ulid PRIMARY KEY,
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  name       text NOT NULL,
  query      text NOT NULL,
  CONSTRAINT saved_searches_query_not_blank CHECK (btrim(query) <> ''),
  CONSTRAINT saved_searches_query_bounded   CHECK (length(query) <= 2000),
  CONSTRAINT saved_searches_name_not_blank  CHECK (btrim(name) <> ''),
  CONSTRAINT saved_searches_name_bounded    CHECK (length(name) <= 120),
  in_sidebar boolean NOT NULL DEFAULT true,
  -- Explicit ordering: the sidebar is a place a person arranges. Ties break by name
  -- so the order is total and stable rather than planner-dependent.
  position   int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  -- A block above the Inbox list (ADR-069). The position is a fraction, so a block
  -- moves between two others by changing its own row only.
  in_inbox        boolean NOT NULL DEFAULT false,
  inbox_position  double precision NOT NULL DEFAULT 0
    CONSTRAINT saved_searches_inbox_position_bounded CHECK (inbox_position BETWEEN -1e6 AND 1e6),
  inbox_collapsed boolean NOT NULL DEFAULT false,
  UNIQUE (user_id, name)
);
ALTER TABLE app.saved_searches ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.saved_searches FORCE ROW LEVEL SECURITY;
CREATE POLICY saved_searches_isolation ON app.saved_searches
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX saved_searches_user_sidebar ON app.saved_searches (user_id, position, name);

-- ----------------------------------------------------------------------------
-- 10. Contacts (spec §10a)
-- ----------------------------------------------------------------------------
CREATE TABLE app.contacts (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  display_name  text NOT NULL DEFAULT '',
  vip           boolean NOT NULL DEFAULT false,
  blocked       boolean NOT NULL DEFAULT false,
  notes         text NOT NULL DEFAULT '',
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- BLOCK SENDER (#59, migration 00061): where new mail from a blocked
  -- contact's addresses goes at ingest ('junk' is the default), and when it
  -- was blocked. blocked_at is set exactly while blocked is true. Declared
  -- LAST to match ADD COLUMN's append order (migrate-check).
  block_destination text NOT NULL DEFAULT 'junk' CHECK (block_destination IN ('junk', 'trash')),
  blocked_at    timestamptz,
  -- SAVED CONTACTS, NAME, MERGE (#816, migration 00072, ADR-041). Declared
  -- LAST to match ADD COLUMN's append order (migrate-check).
  -- saved_at: non-NULL = listed on the Contacts page (and when it was saved).
  saved_at      timestamptz,
  -- the user's own name for them; ingest never writes it. Displayed name is
  -- COALESCE(user_display_name, display_name).
  user_display_name text,
  -- a tombstone: merged into that contact, hidden from every read, kept so
  -- Contact/separate can restore its own state.
  merged_into   app.ulid REFERENCES app.contacts(id) ON DELETE CASCADE,
  CONSTRAINT contacts_blocked_stamped CHECK (blocked = (blocked_at IS NOT NULL)),
  CONSTRAINT contacts_notes_length CHECK (char_length(notes) <= 4000),
  CONSTRAINT contacts_user_display_name_length CHECK (char_length(user_display_name) <= 200)
);
ALTER TABLE app.contacts ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contacts FORCE ROW LEVEL SECURITY;
CREATE POLICY contacts_isolation ON app.contacts
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
-- VIP and blocked contacts are a handful among thousands of auto-derived rows,
-- and both sets are read hot: is:vip and the push counter (VIP), Settings and
-- the ingest-time block (blocked) (#59).
CREATE INDEX contacts_user_vip ON app.contacts (user_id) WHERE vip;
CREATE INDEX contacts_user_blocked ON app.contacts (user_id) WHERE blocked;
-- The contacts merged into a contact, for Contact/get (#338, migration 00124).
CREATE INDEX contacts_user_merged ON app.contacts (user_id, merged_into) WHERE merged_into IS NOT NULL;

CREATE TABLE app.contact_addresses (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  contact_id    app.ulid NOT NULL REFERENCES app.contacts(id) ON DELETE CASCADE,
  address       citext NOT NULL,
  -- the alias story: which of MY addresses this correspondent used (spec §5)
  reached_me_at citext,
  first_seen_at timestamptz NOT NULL DEFAULT now(),
  last_seen_at  timestamptz NOT NULL DEFAULT now(),
  seen_count    int NOT NULL DEFAULT 1,
  -- How many times the USER has written to this address (migration 00016,
  -- mailroom#157). seen_count counts mail RECEIVED, so it measures how loudly a
  -- sender talks at you — which made a daily newsletter the "best known" contact
  -- in the mailbox and wrecked priority scoring. This is the signal that actually
  -- means correspondence. Bumped when a message whose From is one of the user's
  -- own identities is ingested, so an imported Sent folder counts too.
  outbound_count int NOT NULL DEFAULT 0,
  -- (migration 00072, #816) the home contact this address was merged in from
  -- (now a tombstone); NULL while it is in its home contact.
  merged_from_contact app.ulid REFERENCES app.contacts(id) ON DELETE SET NULL,
  UNIQUE (user_id, address)
);
ALTER TABLE app.contact_addresses ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_addresses FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_addresses_isolation ON app.contact_addresses
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE INDEX contact_addresses_by_contact ON app.contact_addresses (user_id, contact_id);

-- Discovered public keys for correspondents (WKD/Autocrypt/manual).
CREATE TABLE app.contact_keys (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  contact_id    app.ulid NOT NULL REFERENCES app.contacts(id) ON DELETE CASCADE,
  kind          app.key_kind NOT NULL,
  fingerprint   text NOT NULL,
  public_key    bytea NOT NULL,
  source        text NOT NULL,                 -- 'wkd'|'autocrypt'|'manual'|'keyserver'
  fetched_at    timestamptz NOT NULL DEFAULT now(),
  -- (migration 00068, #47) the carrying message was authenticated for its From
  -- domain (DMARC pass / aligned local DKIM). Encryption ignores autocrypt keys
  -- where this is false; existing rows are false (nobody checked).
  authenticated boolean NOT NULL DEFAULT false,
  -- (migration 00069, #47) the user chose "keep the old key": never encrypted
  -- to, and a signature by it keeps showing as a changed key.
  refused       boolean NOT NULL DEFAULT false,
  -- (migration 00071, #815) soft delete: ContactKey/set destroy sets it, every
  -- reader that picks a key for encryption, verification or "current" display
  -- excludes the row, and a re-sighting revives it (ADR-040 §11).
  removed_at    timestamptz,
  -- (migration 00071, #818) when ContactKey/refresh last asked WKD about it.
  checked_at    timestamptz,
  -- (migration 00072, #816) the home contact this key was merged in from.
  merged_from_contact app.ulid REFERENCES app.contacts(id) ON DELETE SET NULL,
  UNIQUE (user_id, contact_id, fingerprint)
);
ALTER TABLE app.contact_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_keys FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_keys_isolation ON app.contact_keys
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- Correspondent key history (migration 00071, #815, ADR-040 §11): one row per
-- real change to a held key, appended in the same savepoint as the change.
-- change_log cannot serve (it is compacted). No change_log row of its own.
CREATE TABLE app.contact_key_events (
  id             app.ulid PRIMARY KEY,
  user_id        app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  contact_key_id app.ulid NOT NULL REFERENCES app.contact_keys(id) ON DELETE CASCADE,
  kind           text NOT NULL CHECK (kind IN ('first_seen', 'renewed', 'updated', 'revoked_seen',
                                               'pinned', 'refused', 'removed')),
  source         text NOT NULL CHECK (source IN ('autocrypt', 'wkd', 'manual', 'keyserver', 'user') OR source ~ '^vouched:[0-9A-F]{40}([0-9A-F]{24})?$'),
  at             timestamptz NOT NULL DEFAULT now(),
  expires_at     timestamptz
);
CREATE INDEX contact_key_events_by_key ON app.contact_key_events (user_id, contact_key_id, at);
ALTER TABLE app.contact_key_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_key_events FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_key_events_isolation ON app.contact_key_events
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- What each Contact/merge borrowed (migration 00073, #834, ADR-041 §4): into's
-- state before the merge, the combined state the merge wrote, and the address
-- rows it moved. A separate that takes every one of those addresses back
-- restores each of into's fields that still equals what the merge wrote, and
-- deletes the row. The states are JSONB snapshots read back whole, never
-- queried by field. No change_log row of its own (not a JMAP object).
CREATE TABLE app.contact_merges (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  into_contact  app.ulid NOT NULL REFERENCES app.contacts(id) ON DELETE CASCADE,
  from_contact  app.ulid NOT NULL REFERENCES app.contacts(id) ON DELETE CASCADE,
  addresses     app.ulid[] NOT NULL,
  before_state  jsonb NOT NULL,
  after_state   jsonb NOT NULL,
  merged_at     timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT contact_merges_two_contacts CHECK (into_contact <> from_contact)
);
CREATE INDEX contact_merges_by_into ON app.contact_merges (user_id, into_contact, id);
ALTER TABLE app.contact_merges ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_merges FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_merges_isolation ON app.contact_merges
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- Contact details (migration 00122, #338, ADR-066): phones, postal addresses,
-- links, birthday. Part of the Contact object, so a write rides with the
-- contact's own change row; a merge moves them and records their home.
CREATE TABLE app.contact_details (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  contact_id    app.ulid NOT NULL REFERENCES app.contacts(id) ON DELETE CASCADE,
  kind          text NOT NULL CHECK (kind IN ('phone', 'address', 'url', 'organization',
                                              'title', 'birthday', 'nickname', 'note')),
  label         text NOT NULL DEFAULT '',
  -- what is shown; for an address, its parts on one line.
  value         text NOT NULL,
  -- an address's seven parts in vCard ADR order (PO box, extended, street,
  -- locality, region, postal code, country); NULL for every other kind.
  parts         text[],
  position      int NOT NULL,
  -- the home contact this detail was merged in from (now a tombstone), as on
  -- contact_addresses; NULL while it is in its home contact.
  merged_from_contact app.ulid REFERENCES app.contacts(id) ON DELETE SET NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT contact_details_label_length CHECK (char_length(label) <= 60),
  CONSTRAINT contact_details_value_length CHECK (char_length(value) BETWEEN 1 AND 4000),
  CONSTRAINT contact_details_parts CHECK ((kind = 'address') = (parts IS NOT NULL)
                                          AND (parts IS NULL OR cardinality(parts) = 7))
);
CREATE INDEX contact_details_by_contact ON app.contact_details (user_id, contact_id, position);
ALTER TABLE app.contact_details ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_details FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_details_isolation ON app.contact_details
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- Trust on first use for encryption (migration 00068, #47, ADR-038): the
-- fingerprint actually encrypted to for each address. A later send whose
-- resolved key differs is refused until the user confirms the change.
CREATE TABLE app.contact_key_pins (
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  address     citext NOT NULL,
  fingerprint text NOT NULL,
  source      text NOT NULL,
  pinned_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, address)
);
ALTER TABLE app.contact_key_pins ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_key_pins FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_key_pins_isolation ON app.contact_key_pins
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- ----------------------------------------------------------------------------
-- 11. User keys, API keys, push, audit, AI providers
-- ----------------------------------------------------------------------------
-- User signing/encryption keys. PRIVATE material is wrapped and usable only
-- via the crypto process (spec §9); this table stores wrapped bytes + refs.
CREATE TABLE app.user_keys (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  identity_id   app.ulid REFERENCES app.identities(id) ON DELETE SET NULL,
  kind          app.key_kind NOT NULL,
  fingerprint   text NOT NULL,
  public_key    bytea NOT NULL,
  private_key_ct bytea,                        -- wrapped; NULL for public-only entries
  dek_id        app.ulid,
  envelope_ver  smallint NOT NULL DEFAULT 1,
  decrypt_only  boolean NOT NULL DEFAULT false, -- retired keys kept forever (spec §9)
  wkd_published boolean NOT NULL DEFAULT false,
  created_at    timestamptz NOT NULL DEFAULT now(),
  revoked_at    timestamptz,
  -- Where the private half came from (migration 00039, #54). NULLABLE ON
  -- PURPOSE: NULL means NOT RECORDED, for rows written before 00039 existed.
  --
  -- ⚠ 'generated' means Mailroom holds the ONLY copy, so a hard delete destroys
  -- it and retroactively makes already-exported PGP mail unreadable. 'imported'
  -- means the user holds it elsewhere and losing this copy costs them nothing.
  -- NULL MUST NEVER BE READ AS 'imported' — see the migration for why the
  -- unknown case is the cautious one, not the safe one.
  --
  -- ⚠ IT SITS AFTER revoked_at BECAUSE ADD COLUMN APPENDS, AND migrate-check
  -- COMPARES COLUMN ORDER. Declaring it next to the other key-state columns,
  -- where it reads better, put it before created_at here and last in a
  -- migrations-built database — semantically identical, and a migrate-check
  -- DRIFT failure. Do not "tidy" it back up the struct.
  origin        text,
  -- (migration 00071, #815) when the key stopped being used (retire or revoke,
  -- whichever came first). NULL = NOT RECORDED, never "never retired": rows
  -- retired before 00071 have no date. LAST for the same reason as origin.
  retired_at    timestamptz,
  -- (migration 00071, #817) the key that replaced this one (UserKey/replace).
  replaced_by   app.ulid REFERENCES app.user_keys(id) ON DELETE SET NULL,
  CONSTRAINT user_keys_origin_known CHECK (origin IN ('generated', 'imported')),
  UNIQUE (user_id, fingerprint)
);
ALTER TABLE app.user_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.user_keys FORCE ROW LEVEL SECURITY;
CREATE POLICY user_keys_isolation ON app.user_keys
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- What actually seals private_key_ct, recorded in the database itself
-- (migration 00030, ADR-024). dek_id predates ADR-024 and is NULL for pgp rows;
-- see the migration for why it is documented rather than dropped.
COMMENT ON TABLE app.user_keys IS
  'The user''s own signing/encryption keys. For kind=''pgp'', private_key_ct is '
  'sealed by the CRYPTO PROCESS under its own root secret (ADR-024), not under '
  'the application master key: pgp root -> HKDF(salt=user_id, '
  'info="mailroom-pgp-v1") -> wrapping key, which is derived per user and never '
  'stored. The application can read this ciphertext and cannot open it. '
  'Mutations append a ''Key'' change_log row.';

COMMENT ON COLUMN app.user_keys.origin IS
  'Where the private half came from: ''generated'' (minted in the crypto '
  'process; Mailroom holds the ONLY copy) or ''imported'' (the user holds it '
  'elsewhere too). NULL means NOT RECORDED — rows predating migration 00039, '
  'whose origin is unrecoverable. NULL must never be read as ''imported'': a '
  'hard delete of a generated key is irreversible and retroactively destroys '
  'the readability of already-exported mail (#54, ADR-024).';

COMMENT ON COLUMN app.user_keys.private_key_ct IS
  'Sealed private key (crypto.Seal envelope). For kind=''pgp'' the sealing key '
  'is derived from the crypto process''s independent root, and the AEAD '
  'associated data binds BOTH user_id and this row''s id — so moving these bytes '
  'to another user''s row, or another key''s row, yields ciphertext that does not '
  'open. NULL for public-only entries.';

COMMENT ON COLUMN app.user_keys.dek_id IS
  'UNUSED AND NULL FOR kind=''pgp'' (ADR-024). It dates from the pre-ADR-024 '
  'design in which private keys were sealed under the application''s master-key '
  'DEK hierarchy. They are not: the crypto process derives the wrapping key from '
  'its OWN root and stores no DEK. Do not infer from this column that a '
  'master-key holder can recover PGP private keys — they cannot, and that is the '
  'property the separate process exists for.';

COMMENT ON COLUMN app.user_keys.envelope_ver IS
  'internal/crypto envelope version of private_key_ct (crypto.Version1 = 1). '
  'Bumped by a change to the sealing scheme, not by key rotation.';

COMMENT ON COLUMN app.user_keys.identity_id IS
  'The identity this key signs for, or NULL if unbound. Binding also sets '
  'app.identities.default_key_id, which is a mutation of a JMAP-visible object '
  'and therefore appends an ''Identity'' change_log row of its own.';

-- The PGP root's boot-time check (migration 00055, #525). One row: a one-way
-- value derived from the crypto process's root, recorded at its first boot
-- against this database and compared at every boot after, so a restore paired
-- with the wrong root refuses to start instead of serving healthily until the
-- first signature fails. The migration carries the full argument — why a check
-- value rather than unsealing a stored key, and the trust-on-first-use bound
-- for a database that predates it.
--
-- ⚠ THE INVERSE OF "NO IDENTITY, NO ROWS". Its one row is visible ONLY where
-- app.current_user_id() IS NULL (a SystemTx — the crypto process's boot), and
-- is invisible and uninsertable under any user's identity. mailroom_app gets
-- SELECT and INSERT only (section 13): with no UPDATE and no DELETE, the
-- application — which shares that role — can neither overwrite the value nor
-- delete it. Resetting it is a superuser act.
CREATE TABLE app.pgp_root_check (
  singleton   boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  info        text NOT NULL,
  check_value bytea NOT NULL CHECK (octet_length(check_value) = 32),
  recorded_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE app.pgp_root_check ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.pgp_root_check FORCE ROW LEVEL SECURITY;
CREATE POLICY pgp_root_check_system_read ON app.pgp_root_check
  FOR SELECT TO mailroom_app
  USING (app.current_user_id() IS NULL);
CREATE POLICY pgp_root_check_system_record ON app.pgp_root_check
  FOR INSERT TO mailroom_app
  WITH CHECK (app.current_user_id() IS NULL);

COMMENT ON TABLE app.pgp_root_check IS
  'One row: HKDF(pgp root, info="mailroom-pgp-root-check-v1"), recorded by the '
  'crypto process at its first boot against this database and compared at '
  'every boot after; a mismatch stops it before it listens (#525). Claims only '
  '"this is the root this database was built with", not "this root opens the '
  'stored keys" — the restore drill proves that. Not a secret. Insert-only for '
  'mailroom_app; resetting it is a superuser act (docs/backup-restore-runbook.md).';

-- WKD publication (migration 00031, #48; re-owned by 00035, #266). The
-- anonymous, cross-user lookup path. The definer is subject to RLS, so this
-- policy IS the exposure — written out here rather than hidden inside a
-- function body.
CREATE POLICY user_keys_wkd_lookup ON app.user_keys
  FOR SELECT TO mailroom_wkd
  USING (wkd_published);

-- ⚠ THE DEFINER RUNS AS mailroom_wkd, A ROLE THAT OWNS NO TABLES, AND THAT IS
-- THE WHOLE DESIGN (migration 00035, Forgejo #266).
--
-- Three earlier attempts tried to narrow mailroom_owner instead, and all three
-- failed for one reason none of them named: a SECURITY DEFINER that runs as the
-- TABLE OWNER can never be narrowed. PostgreSQL executes a foreign key's
-- referential-integrity action with the privileges of the table owner, so
-- taking SELECT away from that role takes it away from every ON DELETE CASCADE
-- and ON DELETE SET NULL at the same time.
--
--   #48    column GRANT excluding the sealed column  -> inert (owners hold
--                                                      column privileges implicitly)
--   #257   added a column-level REVOKE               -> inert (a column revoke
--                                                      cannot remove a table-level one)
--   00032  table REVOKE + narrow re-GRANT            -> effective, and it broke
--                                                      every cascade into these two
--                                                      tables. Live for 15 hours.
--   00034  restored the grant                        -> narrowing became decoration
--
-- mailroom_wkd owns nothing, so it has no implicit privileges to fall back on
-- and nothing else in the database runs as it. What is absent from the grants
-- below is genuinely absent, and removing it cannot break anything else.
--
-- app.identities omits display_name, signature_html, account_id and
-- default_key_id — nothing sealed lives here, so the stakes are privacy rather
-- than key compromise; it gets the same treatment anyway.
GRANT USAGE ON SCHEMA app TO mailroom_wkd;
GRANT SELECT (id, user_id, address, domain, kind, enabled, wkd_hash)
  ON app.identities TO mailroom_wkd;
-- app.user_keys omits private_key_ct, dek_id and envelope_ver: the sealed
-- material, and the envelope metadata describing how to open it.
GRANT SELECT (id, user_id, identity_id, kind, fingerprint, public_key,
              wkd_published, decrypt_only, revoked_at, created_at)
  ON app.user_keys TO mailroom_wkd;

-- ⚠ WHAT THIS BUYS, AND WHAT IT DOES NOT. Rewriting the function body to select
-- private_key_ct now fails at runtime with `permission denied` — the privilege
-- is not there to use, which is the property #48 claimed and never had.
--
-- It does NOT make mailroom_owner powerless: it owns these tables and can read
-- anything in them, exactly as before #257. That is inherent to ownership and is
-- no longer where the boundary sits. The boundary is that the anonymous,
-- cross-user path does not run as an owner at all. mailroom_owner keeps its
-- table-level SELECT (migration 00034) because the cascades above depend on it.
--
-- Safe for backups: scripts/backup.sh refuses to dump unless the connecting
-- role has rolsuper or rolbypassrls, so neither role is ever the dump role.

-- Since migration 00070 (#795, ADR-040) it returns every published PGP key at
-- the address that is live OR REVOKED — live first, newest first, at most 8 —
-- so a revoked key keeps being served after the current one and correspondents
-- who refresh the address learn of the revocation. A retired-but-unrevoked key
-- stays out. store.LookupWKDKey picks what is served (expiry is in the packets).
CREATE OR REPLACE FUNCTION app.wkd_public_key(p_domain text, p_hash text)
RETURNS TABLE (address text, public_key bytea, fingerprint text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT i.address::text, k.public_key, k.fingerprint
    FROM app.identities i
    JOIN app.user_keys k
      ON k.identity_id = i.id AND k.user_id = i.user_id
   WHERE i.wkd_hash = p_hash
     AND i.kind = 'fixed'
     AND i.enabled
     AND lower(split_part(i.address::text, '@', 2)) = lower(p_domain)
     AND k.wkd_published
     AND k.kind = 'pgp'
     AND (k.revoked_at IS NOT NULL OR NOT k.decrypt_only)
   ORDER BY (k.revoked_at IS NULL) DESC, k.created_at DESC
   LIMIT 8
$$;

-- ⚠ OWNING AN OBJECT IN A SCHEMA REQUIRES CREATE ON THAT SCHEMA, checked at
-- ALTER time only. Granting it permanently would let the WKD role create objects
-- in app — the kind of privilege this design exists to withhold. Grant,
-- transfer, take it back.
GRANT CREATE ON SCHEMA app TO mailroom_wkd;
ALTER FUNCTION app.wkd_public_key(text, text) OWNER TO mailroom_wkd;
REVOKE CREATE ON SCHEMA app FROM mailroom_wkd;

REVOKE ALL ON FUNCTION app.wkd_public_key(text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.wkd_public_key(text, text) TO mailroom_app;

COMMENT ON FUNCTION app.wkd_public_key(text, text) IS
  'Anonymous, cross-user WKD lookup. Owned by mailroom_wkd — a role that owns '
  'no tables and holds only the narrow column grants this needs — so it CANNOT '
  'read private_key_ct even if this body were rewritten to try (#266). Owning '
  'it with mailroom_owner, as #48/#257 did, made that guarantee unobtainable: '
  'a table owner must keep full privileges or foreign-key cascades fail.';

ALTER TABLE app.identities
  ADD CONSTRAINT identities_default_key_fk
  FOREIGN KEY (default_key_id) REFERENCES app.user_keys(id) ON DELETE SET NULL;

-- Scoped API keys / PATs (spec §13a). Hardened defaults live in app logic;
-- the schema records limits so they are enforceable + auditable.
CREATE TABLE app.api_keys (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  name          text NOT NULL,
  token_hash    bytea UNIQUE,                  -- hash only; token shown once (NULL for an OAuth grant)
  scopes        text[] NOT NULL,               -- 'mail:read','mail:send',...
  account_ids   app.ulid[],                    -- NULL = all the user's accounts
  label_ids     app.ulid[],                    -- optional label restriction
  confirm_mode  boolean NOT NULL DEFAULT false,
  rate_per_min  int NOT NULL DEFAULT 60,       -- mandatory (spec §13a)
  daily_budget  int NOT NULL DEFAULT 500,      -- mandatory (spec §13a)
  created_at    timestamptz NOT NULL DEFAULT now(),
  last_used_at  timestamptz,
  revoked_at    timestamptz,
  -- Migration 00074 (#49, ADR-042), appended in ADD COLUMN order. Which
  -- DESTRUCTIVE scopes wait for a human; supersedes confirm_mode above, which is
  -- never read and stays until a contract step (ADR-008).
  confirm_scopes text[] NOT NULL DEFAULT '{}',
  -- The first characters of the token body, so a list can say which key is
  -- which (35 of 256 bits). The token itself is never stored.
  token_hint    text NOT NULL DEFAULT '',
  -- Set by the mass-delete rule (when suspend_on_anomaly) or by hand; unlike
  -- revoked_at it can be cleared.
  suspended_at  timestamptz,
  suspended_reason text,
  suspend_on_anomaly boolean NOT NULL DEFAULT true,
  -- Migration 00087 (ADR-050): a grant to an OAuth client is a row here with
  -- kind 'oauth'. It has no token_hash (its tokens are app.oauth_tokens); a key
  -- row has all the oauth_* fields NULL, a grant row has all of them set.
  kind          text NOT NULL DEFAULT 'key',
  oauth_client_id    text,
  oauth_client_name  text,
  oauth_client_kind  text,
  oauth_redirect_host text,
  UNIQUE (user_id, name),
  CONSTRAINT api_keys_scopes_closed CHECK (
    cardinality(scopes) > 0 AND scopes <@ ARRAY['mail:read','mail:send','mail:draft','mail:move',
      'mail:delete','labels:read','labels:write','search:read','contacts:read','contacts:write']::text[]),
  CONSTRAINT api_keys_confirm_destructive CHECK (
    confirm_scopes <@ ARRAY['mail:send','mail:delete']::text[]),
  CONSTRAINT api_keys_rate_bounds CHECK (rate_per_min BETWEEN 1 AND 600),
  CONSTRAINT api_keys_budget_bounds CHECK (daily_budget BETWEEN 1 AND 20000),
  CONSTRAINT api_keys_hash_is_sha256 CHECK (octet_length(token_hash) = 32),
  CONSTRAINT api_keys_kind_known CHECK (kind IN ('key', 'oauth')),
  CONSTRAINT api_keys_oauth_client_kind_known CHECK (oauth_client_kind IN ('cimd', 'registered', 'manual')),
  CONSTRAINT api_keys_token_by_kind CHECK ((kind = 'key') = (token_hash IS NOT NULL)),
  CONSTRAINT api_keys_oauth_fields CHECK (
    (kind = 'oauth' AND oauth_client_id IS NOT NULL AND oauth_client_name IS NOT NULL
       AND oauth_client_kind IS NOT NULL AND oauth_redirect_host IS NOT NULL)
    OR (kind = 'key' AND oauth_client_id IS NULL AND oauth_client_name IS NULL
       AND oauth_client_kind IS NULL AND oauth_redirect_host IS NULL))
);
-- Revoked grants are kept for their audit and must not block the same client
-- being authorized again, so the uniqueness is over live grants only.
CREATE UNIQUE INDEX api_keys_oauth_client ON app.api_keys (user_id, oauth_client_id)
  WHERE kind = 'oauth' AND revoked_at IS NULL;
-- Definer-only lookup ("does a live grant use this client?"), so it does not
-- lead with user_id: no application query plan reaches it.
CREATE INDEX api_keys_by_oauth_client ON app.api_keys (oauth_client_id)
  WHERE kind = 'oauth' AND revoked_at IS NULL;
ALTER TABLE app.api_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.api_keys FORCE ROW LEVEL SECURITY;
CREATE POLICY api_keys_isolation ON app.api_keys
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
COMMENT ON COLUMN app.api_keys.confirm_mode IS
  'SUPERSEDED by confirm_scopes (migration 00074, ADR-042) and never read. '
  'Kept until a contract step drops it (ADR-008).';

-- What a key did (#49, migration 00074, ADR-042): one row per method call a key
-- made (admitted or not), per anomaly, and per approval decision. NEVER message
-- content: ids and counts only. cost/deletes/sends are columns because the
-- limits and the anomaly rules query them. Written once; error_type (the outcome
-- of a call admitted before it ran) is the only column the app may change.
CREATE TABLE app.api_key_events (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  key_id        app.ulid NOT NULL REFERENCES app.api_keys(id) ON DELETE CASCADE,
  at            timestamptz NOT NULL DEFAULT now(),
  method        text NOT NULL,
  outcome       text NOT NULL CHECK (outcome IN ('ok', 'denied', 'rate_limited', 'over_budget',
                  'pending', 'approved', 'denied_by_user', 'expired', 'anomaly')),
  cost          int NOT NULL DEFAULT 0 CHECK (cost >= 0),
  deletes       int NOT NULL DEFAULT 0 CHECK (deletes >= 0),
  sends         int NOT NULL DEFAULT 0 CHECK (sends >= 0),
  summary       jsonb NOT NULL DEFAULT '{}',
  client_ip     inet,
  pending_id    app.ulid,
  error_type    text,
  -- Which anomaly rule an 'anomaly' row records (ADR-042 §6); NULL otherwise.
  anomaly       text CHECK (anomaly IN ('mass_delete', 'mass_send', 'off_hours', 'critical_refusals', 'refresh_reuse', 'code_replay')),
  -- Why a refused call was refused, from the server's fixed list (#49 review;
  -- 'pending_cap' added by migration 00075, #852); NULL for every other row. A
  -- column because the per-minute caps count by it.
  reason        text CHECK (reason IN ('method', 'session_only', 'restriction', 'arguments', 'scope', 'rate', 'budget', 'approval', 'mass_delete', 'mass_send', 'pending_cap')),
  CONSTRAINT api_key_events_anomaly_named CHECK ((outcome = 'anomaly') = (anomaly IS NOT NULL))
);
CREATE INDEX api_key_events_by_key ON app.api_key_events (user_id, key_id, at);
-- Partial, over exactly the rows the Activity view shows (ADR-053, migration 00094).
CREATE INDEX api_key_events_user_activity ON app.api_key_events (user_id, at DESC, id DESC)
  WHERE outcome <> 'ok' OR method LIKE '%/set' OR deletes > 0 OR sends > 0;
ALTER TABLE app.api_key_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.api_key_events FORCE ROW LEVEL SECURITY;
CREATE POLICY api_key_events_isolation ON app.api_key_events
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT ON app.api_key_events TO mailroom_app;
GRANT UPDATE (error_type) ON app.api_key_events TO mailroom_app;

-- A destructive call held for a human (#49, migration 00074, ADR-042 §7).
-- payload is the canonical request (ids and a draft content hash, never
-- bodies), read back whole; summary is built server-side for the person
-- deciding. Expires to 'expired' after 24 hours.
CREATE TABLE app.api_key_pending (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  key_id        app.ulid NOT NULL REFERENCES app.api_keys(id) ON DELETE CASCADE,
  kind          text NOT NULL CHECK (kind IN ('send', 'delete')),
  method        text NOT NULL,
  payload       jsonb NOT NULL,
  summary       text NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  expires_at    timestamptz NOT NULL,
  state         text NOT NULL DEFAULT 'pending'
                  CHECK (state IN ('pending', 'approved', 'denied', 'expired', 'failed')),
  decided_at    timestamptz,
  detail        text,
  -- When an APPROVED request was admitted to run, written in the same
  -- transaction as its 'approved' audit row. An approved row without it after
  -- ten minutes never ran (the process stopped between the decision and the
  -- run) and the sweep marks it failed (ADR-042 §7).
  ran_at        timestamptz,
  CONSTRAINT api_key_pending_decided CHECK ((state = 'pending') = (decided_at IS NULL))
);
CREATE INDEX api_key_pending_by_state ON app.api_key_pending (user_id, state, expires_at);
CREATE INDEX api_key_pending_by_key ON app.api_key_pending (user_id, key_id, created_at);
ALTER TABLE app.api_key_pending ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.api_key_pending FORCE ROW LEVEL SECURITY;
CREATE POLICY api_key_pending_isolation ON app.api_key_pending
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT, UPDATE ON app.api_key_pending TO mailroom_app;

-- The drafts each API key wrote (#49 review, ADR-042 §3): a key may submit
-- ONLY a draft it created itself, so a send key cannot mail out what the user
-- (or another key) has been writing. Written in the transaction that creates
-- the draft; a row goes with its message or its key.
CREATE TABLE app.api_key_drafts (
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id    app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  key_id        app.ulid NOT NULL REFERENCES app.api_keys(id) ON DELETE CASCADE,
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- A KEYED fingerprint of the create the key sent (#872, migration 00077):
  -- HMAC-SHA256 under a key derived from the user's mail-blob DEK, over the
  -- normalised from, to/cc/bcc, subject, threading, bodies and attachments.
  -- A key's identical draft within ten minutes is collapsed into the first
  -- (store.RecentAPIKeyDraft). Keyed because recipients and bodies are
  -- otherwise only in the encrypted blob store: a plain hash here would let
  -- anyone holding a database copy confirm a guess at a draft's content.
  -- NULL for rows written before 00077; those are never collapsed into.
  content_fingerprint bytea,
  PRIMARY KEY (user_id, message_id)
);
CREATE INDEX api_key_drafts_by_fingerprint ON app.api_key_drafts (user_id, key_id, content_fingerprint)
  WHERE content_fingerprint IS NOT NULL;
ALTER TABLE app.api_key_drafts ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.api_key_drafts FORCE ROW LEVEL SECURITY;
CREATE POLICY api_key_drafts_isolation ON app.api_key_drafts
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT ON app.api_key_drafts TO mailroom_app;

-- Refusals past a key's per-minute caps (#49 review): a key's refusals are
-- written in full to api_key_events up to rate_per_min routine and
-- 5 x rate_per_min security-meaningful ones a minute (store.CriticalRefusalReasons);
-- past those they are counted here, one row per (minute, outcome, method,
-- reason), so the log stays bounded and complete in aggregate. count is a
-- column because the rate limit sums it.
CREATE TABLE app.api_key_suppressed_refusals (
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  key_id        app.ulid NOT NULL REFERENCES app.api_keys(id) ON DELETE CASCADE,
  minute        timestamptz NOT NULL,
  outcome       text NOT NULL CHECK (outcome IN ('denied', 'rate_limited', 'over_budget')),
  -- The method name only when it is one this server has; otherwise 'unknown'.
  -- Never client text: a key could otherwise mint a row per invented name.
  method        text NOT NULL,
  reason        text NOT NULL CHECK (reason IN ('method', 'session_only', 'restriction', 'arguments', 'scope', 'rate', 'budget', 'approval', 'mass_delete', 'mass_send', 'pending_cap')),
  count         int NOT NULL CHECK (count > 0),
  PRIMARY KEY (user_id, key_id, minute, outcome, method, reason)
);
ALTER TABLE app.api_key_suppressed_refusals ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.api_key_suppressed_refusals FORCE ROW LEVEL SECURITY;
CREATE POLICY api_key_suppressed_refusals_isolation ON app.api_key_suppressed_refusals
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT ON app.api_key_suppressed_refusals TO mailroom_app;
GRANT UPDATE (count) ON app.api_key_suppressed_refusals TO mailroom_app;

-- Bearer authentication (#49, ADR-042 §2). The ONLY cross-user read of
-- app.api_keys: by the hash of a presented token, returning the owning user and
-- the key id, for a key neither revoked nor suspended whose user can still sign
-- in. Everything else about the key is read under the user's own UserTx.
CREATE POLICY api_keys_token_lookup ON app.api_keys
  FOR SELECT TO mailroom_owner
  USING (revoked_at IS NULL AND suspended_at IS NULL);
-- The registration definers (migration 00088) ask whether a live OAuth grant uses
-- a registered client. A policy exposes ROWS, so this one is limited to exactly
-- the rows that question needs (unrevoked grants of registered clients); which
-- columns leave the database is decided by the definers, which return a count
-- and a time and nothing of a grant.
CREATE POLICY api_keys_oauth_client_use ON app.api_keys
  FOR SELECT TO mailroom_owner
  USING (kind = 'oauth' AND revoked_at IS NULL AND oauth_client_kind = 'registered');

CREATE OR REPLACE FUNCTION app.api_key_for_token(p_hash bytea)
RETURNS TABLE (user_id app.ulid, key_id app.ulid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT k.user_id, k.id
    FROM app.api_keys k
    JOIN app.users u ON u.id = k.user_id
   WHERE k.token_hash = p_hash
     AND k.revoked_at IS NULL
     AND k.suspended_at IS NULL
     AND u.disabled_at IS NULL
     AND u.deleted_at IS NULL
$$;
REVOKE ALL ON FUNCTION app.api_key_for_token(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.api_key_for_token(bytea) TO mailroom_app;
ALTER FUNCTION app.api_key_for_token(bytea) OWNER TO mailroom_owner;
GRANT SELECT ON app.api_keys TO mailroom_owner;

-- The pending-approval expiry sweep (ADR-042 §7): which users have a pending
-- request past its deadline. User ids only; the expiry runs in each UserTx.
CREATE POLICY api_key_pending_due_lookup ON app.api_key_pending
  FOR SELECT TO mailroom_owner
  USING ((state = 'pending' AND expires_at <= now())
      OR (state = 'approved' AND ran_at IS NULL AND decided_at <= now() - interval '10 minutes'));

CREATE OR REPLACE FUNCTION app.api_key_pending_due_users()
RETURNS SETOF app.ulid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT DISTINCT p.user_id
    FROM app.api_key_pending p
   WHERE ((p.state = 'pending' AND p.expires_at <= now())
       OR (p.state = 'approved' AND p.ran_at IS NULL AND p.decided_at <= now() - interval '10 minutes'))
     -- A disabled (or deleted) user's background work stops (migration 00091).
     AND EXISTS (SELECT 1 FROM app.users u
                  WHERE u.id = p.user_id AND u.disabled_at IS NULL AND u.deleted_at IS NULL)
$$;
REVOKE ALL ON FUNCTION app.api_key_pending_due_users() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.api_key_pending_due_users() TO mailroom_app;
ALTER FUNCTION app.api_key_pending_due_users() OWNER TO mailroom_owner;
GRANT SELECT ON app.api_key_pending TO mailroom_owner;

-- OAuth tokens (migration 00087, ADR-050 section 3): the opaque bearer
-- credentials a grant has been issued. Only SHA-256 is stored. `family_id` is
-- the authorization code's id: every token minted from one authorization (and
-- by refreshing it) shares it, so one family can be revoked on its own. `scopes`
-- is a snapshot for display; the gate reads the grant's CURRENT scopes. Not a
-- JMAP-synced object: no change_log rows, like app.api_keys.
CREATE TABLE app.oauth_tokens (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  api_key_id    app.ulid NOT NULL REFERENCES app.api_keys(id) ON DELETE CASCADE,
  kind          text NOT NULL CHECK (kind IN ('access', 'refresh')),
  token_hash    bytea NOT NULL UNIQUE,
  family_id     app.ulid NOT NULL,
  resource      text NOT NULL,
  scopes        text[] NOT NULL,
  expires_at    timestamptz NOT NULL,
  used_at       timestamptz,
  revoked_at    timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT oauth_tokens_hash_is_sha256 CHECK (octet_length(token_hash) = 32),
  CONSTRAINT oauth_tokens_used_is_refresh CHECK (used_at IS NULL OR kind = 'refresh')
);
CREATE INDEX oauth_tokens_by_grant ON app.oauth_tokens (user_id, api_key_id, family_id);
-- The daily sweep scans by age across users; it is not a request-path query,
-- which is why this one index does not lead with user_id.
CREATE INDEX oauth_tokens_by_expiry ON app.oauth_tokens (expires_at);
ALTER TABLE app.oauth_tokens ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.oauth_tokens FORCE ROW LEVEL SECURITY;
CREATE POLICY oauth_tokens_isolation ON app.oauth_tokens
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
-- The definers below run as mailroom_owner, which FORCE binds too. The rows hold
-- hashes of 256-bit random values and no mail content; what may be done with
-- them is the narrowness of those functions.
CREATE POLICY oauth_tokens_owner ON app.oauth_tokens
  FOR ALL TO mailroom_owner
  USING (true) WITH CHECK (true);
GRANT SELECT, INSERT ON app.oauth_tokens TO mailroom_app;
GRANT UPDATE (revoked_at) ON app.oauth_tokens TO mailroom_app;

-- A validated authorization request, held server-side (ADR-050 section 5). It
-- exists only for a signed-in user, created after the client and redirect URI
-- were validated; the consent page names it by an unguessable id (stored
-- hashed) so the form cannot change the client, redirect URI or PKCE challenge.
-- A user holds at most 20 live ones (the application evicts that user's oldest).
CREATE TABLE app.oauth_requests (
  id            app.ulid PRIMARY KEY,
  request_hash  bytea NOT NULL UNIQUE,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  client_id     text NOT NULL,
  client_name   text NOT NULL,
  client_kind   text NOT NULL CHECK (client_kind IN ('cimd', 'registered', 'manual')),
  redirect_uri  text NOT NULL,
  redirect_host text NOT NULL,
  all_loopback  boolean NOT NULL,
  code_challenge text NOT NULL,
  resource      text NOT NULL,
  scopes        text[] NOT NULL,
  state         text,
  expires_at    timestamptz NOT NULL,
  decided_at    timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- ADR-061 (migration 00111): the client class, the device the app named, and
  -- the device's own sealed provider tokens from its provider round trip.
  client_class  text NOT NULL DEFAULT 'agent',
  device_name   text,
  platform      text,
  provider_checked_at   timestamptz,
  provider_refresh_ct   bytea,
  provider_id_token_ct  bytea,
  -- ADR-062 (migration 00112): the dpop_jkt the authorization request carried.
  dpop_jkt      text,
  CONSTRAINT oauth_requests_hash_is_sha256 CHECK (octet_length(request_hash) = 32),
  CONSTRAINT oauth_requests_state_bounded CHECK (state IS NULL OR char_length(state) <= 2048),
  CONSTRAINT oauth_requests_class_valid CHECK (client_class IN ('agent', 'app')),
  CONSTRAINT oauth_requests_dpop_jkt_shape CHECK (dpop_jkt IS NULL OR char_length(dpop_jkt) = 43)
);
CREATE INDEX oauth_requests_by_user ON app.oauth_requests (user_id, expires_at);
CREATE INDEX oauth_requests_by_expiry ON app.oauth_requests (expires_at);
ALTER TABLE app.oauth_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.oauth_requests FORCE ROW LEVEL SECURITY;
CREATE POLICY oauth_requests_isolation ON app.oauth_requests
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE POLICY oauth_requests_owner ON app.oauth_requests
  FOR ALL TO mailroom_owner
  USING (true) WITH CHECK (true);
GRANT SELECT, INSERT, DELETE ON app.oauth_requests TO mailroom_app;
GRANT UPDATE (decided_at) ON app.oauth_requests TO mailroom_app;
GRANT UPDATE (provider_checked_at, provider_refresh_ct, provider_id_token_ct)
  ON app.oauth_requests TO mailroom_app;

-- An authorization code (ADR-050 sections 5 and 6): hashed, bound to the client,
-- redirect URI, PKCE challenge, resource, grant and user, valid 60 seconds,
-- single use. Its id is the family id of the tokens it produces, so a replayed
-- code can find and revoke the family it already created.
CREATE TABLE app.oauth_codes (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  api_key_id    app.ulid REFERENCES app.api_keys(id) ON DELETE CASCADE,
  code_hash     bytea NOT NULL UNIQUE,
  client_id     text NOT NULL,
  redirect_uri  text NOT NULL,
  code_challenge text NOT NULL,
  resource      text NOT NULL,
  scopes        text[] NOT NULL,
  expires_at    timestamptz NOT NULL,
  used_at       timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  -- ADR-061 (migration 00111): a code of class 'app' has no API key; it names the
  -- request it came from, and (once redeemed) the device it created.
  client_class  text NOT NULL DEFAULT 'agent',
  request_id    app.ulid,
  CONSTRAINT oauth_codes_hash_is_sha256 CHECK (octet_length(code_hash) = 32),
  CONSTRAINT oauth_codes_class_valid CHECK (client_class IN ('agent', 'app')),
  CONSTRAINT oauth_codes_key_by_class CHECK ((client_class = 'agent') = (api_key_id IS NOT NULL))
);
CREATE INDEX oauth_codes_by_grant ON app.oauth_codes (user_id, api_key_id);
CREATE INDEX oauth_codes_by_expiry ON app.oauth_codes (expires_at);
ALTER TABLE app.oauth_codes ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.oauth_codes FORCE ROW LEVEL SECURITY;
CREATE POLICY oauth_codes_isolation ON app.oauth_codes
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
CREATE POLICY oauth_codes_owner ON app.oauth_codes
  FOR ALL TO mailroom_owner
  USING (true) WITH CHECK (true);
GRANT SELECT, INSERT ON app.oauth_codes TO mailroom_app;

-- Registered OAuth clients (ADR-050 section 4): a user's MANUAL clients and
-- Dynamic Client Registration entries (kind 'registered', no owner). One table
-- so a client_id resolves through one function. A
-- manual client belongs to its creator: the app role sees and manages only its
-- own manual rows (policy below); registered rows have no policy for the app
-- role at all, so they are reachable only through the definers.
CREATE TABLE app.oauth_clients (
  id            text PRIMARY KEY,
  kind          text NOT NULL CHECK (kind IN ('manual', 'registered')),
  user_id       app.ulid REFERENCES app.users(id) ON DELETE CASCADE,
  name          text NOT NULL,
  redirect_uris text[] NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  last_used_at  timestamptz,
  -- The id is minted by the server (app.oauth_client_create) and its shape
  -- follows its kind, so a stored id can never be URL-shaped: a client_id that
  -- is an https URL is only ever a Client ID Metadata Document client.
  CONSTRAINT oauth_clients_id_shape CHECK (
    (kind = 'manual' AND id ~ '^mc_[0-9a-f]{32}$') OR (kind = 'registered' AND id ~ '^rc_[0-9a-f]{32}$')),
  CONSTRAINT oauth_clients_owner CHECK ((kind = 'manual') = (user_id IS NOT NULL)),
  CONSTRAINT oauth_clients_name_bounded CHECK (char_length(name) BETWEEN 1 AND 200),
  CONSTRAINT oauth_clients_uris_bounded CHECK (cardinality(redirect_uris) BETWEEN 1 AND 10)
);
CREATE INDEX oauth_clients_by_user ON app.oauth_clients (user_id, created_at);
ALTER TABLE app.oauth_clients ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.oauth_clients FORCE ROW LEVEL SECURITY;
CREATE POLICY oauth_clients_manual_isolation ON app.oauth_clients
  FOR ALL TO mailroom_app
  USING (kind = 'manual' AND user_id = app.current_user_id())
  WITH CHECK (kind = 'manual' AND user_id = app.current_user_id());
CREATE POLICY oauth_clients_owner ON app.oauth_clients
  FOR ALL TO mailroom_owner
  USING (true) WITH CHECK (true);
-- No INSERT: ids are minted by app.oauth_client_create only.
GRANT SELECT, DELETE ON app.oauth_clients TO mailroom_app;

-- The cache of fetched Client ID Metadata Documents (ADR-050 section 4). No
-- user's data: FORCE RLS with NO policy for mailroom_app and no grant, so the
-- application role cannot read or write it except through the two definers
-- below. A cached payload, hence JSONB.
CREATE TABLE app.oauth_cimd_cache (
  client_id     text PRIMARY KEY,
  document      jsonb NOT NULL,
  fetched_at    timestamptz NOT NULL DEFAULT now(),
  expires_at    timestamptz NOT NULL
);
CREATE INDEX oauth_cimd_cache_by_expiry ON app.oauth_cimd_cache (expires_at);
ALTER TABLE app.oauth_cimd_cache ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.oauth_cimd_cache FORCE ROW LEVEL SECURITY;
CREATE POLICY oauth_cimd_cache_owner ON app.oauth_cimd_cache
  FOR ALL TO mailroom_owner
  USING (true) WITH CHECK (true);

-- Bearer authentication for an OAuth access token (ADR-050 section 3). The
-- api_key_for_token shape: before any identity exists, the SHA-256 of a
-- presented token maps to (user_id, key_id), and nothing else leaves. Beyond
-- api_key_for_token's own predicate (grant neither revoked nor suspended, user
-- able to sign in) the token must be an unexpired, unrevoked ACCESS token, and
-- its grant must be an OAuth grant: an API key's row can never answer here.
CREATE OR REPLACE FUNCTION app.oauth_access_for_token(p_hash bytea)
RETURNS TABLE (user_id app.ulid, key_id app.ulid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT t.user_id, t.api_key_id
    FROM app.oauth_tokens t
    JOIN app.api_keys k ON k.id = t.api_key_id AND k.user_id = t.user_id
    JOIN app.users u ON u.id = t.user_id
   WHERE t.token_hash = p_hash
     AND t.kind = 'access'
     AND t.revoked_at IS NULL
     AND t.expires_at > now()
     AND k.kind = 'oauth'
     AND k.revoked_at IS NULL
     AND k.suspended_at IS NULL
     AND u.disabled_at IS NULL
     AND u.deleted_at IS NULL
$$;
REVOKE ALL ON FUNCTION app.oauth_access_for_token(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.oauth_access_for_token(bytea) TO mailroom_app;
ALTER FUNCTION app.oauth_access_for_token(bytea) OWNER TO mailroom_owner;

-- A client by its client_id, for the authorization endpoint, which has no user
-- yet. Returns the registered or manual client's name and redirect URIs, and the
-- owner of a manual one (the consent step refuses another user's).
CREATE OR REPLACE FUNCTION app.oauth_client_resolve(p_id text)
RETURNS TABLE (id text, kind text, user_id app.ulid, name text, redirect_uris text[])
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT c.id, c.kind, c.user_id, c.name, c.redirect_uris
    FROM app.oauth_clients c
   WHERE c.id = p_id
$$;
REVOKE ALL ON FUNCTION app.oauth_client_resolve(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.oauth_client_resolve(text) TO mailroom_app;
ALTER FUNCTION app.oauth_client_resolve(text) OWNER TO mailroom_owner;

-- The cached Client ID Metadata Document of a client_id, while fresh.
CREATE OR REPLACE FUNCTION app.oauth_cimd_get(p_client_id text)
RETURNS TABLE (document jsonb, expires_at timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT c.document, c.expires_at
    FROM app.oauth_cimd_cache c
   WHERE c.client_id = p_client_id AND c.expires_at > now()
$$;
REVOKE ALL ON FUNCTION app.oauth_cimd_get(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.oauth_cimd_get(text) TO mailroom_app;
ALTER FUNCTION app.oauth_cimd_get(text) OWNER TO mailroom_owner;

-- Cache a fetched document. Any signed-in user can make the server fetch a URL of
-- their choosing (the authorize route is session-gated; an anonymous visitor
-- cannot), so the cache is bounded: past 5000 live rows a NEW client_id is simply
-- not cached (the caller still has the document it just fetched).
CREATE OR REPLACE FUNCTION app.oauth_cimd_put(p_client_id text, p_document jsonb, p_expires timestamptz)
RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM app.oauth_cimd_cache c WHERE c.client_id = p_client_id)
     AND (SELECT count(*) FROM app.oauth_cimd_cache c WHERE c.expires_at > now()) >= 5000 THEN
    RETURN false;
  END IF;
  INSERT INTO app.oauth_cimd_cache (client_id, document, fetched_at, expires_at)
  VALUES (p_client_id, p_document, now(), p_expires)
  ON CONFLICT (client_id) DO UPDATE
    SET document = EXCLUDED.document, fetched_at = EXCLUDED.fetched_at, expires_at = EXCLUDED.expires_at;
  RETURN true;
END
$$;
REVOKE ALL ON FUNCTION app.oauth_cimd_put(text, jsonb, timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.oauth_cimd_put(text, jsonb, timestamptz) TO mailroom_app;
ALTER FUNCTION app.oauth_cimd_put(text, jsonb, timestamptz) OWNER TO mailroom_owner;

-- Create one of the CALLER's manual clients (the user whose transaction this
-- is, never a parameter). The client_id is minted here, so the application role
-- cannot choose it (it has no INSERT on the table) and a manual client can never
-- take the id of another client or of a URL.
CREATE OR REPLACE FUNCTION app.oauth_client_create(p_name text, p_redirect_uris text[])
RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  v_user app.ulid := app.current_user_id();
  v_id text := 'mc_' || replace(gen_random_uuid()::text, '-', '');
BEGIN
  IF v_user IS NULL THEN
    RAISE EXCEPTION 'oauth_client_create needs a user identity';
  END IF;
  INSERT INTO app.oauth_clients (id, kind, user_id, name, redirect_uris)
  VALUES (v_id, 'manual', v_user, p_name, p_redirect_uris);
  RETURN v_id;
END
$$;
REVOKE ALL ON FUNCTION app.oauth_client_create(text, text[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.oauth_client_create(text, text[]) TO mailroom_app;
ALTER FUNCTION app.oauth_client_create(text, text[]) OWNER TO mailroom_owner;

-- Register one DYNAMIC client (RFC 7591), unauthenticated by nature, so bounded:
-- past p_max_unused registrations that no live grant uses, none is created (and
-- none is evicted). The id is minted here, under an advisory lock so two
-- concurrent registrations cannot both pass the count (migration 00088).
CREATE OR REPLACE FUNCTION app.oauth_client_register(p_name text, p_redirect_uris text[], p_max_unused int)
RETURNS TABLE (client_id text, registered_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  v_unused bigint;
  v_oldest timestamptz;
  v_id     text := 'rc_' || replace(gen_random_uuid()::text, '-', '');
  v_at     timestamptz;
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended('oauth_client_register', 0));
  SELECT count(*), min(c.created_at) INTO v_unused, v_oldest
    FROM app.oauth_clients c
   WHERE c.kind = 'registered'
     AND NOT EXISTS (SELECT 1 FROM app.api_keys k
                      WHERE k.kind = 'oauth' AND k.revoked_at IS NULL AND k.oauth_client_id = c.id);
  IF v_unused >= p_max_unused THEN
    -- Refused: no client_id, and the earliest time the sweep could free a place.
    RETURN QUERY SELECT NULL::text, v_oldest + interval '24 hours';
    RETURN;
  END IF;
  INSERT INTO app.oauth_clients (id, kind, user_id, name, redirect_uris)
  VALUES (v_id, 'registered', NULL, p_name, p_redirect_uris)
  RETURNING oauth_clients.created_at INTO v_at;
  RETURN QUERY SELECT v_id, v_at;
END
$$;
REVOKE ALL ON FUNCTION app.oauth_client_register(text, text[], int) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.oauth_client_register(text, text[], int) TO mailroom_app;
ALTER FUNCTION app.oauth_client_register(text, text[], int) OWNER TO mailroom_owner;

-- Redeem an authorization code at the token endpoint, which has no user. The
-- row is locked and marked used in one step, so two concurrent redemptions
-- cannot both succeed. `replay` is true when the code was ALREADY used (the
-- caller revokes the family it produced, OAuth 2.1 4.1.3); an expired code is
-- returned unmarked for the caller to refuse. user_ok is false for a user who
-- can no longer sign in, and the code is then left UNUSED (migration 00097).
CREATE OR REPLACE FUNCTION app.oauth_code_consume(p_hash bytea)
RETURNS TABLE (id app.ulid, user_id app.ulid, api_key_id app.ulid, client_id text, redirect_uri text,
               code_challenge text, resource text, scopes text[], expires_at timestamptz,
               replay boolean, user_ok boolean)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  r app.oauth_codes%ROWTYPE;
  v_replay boolean;
  v_ok boolean;
BEGIN
  SELECT * INTO r FROM app.oauth_codes c WHERE c.code_hash = p_hash FOR UPDATE;
  IF NOT FOUND THEN
    RETURN;
  END IF;
  v_replay := r.used_at IS NOT NULL;
  SELECT (u.disabled_at IS NULL AND u.deleted_at IS NULL) INTO v_ok FROM app.users u WHERE u.id = r.user_id;
  -- A refusal for a disabled user must NOT use the code up (migration 00097).
  IF COALESCE(v_ok, false) AND NOT v_replay AND r.expires_at > now() THEN
    UPDATE app.oauth_codes c SET used_at = now() WHERE c.id = r.id;
  END IF;
  RETURN QUERY SELECT r.id, r.user_id, r.api_key_id, r.client_id, r.redirect_uri, r.code_challenge,
                      r.resource, r.scopes, r.expires_at, v_replay, COALESCE(v_ok, false);
END
$$;
REVOKE ALL ON FUNCTION app.oauth_code_consume(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.oauth_code_consume(bytea) TO mailroom_app;
ALTER FUNCTION app.oauth_code_consume(bytea) OWNER TO mailroom_owner;

-- Use a refresh token at the token endpoint (rotation). Locks the row and marks
-- a live token used in one step. The caller reads the flags: `revoked` (refuse,
-- quietly), `reuse` (the token was already used: revoke the family and raise the
-- anomaly), otherwise refuse if expires_at has passed, else issue the next pair.
CREATE OR REPLACE FUNCTION app.oauth_refresh_consume(p_hash bytea)
RETURNS TABLE (id app.ulid, user_id app.ulid, api_key_id app.ulid, family_id app.ulid, resource text,
               scopes text[], expires_at timestamptz, revoked boolean, reuse boolean, user_ok boolean)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  r app.oauth_tokens%ROWTYPE;
  v_ok boolean;
BEGIN
  SELECT * INTO r FROM app.oauth_tokens t WHERE t.token_hash = p_hash AND t.kind = 'refresh' FOR UPDATE;
  IF NOT FOUND THEN
    RETURN;
  END IF;
  SELECT (u.disabled_at IS NULL AND u.deleted_at IS NULL) INTO v_ok FROM app.users u WHERE u.id = r.user_id;
  -- A refusal for a disabled user must NOT use the token up: re-enabling the user
  -- restores the grant, and a token burned here would read as a REUSE on the
  -- client's next try and end the whole family.
  IF COALESCE(v_ok, false) AND r.revoked_at IS NULL AND r.used_at IS NULL AND r.expires_at > now() THEN
    UPDATE app.oauth_tokens t SET used_at = now() WHERE t.id = r.id;
  END IF;
  RETURN QUERY SELECT r.id, r.user_id, r.api_key_id, r.family_id, r.resource, r.scopes, r.expires_at,
                      r.revoked_at IS NOT NULL, r.used_at IS NOT NULL, COALESCE(v_ok, false);
END
$$;
REVOKE ALL ON FUNCTION app.oauth_refresh_consume(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.oauth_refresh_consume(bytea) TO mailroom_app;
ALTER FUNCTION app.oauth_refresh_consume(bytea) OWNER TO mailroom_owner;

-- The token endpoint's redemption (migration 00107, ADR-050 section 11). The
-- lookup and the stamp are separate: oauth_presented_user names the owner of a
-- presented code or refresh token, and the two redeem functions then run INSIDE
-- that user's transaction (they match only rows of app.current_user_id()), in
-- the same transaction that issues the new tokens. oauth_code_redeem stamps a
-- code only after the client, redirect URI and PKCE challenge all matched, so a
-- wrong verifier leaves the code live; oauth_refresh_redeem stamps a live refresh
-- token, and a fault later in the transaction rolls the stamp back with it.
-- oauth_code_consume and oauth_refresh_consume above are no longer called and
-- stay until a later contract step (an older binary may still run mid-deploy).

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

CREATE FUNCTION app.oauth_code_redeem(p_hash bytea, p_client_id text, p_redirect_uri text, p_challenge text)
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
REVOKE ALL ON FUNCTION app.oauth_code_redeem(bytea, text, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.oauth_code_redeem(bytea, text, text, text) TO mailroom_app;
ALTER FUNCTION app.oauth_code_redeem(bytea, text, text, text) OWNER TO mailroom_owner;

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

-- RFC 7009 revocation by the token itself, with no user: a refresh token revokes
-- its whole family, an access token only itself. Returns who and what was
-- revoked so the caller can audit it in that user's own transaction; no row for
-- an unknown token (the endpoint answers 200 either way).
CREATE OR REPLACE FUNCTION app.oauth_token_revoke(p_hash bytea)
RETURNS TABLE (user_id app.ulid, api_key_id app.ulid, family_id app.ulid, kind text, revoked bigint)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  r app.oauth_tokens%ROWTYPE;
  v_n bigint;
BEGIN
  SELECT * INTO r FROM app.oauth_tokens t WHERE t.token_hash = p_hash;
  IF NOT FOUND THEN
    RETURN;
  END IF;
  IF r.kind = 'refresh' THEN
    UPDATE app.oauth_tokens t SET revoked_at = now()
     WHERE t.user_id = r.user_id AND t.family_id = r.family_id AND t.revoked_at IS NULL;
  ELSE
    UPDATE app.oauth_tokens t SET revoked_at = now() WHERE t.id = r.id AND t.revoked_at IS NULL;
  END IF;
  GET DIAGNOSTICS v_n = ROW_COUNT;
  RETURN QUERY SELECT r.user_id, r.api_key_id, r.family_id, r.kind, v_n;
END
$$;
REVOKE ALL ON FUNCTION app.oauth_token_revoke(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.oauth_token_revoke(bytea) TO mailroom_app;
ALTER FUNCTION app.oauth_token_revoke(bytea) OWNER TO mailroom_owner;

-- The daily housekeeping: tokens expired or revoked more than a grace period
-- ago, codes and requests expired more than a grace period ago, and cached
-- client documents past their expiry. At most p_limit of each per call. One row
-- per kind, ZERO INCLUDED, so a run that deleted nothing reads differently from
-- a report that cannot see a kind at all.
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
REVOKE ALL ON FUNCTION app.sweep_oauth(timestamptz, interval, int) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.sweep_oauth(timestamptz, interval, int) TO mailroom_app;
ALTER FUNCTION app.sweep_oauth(timestamptz, interval, int) OWNER TO mailroom_owner;

CREATE TABLE app.push_subscriptions (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  endpoint      text NOT NULL,
  keys_p256dh   text NOT NULL,
  keys_auth     text NOT NULL,
  device_name   text NOT NULL DEFAULT '',
  -- NEVER READ, and superseded by notify_mode (#59, #626 §E). It defaulted to
  -- true without anyone choosing it, so it is not migrated into the mode; it
  -- stays only because dropping a column is a later contract step (ADR-008).
  important_only boolean NOT NULL DEFAULT true,
  created_at    timestamptz NOT NULL DEFAULT now(),
  expired_at    timestamptz,
  -- THE PER-DEVICE PUSH MODE (#59, migration 00061): 'all' (every message,
  -- the default and the behaviour before it existed), 'above_line', 'vip',
  -- 'above_line_or_vip'. internal/notify decides; the push counter
  -- (store.PushCounts) measures. Declared LAST (ADD COLUMN append order).
  notify_mode   text NOT NULL DEFAULT 'all'
    CHECK (notify_mode IN ('all', 'above_line', 'vip', 'above_line_or_vip')),
  UNIQUE (user_id, endpoint)
);
ALTER TABLE app.push_subscriptions ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.push_subscriptions FORCE ROW LEVEL SECURITY;
CREATE POLICY push_subscriptions_isolation ON app.push_subscriptions
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- Append-only audit log (spec §11). Users see their own rows; admin sees
-- admin-plane rows (user_id IS NULL) through the admin role.
CREATE TABLE app.audit_log (
  id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id       app.ulid REFERENCES app.users(id) ON DELETE SET NULL,
  actor         text NOT NULL,                 -- 'user'|'api_key:<id>'|'system'|'admin:<id>'
  action        text NOT NULL,                 -- 'message.delete','key.sign','conflict.resolved',...
  object_type   text,
  object_id     text,
  detail        jsonb NOT NULL DEFAULT '{}',
  created_at    timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE app.audit_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.audit_log FORCE ROW LEVEL SECURITY;
CREATE POLICY audit_user_read ON app.audit_log
  FOR SELECT TO mailroom_app
  USING (user_id = app.current_user_id());
CREATE POLICY audit_user_insert ON app.audit_log
  FOR INSERT TO mailroom_app
  WITH CHECK (user_id = app.current_user_id() OR user_id IS NULL);
CREATE POLICY audit_admin_read ON app.audit_log
  FOR SELECT TO mailroom_admin
  USING (user_id IS NULL);
-- The tombstone writer. app.hard_delete_user runs as mailroom_owner, and
-- FORCE ROW LEVEL SECURITY binds the owner too — without this the INSERT is
-- refused with "new row violates row-level security policy" (migration 00040,
-- #54). Unlike the users_owner_delete case this failure is LOUD, but it would
-- have fired after the files were already deleted.
CREATE POLICY audit_owner_insert ON app.audit_log
  FOR INSERT TO mailroom_owner
  WITH CHECK (true);
-- Append-only is enforced by grants below (no UPDATE/DELETE granted).
-- The Activity view's per-user, newest-first read (ADR-053, migration 00094).
CREATE INDEX audit_log_user_object_time ON app.audit_log (user_id, object_type, created_at DESC, id DESC);

CREATE TABLE app.ai_providers (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  name          text NOT NULL,
  base_url      text NOT NULL,                 -- OpenAI-compatible endpoint
  api_key_ct    bytea,                         -- wrapped credential
  dek_id        app.ulid,
  model         text NOT NULL DEFAULT '',
  external      boolean NOT NULL DEFAULT false, -- triggers data-egress warning (spec §8)
  daily_token_budget bigint NOT NULL DEFAULT 0,
  enabled       boolean NOT NULL DEFAULT false,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, name)
);
ALTER TABLE app.ai_providers ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.ai_providers FORCE ROW LEVEL SECURITY;
CREATE POLICY ai_providers_isolation ON app.ai_providers
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- The optional AI tier (ADR-068, migration 00130): what a person agreed to, and one
-- row per call. See the migration for why a call's row is written before the call.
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

-- ----------------------------------------------------------------------------
-- 12. Areas, and desk/client preferences (migration 00046, #442 increment 1)
-- ----------------------------------------------------------------------------
-- The desk rebuild's persistent objects: every message resolves to exactly one
-- AREA (fed by tabs and/or labels, "areas are labels" — placing a message in
-- an area applies its own label), plus the two settings surfaces the desk
-- needs to agree across a person's own devices. See migration 00046 for why
-- these are server-side state rather than client-local preferences, why feeds
-- are rows rather than JSONB, and why the area owns its label outright.
CREATE TABLE app.areas (
  id                app.ulid PRIMARY KEY,
  user_id           app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  name              text NOT NULL,
  position          int NOT NULL DEFAULT 0,
  -- The area's own label: placing a message in the area applies it. ON DELETE
  -- RESTRICT, not CASCADE — an area with no label could not receive a message
  -- at all, so delete the area instead of the label out from under it.
  label_id          app.ulid NOT NULL REFERENCES app.labels(id) ON DELETE RESTRICT,
  -- The dwell period in days before the drawer half of this area's mail is
  -- swept, once auto_archive (below) is true. NULL = inherit
  -- desk_preferences.drawer_default_days (migration 00048) rather than
  -- "never" — auto_archive is the on/off switch; this is only the period.
  auto_archive_days int CHECK (auto_archive_days IS NULL OR auto_archive_days > 0),
  hidden_from_rail  boolean NOT NULL DEFAULT false,
  created_at        timestamptz NOT NULL DEFAULT now(),
  updated_at        timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, label_id),
  -- Whether this drawer auto-archives at all (migration 00048, #443), default
  -- ON. Declared LAST to match ALTER TABLE ... ADD COLUMN's append order —
  -- migrate-check diffs the two schemas column-for-column, order included.
  auto_archive      boolean NOT NULL DEFAULT true,
  -- How the area is shown (migration 00116, ADR-065): 'list' or 'bundle'. Also
  -- declared in ADD COLUMN order.
  presentation      text NOT NULL DEFAULT 'list'
    CONSTRAINT areas_presentation CHECK (presentation IN ('list', 'bundle')),
  -- Whether a bundle notifies (ADR-065 section 4); stored for every area, read
  -- only for a bundle.
  notify            boolean NOT NULL DEFAULT false
);
CREATE UNIQUE INDEX areas_user_lower_name ON app.areas (user_id, lower(name));
ALTER TABLE app.areas ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.areas FORCE ROW LEVEL SECURITY;
CREATE POLICY areas_isolation ON app.areas
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- One row per feed (a tab or a label, never both/neither); "at most one area"
-- is enforced by the two partial unique indexes below, not by application
-- code. A feed is part of the Area object for JMAP purposes: the store appends
-- the Area change_log row for the OWNING area when a feed changes, never a row
-- of its own — app.object_type carries no 'AreaFeed' value.
CREATE TABLE app.area_feeds (
  id         app.ulid PRIMARY KEY,
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  area_id    app.ulid NOT NULL REFERENCES app.areas(id) ON DELETE CASCADE,
  tab        app.category_tab,
  label_id   app.ulid REFERENCES app.labels(id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT area_feeds_exactly_one CHECK ((tab IS NULL) <> (label_id IS NULL))
);
CREATE UNIQUE INDEX area_feeds_tab_once   ON app.area_feeds (user_id, tab)      WHERE tab IS NOT NULL;
CREATE UNIQUE INDEX area_feeds_label_once ON app.area_feeds (user_id, label_id) WHERE label_id IS NOT NULL;
CREATE INDEX area_feeds_area ON app.area_feeds (user_id, area_id);
ALTER TABLE app.area_feeds ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.area_feeds FORCE ROW LEVEL SECURITY;
CREATE POLICY area_feeds_isolation ON app.area_feeds
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- Who a bundle holds (migration 00116, ADR-065 section 2): the normalized list
-- key or the lower-cased From address. A key belongs to at most one bundle per
-- user (area_members_once, which is also the ingest lookup). A member is part
-- of the owning Area object: the store appends that Area's change_log row, and
-- app.object_type has no 'AreaMember' value. Inserted and deleted, never edited.
CREATE TABLE app.area_members (
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  area_id    app.ulid NOT NULL REFERENCES app.areas(id) ON DELETE CASCADE,
  key_kind   text NOT NULL CONSTRAINT area_members_kind CHECK (key_kind IN ('list', 'address')),
  key        text NOT NULL CONSTRAINT area_members_key CHECK (key <> '' AND length(key) <= 320),
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, area_id, key_kind, key),
  CONSTRAINT area_members_once UNIQUE (user_id, key_kind, key)
);
ALTER TABLE app.area_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.area_members FORCE ROW LEVEL SECURITY;
CREATE POLICY area_members_isolation ON app.area_members
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- STORED RESOLVED AREA (ADR-049, migration 00086): the column, its readiness flag,
-- the resolver's SQL forms and the triggers that keep the column correct.
ALTER TABLE app.messages
  ADD CONSTRAINT messages_area_id_fkey
  FOREIGN KEY (area_id) REFERENCES app.areas(id) ON DELETE SET NULL;

CREATE TABLE app.area_index_state (
  user_id  app.ulid PRIMARY KEY REFERENCES app.users(id) ON DELETE CASCADE,
  ready_at timestamptz
);
ALTER TABLE app.area_index_state ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.area_index_state FORCE ROW LEVEL SECURITY;
CREATE POLICY area_index_state_isolation ON app.area_index_state
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON app.area_index_state TO mailroom_app;

-- An area's list in its own order, and its count (ADR-049 section 4).
CREATE INDEX messages_user_area_arrival
  ON app.messages (user_id, area_id, COALESCE(snooze_woke_at, received_at) DESC, id DESC);

CREATE FUNCTION app.area_tab_precedence() RETURNS text[]
LANGUAGE sql IMMUTABLE AS $$
  SELECT ARRAY['forums','social','promotions','updates','primary']::text[]
$$;

-- The resolver's single-message form. p_classified_tab is a parameter because
-- the BEFORE triggers run before the row holds the new verdict.
CREATE FUNCTION app.resolve_message_area(p_user_id app.ulid, p_message_id app.ulid,
                                         p_classified_tab app.category_tab)
RETURNS app.ulid
LANGUAGE sql AS $$
  SELECT COALESCE(
    (SELECT f.area_id
       FROM app.message_labels ml
       JOIN app.area_feeds f ON f.user_id = ml.user_id AND f.label_id = ml.label_id
       JOIN app.areas a ON a.user_id = f.user_id AND a.id = f.area_id
      WHERE ml.user_id = p_user_id AND ml.message_id = p_message_id
      ORDER BY a.position, a.id
      LIMIT 1),
    (SELECT tf.area_id
       FROM app.area_feeds tf
      WHERE tf.user_id = p_user_id
        AND tf.tab::text = COALESCE(
              (SELECT l.tab::text
                 FROM app.message_labels ml
                 JOIN app.labels l ON l.user_id = ml.user_id AND l.id = ml.label_id
                WHERE ml.user_id = p_user_id AND ml.message_id = p_message_id
                  AND l.tab IS NOT NULL
                ORDER BY array_position(app.area_tab_precedence(), l.tab::text)
                LIMIT 1),
              p_classified_tab::text)))
$$;

CREATE FUNCTION app.resolve_message_area(p_user_id app.ulid, p_message_id app.ulid)
RETURNS app.ulid
LANGUAGE sql AS $$
  SELECT app.resolve_message_area(m.user_id, m.id, m.classified_tab)
    FROM app.messages m
   WHERE m.user_id = p_user_id AND m.id = p_message_id
$$;

-- The set-based form: one pass over a user's messages, three joins, as the
-- resolver's areaJoinSQL does (a per-message call here would re-evaluate RLS
-- per row). Writes only rows whose stored area differs. Returns how many
-- messages changed.
CREATE FUNCTION app.recompute_message_areas(p_user_id app.ulid) RETURNS bigint
LANGUAGE plpgsql AS $$
DECLARE
  v_changed bigint;
BEGIN
  WITH la AS (
    SELECT DISTINCT ON (ml.message_id) ml.message_id, f.area_id
      FROM app.message_labels ml
      JOIN app.area_feeds f ON f.user_id = ml.user_id AND f.label_id = ml.label_id
      JOIN app.areas a ON a.user_id = f.user_id AND a.id = f.area_id
     WHERE ml.user_id = p_user_id
     ORDER BY ml.message_id, a.position, a.id
  ), lt AS (
    SELECT DISTINCT ON (ml.message_id) ml.message_id, l.tab::text AS tab
      FROM app.message_labels ml
      JOIN app.labels l ON l.user_id = ml.user_id AND l.id = ml.label_id
     WHERE ml.user_id = p_user_id AND l.tab IS NOT NULL
     ORDER BY ml.message_id, array_position(app.area_tab_precedence(), l.tab::text)
  ), r AS (
    SELECT m.id, COALESCE(la.area_id, tf.area_id) AS area_id
      FROM app.messages m
      LEFT JOIN la ON la.message_id = m.id
      LEFT JOIN lt ON lt.message_id = m.id
      LEFT JOIN app.area_feeds tf
             ON tf.user_id = m.user_id
            AND tf.tab::text = COALESCE(lt.tab, m.classified_tab::text)
     WHERE m.user_id = p_user_id
  )
  UPDATE app.messages m
     SET area_id = r.area_id
    FROM r
   WHERE m.user_id = p_user_id AND m.id = r.id
     AND m.area_id IS DISTINCT FROM r.area_id;
  GET DIAGNOSTICS v_changed = ROW_COUNT;
  RETURN v_changed;
END;
$$;

-- Labels added to or removed from messages: re-resolve the touched messages in
-- ONE statement per SQL statement, driven by the transition table: each touched
-- message is resolved by two indexed LATERAL lookups (its feeding label, its
-- mapped tab), the single-message resolver's shape, so a bulk relabel pays no
-- per-row query planning. A set-based DISTINCT ON form was measured an order of
-- magnitude slower here: the planner cannot see how many rows a DISTINCT ON
-- yields and chose a nested loop over it. The pairs are not de-duplicated: a
-- message named twice resolves to the same answer twice. Writes only rows that
-- differ. The resolution is MATERIALIZED so the planner cannot re-run it per
-- joined row.
CREATE FUNCTION app.trg_message_labels_ins() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  WITH r AS MATERIALIZED (
      SELECT m2.user_id, m2.id, COALESCE(la.area_id, tf.area_id) AS area_id
        FROM (SELECT user_id, message_id FROM newt) c
        JOIN app.messages m2 ON m2.user_id = c.user_id AND m2.id = c.message_id
        LEFT JOIN LATERAL (
          SELECT f.area_id
            FROM app.message_labels ml
            JOIN app.area_feeds f ON f.user_id = ml.user_id AND f.label_id = ml.label_id
            JOIN app.areas a ON a.user_id = f.user_id AND a.id = f.area_id
           WHERE ml.user_id = m2.user_id AND ml.message_id = m2.id
           ORDER BY a.position, a.id
           LIMIT 1) la ON true
        LEFT JOIN LATERAL (
          SELECT l.tab::text AS tab
            FROM app.message_labels ml
            JOIN app.labels l ON l.user_id = ml.user_id AND l.id = ml.label_id
           WHERE ml.user_id = m2.user_id AND ml.message_id = m2.id AND l.tab IS NOT NULL
           ORDER BY array_position(app.area_tab_precedence(), l.tab::text)
           LIMIT 1) lt ON true
        LEFT JOIN app.area_feeds tf
               ON tf.user_id = m2.user_id
              AND tf.tab::text = COALESCE(lt.tab, m2.classified_tab::text)
  )
  UPDATE app.messages m
     SET area_id = r.area_id
    FROM r
   WHERE m.user_id = r.user_id AND m.id = r.id
     AND m.area_id IS DISTINCT FROM r.area_id;
  RETURN NULL;
END;
$$;

CREATE FUNCTION app.trg_message_labels_del() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  WITH r AS MATERIALIZED (
      SELECT m2.user_id, m2.id, COALESCE(la.area_id, tf.area_id) AS area_id
        FROM (SELECT user_id, message_id FROM oldt) c
        JOIN app.messages m2 ON m2.user_id = c.user_id AND m2.id = c.message_id
        LEFT JOIN LATERAL (
          SELECT f.area_id
            FROM app.message_labels ml
            JOIN app.area_feeds f ON f.user_id = ml.user_id AND f.label_id = ml.label_id
            JOIN app.areas a ON a.user_id = f.user_id AND a.id = f.area_id
           WHERE ml.user_id = m2.user_id AND ml.message_id = m2.id
           ORDER BY a.position, a.id
           LIMIT 1) la ON true
        LEFT JOIN LATERAL (
          SELECT l.tab::text AS tab
            FROM app.message_labels ml
            JOIN app.labels l ON l.user_id = ml.user_id AND l.id = ml.label_id
           WHERE ml.user_id = m2.user_id AND ml.message_id = m2.id AND l.tab IS NOT NULL
           ORDER BY array_position(app.area_tab_precedence(), l.tab::text)
           LIMIT 1) lt ON true
        LEFT JOIN app.area_feeds tf
               ON tf.user_id = m2.user_id
              AND tf.tab::text = COALESCE(lt.tab, m2.classified_tab::text)
  )
  UPDATE app.messages m
     SET area_id = r.area_id
    FROM r
   WHERE m.user_id = r.user_id AND m.id = r.id
     AND m.area_id IS DISTINCT FROM r.area_id;
  RETURN NULL;
END;
$$;

-- A new message, or a changed verdict: store the area with the row itself.
CREATE FUNCTION app.trg_messages_area() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  NEW.area_id := app.resolve_message_area(NEW.user_id, NEW.id, NEW.classified_tab);
  RETURN NEW;
END;
$$;

-- Configuration changes: recompute every message of each affected user.
CREATE FUNCTION app.trg_area_config_ins() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  PERFORM app.recompute_message_areas(u.user_id)
     FROM (SELECT DISTINCT user_id FROM newt) u;
  RETURN NULL;
END;
$$;

CREATE FUNCTION app.trg_area_config_del() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  PERFORM app.recompute_message_areas(u.user_id)
     FROM (SELECT DISTINCT user_id FROM oldt) u;
  RETURN NULL;
END;
$$;

CREATE FUNCTION app.trg_areas_position() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  PERFORM app.recompute_message_areas(u.user_id)
     FROM (SELECT DISTINCT n.user_id
             FROM newt n JOIN oldt o ON o.id = n.id
            WHERE o.position IS DISTINCT FROM n.position) u;
  RETURN NULL;
END;
$$;

CREATE FUNCTION app.trg_area_feeds_upd() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  PERFORM app.recompute_message_areas(u.user_id)
     FROM (SELECT DISTINCT n.user_id
             FROM newt n JOIN oldt o ON o.id = n.id
            WHERE o.area_id IS DISTINCT FROM n.area_id
               OR o.tab IS DISTINCT FROM n.tab
               OR o.label_id IS DISTINCT FROM n.label_id) u;
  RETURN NULL;
END;
$$;

-- A label deleted: take it off its messages first, in the CALLER's context.
-- Left to the foreign key's cascade, the removal would run as the table owner,
-- which RLS (FORCED, owner without a policy) shows no rows, so the row triggers
-- above would compute from nothing and leave a stale area (ADR-049 section 2
-- assumed that case is a harmless no-op; it is not).
CREATE FUNCTION app.trg_labels_detach() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  DELETE FROM app.message_labels WHERE user_id = OLD.user_id AND label_id = OLD.id;
  RETURN OLD;
END;
$$;

CREATE FUNCTION app.trg_labels_tab() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  PERFORM app.recompute_message_areas(u.user_id)
     FROM (SELECT DISTINCT n.user_id
             FROM newt n JOIN oldt o ON o.id = n.id
            WHERE o.tab IS DISTINCT FROM n.tab) u;
  RETURN NULL;
END;
$$;

GRANT EXECUTE ON FUNCTION
  app.area_tab_precedence(),
  app.resolve_message_area(app.ulid, app.ulid, app.category_tab),
  app.resolve_message_area(app.ulid, app.ulid),
  app.recompute_message_areas(app.ulid),
  app.trg_message_labels_ins(),
  app.trg_message_labels_del(),
  app.trg_messages_area(),
  app.trg_area_config_ins(),
  app.trg_area_config_del(),
  app.trg_areas_position(),
  app.trg_area_feeds_upd(),
  app.trg_labels_tab(),
  app.trg_labels_detach()
TO mailroom_app;

CREATE TRIGGER message_labels_area_ins
  AFTER INSERT ON app.message_labels
  REFERENCING NEW TABLE AS newt
  FOR EACH STATEMENT EXECUTE FUNCTION app.trg_message_labels_ins();
CREATE TRIGGER message_labels_area_del
  AFTER DELETE ON app.message_labels
  REFERENCING OLD TABLE AS oldt
  FOR EACH STATEMENT EXECUTE FUNCTION app.trg_message_labels_del();

CREATE TRIGGER messages_area_insert
  BEFORE INSERT ON app.messages
  FOR EACH ROW EXECUTE FUNCTION app.trg_messages_area();
CREATE TRIGGER messages_area_verdict
  BEFORE UPDATE OF classified_tab ON app.messages
  FOR EACH ROW WHEN (OLD.classified_tab IS DISTINCT FROM NEW.classified_tab)
  EXECUTE FUNCTION app.trg_messages_area();

CREATE TRIGGER areas_area_ins
  AFTER INSERT ON app.areas
  REFERENCING NEW TABLE AS newt
  FOR EACH STATEMENT EXECUTE FUNCTION app.trg_area_config_ins();
CREATE TRIGGER areas_area_del
  AFTER DELETE ON app.areas
  REFERENCING OLD TABLE AS oldt
  FOR EACH STATEMENT EXECUTE FUNCTION app.trg_area_config_del();
CREATE TRIGGER areas_area_pos
  AFTER UPDATE ON app.areas
  REFERENCING OLD TABLE AS oldt NEW TABLE AS newt
  FOR EACH STATEMENT EXECUTE FUNCTION app.trg_areas_position();

CREATE TRIGGER area_feeds_area_ins
  AFTER INSERT ON app.area_feeds
  REFERENCING NEW TABLE AS newt
  FOR EACH STATEMENT EXECUTE FUNCTION app.trg_area_config_ins();
CREATE TRIGGER area_feeds_area_del
  AFTER DELETE ON app.area_feeds
  REFERENCING OLD TABLE AS oldt
  FOR EACH STATEMENT EXECUTE FUNCTION app.trg_area_config_del();
CREATE TRIGGER area_feeds_area_upd
  AFTER UPDATE ON app.area_feeds
  REFERENCING OLD TABLE AS oldt NEW TABLE AS newt
  FOR EACH STATEMENT EXECUTE FUNCTION app.trg_area_feeds_upd();

CREATE TRIGGER labels_area_detach
  BEFORE DELETE ON app.labels
  FOR EACH ROW EXECUTE FUNCTION app.trg_labels_detach();
CREATE TRIGGER labels_area_tab
  AFTER UPDATE ON app.labels
  REFERENCING OLD TABLE AS oldt NEW TABLE AS newt
  FOR EACH STATEMENT EXECUTE FUNCTION app.trg_labels_tab();

-- A singleton per user (0.5 has exactly one desk): the change_log object_id
-- for it is the user_id itself rather than a manufactured row id.
CREATE TABLE app.desk_preferences (
  user_id             app.ulid PRIMARY KEY REFERENCES app.users(id) ON DELETE CASCADE,
  line_threshold      real NOT NULL DEFAULT 0.5 CHECK (line_threshold >= 0 AND line_threshold <= 1),
  drawer_default_days int  NOT NULL DEFAULT 30 CHECK (drawer_default_days > 0),
  tray_nag_days       int  NOT NULL DEFAULT 7  CHECK (tray_nag_days > 0),
  updated_at          timestamptz NOT NULL DEFAULT now(),
  -- The drawer sweep's login-level MASTER SWITCH (migration 00048, #443),
  -- default OFF: the sweep is seeded and self-rescheduling from boot and
  -- areas default to auto_archive = true, so an unarmed switch is what keeps
  -- mail from moving before the operator has read `mailroom-admin
  -- drawer-report` (CLAUDE.md "build the report before the fix"). Turning it
  -- on is a deliberate act, still available today via `drawer-report
  -- --enable`; day-one setup's final step (#446,
  -- web/src/app/ui/setup/SetupDialsStep.tsx) now ALSO sets it, true or false,
  -- from the period the user chose there.
  -- Declared LAST to match ALTER TABLE ... ADD COLUMN's append order —
  -- migrate-check diffs the two schemas column-for-column, order included.
  drawer_sweep_enabled boolean NOT NULL DEFAULT false,
  -- DAY-ONE SETUP (#446, migration 00050): NULL means "this login has not been
  -- through day-one; the desk opens to setup". Migration 00050 backfills every
  -- pre-existing row to its updated_at, INLINE (one row per login — this table
  -- is a singleton), so no established desk is ever interrupted by a wizard.
  -- Declared LAST to match ADD COLUMN append order; migrate-check diffs the
  -- two schemas column-for-column, order included.
  setup_completed_at timestamptz,
  -- LEARNED PLACEMENT's off switch (#714, migration 00060, ADR-032), enforced
  -- by the store at ingest, not only by the client. Default ON: the operator
  -- chose for it to act immediately. Declared LAST (ADD COLUMN append order).
  learned_placement_enabled boolean NOT NULL DEFAULT true,
  -- QUIET HOURS (#59, migration 00061), off by default. start/end are minutes
  -- after LOCAL midnight in quiet_hours_timezone (an IANA name the API
  -- validates); days is a bitmask of the weekday a quiet period STARTS on,
  -- bit 0 = Sunday. During quiet hours only VIP pushes go through, and only
  -- while allow_vip is on (default on). internal/notify owns the arithmetic.
  quiet_hours_enabled   boolean  NOT NULL DEFAULT false,
  quiet_hours_start     smallint NOT NULL DEFAULT 1320 CHECK (quiet_hours_start >= 0 AND quiet_hours_start < 1440),
  quiet_hours_end       smallint NOT NULL DEFAULT 420 CHECK (quiet_hours_end >= 0 AND quiet_hours_end < 1440),
  quiet_hours_days      smallint NOT NULL DEFAULT 127 CHECK (quiet_hours_days >= 0 AND quiet_hours_days <= 127),
  quiet_hours_timezone  text     NOT NULL DEFAULT 'UTC',
  quiet_hours_allow_vip boolean  NOT NULL DEFAULT true,
  -- FOLLOW-UP NUDGES (#58, migration 00064). "No one answered your mail" is on
  -- by default; "you haven't replied to this" is opt-in (its measured
  -- precision is low), after nudge_inbound_days. internal/nudge owns the rules.
  -- Declared LAST (ADD COLUMN append order; migrate-check).
  nudge_outbound_enabled boolean  NOT NULL DEFAULT true,
  nudge_inbound_enabled  boolean  NOT NULL DEFAULT false,
  nudge_inbound_days     smallint NOT NULL DEFAULT 3 CHECK (nudge_inbound_days >= 1 AND nudge_inbound_days <= 14),
  -- SEARCH INSIDE ATTACHMENTS' off switch (migration 00106, ADR-058 §9). Default
  -- ON (operator decision). Off stops extraction and deletes the stored text.
  -- Declared LAST (ADD COLUMN append order; migrate-check).
  attachment_search_enabled boolean NOT NULL DEFAULT true,
  -- "MARK AS READ WHEN ARCHIVING" (migration 00113, #393). Read by the clients'
  -- Archive verb; Email/set is unaffected. Default ON. Declared LAST (ADD
  -- COLUMN append order; migrate-check).
  archive_marks_read boolean NOT NULL DEFAULT true,
  -- THE INCOMING READ-RECEIPT SETTING (migration 00117, #417): 'never' or 'ask'.
  -- Read by the clients' receipt prompt; the server does not act on it. Default
  -- 'never'. Declared LAST (ADD COLUMN append order; migrate-check).
  read_receipt_policy text NOT NULL DEFAULT 'never' CHECK (read_receipt_policy IN ('never', 'ask')),
  -- THE USER'S LANGUAGE (migration 00118, #298): a canonical BCP 47 tag or the
  -- development pseudo-locale; NULL follows the browser. The server's own pages and
  -- emails and the web app's language negotiation read it. Declared LAST (ADD
  -- COLUMN append order; migrate-check).
  language text CHECK (language IS NULL OR language = 'pseudo' OR (
    length(language) <= 35
    AND language ~ '^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?(-([a-z0-9]{5,8}|[0-9][a-z0-9]{3}))*(-[a-wyz0-9](-[a-z0-9]{2,8})+)*$'
  )),
  -- THE USER'S KEYBOARD SHORTCUTS (migration 00120, #368): the keys they changed
  -- and whether single-character shortcuts are on. A payload the clients read
  -- whole. Declared LAST (ADD COLUMN append order; migrate-check).
  shortcuts jsonb NOT NULL DEFAULT '{"singleKey": true, "keys": {}}'
  CHECK (jsonb_typeof(shortcuts) = 'object'
    AND jsonb_typeof(shortcuts->'singleKey') IS NOT DISTINCT FROM 'boolean'
    AND jsonb_typeof(shortcuts->'keys') IS NOT DISTINCT FROM 'object'
    AND octet_length(shortcuts::text) <= 8192)
);
ALTER TABLE app.desk_preferences ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.desk_preferences FORCE ROW LEVEL SECURITY;
CREATE POLICY desk_preferences_isolation ON app.desk_preferences
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- NOT a singleton like desk_preferences: a phone and a browser legitimately
-- want different density and pane defaults, so the row is keyed on which KIND
-- of client asked, not on the user alone.
CREATE TABLE app.client_preferences (
  id             app.ulid PRIMARY KEY,
  user_id        app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  family         app.client_family NOT NULL,
  theme          text NOT NULL DEFAULT 'system' CHECK (theme IN ('system', 'light', 'dark')),
  density        text NOT NULL DEFAULT 'normal' CHECK (density IN ('compact', 'normal', 'relaxed')),
  message_opens  text NOT NULL DEFAULT 'beside' CHECK (message_opens IN ('beside', 'focused')),
  pane_split_pct int  NOT NULL DEFAULT 58 CHECK (pane_split_pct BETWEEN 20 AND 80),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  -- READING COMFORT (#514, migration 00052). Two display preferences that
  -- answer one complaint — "no matter what we do, we're cutting off the
  -- subject with the first line" — and belong to a CLIENT FAMILY for the same
  -- reason density does: three lines per row is right on a phone and wrong on
  -- a wide monitor.
  --
  -- Both DEFAULT TO TODAY'S BEHAVIOUR ('m' is the current 14px root size, the
  -- middle of five steps; 'oneLine' is the single-line row), so applying the
  -- migration changes nothing anybody is looking at. That is also why 00052
  -- carries no DML at all: NOT NULL + DEFAULT fills every existing row from
  -- the ALTER itself, and a backfill UPDATE here would have had to be wrapped
  -- in NO FORCE/FORCE (docs/migrations.md, #505) to match a single row.
  --
  -- Declared LAST to match ADD COLUMN append order; migrate-check diffs the
  -- two schemas column-for-column, order included.
  text_size      text NOT NULL DEFAULT 'm' CHECK (text_size IN ('xs', 's', 'm', 'l', 'xl')),
  row_layout     text NOT NULL DEFAULT 'oneLine' CHECK (row_layout IN ('oneLine', 'multiLine')),
  -- contact photos in the message list too (migration 00129, #343).
  row_photos     boolean NOT NULL DEFAULT false,
  UNIQUE (user_id, family)
);
ALTER TABLE app.client_preferences ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.client_preferences FORCE ROW LEVEL SECURITY;
CREATE POLICY client_preferences_isolation ON app.client_preferences
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- The drawer auto-archive job's audit table and idempotency guard (migration
-- 00048, mailroom#443): a row here means "a drawer sweep archived this
-- message", once, forever — the guard that keeps a message the user moves
-- back to the inbox from being swept a second time once it ages past the
-- period again. NOT a JMAP-visible object (app.object_type carries no
-- 'DrawerArchive' value); it surfaces only as Email.drawerArchivedAt and
-- Area/getSummary's archivedByDrawer count. SET NULL on area_id, not CASCADE:
-- deleting an area must not erase the record that its drawer archived this
-- message, so area_name is carried alongside to keep the history legible
-- after the area itself is gone.
CREATE TABLE app.drawer_archives (
  user_id      app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id   app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  area_id      app.ulid REFERENCES app.areas(id) ON DELETE SET NULL,
  area_name    text NOT NULL,
  period_days  int  NOT NULL CHECK (period_days > 0),
  archived_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, message_id)
);
CREATE INDEX drawer_archives_by_area ON app.drawer_archives (user_id, area_id, archived_at);
ALTER TABLE app.drawer_archives ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.drawer_archives FORCE ROW LEVEL SECURITY;
CREATE POLICY drawer_archives_isolation ON app.drawer_archives
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- DAY-ONE SETUP RUNS (#446, migration 00050): one row per bulk import of a
-- folder-sorted mailbox onto the desk — label mail older than the window,
-- archive it IN MAILROOM (nothing moves on the server), optionally bring a
-- folder to the desk. A JMAP-VISIBLE OBJECT (app.object_type carries
-- 'SetupRun'): the client polls status and counters while the chunked job
-- drains, so both have to reach other devices through the change log.
--
-- PLANNED beside ACTUAL, as separate columns: "we said N and wrote N"
-- is the only way the preview promise and the run outcome can be compared, and
-- one set of columns cannot say both. left_for_later/unclassified are
-- planned-side only — they describe mail the run deliberately did not touch.
--
-- `plan` is JSONB and that is allowed: nothing queries it by field (CLAUDE.md
-- forbids JSONB for QUERYABLE state). It is the operator per-folder choices,
-- read back whole; every queryable fact is a column.
CREATE TABLE app.setup_runs (
  id             app.ulid PRIMARY KEY,
  user_id        app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  kind           text NOT NULL CHECK (kind IN ('import')),
  -- 'undoing' is a state, not a flag: the SAME job kind drains both directions
  -- and reads this column to decide which way it is going (internal/setup).
  status         text NOT NULL CHECK (status IN ('queued','running','done','failed','undoing','undone')),
  window_days    int NOT NULL CHECK (window_days > 0),
  plan           jsonb NOT NULL,
  planned_labels   int NOT NULL DEFAULT 0,
  labels_written   int NOT NULL DEFAULT 0,
  planned_archived int NOT NULL DEFAULT 0,
  archived         int NOT NULL DEFAULT 0,
  planned_moves    int NOT NULL DEFAULT 0,
  moved            int NOT NULL DEFAULT 0,
  left_for_later   int NOT NULL DEFAULT 0,
  -- Mail the census could not classify (no From address). COUNTED, NEVER
  -- HIDDEN (CLAUDE.md: every report states its denominator).
  unclassified     int NOT NULL DEFAULT 0,
  error          text,
  created_at     timestamptz NOT NULL DEFAULT now(),
  started_at     timestamptz,
  finished_at    timestamptz,
  undone_at      timestamptz
);
CREATE INDEX setup_runs_user_created ON app.setup_runs (user_id, created_at);
ALTER TABLE app.setup_runs ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.setup_runs FORCE ROW LEVEL SECURITY;
CREATE POLICY setup_runs_isolation ON app.setup_runs
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- THE UNDO JOURNAL (#446, migration 00050). Step 2 of day-one is "undoable as
-- a whole", and that is a promise no counter can keep: to reverse the run you
-- have to know PER MESSAGE what it actually did — whether the label was
-- already there (removing it would take away the user own filing), whether the
-- message was already archived in Mailroom, and which folder it came out of.
-- Deriving the inverse from the plan cannot tell "this run wrote it" from "it
-- was already like that", so undo would destroy state the run never created.
--
-- ⚠ A ROW IS WRITTEN EVEN WHEN NOTHING CHANGED. The chunk cursor IS "has this
-- message a journal row for this run yet", so a message the run examined and
-- found already labelled and already archived must still get a row, or every
-- subsequent chunk would select it again and the job would never finish.
--
-- NOT a JMAP-visible object of its own: no 'SetupJournal' object type and no
-- change_log row. What a client syncs is the SetupRun and the Emails touched.
CREATE TABLE app.setup_journal (
  id                    app.ulid PRIMARY KEY,
  user_id               app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  run_id                app.ulid NOT NULL REFERENCES app.setup_runs(id) ON DELETE CASCADE,
  message_id            app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  -- The label THIS RUN inserted, NULL when the message already carried it (or
  -- wanted none). Undo removes only a label named here, and only while it is
  -- still attributed to the setup.
  label_id              app.ulid REFERENCES app.labels(id) ON DELETE CASCADE,
  desk_archived         boolean NOT NULL DEFAULT false,
  -- SET NULL, not CASCADE: losing the folder must not delete the record that
  -- the run moved this message (drawer_archives.area_id reasoning) — undo then
  -- simply cannot move it back, which is the honest outcome.
  moved_from_mailbox_id app.ulid REFERENCES app.mailboxes(id) ON DELETE SET NULL,
  created_at            timestamptz NOT NULL DEFAULT now()
);
-- ⚠ "ONE ROW PER MESSAGE PER RUN" IS ENFORCED HERE, NOT TRUSTED TO THE CHUNK
-- QUERY. The chunk query skips journaled messages, so in a single drainer the
-- constraint can never fire — but a run can legitimately have TWO drainers at
-- once: `mailroom-admin day-one --apply` drives chunks inline while the job it
-- also enqueued is sitting in the dispatcher. Two concurrent chunks can both
-- select a message whose journal row neither has committed yet, and the loser
-- would otherwise write a second row and double-count its own counters. The
-- unique index makes the loser's whole chunk abort and roll back — including the
-- counter increments — and its retry then finds the row and skips the message.
-- Fail loud and retry, rather than a run whose journal quietly says it touched
-- more mail than it did. Leading with (user_id, run_id) it also serves the chunk
-- cursor's own lookup, so it replaces a plain index rather than adding to one.
CREATE UNIQUE INDEX setup_journal_user_run_message
  ON app.setup_journal (user_id, run_id, message_id);
ALTER TABLE app.setup_journal ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.setup_journal FORCE ROW LEVEL SECURITY;
CREATE POLICY setup_journal_isolation ON app.setup_journal
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- LEARNED PLACEMENT'S LOG (#714, migration 00060, ADR-032): one row per
-- message learned placement filed at ingest, written in that ingest's
-- transaction. The correction gate counts kept vs corrected per area from it;
-- a correction blocks the key (key_kind, key_value) that decided. Not a JMAP
-- object, so it owns no change_log rows (the label itself rides the ingest's
-- Email `created` row). See the migration for each column's meaning.
CREATE TABLE app.learned_placements (
  user_id      app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id   app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  key_kind     text NOT NULL CHECK (key_kind IN ('address', 'domain')),
  key_value    text NOT NULL,
  area_id      app.ulid NOT NULL REFERENCES app.areas(id) ON DELETE CASCADE,
  decided_at   timestamptz NOT NULL DEFAULT now(),
  -- 'withdrawn' (migration 00076, #49): an API key took the learned label
  -- off before anyone judged the placement; neither kept nor corrected.
  outcome      text NOT NULL DEFAULT 'open' CHECK (outcome IN ('open', 'kept', 'corrected', 'withdrawn')),
  kept_at      timestamptz,
  kept_by      text CHECK (kept_by IN ('age', 'archive')),
  corrected_at timestamptz,
  -- Migration 00076: LAST, in ADD COLUMN order (migrate-check compares order).
  withdrawn_at timestamptz,
  -- Migration 00103, ADD COLUMN order again: what evidence the placement was
  -- made on. 'single' and 'recency' are the weaker rules (ADR-032 amendment),
  -- reported apart and, for 'single', undone more strictly.
  basis        text NOT NULL DEFAULT 'evidence' CHECK (basis IN ('evidence', 'single', 'recency')),
  PRIMARY KEY (user_id, message_id),
  CONSTRAINT learned_placements_kept_stamped
    CHECK ((outcome = 'kept') = (kept_at IS NOT NULL AND kept_by IS NOT NULL)),
  CONSTRAINT learned_placements_corrected_stamped
    CHECK ((outcome = 'corrected') = (corrected_at IS NOT NULL)),
  CONSTRAINT learned_placements_withdrawn_stamped
    CHECK ((outcome = 'withdrawn') = (withdrawn_at IS NOT NULL))
);
CREATE INDEX learned_placements_by_area ON app.learned_placements (user_id, area_id, outcome);
CREATE INDEX learned_placements_corrections ON app.learned_placements (user_id, key_kind, key_value)
  WHERE outcome = 'corrected';
CREATE INDEX learned_placements_open ON app.learned_placements (user_id, decided_at)
  WHERE outcome = 'open';
ALTER TABLE app.learned_placements ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.learned_placements FORCE ROW LEVEL SECURITY;
CREATE POLICY learned_placements_isolation ON app.learned_placements
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- The operator's re-enable for an area whose correction gate stopped it
-- (#714): the gate counts only placements decided after reset_at.
CREATE TABLE app.learned_placement_gate_resets (
  user_id  app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  area_id  app.ulid NOT NULL REFERENCES app.areas(id) ON DELETE CASCADE,
  reset_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, area_id)
);
ALTER TABLE app.learned_placement_gate_resets ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.learned_placement_gate_resets FORCE ROW LEVEL SECURITY;
CREATE POLICY learned_placement_gate_resets_isolation ON app.learned_placement_gate_resets
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- CALENDAR INVITATIONS (#725, migration 00063, ADR-033). An INDEX of the
-- invitation and cancellation messages by event UID, written by ingest in the
-- message's transaction, for the one question one message's bytes cannot
-- answer: is there a newer version, or a cancellation? Matched only on
-- (uid, recurrence_id, organizer) AND only a `verified` message (authenticated
-- as the organiser) changes another message's card, so a stranger's CANCEL for
-- a UID they learned does not cancel it. Not a JMAP object of its own: the card is
-- Email.calendarInvite, and the message's Email change rows cover it. See the
-- migration for each column.
CREATE TABLE app.calendar_invites (
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id    app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  uid           text NOT NULL CHECK (length(uid) BETWEEN 1 AND 512),
  recurrence_id text NOT NULL DEFAULT '' CHECK (length(recurrence_id) <= 64),
  sequence      integer NOT NULL CHECK (sequence >= 0),
  method        text NOT NULL CHECK (method IN ('REQUEST', 'CANCEL')),
  organizer     citext NOT NULL CHECK (length(organizer) BETWEEN 3 AND 320),
  verified      boolean NOT NULL DEFAULT false,
  recorded_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, message_id)
);
CREATE INDEX calendar_invites_by_uid ON app.calendar_invites (user_id, uid);
ALTER TABLE app.calendar_invites ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.calendar_invites FORCE ROW LEVEL SECURITY;
CREATE POLICY calendar_invites_isolation ON app.calendar_invites
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- The user's own answers to invitations (#725, migration 00063): one row per
-- Accept / Maybe / Decline sent, bound to the EmailSubmission carrying the
-- iTIP REPLY. The current answer is the newest row whose submission was not
-- cancelled, so Undo Send takes it back. Never updated.
CREATE TABLE app.calendar_responses (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id    app.ulid REFERENCES app.messages(id) ON DELETE SET NULL,
  uid           text NOT NULL CHECK (length(uid) BETWEEN 1 AND 512),
  recurrence_id text NOT NULL DEFAULT '' CHECK (length(recurrence_id) <= 64),
  organizer     citext NOT NULL CHECK (length(organizer) BETWEEN 3 AND 320),
  sequence      integer NOT NULL CHECK (sequence >= 0),
  partstat      text NOT NULL CHECK (partstat IN ('ACCEPTED', 'TENTATIVE', 'DECLINED')),
  submission_id app.ulid REFERENCES app.submissions(id) ON DELETE SET NULL,
  responded_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX calendar_responses_by_uid ON app.calendar_responses (user_id, uid, responded_at);
CREATE INDEX calendar_responses_by_submission ON app.calendar_responses (user_id, submission_id)
  WHERE submission_id IS NOT NULL;
ALTER TABLE app.calendar_responses ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.calendar_responses FORCE ROW LEVEL SECURITY;
CREATE POLICY calendar_responses_isolation ON app.calendar_responses
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- FOLLOW-UP NUDGE DISMISSALS (#58, migration 00064): the user's "Done" on a
-- nudge. Nudges are computed on read (FollowUp/get), never stored; this is the
-- one fact the computation cannot derive. A dismissed message never resurfaces
-- as a nudge of either kind.
CREATE TABLE app.nudge_dismissals (
  user_id      app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id   app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  kind         text NOT NULL CHECK (kind IN ('outbound', 'inbound')),
  dismissed_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, message_id)
);
ALTER TABLE app.nudge_dismissals ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.nudge_dismissals FORCE ROW LEVEL SECURITY;
CREATE POLICY nudge_dismissals_isolation ON app.nudge_dismissals
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- RULE-SUGGESTION DISMISSALS (migration 00085): the user's "Not now" on the
-- "Always put mail from this sender in <area>?" offer (Area/ruleSuggestion).
-- One row per (user, area, sender); a row older than 30 days no longer
-- suppresses the offer. Not a JMAP-visible object: no change_log row.
CREATE TABLE app.rule_suggestion_dismissals (
  user_id      app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  area_id      app.ulid NOT NULL REFERENCES app.areas(id) ON DELETE CASCADE,
  address      citext NOT NULL,
  dismissed_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, area_id, address)
);
ALTER TABLE app.rule_suggestion_dismissals ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.rule_suggestion_dismissals FORCE ROW LEVEL SECURITY;
CREATE POLICY rule_suggestion_dismissals_isolation ON app.rule_suggestion_dismissals
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- WHY LEARNED PLACEMENT HELD BACK, PER DAY (migration 00100): one row per
-- (user, UTC day, reason) with a running count, bumped at ingest for every new
-- message learned placement considered and did not place. reason is the
-- counter's closed vocabulary (store.LearnedPlacementLabels, minus "placed").
-- Not a JMAP-visible object: no change_log row.
CREATE TABLE app.learned_placement_abstentions (
  user_id app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  day     date NOT NULL,
  reason  text NOT NULL CHECK (length(reason) BETWEEN 1 AND 32),
  n       integer NOT NULL CHECK (n > 0),
  PRIMARY KEY (user_id, day, reason)
);
ALTER TABLE app.learned_placement_abstentions ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.learned_placement_abstentions FORCE ROW LEVEL SECURITY;
CREATE POLICY learned_placement_abstentions_isolation ON app.learned_placement_abstentions
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- TRUSTED SENDERS FOR LEARNED SORTING (migration 00101): one exact From address
-- the user has marked as trusted, for which learned sorting skips only the
-- trusted-DMARC requirement. Address scope only. Not a JMAP-visible object: no
-- change_log row.
CREATE TABLE app.learned_sender_trust (
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  address    text NOT NULL CHECK (length(address) BETWEEN 3 AND 320 AND address = lower(btrim(address))),
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, address)
);
ALTER TABLE app.learned_sender_trust ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.learned_sender_trust FORCE ROW LEVEL SECURITY;
CREATE POLICY learned_sender_trust_isolation ON app.learned_sender_trust
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- FORGET WHAT LEARNED SORTING KNOWS ABOUT A SENDER (migration 00102): one mark
-- per (user, key kind, key); the evidence reads ignore filings and corrections
-- older than forgotten_at. Nothing is deleted. Not a JMAP-visible object: no
-- change_log row.
CREATE TABLE app.learned_sender_forgotten (
  user_id      app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  key_kind     text NOT NULL CHECK (key_kind IN ('address', 'domain')),
  key_value    text NOT NULL CHECK (length(key_value) BETWEEN 1 AND 320 AND key_value = lower(btrim(key_value))),
  forgotten_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, key_kind, key_value)
);
ALTER TABLE app.learned_sender_forgotten ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.learned_sender_forgotten FORCE ROW LEVEL SECURITY;
CREATE POLICY learned_sender_forgotten_isolation ON app.learned_sender_forgotten
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- WHERE THE ADDRESS BEHIND A LEARNED-SORTING ACTIVITY ENTRY LIVES (migration
-- 00104): the audit row carries only this row's id, because audit_log survives a
-- hard delete and an address must not. Cascades with the user. Not a
-- JMAP-visible object: no change_log row.
CREATE TABLE app.learned_sender_events (
  id         app.ulid PRIMARY KEY,
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  address    text NOT NULL CHECK (length(address) BETWEEN 3 AND 320),
  kind       text NOT NULL CHECK (kind IN ('forget', 'trust', 'untrust')),
  scope      text NOT NULL CHECK (scope IN ('address', 'domain')),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX learned_sender_events_by_user ON app.learned_sender_events (user_id, created_at);
ALTER TABLE app.learned_sender_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.learned_sender_events FORCE ROW LEVEL SECURITY;
CREATE POLICY learned_sender_events_isolation ON app.learned_sender_events
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- ONE-CLICK UNSUBSCRIBE REQUESTS (#390, ADR-070, migration 00121): one row for
-- each request Mailroom sent to an address out of a message, because a person
-- asked. Written as 'pending' before the request, so two presses can't send two;
-- a row left 'pending' means Mailroom stopped before it could record the answer.
-- `host`, never the address, which is often a key to the subscription.
-- message_id has no foreign key: the record outlives the message. Not a
-- JMAP-visible object: no change_log row.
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

-- THE EXTRACTED TEXT OF OFFICE AND ODF ATTACHMENTS (migration 00106, ADR-058 §9),
-- sealed under the user's mail key. The search index replaces a message's whole
-- document on every change, so the text has to be somewhere it can be put back
-- from. Cascades with its attachment and message; deleted when the setting goes
-- off. Not a JMAP-visible object: the Email change row is written by the code
-- that writes this row.
CREATE TABLE app.attachment_text (
  attachment_id app.ulid PRIMARY KEY REFERENCES app.attachments(id) ON DELETE CASCADE,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id    app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  sealed        bytea NOT NULL,
  chars         integer NOT NULL CHECK (chars >= 0),
  -- UTF-8 size of the text: what the index's per-attachment cap clips (the report counts it).
  bytes         integer NOT NULL DEFAULT 0 CHECK (bytes >= 0),
  created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX attachment_text_user_message ON app.attachment_text (user_id, message_id);
ALTER TABLE app.attachment_text ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.attachment_text FORCE ROW LEVEL SECURITY;
CREATE POLICY attachment_text_isolation ON app.attachment_text
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- OUT OF OFFICE (#50, migration 00065): the vacation responder Mailroom writes
-- to the provider as a ManageSieve script (internal/outofoffice). One row per
-- mail account; JMAP-visible as 'OutOfOffice' with the account id as its id.
-- enabled is true only once the server accepted and activated the script;
-- installed_sha256 is the exact script stored, so drift can be seen;
-- server_state/server_detail/checked_at record the last look at the server;
-- contacts_included/contacts_total state the bound on a contacts-only list.
-- See the migration for the full commentary.
CREATE TABLE app.out_of_office (
  user_id           app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id        app.ulid NOT NULL UNIQUE REFERENCES app.accounts(id) ON DELETE CASCADE,
  enabled           boolean NOT NULL DEFAULT false,
  from_at           timestamptz,
  to_at             timestamptz,
  subject           text NOT NULL DEFAULT '',
  body              text NOT NULL DEFAULT '',
  reply_days        smallint NOT NULL DEFAULT 7 CHECK (reply_days >= 1 AND reply_days <= 30),
  from_address      text NOT NULL DEFAULT '',
  contacts_only     boolean NOT NULL DEFAULT false,
  installed_sha256  bytea CHECK (installed_sha256 IS NULL OR length(installed_sha256) = 32),
  server_state      text NOT NULL DEFAULT 'off'
                    CHECK (server_state IN ('off', 'active', 'displaced', 'missing', 'modified', 'error')),
  server_detail     text NOT NULL DEFAULT '',
  checked_at        timestamptz,
  contacts_included int,
  contacts_total    int,
  updated_at        timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, account_id),
  CONSTRAINT out_of_office_window CHECK (from_at IS NULL OR to_at IS NULL OR from_at < to_at)
);
ALTER TABLE app.out_of_office ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.out_of_office FORCE ROW LEVEL SECURITY;
CREATE POLICY out_of_office_isolation ON app.out_of_office
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- SERVER-SIDE FILTERS (#29, ADR-057, migration 00105): a structured list per
-- mail account, compiled into the one Sieve script "mailroom" that the
-- out-of-office reply shares. JMAP-visible as 'ServerFilters' with the account
-- id as its id. server_script records the script's installed SHA-256 (drift),
-- the old "mailroom-vacation" script's SHA-256 until deleted, and the last look
-- at the server. mailbox_id has no foreign key on purpose (a deleted folder
-- marks the filter "needs a folder"). See the migration for the commentary.
CREATE TABLE app.server_filters (
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  id         app.ulid NOT NULL,
  account_id app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  position   int NOT NULL CHECK (position >= 0),
  name       text NOT NULL DEFAULT '' CHECK (length(name) <= 400),
  enabled    boolean NOT NULL DEFAULT true,
  match_all  boolean NOT NULL DEFAULT true,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, id)
);
CREATE INDEX server_filters_by_account ON app.server_filters (user_id, account_id, position);

CREATE TABLE app.server_filter_conditions (
  user_id     app.ulid NOT NULL,
  filter_id   app.ulid NOT NULL,
  position    int NOT NULL CHECK (position >= 0 AND position < 10),
  field       text NOT NULL CHECK (field IN ('from', 'to_cc', 'subject', 'list_id', 'header')),
  header_name text NOT NULL DEFAULT '',
  op          text NOT NULL CHECK (op IN ('contains', 'is', 'ends_with')),
  value       text NOT NULL CHECK (length(value) BETWEEN 1 AND 2000),
  PRIMARY KEY (user_id, filter_id, position),
  FOREIGN KEY (user_id, filter_id) REFERENCES app.server_filters (user_id, id) ON DELETE CASCADE,
  CONSTRAINT server_filter_conditions_header CHECK ((field = 'header') = (header_name <> ''))
);

CREATE TABLE app.server_filter_actions (
  user_id     app.ulid NOT NULL,
  filter_id   app.ulid NOT NULL,
  position    int NOT NULL CHECK (position >= 0 AND position < 8),
  kind        text NOT NULL CHECK (kind IN ('move', 'mark_read', 'flag', 'stop')),
  mailbox_id  app.ulid,
  folder_name text NOT NULL DEFAULT '',
  PRIMARY KEY (user_id, filter_id, position),
  FOREIGN KEY (user_id, filter_id) REFERENCES app.server_filters (user_id, id) ON DELETE CASCADE,
  CONSTRAINT server_filter_actions_folder CHECK ((kind = 'move') = (mailbox_id IS NOT NULL))
);

CREATE TABLE app.server_script (
  user_id          app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id       app.ulid NOT NULL UNIQUE REFERENCES app.accounts(id) ON DELETE CASCADE,
  installed_sha256 bytea CHECK (installed_sha256 IS NULL OR length(installed_sha256) = 32),
  legacy_sha256    bytea CHECK (legacy_sha256 IS NULL OR length(legacy_sha256) = 32),
  legacy_kept      boolean NOT NULL DEFAULT false,
  server_state     text NOT NULL DEFAULT 'off'
                   CHECK (server_state IN ('off', 'active', 'displaced', 'missing', 'modified', 'error', 'not_on_server')),
  server_detail    text NOT NULL DEFAULT '',
  checked_at       timestamptz,
  updated_at       timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, account_id)
);

ALTER TABLE app.server_filters ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.server_filters FORCE ROW LEVEL SECURITY;
CREATE POLICY server_filters_isolation ON app.server_filters
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

ALTER TABLE app.server_filter_conditions ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.server_filter_conditions FORCE ROW LEVEL SECURITY;
CREATE POLICY server_filter_conditions_isolation ON app.server_filter_conditions
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

ALTER TABLE app.server_filter_actions ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.server_filter_actions FORCE ROW LEVEL SECURITY;
CREATE POLICY server_filter_actions_isolation ON app.server_filter_actions
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

ALTER TABLE app.server_script ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.server_script FORCE ROW LEVEL SECURITY;
CREATE POLICY server_script_isolation ON app.server_script
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- LOCAL DKIM AT INGEST (#776, ADR-036, migration 00066): what Mailroom's own
-- DKIM check found on a message that arrived with no trusted
-- Authentication-Results. Written once, in the ingest transaction (so it rides
-- the message's Email 'created' change_log row); never updated. Only an aligned
-- pass is displayed. A transient DNS failure writes no row ("not checked").
CREATE TABLE app.message_local_auth (
  message_id app.ulid NOT NULL REFERENCES app.messages(id) ON DELETE CASCADE,
  user_id    app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  method     text NOT NULL CHECK (method = 'dkim'),
  result     text NOT NULL CHECK (result IN ('pass', 'fail_body', 'fail_signature',
               'key_not_found', 'key_revoked', 'permerror', 'unsupported')),
  domain     text NOT NULL DEFAULT '',
  aligned    boolean NOT NULL,
  display_blocked text NOT NULL DEFAULT '',
  checked_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (message_id, method)
);
ALTER TABLE app.message_local_auth ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.message_local_auth FORCE ROW LEVEL SECURITY;
CREATE POLICY message_local_auth_isolation ON app.message_local_auth
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- THE PERSISTENT DECRYPT TRAIL (#47 increment 6b, ADR-037, migration 00067).
-- One row per crypto-process `decrypt` call, written BY THE CRYPTO PROCESS
-- before it returns plaintext (an application-written row is one a compromised
-- application would skip). Append-only for mailroom_app (section 13). No
-- content of any kind. message_id has no foreign key: the trail outlives the
-- message.
CREATE TABLE app.pgp_decrypt_audit (
  id              app.ulid PRIMARY KEY,
  user_id         app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  message_id      app.ulid NOT NULL,
  purpose         text NOT NULL CHECK (purpose IN ('body', 'attachment')),
  outcome         text NOT NULL CHECK (outcome IN ('decrypted', 'failed')),
  key_fingerprint text,
  decrypted_at    timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT pgp_decrypt_audit_key_iff_decrypted
    CHECK ((outcome = 'decrypted') = (key_fingerprint IS NOT NULL))
);
CREATE INDEX pgp_decrypt_audit_user_time ON app.pgp_decrypt_audit (user_id, decrypted_at);
ALTER TABLE app.pgp_decrypt_audit ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.pgp_decrypt_audit FORCE ROW LEVEL SECURITY;
CREATE POLICY pgp_decrypt_audit_isolation ON app.pgp_decrypt_audit
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- MAIL-PROVIDER OAUTH (#52, ADR-046, migration 00078). The QUERYABLE half of an
-- OAuth account's grant, 1:1 with the account: provider, subject, granted
-- scopes, state. The refresh token itself is in accounts.credentials_ct (sealed,
-- ADR-013); access tokens are never stored. `generation` is the compare-and-swap
-- counter for refresh-token rotation (the store bumps it WHERE generation = the
-- value it read). Rotation appends NO change_log row; a state transition appends
-- an Account row (ADR-046 §4).
CREATE TABLE app.oauth_grants (
  account_id       app.ulid PRIMARY KEY REFERENCES app.accounts(id) ON DELETE CASCADE,
  user_id          app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  provider         text NOT NULL CHECK (provider IN ('google', 'microsoft')),
  subject          text NOT NULL CHECK (subject <> ''),
  address          citext NOT NULL,
  scopes           text[] NOT NULL DEFAULT '{}',
  state            text NOT NULL DEFAULT 'active'
                     CHECK (state IN ('active', 'needs_reauth', 'operator_error')),
  state_reason     text NOT NULL DEFAULT '',
  state_changed_at timestamptz NOT NULL DEFAULT now(),
  generation       bigint NOT NULL DEFAULT 1 CHECK (generation > 0),
  last_refresh_at  timestamptz,
  created_at       timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT oauth_grants_one_per_subject UNIQUE (user_id, provider, subject)
);
CREATE INDEX oauth_grants_user_state ON app.oauth_grants (user_id, state);
ALTER TABLE app.oauth_grants ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.oauth_grants FORCE ROW LEVEL SECURITY;
CREATE POLICY oauth_grants_isolation ON app.oauth_grants
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- A pending OAuth connect (#52, ADR-046, migration 00078): single-use (consumed
-- with DELETE ... RETURNING), bound to the user who started it, short-lived.
-- The OAuth `state` is kept only as its SHA-256 and the PKCE verifier only
-- sealed. Never updated.
CREATE TABLE app.oauth_flows (
  id          app.ulid PRIMARY KEY,
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  state_hash  bytea NOT NULL CHECK (octet_length(state_hash) = 32),
  provider    text NOT NULL CHECK (provider IN ('google', 'microsoft')),
  account_id  app.ulid REFERENCES app.accounts(id) ON DELETE CASCADE,
  verifier_ct bytea NOT NULL,
  nonce       text NOT NULL CHECK (nonce <> ''),
  created_at  timestamptz NOT NULL DEFAULT now(),
  expires_at  timestamptz NOT NULL,
  CONSTRAINT oauth_flows_expiry_after_creation CHECK (expires_at > created_at),
  CONSTRAINT oauth_flows_state_unique UNIQUE (user_id, state_hash)
);
CREATE INDEX oauth_flows_user_expiry ON app.oauth_flows (user_id, expires_at);
ALTER TABLE app.oauth_flows ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.oauth_flows FORCE ROW LEVEL SECURITY;
CREATE POLICY oauth_flows_isolation ON app.oauth_flows
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

-- Server-side sessions (#937, ADR-048, migration 00082; ADR-061, migration 00111).
-- One row per signed-in browser, or per signed-in app (kind 'app', no cookie
-- hash, its credential is a pair in app.device_tokens); the cookie's secret is kept only as its SHA-256, the
-- refresh and ID tokens only sealed (key derived per user from the master key,
-- so there is no per-row DEK). No change_log rows: not a JMAP-visible object.
CREATE TABLE app.sessions (
  id              app.ulid PRIMARY KEY,
  user_id         app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  token_hash      bytea UNIQUE CHECK (octet_length(token_hash) = 32),
  refresh_ct      bytea,
  id_token_ct     bytea,
  generation      bigint NOT NULL DEFAULT 0,
  created_at      timestamptz NOT NULL DEFAULT now(),
  last_seen_at    timestamptz NOT NULL DEFAULT now(),
  last_checked_at timestamptz NOT NULL DEFAULT now(),
  user_agent      text NOT NULL DEFAULT '' CHECK (octet_length(user_agent) <= 512),
  last_addr       text NOT NULL DEFAULT '',
  revoked_at      timestamptz,
  revoked_reason  text,
  kind            text NOT NULL DEFAULT 'browser',
  client_id       text,
  client_name     text,
  client_host     text,
  device_name     text,
  platform        text,
  -- ADR-062 (migration 00112): the thumbprint of the public key the device is bound to.
  dpop_jkt        text,
  CONSTRAINT sessions_revoked_reason_check CHECK (revoked_reason IN
    ('signed_out', 'signed_out_elsewhere', 'replaced', 'refused', 'expired', 'refresh_reuse', 'code_replay',
     'dpop_mismatch')),
  CHECK ((revoked_at IS NULL) = (revoked_reason IS NULL)),
  CONSTRAINT sessions_kind_valid CHECK (kind IN ('browser', 'app')),
  CONSTRAINT sessions_cookie_by_kind CHECK ((kind = 'browser') = (token_hash IS NOT NULL)),
  CONSTRAINT sessions_app_columns CHECK (
    (kind = 'browser' AND client_id IS NULL AND client_name IS NULL AND client_host IS NULL
       AND device_name IS NULL AND platform IS NULL)
    OR (kind = 'app' AND client_id IS NOT NULL AND client_name IS NOT NULL AND client_host IS NOT NULL
       AND device_name IS NOT NULL AND platform IS NOT NULL
       AND char_length(client_id) <= 2048 AND char_length(client_name) <= 200
       AND char_length(client_host) <= 255 AND char_length(device_name) <= 100
       AND platform IN ('ios', 'android', 'macos', 'windows', 'linux', 'other'))),
  CONSTRAINT sessions_dpop_jkt_app CHECK (dpop_jkt IS NULL OR (kind = 'app' AND char_length(dpop_jkt) = 43))
);
CREATE INDEX sessions_user_created ON app.sessions (user_id, created_at);
ALTER TABLE app.sessions ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.sessions FORCE ROW LEVEL SECURITY;
CREATE POLICY sessions_isolation ON app.sessions
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT, UPDATE ON app.sessions TO mailroom_app;

-- The per-request lookup (ADR-048 §3). The ONLY cross-user read of
-- app.sessions: by the hash of the presented cookie, returning the session id,
-- its user and the last provider confirmation, for a session not revoked whose
-- user can still sign in. Everything else is read under the user's own UserTx.
CREATE POLICY sessions_token_lookup ON app.sessions
  FOR SELECT TO mailroom_owner
  USING (revoked_at IS NULL);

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
REVOKE ALL ON FUNCTION app.session_for_token(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.session_for_token(bytea) TO mailroom_app;
ALTER FUNCTION app.session_for_token(bytea) OWNER TO mailroom_owner;
GRANT SELECT ON app.sessions TO mailroom_owner;

-- Signed-in devices and the session sweep (#937, ADR-048 sections 6-7, migration 00083).
ALTER TABLE app.push_subscriptions
  ADD COLUMN session_id app.ulid REFERENCES app.sessions(id) ON DELETE SET NULL;
CREATE INDEX push_subscriptions_user_session ON app.push_subscriptions (user_id, session_id);

-- Notifications for each message (#365, ADR-073, migration 00132): this device's new-mail
-- notifications name the sender and the subject. Off until someone turns it on.
ALTER TABLE app.push_subscriptions
  ADD COLUMN show_message boolean NOT NULL DEFAULT false;

-- What the sweep may delete: a row revoked more than 7 days ago, or a live row
-- unseen for more than 45 days (past the provider's 30-day limit, with margin).
-- The SELECT policy is the one that makes the DELETE work at all.
CREATE POLICY sessions_sweep_select ON app.sessions
  FOR SELECT TO mailroom_owner
  USING ((revoked_at IS NOT NULL AND revoked_at < now() - interval '7 days')
      OR (revoked_at IS NULL AND last_seen_at < now() - interval '45 days'));
CREATE POLICY sessions_sweep_delete ON app.sessions
  FOR DELETE TO mailroom_owner
  USING ((revoked_at IS NOT NULL AND revoked_at < now() - interval '7 days')
      OR (revoked_at IS NULL AND last_seen_at < now() - interval '45 days'));
GRANT DELETE ON app.sessions TO mailroom_owner;

-- The sweep also deletes the push subscriptions of the sessions it deletes (a
-- subscription must never outlive its session as an UNBOUND one that keeps
-- receiving pushes, which carry text derived from mail). That needs owner
-- policies on app.push_subscriptions, confined to rows whose session the sweep
-- may delete; the SELECT policy is again what lets the DELETE see any row.
CREATE POLICY push_subscriptions_sweep_select ON app.push_subscriptions
  FOR SELECT TO mailroom_owner
  USING (session_id IS NOT NULL AND EXISTS (
    SELECT 1 FROM app.sessions s
     WHERE s.id = push_subscriptions.session_id
       AND ((s.revoked_at IS NOT NULL AND s.revoked_at < now() - interval '7 days')
         OR (s.revoked_at IS NULL AND s.last_seen_at < now() - interval '45 days'))));
CREATE POLICY push_subscriptions_sweep_delete ON app.push_subscriptions
  FOR DELETE TO mailroom_owner
  USING (session_id IS NOT NULL AND EXISTS (
    SELECT 1 FROM app.sessions s
     WHERE s.id = push_subscriptions.session_id
       AND ((s.revoked_at IS NOT NULL AND s.revoked_at < now() - interval '7 days')
         OR (s.revoked_at IS NULL AND s.last_seen_at < now() - interval '45 days'))));

-- Returns one row per reason, ZERO INCLUDED: a run that deleted nothing must be
-- distinguishable from a report that cannot see a reason at all (CLAUDE.md,
-- per-signal counts). 'unseen' is a live row nobody used for 45 days.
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
REVOKE ALL ON FUNCTION app.sweep_sessions(timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.sweep_sessions(timestamptz) TO mailroom_app;
ALTER FUNCTION app.sweep_sessions(timestamptz) OWNER TO mailroom_owner;

-- First-party app sign-in (ADR-061, migration 00111). A code remembers the device
-- its redemption created (a replay revokes it); the column is added here because
-- it references app.sessions, which is defined after the OAuth tables.
ALTER TABLE app.oauth_codes
  ADD COLUMN session_id app.ulid REFERENCES app.sessions(id) ON DELETE SET NULL;

-- The device tokens (ADR-061, migration 00111).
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

-- The DPoP replay cache (ADR-062, migration 00112): (user, key thumbprint, jti)
-- for five minutes. The application role sees its own rows only; the sweep
-- (app.sweep_oauth) sees and deletes expired rows only.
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
CREATE POLICY dpop_proofs_sweep_select ON app.dpop_proofs
  FOR SELECT TO mailroom_owner
  USING (expires_at < now());
CREATE POLICY dpop_proofs_sweep_delete ON app.dpop_proofs
  FOR DELETE TO mailroom_owner
  USING (expires_at < now());
GRANT SELECT, DELETE ON app.dpop_proofs TO mailroom_owner;

-- The device definers (ADR-061, migration 00111).

-- Bearer authentication for an mrd_ access token (ADR-061 section 3): the
-- api_key_for_token shape. Before any identity exists, the SHA-256 of a
-- presented token maps to (session_id, user_id, last_checked_at) for an access
-- token that is unrevoked and unexpired, whose session is an APP session that is
-- unrevoked and not expired (an unrevoked, unexpired refresh token exists: "the
-- newest refresh token is expired or revoked" means the device is over), and
-- whose user can still sign in. Nothing else leaves. ADR-062 (migration 00112)
-- adds the device's dpop_jkt ('' when unbound), so the gate knows whether the
-- request needs a proof.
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
REVOKE ALL ON FUNCTION app.device_access_for_token(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_access_for_token(bytea) TO mailroom_app;
ALTER FUNCTION app.device_access_for_token(bytea) OWNER TO mailroom_owner;

-- Names the owner (and device) of a presented live device token, either kind,
-- so /oauth/revoke and the refresh grant can open the user's own transaction.
-- Read-only; ids and the token's kind, nothing else.
CREATE FUNCTION app.device_presented_user(p_hash bytea)
RETURNS TABLE (user_id app.ulid, session_id app.ulid, kind text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = app, pg_temp AS $$
  SELECT t.user_id, t.session_id, t.kind
    FROM app.device_tokens t
   WHERE t.token_hash = p_hash
$$;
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
REVOKE ALL ON FUNCTION app.device_refresh_lock(bytea, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_refresh_lock(bytea, text) TO mailroom_app;
ALTER FUNCTION app.device_refresh_lock(bytea, text) OWNER TO mailroom_owner;

-- Stamps the refresh token device_refresh_lock returned as 'live', in the same
-- transaction that issued its successor pair: used_at, the client's attempt_id,
-- the address, the sealed pair for a retry and the successor's id. It also erases
-- the predecessor's retry_ct, which is no longer redeemable once its successor is
-- used. Returns false (and writes nothing) unless the token is still the
-- caller's, unrevoked, unused and unexpired, on a live app session.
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
REVOKE ALL ON FUNCTION app.device_refresh_stamp(app.ulid, text, text, bytea, app.ulid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_refresh_stamp(app.ulid, text, text, bytea, app.ulid) TO mailroom_app;
ALTER FUNCTION app.device_refresh_stamp(app.ulid, text, text, bytea, app.ulid) OWNER TO mailroom_owner;

-- Redeems a code of class 'app', verify-before-burn (ADR-050 section 11, ADR-061
-- section 4): the same checks and statuses as oauth_code_redeem, stamped only
-- when every one passed, matching only the caller's own class-'app' codes. A
-- replay also returns the device the first redemption created, so the caller can
-- revoke it.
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
REVOKE ALL ON FUNCTION app.device_code_redeem(bytea, text, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_code_redeem(bytea, text, text, text) TO mailroom_app;
ALTER FUNCTION app.device_code_redeem(bytea, text, text, text) OWNER TO mailroom_owner;

-- Records which device a redeemed code created, so a replay can end it. Only the
-- caller's own class-'app' code, already used, not yet attached.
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
REVOKE ALL ON FUNCTION app.device_code_attach(app.ulid, app.ulid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_code_attach(app.ulid, app.ulid) TO mailroom_app;
ALTER FUNCTION app.device_code_attach(app.ulid, app.ulid) OWNER TO mailroom_owner;

-- Authorization requests of class 'app' that were never redeemed but still hold
-- the device's sealed provider refresh token (ADR-061 section 1 step 8): expired
-- more than five minutes ago (a code lives 60 seconds past the request, so a
-- redeemable one is never listed). The sweep revokes each at the provider
-- (RFC 7009), then clears it with device_request_clear. Ids and ciphertext.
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
REVOKE ALL ON FUNCTION app.device_request_orphans(timestamptz, int) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_request_orphans(timestamptz, int) TO mailroom_app;
ALTER FUNCTION app.device_request_orphans(timestamptz, int) OWNER TO mailroom_owner;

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
REVOKE ALL ON FUNCTION app.device_request_clear(app.ulid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.device_request_clear(app.ulid) TO mailroom_app;
ALTER FUNCTION app.device_request_clear(app.ulid) OWNER TO mailroom_owner;


-- ----------------------------------------------------------------------------
-- 13. Grants
-- ----------------------------------------------------------------------------
GRANT USAGE ON SCHEMA app TO mailroom_app, mailroom_admin;

-- App plane: CRUD on user-scoped tables, RLS-constrained. No TRUNCATE.
GRANT SELECT, INSERT, UPDATE, DELETE ON
  app.change_seq, app.change_log, app.change_floor,
  app.accounts, app.identities, app.mailboxes,
  app.blobs, app.messages, app.threads, app.message_provenance, app.attachments,
  app.labels, app.message_labels, app.label_keyword_map, app.category_tabs,
  app.writeback_intents, app.jobs,
  app.submissions, app.outbound_ledger, app.dsn_events, app.account_sync_status,
  app.triage_scores, app.feedback_events, app.ml_models, app.rules,
  app.label_suggestions,
  app.contacts, app.contact_addresses, app.contact_keys,
  -- (app.category_dismissals is granted separately below: it takes no UPDATE.)
  app.rule_corrections, app.remote_allows, app.compose_snippets, app.saved_searches,
  app.user_keys, app.api_keys, app.push_subscriptions,
  app.ai_providers,
  app.areas, app.area_feeds, app.desk_preferences, app.client_preferences,
  app.drawer_archives, app.setup_runs, app.setup_journal,
  app.learned_placements, app.learned_placement_gate_resets,
  app.out_of_office,
  app.server_filters, app.server_filter_conditions, app.server_filter_actions, app.server_script
TO mailroom_app;

-- Category dismissals (#176): a tombstone is written once and removed, never
-- edited — there is nothing about "this does not need a category" to update.
GRANT SELECT, INSERT, DELETE ON app.category_dismissals TO mailroom_app;

-- Superseded content hashes (#260): written once, removed, never edited — so
-- no UPDATE, same as the dismissals above.
GRANT SELECT, INSERT, DELETE ON app.superseded_content TO mailroom_app;

-- Follow-up nudge dismissals (#58): a "Done" is written once and goes only
-- with its message — no UPDATE, like the category dismissals above.
GRANT SELECT, INSERT, DELETE ON app.nudge_dismissals TO mailroom_app;

-- Rule-suggestion dismissals (migration 00085): a re-dismissal refreshes the
-- time, so an upsert needs UPDATE.
GRANT SELECT, INSERT, UPDATE ON app.rule_suggestion_dismissals TO mailroom_app;

-- Learned placement's per-day abstention tally (migration 00100): an upsert per
-- arrival, so UPDATE; never deleted by the app.
GRANT SELECT, INSERT, UPDATE ON app.learned_placement_abstentions TO mailroom_app;

-- Trusted senders for learned sorting (migration 00101): untrusting deletes the row.
GRANT SELECT, INSERT, DELETE ON app.learned_sender_trust TO mailroom_app;

-- Forget marks (migration 00102): a second Forget moves the mark forward, so UPDATE.
GRANT SELECT, INSERT, UPDATE ON app.learned_sender_forgotten TO mailroom_app;

-- Learned-sorting activity events (migration 00104): written once, never changed.
GRANT SELECT, INSERT ON app.learned_sender_events TO mailroom_app;

-- One-click unsubscribe requests (migration 00121): written once; only the answer
-- is filled in.
GRANT SELECT, INSERT, UPDATE (outcome, status, answered_at) ON app.unsubscribe_requests TO mailroom_app;

-- Extracted attachment text (migration 00106): replaced when re-extracted, deleted
-- when the setting goes off.
GRANT SELECT, INSERT, UPDATE, DELETE ON app.attachment_text TO mailroom_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.mdn_events TO mailroom_app;

-- Bundle members (migration 00116): inserted and deleted, never edited.
GRANT SELECT, INSERT, DELETE ON app.area_members TO mailroom_app;

-- Local DKIM verdicts (#776): written once with the message, gone with it; no UPDATE.
GRANT SELECT, INSERT, DELETE ON app.message_local_auth TO mailroom_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.proxy_image_cache TO mailroom_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.proxy_image_refs TO mailroom_app;

-- Quarantine releases (#396): made once and revocable, never edited — so no
-- UPDATE, the same shape as the two tombstone tables above.
GRANT SELECT, INSERT, DELETE ON app.attachment_releases TO mailroom_app;

-- Calendar invitations (#725): the index is written by ingest and may be
-- replaced, never edited; the answers are appended, never edited or removed.
GRANT SELECT, INSERT, DELETE ON app.calendar_invites TO mailroom_app;
GRANT SELECT, INSERT ON app.calendar_responses TO mailroom_app;

-- Users table: app reads self (RLS); INSERT/UPDATE of users is admin-plane.
GRANT SELECT ON app.users TO mailroom_app;
GRANT SELECT, INSERT, UPDATE ON app.users TO mailroom_admin;
-- (no DELETE grant even to admin: user removal is a soft-delete + purge job)

-- Audit: append + read only. Nobody gets UPDATE/DELETE.
GRANT SELECT, INSERT ON app.audit_log TO mailroom_app;
GRANT SELECT ON app.audit_log TO mailroom_admin;

-- Decrypt trail (#47, migration 00067): append-only, like the audit grant
-- above. A compromised application shares this role and must not be able to
-- erase a decryption.
GRANT SELECT, INSERT ON app.pgp_decrypt_audit TO mailroom_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.contact_key_pins TO mailroom_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.contact_key_events TO mailroom_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.contact_merges TO mailroom_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.contact_details TO mailroom_app;

-- Mail-provider OAuth (#52, migration 00078). Grants change state and rotate;
-- flows are written once and consumed by DELETE, never edited — no UPDATE.
GRANT SELECT, INSERT, UPDATE, DELETE ON app.oauth_grants TO mailroom_app;
GRANT SELECT, INSERT, DELETE ON app.oauth_flows TO mailroom_app;

-- PGP root check (#525): recorded once and never edited or removed by the
-- application, so SELECT and INSERT only — the shape of the audit grant above.
-- Its policies further confine both to the identity-less context.
GRANT SELECT, INSERT ON app.pgp_root_check TO mailroom_app;

-- mailroom_admin deliberately receives NO grants on mail-content tables:
-- messages, blobs, attachments, labels, contacts, user_keys, etc. Absence of
-- privilege + RLS + audit = the §10 "admin can't read mail" claim, honestly.

COMMIT;

-- ─────────────────────────────────────────────────────────────────────────────
-- The hard delete itself.
--
-- ⚠ IT MUST RUN AS THE TABLE OWNER, which is why it is a SECURITY DEFINER and
-- not a statement the application issues. mailroom_app has no DELETE grant on
-- app.users and no policy there — deliberately, per ADR-009 — so the delete has
-- exactly one narrow, auditable way in, exactly as provisioning does.
--
-- ⚠ THE TOMBSTONE IS WRITTEN BEFORE THE DELETE, AND ITS user_id COLUMN IS NOT
-- WHERE THE USER ID SURVIVES. app.audit_log.user_id REFERENCES app.users ON
-- DELETE SET NULL, so the cascade would blank it microseconds later and the
-- record of WHOSE data was destroyed would be gone — the one fact the row exists
-- to preserve. The id is therefore written into object_id (plain text, no
-- foreign key) as well, which is what keeps the derived blob prefix computable
-- for a later re-sweep.
--
-- The cascade does the rest: all 43 user-scoped tables carry an FK to
-- app.users, forty-one of them ON DELETE CASCADE and audit_log ON DELETE SET
-- NULL, so one DELETE reaches everything. Referential actions run with the
-- owner's privileges and are not filtered by RLS.
--
-- Returns the number of rows deleted from app.users: 1 normally, 0 if the id
-- does not exist. ⚠ A CALLER MUST CHECK IT. Zero is exactly what the missing
-- policy used to produce, and "it ran without erroring" has never been evidence
-- of anything here.
CREATE OR REPLACE FUNCTION app.hard_delete_user(p_id app.ulid, p_actor text)
RETURNS integer
LANGUAGE plpgsql SECURITY DEFINER SET search_path = app, pg_temp AS $$
DECLARE
  v_deleted integer;
BEGIN
  DELETE FROM app.users WHERE id = p_id;
  GET DIAGNOSTICS v_deleted = ROW_COUNT;

  -- ⚠ THE TOMBSTONE IS WRITTEN AFTER THE DELETE, AND ITS user_id IS NULL BY
  -- CONSTRUCTION. Both were learned from a test rather than from review.
  --
  -- Writing it first, with user_id = p_id, fails two ways at once. For an id
  -- that does not exist the FK rejects the INSERT, so the function errors
  -- before it can report the far more useful "removed no rows". And for an id
  -- that DOES exist, app.audit_log.user_id REFERENCES app.users ON DELETE SET
  -- NULL, so the cascade blanks the column microseconds later anyway — the
  -- value was never going to survive.
  --
  -- So the id lives in object_id (plain text, no foreign key) and in detail.
  -- That is what keeps the derived blob prefix computable for a later re-sweep,
  -- which is the whole reason the row exists.
  IF v_deleted > 0 THEN
    INSERT INTO app.audit_log (user_id, actor, action, object_type, object_id, detail)
         VALUES (NULL, p_actor, 'user.hard_delete', 'User', p_id::text,
                 jsonb_build_object('user_id', p_id::text));
  END IF;

  RETURN v_deleted;
END;
$$;
REVOKE ALL ON FUNCTION app.hard_delete_user(app.ulid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.hard_delete_user(app.ulid, text) TO mailroom_app;
ALTER FUNCTION app.hard_delete_user(app.ulid, text) OWNER TO mailroom_owner;

-- SORT KEYS FOR Email/query (migration 00089): the RFC 5256 base subject, as
-- one function the query's ORDER BY calls. No index covers it (see 00089).
CREATE FUNCTION app.base_subject_raw(p_subject text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
  SELECT btrim(
    regexp_replace(
      regexp_replace(
        regexp_replace(
          regexp_replace(left(p_subject, 1000), '\s+', ' ', 'g'),
          '^ ?\[fwd: ?(.*)\] ?$', '\1', 'i'),
        '^(?:\s*(?:re|fwd?)\s*(?:\[[^\]]*\])?\s*:|\s*\[[^\]]*\]\s*(?=\S))*', '', 'i'),
      '(?:\s*\(fwd\))*\s*$', '', 'i'))
$$;

CREATE FUNCTION app.base_subject(p_subject text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
  SELECT lower(app.base_subject_raw(p_subject))
$$;

REVOKE ALL ON FUNCTION app.base_subject_raw(text), app.base_subject(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app.base_subject_raw(text), app.base_subject(text) TO mailroom_app, mailroom_admin;

-- Junk evidence (ADR-064, migration 00114).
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

-- Junk feedback through learning folders (migration 00119, #414): the folder a
-- message is copied into on Mark as junk, and the one on Not junk. Both
-- nullable; the option is on only when both are set. An ALTER here because
-- app.mailboxes is created after app.accounts. Columns on an RLS table: the
-- accounts policy already covers them. NOTE: this block sits after the 00117
-- objects; 00118's (Inbox language) schema lines go before it once that merges.
ALTER TABLE app.accounts
  ADD COLUMN learn_junk_mailbox_id app.ulid REFERENCES app.mailboxes(id) ON DELETE SET NULL,
  ADD COLUMN learn_not_junk_mailbox_id app.ulid REFERENCES app.mailboxes(id) ON DELETE SET NULL;

-- Address books (migration 00123, #338, ADR-066): the servers contact sync
-- signs in to, their collections, the cards in them and the user's edits on
-- their way out. After app.contact_details, which gains the card a detail came
-- from.
CREATE TABLE app.address_book_accounts (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
  -- as the user typed it, https only.
  server_url    text NOT NULL CHECK (server_url LIKE 'https://%'),
  username      text NOT NULL,
  credentials_ct  bytea NOT NULL,
  credentials_dek app.ulid NOT NULL,                 -- key scheme, as on accounts
  envelope_ver  smallint NOT NULL DEFAULT 1,
  -- where discovery found the user's address books; '' until it has.
  home_url      text NOT NULL DEFAULT '',
  -- hosts outside server_url's own domain the user agreed to sign in to.
  allowed_hosts text[] NOT NULL DEFAULT '{}',
  state         text NOT NULL DEFAULT 'new'
                CHECK (state IN ('new', 'ok', 'needs_password', 'needs_host', 'error')),
  -- why, in words that never hold a password; for needs_host, the host.
  state_detail  text NOT NULL DEFAULT '',
  checked_at    timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, name)
);
ALTER TABLE app.address_book_accounts ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.address_book_accounts FORCE ROW LEVEL SECURITY;
CREATE POLICY address_book_accounts_isolation ON app.address_book_accounts
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.address_books (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id    app.ulid NOT NULL REFERENCES app.address_book_accounts(id) ON DELETE CASCADE,
  href          text NOT NULL,                       -- the whole URL, host included
  name          text NOT NULL DEFAULT '',
  sync_enabled  boolean NOT NULL DEFAULT false,
  read_only     boolean NOT NULL DEFAULT false,
  sync_token    text NOT NULL DEFAULT '',            -- RFC 6578; '' = list everything
  -- 'paused' waits for the user: too many cards vanished in one pass.
  state         text NOT NULL DEFAULT 'idle' CHECK (state IN ('idle', 'ok', 'paused', 'error')),
  state_detail  text NOT NULL DEFAULT '',
  last_synced_at timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, account_id, href)
);
ALTER TABLE app.address_books ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.address_books FORCE ROW LEVEL SECURITY;
CREATE POLICY address_books_isolation ON app.address_books
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.address_book_cards (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  book_id       app.ulid NOT NULL REFERENCES app.address_books(id) ON DELETE CASCADE,
  -- NULL while the card is not linked: waiting for the user, unreadable, or
  -- deleted on the server.
  contact_id    app.ulid REFERENCES app.contacts(id) ON DELETE SET NULL,
  href          text NOT NULL,
  uid           text NOT NULL DEFAULT '',
  etag          text NOT NULL DEFAULT '',            -- as sent, weak mark and quotes included
  -- the vCard as received, sealed. Never regenerated: an edit changes lines.
  raw_ct        bytea NOT NULL,
  raw_dek       app.ulid NOT NULL,
  envelope_ver  smallint NOT NULL DEFAULT 1,
  -- 'ask': matching needs the user's answer. 'unreadable': kept and shown,
  -- never written back. 'removed': gone from the server, kept for "Put back"
  -- until removed_at is 30 days old. 'group': lists other cards, not a person.
  state         text NOT NULL DEFAULT 'ask' CHECK (state IN ('linked', 'ask', 'unreadable', 'removed', 'group')),
  read_only     boolean NOT NULL DEFAULT false,      -- the reader does not fully understand it
  -- whether the contact was saved before the link, so unlinking can put it back.
  contact_was_saved boolean,
  -- the home contact this link was merged in from, as on contact_addresses.
  merged_from_contact app.ulid REFERENCES app.contacts(id) ON DELETE SET NULL,
  removed_at    timestamptz,
  linked_at     timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  -- the contact it was linked to until removed_at, for putting it back.
  removed_from  app.ulid REFERENCES app.contacts(id) ON DELETE SET NULL,
  -- the UID for comparing, as vcard.MemberKey has it.
  member_key    text NOT NULL GENERATED ALWAYS AS (regexp_replace(lower(btrim(uid)), '^urn:uuid:', '')) STORED,
  UNIQUE (user_id, book_id, href),
  CONSTRAINT address_book_cards_removed CHECK ((state = 'removed') = (removed_at IS NOT NULL)),
  -- one way only: a hard-deleted contact leaves its card 'linked' to nothing.
  CONSTRAINT address_book_cards_linked CHECK (contact_id IS NULL OR state = 'linked')
);
CREATE INDEX address_book_cards_by_contact ON app.address_book_cards (user_id, contact_id)
  WHERE contact_id IS NOT NULL;
CREATE INDEX address_book_cards_by_uid ON app.address_book_cards (user_id, book_id, uid);
CREATE INDEX address_book_cards_by_member_key ON app.address_book_cards (user_id, book_id, member_key)
  WHERE state = 'linked';
ALTER TABLE app.address_book_cards ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.address_book_cards FORCE ROW LEVEL SECURITY;
CREATE POLICY address_book_cards_isolation ON app.address_book_cards
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.contact_intents (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  book_id       app.ulid NOT NULL REFERENCES app.address_books(id) ON DELETE CASCADE,
  card_id       app.ulid REFERENCES app.address_book_cards(id) ON DELETE CASCADE,
  contact_id    app.ulid REFERENCES app.contacts(id) ON DELETE SET NULL,
  op            text NOT NULL CHECK (op IN ('create', 'update', 'delete')),
  -- for each edited field, what it was and what the user made it: a conflict
  -- compares both with what the server has.
  payload       jsonb NOT NULL DEFAULT '{}',
  idempotency_key text NOT NULL,
  state         app.intent_state NOT NULL DEFAULT 'pending',
  attempts      int NOT NULL DEFAULT 0,
  last_error    text,
  dead_reason   text,                                -- shown to the user
  created_at    timestamptz NOT NULL DEFAULT now(),
  claimed_at    timestamptz,                         -- reclaims one a crash left 'inflight'
  applied_at    timestamptz,
  UNIQUE (user_id, idempotency_key),
  CONSTRAINT contact_intents_card CHECK (op = 'create' OR card_id IS NOT NULL)
);
-- the queue of one book, oldest first.
CREATE INDEX contact_intents_open ON app.contact_intents (user_id, book_id, id)
  WHERE state IN ('pending', 'inflight');
ALTER TABLE app.contact_intents ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_intents FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_intents_isolation ON app.contact_intents
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

ALTER TABLE app.contact_details
  ADD COLUMN card_id app.ulid REFERENCES app.address_book_cards(id) ON DELETE SET NULL;
CREATE INDEX contact_details_by_card ON app.contact_details (user_id, card_id)
  WHERE card_id IS NOT NULL;
GRANT SELECT, INSERT, UPDATE, DELETE ON
  app.address_book_accounts, app.address_books, app.address_book_cards, app.contact_intents
TO mailroom_app;

-- CONTACT GROUPS (migration 00128, #342, ADR-071). One group for each name,
-- wherever it is kept. Who is in one is worked out when it is read: from the
-- cards that keep it (places, and the UIDs a group's own card lists) and from
-- those the user put in it in Mailroom. shown is a digest of what clients were
-- last told. made_here: it stays when no address book has it.
CREATE TABLE app.contact_groups (
  id          app.ulid PRIMARY KEY,
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
  name_key    text NOT NULL CHECK (name_key <> ''),
  made_here   boolean NOT NULL DEFAULT false,
  shown       text NOT NULL DEFAULT '',
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, name_key)
);
ALTER TABLE app.contact_groups ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_groups FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_groups_isolation ON app.contact_groups
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.contact_group_places (
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  group_id    app.ulid NOT NULL REFERENCES app.contact_groups(id) ON DELETE CASCADE,
  card_id     app.ulid NOT NULL REFERENCES app.address_book_cards(id) ON DELETE CASCADE,
  by_category boolean NOT NULL,
  PRIMARY KEY (user_id, group_id, card_id)
);
CREATE INDEX contact_group_places_by_card ON app.contact_group_places (user_id, card_id);
ALTER TABLE app.contact_group_places ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_group_places FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_group_places_isolation ON app.contact_group_places
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.contact_group_uids (
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  card_id     app.ulid NOT NULL REFERENCES app.address_book_cards(id) ON DELETE CASCADE,
  uid         text NOT NULL CHECK (octet_length(uid) BETWEEN 1 AND 500),
  PRIMARY KEY (user_id, card_id, uid)
);
ALTER TABLE app.contact_group_uids ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_group_uids FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_group_uids_isolation ON app.contact_group_uids
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.contact_group_members (
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  group_id    app.ulid NOT NULL REFERENCES app.contact_groups(id) ON DELETE CASCADE,
  contact_id  app.ulid NOT NULL REFERENCES app.contacts(id) ON DELETE CASCADE,
  PRIMARY KEY (user_id, group_id, contact_id)
);
CREATE INDEX contact_group_members_by_contact ON app.contact_group_members (user_id, contact_id);
ALTER TABLE app.contact_group_members ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_group_members FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_group_members_isolation ON app.contact_group_members
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

GRANT SELECT, INSERT, UPDATE, DELETE ON
  app.contact_groups, app.contact_group_places, app.contact_group_uids, app.contact_group_members
TO mailroom_app;

-- CONTACT PHOTOS (migration 00129, #343, ADR-072). A small JPEG of our own making,
-- sealed, of a card or of a contact (chosen in Mailroom; no bytes: none is to
-- show). Which one a contact shows is worked out when it is read. is_link: the card
-- only has an address of one. lost: the address book's stands.
CREATE TABLE app.contact_photos (
  id          app.ulid PRIMARY KEY,
  user_id     app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  card_id     app.ulid REFERENCES app.address_book_cards(id) ON DELETE CASCADE,
  contact_id  app.ulid REFERENCES app.contacts(id) ON DELETE CASCADE,
  is_link     boolean NOT NULL DEFAULT false,
  ct          bytea,
  dek         app.ulid,
  lost        boolean NOT NULL DEFAULT false,
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, card_id),
  UNIQUE (user_id, contact_id),
  CONSTRAINT contact_photos_owner CHECK (num_nonnulls(card_id, contact_id) = 1),
  CONSTRAINT contact_photos_sealed CHECK ((ct IS NULL) = (dek IS NULL)),
  CONSTRAINT contact_photos_card CHECK (card_id IS NULL OR is_link = (ct IS NULL) AND NOT lost),
  CONSTRAINT contact_photos_own CHECK (contact_id IS NULL OR NOT is_link)
);
ALTER TABLE app.contact_photos ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.contact_photos FORCE ROW LEVEL SECURITY;
CREATE POLICY contact_photos_isolation ON app.contact_photos
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());
GRANT SELECT, INSERT, UPDATE, DELETE ON app.contact_photos TO mailroom_app;

-- WEBHOOKS (migration 00133, #371, ADR-076). Not JMAP-synced objects, like the API keys
-- they belong to: no change_log row.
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

-- NOTIFICATIONS A PHONE FETCHES (#308, ADR-075 section 1; migration 00135): what waits for a
-- phone that nothing can send to. The last 20 of each class, for at most three days.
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

-- GOOGLE CONTACTS (#344, ADR-081; migration 00136): an address book account can sign in with a
-- mail account's Google sign-in instead of a password. NULL for one with a password, and once
-- the mail account is deleted. contacts: the person was asked for their contacts, so coming
-- back without them is a refusal.
ALTER TABLE app.address_book_accounts
  ADD COLUMN mail_account_id app.ulid REFERENCES app.accounts(id) ON DELETE SET NULL;
CREATE INDEX address_book_accounts_by_mail_account ON app.address_book_accounts (mail_account_id) WHERE mail_account_id IS NOT NULL;
ALTER TABLE app.oauth_flows
  ADD COLUMN contacts boolean NOT NULL DEFAULT false;

-- SCHEDULED BUNDLES (#336, ADR-083; migration 00137): a bundle's mail can wait until a set
-- local time on chosen days. NULL deliver_minute: no schedule. What came in after
-- delivered_through still waits; delivering moves it forward and writes no message row.
-- held_on_arrival: a bundle with a schedule took the message in when it arrived.
ALTER TABLE app.areas
  ADD COLUMN deliver_minute    smallint,
  ADD COLUMN deliver_days      smallint NOT NULL DEFAULT 127,
  ADD COLUMN deliver_timezone  text NOT NULL DEFAULT 'UTC',
  ADD COLUMN delivered_through timestamptz,
  ADD CONSTRAINT areas_delivery CHECK (
    (deliver_minute IS NULL) = (delivered_through IS NULL)
    AND (deliver_minute IS NULL OR (deliver_minute BETWEEN 0 AND 1439 AND presentation = 'bundle'))
    AND deliver_days BETWEEN 1 AND 127);
ALTER TABLE app.messages
  ADD COLUMN held_on_arrival boolean NOT NULL DEFAULT false;

-- DISPOSABLE ADDRESSES (#17, ADR-084; migration 00138): the services a person connected to
-- make them, and the addresses Mailroom made. Not JMAP-synced objects: no change_log row.
CREATE TABLE app.disposable_services (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  -- The mail account its addresses deliver to. Only it may send as one of them.
  account_id    app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  kind          text NOT NULL CHECK (kind IN ('simplelogin', 'addy', 'fastmail', 'migadu')),
  -- Where a self-hosted one is; '' is the hosted one.
  url           text NOT NULL DEFAULT '',
  username      text NOT NULL DEFAULT '',
  mailbox       text NOT NULL DEFAULT '',
  -- The API key, sealed for this row.
  key_ct        bytea NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX disposable_services_by_user ON app.disposable_services (user_id, created_at);
CREATE INDEX disposable_services_by_account ON app.disposable_services (account_id);
ALTER TABLE app.disposable_services ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.disposable_services FORCE ROW LEVEL SECURITY;
CREATE POLICY disposable_services_isolation ON app.disposable_services
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.disposable_addresses (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id    app.ulid NOT NULL REFERENCES app.accounts(id) ON DELETE CASCADE,
  -- NULL: an address of the person's own domain, which no service knows about.
  service_id    app.ulid REFERENCES app.disposable_services(id) ON DELETE CASCADE,
  -- What the service calls it; '' without one.
  service_ref   text NOT NULL DEFAULT '',
  address       citext NOT NULL,
  note          text NOT NULL DEFAULT '' CHECK (char_length(note) <= 100),
  -- New mail to one that is off goes to Trash, whatever the service does with it.
  enabled       boolean NOT NULL DEFAULT true,
  -- The identity made for it, when the service lets the account send as it.
  identity_id   app.ulid REFERENCES app.identities(id) ON DELETE SET NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, address)
);
CREATE INDEX disposable_addresses_by_service ON app.disposable_addresses (service_id) WHERE service_id IS NOT NULL;
CREATE INDEX disposable_addresses_by_account ON app.disposable_addresses (account_id);
CREATE INDEX disposable_addresses_by_identity ON app.disposable_addresses (identity_id) WHERE identity_id IS NOT NULL;
ALTER TABLE app.disposable_addresses ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.disposable_addresses FORCE ROW LEVEL SECURITY;
CREATE POLICY disposable_addresses_isolation ON app.disposable_addresses
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

GRANT SELECT, INSERT, UPDATE, DELETE ON app.disposable_services TO mailroom_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.disposable_addresses TO mailroom_app;

-- CALENDARS (#15, ADR-085; migration 00139): the servers and subscription links a person
-- connected, the calendars there, and a copy of their events. An event is part of its calendar:
-- whatever changes one appends a change_log row for the calendar.
CREATE TABLE app.calendar_accounts (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  -- 'caldav' is a server the person signs in to; 'link' is a subscription, which is read only.
  kind          text NOT NULL CHECK (kind IN ('caldav', 'link')),
  name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
  -- As typed, https only. Of a link, only the host: whoever has the rest can read the calendar.
  server_url    text NOT NULL CHECK (server_url LIKE 'https://%'),
  username      text NOT NULL DEFAULT '',
  -- The password, or the whole link, sealed for this row.
  secret_ct     bytea NOT NULL,
  -- Where the calendars were found; '' for a link.
  home_url      text NOT NULL DEFAULT '',
  -- Hosts outside server_url's own domain that the person agreed to sign in to.
  allowed_hosts text[] NOT NULL DEFAULT '{}',
  state         text NOT NULL DEFAULT 'ok'
                CHECK (state IN ('ok', 'needs_password', 'needs_host', 'error')),
  -- Why, in words that never hold a password or a link; for needs_host, the host.
  state_detail  text NOT NULL DEFAULT '',
  checked_at    timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, name)
);
ALTER TABLE app.calendar_accounts ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.calendar_accounts FORCE ROW LEVEL SECURITY;
CREATE POLICY calendar_accounts_isolation ON app.calendar_accounts
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.calendars (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  account_id    app.ulid NOT NULL REFERENCES app.calendar_accounts(id) ON DELETE CASCADE,
  -- The whole URL, host included; '' for a link's one calendar.
  href          text NOT NULL,
  name          text NOT NULL DEFAULT '',
  color         text NOT NULL DEFAULT '' CHECK (color ~ '^(#[0-9a-f]{6})?$'),
  -- Mailroom keeps a copy of it. Off removes the copy.
  sync_enabled  boolean NOT NULL DEFAULT false,
  -- Its events are drawn. One that isn't still counts as busy.
  shown         boolean NOT NULL DEFAULT true,
  read_only     boolean NOT NULL DEFAULT false,
  -- RFC 6578 for a server; for a link, what the last answer was marked with. '' = read it all.
  sync_token    text NOT NULL DEFAULT '',
  -- Goes up when the copy is removed, so a sync that began before can't add to the next one.
  generation    integer NOT NULL DEFAULT 0,
  state         text NOT NULL DEFAULT 'idle' CHECK (state IN ('idle', 'ok', 'error')),
  state_detail  text NOT NULL DEFAULT '',
  last_synced_at timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, account_id, href)
);
CREATE INDEX calendars_by_account ON app.calendars (account_id);
ALTER TABLE app.calendars ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.calendars FORCE ROW LEVEL SECURITY;
CREATE POLICY calendars_isolation ON app.calendars
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

CREATE TABLE app.calendar_objects (
  id            app.ulid PRIMARY KEY,
  user_id       app.ulid NOT NULL REFERENCES app.users(id) ON DELETE CASCADE,
  calendar_id   app.ulid NOT NULL REFERENCES app.calendars(id) ON DELETE CASCADE,
  -- The whole URL; of an event from a link, a digest of its UID.
  href          text NOT NULL,
  uid           text NOT NULL DEFAULT '',
  etag          text NOT NULL DEFAULT '',            -- as sent, weak mark and quotes included
  -- One event with its changed occurrences, sealed: as received, less any line too long to show.
  -- An edit reads it from the server again.
  raw_ct        bytea NOT NULL,
  -- A calendar can hold tasks and notes as well. They are remembered, to not fetch them again.
  is_event      boolean NOT NULL DEFAULT true,
  -- Nothing in it happens outside of these. No first_at: it can't be read, and is only counted.
  -- No last_at: it repeats without an end.
  first_at      timestamptz,
  last_at       timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, calendar_id, href),
  CHECK (last_at IS NULL OR (first_at IS NOT NULL AND last_at >= first_at))
);
CREATE INDEX calendar_objects_by_calendar ON app.calendar_objects (calendar_id);
CREATE INDEX calendar_objects_by_time ON app.calendar_objects (user_id, first_at, last_at);
CREATE INDEX calendar_objects_by_uid ON app.calendar_objects (user_id, uid);
ALTER TABLE app.calendar_objects ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.calendar_objects FORCE ROW LEVEL SECURITY;
CREATE POLICY calendar_objects_isolation ON app.calendar_objects
  FOR ALL TO mailroom_app
  USING (user_id = app.current_user_id())
  WITH CHECK (user_id = app.current_user_id());

GRANT SELECT, INSERT, UPDATE, DELETE ON app.calendar_accounts TO mailroom_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.calendars TO mailroom_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON app.calendar_objects TO mailroom_app;
