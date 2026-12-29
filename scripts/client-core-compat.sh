#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# The client-core compatibility test (ADR-060 section 5, the `client-core-compat`
# job): the packed @mailroom/client-core, installed the way an app installs it,
# against the REAL server with a device signed in through the real app sign-in
# flow (ADR-061), under dev-auth.
#
# What it starts, all on one throwaway docker network and all named with a unique
# suffix so cleanup can only ever touch this run's own objects:
#   pg      PostgreSQL 18, the schema applied as the owner (same as integration-test.sh)
#   aux     one Node process: the first-party test client's metadata document over
#           HTTPS, and an SMTPS sink that keeps what it is sent (packages/client-core/
#           compat/support/aux.mjs)
#   srv     the real `mailroom` server, built and run in a golang container, with
#           first-party app sign-in ON and one declared account whose SMTP is aux
#   node    the scenario suite, in the SERVER'S network namespace so that the
#           server's own public URL (http://127.0.0.1:8080, the only http origin the
#           OAuth issuer accepts) is the address the suite uses too
# Then it seeds synthetic mail (mailroom-import of seed/Inbox, plus the folder
# roles an IMAP sync would have created), packs the package, installs the TARBALL
# into packages/client-core/compat (a fresh project, no workspace link) and runs
# the suite.
#
# Everything goes through the Docker API only (docker cp / exec, container-to-
# container networking): no published ports, no bind mounts, no host toolchain, so
# it runs identically on a runner that executes jobs in containers with a mounted
# docker socket.
#
# Knobs (all optional):
#   MAILROOM_GO_IMAGE, MAILROOM_PG_IMAGE, MAILROOM_NODE_IMAGE   images
#   CLIENT_CORE_COMPAT_PREVIOUS   override the derived previous releases, or "none"; see below
#   COMPAT_SEND=0                 skip the send scenario (it says so, loudly)
#   COMPAT_KEEP=1                 leave the containers up on exit, for debugging
set -eu

MSYS_NO_PATHCONV=1; export MSYS_NO_PATHCONV

DIR="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
HOSTDIR="$(cd "$DIR" && { pwd -W 2>/dev/null || pwd; })"
PG_IMAGE="${MAILROOM_PG_IMAGE:-postgres:18}"
GO_IMAGE="${MAILROOM_GO_IMAGE:-golang:1.27}"
NODE_IMAGE="${MAILROOM_NODE_IMAGE:-node:24}"
PW=mailroom-test
COMPAT_SEND="${COMPAT_SEND:-1}"

command -v docker >/dev/null 2>&1 || { echo "docker is required" >&2; exit 2; }

# ---- Previous releases ---------------------------------------------------------
# ADR-060 section 5 step 5: the same suite runs the last released package of the
# previous MINOR (and, once there is one, of the previous MAJOR) against the
# CURRENT server. That is the test of the promise an app on a phone relies on: old
# clients keep working.
#
# The list is DERIVED, so it cannot rot: scripts/client-core-previous.sh reads the
# tree's version line from CHANGELOG.md, finds the latest released package of the
# previous minor (and of the previous major, when one exists), downloads it from
# its release together with its .sha512 and refuses it unless the integrity
# matches. Each is installed in place of the current tarball and the whole suite
# is run again; a failure there is a breaking change, which either gets a new URN
# or is reverted.
#
# NEGATIVE CONTROL (what proves the previous-package run can go red; needs Docker):
# on a scratch branch delete one method of a stable capability from the server,
# e.g. remove the handler for a method the 2.0.1 package calls (the sync or
# label-change method), then run this script. The "--- current package" run is
# expected to fail too if the tree's package calls it; the decisive observation is
# that "--- previous release: mailroom-client-core-2.0.1.tgz" ALSO fails, with the
# method named in the vitest output and the script exiting non-zero. Restore the
# handler and both go green. Without Docker, scripts/client-core-previous.sh
# --self-test only proves the selection and the checksum refusal, not this.
#
# The job log names every run ("--- previous release: ...").
#
# CLIENT_CORE_COMPAT_PREVIOUS overrides the derivation (for testing): npm install
# specs, space separated (a registry spec, a tarball URL or a path), or "none" to
# run the current package only. A blocked download or a mismatched checksum is a
# FAILURE of this script, never a silent fall back to "current only".
PREVIOUS_PACKAGES=""
PREVIOUS_DIR="$(mktemp -d)"
case "${CLIENT_CORE_COMPAT_PREVIOUS:-}" in
  none) echo "previous releases: none (CLIENT_CORE_COMPAT_PREVIOUS=none)" ;;
  "")
    echo "--- previous releases (derived from CHANGELOG.md)"
    _fetched=$(sh "$DIR/scripts/client-core-previous.sh" fetch "$PREVIOUS_DIR" "$DIR/CHANGELOG.md") \
      || { echo "FATAL: could not fetch and verify the previous client-core release(s)" >&2; rm -rf "$PREVIOUS_DIR"; exit 1; }
    while read -r _role _ver _path; do
      [ -n "$_role" ] || continue
      echo "previous release to run (previous $_role): $_ver"
      PREVIOUS_PACKAGES="$PREVIOUS_PACKAGES /work/previous/$(basename "$_path")"
    done <<EOF_FETCHED
$_fetched
EOF_FETCHED
    ;;
  *) PREVIOUS_PACKAGES="$CLIENT_CORE_COMPAT_PREVIOUS"; echo "previous releases (override): $PREVIOUS_PACKAGES" ;;
esac
[ -n "$PREVIOUS_PACKAGES" ] || echo "previous releases: none apply yet; the current package only"

# ⚠ `$$` IS NOT UNIQUE ACROSS CONCURRENT RUNS and cleanup deletes by name: see the
# note in scripts/integration-test.sh (a post-merge run and a PR run overlap on one
# runner by design).
UNIQ="$$-$(od -An -N4 -tu4 < /dev/urandom 2>/dev/null | tr -dc '0-9' || date +%s)"
[ -n "${UNIQ#*-}" ] || UNIQ="$$-$(date +%s)"
NET="mailroom-ccc-$UNIQ"
PG="mailroom-ccc-pg-$UNIQ"
AUX="mailroom-ccc-aux-$UNIQ"
SRV="mailroom-ccc-srv-$UNIQ"
NODEC="mailroom-ccc-node-$UNIQ"
NODEP="mailroom-ccc-nodep-$UNIQ"
TMP="$(mktemp -d)"

cleanup() {
  if [ "${COMPAT_KEEP:-}" = 1 ]; then
    echo "COMPAT_KEEP=1: leaving $NET ($PG $AUX $SRV $NODEC) up; remove them by hand"
    rm -rf "$TMP" "$PREVIOUS_DIR"
    return 0
  fi
  docker rm -fv "$NODEC" "$NODEP" "$SRV" "$AUX" "$PG" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  rm -rf "$TMP" "$PREVIOUS_DIR"
}
# ⚠ INT and TERM are NOT decoration (a canceled CI run sends SIGTERM and a shell
# with only an EXIT trap dies without running it); see scripts/integration-test.sh.
trap cleanup EXIT INT TERM

wait_for() { # label attempts container-to-dump command...
  _label="$1"; _attempts="$2"; _dump="$3"; shift 3
  _i=0
  while [ "$_i" -lt "$_attempts" ]; do
    if "$@" >/dev/null 2>&1; then return 0; fi
    _i=$((_i + 1))
    sleep 1
  done
  echo "FATAL: $_label did not become ready after ${_attempts}s" >&2
  if [ -n "$_dump" ]; then
    docker inspect -f 'status={{.State.Status}} exit={{.State.ExitCode}} oomkilled={{.State.OOMKilled}}' "$_dump" >&2 2>&1 || true
    docker logs --tail 60 "$_dump" >&2 2>&1 || true
  fi
  exit 1
}

sql() { docker exec -i "$PG" psql -v ON_ERROR_STOP=1 -q -U postgres -d mailroom "$@"; }

docker network create "$NET" >/dev/null

# ---- PostgreSQL 18, schema as the owner (the shape integration-test.sh documents) --
echo "--- postgres"
docker run -d --name "$PG" --network "$NET" --network-alias pg \
  -e POSTGRES_PASSWORD="$PW" -e POSTGRES_DB=mailroom "$PG_IMAGE" >/dev/null
wait_for postgres 60 "$PG" docker exec "$PG" pg_isready -h 127.0.0.1 -U postgres -d mailroom -q
sql -c "CREATE EXTENSION IF NOT EXISTS citext;" \
  -c "DO \$\$ BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'mailroom_owner') THEN CREATE ROLE mailroom_owner LOGIN PASSWORD '$PW' CREATEROLE; END IF; END \$\$;" \
  -c "GRANT ALL ON SCHEMA public TO mailroom_owner;" \
  -c "GRANT ALL ON DATABASE mailroom TO mailroom_owner;"
docker cp "$HOSTDIR/db/schema.sql" "$PG:/schema.sql"
docker exec -e PGPASSWORD="$PW" "$PG" psql -v ON_ERROR_STOP=1 -q -h 127.0.0.1 -U mailroom_owner -d mailroom -f /schema.sql
sql -c "ALTER ROLE mailroom_app LOGIN PASSWORD '$PW';" -c "ALTER ROLE mailroom_admin LOGIN PASSWORD '$PW';"

# ---- aux: the test client's metadata document (HTTPS) and the SMTPS sink ----------
# One self-signed certificate names both hosts. The SERVER is told to trust exactly
# that file (SSL_CERT_FILE) and nothing else, which is how it can fetch the
# document and submit mail over TLS without any verification being turned off.
echo "--- aux (metadata document + SMTP sink)"
CLIENT_ID="https://apps.example.test/client.json"
REDIRECT_URI="https://apps.example.test/cb"
docker create --name "$AUX" --network "$NET" \
  --network-alias apps.example.test --network-alias smtp.example.test --network-alias sink \
  -e COMPAT_CLIENT_ID="$CLIENT_ID" -e COMPAT_REDIRECT_URI="$REDIRECT_URI" \
  "$NODE_IMAGE" sh -c 'mkdir -p /cert && openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=apps.example.test" -addext "subjectAltName=DNS:apps.example.test,DNS:smtp.example.test" -keyout /cert/key.pem -out /cert/cert.pem 2>/dev/null && exec node /aux/aux.mjs' >/dev/null
docker cp "$HOSTDIR/packages/client-core/compat/support/." "$AUX:/aux"
docker start "$AUX" >/dev/null
wait_for "aux certificate" 60 "$AUX" docker exec "$AUX" test -s /cert/cert.pem
wait_for "aux sink api" 60 "$AUX" docker exec "$AUX" node -e "fetch('http://127.0.0.1:8025/messages').then(r=>process.exit(r.ok?0:1),()=>process.exit(1))"
mkdir -p "$TMP/cert" "$TMP/cfg"
docker cp "$AUX:/cert/cert.pem" "$TMP/cert/cert.pem"

# ---- the real server --------------------------------------------------------------
# The accounts file declares one mailbox whose SMTP is the sink. Its IMAP host is
# the sink too, on a port nothing listens on: onboarding validates by dialling IMAP,
# and a failure there is not fatal at boot (the row is kept). Sync is switched off
# below, before the seed, because the importer will only file into an account with
# sync disabled (imported mail must never be written back to a server).
cat > "$TMP/cfg/accounts.json" <<JSON
{"accounts":[{"name":"compat","provider_profile":"generic","imap_host":"sink","imap_port":993,
  "smtp_host":"smtp.example.test","smtp_port":465,"username":"compat@example.com","password":"compat-password",
  "identities":["compat@example.com"]}]}
JSON
echo "--- mailroom (building, then starting)"
docker create --name "$SRV" --network "$NET" --network-alias mailroom -w /src \
  -v mailroom-gomod:/go/pkg/mod \
  -v mailroom-gobuild:/root/.cache/go-build \
  -e MAILROOM_DATABASE_URL="postgres://mailroom_app:$PW@pg:5432/mailroom?sslmode=disable" \
  -e MAILROOM_MASTER_KEY_FILE=/cfg/master \
  -e MAILROOM_DEV_AUTH_SUBJECT=compat-operator \
  -e MAILROOM_DEV_AUTH_EMAIL=operator@example.com \
  -e MAILROOM_DEV_AUTH_I_UNDERSTAND=this-instance-has-no-authentication \
  -e MAILROOM_PUBLIC_URL=http://127.0.0.1:8080 \
  -e MAILROOM_APP_CLIENTS="$CLIENT_ID" \
  -e MAILROOM_OAUTH_ALLOW_PRIVATE_CLIENT_HOSTS=1 \
  -e MAILROOM_ALLOW_PRIVATE_ACCOUNT_HOSTS=1 \
  -e MAILROOM_ACCOUNTS_FILE=/cfg/accounts.json \
  -e MAILROOM_BLOB_ROOT=/data/blobs \
  -e MAILROOM_SEARCH_ROOT=/data/search \
  -e MAILROOM_WEB_ROOT=/data/no-web \
  -e MAILROOM_UNDO_SEND_WINDOW=1s \
  -e MAILROOM_LOG_FORMAT=text \
  "$GO_IMAGE" sh -c '
    set -eu
    go build -buildvcs=false -o /out/mailroom ./cmd/mailroom
    go build -buildvcs=false -o /out/mailroom-import ./cmd/mailroom-import
    go build -buildvcs=false -o /out/mailroom-admin ./cmd/mailroom-admin
    mkdir -p /data/blobs /data/search
    # Once per container, not per start: reset_to_seed restarts the server, and a
    # new master key would leave every stored key (and so every body, attachment
    # and send) undecryptable.
    [ -s /cfg/master ] || head -c 32 /dev/urandom | od -An -tx1 | tr -d " \n" > /cfg/master
    exec env SSL_CERT_FILE=/cert/cert.pem /out/mailroom' >/dev/null
docker cp "$HOSTDIR/." "$SRV:/src"
docker cp "$TMP/cfg/." "$SRV:/cfg"
docker cp "$TMP/cert/." "$SRV:/cert"
docker cp "$HOSTDIR/packages/client-core/compat/seed/." "$SRV:/seed"
docker start "$SRV" >/dev/null
wait_for "mailroom /readyz" 600 "$SRV" docker exec "$SRV" curl -sf http://127.0.0.1:8080/readyz

# ---- seed: synthetic mail, folders with roles, the account's sync switched off ---
echo "--- seed"
n=$(sql -tA -c "WITH u AS (UPDATE app.accounts SET sync_enabled = false WHERE name = 'compat' RETURNING 1) SELECT count(*) FROM u")
[ "$n" = 1 ] || { echo "FATAL: expected to find the declared account 'compat' (found $n); server log:" >&2; docker logs --tail 40 "$SRV" >&2; exit 1; }
# The checker for people who publish an app (docs/admin/app-publishing.md) has to accept
# the test client, which is a complete app website.
echo "--- app-client-check"
docker exec -e SSL_CERT_FILE=/cert/cert.pem "$SRV" /out/mailroom-admin app-client-check --allow-private "$CLIENT_ID"
docker exec "$SRV" /out/mailroom-import --subject compat-operator --account compat --quiet /seed/Inbox
# The roles an IMAP sync would have given the folders: the importer files mail into
# "Imported/Inbox" with no role on purpose, and archive, trash, drafts and sent have
# to exist for the client's moves and sends to have somewhere to go.
sql <<'SQL'
UPDATE app.mailboxes SET imap_name = 'INBOX', display_name = 'Inbox', special_use = '\Inbox'
  WHERE imap_name = 'Imported/Inbox';
INSERT INTO app.mailboxes (id, user_id, account_id, imap_name, display_name, special_use)
  SELECT v.id, a.user_id, a.id, v.name, v.name, v.su
  FROM app.accounts a,
       (VALUES ('0000000000000000000000000A', 'Archive', '\Archive'),
               ('0000000000000000000000000B', 'Trash',   '\Trash'),
               ('0000000000000000000000000C', 'Drafts',  '\Drafts'),
               ('0000000000000000000000000D', 'Sent',    '\Sent')) AS v(id, name, su)
  WHERE a.name = 'compat';
SQL
counts=$(sql -tA -c "SELECT count(*) || ' messages, ' || (SELECT count(*) FROM app.mailboxes WHERE special_use IS NOT NULL) || ' role mailboxes' FROM app.messages")
echo "seeded: $counts"
case "$counts" in "8 messages, 5 role mailboxes") ;; *) echo "FATAL: unexpected seed ($counts); want 8 messages, 5 role mailboxes" >&2; exit 1 ;; esac

# ---- snapshot the seeded state: EVERY package starts from it ---------------------
# The scenarios change the mail (archive, label, send, an outage replay), so a second
# package run against the same database starts from the first run's leftovers and
# fails for reasons that are not the package's. The seeded database is copied to a
# template once, and each previous-release run gets a fresh copy of it. A template
# copy keeps tables, rows and grants on objects; database-level grants are not
# copied, so the one this script makes is re-applied.
docker stop "$SRV" >/dev/null
docker exec -i "$PG" psql -v ON_ERROR_STOP=1 -q -U postgres -d postgres -c "CREATE DATABASE mailroom_seed TEMPLATE mailroom"
docker start "$SRV" >/dev/null
wait_for "mailroom /readyz" 600 "$SRV" docker exec "$SRV" curl -sf http://127.0.0.1:8080/readyz
reset_to_seed() {
  docker stop "$SRV" >/dev/null
  docker exec -i "$PG" psql -v ON_ERROR_STOP=1 -q -U postgres -d postgres \
    -c "DROP DATABASE mailroom WITH (FORCE)" \
    -c "CREATE DATABASE mailroom TEMPLATE mailroom_seed" \
    -c "GRANT ALL ON DATABASE mailroom TO mailroom_owner"
  docker start "$SRV" >/dev/null
  wait_for "mailroom /readyz" 600 "$SRV" docker exec "$SRV" curl -sf http://127.0.0.1:8080/readyz
  got=$(sql -tA -c "SELECT count(*) FROM app.messages")
  [ "$got" = 8 ] || { echo "FATAL: reset to the seed gave $got messages, want 8" >&2; exit 1; }
}

# COMPAT_SERVE=1 stops here and leaves the seeded server up, for a run in another
# runtime (packages/client-core/compat/runtimes).
if [ "${COMPAT_SERVE:-}" = 1 ]; then
  COMPAT_KEEP=1
  echo "server: $SRV (its network: --network container:$SRV)"
  echo "helper: COMPAT_ORIGIN=http://127.0.0.1:8080 COMPAT_CLIENT_ID=$CLIENT_ID COMPAT_REDIRECT_URI=$REDIRECT_URI COMPAT_SINK_URL=http://sink:8025"
  exit 0
fi

# ---- the suite --------------------------------------------------------------------
# In the server's network namespace (127.0.0.1:8080 is the server) with the same
# DNS names as everything else. A named volume keeps the npm cache warm.
echo "--- client-core suite ($NODE_IMAGE)"
# The compiler version the workspace is locked to, so the compat build is the release build.
TS_VERSION=$(awk '/"node_modules\/typescript": \{/ {f=1} f && /"version":/ {gsub(/[",]/,"",$2); print $2; exit}' "$HOSTDIR/package-lock.json")
[ -n "$TS_VERSION" ] || { echo "FATAL: no typescript version in package-lock.json" >&2; exit 1; }
docker create --name "$NODEC" --network "container:$SRV" -w /work \
  -v mailroom-ccc-npm:/root/.npm \
  -e COMPAT_ORIGIN=http://127.0.0.1:8080 \
  -e COMPAT_CLIENT_ID="$CLIENT_ID" -e COMPAT_REDIRECT_URI="$REDIRECT_URI" \
  -e COMPAT_SINK_URL=http://sink:8025 -e COMPAT_SEND="$COMPAT_SEND" \
  -e COMPAT_PROBE="${COMPAT_PROBE:-}" \
  -e PREVIOUS_PACKAGES="$PREVIOUS_PACKAGES" -e TS_VERSION="$TS_VERSION" \
  "$NODE_IMAGE" sh -c '
    set -eu
    node --version; npm --version
    # Build the package (compiled JavaScript plus declarations), then pack it
    # exactly as a release would. The build needs the TypeScript compiler, which in
    # the workspace is hoisted to the repository root and is not in this container.
    cd /work/pkg
    npm install --no-save --no-package-lock --no-audit --no-fund "typescript@$TS_VERSION"
    LICENSE_FILE=/work/LICENSE npm run build
    npm pack --pack-destination /work >/dev/null
    TARBALL=$(ls /work/mailroom-client-core-*.tgz)
    echo "packed: $(basename "$TARBALL"), $(tar tzf "$TARBALL" | wc -l) files"
    # The compat project is a fresh one: its own lockfile, no workspace link. The
    # package arrives only as the tarball.
    cd /work/compat
    npm ci --no-audit --no-fund
    npm install --no-save --no-audit --no-fund "$TARBALL"
    status=0
    # The suite is told which package it is testing (compat/scenarios/env.ts): on
    # "current" a missing export fails the run; only "previous" may skip, by name.
    echo "--- current package: $(basename "$TARBALL")"
    CLIENT_CORE_COMPAT_KIND=current npx vitest run || status=$?
    exit $status' >/dev/null
docker cp "$HOSTDIR/packages/client-core/." "$NODEC:/work/pkg"
docker cp "$HOSTDIR/LICENSE" "$NODEC:/work/LICENSE"
if ls "$PREVIOUS_DIR"/*.tgz >/dev/null 2>&1; then docker cp "$PREVIOUS_DIR/." "$NODEC:/work/previous"; fi
docker cp "$HOSTDIR/packages/client-core/compat/." "$NODEC:/work/compat"
rc=0
docker start -a "$NODEC" || rc=$?
# Previous releases (derived; see the script header), each on a fresh copy of the
# seeded database and in a container of its own.
for spec in $PREVIOUS_PACKAGES; do
  echo "--- previous release: $(basename "$spec") (database reset to the seed)"
  reset_to_seed
  docker rm -fv "$NODEP" >/dev/null 2>&1 || true
  docker create --name "$NODEP" --network "container:$SRV" -w /work \
    -v mailroom-ccc-npm:/root/.npm \
    -e COMPAT_ORIGIN=http://127.0.0.1:8080 \
    -e COMPAT_CLIENT_ID="$CLIENT_ID" -e COMPAT_REDIRECT_URI="$REDIRECT_URI" \
    -e COMPAT_SINK_URL=http://sink:8025 -e COMPAT_SEND="$COMPAT_SEND" \
    -e COMPAT_PROBE="${COMPAT_PROBE:-}" -e SPEC="$spec" \
    "$NODE_IMAGE" sh -c '
      set -eu
      cd /work/compat
      npm ci --no-audit --no-fund
      npm install --no-save --no-audit --no-fund "$SPEC"
      CLIENT_CORE_COMPAT_KIND=previous npx vitest run' >/dev/null
  if ls "$PREVIOUS_DIR"/*.tgz >/dev/null 2>&1; then docker cp "$PREVIOUS_DIR/." "$NODEP:/work/previous"; fi
  docker cp "$HOSTDIR/packages/client-core/compat/." "$NODEP:/work/compat"
  docker start -a "$NODEP" || rc=$?
done
if [ "$rc" -ne 0 ]; then
  echo "--- the suite FAILED (exit $rc); the server's last log lines:" >&2
  docker logs --tail 40 "$SRV" >&2 2>&1 || true
  echo "--- the sink's view:" >&2
  docker exec "$AUX" node -e "fetch('http://127.0.0.1:8025/messages').then(r=>r.text()).then(t=>console.log(t.slice(0,2000)))" >&2 2>&1 || true
  exit "$rc"
fi
echo "client-core compatibility suite passed"
