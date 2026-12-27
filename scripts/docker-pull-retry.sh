#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
#
# Pull the images a test script uses, with retries, before the script runs.
#
# WHY THIS EXISTS. The container suites pull their images as a side effect of
# `docker run` and `docker build`, once. When the registry answers 502 for a
# minute, a suite that has not started yet is reported as failed, and looks like a
# real failure in the list of checks.
#
# The names come out of the script itself, so there is no second list to keep up to
# date: defaults like "${MAILROOM_PG_IMAGE:-postgres:18}", assignments like
# AGE_IMAGE="alpine:3.20", and the Dockerfile's FROM lines when the script builds
# the application's image.
#
# It announces every retry, so a registry that is getting worse shows in the log.
# A pull that keeps failing is not an error here: the suite tries again itself, and
# its message says what the image was for. Finding no image at all IS an error,
# because it means that this script no longer understands the one it was given.
#
# Usage: scripts/docker-pull-retry.sh <script> [more...]
#        scripts/docker-pull-retry.sh --list <script> [more...]   print, don't pull
#        scripts/docker-pull-retry.sh --self-test
set -eu
cd "$(dirname "$0")/.."

ATTEMPTS=4
DELAY=${DOCKER_PULL_RETRY_DELAY:-15}

images() {
  all=
  for f in "$@"; do
    [ -r "$f" ] || { echo "docker-pull-retry: cannot read $f" >&2; return 2; }
    set -- "$f"
    if grep -v '^[[:space:]]*#' "$f" | grep -q 'docker build'; then set -- "$@" Dockerfile; fi
    if grep -q 'e2e-chrome-image\.env' "$f"; then set -- "$@" scripts/e2e-chrome-image.env; fi
    found=$(sed -n \
      -e '/^[[:space:]]*#/d' \
      -e 's/^FROM \([^ $]*:[^ $]*\).*/\1/p' \
      -e 's/^[[:space:]]*:\{0,1\}.*[A-Z_]*IM\(AGE\|G\)[A-Z_]*:-\([a-z0-9][^}$" ]*:[^}$" ]*\)}.*/\2/p' \
      -e 's/^[[:space:]]*[A-Z_]*IM\(AGE\|G\)="\{0,1\}\([a-z0-9][^}$" ]*:[^}$" ]*\)"\{0,1\}[[:space:]]*$/\2/p' \
      "$@" | grep -v '^mailroom:' || true)
    [ -n "$found" ] || { echo "docker-pull-retry: found no image in $f" >&2; return 2; }
    all="$all
$found"
  done
  echo "$all" | sed '/^$/d' | sort -u
}

pull() {
  n=1
  while ! docker pull -q "$1"; do
    if [ "$n" -ge "$ATTEMPTS" ]; then
      echo "⚠ docker pull $1 failed $ATTEMPTS times. The registry is down, or the image is gone."
      return 0
    fi
    echo "⚠ docker pull $1 failed (attempt $n of $ATTEMPTS); trying again in $((n * DELAY))s"
    sleep $((n * DELAY))
    n=$((n + 1))
  done
  [ "$n" = 1 ] || echo "⚠ docker pull $1 succeeded on attempt $n of $ATTEMPTS"
}

self_test() {
  T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
  mkdir "$T/bin"
  # A docker that fails as often as $T/fail says, and counts.
  cat > "$T/bin/docker" <<EOF
#!/bin/sh
echo "\$*" >> "$T/calls"
left=\$(cat "$T/fail"); [ "\$left" -gt 0 ] || exit 0
echo \$((left - 1)) > "$T/fail"; exit 1
EOF
  chmod +x "$T/bin/docker"
  cat > "$T/suite.sh" <<'EOF'
# X_IMAGE="${COMMENTED_IMAGE:-comment:1}"
PG_IMAGE="${MAILROOM_PG_IMAGE:-postgres:18}"
  CONTROL_IMG="alpine:3.20"
IMAGE="${MAILROOM_IMAGE:-mailroom:ci}"
EOF
  bad=0
  check() { if [ "$2" = "$3" ]; then echo "ok: $1"; else echo "NOT OK: $1: got '$2', want '$3'"; bad=1; fi; }
  check "names" "$(images "$T/suite.sh" | tr '\n' ' ')" "alpine:3.20 postgres:18 "
  run() { echo "$1" > "$T/fail"; : > "$T/calls"; PATH="$T/bin:$PATH" DELAY=0 pull some:1 > "$T/out"; wc -l < "$T/calls" | tr -d ' '; }
  check "a good pull is one try" "$(run 0)" 1
  check "and says nothing" "$(cat "$T/out")" ""
  check "two failures, then it works" "$(run 2)" 3
  check "and says so" "$(grep -c 'attempt 3 of' "$T/out")" 1
  check "it gives up" "$(run 99)" "$ATTEMPTS"
  echo 'echo nothing' > "$T/none.sh"
  if images "$T/none.sh" >/dev/null 2>&1; then got=accepted; else got=refused; fi
  check "a script with no image" "$got" refused
  # Every suite that CI hands to this script must still be understood.
  for f in $(sed -n 's/.*docker-pull-retry\.sh \([A-Za-z][A-Za-z0-9\/.-]*\)$/\1/p' .github/workflows/*.yml | sort -u); do
    if images "$f" >/dev/null; then got=yes; else got=no; fi
    check "$f" "$got" yes
  done
  return "$bad"
}

case "${1:-}" in
  "") echo "usage: $0 [--list] <script> [...]" >&2; exit 2 ;;
  --self-test) self_test; exit ;;
  --list) shift; images "$@"; exit ;;
esac
list=$(images "$@")
for i in $list; do pull "$i"; done
