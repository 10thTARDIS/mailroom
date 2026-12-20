#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Which released client-core packages the compatibility suite must keep working
# with, and how to fetch them safely (ADR-060 section 5 step 5: the last released
# package of the previous MINOR, and of the previous MAJOR once one exists, run
# the same suite against the CURRENT server; a failure is a breaking change).
#
#   client-core-previous.sh resolve [CHANGELOG]   print "minor X.Y.Z" / "major X.Y.Z" lines
#   client-core-previous.sh fetch DIR [CHANGELOG] resolve, download and VERIFY into DIR,
#                                                 print "<role> <version> <path>" lines
#   client-core-previous.sh --self-test           the version arithmetic and the integrity
#                                                 check on fixed inputs, no network
#
# How the tree's version line is found: the most recent FINAL heading in
# CHANGELOG.md (`## [X.Y.Z]`, release candidates skipped). Not git tags, because a
# CI checkout is shallow with no tags; not packages/client-core/package.json,
# because it is a placeholder ("2.0.0-dev"). The tree under test is the work AFTER
# that release, so it is read as the next minor line (X.Y+1): the latest release
# with a tarball in X.0..X.Y is "the previous minor" and the latest with a tarball
# in an earlier major is "the previous major". A patch-only tree is merely tested
# against a package one release older than it strictly needs, which is stricter,
# not looser. A minor or major with no tarball published is skipped in favour of
# the one before it, and said so on stderr; no candidate at all prints nothing.
#
# Integrity is fail-closed: the tarball must match the release's .sha512 file
# (sha512-<base64>, as scripts/client-core-pack.sh writes it) or fetch exits 1.
#
# Knobs: CLIENT_CORE_COMPAT_PREVIOUS (handled by client-core-compat.sh: explicit
# specs, or "none"), CLIENT_CORE_RELEASE_BASE (default
# https://github.com/${GITHUB_REPOSITORY:-10thTARDIS/mailroom}/releases/download).
set -eu

# Releases probed per search before giving up (older majors never published a tarball).
MAX_PROBES=5
BASE="${CLIENT_CORE_RELEASE_BASE:-https://github.com/${GITHUB_REPOSITORY:-10thTARDIS/mailroom}/releases/download}"

# final_versions CHANGELOG: every final X.Y.Z heading, newest first.
final_versions() {
  sed -n 's/^## \[\([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\)\].*/\1/p' "$1" \
    | sort -t. -k1,1nr -k2,2nr -k3,3nr -u
}

# has_asset VERSION: does the release publish the tarball and its checksum?
# Overridable for the self-test through FAKE_ASSETS (a space-separated list).
has_asset() {
  if [ -n "${FAKE_ASSETS+x}" ]; then
    case " $FAKE_ASSETS " in *" $1 "*) return 0 ;; *) return 1 ;; esac
  fi
  _f="mailroom-client-core-$1.tgz"
  curl -fsIL --retry 3 --retry-delay 2 -o /dev/null "$BASE/v$1/$_f" \
    && curl -fsIL --retry 3 --retry-delay 2 -o /dev/null "$BASE/v$1/$_f.sha512"
}

# resolve CHANGELOG
resolve() {
  _vs=$(final_versions "$1")
  [ -n "$_vs" ] || { echo "client-core-previous: no final '## [X.Y.Z]' heading in $1" >&2; return 1; }
  _head=$(echo "$_vs" | sed -n 1p)
  _hx=${_head%%.*}; _rest=${_head#*.}; _hy=${_rest%%.*}
  echo "client-core-previous: tree follows release $_head, read as the $_hx.$((_hy + 1)) line" >&2
  _found=""; _tries=0
  for _v in $_vs; do
    _x=${_v%%.*}; _r=${_v#*.}; _y=${_r%%.*}
    [ "$_x" -eq "$_hx" ] && [ "$_y" -le "$_hy" ] || continue
    [ "$_tries" -lt "$MAX_PROBES" ] || { echo "client-core-previous: gave up after $MAX_PROBES releases without a tarball" >&2; break; }
    _tries=$((_tries + 1))
    if has_asset "$_v"; then _found=$_v; break; fi
    echo "client-core-previous: $_v has no client-core tarball asset; trying the release before it" >&2
  done
  if [ -n "$_found" ]; then echo "minor $_found"
  else echo "client-core-previous: no released package of major $_hx to test the previous minor with" >&2; fi
  _found=""; _tries=0
  for _v in $_vs; do
    _x=${_v%%.*}
    [ "$_x" -lt "$_hx" ] || continue
    [ "$_tries" -lt "$MAX_PROBES" ] || { echo "client-core-previous: gave up after $MAX_PROBES releases without a tarball" >&2; break; }
    _tries=$((_tries + 1))
    if has_asset "$_v"; then _found=$_v; break; fi
    echo "client-core-previous: $_v has no client-core tarball asset; trying the release before it" >&2
  done
  if [ -n "$_found" ]; then echo "major $_found"
  else echo "client-core-previous: no released package of an earlier major; the previous-major run does not apply yet" >&2; fi
}

# verify_integrity TARBALL SHA512FILE: exit 1 unless they agree.
verify_integrity() {
  command -v openssl >/dev/null 2>&1 || { echo "client-core-previous: openssl is required to verify a download" >&2; return 1; }
  _want=$(tr -d ' \r\n' < "$2")
  _got="sha512-$(openssl dgst -sha512 -binary "$1" | openssl base64 -A)"
  case "$_want" in sha512-?*) ;; *) echo "client-core-previous: $2 is not a sha512-<base64> integrity string" >&2; return 1 ;; esac
  if [ "$_got" != "$_want" ]; then
    echo "client-core-previous: INTEGRITY MISMATCH for $(basename "$1"): release says $_want, file is $_got" >&2
    return 1
  fi
}

fetch() {
  _dir=$1; mkdir -p "$_dir"
  _lines=$(resolve "$2")
  echo "$_lines" | while read -r _role _ver; do
    [ -n "$_role" ] || continue
    _f="mailroom-client-core-$_ver.tgz"
    curl -fsSL --retry 5 --retry-delay 3 -o "$_dir/$_f" "$BASE/v$_ver/$_f"
    curl -fsSL --retry 5 --retry-delay 3 -o "$_dir/$_f.sha512" "$BASE/v$_ver/$_f.sha512"
    verify_integrity "$_dir/$_f" "$_dir/$_f.sha512" || exit 1
    echo "client-core-previous: verified $_f" >&2
    echo "$_role $_ver $_dir/$_f"
  done
}

self_test() {
  _t=$(mktemp -d); trap 'rm -rf "$_t"' EXIT
  _fail=0
  check() { # name want got
    if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: want [$2] got [$3]"; _fail=1; fi
  }
  cl() { # headings... -> a changelog file
    : > "$_t/cl"; for h in "$@"; do printf '## [%s] - 2026-01-01\n\n' "$h" >> "$_t/cl"; done
    printf '## [Unreleased]\n' | cat - "$_t/cl" > "$_t/cl2"; echo "$_t/cl2"
  }
  r() { resolve "$1" 2>/dev/null | tr '\n' ';'; }

  FAKE_ASSETS="2.0.0 2.0.1"; export FAKE_ASSETS
  check "2.0.1 head -> 2.0.1 (rc and unreleased ignored)" "minor 2.0.1;" "$(r "$(cl 2.0.1 2.0.0 2.0.0-rc.1 1.108.0)")"
  FAKE_ASSETS="2.0.0 2.0.1 2.1.0 2.1.3"
  check "2.1.x -> latest of 2.1" "minor 2.1.3;" "$(r "$(cl 2.1.3 2.1.0 2.0.1)")"
  FAKE_ASSETS="1.5.0 1.9.2 2.0.0 2.0.4 3.0.0 3.0.1"
  check "3.0.x -> 3.0.1 and the previous major's last" "minor 3.0.1;major 2.0.4;" "$(r "$(cl 3.0.1 3.0.0 2.0.4 2.0.0 1.9.2)")"
  FAKE_ASSETS="2.0.1"
  check "a minor with no tarball -> the one before" "minor 2.0.1;" "$(r "$(cl 2.2.0 2.1.0 2.0.1)")"
  FAKE_ASSETS="1.9.2"
  check "no tarball anywhere in the major -> none, major still found" "major 1.9.2;" "$(r "$(cl 2.0.1 1.9.2)")"
  FAKE_ASSETS=""
  check "nothing published -> nothing" "" "$(r "$(cl 2.0.1 1.108.0)")"
  check "message names the gap" 1 "$(resolve "$(cl 2.0.1)" 2>&1 >/dev/null | grep -c 'no released package of major 2')"
  check "1.10 sorts above 1.9 (numeric)" "$(printf '1.10.0\n1.9.0')" "$(final_versions "$(cl 1.9.0 1.10.0)")"
  unset FAKE_ASSETS

  # Integrity: a matching digest passes; a flipped byte and a wrong digest are refused.
  printf 'synthetic tarball bytes' > "$_t/p.tgz"
  echo "sha512-$(openssl dgst -sha512 -binary "$_t/p.tgz" | openssl base64 -A)" > "$_t/p.sha512"
  verify_integrity "$_t/p.tgz" "$_t/p.sha512" 2>/dev/null; check "integrity: match passes" 0 $?
  printf 'synthetic tarball bytez' > "$_t/q.tgz"
  _rc=0; verify_integrity "$_t/q.tgz" "$_t/p.sha512" 2>/dev/null || _rc=$?
  check "integrity: altered file refused (negative control)" 1 "$_rc"
  echo "garbage" > "$_t/bad.sha512"; _rc=0; verify_integrity "$_t/p.tgz" "$_t/bad.sha512" 2>/dev/null || _rc=$?
  check "integrity: malformed checksum refused" 1 "$_rc"

  [ "$_fail" -eq 0 ] && echo "self-test passed" || { echo "self-test FAILED"; exit 1; }
}

case "${1:-}" in
  --self-test) self_test ;;
  resolve) resolve "${2:-CHANGELOG.md}" ;;
  fetch) [ -n "${2:-}" ] || { echo "usage: $0 fetch DIR [CHANGELOG]" >&2; exit 2; }; fetch "$2" "${3:-CHANGELOG.md}" ;;
  *) echo "usage: $0 resolve [CHANGELOG] | fetch DIR [CHANGELOG] | --self-test" >&2; exit 2 ;;
esac
