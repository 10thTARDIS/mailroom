#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Live CardDAV verification (#339, ADR-066 section 8).
#
# Runs the `carddavlive`-tagged tests in internal/carddav against a REAL
# Radicale, an implementation that shares no code with ours. Same container-only
# shape as scripts/sieve-live-test.sh and for the same reason: CI runner jobs may
# themselves be containers with a socket-mounted Docker, so host paths and host
# ports do not resolve from inside one.
#
# With a Postgres beside it, the test in internal/api then goes the whole way of
# an address book: connect, preview, import, sync, disconnect (#340).
#
# `carddav-live-test.sh nextcloud` runs that whole way against a real Nextcloud
# instead (#342): the server most people who host their own have. It is another
# implementation again (sabre/dav), and it stores cards its own way. The calendar tests run
# there too: it answers invitations by itself, which Mailroom has to keep it from (ADR-085).
#
# It FAILS rather than skips when the server is missing (#263, #159).
set -eu

MSYS_NO_PATHCONV=1; export MSYS_NO_PATHCONV

DIR="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
HOSTDIR="$(cd "$DIR" && { pwd -W 2>/dev/null || pwd; })"
GO_IMAGE="${MAILROOM_GO_IMAGE:-golang:1.27}"
RADICALE_IMAGE="${MAILROOM_RADICALE_IMAGE:-ghcr.io/kozea/radicale:3.9.4@sha256:4a257f79ff001850d3b1e94943fc303ef22f24807e2f583289c803ca24c29cff}"

NEXTCLOUD_IMAGE="${MAILROOM_NEXTCLOUD_IMAGE:-nextcloud:32-apache@sha256:cdb59160fc9a7f78d08decb16df8c59515ffbaa9e3f502a6d5a14b3f4c1b9291}"
KIND="${1:-radicale}"
case "$KIND" in radicale|nextcloud) ;; *) echo "usage: $0 [radicale|nextcloud]" >&2; exit 2 ;; esac

command -v docker >/dev/null 2>&1 || { echo "docker is required" >&2; exit 2; }

# A unique suffix: `$$` alone repeats across runner invocations (see
# scripts/clamav-test.sh for the measured collision).
UNIQ="$$-$(od -An -N4 -tu4 < /dev/urandom 2>/dev/null | tr -dc '0-9' || date +%s)"
[ -n "${UNIQ#*-}" ] || UNIQ="$$-$(date +%s)"
NET="mailroom-carddav-$UNIQ"
PG_IMAGE="${MAILROOM_PG_IMAGE:-postgres:18}"
PW="it-$UNIQ"
RADID=""
PGCID=""
GOCID=""
WORK="$(mktemp -d)"

cleanup() {
  [ -n "$GOCID" ] && docker rm -fv "$GOCID" >/dev/null 2>&1
  [ -n "$PGCID" ] && docker rm -fv "$PGCID" >/dev/null 2>&1
  [ -n "$RADID" ] && docker rm -fv "$RADID" >/dev/null 2>&1
  docker network rm "$NET" >/dev/null 2>&1
  rm -rf "$WORK"
  return 0
}
trap cleanup EXIT INT TERM

docker network create "$NET" >/dev/null
mkdir "$WORK/ca"

start_radicale() {

# The server's whole setup, run inside its container: a certificate for its
# name, one user, address books (one it may only read), a calendar and a
# list of tasks.
cat > "$WORK/start.py" <<'PY'
import json, os, subprocess, sys

d = "/tmp/carddav"
root = d + "/data/collection-root/ada"
for name, props in {
    "friends": {"tag": "VADDRESSBOOK", "D:displayname": "Freunde & Familie"},
    "groups": {"tag": "VADDRESSBOOK", "D:displayname": "Groups"},
    "phone": {"tag": "VADDRESSBOOK", "D:displayname": "Phone"},
    "company": {"tag": "VADDRESSBOOK", "D:displayname": "Company"},
    "calendar": {"tag": "VCALENDAR", "D:displayname": "Calendar", "ICAL:calendar-color": "#ff8800ff",
                 "C:supported-calendar-component-set": "VEVENT,VTODO"},
    "tasks": {"tag": "VCALENDAR", "D:displayname": "Tasks", "C:supported-calendar-component-set": "VTODO"},
}.items():
    os.makedirs(f"{root}/{name}")
    with open(f"{root}/{name}/.Radicale.props", "w") as f:
        json.dump(props, f)
files = {
    "users": "ada:right-password\n",
    "rights": "[root]\nuser: .+\ncollection:\npermissions: R\n\n"
              "[company]\nuser: ada\ncollection: ada/company\npermissions: r\n\n"
              "[principal]\nuser: .+\ncollection: {user}\npermissions: RW\n\n"
              "[own]\nuser: .+\ncollection: {user}/[^/]+\npermissions: rw\n",
    "config": f"[server]\nhosts = 0.0.0.0:5232\nssl = True\ncertificate = {d}/cert.pem\nkey = {d}/key.pem\n"
              f"[auth]\ntype = htpasswd\nhtpasswd_filename = {d}/users\nhtpasswd_encryption = plain\n"
              f"[rights]\ntype = from_file\nfile = {d}/rights\n"
              f"[storage]\nfilesystem_folder = {d}/data\n",
}
for name, text in files.items():
    with open(f"{d}/{name}", "w") as f:
        f.write(text)
subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=radicale",
                "-addext", "subjectAltName=DNS:radicale", "-keyout", d + "/key.pem", "-out", d + "/cert.pem"],
               check=True, stderr=subprocess.DEVNULL)
os.execv(sys.executable, [sys.executable, "/app/bin/radicale", "--config", d + "/config"])
PY
chmod 644 "$WORK/start.py"

echo "starting $RADICALE_IMAGE..."
RADID=$(docker create --network "$NET" --network-alias radicale --entrypoint /app/bin/python \
  "$RADICALE_IMAGE" /start.py)
docker cp "$WORK/start.py" "$RADID:/start.py"
docker start "$RADID" >/dev/null

ready=0
i=0
while [ "$i" -lt 30 ]; do
  if docker exec "$RADID" /app/bin/python -c \
      'import socket; socket.create_connection(("127.0.0.1", 5232), 2)' 2>/dev/null; then
    ready=1
    break
  fi
  i=$((i + 1))
  sleep 1
done
[ "$ready" -eq 1 ] || { echo "radicale never listened" >&2; docker logs "$RADID" 2>&1 | tail -20 >&2; exit 1; }
docker cp "$RADID:/tmp/carddav/cert.pem" "$WORK/ca/cert.pem"
SERVER=radicale:5232 HOME_PATH=/ada/ PASSWORD=right-password RUN='^TestLive' PKGS="./internal/carddav/ ./internal/calendar/ ./internal/api/"
}

# Nextcloud with SQLite, its own Apache with a certificate for its name, and one
# more address book for ada, who is the admin.
start_nextcloud() {
PASSWORD="right-$UNIQ-password"
echo "starting $NEXTCLOUD_IMAGE..."
RADID=$(docker run -d --network "$NET" --network-alias nextcloud -e SQLITE_DATABASE=nc \
  -e NEXTCLOUD_ADMIN_USER=ada -e NEXTCLOUD_ADMIN_PASSWORD="$PASSWORD" -e NEXTCLOUD_TRUSTED_DOMAINS=nextcloud "$NEXTCLOUD_IMAGE")
i=0
# Apache starts only when the installation is done.
until docker exec "$RADID" curl -fs http://localhost/status.php 2>/dev/null | grep -q '"installed":true'; do
  i=$((i + 1))
  [ "$i" -gt 120 ] && { echo "nextcloud was not installed" >&2; docker logs "$RADID" 2>&1 | tail -20 >&2; exit 1; }
  sleep 2
done
docker exec "$RADID" sh -ec 'openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=nextcloud \
    -addext subjectAltName=DNS:nextcloud -keyout /etc/ssl/private/ssl-cert-snakeoil.key -out /etc/ssl/certs/ssl-cert-snakeoil.pem 2>/dev/null
  a2enmod -q ssl; a2ensite -q default-ssl; apache2ctl graceful' >/dev/null 2>&1
docker exec -u www-data "$RADID" php occ dav:create-addressbook ada phone >/dev/null
docker exec -u www-data "$RADID" php occ dav:create-addressbook ada groups >/dev/null
docker exec -u www-data "$RADID" php occ dav:create-calendar ada home >/dev/null
# With an address of ada's own the server takes part in invitations.
docker exec -u www-data "$RADID" php occ user:setting ada settings email me@example.net >/dev/null
docker cp "$RADID:/etc/ssl/certs/ssl-cert-snakeoil.pem" "$WORK/ca/cert.pem"
i=0
until docker exec "$RADID" curl -fsk -o /dev/null https://localhost/status.php; do
  i=$((i + 1))
  [ "$i" -gt 30 ] && { echo "nextcloud never answered over TLS" >&2; exit 1; }
  sleep 1
done
SERVER=nextcloud:443 HOME_PATH=/remote.php/dav/addressbooks/users/ada/ RUN='^TestLive(AddressBook|CalendarSync|Writing)' PKGS="./internal/calendar/ ./internal/api/"
}

"start_$KIND"

# The schema is applied by the owner role, as in production; the reasons are in
# scripts/integration-test.sh.
PGCID=$(docker run -d --network "$NET" --network-alias pg -e POSTGRES_PASSWORD="$PW" -e POSTGRES_DB=mailroom "$PG_IMAGE")
i=0
until docker exec "$PGCID" pg_isready -h 127.0.0.1 -U postgres -d mailroom -q; do
  i=$((i + 1))
  [ "$i" -gt 60 ] && { echo "postgres did not start" >&2; exit 1; }
  sleep 1
done
docker exec "$PGCID" psql -v ON_ERROR_STOP=1 -q -U postgres -d mailroom \
  -c "CREATE EXTENSION IF NOT EXISTS citext;" \
  -c "CREATE ROLE mailroom_owner LOGIN PASSWORD '$PW' CREATEROLE;" \
  -c "GRANT ALL ON SCHEMA public TO mailroom_owner;" \
  -c "GRANT ALL ON DATABASE mailroom TO mailroom_owner;"
docker cp "$HOSTDIR/db/schema.sql" "$PGCID:/schema.sql"
docker exec -e PGPASSWORD="$PW" "$PGCID" \
  psql -v ON_ERROR_STOP=1 -q -h 127.0.0.1 -U mailroom_owner -d mailroom -f /schema.sql
docker exec "$PGCID" psql -v ON_ERROR_STOP=1 -q -U postgres -d mailroom \
  -c "ALTER ROLE mailroom_app LOGIN PASSWORD '$PW';" \
  -c "ALTER DATABASE mailroom SET lock_timeout = '30s';"

echo "--- running the live tests"
# SSL_CERT_DIR adds the server's certificate; the system bundle, which is a file,
# is still read, so modules can be fetched.
GOCID=$(docker create --network "$NET" -w /src \
  -v mailroom-gomod:/go/pkg/mod \
  -v mailroom-gobuild:/root/.cache/go-build \
  -e MAILROOM_TEST_CARDDAV_SERVER="$SERVER" \
  -e MAILROOM_TEST_CARDDAV_HOME="$HOME_PATH" \
  -e MAILROOM_TEST_CARDDAV_PASSWORD="$PASSWORD" \
  -e SSL_CERT_DIR=/carddav-ca \
  -e MAILROOM_TEST_SUPER_URL="postgres://postgres:$PW@pg:5432/mailroom?sslmode=disable" \
  -e MAILROOM_TEST_APP_URL="postgres://mailroom_app:$PW@pg:5432/mailroom?sslmode=disable" \
  "$GO_IMAGE" go test -tags integration,carddavlive -count=1 -p 1 -timeout 10m -run "$RUN" -v $PKGS)
docker cp "$HOSTDIR/." "$GOCID:/src"
docker cp "$WORK/ca" "$GOCID:/carddav-ca"
docker start -a "$GOCID" || { docker logs "$RADID" 2>&1 | tail -20 >&2; exit 1; }

echo "carddav live suite passed ($KIND)"
