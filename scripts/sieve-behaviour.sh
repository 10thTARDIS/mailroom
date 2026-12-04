#!/bin/bash
# SPDX-License-Identifier: AGPL-3.0-only
# Runs INSIDE the dovecot/dovecot image (scripts/sieve-live-test.sh copies it
# in). It executes Mailroom's generated out-of-office scripts with Pigeonhole's
# own interpreter, sieve-test, against four messages, and asserts who gets a
# reply (#50).
#
# This is the check the protocol tests cannot make. CHECKSCRIPT only proves a
# script COMPILES; this proves it DOES the right thing on the real
# interpreter: the window guard, the spam headers and the contacts-only list.
# The current window must reply to a contact (the positive control). An expired
# window, a window that has not started yet, a spam-marked message and a
# stranger must not.
set -u
DIR=${1:-/emit}
cd "$DIR" || exit 2

mk() { printf 'From: %s\r\nTo: me@example.com\r\nSubject: hello\r\nMessage-ID: <%s@example.test>\r\n%s\r\nbody\r\n' "$1" "$2" "$3" > "$DIR/$2.eml"; }
mk friend@example.net normal ""
mk friend@example.net spam "X-Spam: Yes"
mk friend@example.net spamstatus "X-Spam-Status: Yes, score=9.1"
mk stranger@example.net stranger ""

expect() { # script message want(REPLY|none)
  out=$(sieve-test -a me@example.com -r me@example.com "$DIR/$1.sieve" "$DIR/$2.eml" 2>&1)
  if printf '%s' "$out" | grep -q "send vacation message"; then got=REPLY; else got=none; fi
  if printf '%s' "$out" | grep -qi "error: .*\(failed to compile\|parse\|unknown\)"; then
    echo "FAIL $1/$2: the interpreter reported an error:"; printf '%s\n' "$out"; return 1
  fi
  if [ "$got" != "$3" ]; then
    echo "FAIL $1/$2: got $got, want $3"; printf '%s\n' "$out"; return 1
  fi
  echo "ok   $1/$2: $got"
}

# --- Server filters (#29, ADR-057): the same interpreter, the filters' own
# scripts. mkm writes a message with extra header lines; run prints what
# sieve-test did.
mkm() { # file from subject extra-header (one line, no line break, or empty)
  extra=""; [ -n "$4" ] && extra="$4"$'\r\n'
  printf 'From: %s\r\nTo: me@example.com\r\nSubject: %s\r\nMessage-ID: <%s@example.test>\r\n%s\r\nbody\r\n' "$2" "$3" "$1" "$extra" > "$DIR/$1.eml"
}
HOSTILE='a"; discard; redirect "x@example.test"; "\\ \*'
mkm fnews a@news.example.com hello ""
mkm fhostile x@example.org "$HOSTILE" ""
mkm flist z@example.org hello "List-Id: <list.example.com>"
mkm fcc z@example.org hello "Cc: team@example.com"
mkm fprio z@example.org hello "X-Priority: 1"
mkm fstar z@example.org 'hello*' ""
mkm fplain z@example.org hello ""
mkm ffriend friend@example.net hello ""
mkm fstranger stranger@example.net hello ""

run() { sieve-test -a me@example.com -r me@example.com "$DIR/$1.sieve" "$DIR/$2.eml" 2>&1; }
# check script message "want1|want2|..." "forbid1|forbid2|..." : every want is a
# substring of sieve-test's output, no forbid is.
check() {
  out=$(run "$1" "$2"); ok=1
  if printf '%s' "$out" | grep -qi "error: .*\(failed to compile\|parse\|unknown\)"; then
    echo "FAIL $1/$2: the interpreter reported an error:"; printf '%s\n' "$out"; return 1
  fi
  OLDIFS=$IFS; IFS='|'
  for w in $3; do [ -n "$w" ] && ! printf '%s' "$out" | grep -qF -- "$w" && { echo "FAIL $1/$2: output lacks '$w'"; ok=0; }; done
  for w in $4; do [ -n "$w" ] && printf '%s' "$out" | grep -qF -- "$w" && { echo "FAIL $1/$2: output has '$w'"; ok=0; }; done
  IFS=$OLDIFS
  if [ "$ok" = 1 ]; then echo "ok   $1/$2"; else printf '%s\n' "$out"; return 1; fi
}

fail=0
[ -f "$DIR/filters.sieve" ] && [ -f "$DIR/both.sieve" ] || { echo "FAIL: the filter scripts were not generated"; exit 1; }
# move + mark read + flag + stop: the later filters never see mail it moved.
check filters fnews "store message in folder: News|\\flagged|\\seen" "Lists|Stars|Odd|discard" || fail=1
# Values that would be commands are only data: the message that carries them is
# matched as text and filed, and nothing is discarded or redirected.
check filters fhostile "store message in folder: Odd" "discard|redirect|News" || fail=1
check filters flist "store message in folder: Lists" "News|Stars" || fail=1
# flag only, mark read only: no move, so the message is kept.
check filters fcc "\\flagged" "\\seen|store message in folder: News|store message in folder: Lists" || fail=1
check filters fprio "\\seen" "\\flagged|store message in folder: News" || fail=1
# ends-with "*" is a literal star: "hello*" matches, "hello" does not.
check filters fstar "store message in folder: Stars" "News|Lists" || fail=1
check filters fplain "" "store message in folder: News|store message in folder: Lists|store message in folder: Stars|store message in folder: Odd|add IMAP flags" || fail=1
# The reply is evaluated BEFORE the filters and the filter's stop cannot silence
# it: mail the filter moved is still answered; a stranger is neither.
check both ffriend "store message in folder: Friends|send vacation message" "" || fail=1
check both fstranger "" "send vacation message|store message in folder: Friends" || fail=1

for f in current expired future; do
  [ -f "$DIR/$f.sieve" ] || { echo "FAIL: $f.sieve was not generated"; exit 1; }
done
expect current normal REPLY || fail=1
expect current spam none || fail=1
expect current spamstatus none || fail=1
expect current stranger none || fail=1
expect expired normal none || fail=1
expect future normal none || fail=1
exit $fail
