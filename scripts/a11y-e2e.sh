#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
# ACCESSIBILITY, PROVEN END TO END AGAINST THE REAL IMAGE (#447, spec §12).
# The automated half of #447; web/ACCESSIBILITY.md is the half it asserts.
#
# WHY IT EXISTS. web/ACCESSIBILITY.md records decisions that are invisible in a
# diff and easy to undo by accident: the desk's list is a `role="grid"` whose
# current row is named by `aria-activedescendant` (never a roving tabIndex,
# because a virtualised row can unmount while it holds focus), a row's name is an
# assembled SENTENCE with unread first, the line is a `role="slider"` whose value
# text states the split rather than the number, there is exactly ONE live region,
# a drawer's disclosure says how much is in it. Not one of those is checkable by a
# linter, and #447's own acceptance list says so: "a linter cannot observe what is
# announced; this can."
#
# AND THE v1.103 HARDENING, END TO END (ADR-056). Two more things are proven
# here in real Chromium against the real server, because jsdom and a fake scanner
# cannot prove them:
#   * THE RISKY-FILE QUESTION. Downloading a program, or a file whose name hides
#     what it is, asks first in an alertdialog with Cancel focused; Cancel and
#     Escape download NOTHING, "Download anyway" does. The same click on an
#     ordinary PDF downloads with no question, and that download IS observed,
#     which is what shows the observer could have seen the others.
#   * THE RE-CHECK ON OPEN, against the shipped clamd image and clamd.conf. A
#     message older than six months whose stored verdict is `clean` at a
#     signature version behind the daemon's has its attachments re-scanned
#     before the download is served: the EICAR string is refused and its verdict
#     becomes `flagged`; a harmless file is served and its version is brought up
#     to date. Three controls say WHY: the same string on mail from last week,
#     and the same string on old mail whose verdict is current, are both served.
#
# WHAT THIS PROVES, end to end, against the thing we SHIP:
#   * the real image, serving the real built client, over real HTTP;
#   * a real Dovecot mailbox with thirteen messages, delivered over IMAP, whose
#     tab verdicts and area resolution are the SERVER's — so the desk under test
#     is a desk with two populated areas, a drawer with a count, an unread row, a
#     read row, a flagged row, an attachment and a two-message thread;
#   * axe-core over FIFTEEN surfaces (including a composer reached by a RELOAD,
#     mailroom#612, the day-one setup wizard,
#     `#/setup` — mailroom#447 follow-up — and the desk in the MULTI-LINE row
#     layout and at the LARGEST text size, mailroom#514) in THREE themes: zero
#     WCAG 2 A/AA violations, with the `passes` denominator printed on every run
#     so an empty result cannot read as a clean one;
#   * `color-contrast-enhanced` (AAA) measured on the same surfaces and gated
#     against scripts/a11y-contrast.allow;
#   * EIGHT STEPS of the desk's core loop, each asserting the computed role, name,
#     value and states of the active row / focused node plus the text of the live
#     region — the inputs to any announcement;
#   * the desk SCROLLED AWAY FROM ITS CURSOR ROW stays where it was put — by the
#     wheel, across a density change and under a sub-pixel row-height wobble —
#     while a cursor that MOVES is still followed (the v1.86.0 pull-back);
#   * the reading pane, after three messages opened one after another, closes
#     back to the list in ONE Escape or one press of its ← (the v1.86.0 walk
#     back through every message opened);
#   * at PHONE WIDTH (375 and 390 px, mobile, touch, 3x) every main view fits.
#     That includes the reading pane holding a real 640 px ESP newsletter,
#     filed in Archive below. The page does not overflow, nothing is off screen
#     or scrolls sideways, the action row's labels are whole, and reading
#     scrolls the document (#798). Chromium only: WebKit was measured by hand;
#   * THREE NEGATIVE CONTROLS in the same run: a glyph-only button losing its
#     name, the live region losing `role`/`aria-live`, and the grid losing
#     `aria-activedescendant`. Each must make its own check go RED, and the run
#     fails if any of them stays green.
#
# WHAT IT DOES NOT PROVE — the full list is in scripts/a11y-check.cjs's header, in
# words, and it is worth reading before quoting this suite as evidence. In short:
# NO SCREEN READER RUNS HERE. No runner in this project is Windows, so NVDA is not
# available; what is read is Chromium's own accessibility tree, which is what a
# screen reader on this platform consumes. Phrasing, verbosity and "announced
# exactly once" are the AT's business and are out of scope, stated rather than
# implied.
#
# ⚠ IT NEEDS node_modules/axe-core/axe.min.js AND FAILS WITHOUT IT. axe is a
# build-time devDependency, exact-pinned in web/package.json; nothing in web/src
# imports it. The repository root is an npm workspace (ADR-060), so the install
# is hoisted to the root node_modules. The CI job runs `setup-node` + `npm ci` BEFORE this
# script (the same shape as the `web` job) and this script `docker cp`s the one
# file into the browser container. Locally:
#
#     docker run --rm -v "$PWD:/repo" -w /repo node:24-alpine npm ci
#     sh scripts/a11y-e2e.sh
#
# A MISSING axe IS A FAILURE, NEVER A SKIP (#263's rule, #159's reason): a lint
# lane that skips when its linter is absent goes green in exactly the situation it
# exists to catch.
#
# ⚠ AND UNLIKE ITS SIBLING SUITES, THIS ONE HAS NOTHING THAT SURVIVES THE
# BROWSER'S ABSENCE. hostile-content-e2e.sh still proves the sanitizer over HTTP
# with no browser at all; here the browser IS the instrument — even the fixture
# stage runs its JMAP calls with the node that ships in that image. So the image
# is checked FIRST, before anything is built, and `MAILROOM_SKIP_BROWSER=1` is
# kept only for symmetry with the siblings: in this lane it means "nothing was
# checked", it exits 0 having proven nothing, and CI never sets it.
#
# Everything is container-to-container: no published ports, no host toolchain
# beyond the one npm-installed file, no bind mounts of source. Same shape as
# scripts/hostile-content-e2e.sh and scripts/tabs-e2e.sh, so it runs identically
# on the CI runner, on Linux, and in Git Bash.
#
# EXIT CODES (one per failure kind, like hostile-content):
#     0  CLEAN
#     1  the run failed and said why on a named line
#     2  ERR …                   — the check script threw; fail closed
#     3  axe-core is not installed
#     4  the pinned Chromium image could not be obtained
#     5  NOFIXTURE …             — the mailbox did not produce the desk this lane
#                                  asserts against (an assertion made against an
#                                  empty desk is the #131 shape)
#     6  AXE <rule> on <surface>/<theme>
#     7  NONAME …                — a node's computed name is missing or wrong
#     8  NOLIVE …                — the one live region is not a live region
#     9  NOACTIVE …              — the grid names no current row, or the wrong one
#    10  CONTROLPASSED <which>   — a negative control did not go red
#    11  NOSTEP <step>           — an announcement step's own assertion failed
#    12  CONTRAST <selector>     — an AAA failure the allowlist does not name
#    13  NOTHEME <theme>         — the theme did not take
#    14  NOFIXTURE (browser side)
#    15  UNTOUCHED              — an untouched composer was saved, or a typed one
#                                 was not (mailroom#614)
#    16  SPLIT                  — with something docked, the list split is
#                                 mis-measured or cannot be dragged (mailroom#617)
#    17  SCROLLPULL             — scrolling the desk away from its cursor row was
#                                 undone without the cursor moving, or a moved
#                                 cursor was not followed
#    18  PANECLOSE              — after opening several messages, Escape or the
#                                 pane's close button did not return to the list
#    19  MOVEMENU               — the classic list's "Move to area" menu (name,
#                                 menu roles, Escape returning focus; #708)
#    20  MOVESENDER             — the sender card's "Move all from … to…" confirm
#                                 step (its buttons by role and name; #708)
#    21  SEARCHBOX              — the search box's suggestion combobox or its
#                                 options form (names, focus, fit at 360px; #724)
#    27  FOLDED                 — a folded message's button: its name lacks the
#                                 text it shows (WCAG 2.5.3, #759)
#    24  INVITE                 — the calendar invitation card: region/group
#                                 names, or an aria-pressed that is not the
#                                 server's recorded answer (#725)
#    28  PHONEWIDTH             — at 375/390 px a main view (including the wide
#                                 newsletter in the reading pane) is wider than
#                                 the phone, scrolls sideways, or reading does
#                                 not scroll the document; offenders printed (#798)
#    29  KEYS                   — Settings › Keys and its revoke dialog (#796):
#                                 control names, the dialog's focus trap, the
#                                 confirm button's announced unavailable state,
#                                 the desk's key-expiry banner (#795), or an
#                                 in-run negative control staying green
#    30  CONTACTS               — the contacts page (#816): the list's named
#                                 search and pressed filter toggles, a
#                                 contact's notes and VIP, the merge dialog's
#                                 focus trap, combobox and keyboard choice, or
#                                 an in-run negative control staying green
#    31  APIKEYS                — Settings › API keys (#49): the held send's
#                                 card not built from its own fields, the
#                                 approve/create/token dialogs' names, focus
#                                 and states, the banner's live region, or an
#                                 in-run negative control staying green
#    32  PHONEMENUS             — at 320/390 px, portrait or rotated, a pop-up
#                                 menu (Re-file with two rows selected, Move to
#                                 area, More, the sender card's Move all, the
#                                 search suggestions and options, recipient
#                                 suggestions) is off the screen, cut off,
#                                 not scrollable to its last item, or covered
#                                 (#880; axe cannot see this class of defect)
#    37  WRAP                   — a toolbar wraps onto a second line or runs past its
#                                 edge at 1440/1024/768/390/320 px (composer
#                                 formatting bar and Send row, reading toolbar, desk
#                                 selection toolbar, top bar), or the guard's own
#                                 injected wide control was not reported (#162)
#    38  SETTINGSFIT            — Settings (v1.105 beta 4): not beside the app's
#                                 sidebar (or the phone's header and bottom bar),
#                                 the sidebar not marking it current, no visible
#                                 "Back to mail", the page scrolling sideways, the
#                                 panels spanning under 70% of the page at 1920 px
#                                 and wider (WIDTHUSE), a <details> / aria-expanded
#                                 toggle / control named More, Show, Advanced or
#                                 Expand anywhere in it (NOTHINGHIDDEN), one Escape
#                                 not leaving it on a laptop, or an in-run control
#                                 staying green
#    39  SERVERFILTERS           — Settings › Rules and filters › Server filters
#                                 (#29): a block not named by its account, an
#                                 unnamed control, no header-name field for
#                                 Another header, Move not ticking Stop, the
#                                 generated script off screen, a disclosure, or
#                                 Save with no visible outcome. The lane has no
#                                 ManageSieve server: only the refusal is run.
#    43  DIGEST                 — the digest of a bundle's unread messages (ADR-065
#                                 section 5), in light and dark, at 360 px and at
#                                 desktop width: the dialog, its heading and one
#                                 heading per message out of order, a message
#                                 frame without exactly the reader's sandbox or
#                                 able to read the page or a sibling frame (probed
#                                 from inside each frame), a control without a
#                                 visible label equal to its accessible name, Tab
#                                 leaving the digest or visiting messages out of
#                                 order, j / k, Shift+I, Shift+E or Escape not
#                                 doing their job, one message's remote-content
#                                 choice reaching another, sideways scroll at
#                                 360 px, an axe AA or AAA contrast failure in
#                                 the digest, or an in-run negative control (an
#                                 unsandboxed frame) staying green
#    42  BUNDLE                 — the bundle on the Inbox (ADR-065), in light and
#                                 dark, at 360 px and at desktop width: not one
#                                 row per member, a line inside the bundle, a row
#                                 action without a visible label equal to its
#                                 accessible name or not reachable by Tab, the
#                                 member's messages not shown on open, sideways
#                                 scroll at 360 px, a contrast failure, or an
#                                 in-run negative control staying green
#    41  SMIME                  — the S/MIME notice on an encrypted message
#                                 (#431), in light and dark: wording not exactly
#                                 the app's, missing or repeated, any word or
#                                 mark of verification, smime.p7m not
#                                 downloadable, a contrast failure, or an in-run
#                                 negative control staying green
#    40  LINKWARN               — the link warning page and the reader's note
#                                 (#418): the note missing, repeated or a live
#                                 region; the flagged link's name not its
#                                 visible text; the ordinary link changed; a
#                                 click or Enter not landing on the page; the
#                                 page without one h1 and one main landmark,
#                                 focus not on Back to the message, Escape not
#                                 returning to the message, sideways scroll at
#                                 360 px, a target under the minimum size, or an
#                                 in-run negative control staying green
#    34  RISKY                  — the risky-file question (ADR-056): a risky
#                                 file downloaded without the alertdialog, Cancel
#                                 or Escape downloaded anyway, "Download anyway"
#                                 downloaded nothing, the control PDF asked or
#                                 was not observed, or the dialog is not named,
#                                 focused or fitted as the model says
#    35  RESCAN                 — the re-check on open (ADR-056), against the
#                                 REAL clamd: the stale EICAR was served, the
#                                 harmless file refused, a control refused, or
#                                 the verdicts the run left in the database are
#                                 not the ones the re-scan must write
#    33  COMPOSER               — the compose editor in a real browser (ADR-051):
#                                 a CSP violation while loading a draft or pasting
#                                 HTML, a pasted handler that ran, dangerous
#                                 markup or a remote picture left in a paste, or
#                                 the body not keeping a fixed size and scrolling
#                                 inside itself with Send in view (#83)
#    36  KEYCHANGE              — the key-change prompts (#150, ADR-054) in the
#                                 reader and the composer, for a vouched, an
#                                 ordinary, a stolen-previous-key and the two
#                                 revoked-voucher states: not the exact words, the
#                                 group unnamed, buttons unnamed or out of order,
#                                 a control under the minimum target size, a fixture that did not
#                                 make its state, axe, or an in-run control
#                                 staying green
#
# Usage:  scripts/a11y-e2e.sh
#         MAILROOM_IMAGE=mailroom:test scripts/a11y-e2e.sh
#         A11Y_SHOT_DIR=/tmp/shots scripts/a11y-e2e.sh     # also save API-key screenshots
#         A11Y_SHOT_DIR=/tmp/shots A11Y_SHOTS_ONLY=1 scripts/a11y-e2e.sh   # only the design pictures
#         A11Y_SHOT_DIR=/tmp/shots A11Y_SHOTS_ONLY=1 A11Y_SHOT_SIZES=1920,3840 scripts/a11y-e2e.sh   # only some sizes
#         A11Y_SHOT_ALL=1 ...                           # the design pictures cover all 18 Settings sections, full height
#         A11Y_UNIQ_PREFIX=me- scripts/a11y-e2e.sh      # every docker object this run makes carries the prefix
#         A11Y_SETTINGS_ONLY=1 scripts/a11y-e2e.sh      # only the Settings layout check (exit 38)
#         A11Y_OFFLINE_ONLY=1 scripts/a11y-e2e.sh       # only the offline reading step (exit 11)
#         A11Y_CONTRAST_REPORT=1 scripts/a11y-e2e.sh    # measure AAA, gate nothing
#
# A11Y_CONTRAST_REPORT=1 is how scripts/a11y-contrast.allow is (re)written: it
# prints every `color-contrast-enhanced` failure grouped by class and color pair
# with the worst ratio seen for each, which is the number an entry's floor has to
# sit at or below (CLAUDE.md: build the report before the fix). It marks its own
# final line REPORT-ONLY, so such a run can never be mistaken for a pass and this
# script still exits non-zero. CI never sets it.
set -eu
MSYS_NO_PATHCONV=1; export MSYS_NO_PATHCONV

# ⚠ `$$` IS NOT UNIQUE ACROSS CONCURRENT RUNS, AND CLEANUP REMOVES BY NAME — so a
# fixed (or PID-only) name is one run reaping another's network/containers
# mid-test. MEASURED on 2026-10-15: a post-merge run on main and a PR run overlapped
# on one runner host; the PR's run hit `network with name ... already exists`, its
# cleanup trap then removed the network main's run was using, and main's jobs died
# mid-run. CI's concurrency group cancels only within a REF, so overlap is by
# design. Every Docker object name (and the built image tag) carries $UNIQ so
# cleanup can only ever touch this run's own objects (#502; same idiom as
# scripts/integration-test.sh).
UNIQ="${A11Y_UNIQ_PREFIX:-}$$-$(od -An -N4 -tu4 < /dev/urandom 2>/dev/null | tr -dc '0-9' || date +%s)"
[ -n "${UNIQ#*-}" ] || UNIQ="${A11Y_UNIQ_PREFIX:-}$$-$(date +%s)"

IMAGE="${MAILROOM_IMAGE:-mailroom:a11y-e2e-$UNIQ}"
PG_IMAGE="${PG_IMAGE:-postgres:18}"
DOVECOT_IMAGE="${DOVECOT_IMAGE:-dovecot/dovecot:2.3.21}"
# The same one as in carddav-live-test.sh.
RADICALE_IMAGE="${MAILROOM_RADICALE_IMAGE:-ghcr.io/kozea/radicale:3.9.4@sha256:4a257f79ff001850d3b1e94943fc303ef22f24807e2f583289c803ca24c29cff}"
CURL_IMAGE="${CURL_IMAGE:-curlimages/curl:8.10.1}"
# THE HEADLESS BROWSER IS PINNED BY DIGEST (#254) IN ONE SHARED FILE (#447) —
# scripts/e2e-chrome-image.env, which carries the whole argument. #447 adds a
# POSITIVE reason to the two older suites' negative one: a computed accessible
# name, a computed contrast ratio and an accessibility tree are the BROWSER's
# answers, not ours, so a browser bump can change every number this lane prints
# without a line of Mailroom changing.
. "$(dirname "$0")/e2e-chrome-image.env"

NET="mailroom-a11y-e2e-$UNIQ"
VOL="mailroom-a11y-e2e-key-$UNIQ"
PG="mailroom-a11y-e2e-pg-$UNIQ"
MODEL="mailroom-a11y-e2e-model-$UNIQ"
DAV="mailroom-a11y-e2e-dav-$UNIQ"
DV="mailroom-a11y-e2e-dovecot-$UNIQ"
APP="mailroom-a11y-e2e-app-$UNIQ"
# The crypto process (#796): Settings → Keys has real verbs only when one is
# wired, so this lane runs one, with its own root secret and socket volume.
CR="mailroom-a11y-e2e-crypto-$UNIQ"
PGPVOL="mailroom-a11y-e2e-pgproot-$UNIQ"
SOCKVOL="mailroom-a11y-e2e-sock-$UNIQ"
# A REAL clamd (ADR-056's hardening lane): the SAME pinned image and the SAME
# clamd.conf the shipped deploy/compose.yml runs, so "the old attachment is
# re-checked when opened" is proven against the daemon that ships and not
# against a stand-in that answers whatever the test wants. Its socket is a
# named volume the app mounts read-only, exactly as in the compose file. The
# image carries a signature database baked at build time and this container
# runs no freshclam, so the database version is FIXED for the whole run: the
# lane can seed "one lower than the daemon reports" and know it stays true.
CLAMAV_IMAGE="${CLAMAV_IMAGE:-clamav/clamav:1.5.4@sha256:bda39705e291105049c3936e2803ac90b955172af8030f94f05dce1252df6c6d}"
CL="mailroom-a11y-e2e-clamd-$UNIQ"
CLAMVOL="mailroom-a11y-e2e-clamsock-$UNIQ"

TESTUSER="reader@example.com"
TESTPASS="reader-mailbox-password"

cd "$(dirname "$0")/.."
# The HOST-side path of the checkout, in the form the docker CLI needs. `pwd -W`
# gives Git Bash the Windows form; MSYS_NO_PATHCONV (set above, and required so
# container-side paths are not rewritten) means a bare MSYS path would reach
# docker unconverted.
REPO_HOST="$(pwd -W 2>/dev/null || pwd)"
WORK="$(pwd)/.a11y-e2e-tmp.$UNIQ"
mkdir -p "$WORK"
WORK_HOST="$(cd "$WORK" && { pwd -W 2>/dev/null || pwd; })"

cleanup() {
  echo "--- cleaning up"
  docker rm -fv "$APP" "$CR" "$CL" "$DV" "$PG" "$MODEL" "$DAV" >/dev/null 2>&1 || true
  docker volume rm -f "$VOL" "$PGPVOL" "$SOCKVOL" "$CLAMVOL" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  # Only an image THIS run built (uniquely tagged); a MAILROOM_IMAGE override is the caller's.
  if [ -z "${MAILROOM_IMAGE:-}" ]; then docker rmi "$IMAGE" >/dev/null 2>&1 || true; fi
  rm -rf "$WORK"
}
# ⚠ INT and TERM are NOT decoration: a CI cancellation sends SIGTERM, and a shell
# with only an EXIT trap dies WITHOUT running it. Measured in an alpine container
# — `trap cleanup EXIT` left the marker unwritten on SIGTERM, while
# `trap cleanup EXIT INT TERM` wrote it. That is how canceled runs leaked
# long-lived side containers into the runners (mailroom#346); three were found
# aged 7h, 8h and 11h. cleanup is idempotent, so the EXIT trap firing again after
# the TERM trap is harmless.
trap cleanup EXIT INT TERM
cleanup >/dev/null 2>&1 || true
mkdir -p "$WORK"

# wait_for retries a readiness command until it succeeds. If it never does, it
# FAILS THE SCRIPT LOUDLY and dumps the container's log and final state — the
# v1.0.0 lesson: diagnose at the point of failure, not three commands downstream,
# where it surfaces as something unrelated.
#   $1 label, $2 attempts (~seconds), $3 container to dump ("" none), $4.. command
wait_for() {
  _label="$1"; _attempts="$2"; _dump="$3"; shift 3
  _i=0
  while [ "$_i" -lt "$_attempts" ]; do
    if "$@" >/dev/null 2>&1; then return 0; fi
    _i=$((_i + 1))
    sleep 1
  done
  echo "FATAL: $_label did not become ready after ${_attempts}s" >&2
  if [ -n "$_dump" ]; then
    echo "--- docker inspect $_dump ---" >&2
    docker inspect -f 'status={{.State.Status}} exit={{.State.ExitCode}} oomkilled={{.State.OOMKilled}} error={{.State.Error}}' \
      "$_dump" >&2 2>&1 || true
    echo "--- docker logs $_dump (last 50) ---" >&2
    docker logs --tail 50 "$_dump" >&2 2>&1 || true
  fi
  exit 1
}

# ---------------------------------------------------------------------------
# 0. The two instruments, checked BEFORE anything is built.
# ---------------------------------------------------------------------------
#
# Both are hard dependencies of every assertion this lane makes, and a lane whose
# instrument is missing must say so in five seconds rather than after a three
# minute image build and a stack.
AXE_JS="node_modules/axe-core/axe.min.js"
if [ ! -s "$AXE_JS" ]; then
  echo "FAIL  $AXE_JS is missing, so the accessibility LINT cannot run at all." >&2
  echo "      axe-core is an exact-pinned devDependency of web/package.json; install it:" >&2
  echo "        docker run --rm -v \"\$PWD:/repo\" -w /repo node:24-alpine npm ci" >&2
  echo "      (CI does this with setup-node + \`npm ci\` at the root before this script.)" >&2
  echo "      This is a FAILURE and not a skip: a lint lane that skips when its linter" >&2
  echo "      is absent goes green in exactly the situation it exists to catch (#263)." >&2
  exit 3
fi
AXE_VERSION="$(sed -n 's/.*"version": *"\([^"]*\)".*/\1/p' node_modules/axe-core/package.json | head -1)"
echo "--- axe-core $AXE_VERSION ($AXE_JS)"

if ! docker image inspect "$CHROME_IMAGE" >/dev/null 2>&1 \
   && ! docker pull -q "$CHROME_IMAGE" >/dev/null 2>&1; then
  if [ "${MAILROOM_SKIP_BROWSER:-0}" = "1" ]; then
    echo "skip  $CHROME_IMAGE unobtainable, MAILROOM_SKIP_BROWSER=1."
    echo "skip  ⚠ NOTHING WAS CHECKED. Every assertion in this lane is a browser"
    echo "skip    measurement — the accessibility tree, the computed names, the"
    echo "skip    contrast ratios — and even the fixture's JMAP calls run in that"
    echo "skip    image. A green exit here is not evidence of anything. CI never"
    echo "skip    sets this variable."
    exit 0
  fi
  echo "FAIL  $CHROME_IMAGE could not be obtained, so no accessibility assertion" >&2
  echo "      in this lane can run — the browser IS the instrument here, unlike in" >&2
  echo "      hostile-content-e2e.sh, where the sanitizer stage still runs without one." >&2
  echo "      Set MAILROOM_SKIP_BROWSER=1 to skip this deliberately (and prove nothing)." >&2
  exit 4
fi

if [ -z "${MAILROOM_IMAGE:-}" ]; then
  echo "--- building $IMAGE"
  docker build -t "$IMAGE" .
fi

echo "--- network + master key"
docker network create "$NET" >/dev/null
docker volume create "$VOL" >/dev/null
docker run --rm -v "$VOL:/k" "$PG_IMAGE" sh -c \
  'openssl rand -hex 32 | tr -d "\r\n" > /k/master && chmod 644 /k/master' >/dev/null

echo "--- clamd (the shipped image and clamd.conf; loads while the rest starts)"
# Created, given its config, THEN started, as the app is below: clamd reads
# clamd.conf once at start. No network at all (the compose file's
# network_mode: none): it is reached over the socket volume and nothing else.
docker volume create "$CLAMVOL" >/dev/null
CLID=$(docker create --name "$CL" --network none \
  -e CLAMAV_NO_FRESHCLAMD=true -e CLAMAV_NO_MILTERD=true \
  -v "$CLAMVOL:/run/clamav" "$CLAMAV_IMAGE")
docker cp "$REPO_HOST/deploy/clamd.conf" "$CLID:/etc/clamav/clamd.conf" >/dev/null
docker start "$CLID" >/dev/null

echo "--- postgres"
docker run -d --name "$PG" --network "$NET" --network-alias pg \
  -e POSTGRES_PASSWORD=postgres -e POSTGRES_DB=mailroom "$PG_IMAGE" >/dev/null
# -h 127.0.0.1 forces TCP: the postgres image's first-init temp server listens on
# the Unix socket ONLY, so a socket-based check reports "ready" before
# POSTGRES_DB=mailroom exists. TCP comes up only with the real post-init server.
wait_for postgres 60 "$PG" \
  docker exec "$PG" pg_isready -h 127.0.0.1 -U postgres -d mailroom -q

echo "--- roles + migrations"
docker exec "$PG" psql -U postgres -d mailroom -v ON_ERROR_STOP=1 \
  -c "CREATE ROLE mailroom_owner LOGIN PASSWORD 'owner' CREATEROLE;" \
  -c "GRANT ALL ON SCHEMA public TO mailroom_owner;" \
  -c "GRANT ALL ON DATABASE mailroom TO mailroom_owner;" >/dev/null
docker run --rm --network "$NET" --entrypoint /mailroom-migrate \
  -e MAILROOM_MIGRATE_DATABASE_URL="postgres://mailroom_owner:owner@pg:5432/mailroom?sslmode=disable" \
  "$IMAGE" up >/dev/null
docker exec "$PG" psql -U postgres -d mailroom -v ON_ERROR_STOP=1 \
  -c "ALTER ROLE mailroom_app LOGIN PASSWORD 'app';" >/dev/null

echo "--- the crypto process (own-key management, #796)"
# ITS OWN ROOT SECRET IN ITS OWN VOLUME, as in deploy/compose.yml: the app
# container never mounts it. The socket is a named volume both mount; a fresh
# named volume inherits the image's /run/mailroom-crypto (owned by the shared
# `mailroom` user, mode 700), which is what lets the two talk. Without this
# process the capability says keyManagement:false and the Keys page has no
# Make / Revoke / Back up to lint — a surface that cannot appear is not tested.
docker volume create "$PGPVOL" >/dev/null
docker volume create "$SOCKVOL" >/dev/null
docker run --rm -v "$PGPVOL:/p" "$PG_IMAGE" sh -c \
  'openssl rand -hex 32 | tr -d "\r\n" > /p/root && chmod 644 /p/root' >/dev/null
docker run -d --name "$CR" --network "$NET" \
  -v "$PGPVOL:/p:ro" -v "$SOCKVOL:/run/mailroom-crypto" \
  -e MAILROOM_PGP_ROOT_KEY_FILE=/p/root \
  -e MAILROOM_PGP_SOCKET=/run/mailroom-crypto/crypto.sock \
  -e MAILROOM_DATABASE_URL="postgres://mailroom_app:app@pg:5432/mailroom?sslmode=disable" \
  -e MAILROOM_LOG_FORMAT=text \
  --entrypoint /mailroom-crypto "$IMAGE" >/dev/null
wait_for "mailroom-crypto" 60 "$CR" docker exec "$CR" /mailroom-crypto -healthcheck

echo "--- dovecot (implicit TLS, self-signed)"
# A self-signed cert for the alias "dovecot", generated INSIDE a throwaway
# container and copied OUT with `docker cp` — a bind mount of a host path does not
# resolve when the CI job is itself a container with a socket-mounted Docker (the
# -v source is read by the host daemon, so $WORK mounts an empty ghost dir and the
# certs never reach the job filesystem). Same reasoning, verbatim, as
# scripts/hostile-content-e2e.sh.
CERTGEN=$(docker create "$DOVECOT_IMAGE" sh -c '
  openssl req -x509 -newkey rsa:2048 -nodes -days 2 \
    -keyout /tmp/dovecot.key -out /tmp/dovecot.crt \
    -subj "/CN=dovecot" -addext "subjectAltName=DNS:dovecot,DNS:dav" >/dev/null 2>&1')
docker start -a "$CERTGEN" >/dev/null 2>&1 || true
docker cp "$CERTGEN:/tmp/dovecot.crt" "$WORK_HOST/dovecot.crt"
docker cp "$CERTGEN:/tmp/dovecot.key" "$WORK_HOST/dovecot.key"
docker rm -fv "$CERTGEN" >/dev/null
# A cheap absent/empty guard, NOT the proof: what establishes the trust material
# is the handshake check below, which compares the bytes dovecot serves against
# this exact file.
{ [ -s "$WORK/dovecot.crt" ] && [ -s "$WORK/dovecot.key" ] &&
  grep -q "BEGIN CERTIFICATE" "$WORK/dovecot.crt"; } || {
  echo "FATAL: certgen produced no usable certificate" >&2; exit 1; }

# ⚠ THE SPECIAL-USE FOLDERS BELOW ARE NOT DECORATION, AND THE FIRST RUN WITHOUT
# THEM PROVED IT. Dovecot's default mailbox set is INBOX and nothing else, and on
# that mailbox the desk's ARCHIVE key does nothing at all: core/actions.ts
# archive() looks for a mailbox whose role is "archive", finds none, surfaces
# "This account has no Archive folder, so there is nothing to archive into" and
# returns false — so no row moves, no undo is registered and no toast is raised.
# The archive step of the announcement script sat for twenty seconds waiting for a
# sentence the client was never going to write, while the answer was on screen in
# an error toast the assertion was not reading. (Both halves are fixed: the
# folders are here, and a11y-check.cjs now prints the toast it DID get.)
#
# RFC 6154 SPECIAL-USE is how mailroom learns a folder's role (internal/sync
# MailboxAttrArchive and friends), so declaring them is what makes this fixture a
# mailbox the client's verbs can act on rather than one that merely holds mail.
#
# NOTE the comment lives HERE and not inside the heredoc: this is an UNQUOTED
# heredoc (it interpolates $TESTPASS), so a `backtick` in prose inside it becomes
# a command substitution — which is exactly how this block first failed, with
# `e: command not found` from the word `e` in a sentence.
cat > "$WORK/dovecot.conf" <<EOF
mail_home=/srv/mail/%Lu
mail_location=sdbox:~/Mail
mail_uid=1000
mail_gid=1000

protocols = imap

first_valid_uid = 1000
last_valid_uid = 1000

passdb {
  driver = static
  args = password=$TESTPASS
}

ssl = required
ssl_cert = </etc/dovecot/dovecot.crt
ssl_key = </etc/dovecot/dovecot.key
disable_plaintext_auth = yes

namespace inbox {
  inbox = yes
  separator = /

  mailbox Archive {
    auto = create
    special_use = \Archive
  }
  mailbox Trash {
    auto = create
    special_use = \Trash
  }
  mailbox Sent {
    auto = create
    special_use = \Sent
  }
  mailbox Drafts {
    auto = create
    special_use = \Drafts
  }
  mailbox Junk {
    auto = create
    special_use = \Junk
  }
}

listen = *

log_path=/dev/stdout
info_log_path=/dev/stdout
debug_log_path=/dev/stdout
EOF

DVID=$(docker create --name "$DV" --network "$NET" --network-alias dovecot "$DOVECOT_IMAGE")
docker cp "$WORK_HOST/dovecot.conf" "$DVID:/etc/dovecot/dovecot.conf"
docker cp "$WORK_HOST/dovecot.crt" "$DVID:/etc/dovecot/dovecot.crt"
docker cp "$WORK_HOST/dovecot.key" "$DVID:/etc/dovecot/dovecot.key"
docker start "$DVID" >/dev/null
# doveadm is a precondition for `doveadm save` and NOTHING MORE: it reads the
# config and the mail store directly, so it answers before the master process has
# finished starting and it never opens a socket.
wait_for "dovecot (doveadm, local)" 60 "$DV" \
  docker exec "$DV" doveadm mailbox list -u "$TESTUSER"

# ⚠ THIS is the readiness that matters. The app's job here is to dial 993, verify
# the certificate against the CA bundle we hand it, and sync; `doveadm mailbox
# list` proves none of that. So this is a real handshake from a SEPARATE container
# on this network — the app's exact path — comparing the served certificate
# byte-for-byte against $WORK/dovecot.crt rather than merely observing that a
# handshake happened. A port probe would go green against a server holding any
# certificate at all, and a mismatch there surfaces ten steps later, inside the
# app, dressed up as a rendering result (#432).
dovecot_serves_our_cert() {
  docker run --rm -i --network "$NET" --entrypoint sh "$DOVECOT_IMAGE" -c '
    cat > /tmp/ours.crt
    ours=$(openssl x509 -noout -fingerprint -sha256 -in /tmp/ours.crt 2>/dev/null) || exit 1
    served=$(openssl s_client -connect dovecot:993 </dev/null 2>/dev/null |
             openssl x509 -noout -fingerprint -sha256 2>/dev/null) || exit 1
    [ -n "$ours" ] && [ "$ours" = "$served" ]
  ' < "$WORK/dovecot.crt"
}
wait_for "dovecot TLS on 993 serving OUR certificate" 60 "$DV" dovecot_serves_our_cert

# ---------------------------------------------------------------------------
# The fixture mailbox
# ---------------------------------------------------------------------------
#
# THIRTEEN MESSAGES, CHOSEN SO THE SERVER PUTS THEM WHERE THIS LANE NEEDS THEM.
# The desk is a partition into AREAS fed by category tabs (internal/areas), and
# the tab is decided by internal/tabs from header facts alone — so the fixture has
# to be written against that rule list rather than against a hope:
#
#   * PROMOTIONS needs the promotional LEXICON (internal/kind promotionalSubject:
#     "40% off", "sale", "deal", "save", "clearance", "last chance", "ends
#     today/tonight", "exclusive"). List-Unsubscribe alone is NOT enough and the
#     comment in classify.go says why at length: RFC 8058 one-click means
#     REGULATED BULK SENDER and nothing more, so `bulk_apparatus` files it under
#     Updates. Reading "is bulk" as "is marketing" is the exact mistake that once
#     had promotional leading most of a real mailbox on apparatus alone.
#   * These subjects therefore carry no TRANSACTIONAL word either
#     (order/receipt/invoice/shipping/confirm/statement/…), because
#     `transactional_subject` sits ABOVE the promotional rule: "free shipping" is
#     filed as a dispatch notice, which is correct and not what we want here.
#   * PRIMARY needs NO bulk apparatus at all — no List-Unsubscribe, no List-Id, no
#     Precedence, no Feedback-ID, no recognized ESP — which is the POSITIVE
#     Primary verdict (`no_bulk_markers`), not a fallback.
#   * UPDATES is the transactional lexicon, and it exists here so a third area is
#     populated: the ≥2-areas requirement then does not rest on one rule firing.
#   * NOTHING carries List-Id, which would be Forums by a protocol fact and would
#     take the message out of whichever area we meant.
#
# All of it is VERIFIED over Area/getSummary before the browser starts, and the
# lane FAILS if the verdicts did not land — see the fixture stage below.
mkdir -p "$WORK/mail"

mkmail() {
  # $1 file, $2 From, $3 Subject, $4 extra headers (may be empty), $5 body
  {
    printf 'From: %s\n' "$2"
    printf 'To: Reader <%s>\n' "$TESTUSER"
    printf 'Subject: %s\n' "$3"
    printf 'Message-ID: <%s@example.test>\n' "$1"
    printf 'Date: Tue, 08 Sep 2026 09:00:00 +0000\n'
    printf 'MIME-Version: 1.0\n'
    if [ -n "$4" ]; then printf '%s\n' "$4"; fi
    printf 'Content-Type: text/plain; charset=utf-8\n'
    printf '\n'
    printf '%s\n' "$5"
  } > "$WORK/mail/$1.eml"
}

UNSUB='List-Unsubscribe: <mailto:stop@lists.example.com>
List-Unsubscribe-Post: List-Unsubscribe=One-Click'

# --- Promotions (five) -----------------------------------------------------
mkmail d1 'Shop Deals <deals@shop.example.com>'   '40% off everything this weekend'      "$UNSUB" 'Forty per cent, everything, until Sunday.'
mkmail d2 'Shop Deals <deals@shop.example.com>'   'Our summer sale starts now'           "$UNSUB" 'The summer sale is live.'
mkmail d3 'Market News <news@market.example.com>' 'Last chance: clearance on garden tools' "$UNSUB" 'Everything must go.'
mkmail d4 'Market News <news@market.example.com>' 'Exclusive member deals inside'        "$UNSUB" 'Members only.'
mkmail d5 'Shop Deals <deals@shop.example.com>'   'Save on winter coats, ends tonight'   "$UNSUB" 'Ends at midnight.'

# --- Primary (five, one of them a two-message thread) ----------------------
mkmail p1 'Ada Lovelace <ada@example.com>'   'Lunch on Thursday?' '' 'Are you free at one?'
mkmail p2 'Ada Lovelace <ada@example.com>'   'Re: Lunch on Thursday?' \
  'In-Reply-To: <p1@example.test>
References: <p1@example.test>' 'Actually, half past one is easier.'
mkmail p3 'Grace Hopper <grace@example.com>' 'The garden plan' '' 'I have drawn the beds out.'
mkmail p5 'Ada Lovelace <ada@example.com>'   'Holiday photographs' '' 'The ones from the coast.'

# --- Updates (three) -------------------------------------------------------
mkmail u1 'Utility Billing <billing@utility.example.com>' 'Your invoice is ready'      "$UNSUB" 'Available in your account.'
mkmail u2 'Utility Billing <billing@utility.example.com>' 'Your monthly statement'     "$UNSUB" 'For the period ending last week.'
mkmail u3 'Forum Digest <digest@forum.example.com>'       'Weekly digest of new questions' "$UNSUB" 'Twelve new questions this week.'

# --- Primary, with an attachment (the reading pane, the viewer) ------------
# text/plain is the cheapest thing the attachment VIEWER can actually render
# (ui/attachmentPreviewPolicy.ts PREVIEW_TEXT_TYPES), which is what makes the
# viewer surface reachable at all. A PDF would need bytes; an image would need a
# codec; this needs neither and still exercises the same dialog, focus trap and
# top bar.
cat > "$WORK/mail/p4.eml" <<EOF
From: Alan Turing <alan@example.com>
To: Reader <$TESTUSER>
Subject: Notes from the meeting
Message-ID: <p4@example.test>
Date: Tue, 08 Sep 2026 09:00:00 +0000
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="a11yb"

--a11yb
Content-Type: text/plain; charset=utf-8

The notes are attached.

--a11yb
Content-Type: text/plain; charset=utf-8; name="notes.txt"
Content-Disposition: attachment; filename="notes.txt"

Three things we agreed:
one, two, three.

--a11yb--
EOF

docker cp "$WORK_HOST/mail" "$DV:/tmp/mail" >/dev/null
docker exec "$DV" sh -c "for f in /tmp/mail/*.eml; do doveadm save -u '$TESTUSER' -m INBOX < \"\$f\" || exit 1; done"
DELIVERED=$(ls "$WORK/mail" | wc -l | tr -d ' \r\n')
echo "delivered $DELIVERED messages into $TESTUSER INBOX"

# --- A HELD INLINE IMAGE (#675), filed in ARCHIVE --------------------------
# The withheld chip as a held INLINE image produces it: an HTML body
# referencing a cid: image that the quarantine holds (flagged below, after the
# fixture stage, because the verdict is written to the row sync creates).
# ARCHIVE, NOT INBOX, ON PURPOSE: the desk counts INBOX (deskLiveSQL), and every
# per-area count and row this lane asserts was computed for the thirteen
# messages above. A message off the desk changes none of them; it is opened
# directly by id. Its own directory, so DELIVERED stays the desk's count.
mkdir -p "$WORK/held"
cat > "$WORK/held/held.eml" <<EOF
From: Ada Lovelace <ada@example.com>
To: Reader <$TESTUSER>
Subject: Held inline image
Message-ID: <held-inline@example.test>
Date: Mon, 07 Sep 2026 09:00:00 +0000
MIME-Version: 1.0
Content-Type: multipart/related; boundary="a11yh"

--a11yh
Content-Type: text/html; charset=utf-8

<p>The banner is below.</p><img src="cid:held@example.test" alt="banner">
--a11yh
Content-Type: image/png; name="banner.png"
Content-ID: <held@example.test>
Content-Transfer-Encoding: base64

iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGM4IScHAAK2AQU0pnWqAAAAAElFTkSuQmCC
--a11yh--
EOF
docker cp "$WORK_HOST/held/held.eml" "$DV:/tmp/held.eml" >/dev/null
docker exec "$DV" sh -c "doveadm save -u '$TESTUSER' -m Archive < /tmp/held.eml"
echo "delivered the held-inline message into $TESTUSER Archive"

# --- A FOLLOW-UP THAT IS DUE (#58), filed in SENT --------------------------
# The user's own message to a person, never answered. "No one answered your
# mail" is due seven days after it was sent, and a fixture cannot wait a week,
# so the row is BACKDATED after sync (below, after the fixture stage). SENT,
# NOT INBOX, for the held message's reason: the desk counts INBOX, so nothing
# this lane asserts about the desk's rows moves.
mkdir -p "$WORK/sent"
cat > "$WORK/sent/followup.eml" <<EOF
From: Reader <$TESTUSER>
To: Grace Hopper <grace@example.com>
Subject: Seed order for the spring beds
Message-ID: <followup-sent@example.test>
Date: Tue, 01 Sep 2026 09:00:00 +0000
MIME-Version: 1.0
Content-Type: text/plain; charset=utf-8

Shall I order the seeds this week?
EOF
docker cp "$WORK_HOST/sent/followup.eml" "$DV:/tmp/followup.eml" >/dev/null
docker exec "$DV" sh -c "doveadm save -u '$TESTUSER' -m Sent < /tmp/followup.eml"
echo "delivered the unanswered follow-up message into $TESTUSER Sent"

# --- A CALENDAR INVITATION (#725), filed in ARCHIVE --------------------------
# The invitation card and its Accept / Maybe / Decline group. Archive for the
# held message's reason: off the desk, so no count above changes. Addressed to
# the login address, which the boot reconcile makes a verified identity, so the
# card offers its buttons. The organizer is a reserved name nothing delivers
# to; the step that presses Accept undoes it inside the Undo Send window, so
# nothing is ever submitted to SMTP.
mkdir -p "$WORK/invite"
cat > "$WORK/invite/invite.eml" <<EOF
From: Organiser <organiser@example.org>
To: Reader <$TESTUSER>
Subject: Invitation: Accessibility review
Message-ID: <a11y-invite@example.test>
Date: Mon, 07 Sep 2026 10:00:00 +0000
MIME-Version: 1.0
Content-Type: multipart/alternative; boundary="a11yi"

--a11yi
Content-Type: text/plain; charset=utf-8

You are invited to the accessibility review.
--a11yi
Content-Type: text/calendar; charset=utf-8; method=REQUEST

BEGIN:VCALENDAR
PRODID:-//Example//Fixture//EN
VERSION:2.0
METHOD:REQUEST
BEGIN:VEVENT
UID:a11y-invite-1@example.test
SEQUENCE:0
DTSTAMP:20260907T100000Z
DTSTART:20301015T150000Z
DTEND:20301015T160000Z
SUMMARY:Accessibility review
LOCATION:Room 3
ORGANIZER;CN=Organiser:mailto:organiser@example.org
ATTENDEE;PARTSTAT=NEEDS-ACTION;CN=Reader:mailto:$TESTUSER
END:VEVENT
END:VCALENDAR
--a11yi--
EOF
docker cp "$WORK_HOST/invite/invite.eml" "$DV:/tmp/invite.eml" >/dev/null
docker exec "$DV" sh -c "doveadm save -u '$TESTUSER' -m Archive < /tmp/invite.eml"
echo "delivered the calendar invitation into $TESTUSER Archive"

# --- A MESSAGE WITH A LINK THE SERVER STOPS ON (#418), filed in ARCHIVE -------
# The link warning page and the reader's note. The server above runs with
# MAILROOM_LINK_WARN_SIGNALS=userinfo, so the first link (an address with a user
# name in front of the host) is routed through the warning page and the second,
# ordinary link is left as it was. The link text names no host, so no other
# signal fires. Archive for the held message's reason: off the desk, so no
# count above changes. Every name is a reserved one nothing resolves.
mkdir -p "$WORK/linkwarn"
cat > "$WORK/linkwarn/linkwarn.eml" <<EOF
From: Sender <sender@example.org>
To: Reader <$TESTUSER>
Subject: Link warning fixture: review your sign-in
Message-ID: <a11y-linkwarn@example.test>
Date: Mon, 07 Sep 2026 11:00:00 +0000
MIME-Version: 1.0
Content-Type: multipart/alternative; boundary="a11ylw"

--a11ylw
Content-Type: text/plain; charset=utf-8

Review your account: https://bank.example@evil.example/
Visit the example site: https://example.com/
--a11ylw
Content-Type: text/html; charset=utf-8

<!DOCTYPE html>
<html lang="en"><body>
<p>Please <a href="https://bank.example@evil.example/">Review your account</a> before Friday.</p>
<p>The <a href="https://example.com/">Example website</a> has the details.</p>
</body></html>
--a11ylw--
EOF
docker cp "$WORK_HOST/linkwarn/linkwarn.eml" "$DV:/tmp/linkwarn.eml" >/dev/null
docker exec "$DV" sh -c "doveadm save -u '$TESTUSER' -m Archive < /tmp/linkwarn.eml"
echo "delivered the link warning message into $TESTUSER Archive"

# --- AN S/MIME ENCRYPTED MESSAGE (#431), filed in ARCHIVE ----------------------
# The reader's S/MIME notice. The body is synthetic base64 in one
# application/pkcs7-mime part: Mailroom cannot open it, so the reader shows the
# notice and keeps smime.p7m downloadable. Archive for the held message's reason:
# off the desk, so no count above changes.
mkdir -p "$WORK/smime"
cat > "$WORK/smime/smime.eml" <<EOF
From: Sender <sender@example.org>
To: Reader <$TESTUSER>
Subject: S/MIME fixture: encrypted
Message-ID: <a11y-smime@example.test>
Date: Mon, 07 Sep 2026 11:05:00 +0000
MIME-Version: 1.0
Content-Type: application/pkcs7-mime; smime-type=enveloped-data; name="smime.p7m"
Content-Disposition: attachment; filename="smime.p7m"
Content-Transfer-Encoding: base64

U3ludGhldGljIGZpeHR1cmUgYnl0ZXMsIG5vdCByZWFsIGNpcGhlcnRleHQu
EOF
docker cp "$WORK_HOST/smime/smime.eml" "$DV:/tmp/smime.eml" >/dev/null
docker exec "$DV" sh -c "doveadm save -u '$TESTUSER' -m Archive < /tmp/smime.eml"
echo "delivered the S/MIME message into $TESTUSER Archive"

# --- TWO MESSAGES FROM ONE SENDER, FOR THE BUNDLE ROWS, filed in ARCHIVE ------
# The bundle step (exit 42) makes a bundle holding this sender and brings these
# two messages onto the Inbox through the app's own calls, then puts everything
# back. They are filed in Archive so no desk count above changes before then.
# The digest step (exit 43) reads the same two messages. Each has an HTML part
# with a remote image (so the frame and the per-message remote-content control
# exist) and a List-Unsubscribe header (so Unsubscribe is offered).
mkdir -p "$WORK/bundle"
for n in first second; do
  if [ "$n" = first ]; then day="Mon, 07 Sep 2026 11:10:00 +0000"; else day="Mon, 07 Sep 2026 11:20:00 +0000"; fi
  cat > "$WORK/bundle/bundle-$n.eml" <<BUNDLEEML
From: Bundle Sender <bundle-sender@example.org>
To: Reader <$TESTUSER>
Subject: Bundle fixture: $n
Message-ID: <a11y-bundle-$n@example.test>
Date: $day
List-Unsubscribe: <https://news.example.org/leave/$n>
MIME-Version: 1.0
Content-Type: multipart/alternative; boundary="bundle-bnd-$n"

--bundle-bnd-$n
Content-Type: text/plain; charset=utf-8

Synthetic bundle fixture message ($n).
--bundle-bnd-$n
Content-Type: text/html; charset=utf-8

<html><body><p>Synthetic bundle fixture message ($n).</p><img src="https://images.example.net/$n.png" alt="Fixture picture $n" width="20" height="20"><p>The digest step reads this in a sandboxed frame.</p></body></html>
--bundle-bnd-$n--
BUNDLEEML
  docker cp "$WORK_HOST/bundle/bundle-$n.eml" "$DV:/tmp/bundle-$n.eml" >/dev/null
  docker exec "$DV" sh -c "doveadm save -u '$TESTUSER' -m Archive < /tmp/bundle-$n.eml"
done
echo "delivered the two bundle fixture messages into $TESTUSER Archive"

# --- A THREAD WITH A FOLDED MESSAGE (#759), filed in ARCHIVE -----------------
# The pane folds every READ message that is not the one opened, so the fixture
# below marks the first of these two read and the check opens the second. It
# exists so the folded button is linted ON PURPOSE: until #759 a folded message
# reached the lane only by accident, behind another step's overlay.
# Archive for the held message's reason: off the desk, so no count changes.
mkdir -p "$WORK/fold"
cat > "$WORK/fold/f1.eml" <<EOF
From: Grace Hopper <grace@example.com>
To: Reader <$TESTUSER>
Subject: Compiler notes
Message-ID: <a11y-fold-1@example.test>
Date: Mon, 07 Sep 2026 11:00:00 +0000
MIME-Version: 1.0
Content-Type: text/plain; charset=utf-8

The first draft of the notes is ready for review.
EOF
cat > "$WORK/fold/f2.eml" <<EOF
From: Grace Hopper <grace@example.com>
To: Reader <$TESTUSER>
Subject: Re: Compiler notes
Message-ID: <a11y-fold-2@example.test>
In-Reply-To: <a11y-fold-1@example.test>
References: <a11y-fold-1@example.test>
Date: Mon, 07 Sep 2026 12:00:00 +0000
MIME-Version: 1.0
Content-Type: text/plain; charset=utf-8

And the second section is done too.

Please send your comments by next Friday.
EOF
docker cp "$WORK_HOST/fold" "$DV:/tmp/fold" >/dev/null
docker exec "$DV" sh -c "doveadm save -u '$TESTUSER' -m Archive < /tmp/fold/f1.eml && doveadm save -u '$TESTUSER' -m Archive < /tmp/fold/f2.eml"
echo "delivered the two-message folded thread into $TESTUSER Archive"

# --- A WIDE MARKETING NEWSLETTER (#798), filed in ARCHIVE ---------------------
# The phone-width step's subject. Real bulk mail is not a paragraph: an ESP
# template is a centered FIXED-WIDTH table (600-700 px; this one is 640) inside a
# 100%-wide background table, with a "view online" row, a logo, a 2x hero image
# sized down by attribute, a row of two fixed-width cells, a bulletproof button
# table, a footer with a postal address and a long tracking URL, and a 1x1 open
# pixel. That structure is what a narrow reader has to contain; a hand-written
# <p> would encode the belief under test (CLAUDE.md, fixture realism). The hero
# is a real 1280x640 PNG carried inline (cid:) so an image actually RENDERS at
# its attribute width (remote images are blocked here); the logo and the pixel
# stay remote, as they are in the wild. Archive for the held message's reason:
# off the desk, so no count above changes.
mkdir -p "$WORK/newsletter"
{
cat <<EOF
From: The Grand Theatre <updates@news.theatre.example.com>
To: Reader <$TESTUSER>
Subject: Tickets on sale now for the autumn season at the Grand
Message-ID: <a11y-newsletter@news.theatre.example.com>
Date: Mon, 07 Sep 2026 13:00:00 +0000
MIME-Version: 1.0
List-Unsubscribe: <https://news.theatre.example.com/u/?id=8f3a2c91d7&list=autumn-season-2026>, <mailto:unsubscribe@news.theatre.example.com?subject=unsubscribe>
List-Unsubscribe-Post: List-Unsubscribe=One-Click
Content-Type: multipart/alternative; boundary="a11ynla"

--a11ynla
Content-Type: text/plain; charset=utf-8

The autumn season is on sale now. View online:
https://news.theatre.example.com/view/?id=8f3a2c91d7&utm_source=newsletter&utm_medium=email&utm_campaign=autumn-season-2026

--a11ynla
Content-Type: multipart/related; boundary="a11ynlr"

--a11ynlr
Content-Type: text/html; charset=utf-8

<!DOCTYPE html>
<html lang="en"><head>
<meta http-equiv="Content-Type" content="text/html; charset=UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>The autumn season</title>
<style type="text/css">
body{margin:0;padding:0;-webkit-text-size-adjust:100%}
table,td{border-collapse:collapse;mso-table-lspace:0pt;mso-table-rspace:0pt}
img{border:0;outline:none;text-decoration:none;-ms-interpolation-mode:bicubic}
.btn a{color:#ffffff;text-decoration:none}
</style>
</head>
<body style="margin:0;padding:0;background-color:#e6e6e6;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;">Six productions, one season ticket, and the best seats go first.</div>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" bgcolor="#e6e6e6" style="background-color:#e6e6e6;">
<tr><td align="center" valign="top">
<table role="presentation" width="640" cellpadding="0" cellspacing="0" border="0" style="width:640px;">
<tr><td align="center" style="padding:10px 20px;font-family:Arial,Helvetica,sans-serif;font-size:12px;color:#555555;">If you are having trouble reading this email, <a href="https://news.theatre.example.com/view/?id=8f3a2c91d7" style="color:#555555;">read the online version</a>.</td></tr>
<tr><td align="center" bgcolor="#ffffff" style="padding:20px 0;"><img src="https://news.theatre.example.com/img/logo-640.png" width="300" height="80" alt="The Grand Theatre" style="display:block;width:300px;height:80px;"></td></tr>
<tr><td align="center"><img src="cid:hero-autumn@news.theatre.example.com" width="640" height="320" alt="The autumn season" style="display:block;width:640px;height:320px;"></td></tr>
<tr><td bgcolor="#ffffff" style="padding:30px 40px 10px;font-family:Georgia,serif;font-size:26px;line-height:32px;color:#222222;">Six productions. One season ticket.</td></tr>
<tr><td bgcolor="#ffffff" style="padding:0 40px 20px;font-family:Arial,Helvetica,sans-serif;font-size:16px;line-height:24px;color:#333333;">Season ticket holders choose their seats before single tickets go on sale, and keep them for every production.</td></tr>
<tr><td bgcolor="#ffffff">
<table role="presentation" width="640" cellpadding="0" cellspacing="0" border="0" style="width:640px;"><tr>
<td width="320" valign="top" style="width:320px;padding:0 20px 20px 40px;font-family:Arial,Helvetica,sans-serif;font-size:14px;line-height:20px;color:#333333;"><b>October</b><br>A new production of a classic comedy, eight weeks only.</td>
<td width="320" valign="top" style="width:320px;padding:0 40px 20px 20px;font-family:Arial,Helvetica,sans-serif;font-size:14px;line-height:20px;color:#333333;"><b>November</b><br>The touring musical returns for a strictly limited run.</td>
</tr></table>
</td></tr>
<tr><td align="center" bgcolor="#ffffff" style="padding:10px 40px 40px;">
<table role="presentation" cellpadding="0" cellspacing="0" border="0" class="btn"><tr><td align="center" bgcolor="#b0122b" width="260" height="48" style="width:260px;height:48px;border-radius:4px;font-family:Arial,Helvetica,sans-serif;font-size:16px;font-weight:bold;"><a href="https://news.theatre.example.com/season/?utm_source=newsletter&amp;utm_medium=email&amp;utm_campaign=autumn-season-2026" style="display:inline-block;line-height:48px;width:260px;color:#ffffff;text-decoration:none;">Choose your seats</a></td></tr></table>
</td></tr>
<tr><td align="center" style="padding:20px 40px;font-family:Arial,Helvetica,sans-serif;font-size:11px;line-height:16px;color:#777777;">The Grand Theatre, 1 Example Street, Example City EX1 2MP<br>You are receiving this because you bought tickets from us. <a href="https://news.theatre.example.com/u/?id=8f3a2c91d7&amp;list=autumn-season-2026" style="color:#777777;">Unsubscribe</a> | <a href="https://news.theatre.example.com/preferences/?id=8f3a2c91d7" style="color:#777777;">Update your preferences</a><br>https://news.theatre.example.com/track/click/?u=8f3a2c91d7e04b6aa1c3&amp;id=5e7d0b2f19&amp;e=a7c9d1e3f5</td></tr>
</table>
</td></tr>
</table>
<img src="https://t.news.theatre.example.com/open/8f3a2c91d7e04b6aa1c3.gif" width="1" height="1" alt="" style="display:block;width:1px;height:1px;border:0;">
</body></html>
--a11ynlr
Content-Type: image/png; name="hero-autumn.png"
Content-ID: <hero-autumn@news.theatre.example.com>
Content-Disposition: inline; filename="hero-autumn.png"
Content-Transfer-Encoding: base64

EOF
cat <<'EOF'
iVBORw0KGgoAAAANSUhEUgAABQAAAAKACAIAAABMkUL2AAAO+UlEQVR42u3X6XaIVwCGURdhnmeZ
Bx3pPElISEhISEiIlpaWlpaWlpaWlpaW3q97OD/O+tZ79lr7Cp5/z6qe1YcAAAAg3ioJAAAAMMAA
AABggAEAAMAAAwAAgAEGAAAAAwwAAAAGGAAAAIoHeAwAAADiGWAAAAAMMAAAAMQMcO/qMQAAAIhn
gAEAADDAAAAAYIABAADAAAMAAEDnBngcAAAA4hlgAAAADDAAAAAYYAAAADDAAAAAYIABAACg/gD3
rRkHAACAeAYYAACAVgb4MAAAAMQzwAAAABhgAAAAMMAAAABggAEAAMAAAwAAgAEGAAAAAwwAAACl
A9y/5ggAAADEM8AAAAAYYAAAADDAAAAAYIABAADAAAMAAIABBgAAAAMMAAAA5QM8AQAAAPEMMAAA
AAYYAAAAYgZ4YO0EAAAAxDPAAAAAGGAAAAAwwAAAAGCAAQAAoHMDPAkAAADxDDAAAAAGGAAAAAww
AAAAGGAAAAAwwAAAAFB/gAfXTgIAAEA8AwwAAEArA3wUAAAA4hlgAAAADDAAAAAYYAAAADDAAAAA
YIABAADAAAMAAIABBgAAgNIBHlp3DAAAAOIZYAAAAAwwAAAAGGAAAAAwwAAAAGCAAQAAwAADAACA
AQYAAIDyAZ4CAACAeAYYAAAAAwwAAAAxAzy8bgoAAADiGWAAAAAMMAAAABhgAAAAMMAAAADQuQGe
BgAAgHgGGAAAAAMMAAAABhgAAAAMMAAAABhgAAAAqD/AI+unAQAAIJ4BBgAAoJUBPg4AAADxDDAA
AAAGGAAAAAwwAAAAGGAAAAAwwAAAAGCAAQAAwAADAABA6QCPrj8BAAAA8QwwAAAABhgAAAAMMAAA
ABhgAAAAMMAAAABggAEAAMAAAwAAQPkAzwAAAEA8AwwAAIABBgAAgJgB3r9hBgAAAOIZYAAAAAww
AAAAGGAAAAAwwAAAANC5AZ4FAACAeAYYAAAAAwwAAAAGGAAAAAwwAAAAGGAAAACoP8CvbZgFAACA
eAYYAACAVgb4JAAAAMQzwAAAABhgAAAAMMAAAABggAEAAMAAAwAAgAEGAAAAAwwAAAClA/z6xlMA
AAAQzwADAABggAEAAMAAAwAAgAEGAAAAAwwAAAAGGAAAAAwwAAAAlA/wHAAAAMQzwAAAABhgAAAA
iBngNzbOAQAAQDwDDAAAgAEGAAAAAwwAAAAGGAAAADo3wPMAAAAQzwADAABggAEAAMAAAwAAgAEG
AAAAAwwAAAD1B/jNTfMAAAAQzwADAADQygCfBgAAgHgGGAAAAAMMAAAABhgAAAAMMAAAABhgAAAA
MMAAAABggAEAAKB0gN/adAYAAADiGWAAAAAMMAAAABhgAAAAMMAAAABggAEAAMAAAwAAgAEGAACA
8gFeAAAAgHgGGAAAAAMMAAAAMQP89uYFAAAAiGeAAQAAMMAAAABggAEAAMAAAwAAQOcGeBEAAADi
GWAAAAAMMAAAABhgAAAAMMAAAABggAEAAKD+AB/YvAgAAADxDDAAAACtDPBZAAAAiGeAAQAAMMAA
AABggAEAAMAAAwAAgAEGAAAAAwwAAAAGGAAAAEoH+OCWcwAAABDPAAMAAGCAAQAAwAADAACAAQYA
AAADDAAAAAYYAAAADDAAAACUD/ASAAAAxDPAAAAAGGAAAACIGeB3tiwBAABAPAMMAACAAQYAAAAD
DAAAAAYYAAAAOjfAywAAABDPAAMAAGCAAQAAwAADAACAAQYAAAADDAAAAPUH+N2tywAAABDPAAMA
ANDKAJ8HAACAeAYYAAAAAwwAAAAGGAAAAAwwAAAAGGAAAAAwwAAAAGCAAQAAoHSA39t6AQAAAOIZ
YAAAAAwwAAAAGGAAAAAwwAAAAGCAAQAAwAADAACAAQYAAIDyAV4BAACAeAYYAAAAAwwAAAAxA/z+
thUAAACIZ4ABAAAwwAAAAGCAAQAAwAADAABA5wb4IgAAAMQzwAAAABhgAAAAMMAAAABggAEAAMAA
AwAAQP0B/mDbRQAAAIhngAEAAGhlgD8HAACAeAYYAAAAAwwAAAAGGAAAAAwwAAAAGGAAAAAwwAAA
AGCAAQAAoHSAP9z+BQAAAMQzwAAAABhgAAAAMMAAAABggAEAAMAAAwAAgAEGAAAAAwwAAADlA3wJ
AAAA4hlgAAAADDAAAADEDPBH2y8BAABAPAMMAACAAQYAAAADDAAAAAYYAAAAOjfAlwEAACCeAQYA
AMAAAwAAgAEGAAAAAwwAAAAGGAAAAOoP8Mc7LgMAAEA8AwwAAEArA/wlAAAAxDPAAAAAGGAAAAAw
wAAAAGCAAQAAwAADAACAAQYAAAADDAAAAKUD/MmOrwAAACCeAQYAAMAAAwAAgAEGAAAAAwwAAAAG
GAAAAAwwAAAAGGAAAAAoH+ArAAAAEM8AAwAAYIABAAAgZoA/3XkFAAAA4hlgAAAADDAAAAAYYAAA
ADDAAAAA0LkBvgoAAADxDDAAAAAGGAAAAAwwAAAAGGAAAAAwwAAAAFB/gD/beRUAAADiGWAAAABa
GeCvAQAAIJ4BBgAAwAADAACAAQYAAAADDAAAAAYYAAAADDAAAAAYYAAAACgd4EO7vgEAAIB4BhgA
AAADDAAAAAYYAAAADDAAAAAYYAAAADDAAAAAYIABAACgfICvAQAAQDwDDAAAgAEGAACAmAEe23UN
AAAA4hlgAAAADDAAAAAYYAAAADDAAAAA0LkBvg4AAADxDDAAAAAGGAAAAAwwAAAAGGAAAAAwwAAA
AFB/gMd3XwcAAIB4BhgAAIBWBvhbAAAAiGeAAQAAMMAAAABggAEAAMAAAwAAgAEGAAAAAwwAAAAG
GAAAAEoH+PDu7wAAACCeAQYAAMAAAwAAgAEGAAAAAwwAAAAGGAAAAAwwAAAAGGAAAAAoH+AbAAAA
EM8AAwAAYIABAAAgZoCP7LkBAAAA8QwwAAAABhgAAAAMMAAAABhgAAAA6NwA3wQAAIB4BhgAAAAD
DAAAAAYYAAAADDAAAAAYYAAAAKg/wBN7bgIAAEA8AwwAAEArA/w9AAAAxDPAAAAAGGAAAAAwwAAA
AGCAAQAAwAADAACAAQYAAAADDAAAAKUDPLn3BwAAAIhngAEAADDAAAAAYIABAADAAAMAAIABBgAA
AAMMAAAABhgAAADKB/gWAAAAxDPAAAAAGGAAAACIGeCje28BAABAPAMMAACAAQYAAAADDAAAAAYY
AAAAOjfAtwEAACCeAQYAAMAAAwAAgAEGAAAAAwwAAAAGGAAAAOoP8LF9twEAACCeAQYAAKCVAf4R
AAAA4hlgAAAADDAAAAAYYAAAADDAAAAAYIABAADAAAMAAIABBgAAgNIBntr3EwAAAMQzwAAAABhg
AAAAMMAAAABggAEAAMAAAwAAgAEGAAAAAwwAAADlA3wHAAAA4hlgAAAADDAAAADEDPB0zx0AAACI
Z4ABAAAwwAAAAGCAAQAAwAADAABA5wb4LgAAAMQzwAAAABhgAAAAMMAAAABggAEAAMAAAwAAQP0B
Pt5zFwAAAOIZYAAAAFoZ4J8BAAAgngEGAADAAAMAAIABBgAAAAMMAAAABhgAAAAMMAAAABhgAAAA
KB3gE72/AAAAQDwDDAAAgAEGAAAAAwwAAAAGGAAAAAwwAAAAGGAAAAAwwAAAAFA+wPcAAAAgngEG
AADAAAMAAEDMAM/03gMAAIB4BhgAAAADDAAAAAYYAAAADDAAAAB0boDvAwAAQDwDDAAAgAEGAAAA
AwwAAAAGGAAAAAwwAAAA1B/g2b77AAAAEM8AAwAA0MoA/woAAADxDDAAAAAGGAAAAAwwAAAAGGAA
AAAwwAAAAGCAAQAAwAADAABA6QCf7PsNAAAA4hlgAAAADDAAAAAYYAAAADDAAAAAYIABAADAAAMA
AIABBgAAgPIBfgAAAADxDDAAAAAGGAAAAGIG+FT/AwAAAIhngAEAADDAAAAAYIABAADAAAMAAEDn
BvghAAAAxDPAAAAAGGAAAAAwwAAAAGCAAQAAwAADAABA/QGe638IAAAA8QwwAAAArQzw7wAAABDP
AAMAAGCAAQAAwAADAACAAQYAAAADDAAAAAYYAAAADDAAAACUDvD8wB8AAAAQzwADAABggAEAAMAA
AwAAgAEGAAAAAwwAAAAGGAAAAAwwAAAAlA/wIwAAAIhngAEAADDAAAAAEDPApwceAQAAQDwDDAAA
gAEGAAAAAwwAAAAGGAAAADo3wI8BAAAgngEGAADAAAMAAIABBgAAAAMMAAAABhgAAADqD/CZwccA
AAAQzwADAADQygD/CQAAAPEMMAAAAAYYAAAADDAAAAAYYAAAADDAAAAAYIABAADAAAMAAEDpAC8M
/gUAAADxDDAAAAAGGAAAAAwwAAAAGGAAAAAwwAAAAGCAAQAAwAADAABA+QA/AQAAgHgGGAAAAAMM
AAAAMQO8OPQEAAAA4hlgAAAADDAAAAAYYAAAADDAAAAA0LkBfgoAAADxDDAAAAAGGAAAAAwwAAAA
GGAAAAAwwAAAAFB/gM8OPQUAAIB4BhgAAIBWBvhvAAAAiGeAAQAAMMAAAABggAEAAMAAAwAAgAEG
AAAAAwwAAAAGGAAAAEoH+NzwPwAAABDPAAMAAGCAAQAAwAADAACAAQYAAAADDAAAAAYYAAAADDAA
AACUD/AzAAAAiGeAAQAAMMAAAAAQM8BLw88AAAAgngEGAADAAAMAAIABBgAAAAMMAAAAnRvg5wAA
ABDPAAMAAGCAAQAAwAADAACAAQYAAAADDAAAAPUHeHnkOQAAAMQzwAAAALQywP8CAABAPAMMAACA
AQYAAAADDAAAAAYYAAAADDAAAAAYYAAAADDAAAAAUDrA50f+AwAAgHgGGAAAAAMMAAAABhgAAAAM
MAAAABhgAAAAMMAAAABggAEAAKB8gF8AAABAPAMMAACAAQYAAICYAb4w+gIAAADiGWAAAAAMMAAA
ABhgAAAAMMAAAADQuQF+CQAAAPEMMAAAAAYYAAAADDAAAAAYYAAAADDAAAAAUH+AV0ZfAgAAQDwD
DAAAQCsD/D8AAADEM8AAAAAYYAAAADDAAAAAYIABAADAAAMAAIABBgAAAAMMAAAAhV4BErbGVQhK
ny8AAAAASUVORK5CYII=
--a11ynlr--

--a11ynla--
EOF
} > "$WORK/newsletter/newsletter.eml"
docker cp "$WORK_HOST/newsletter/newsletter.eml" "$DV:/tmp/newsletter.eml" >/dev/null
docker exec "$DV" sh -c "doveadm save -u '$TESTUSER' -m Archive < /tmp/newsletter.eml"
echo "delivered the wide marketing newsletter into $TESTUSER Archive"

# --- THE HARDENING FIXTURES (ADR-056), filed in ARCHIVE -----------------------
# Five messages from ONE sender nothing else uses (files@docs.example.com), so
# no existing `from:` count, sender card or thread in this lane changes. Archive
# for the held message's reason: off the desk, so no count above moves.
#
# 1. "Files to review": three attachments, on which the RISKY-FILE QUESTION is
#    proven. setup.exe is a real PE header (MZ, e_lfanew -> "PE\0\0") under an
#    executable name; invoice.pdf.exe is harmless bytes under a name built to read
#    as a PDF; statement.pdf is a real, tiny, valid PDF and is the CONTROL: the
#    one that must download with no question, which is what shows this lane can
#    SEE a download at all.
# 2. Four messages carrying either the EICAR test string or a harmless text file,
#    on which the RE-CHECK ON OPEN is proven. They arrive like any mail and are
#    scanned at ingest by the REAL clamd (asserted below, per message); the
#    fixture stage then rewrites WHAT IS STORED to the shape an old verdict has
#    (see "THE RE-CHECK FIXTURE" below). The EICAR string is carried split so
#    that no file in this repository is itself a detection.
mkdir -p "$WORK/hard"
EICAR_A='X5O!P%@AP[4\PZX54(P^)7CC)7}$'
EICAR_B='EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*'

hard_head() { # $1 subject, $2 message-id local part, $3 boundary
  printf 'From: Files Desk <files@docs.example.com>\n'
  printf 'To: Reader <%s>\n' "$TESTUSER"
  printf 'Subject: %s\n' "$1"
  printf 'Message-ID: <%s@example.test>\n' "$2"
  printf 'Date: Tue, 08 Sep 2026 10:00:00 +0000\n'
  printf 'MIME-Version: 1.0\n'
  printf 'Content-Type: multipart/mixed; boundary="%s"\n\n' "$3"
  printf -- '--%s\nContent-Type: text/plain; charset=utf-8\n\nThe file is attached.\n\n' "$3"
}
hard_b64_part() { # $1 boundary, $2 type, $3 filename, $4 base64 (one line)
  printf -- '--%s\nContent-Type: %s; name="%s"\n' "$1" "$2" "$3"
  printf 'Content-Disposition: attachment; filename="%s"\nContent-Transfer-Encoding: base64\n\n' "$3"
  printf '%s\n' "$4" | fold -w 76
  printf '\n'
}
hard_text_part() { # $1 boundary, $2 filename, $3 content
  printf -- '--%s\nContent-Type: text/plain; charset=utf-8; name="%s"\n' "$1" "$2"
  printf 'Content-Disposition: attachment; filename="%s"\n\n%s\n\n' "$2" "$3"
}

PE_B64='TVoAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAFBFAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA='
PDF_B64='JVBERi0xLjQKMSAwIG9iago8PCAvVHlwZSAvQ2F0YWxvZyAvUGFnZXMgMiAwIFIgPj4KZW5kb2JqCjIgMCBvYmoKPDwgL1R5cGUgL1BhZ2VzIC9LaWRzIFszIDAgUl0gL0NvdW50IDEgPj4KZW5kb2JqCjMgMCBvYmoKPDwgL1R5cGUgL1BhZ2UgL1BhcmVudCAyIDAgUiAvTWVkaWFCb3ggWzAgMCAyMDAgMTAwXSAvQ29udGVudHMgNCAwIFIgL1Jlc291cmNlcyA8PCAvRm9udCA8PCAvRjEgNSAwIFIgPj4gPj4gPj4KZW5kb2JqCjQgMCBvYmoKPDwgL0xlbmd0aCA0NyA+PgpzdHJlYW0KQlQgL0YxIDE4IFRmIDIwIDUwIFRkIChTeW50aGV0aWMgaW52b2ljZSkgVGogRVQKZW5kc3RyZWFtCmVuZG9iago1IDAgb2JqCjw8IC9UeXBlIC9Gb250IC9TdWJ0eXBlIC9UeXBlMSAvQmFzZUZvbnQgL0hlbHZldGljYSA+PgplbmRvYmoKeHJlZgowIDYKMDAwMDAwMDAwMCA2NTUzNSBmIAowMDAwMDAwMDA5IDAwMDAwIG4gCjAwMDAwMDAwNTggMDAwMDAgbiAKMDAwMDAwMDExNSAwMDAwMCBuIAowMDAwMDAwMjQxIDAwMDAwIG4gCjAwMDAwMDAzMzggMDAwMDAgbiAKdHJhaWxlcgo8PCAvU2l6ZSA2IC9Sb290IDEgMCBSID4+CnN0YXJ0eHJlZgo0MDgKJSVFT0YK'
PLACEHOLDER_B64='U3ludGhldGljIHBsYWNlaG9sZGVyLCBub3QgYSBwcm9ncmFtLgo='
{
  hard_head 'Files to review' hard-risky hardb
  hard_b64_part hardb application/octet-stream setup.exe "$PE_B64"
  hard_b64_part hardb application/octet-stream invoice.pdf.exe "$PLACEHOLDER_B64"
  hard_b64_part hardb application/pdf statement.pdf "$PDF_B64"
  printf -- '--hardb--\n'
} > "$WORK/hard/risky.eml"

# The four re-check messages. Four, because each one answers a different
# question about WHY a download is refused or served:
#   old, stale verdict       the case under test: refused, because the open-time
#                            re-scan found the string the old verdict missed
#   old, harmless            the same band, stale verdict, a file that is fine:
#                            served, and its verdict is remade
#   recent, current verdict  the same string, OUTSIDE the over-six-months band:
#                            served. It shows the refusal above came from the
#                            re-scan on open and not from something else
#   old, current verdict     the same string, in the band, but NOT behind the
#                            database: served. It shows staleness is what asks
#                            for the re-scan, not age alone
EICAR_TEXT="$(printf '%s%s' "$EICAR_A" "$EICAR_B")"
for spec in \
  "rescan-old-stale|Rescan fixture: old eicar, stale verdict|eicar" \
  "rescan-old-current|Rescan fixture: old eicar, current verdict|eicar" \
  "rescan-recent-current|Rescan fixture: recent eicar, current verdict|eicar" \
  "rescan-old-harmless|Rescan fixture: old harmless, stale verdict|plain"; do
  id="${spec%%|*}"; rest="${spec#*|}"; subj="${rest%%|*}"; kind="${rest##*|}"
  {
    hard_head "$subj" "$id" hardb
    if [ "$kind" = "eicar" ]; then
      hard_text_part hardb sample-file.txt "$EICAR_TEXT"
    else
      hard_text_part hardb figures.txt 'Quarterly figures: nothing unusual to report.'
    fi
    printf -- '--hardb--\n'
  } > "$WORK/hard/$id.eml"
done
docker cp "$WORK_HOST/hard" "$DV:/tmp/hard" >/dev/null
docker exec "$DV" sh -c "for f in /tmp/hard/*.eml; do doveadm save -u '$TESTUSER' -m Archive < \"\$f\" || exit 1; done"
echo "delivered the five hardening messages into $TESTUSER Archive"

echo "--- accounts file (the app connects to dovecot over implicit TLS, verifying the cert)"
# Two language models for AI help. The first is a stand-in with fixed answers
# (scripts/a11y-model.cjs); the second is only ever looked at in Settings.
cat > "$WORK/ai-providers.json" <<EOF
{"providers": [
  {"name": "Model on this server", "url": "http://model:11434/v1", "model": "example-small", "local": true},
  {"name": "Example AI", "url": "https://ai.example.com/v1", "model": "example-large"}
]}
EOF
cat > "$WORK/accounts.json" <<EOF
{"accounts":[{"name":"dovecot","imap_host":"dovecot","imap_port":993,
  "smtp_host":"dovecot","smtp_port":465,
  "username":"$TESTUSER","password":"$TESTPASS"}]}
EOF

echo "--- mailroom (dev-auth, syncing the dovecot account)"
# ⚠ CREATED, FED, THEN STARTED — the app process must never exist without its CA
# bundle. The app reconciles the declared accounts file ~30ms into boot and dials
# IMAP to validate it; a container started before the cert is in place reads
# accounts.json while SSL_CERT_FILE names a file that does not exist yet, and
# validation dies with "certificate signed by unknown authority". The result
# LATCHES in postgres (reconcileAccounts leaves a known account alone), so no
# restart re-validates it and even replacing the container does not clear it. That
# arrangement lost a required check on CI twice on byte-identical trees (#432).
# SEARCH IS ON, as it is in production: the sender card's "Move all from…" counts
# through a `from:` search (#708), and with MAILROOM_SEARCH_DISABLED=1 it can only
# fail, so its confirm step could never be reached here.
# ⚠ CLAMD IS WAITED FOR HERE AND NOT BEFORE THE APP IS BUILT. Once a scanner
# socket is configured, ingest is FAIL-CLOSED (ADR-027 §4c): a daemon that does
# not answer pauses sync, so an app started against a daemon still loading its
# signatures would sit on an empty mailbox. `clamdscan --ping` speaks the
# protocol (the compose healthcheck's own command) rather than checking that a
# process exists. The signature load is the slow part (about a minute on a
# loaded host).
echo "--- waiting for clamd to load its signatures"
wait_for "clamd" 420 "$CL" docker exec "$CL" clamdscan --ping 1
CLAM_VERSION="$(docker exec "$CL" clamdscan --version 2>/dev/null | head -1)"
echo "clamd answers: $CLAM_VERSION"
case "$CLAM_VERSION" in
  ClamAV\ *) : ;;
  *) echo "FATAL: clamd answered no ClamAV version line: '$CLAM_VERSION'" >&2; exit 5 ;;
esac
docker exec "$CL" sh -c 'clamconf 2>/dev/null | grep -qi "^AlertEncrypted = \"yes\""' || {
  echo "FATAL: clamd is not running the shipped clamd.conf (AlertEncrypted is not on)" >&2; exit 5; }

docker create --name "$MODEL" --network "$NET" --network-alias model \
  --entrypoint node "$CHROME_IMAGE" /tmp/a11y-model.cjs >/dev/null
docker cp "$REPO_HOST/scripts/a11y-model.cjs" "$MODEL:/tmp/a11y-model.cjs" >/dev/null
docker start "$MODEL" >/dev/null

# A real calendar server (Radicale) for the calendar surfaces, with the certificate the
# app already trusts for "dovecot". Its events are of today and the days around it.
cat > "$WORK/dav.py" <<'PY'
import datetime as dt, json, os, sys

d = "/tmp/dav"
now = dt.datetime.now(dt.timezone.utc).replace(hour=0, minute=0, second=0, microsecond=0)
at = lambda day, hour, minute=0: (now + dt.timedelta(days=day, hours=hour, minutes=minute)).strftime("%Y%m%dT%H%M%SZ")
day = lambda n: (now + dt.timedelta(days=n)).strftime("%Y%m%d")
timed = lambda n, a, b: [f"DTSTART:{at(n, *a)}", f"DTEND:{at(n, *b)}"]
events = {
    "home": {
        "dentist": ["SUMMARY:Dentist", "LOCATION:Example Street 12", "DESCRIPTION:Bring the insurance card.", *timed(0, (9,), (10,))],
        "lunch": ["SUMMARY:Lunch with Sam", *timed(1, (11, 30), (12, 30))],
        "concert": ["SUMMARY:Concert", *timed(2, (19,), (24, 30))],
        "trip": ["SUMMARY:Long weekend", f"DTSTART;VALUE=DATE:{day(0)}", f"DTEND;VALUE=DATE:{day(3)}", "TRANSP:TRANSPARENT"],
    },
    "work": {
        "standup": ["SUMMARY:Stand-up", *timed(-7, (8,), (8, 15)), "RRULE:FREQ=DAILY"],
        "budget": ["SUMMARY:Budget review with the whole team", *timed(0, (9,), (11,)),
                   "ORGANIZER;CN=Alice Example:mailto:alice@example.com",
                   "ATTENDEE;CN=Alice Example;PARTSTAT=ACCEPTED:mailto:alice@example.com",
                   "ATTENDEE;PARTSTAT=TENTATIVE:mailto:ada@example.com"],
    },
}
colors = {"home": "#ffee00ff", "work": "#2e8b57ff"}
for name, list_ in events.items():
    root = f"{d}/data/collection-root/ada/{name}"
    os.makedirs(root)
    with open(f"{root}/.Radicale.props", "w") as f:
        json.dump({"tag": "VCALENDAR", "D:displayname": name.title(), "ICAL:calendar-color": colors[name],
                   "C:supported-calendar-component-set": "VEVENT"}, f)
    for uid, lines in list_.items():
        with open(f"{root}/{uid}.ics", "w", newline="") as f:
            f.write("\r\n".join(["BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//example//EN", "BEGIN:VEVENT", f"UID:{uid}@example.com",
                                 f"DTSTAMP:{at(-9, 0)}", *lines, "END:VEVENT", "END:VCALENDAR", ""]))
with open(f"{d}/users", "w") as f:
    f.write("ada:right-password\n")
with open(f"{d}/config", "w") as f:
    f.write(f"[server]\nhosts = 0.0.0.0:443\nssl = True\ncertificate = {d}/cert.pem\nkey = {d}/key.pem\n"
            f"[auth]\ntype = htpasswd\nhtpasswd_filename = {d}/users\nhtpasswd_encryption = plain\n"
            f"[storage]\nfilesystem_folder = {d}/data\n")
os.execv(sys.executable, [sys.executable, "/app/bin/radicale", "--config", d + "/config"])
PY
mkdir "$WORK/dav"
cp "$WORK/dovecot.crt" "$WORK/dav/cert.pem"; cp "$WORK/dovecot.key" "$WORK/dav/key.pem"
chmod 755 "$WORK/dav"; chmod 644 "$WORK/dav/"*.pem "$WORK/dav.py"
docker create --name "$DAV" --network "$NET" --network-alias dav --user 0 --entrypoint /app/bin/python \
  "$RADICALE_IMAGE" /dav.py >/dev/null
docker cp "$WORK_HOST/dav" "$DAV:/tmp/dav" >/dev/null
docker cp "$WORK_HOST/dav.py" "$DAV:/dav.py" >/dev/null
docker start "$DAV" >/dev/null
wait_for "the calendar server" 30 "$DAV" docker exec "$DAV" /app/bin/python -c \
  'import socket; socket.create_connection(("127.0.0.1", 443), 2)'

APPID=$(docker create --name "$APP" --network "$NET" --network-alias mailroom \
  -v "$VOL:/k:ro" \
  -v "$SOCKVOL:/run/mailroom-crypto" \
  -v "$CLAMVOL:/run/clamav:ro" \
  -e MAILROOM_CLAMD_SOCKET=/run/clamav/clamd.sock \
  -e MAILROOM_DATABASE_URL="postgres://mailroom_app:app@pg:5432/mailroom?sslmode=disable" \
  -e MAILROOM_MASTER_KEY_FILE=/k/master \
  -e MAILROOM_PGP_SOCKET=/run/mailroom-crypto/crypto.sock \
  -e MAILROOM_WKD_DOMAIN=example.com \
  -e MAILROOM_ALLOW_PRIVATE_ACCOUNT_HOSTS=1 \
  -e MAILROOM_DEV_AUTH_SUBJECT="operator" \
  -e MAILROOM_DEV_AUTH_I_UNDERSTAND="this-instance-has-no-authentication" \
  -e MAILROOM_DEV_AUTH_EMAIL="$TESTUSER" \
  -e MAILROOM_ACCOUNTS_FILE=/tmp/accounts.json \
  -e MAILROOM_SYNC_INTERVAL=2s \
  -e MAILROOM_LINK_WARN_SIGNALS=userinfo \
  -e MAILROOM_SEARCH_BY_MEANING=1 \
  -e MAILROOM_WEBHOOK_PRIVATE_HOSTS=hooks:8099 \
  -e MAILROOM_PRIVATE_ADDRESS_BOOK_HOSTS=dav \
  -e MAILROOM_AI_PROVIDERS_FILE=/tmp/ai-providers.json \
  -e SSL_CERT_FILE=/tmp/dovecot.crt \
  -e MAILROOM_LOG_FORMAT=text \
  "$IMAGE")
docker cp "$WORK_HOST/accounts.json" "$APPID:/tmp/accounts.json"
docker cp "$WORK_HOST/ai-providers.json" "$APPID:/tmp/ai-providers.json"
docker cp "$WORK_HOST/dovecot.crt" "$APPID:/tmp/dovecot.crt"
docker start "$APPID" >/dev/null

wait_for "mailroom /readyz" 90 "$APP" \
  docker run --rm --network "$NET" "$CURL_IMAGE" -sf http://mailroom:8080/readyz

# ⚠ /readyz IS NOT EVIDENCE THAT THE ACCOUNT VALIDATED. The app serves every read
# path perfectly well with its one declared account stored sync-disabled, and this
# lane would then lint a desk with no mail on it. Boot onboarding logs one of two
# lines and never neither, so assert the positive one at the point the fault would
# occur.
_boot_i=0
while [ "$_boot_i" -lt 15 ]; do
  if docker logs "$APP" 2>&1 | grep -qE 'msg="account added"|sync disabled'; then break; fi
  _boot_i=$((_boot_i + 1)); sleep 1
done
if ! docker logs "$APP" 2>&1 | grep -q 'msg="account added"'; then
  echo "FATAL: mailroom did not validate the declared dovecot account, so no mail can sync" >&2
  echo "       and every surface below would be linted empty." >&2
  docker logs "$APP" 2>&1 | grep -iE "account|sync disabled" | head -20 >&2 || true
  exit 1
fi
echo "the declared account validated against dovecot's TLS certificate"

# ---------------------------------------------------------------------------
# The fixture stage: build the desk over REAL JMAP, then PROVE it exists.
# ---------------------------------------------------------------------------
#
# WHY IN NODE, AND WHY IN THE BROWSER IMAGE. This stage reads and writes JSON —
# resolve the account id from the session, wait for thirteen messages to sync,
# create three areas, mark one message read and one flagged, cross two rows to the
# other side of the line, then read Area/getSummary back — and doing that with
# `grep -o` over curl output is how a fixture comes to believe it did something it
# did not. The pinned Chromium image already ships node with a global `fetch` (the
# same reason scripts/hostile-content-e2e.sh builds its tracker on that image: no
# package install, works offline), and it is a hard dependency of this lane
# anyway, checked at the top.
#
# ⚠ AND IT REPORTS PER-AREA COUNTS, NOT ONE TOTAL. "13 messages synced" cannot
# distinguish a desk with two populated areas from thirteen messages that all
# landed in Needs sorting — and the second one would lint perfectly while proving
# nothing about a grid with rows in it. The stage FAILS unless at least two areas
# hold at least two surface rows each AND one drawer holds at least two.
cat > "$WORK/a11y-fixture.cjs" <<'FIXEOF'
"use strict";
const fs = require("fs");
const BASE = "http://mailroom:8080";

const NEED = [
  "urn:ietf:params:jmap:core",
  "urn:ietf:params:jmap:mail",
  "urn:mailroom:desk",
  "urn:mailroom:triage",
  // The link warning message's linkFindings (#418).
  "urn:mailroom:linkwarnings",
  // The S/MIME message's smime property (#431).
  "urn:mailroom:pgp",
];

let USING = NEED;

async function jmap(calls) {
  const res = await fetch(BASE + "/jmap", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ using: USING, methodCalls: calls }),
  });
  const text = await res.text();
  if (!res.ok) throw new Error("jmap HTTP " + res.status + ": " + text.slice(0, 400));
  const body = JSON.parse(text);
  if (body.type) throw new Error("jmap request error: " + text.slice(0, 400));
  for (const r of body.methodResponses) {
    if (r[0] === "error") throw new Error("jmap method error: " + JSON.stringify(r));
  }
  return body.methodResponses;
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

(async () => {
  // ---- the session, and the CAPABILITIES this fixture needs ---------------
  // ⚠ ASSERTED, NOT ASSUMED. RFC 8620 §3.2's `using` gate is fail-closed: a
  // capability this server does not advertise makes the whole request a 400, and
  // a capability we forget to declare makes every method in it `unknownMethod`
  // while the read path still looks perfect. That is #159 by name, and it cost a
  // release once.
  const sess = await (await fetch(BASE + "/jmap/session")).json();
  const advertised = Object.keys(sess.capabilities || {});
  const missing = NEED.filter((u) => !advertised.includes(u));
  if (missing.length) {
    console.log("NOFIXTURE the session does not advertise " + missing.join(","));
    process.exit(5);
  }
  const accountId = Object.values(sess.primaryAccounts || {})[0];
  if (!accountId) {
    console.log("NOFIXTURE the session names no primary account");
    process.exit(5);
  }
  console.log("fixture accountId=" + accountId);

  // ---- wait for the mail to sync -----------------------------------------
  const WANT = Number(process.env["A11Y_WANT"] || "13");
  let ids = [];
  const started = Date.now();
  for (;;) {
    const [q] = await jmap([
      ["Email/query", { accountId, filter: {}, calculateTotal: true, limit: 60 }, "q"],
    ]);
    ids = q[1].ids || [];
    // ⚠ THE DESK'S MESSAGES ARE THE INBOX'S. A count over every mailbox is satisfied
    // by the Archive fixtures alone when the account syncs Archive first, and the
    // fixture then fails on a subject that simply has not arrived yet (seen three
    // runs in a row on a loaded host). Wait for WANT in the Inbox itself.
    const [mbx] = await jmap([["Mailbox/get", { accountId, ids: null }, "mbx"]]);
    const inboxBox = (mbx[1].list || []).find((m) => m.role === "inbox");
    let inboxCount = 0;
    if (inboxBox) {
      const [iq0] = await jmap([
        ["Email/query", { accountId, filter: { inMailbox: inboxBox.id }, calculateTotal: true, limit: 1 }, "iq0"],
      ]);
      inboxCount = iq0[1].total || 0;
    }
    if (ids.length >= WANT && inboxCount >= WANT) {
      // Read the list again: a message that arrived after the first read is in the
      // count but not in `ids`, and the fixture then misses its subject.
      const [again] = await jmap([["Email/query", { accountId, filter: {}, limit: 60 }, "again"]]);
      ids = again[1].ids || [];
      break;
    }
    if (Date.now() - started > 180000) {
      console.log("NOFIXTURE only " + ids.length + " of " + WANT + " messages synced in 180s");
      process.exit(5);
    }
    await sleep(2000);
  }
  console.log("fixture synced=" + ids.length + " in " + (Date.now() - started) + "ms");

  const [g] = await jmap([
    [
      "Email/get",
      {
        accountId,
        ids,
        properties: ["subject", "from", "threadId", "hasAttachment", "keywords", "receivedAt"],
      },
      "g",
    ],
  ]);
  const mail = g[1].list;
  const bySubject = new Map(mail.map((m) => [m.subject, m]));
  const need = (subject) => {
    const m = bySubject.get(subject);
    if (!m) {
      console.log("NOFIXTURE no message with subject " + JSON.stringify(subject) + " synced");
      process.exit(5);
    }
    return m;
  };

  // ---- the two-message thread --------------------------------------------
  const threads = new Map();
  for (const m of mail) threads.set(m.threadId, (threads.get(m.threadId) || 0) + 1);
  const biggest = Math.max(...threads.values());
  if (biggest < 2) {
    console.log("NOFIXTURE no thread holds two messages (largest=" + biggest + ")");
    process.exit(5);
  }

  // ---- the held inline image (#675), in Archive ----------------------------
  // Waited for on its own: it is not one of the WANT desk messages, so the loop
  // above can finish before it lands.
  let held = null;
  for (const t0 = Date.now(); !held; ) {
    const [hq] = await jmap([["Email/query", { accountId, filter: {}, limit: 60 }, "hq"]]);
    const [hg] = await jmap([["Email/get", { accountId, ids: hq[1].ids || [], properties: ["subject"] }, "hg"]]);
    held = (hg[1].list || []).find((m) => m.subject === "Held inline image") || null;
    if (held) break;
    if (Date.now() - t0 > 120000) {
      console.log("NOFIXTURE the held-inline message never synced from Archive");
      process.exit(5);
    }
    await sleep(2000);
  }

  // ---- the calendar invitation (#725), in Archive ---------------------------
  // Waited for on its own, like the held message, and REQUIRED to arrive as an
  // answerable invitation: a card with no buttons would make the step below
  // assert over a group that is not there.
  let invite = null;
  for (const t0 = Date.now(); !invite; ) {
    const [iq] = await jmap([["Email/query", { accountId, filter: {}, limit: 60 }, "iq"]]);
    const [ig] = await jmap([
      ["Email/get", { accountId, ids: iq[1].ids || [], properties: ["subject", "calendarInvite"] }, "ig"],
    ]);
    invite = (ig[1].list || []).find((m) => m.subject === "Invitation: Accessibility review") || null;
    if (invite) break;
    if (Date.now() - t0 > 120000) {
      console.log("NOFIXTURE the calendar invitation never synced from Archive");
      process.exit(5);
    }
    await sleep(2000);
  }
  if (!invite.calendarInvite || invite.calendarInvite.canReply !== true) {
    console.log("NOFIXTURE the invitation is not answerable: " + JSON.stringify(invite.calendarInvite));
    process.exit(5);
  }

  // ---- the link warning message (#418), in Archive --------------------------
  // Waited for like the invitation. Its flagged link must carry the server's
  // userinfo finding (the lane starts the server with
  // MAILROOM_LINK_WARN_SIGNALS=userinfo): a fixture without it would make every
  // assertion about the warning page run over an ordinary message.
  let linkWarn = null;
  for (const t0 = Date.now(); !linkWarn; ) {
    const [lq] = await jmap([["Email/query", { accountId, filter: {}, limit: 80 }, "lq"]]);
    const [lg] = await jmap([
      ["Email/get", { accountId, ids: lq[1].ids || [], properties: ["subject", "linkFindings"] }, "lg"],
    ]);
    linkWarn = (lg[1].list || []).find((m) => m.subject === "Link warning fixture: review your sign-in") || null;
    if (linkWarn) break;
    if (Date.now() - t0 > 120000) {
      console.log("NOFIXTURE the link warning message never synced from Archive");
      process.exit(5);
    }
    await sleep(2000);
  }
  // Findings are per body part, and the message has a text and an HTML part
  // with the same links: count the HTML part, the one the reader shows.
  const lwFound = (linkWarn.linkFindings || []).filter(
    (l) => l.type === "text/html" && (l.findings || []).some((f) => f.signal === "userinfo"),
  );
  if (lwFound.length !== 1) {
    console.log("NOFIXTURE the link warning message's HTML part has " + lwFound.length + " userinfo link(s), want 1: " + JSON.stringify(linkWarn.linkFindings));
    process.exit(5);
  }

  // ---- the S/MIME message (#431), in Archive --------------------------------
  // Waited for like the link warning message. It must read as the encrypted
  // form: a fixture that did not would make the notice assertions run over an
  // ordinary message.
  let smimeMsg = null;
  for (const t0 = Date.now(); !smimeMsg; ) {
    const [sq] = await jmap([["Email/query", { accountId, filter: {}, limit: 80 }, "sq"]]);
    const [sg] = await jmap([
      ["Email/get", { accountId, ids: sq[1].ids || [], properties: ["subject", "smime"] }, "sg"],
    ]);
    smimeMsg = (sg[1].list || []).find((m) => m.subject === "S/MIME fixture: encrypted") || null;
    if (smimeMsg) break;
    if (Date.now() - t0 > 120000) {
      console.log("NOFIXTURE the S/MIME message never synced from Archive");
      process.exit(5);
    }
    await sleep(2000);
  }
  if (!smimeMsg.smime || smimeMsg.smime.form !== "encrypted") {
    console.log("NOFIXTURE the S/MIME message is not the encrypted form: " + JSON.stringify(smimeMsg.smime));
    process.exit(5);
  }

  // ---- the two bundle messages, in Archive ---------------------------------
  // Waited for like the S/MIME message. They are the same sender, so one member
  // holds both; the browser stage brings them onto the Inbox and bundles them.
  let bundleFirst = null;
  let bundleSecond = null;
  for (const t0 = Date.now(); !(bundleFirst && bundleSecond); ) {
    const [bq] = await jmap([["Email/query", { accountId, filter: {}, limit: 80 }, "bq"]]);
    const [bg] = await jmap([
      ["Email/get", { accountId, ids: bq[1].ids || [], properties: ["subject", "mailboxIds"] }, "bg"],
    ]);
    const list = bg[1].list || [];
    bundleFirst = list.find((m) => m.subject === "Bundle fixture: first") || null;
    bundleSecond = list.find((m) => m.subject === "Bundle fixture: second") || null;
    if (bundleFirst && bundleSecond) break;
    if (Date.now() - t0 > 120000) {
      console.log("NOFIXTURE the two bundle messages never synced from Archive");
      process.exit(5);
    }
    await sleep(2000);
  }

  // ---- the folded thread (#759), in Archive -------------------------------
  // Waited for like the held message. The FIRST message is marked read through
  // Email/set, so the pane opened on the second folds it; the check asserts
  // the folded button exists before it lints anything.
  let fold1 = null;
  let fold2 = null;
  for (const t0 = Date.now(); !(fold1 && fold2); ) {
    const [fq] = await jmap([["Email/query", { accountId, filter: {}, limit: 80 }, "fq"]]);
    const [fg] = await jmap([
      ["Email/get", { accountId, ids: fq[1].ids || [], properties: ["subject", "threadId"] }, "fg"],
    ]);
    const list = fg[1].list || [];
    fold1 = list.find((m) => m.subject === "Compiler notes") || null;
    fold2 = list.find((m) => m.subject === "Re: Compiler notes") || null;
    if (fold1 && fold2) break;
    if (Date.now() - t0 > 120000) {
      console.log("NOFIXTURE the folded-thread messages never synced from Archive");
      process.exit(5);
    }
    await sleep(2000);
  }
  if (fold1.threadId !== fold2.threadId) {
    console.log("NOFIXTURE the two folded-thread messages are not one conversation");
    process.exit(5);
  }
  const [fs1] = await jmap([
    ["Email/set", { accountId, update: { [fold1.id]: { "keywords/$seen": true } } }, "fs1"],
  ]);
  if (Object.keys(fs1[1].notUpdated || {}).length) {
    console.log("NOFIXTURE could not mark the folded message read: " + JSON.stringify(fs1[1].notUpdated));
    process.exit(5);
  }

  // ---- the wide newsletter (#798), in Archive ------------------------------
  // Waited for like the held message. hasAttachment is NOT asserted: the hero
  // is an inline part, and whether it counts is not this lane's question.
  let newsletter = null;
  for (const t0 = Date.now(); !newsletter; ) {
    const [nq] = await jmap([["Email/query", { accountId, filter: {}, limit: 80 }, "nq"]]);
    const [ng] = await jmap([["Email/get", { accountId, ids: nq[1].ids || [], properties: ["subject"] }, "ng"]]);
    newsletter =
      (ng[1].list || []).find((m) => m.subject === "Tickets on sale now for the autumn season at the Grand") || null;
    if (newsletter) break;
    if (Date.now() - t0 > 120000) {
      console.log("NOFIXTURE the wide newsletter never synced from Archive");
      process.exit(5);
    }
    await sleep(2000);
  }

  // ---- the hardening messages (ADR-056), in Archive -------------------------
  // Waited for like the held message, and read WITH THEIR ATTACHMENTS so the
  // browser stage gets each blob's download path from the server's own session
  // template. Nothing here asks for body values: that is what "opens" a message
  // for the re-scan (internal/api/email.go), and the re-check fixtures must reach
  // the browser stage unopened or an open-time JOB could refuse them before the
  // download this lane is about to make.
  const HARD = [
    "Files to review",
    "Rescan fixture: old eicar, stale verdict",
    "Rescan fixture: old eicar, current verdict",
    "Rescan fixture: recent eicar, current verdict",
    "Rescan fixture: old harmless, stale verdict",
  ];
  const hard = new Map();
  for (const t0 = Date.now(); hard.size < HARD.length; ) {
    const [hq] = await jmap([["Email/query", { accountId, filter: {}, limit: 80 }, "hq"]]);
    const [hg] = await jmap([
      ["Email/get", { accountId, ids: hq[1].ids || [], properties: ["subject", "attachments"] }, "hg"],
    ]);
    for (const m of hg[1].list || []) if (HARD.includes(m.subject)) hard.set(m.subject, m);
    if (hard.size >= HARD.length) break;
    if (Date.now() - t0 > 120000) {
      console.log(
        "NOFIXTURE the hardening messages never synced from Archive (have " +
          [...hard.keys()].join(" | ") + ")",
      );
      process.exit(5);
    }
    await sleep(2000);
  }
  const downloadPath = (at) =>
    sess.downloadUrl
      .replace("{accountId}", encodeURIComponent(accountId))
      .replace("{blobId}", encodeURIComponent(at.blobId))
      .replace("{name}", encodeURIComponent(at.name))
      .replace("{type}", encodeURIComponent(at.type || ""))
      .replace(/^https?:\/\/[^/]+/, "");
  const attOf = (subject) => {
    const m = hard.get(subject);
    return {
      id: m.id,
      subject,
      attachments: (m.attachments || []).map((a) => ({
        name: a.name,
        type: a.type,
        riskyType: a.riskyType || null,
        path: downloadPath(a),
      })),
    };
  };
  const risky = attOf("Files to review");
  // ⚠ THE SERVER'S OWN CLASSIFICATION IS A PRECONDITION, not an assumption: the
  // browser stage asserts what the CLIENT does with `riskyType`, so a message the
  // server did not classify would make "the dialog appeared" untestable and
  // "the control downloads with no dialog" true for the wrong reason.
  const wantRisk = { "setup.exe": "program", "invoice.pdf.exe": "disguised", "statement.pdf": null };
  for (const [name, want] of Object.entries(wantRisk)) {
    const a = risky.attachments.find((x) => x.name === name);
    if (!a || a.riskyType !== want) {
      console.log(
        "NOFIXTURE the server classified " + name + " as " + JSON.stringify(a && a.riskyType) +
          ", want " + JSON.stringify(want) + " (attachments=" + JSON.stringify(risky.attachments) + ")",
      );
      process.exit(5);
    }
  }
  const rescan = {
    oldStale: attOf("Rescan fixture: old eicar, stale verdict"),
    oldCurrent: attOf("Rescan fixture: old eicar, current verdict"),
    recentCurrent: attOf("Rescan fixture: recent eicar, current verdict"),
    oldHarmless: attOf("Rescan fixture: old harmless, stale verdict"),
  };
  for (const [k, v] of Object.entries(rescan)) {
    if (v.attachments.length !== 1 || !v.attachments[0].path) {
      console.log("NOFIXTURE rescan message " + k + " has " + v.attachments.length + " attachment(s), want 1");
      process.exit(5);
    }
  }

  // ---- the attachment ----------------------------------------------------
  const attach = need("Notes from the meeting");
  if (attach.hasAttachment !== true) {
    console.log("NOFIXTURE the attachment message reports hasAttachment=" + attach.hasAttachment);
    process.exit(5);
  }

  // ---- the areas, WHICH THE SERVER ALREADY MADE ---------------------------
  //
  // ⚠ THIS STAGE USED TO CREATE THEM, AND Area/set REFUSED — correctly. The store
  // materialises the DEFAULT PLAN the first time a user has zero areas (store
  // materialiseDefaultAreas, from internal/areas.Default): one area per category
  // tab, named Primary / Social / Promotions / Updates / Forums and fed by that
  // tab alone. A tab may feed AT MOST ONE area, so "create an area fed by
  // promotions" is invalidProperties on an instance that already has Promotions.
  //
  // Reading them instead of inventing them is the better fixture anyway: the desk
  // this lane lints is then the desk a first-run user actually gets, not an
  // arrangement no deployment has.
  const [ag] = await jmap([["Area/get", { accountId, ids: null }, "ag"]]);
  const areas = (ag[1].list || []).map((a) => ({
    id: a.id,
    name: a.name,
    tabs: a.tabs,
    position: a.position,
  }));
  console.log(
    "fixture areas=" +
      areas.map((a) => a.name + "[" + (a.tabs || []).join("|") + "]").join(" "),
  );
  // The three the fixture's mail is aimed at. Named rather than counted: if the
  // default plan is ever changed, this says WHICH area went missing instead of
  // failing later with an empty section.
  const areaForTab = (tab) => areas.find((a) => (a.tabs || []).indexOf(tab) >= 0);
  const missingArea = ["promotions", "primary", "updates"].filter((x) => !areaForTab(x));
  if (missingArea.length) {
    console.log(
      "NOFIXTURE no area is fed by " +
        missingArea.join(",") +
        " — the default area plan is not what this fixture's mail was written for",
    );
    process.exit(5);
  }

  // ---- one read row, one flagged row (the tray) --------------------------
  // Through the client's own verb — Email/set on `keywords` — rather than through
  // `doveadm flags`, so the state under test is the one JMAP reports and there is
  // one fewer tool's search syntax between the fixture and the assertion.
  const seenOne = need("Weekly digest of new questions");
  const flagOne = need("The garden plan");
  const [es] = await jmap([
    [
      "Email/set",
      {
        accountId,
        update: {
          [seenOne.id]: { "keywords/$seen": true },
          [flagOne.id]: { "keywords/$flagged": true },
        },
      },
      "es",
    ],
  ]);
  if (Object.keys(es[1].notUpdated || {}).length) {
    console.log("NOFIXTURE Email/set refused: " + JSON.stringify(es[1].notUpdated));
    process.exit(5);
  }

  // ---- THE LINE, MOVED TO THE FLOOR --------------------------------------
  //
  // ⚠ MEASURED, NOT ASSUMED, AND THE MEASUREMENT CHANGED THIS STAGE. The first run
  // of this fixture expected every message to be `unscored` ("no triage model is
  // trained in this stack") and to sit on the surface. Area/getSummary said
  // otherwise: at the DEFAULT line of 0.5, `unscored` was 0 everywhere and the
  // split was Primary surface=5, Promotions drawer=5, Updates drawer=3 — every
  // promotional and machine message already BELOW the line, on scores this stack
  // produces at ingest. So Review first had rows in exactly ONE area, and a lane
  // that had not checked would have linted a one-section desk while claiming two.
  //
  // The line is the desk's one setting, so the fixture sets it: threshold 0 puts
  // everything the model scored on the surface (lineSideSQL: `score >= threshold`
  // is 'surface'), which is the desk the announcement script needs — several
  // populated areas, and a drawer whose contents are there because the USER put
  // them there.
  const [dp] = await jmap([
    ["DeskPreferences/set", { accountId, update: { [accountId]: { lineThreshold: 0 } } }, "dp"],
  ]);
  if (Object.keys(dp[1].notUpdated || {}).length) {
    console.log("NOFIXTURE DeskPreferences/set refused: " + JSON.stringify(dp[1].notUpdated));
    process.exit(5);
  }

  // ---- two rows on the OTHER side of the line ----------------------------
  // `Triage/correct` is the call the client makes for Shift+↓ (core/actions.ts
  // setImportant), and since #464 the server writes it as a PLACEMENT
  // (messages.line_side) which OUTRANKS the score — so these two rows are in the
  // Promotions drawer because the user put them there, and the drawer has a count
  // to announce.
  const crossed = [need("40% off everything this weekend").id, need("Our summer sale starts now").id];
  const corrections = {};
  for (const id of crossed) corrections[id] = "notImportant";
  const [tc] = await jmap([["Triage/correct", { accountId, corrections }, "tc"]]);
  const refused = Object.keys(tc[1].notCorrected || {});
  if (refused.length) {
    console.log("NOFIXTURE Triage/correct refused: " + JSON.stringify(tc[1].notCorrected));
    process.exit(5);
  }

  // ---- READ THE DESK BACK, and report per area ---------------------------
  const [sum] = await jmap([["Area/getSummary", { accountId }, "sum"]]);
  const rows = sum[1].list || [];
  const nameOf = (id) => {
    if (id === null) return null;
    const a = areas.find((x) => x.id === id);
    return a ? a.name : id;
  };
  const summary = rows.map((r) => ({
    areaId: r.areaId,
    areaName: nameOf(r.areaId),
    surface: r.surface,
    drawer: r.drawer,
    unscored: r.unscored,
  }));
  for (const r of summary) {
    console.log(
      "fixture summary " +
        (r.areaName || "(needs sorting)") +
        " surface=" +
        r.surface +
        " drawer=" +
        r.drawer +
        " unscored=" +
        r.unscored,
    );
  }
  console.log("fixture threshold=" + sum[1].threshold);

  // ⚠ THE GATE. Two areas with two rows each, and one drawer with two — the exact
  // shape every assertion downstream depends on. Reported per area above, so a
  // failure says WHICH area came up short instead of "the fixture is wrong".
  const populated = summary.filter(
    (r) => r.areaId !== null && r.surface + r.unscored >= 2,
  );
  const drawers = summary.filter((r) => r.areaId !== null && r.drawer >= 2);
  if (populated.length < 2) {
    console.log(
      "NOFIXTURE only " +
        populated.length +
        " area(s) hold >= 2 surface rows; the tab classifier did not put the mail " +
        "where this fixture assumed (see the fixture comment in scripts/a11y-e2e.sh)",
    );
    process.exit(5);
  }
  if (drawers.length < 1) {
    console.log("NOFIXTURE no drawer holds >= 2 rows, so there is no drawer count to announce");
    process.exit(5);
  }

  // ---- MARK SETUP COMPLETE, the way "Skip setup, open the desk" does --------
  //
  // ⚠ WITHOUT THIS THE BROWSER STAGE NEVER SEES A DESK AT ALL. Main grew the
  // day-one wizard (web/src/app/ui/setup/, openSetup.ts) after this lane was
  // written: a fresh login's DeskPreferences row is materialised with
  // `setupCompletedAt` null, and `shouldOpenSetup()` sends the client to
  // `#/setup` once an account exists and the mailboxes have loaded — which this
  // fixture's account and mailboxes now have. Every `#desk-grid` wait in
  // a11y-check.cjs then times out, because the grid is never drawn while the
  // wizard has the screen: `ERR Waiting for selector #desk-grid[role=grid]
  // failed: Waiting failed: 60000ms exceeded`, with nothing in that line saying
  // WHY (mailroom#447 follow-up; see also the timeout diagnostics added to
  // a11y-check.cjs's `waitForSelectorD` for the general form of this mistake).
  //
  // This is the EXACT call the client's own exit makes
  // (app/ui/setup/SetupRoute.tsx `finish`, the handler behind both "Skip setup"
  // and step 4's "Open the desk"): `DeskPreferences/set` with
  // `setupCompletedAt` set to `new Date().toISOString()` — an RFC 3339 UTC
  // timestamp — on the one record this login has (internal/api/desk_preferences.go:
  // the wire `id` is the account id in this single-account dev-auth fixture, the
  // same key the `lineThreshold` write above already uses).
  //
  // ⚠ READ BACK, NOT TRUSTED FROM THE /set RESPONSE. A patch the server silently
  // coerced, ignored or rejected by a path this fixture did not check would
  // otherwise look identical to one it applied, and the failure would surface as
  // the SAME bare grid timeout this block exists to stop.
  //
  // ORDERING NOTE for whoever edits the surface list next: the setup WIZARD
  // itself is still linted (a11y-check.cjs's "setup-wizard" surface) — by
  // navigating to `#/setup` explicitly once the browser stage starts, which
  // renders the wizard regardless of `setupCompletedAt` (App.tsx: `const setup =
  // route.page === "setup"`, not gated by `shouldOpenSetup`). Marking setup
  // complete HERE, before any browser exists, and reaching the wizard by hand
  // THERE is simpler than sequencing one browser through "wizard first, then
  // mark complete, then the desk": it needed no change to how a11y-check.cjs
  // hands the fixture manifest to the browser, and it is exactly how a real user
  // reaches the wizard after day one — "Run setup again", from Settings.
  const setupAt = new Date().toISOString();
  console.log("fixture setupCompletedAt=" + setupAt);
  const [dpSet] = await jmap([
    [
      "DeskPreferences/set",
      { accountId, update: { [accountId]: { setupCompletedAt: setupAt } } },
      "dpset",
    ],
  ]);
  if (Object.keys(dpSet[1].notUpdated || {}).length) {
    console.log(
      "NOFIXTURE DeskPreferences/set (setupCompletedAt) refused: " +
        JSON.stringify(dpSet[1].notUpdated),
    );
    process.exit(5);
  }
  const [dpGet] = await jmap([["DeskPreferences/get", { accountId, ids: null }, "dpget"]]);
  const dpAfter = (dpGet[1].list || [])[0];
  if (!dpAfter || dpAfter.setupCompletedAt === null || dpAfter.setupCompletedAt === undefined) {
    console.log(
      "NOFIXTURE setupCompletedAt read back as " +
        JSON.stringify(dpAfter && dpAfter.setupCompletedAt) +
        " after DeskPreferences/set — the wizard would still open and every desk " +
        "surface below would wait forever for #desk-grid",
    );
    process.exit(5);
  }
  console.log("fixture setupCompletedAt confirmed by DeskPreferences/get: " + dpAfter.setupCompletedAt);

  const out = {
    accountId,
    areas,
    summary,
    crossed,
    threshold: sum[1].threshold,
    biggestThread: biggest,
    seen: { id: seenOne.id, subject: seenOne.subject },
    flagged: { id: flagOne.id, subject: flagOne.subject },
    attachment: { id: attach.id, subject: attach.subject, name: "notes.txt" },
    heldInline: { id: held.id, subject: held.subject, name: "banner.png" },
    invite: { id: invite.id, subject: invite.subject, title: "Accessibility review" },
    linkWarn: { id: linkWarn.id, subject: linkWarn.subject, linkText: "Review your account", plainText: "Example website" },
    smime: { id: smimeMsg.id, subject: smimeMsg.subject },
    bundle: {
      address: "bundle-sender@example.org",
      name: "Bundle fixture",
      first: { id: bundleFirst.id, subject: bundleFirst.subject, mailboxIds: bundleFirst.mailboxIds },
      second: { id: bundleSecond.id, subject: bundleSecond.subject, mailboxIds: bundleSecond.mailboxIds },
    },
    folded: { openId: fold2.id, foldedId: fold1.id, subject: fold2.subject },
    newsletter: { id: newsletter.id, subject: newsletter.subject },
    risky,
    rescan,
    drawerArea: { id: drawers[0].areaId, name: drawers[0].areaName, count: drawers[0].drawer },
    messages: mail.map((m) => ({
      id: m.id,
      subject: m.subject,
      sender: (m.from && m.from[0] && (m.from[0].name || m.from[0].email)) || "",
    })),
  };
  fs.writeFileSync("/tmp/fixture.json", JSON.stringify(out, null, 1));
  console.log(
    "fixture OK areas_with_rows=" +
      populated.map((p) => p.areaName + ":" + (p.surface + p.unscored)).join(",") +
      " drawers=" +
      drawers.map((d) => d.areaName + ":" + d.drawer).join(",") +
      " thread=" +
      biggest +
      " attachment=" +
      attach.id,
  );
})().catch((e) => {
  console.log("ERR fixture " + (e && e.message ? e.message : String(e)));
  process.exit(2);
});
FIXEOF

echo
echo "=== building the fixture desk over real JMAP ================================"
FIXC=$(docker create --network "$NET" -e A11Y_WANT="$DELIVERED" \
  --entrypoint node "$CHROME_IMAGE" /tmp/a11y-fixture.cjs)
docker cp "$WORK_HOST/a11y-fixture.cjs" "$FIXC:/tmp/a11y-fixture.cjs" >/dev/null
set +e
docker start -a "$FIXC" 2>&1
FIX_RC=$?
set -e
if [ "$FIX_RC" != "0" ]; then
  echo
  echo "=== mailroom logs ==="; docker logs "$APP" 2>&1 | tail -30
  echo
  echo "A11Y E2E FAILED: the fixture desk was not built (exit $FIX_RC)"
  docker rm -fv "$FIXC" >/dev/null 2>&1 || true
  exit 5
fi
docker cp "$FIXC:/tmp/fixture.json" "$WORK_HOST/fixture.json" >/dev/null
docker rm -fv "$FIXC" >/dev/null 2>&1 || true
[ -s "$WORK/fixture.json" ] || { echo "A11Y E2E FAILED: the fixture wrote no manifest" >&2; exit 5; }

# THE VERDICT for the held inline image (#675). A real detection needs clamd and
# a matching signature (scripts/clamav-test.sh); the chip renders from the
# STORED verdict, so the lane writes that. Part 2 is the image (1 is the HTML).
# The browser half reads the name the chip announces, so a wrong part fails
# there (no chip) rather than passing for the wrong reason.
HELD_ROW=$(docker exec "$PG" psql -U postgres -d mailroom -qtA -v ON_ERROR_STOP=1 -c "
  UPDATE app.attachments a SET scan_status = 'flagged'
    FROM app.messages m
   WHERE m.id = a.message_id AND m.subject = 'Held inline image' AND a.part_path = '2'
  RETURNING a.part_path" | head -1)
[ "$HELD_ROW" = "2" ] || { echo "A11Y E2E FAILED: the held-inline image part was not projected to flag (got '$HELD_ROW')" >&2; exit 5; }
echo "flagged part $HELD_ROW of the held-inline message"

# THE FOLLOW-UP'S AGE (#58): the sent message arrived seconds ago as far as
# INTERNALDATE is concerned; ten days back makes it due (seven) and keeps it
# inside the thirty-day window. Waited for, since Sent may sync a pass after
# INBOX; a row that never appears fails HERE rather than as an empty strip.
FU_ROW=""
_fu_i=0
while [ "$_fu_i" -lt 30 ]; do
  FU_ROW=$(docker exec "$PG" psql -U postgres -d mailroom -qtA -v ON_ERROR_STOP=1 -c "
    UPDATE app.messages SET received_at = now() - interval '10 days'
     WHERE subject = 'Seed order for the spring beds'
    RETURNING 'backdated'" | head -1)
  [ "$FU_ROW" = "backdated" ] && break
  _fu_i=$((_fu_i + 1)); sleep 2
done
[ "$FU_ROW" = "backdated" ] || { echo "A11Y E2E FAILED: the follow-up sent message never synced" >&2; exit 5; }
echo "backdated the follow-up sent message ten days"

# ---------------------------------------------------------------------------
# THE RE-CHECK FIXTURE (ADR-056): what an OLD verdict looks like, stored.
# ---------------------------------------------------------------------------
#
# What is being proven: opening mail older than six months re-scans the
# attachments whose verdict is behind the scanner's signature database, BEFORE
# the download is served, so a file the old database called clean and today's
# database detects is refused, and is refused because of THAT.
#
# The shape is read from how the store records a verdict (app.attachments:
# scan_status, scanned_at, scanned_db_version, attempted_*), and the part this
# lane cannot do honestly is AGE: a verdict made eight months ago cannot be
# produced by waiting. So the stored state is rewritten here, as the database
# owner, in exactly the way the follow-up message was backdated above.
#
# ⚠ THE STARTING POINT IS MEASURED, NOT ASSUMED. Each message was scanned at
# ingest by the REAL clamd. Before anything is rewritten this asserts that the
# three EICAR messages arrived `flagged` and the harmless one `clean`, and it
# reads the daemon's database version OUT OF THE HARMLESS ROW (what ingest
# stamped from clamd's own VERSION answer). That makes two things true at once:
# the scanner really is wired in and detecting, and "one lower than the running
# clamd reports" is a number read from the run, not typed in. The database is
# baked into the image and no freshclam runs, so it cannot move underneath the
# run.
pgq() { docker exec "$PG" psql -U postgres -d mailroom -qtA -F '|' -v ON_ERROR_STOP=1 -c "$1"; }
RESCAN_ROWS=""
_rs_i=0
while [ "$_rs_i" -lt 45 ]; do
  RESCAN_ROWS="$(pgq "SELECT m.subject, a.scan_status, coalesce(a.scanned_db_version::text, 'null')
    FROM app.attachments a JOIN app.messages m ON m.id = a.message_id
   WHERE m.subject LIKE 'Rescan fixture:%' ORDER BY m.subject")"
  [ "$(printf '%s\n' "$RESCAN_ROWS" | grep -c .)" = "4" ] &&
    ! printf '%s\n' "$RESCAN_ROWS" | grep -q '|unscanned|' && break
  _rs_i=$((_rs_i + 1)); sleep 2
done
echo "ingest-time verdicts, from the real clamd:"
printf '%s\n' "$RESCAN_ROWS" | sed 's/^/  /'
rescan_fail() { echo "A11Y E2E FAILED: $1" >&2; docker logs "$APP" 2>&1 | grep -iE "scan|clamd" | tail -10 >&2 || true; exit 5; }
printf '%s\n' "$RESCAN_ROWS" | grep -q '^Rescan fixture: old harmless, stale verdict|clean|[0-9]' ||
  rescan_fail "the harmless attachment was not scanned clean at ingest (is the scanner wired in?)"
for _n in 'old eicar, stale verdict' 'old eicar, current verdict' 'recent eicar, current verdict'; do
  printf '%s\n' "$RESCAN_ROWS" | grep -q "^Rescan fixture: $_n|flagged|[0-9]" ||
    rescan_fail "the EICAR attachment of '$_n' was not flagged at ingest: the real clamd did not detect the test string"
done
RESCAN_V="$(printf '%s\n' "$RESCAN_ROWS" | sed -n 's/^Rescan fixture: old harmless, stale verdict|clean|\([0-9][0-9]*\)$/\1/p')"
case "$RESCAN_V" in ''|*[!0-9]*) rescan_fail "could not read the daemon's database version from the ingest stamp: '$RESCAN_V'" ;; esac
[ "$RESCAN_V" -gt 1 ] || rescan_fail "the database version read is $RESCAN_V; one lower would not be a real version"
RESCAN_OLD=$((RESCAN_V - 1))
echo "the running clamd's signature database is version $RESCAN_V; stale verdicts are stamped $RESCAN_OLD"

# The rewrite, in one transaction so a half-applied fixture cannot exist.
#   * both "old" messages: received 300 days ago (past the 180-day band edge;
#     sent_at moved with it)
#   * old+stale ones: `clean`, stamped one version BEHIND, scanned 300 days ago
#     (what a verdict made back then looks like, EICAR included: the old
#     database did not know the string)
#   * old+current: `clean`, stamped AT the current version
#   * recent: received 5 days ago (inside the weekly tier, outside the band),
#     `clean` at the current version, scanned just now, so nothing in the
#     background job's schedule is due for it either
# attempted_* moves with scanned_* because that is how a stamped pass records
# itself (store.writeVerdicts, comment 4).
REWROTE="$(docker exec -i "$PG" psql -U postgres -d mailroom -qtA -v ON_ERROR_STOP=1 <<SQLEOF
BEGIN;
UPDATE app.messages SET received_at = now() - interval '300 days', sent_at = now() - interval '300 days'
 WHERE subject IN ('Rescan fixture: old eicar, stale verdict', 'Rescan fixture: old eicar, current verdict',
                   'Rescan fixture: old harmless, stale verdict');
UPDATE app.messages SET received_at = now() - interval '5 days', sent_at = now() - interval '5 days'
 WHERE subject = 'Rescan fixture: recent eicar, current verdict';
UPDATE app.attachments a
   SET scan_status = 'clean', scanned_db_version = $RESCAN_OLD, attempted_db_version = $RESCAN_OLD,
       scanned_at = now() - interval '300 days', attempted_at = now() - interval '300 days'
  FROM app.messages m
 WHERE m.id = a.message_id
   AND m.subject IN ('Rescan fixture: old eicar, stale verdict', 'Rescan fixture: old harmless, stale verdict');
UPDATE app.attachments a
   SET scan_status = 'clean', scanned_db_version = $RESCAN_V, attempted_db_version = $RESCAN_V,
       scanned_at = now() - interval '300 days', attempted_at = now() - interval '300 days'
  FROM app.messages m
 WHERE m.id = a.message_id AND m.subject = 'Rescan fixture: old eicar, current verdict';
UPDATE app.attachments a
   SET scan_status = 'clean', scanned_db_version = $RESCAN_V, attempted_db_version = $RESCAN_V,
       scanned_at = now(), attempted_at = now()
  FROM app.messages m
 WHERE m.id = a.message_id AND m.subject = 'Rescan fixture: recent eicar, current verdict';
COMMIT;
SELECT 'ok';
SQLEOF
)"
REWROTE="$(printf '%s\n' "$REWROTE" | tail -1)"
[ "$REWROTE" = "ok" ] || rescan_fail "the re-check fixture could not be written"
echo "stored state before the browser stage (every one is 'clean', which is the claim under test):"
pgq "SELECT m.subject, a.scan_status, a.scanned_db_version, (now() - m.received_at)::interval(0)
       FROM app.attachments a JOIN app.messages m ON m.id = a.message_id
      WHERE m.subject LIKE 'Rescan fixture:%' ORDER BY m.subject" | sed 's/^/  /'

# ---------------------------------------------------------------------------
# THE ROTATED-KEY CORRESPONDENTS (#150, ADR-054): signed mail from a key that
# is not the one the user had, in every wording the product has for it.
# ---------------------------------------------------------------------------
#
# What is being proven: the reader's signature line and the composer's Encrypt
# switch, in the five states key rotation gave them, under axe and the
# accessibility tree in a real browser, in three themes. jsdom had them for
# structure only (it has no layout, so no contrast and no target size).
#
# THE FIXTURE IS MADE BY A REAL GnuPG, once, and committed
# (scripts/a11y-keychange/, regenerated by scripts/a11y-keychange-gen.sh): five
# synthetic correspondents, each with an old key and a new one, a PGP/MIME
# message signed by the new one carrying it in an Autocrypt header, and for three
# of them a revocation. A certification and a revocation made by the code under
# test would be that code's belief about the format.
#
# THE ORDER IS THE FIXTURE. It is the order a real mailbox gives:
#   1. the OLD key of each is imported, which pins it (the key "you had");
#   2. the signed mail arrives: the new key rides in on its Autocrypt header, and
#      is stored carrying the old key's certification only because the old key is
#      already the pin (ADR-054 section 2: a certification survives only under
#      the pin) - so step 1 cannot come second;
#   3. pia and cora: the user TRUSTS the vouched new key (the pin moves to it,
#      recorded "vouched:<old>"), and only THEN does the old key's revocation
#      arrive, in an Autocrypt header, which is how one arrives for real. Rule 8
#      ("you trusted this because the previous key vouched, and it has since been
#      revoked") can only be produced in that order;
#   4. wren's old key is revoked as compromised BEFORE the user decides anything,
#      which is the row of the ADR-054 table that hardens the ordinary prompt.
#
# ⚠ THE STARTING POINT IS MEASURED, NOT ASSUMED. Every state is read back over
# JMAP before the browser starts (pgpSignature on each message, RecipientKey/lookup
# for each address) and compared with the state it is meant to be in; a fixture
# that produced `unknownKey` everywhere would otherwise lint perfectly, with no
# prompt on the page at all (the #131 shape). The browser stage then asserts the
# wording is on the page before axe runs on it.
KCDIR="$REPO_HOST/scripts/a11y-keychange"
[ -s "$KCDIR/fingerprints.txt" ] || { echo "A11Y E2E FAILED: scripts/a11y-keychange/ is missing its fixture" >&2; exit 5; }
cat > "$WORK/a11y-keychange.cjs" <<'KCEOF'
"use strict";
const fs = require("fs");
const BASE = "http://mailroom:8080";
const DIR = "/tmp/kc";
const NAMES = ["vera", "rhea", "wren", "pia", "cora"];
const DISPLAY = { vera: "Vera Vouched", rhea: "Rhea Ordinary", wren: "Wren Compromised", pia: "Pia Previous", cora: "Cora Compromised" };
const USING = ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail", "urn:mailroom:contacts", "urn:mailroom:pgp"];
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const die = (m) => { console.log("NOFIXTURE keychange: " + m); process.exit(5); };

const FP = {};
for (const line of fs.readFileSync(DIR + "/fingerprints.txt", "utf8").split("\n")) {
  const [n, which, fpr] = line.trim().split(/\s+/);
  if (n) (FP[n] = FP[n] || {})[which] = fpr;
}

async function jmap(calls) {
  const res = await fetch(BASE + "/jmap", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ using: USING, methodCalls: calls }),
  });
  const text = await res.text();
  if (!res.ok) die("jmap HTTP " + res.status + ": " + text.slice(0, 400));
  const body = JSON.parse(text);
  if (body.type) die("jmap request error: " + text.slice(0, 400));
  return body.methodResponses;
}

/** The message with this subject, with its pgpSignature as the SERVER judges it. */
async function signed(accountId, name) {
  const subject = "Signed note from " + DISPLAY[name];
  for (const t0 = Date.now(); ; ) {
    const [q] = await jmap([["Email/query", { accountId, filter: {}, limit: 150 }, "q"]]);
    const [g] = await jmap([["Email/get", { accountId, ids: q[1].ids || [], properties: ["subject", "pgpSignature"] }, "g"]]);
    const m = (g[1].list || []).find((x) => x.subject === subject);
    if (m) return m;
    if (Date.now() - t0 > 120000) die("the message " + JSON.stringify(subject) + " never synced");
    await sleep(2000);
  }
}

function want(label, got, expect) {
  for (const [k, v] of Object.entries(expect)) {
    if (got[k] !== v) die(label + ": " + k + " is " + JSON.stringify(got[k]) + ", want " + JSON.stringify(v) + " (whole: " + JSON.stringify(got) + ")");
  }
}

(async () => {
  const mode = process.argv[2];
  const sess = await (await fetch(BASE + "/jmap/session")).json();
  const accountId = Object.values(sess.primaryAccounts || {})[0];
  if (!accountId) die("no primary account");

  if (mode === "import") {
    for (const n of NAMES) {
      const [r] = await jmap([["ContactKey/import", { accountId, address: n + "@example.org", publicKey: fs.readFileSync(DIR + "/" + n + "-old.asc", "utf8") }, "i"]]);
      if (r[0] !== "ContactKey/import") die("importing " + n + "'s old key: " + JSON.stringify(r));
      want("import " + n, r[1], { fingerprint: FP[n].old, pinnedFingerprint: FP[n].old });
    }
    console.log("keychange: the five old keys are imported and pinned");
    return;
  }

  if (mode === "decide") {
    // pia and cora: the vouched key is trusted, which is what makes the later
    // revocation a rule 8 case. The vouch is asserted FIRST: a trust that was not
    // a vouched one records no voucher, and the notice would never appear.
    for (const n of ["pia", "cora"]) {
      const m = await signed(accountId, n);
      want(n + " before the decision", m.pgpSignature || {}, { state: "keyChanged", fingerprint: FP[n].new, previousFingerprint: FP[n].old, vouchedBy: FP[n].old });
      const [r] = await jmap([["ContactKey/decide", { accountId, address: n + "@example.org", fingerprint: FP[n].new, decision: "trust" }, "d"]]);
      if (r[0] !== "ContactKey/decide") die("deciding for " + n + ": " + JSON.stringify(r));
    }
    console.log("keychange: pia and cora trusted their vouched new keys");
    return;
  }

  if (mode === "assert") {
    // What the SERVER says each message is, and what compose would say.
    const expectSig = {
      vera: { state: "keyChanged", fingerprint: FP.vera.new, previousFingerprint: FP.vera.old, vouchedBy: FP.vera.old, previousKeyCompromised: undefined },
      rhea: { state: "keyChanged", fingerprint: FP.rhea.new, previousFingerprint: FP.rhea.old, vouchedBy: undefined, previousKeyCompromised: undefined },
      wren: { state: "keyChanged", fingerprint: FP.wren.new, previousFingerprint: FP.wren.old, vouchedBy: undefined, previousKeyCompromised: true },
      pia: { state: "verified", fingerprint: FP.pia.new, pinVouchedByRevoked: true, pinVouchedByCompromised: undefined },
      cora: { state: "verified", fingerprint: FP.cora.new, pinVouchedByRevoked: true, pinVouchedByCompromised: true },
    };
    const expectKey = {
      vera: { keyChanged: true, usable: false, fingerprint: FP.vera.new, pinnedFingerprint: FP.vera.old, vouchedBy: FP.vera.old, previousKeyCompromised: undefined },
      rhea: { keyChanged: true, usable: false, vouchedBy: undefined, previousKeyCompromised: undefined },
      wren: { keyChanged: true, usable: false, vouchedBy: undefined, previousKeyCompromised: true },
      pia: { keyChanged: false, usable: true, fingerprint: FP.pia.new, pinVouchedByRevoked: true, pinVouchedByCompromised: undefined },
      cora: { keyChanged: false, usable: true, fingerprint: FP.cora.new, pinVouchedByRevoked: true, pinVouchedByCompromised: true },
    };
    const [rk] = await jmap([["RecipientKey/lookup", { accountId, addresses: NAMES.map((n) => n + "@example.org"), wkd: false }, "rk"]]);
    if (rk[0] !== "RecipientKey/lookup") die("RecipientKey/lookup: " + JSON.stringify(rk));
    const out = { accountId, messages: {}, keys: {} };
    for (const n of NAMES) {
      const m = await signed(accountId, n);
      want(n + " pgpSignature", m.pgpSignature || {}, expectSig[n]);
      const k = (rk[1].list || []).find((x) => x.address === n + "@example.org");
      if (!k) die("no lookup answer for " + n);
      want(n + " lookup", k, expectKey[n]);
      out.messages[n] = { id: m.id, subject: m.subject, display: DISPLAY[n], address: n + "@example.org" };
      out.keys[n] = FP[n];
      console.log("keychange " + n + ": " + JSON.stringify({ sig: m.pgpSignature, key: k }));
    }
    fs.writeFileSync("/tmp/keychange.json", JSON.stringify(out, null, 1));
    console.log("keychange OK: all five states are what the browser stage expects");
    return;
  }
  die("unknown mode " + mode);
})().catch((e) => {
  console.log("ERR keychange " + (e && e.message ? e.message : String(e)));
  process.exit(2);
});
KCEOF

# kc_node <mode>: one phase of the node half, in the browser image on the stack's
# network (as the fixture stage runs). The fixture directory goes IN by docker cp,
# for the reason the certificate note above gives.
kc_node() {
  _kc=$(docker create --network "$NET" --entrypoint node "$CHROME_IMAGE" /tmp/a11y-keychange.cjs "$1")
  docker cp "$WORK_HOST/a11y-keychange.cjs" "$_kc:/tmp/a11y-keychange.cjs" >/dev/null
  docker cp "$KCDIR" "$_kc:/tmp/kc" >/dev/null
  set +e
  docker start -a "$_kc" 2>&1
  _kc_rc=$?
  set -e
  if [ "$1" = "assert" ] && [ "$_kc_rc" = "0" ]; then
    docker cp "$_kc:/tmp/keychange.json" "$WORK_HOST/keychange.json" >/dev/null
  fi
  docker rm -fv "$_kc" >/dev/null 2>&1 || true
  if [ "$_kc_rc" != "0" ]; then
    echo "A11Y E2E FAILED: the rotated-key fixture ($1) failed (exit $_kc_rc)" >&2
    docker logs "$APP" 2>&1 | grep -iE "autocrypt|contact.?key|pgp" | tail -15 >&2 || true
    exit 5
  fi
}

# kc_deliver <file>...: into Archive (the desk counts INBOX only, and every count
# this lane asserts was taken before these existed), then wait until each has
# SYNCED: its row exists, and the Autocrypt key it carries is stored in the same
# transaction, so a row means the key is held.
kc_deliver() {
  docker exec "$DV" rm -rf /tmp/kc >/dev/null 2>&1 || true
  docker cp "$KCDIR" "$DV:/tmp/kc" >/dev/null
  for _f in "$@"; do
    docker exec "$DV" sh -c "doveadm save -u '$TESTUSER' -m Archive < /tmp/kc/$_f" ||
      { echo "A11Y E2E FAILED: could not deliver $_f" >&2; exit 5; }
  done
  for _f in "$@"; do
    _id="$(sed -n 's/^Subject: \(.*\).$/\1/p' "$KCDIR/$_f" | head -1)"
    _i=0
    while [ "$_i" -lt 60 ]; do
      _n="$(pgq "SELECT count(*) FROM app.messages WHERE subject = '$_id'" 2>/dev/null | tr -d ' \r\n')"
      [ "$_n" = "1" ] && break
      _i=$((_i + 1)); sleep 2
    done
    [ "$_n" = "1" ] || { echo "A11Y E2E FAILED: $_f never synced (subject $_id)" >&2; exit 5; }
  done
  echo "delivered and synced: $*"
}

echo "--- rotated-key correspondents (#150): old keys pinned, then the signed mail"
kc_node import
kc_deliver vera.eml rhea.eml wren.eml pia.eml cora.eml wren-revoke.eml
kc_node decide
kc_deliver pia-revoke.eml cora-revoke.eml

# WHAT AUTHENTICATED MAIL WOULD HAVE LEFT BEHIND, for the composer. Encrypting is
# only ever to an ELIGIBLE key (ADR-038): imported, WKD, or Autocrypt from mail that
# was authenticated for its From domain, and an imported key outranks the rest, so
# a user who imported the old key is never asked about a new Autocrypt one at all.
# The prompt the composer shows is for the user whose old key came in on
# authenticated mail and whose new key does too, so that is the state written: for
# vera and rhea both keys are authenticated Autocrypt keys, the new one the more
# recently fetched; for wren (whose old key is revoked and so cannot be encrypted
# to) the new one is. It is written here, as the database owner, because an
# authenticated Autocrypt header needs a TRUSTED Authentication-Results identity,
# and configuring one would change learned placement for every message in this
# lane (internal/ingest: autocryptAuthenticated). The reader's side needs none of
# this and is untouched by it. The lookup below measures the result.
kc_fp() { awk -v n="$1" -v w="$2" '$1==n && $2==w {print $3}' "$KCDIR/fingerprints.txt"; }
KC_SQL="$(pgq "
  UPDATE app.contact_keys SET source = 'autocrypt', authenticated = true, fetched_at = now() - interval '30 days'
   WHERE fingerprint IN ('$(kc_fp vera old)', '$(kc_fp rhea old)');
  UPDATE app.contact_keys SET source = 'autocrypt', authenticated = true, fetched_at = now()
   WHERE fingerprint IN ('$(kc_fp vera new)', '$(kc_fp rhea new)', '$(kc_fp wren new)');
  SELECT 'ok'" | tail -1)"
[ "$KC_SQL" = "ok" ] || { echo "A11Y E2E FAILED: could not write the authenticated-key state" >&2; exit 5; }
kc_node assert
[ -s "$WORK/keychange.json" ] || { echo "A11Y E2E FAILED: the rotated-key fixture wrote no manifest" >&2; exit 5; }

# ---------------------------------------------------------------------------
# LEARNED SORTING ON THE SENDER CARD (#167): the fixtures, through the real paths.
# ---------------------------------------------------------------------------
#
# Three senders, all at reserved `.example` domains and none at the login's own
# domain, delivered into ARCHIVE (the desk counts INBOX only, so no count this
# lane asserts moves). The user's FILINGS are Email/set labelIds writes, the verb
# the client's own "Change area" sends, and are read back through
# LearnedSender/get before the browser stage sees them:
#
#   records@filings.example   filed into Updates twice   -> "...learned from 2 of your moves"
#   parcels@single.example    filed into Social once     -> "...learned from 1 of your moves"
#   robot@feed.example        filed into Promotions twice, then TRUSTED by
#                             LearnedSender/trust        -> the trust switch, on
#
# ⚠ WHY THE THIRD IS TRUSTED RATHER THAN MERELY UNVERIFIED. The card draws the
# trust switch for an address whose learned reason is "unauthenticated", or one
# that is already trusted. The server's LearnedSender/get never reports
# "unauthenticated" (its view has no authentication to consult: see
# internal/store/learned_sender_view.go), so an untrusted sender cannot be made
# to show the switch by any real path; a trusted one can, and that is the one
# state that draws it today.
#
# THEN, AFTER the filings, one more message from each of the first and third is
# delivered, so Settings' status block has real numbers to show: both are placed
# by learned sorting at ingest (this stack configures no trusted authentication
# server, so ingest's floor is "did not clearly fail", which both meet), and every
# other message the stack ingested is held back as "no earlier filings from the
# sender". All of it goes through ingest, not through SQL.
mkdir -p "$WORK/learned"
lmail() {
  # $1 file, $2 From, $3 Subject
  {
    printf 'From: %s\n' "$2"
    printf 'To: Reader <%s>\n' "$TESTUSER"
    printf 'Subject: %s\n' "$3"
    printf 'Message-ID: <learned-%s@example.test>\n' "$1"
    printf 'Date: Wed, 09 Sep 2026 09:00:00 +0000\n'
    printf 'MIME-Version: 1.0\n'
    printf 'Content-Type: text/plain; charset=utf-8\n'
    printf '\n'
    printf 'A synthetic message for the learned sorting fixture.\n'
  } > "$WORK/learned/$1.eml"
}
lmail rec1 'Records Office <records@filings.example>' 'Learned fixture: ledger, first'
lmail rec2 'Records Office <records@filings.example>' 'Learned fixture: ledger, second'
lmail one1 'Parcel Desk <parcels@single.example>' 'Learned fixture: parcel'
lmail feed1 'Status Feed <robot@feed.example>' 'Learned fixture: feed, first'
lmail feed2 'Status Feed <robot@feed.example>' 'Learned fixture: feed, second'
lmail rec3 'Records Office <records@filings.example>' 'Learned fixture: ledger, later'
lmail feed3 'Status Feed <robot@feed.example>' 'Learned fixture: feed, later'

# ls_deliver <file>...: into Archive, then wait until each has SYNCED (a row with
# its subject exists), the same way kc_deliver waits.
ls_deliver() {
  docker exec "$DV" rm -rf /tmp/learned >/dev/null 2>&1 || true
  docker cp "$WORK_HOST/learned" "$DV:/tmp/learned" >/dev/null
  for _f in "$@"; do
    docker exec "$DV" sh -c "doveadm save -u '$TESTUSER' -m Archive < /tmp/learned/$_f.eml" ||
      { echo "A11Y E2E FAILED: could not deliver the learned fixture $_f" >&2; exit 5; }
  done
  for _f in "$@"; do
    _subj="$(sed -n 's/^Subject: \(.*\)$/\1/p' "$WORK/learned/$_f.eml" | head -1)"
    _i=0
    while [ "$_i" -lt 60 ]; do
      _n="$(pgq "SELECT count(*) FROM app.messages WHERE subject = '$_subj'" 2>/dev/null | tr -d ' \r\n')"
      [ "$_n" = "1" ] && break
      _i=$((_i + 1)); sleep 2
    done
    [ "$_n" = "1" ] || { echo "A11Y E2E FAILED: learned fixture $_f never synced (subject $_subj)" >&2; exit 5; }
  done
  echo "delivered and synced: $*"
}

cat > "$WORK/a11y-learned.cjs" <<'LSEOF'
"use strict";
const fs = require("fs");
const BASE = "http://mailroom:8080";
const USING = ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail", "urn:mailroom:desk"];
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const die = (m) => { console.log("NOFIXTURE learned: " + m); process.exit(5); };

async function jmap(calls) {
  const res = await fetch(BASE + "/jmap", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ using: USING, methodCalls: calls }),
  });
  const text = await res.text();
  if (!res.ok) throw new Error("jmap HTTP " + res.status + ": " + text.slice(0, 400));
  const body = JSON.parse(text);
  for (const r of body.methodResponses) if (r[0] === "error") throw new Error("jmap method error: " + JSON.stringify(r));
  return body.methodResponses;
}

const SUBJECTS = {
  rec1: "Learned fixture: ledger, first",
  rec2: "Learned fixture: ledger, second",
  one1: "Learned fixture: parcel",
  feed1: "Learned fixture: feed, first",
  feed2: "Learned fixture: feed, second",
};
const ADDR = { records: "records@filings.example", single: "parcels@single.example", feed: "robot@feed.example" };

(async () => {
  const mode = process.argv[2];
  const sess = await (await fetch(BASE + "/jmap/session")).json();
  const accountId = Object.values(sess.primaryAccounts || {})[0];
  if (!accountId) die("the session names no primary account");

  if (mode === "file") {
    // ---- wait for the five messages to sync ------------------------------
    const byKey = {};
    for (const t0 = Date.now(); Object.keys(byKey).length < 5; ) {
      const [q] = await jmap([["Email/query", { accountId, filter: {}, limit: 200 }, "q"]]);
      const [g] = await jmap([["Email/get", { accountId, ids: q[1].ids || [], properties: ["subject"] }, "g"]]);
      for (const m of g[1].list || []) {
        for (const [k, s] of Object.entries(SUBJECTS)) if (m.subject === s) byKey[k] = m.id;
      }
      if (Object.keys(byKey).length >= 5) break;
      if (Date.now() - t0 > 120000) die("only " + Object.keys(byKey).join(",") + " synced");
      await sleep(2000);
    }

    // ---- the areas: the default plan's, by the tab that feeds them --------
    const [ag] = await jmap([["Area/get", { accountId, ids: null }, "ag"]]);
    const areas = (ag[1].list || []).map((a) => ({ id: a.id, name: a.name, labelId: a.labelId, tabs: a.tabs }));
    const areaFor = (tab) => areas.find((a) => (a.tabs || []).indexOf(tab) >= 0);
    // Never Primary: a message the desk already resolves there is not "moved" by being
    // filed there, and its filing counted for nothing (measured: filings=0).
    const want = { updates: areaFor("updates"), social: areaFor("social"), promotions: areaFor("promotions") };
    for (const [k, v] of Object.entries(want)) if (!v) die("no area is fed by " + k);

    // ---- the user's filings: the verb the client's "Change area" sends ----
    const file = (key, area) => ({ [byKey[key]]: { ["labelIds/" + area.labelId]: true } });
    const update = Object.assign({},
      file("rec1", want.updates), file("rec2", want.updates),
      file("one1", want.social),
      file("feed1", want.promotions), file("feed2", want.promotions));
    const [es] = await jmap([["Email/set", { accountId, update }, "es"]]);
    if (Object.keys(es[1].notUpdated || {}).length) die("Email/set refused: " + JSON.stringify(es[1].notUpdated));

    // ---- trust the third sender, the one state that draws the switch ------
    const [tr] = await jmap([["LearnedSender/trust", { accountId, sender: ADDR.feed, trusted: true }, "tr"]]);
    if (!tr[1].updated || tr[1].updated.trusted !== true) die("LearnedSender/trust: " + JSON.stringify(tr[1]));

    // ---- READ IT BACK: what the server says the card will be told ---------
    const [lg] = await jmap([["LearnedSender/get", { accountId, senders: Object.values(ADDR) }, "lg"]]);
    const got = {};
    for (const e of lg[1].list || []) got[e.sender] = e;
    const expect = {
      records: { filings: 2, area: want.updates, trusted: false },
      single: { filings: 1, area: want.social, trusted: false },
      feed: { filings: 2, area: want.promotions, trusted: true },
    };
    const cases = {};
    for (const [name, x] of Object.entries(expect)) {
      const e = got[ADDR[name]];
      const a = e && e.address;
      if (!e || e.decidedBy !== "address" || a.filings !== x.filings || a.areaId !== x.area.id || a.acting !== true ||
          e.trusted !== x.trusted || e.trustUseful !== true) {
        die(name + " is not what the browser stage expects: " + JSON.stringify(e));
      }
      console.log("learned " + name + ": " + ADDR[name] + " filings=" + a.filings + " area=" + x.area.name + " acting=" + a.acting + " trusted=" + e.trusted);
      cases[name] = { address: ADDR[name], filings: a.filings, area: x.area.name, trusted: e.trusted };
    }
    cases.records.id = byKey.rec1; cases.records.subject = SUBJECTS.rec1;
    cases.single.id = byKey.one1; cases.single.subject = SUBJECTS.one1;
    cases.feed.id = byKey.feed1; cases.feed.subject = SUBJECTS.feed1;
    fs.writeFileSync("/tmp/learned.json", JSON.stringify({ accountId, cases }, null, 1));
    console.log("learned OK: three senders, filed and read back through LearnedSender/get");
    return;
  }

  // mode === "status": wait for the two arrivals delivered AFTER the filings to
  // show in the numbers the Settings block is drawn from.
  let st = null;
  for (const t0 = Date.now(); ; ) {
    const [s] = await jmap([["LearnedSorting/status", { accountId }, "s"]]);
    st = s[1];
    if (st.placed >= 1 && Object.values(st.heldBack).some((n) => n > 0)) break;
    if (Date.now() - t0 > 120000) break;
    await sleep(2000);
  }
  const held = JSON.stringify(st.heldBack);
  const settled = st.placed >= 1 && Object.values(st.heldBack).some((n) => n > 0);
  console.log("learned status: enabled=" + st.enabled + " placed=" + st.placed + " corrected=" + st.corrected + " heldBack=" + held + " settled=" + settled);
  if (!settled) {
    // Not fatal: the browser stage asserts the block against whatever the server
    // says, and prints it. But it must never be silent that the fixture fell short.
    console.log("learned status: WARNING the arrivals after the filings did not show as placed (and some held back) in 120s");
  }
})().catch((e) => {
  console.log("ERR learned fixture " + (e && e.message ? e.message : String(e)));
  process.exit(2);
});
LSEOF

# ls_node <mode>: one phase of the node half, in the browser image on the stack's network.
ls_node() {
  _lc=$(docker create --network "$NET" --entrypoint node "$CHROME_IMAGE" /tmp/a11y-learned.cjs "$1")
  docker cp "$WORK_HOST/a11y-learned.cjs" "$_lc:/tmp/a11y-learned.cjs" >/dev/null
  set +e
  docker start -a "$_lc" 2>&1
  _lc_rc=$?
  set -e
  if [ "$1" = "file" ] && [ "$_lc_rc" = "0" ]; then
    docker cp "$_lc:/tmp/learned.json" "$WORK_HOST/learned.json" >/dev/null
  fi
  docker rm -fv "$_lc" >/dev/null 2>&1 || true
  if [ "$_lc_rc" != "0" ]; then
    echo "A11Y E2E FAILED: the learned sorting fixture ($1) failed (exit $_lc_rc)" >&2
    exit 5
  fi
}

echo "--- learned sorting (#167): three senders filed through Email/set, one trusted, then the arrivals"
ls_deliver rec1 rec2 one1 feed1 feed2
ls_node file
[ -s "$WORK/learned.json" ] || { echo "A11Y E2E FAILED: the learned sorting fixture wrote no manifest" >&2; exit 5; }
ls_deliver rec3 feed3
ls_node status

echo
echo "=== axe + the accessibility tree, in the pinned Chromium ===================="
# docker cp the script and the linter IN rather than bind-mounting a host path (see
# the cert note above — a bind mount does not resolve when the job is itself a
# container with a socket-mounted Docker).
#
# --shm-size: Chromium keeps renderer shared memory in /dev/shm, which Docker
# defaults to 64 MiB. This run drives one browser through forty-two surface
# loads and three reloads; when shm runs out a renderer STALLS rather than
# erroring, which would surface here as a selector that never appears.
#
# A11Y_PREFS_SET_DELAY_MS: every ClientPreferences/set is held IN THE PAGE this
# long before it is sent, ON PURPOSE and by default (#658, #463's method). The
# Appearance steps apply on screen at once and write upward afterwards, and the
# step after them reloads; a harness that waited for the screen instead of the
# write lost the write to that reload whenever the runner was slow, and the
# server put the old value back. Held 1.5 s, that race is lost EVERY run, so a
# step that stops waiting for its write goes red here rather than once a month
# on main. Set 0 to measure without it.
# --network-alias hooks: the check is also the receiver of the webhook it adds.
CHKC=$(docker create --network "$NET" --network-alias hooks --shm-size=1g \
  -e NODE_PATH=/usr/src/app/node_modules \
  -e A11Y_CONTRAST_REPORT="${A11Y_CONTRAST_REPORT:-0}" \
  -e A11Y_PREFS_SET_DELAY_MS="${A11Y_PREFS_SET_DELAY_MS:-1500}" \
  -e A11Y_SHOTS="$([ -n "${A11Y_SHOT_DIR:-}" ] && echo 1 || echo 0)" \
  -e A11Y_SHOTS_ONLY="${A11Y_SHOTS_ONLY:-0}" \
  -e A11Y_SETTINGS_ONLY="${A11Y_SETTINGS_ONLY:-0}" \
  -e A11Y_OFFLINE_ONLY="${A11Y_OFFLINE_ONLY:-0}" \
  -e A11Y_SURFACES="${A11Y_SURFACES:-}" \
  -e A11Y_SHOT_SIZES="${A11Y_SHOT_SIZES:-}" \
  -e A11Y_SHOT_ALL="${A11Y_SHOT_ALL:-0}" \
  -e A11Y_SHOT_SECTIONS="${A11Y_SHOT_SECTIONS:-}" \
  -e A11Y_SHOT_DIAG="${A11Y_SHOT_DIAG:-0}" \
  --entrypoint node "$CHROME_IMAGE" /tmp/a11y-check.cjs)
docker cp "$REPO_HOST/scripts/a11y-check.cjs" "$CHKC:/tmp/a11y-check.cjs" >/dev/null
docker cp "$REPO_HOST/scripts/a11y-contrast.allow" "$CHKC:/tmp/a11y-contrast.allow" >/dev/null
docker cp "$REPO_HOST/$AXE_JS" "$CHKC:/tmp/axe.min.js" >/dev/null
docker cp "$WORK_HOST/fixture.json" "$CHKC:/tmp/fixture.json" >/dev/null
docker cp "$WORK_HOST/keychange.json" "$CHKC:/tmp/keychange.json" >/dev/null
docker cp "$WORK_HOST/learned.json" "$CHKC:/tmp/learned.json" >/dev/null
# ⚠ THE EXIT CODE COMES FROM `docker wait`, NOT FROM THE PIPELINE. Piping
# `docker start -a` into `tee` (which is what streams a multi-minute run rather
# than holding it all back to the end) throws the container's status away and
# leaves `tee`'s, which is 0 whatever the check found — a lane that is green
# however red it went. `${PIPESTATUS[0]}` would fix it in bash and NOT in the
# `sh` that CI invokes this with, which is the worse of the two failures: it would
# work locally. `docker wait` prints the code the container actually exited with
# and needs no shell feature at all.
set +e
docker start -a "$CHKC" 2>&1 | tee "$WORK/check.out"
set -e
CHK_RC="$(docker wait "$CHKC" 2>/dev/null || echo 99)"
# Screenshots (every surface, plus the API keys screens), only when asked for: a directory
# on the host to copy them into. CI never sets it.
if [ -n "${A11Y_SHOT_DIR:-}" ]; then
  mkdir -p "$A11Y_SHOT_DIR"
  docker cp "$CHKC:/tmp/shots/." "$A11Y_SHOT_DIR/" >/dev/null 2>&1 || echo "note: no screenshots to copy"
fi
docker rm -fv "$CHKC" >/dev/null 2>&1 || true

echo
if [ "$CHK_RC" != "0" ] || ! grep -q '^CLEAN a11y ' "$WORK/check.out"; then
  echo "=== mailroom logs ==="
  docker logs "$APP" 2>&1 | tail -30
  echo
  # NO ALLOWLIST OF KNOWN FAILURES. Anything that is not a CLEAN line is a
  # failure — the enumerated codes, `ERR …` from the check script's own catch, and
  # any output nobody has seen before. An allowlist of already-known tokens is an
  # allowlist that no NEW failure can redden the build through (#281).
  echo "A11Y E2E FAILED (exit $CHK_RC)"
  if [ "$CHK_RC" = "0" ]; then
    echo "  ⚠ the check script exited 0 without printing a CLEAN line, which means it"
    echo "    stopped somewhere it does not know about. That is a failure, not a pass."
    exit 1
  fi
  exit "$CHK_RC"
fi

# THE STORED HALF OF THE RE-CHECK ON OPEN. The browser stage asserted what the
# API served and refused; only the database can say what the open-time re-scan
# WROTE, so it is read here, after the run, and compared with the exact numbers
# seeded above. A re-scan that refused the download but wrote nothing, or wrote
# the wrong version, would be a refusal that repeats the scan on every open.
echo "=== re-check on open: what the run left stored ==="
STORED="$(pgq "SELECT m.subject, a.scan_status, a.scanned_db_version
                 FROM app.attachments a JOIN app.messages m ON m.id = a.message_id
                WHERE m.subject LIKE 'Rescan fixture:%' ORDER BY m.subject")"
printf '%s\n' "$STORED" | sed 's/^/  /'
stored_is() { printf '%s\n' "$STORED" | grep -qx "$1"; }
stored_is "Rescan fixture: old eicar, stale verdict|flagged|$RESCAN_V" || {
  echo "A11Y E2E FAILED (exit 35): the stale EICAR verdict was not rewritten to flagged at version $RESCAN_V" >&2; exit 35; }
stored_is "Rescan fixture: old harmless, stale verdict|clean|$RESCAN_V" || {
  echo "A11Y E2E FAILED (exit 35): the harmless file's verdict was not remade at version $RESCAN_V (it was seeded at $RESCAN_OLD)" >&2; exit 35; }
echo "RESCAN-STORED ok: stale EICAR -> flagged@$RESCAN_V, stale harmless -> clean@$RESCAN_V"

echo "=== THE CLIENT IS OPERABLE BY THE ACCESSIBILITY TREE ==="
grep '^CLEAN a11y ' "$WORK/check.out"
