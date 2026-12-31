// SPDX-License-Identifier: AGPL-3.0-only
//
// THE ACCESSIBILITY PROOF, INSIDE A REAL BROWSER (Forgejo #447, spec §12).
// Driven by scripts/a11y-e2e.sh, which stands up the stack this drives; run
// inside the pinned Chromium+puppeteer image (scripts/e2e-chrome-image.env).
//
// WHY IT EXISTS. web/ACCESSIBILITY.md records a model — the desk's list is a
// `role="grid"` whose current row is named by `aria-activedescendant`, a row's
// name is an assembled SENTENCE, the line is a `role="slider"` whose value text
// states the split, there is exactly ONE live region, a drawer's button says how
// much is in it. Every one of those is a claim about what a screen reader is
// GIVEN, and a linter cannot check any of them: axe can tell you a button has an
// accessible name, not that the name is the right sentence, not that the cursor
// moved, and not that anything was announced when the header changed. So this
// does both halves — axe over every surface in both themes, AND the browser's own
// accessibility tree read after each step of the desk's core loop.
//
// WHAT IT PROVES
//   * axe-core (pinned, exact) reports ZERO WCAG 2 A/AA violations on FIFTEEN
//     surfaces (the desk, its drawer, the tray, all mail, settings, its open
//     section, the composer, the composer reached by a RELOAD (#612), the reading pane, the sender popover, the
//     attachment viewer, focused reading, the day-one setup wizard, `#/setup`
//     — mailroom#447 follow-up — and, since mailroom#514, the desk in the
//     MULTI-LINE row layout and the desk at the LARGEST text size), in light,
//     dark and system-dark, and each run prints its `passes`/`incomplete`
//     denominators so an empty result cannot be mistaken for a clean one.
//
//     ⚠ THE TWO #514 SURFACES ARE NOT DECORATION. That issue's claim is that
//     the two row layouts share ONE DOM and one set of roles and names — only
//     CSS moves — and that the whole app is legible at every text size. Both of
//     those are exactly the kind of claim that is true when it is written and
//     quietly false three commits later, and neither is visible in a diff. So
//     the desk is linted in the layout and at the size a user can actually
//     choose, chosen THROUGH THE SETTINGS CONTROLS the way the theme already
//     is, and put back afterwards so the announcement script still runs on the
//     default.
//   * `color-contrast-enhanced` (AAA, 7:1) is measured separately on the same
//     surfaces; a failure is a FAILURE unless scripts/a11y-contrast.allow names
//     the element and says why.
//   * eight steps of the desk's loop — open, move, archive + the undo toast,
//     flag, cross the line, the line's slider, a drawer, and a fault replacing
//     the header sentence — each assert the computed ROLE, NAME, VALUE and STATES
//     of the active row / focused node, plus the text of the live region. Those
//     four things are the INPUTS to any announcement.
//   * three negative controls, in the same run, each of which must make one of
//     those checks go red. A green run therefore also says the checks can fail.
//
// ⚠ WHAT IS OUT OF SCOPE, IN WORDS, so the claim is exactly as big as the check:
//   * NO SCREEN READER RUNS HERE. No CI runner in this project is Windows, so
//     NVDA is not available and JAWS is not licensable in CI; VoiceOver has no
//     automation surface. What is read is CHROMIUM'S OWN ACCESSIBILITY TREE —
//     the thing a screen reader on this platform consumes — through puppeteer's
//     `page.accessibility.snapshot` and CDP `Accessibility.getPartialAXTree`.
//   * THEREFORE NOTHING HERE IS EVIDENCE ABOUT PHRASING OR VERBOSITY. A given
//     AT's wording, its punctuation settings, whether it reads a comma as a
//     pause, and how much of a row it speaks at default verbosity are all its
//     own. This asserts the STRING and the STATES it is handed.
//   * IT CANNOT SEE "ANNOUNCED ONCE". A polite live region's text is observable;
//     how many times an AT spoke it is not. Where increment A's model turns on
//     that (the `role="timer"` NOT re-announcing its container), the check is the
//     structural one — the timer's own value holds while focused — not the
//     acoustic one.
//   * `aria-current` IS ASSERTED FROM THE DOM, not the AX tree: CDP's
//     `AXPropertyName` has no `current`, so Chromium does not expose it as a
//     computed property at all. That is a limit of the observation, and it is
//     said here rather than dressed up.
//   * THE MESSAGE BODY IS NOT LINTED. It renders in a sandboxed, opaque-origin
//     srcdoc iframe (ui/messageDocument.ts), which axe cannot enter and must not
//     — that document is a stranger's HTML and scripts/hostile-content-e2e.sh is
//     what governs it. axe runs with `iframes: false` and the bound is printed.
//   * ONE SURFACE IS ABSENT FOR A FIXTURE REASON, not an oversight: the attachment
//     viewer's HELD panel needs a QUARANTINED part, which needs the scanner and a
//     real detection (scripts/clamav-test.sh's territory). It is named as a bound
//     on the final line rather than silently skipped.
//
// EXIT CODES (the shell maps them; one per failure kind, like hostile-content):
//     0  CLEAN
//     2  ERR <message>          — anything thrown; fail closed
//     6  AXE <rule> on <surface>/<theme>
//     7  NONAME                 — a node that must have a name has none, or the
//                                 wrong one
//     8  NOLIVE                 — the one live region is not a live region
//     9  NOACTIVE               — the grid names no current row, or the wrong one
//    10  CONTROLPASSED <which>  — a negative control did not go red
//    11  NOSTEP <step>          — an announcement step's own assertion failed
//    12  CONTRAST <selector>    — an AAA contrast failure the allowlist does not
//                                 name
//    13  NOTHEME <theme>        — the theme did not take, so the pass that
//                                 follows would be linting the wrong palette
//    14  NOFIXTURE <what>       — the browser cannot see the desk the fixture
//                                 built (an assertion against an empty desk is
//                                 the #131 shape)
//    15  UNTOUCHED <state>      — a composer nobody typed in was saved, or one
//                                 that WAS typed in was not (mailroom#614)
//    16  SPLIT <what>           — with a composer or viewer docked, the synced
//                                 split was measured wrong or cannot be dragged
//                                 (mailroom#617)
//    17  SCROLLPULL <what>      — scrolling the cursor row out of view was
//                                 undone without the cursor moving, or the
//                                 cursor moved and was not followed
//    18  PANECLOSE <what>       — after opening several messages, Escape or the
//                                 pane's close button did not return to the list
//    19  MOVEMENU <what>        — the classic list's "Move to area" menu (#708):
//                                 name, menu roles, or Escape returning focus
//    20  MOVESENDER <what>      — the sender card's "Move all from … to…" confirm
//                                 step (#708): its buttons by role and name
//    21  SEARCHBOX <what>       — the search box (#724): the suggestion
//                                 combobox's role/expanded/activedescendant/
//                                 Escape, or the options form's names, focus
//                                 in and out, or fit at 360px; or the search
//                                 by meaning (its name, state and results)
//    22  NOTIFY <what>          — Settings › Notifications and › Senders
//                                 (#59), and the buttons of a notification
//                                 (#366): a control whose computed name does not
//                                 contain its visible label, a group with no
//                                 name, or the in-run negative control staying
//                                 green
//    23  CLEANUP <what>         — Settings › Clean up (#53): the controls'
//                                 names, a row's action group without the
//                                 row's name, or the in-run negative control
//                                 staying green
//    24  INVITE <what>          — the calendar invitation card (#725): its
//                                 region or group name, the three answers'
//                                 names, an aria-pressed that does not match
//                                 the server's recorded answer (before, after
//                                 Accept, after its Undo), or the in-run
//                                 negative control staying green
//    25  FOLLOWUP <what>        — the desk's Follow up strip (#58): no strip
//                                 for the fixture's due nudge, a region or a
//                                 row's action group without its name, the
//                                 in-run negative control staying green, or a
//                                 Done that did not stay done
//    26  OOF <what>             — Settings › Out of office (#50): a control
//                                 whose computed name does not contain its
//                                 visible label, an account's form not named
//                                 by its account, no status line, or the in-run
//                                 negative control staying green
//    39  SERVERFILTERS <what>   — Settings › Rules and filters › Server filters
//                                 (#29): an account's block not a region named
//                                 by its account, a control whose computed name
//                                 is empty or lacks its visible text, no
//                                 header-name field for Another header, Move to
//                                 folder not ticking Stop, the generated script
//                                 not on screen and focusable, a details or
//                                 disclosure control, the plain statements
//                                 about what filters cannot do missing, Save
//                                 giving neither a saved line nor an alerted
//                                 refusal, or the in-run negative control
//                                 staying green. The lane has no ManageSieve
//                                 server, so the refusal path is the one run.
//    27  FOLDED <what>          — a folded message in the reading pane (#759):
//                                 no folded button where the fixture made one,
//                                 a computed name that does not contain the
//                                 text the button shows (WCAG 2.5.3), or the
//                                 in-run negative control staying green
//    28  PHONEWIDTH <view>      — at 375 or 390 px (mobile, touch, 3x) a main
//                                 view is wider than the phone: the document
//                                 overflows, an element lies outside the
//                                 viewport, something scrolls sideways, the
//                                 phone's action row truncates a label, or
//                                 the reading view does not scroll the
//                                 document (#798); also at 320 px, and (#801)
//                                 a newsletter wider than the phone that still
//                                 scrolls inside its frame instead of being
//                                 scaled to fit, (#802) fewer than 12
//                                 characters of room in the search box, and
//                                 (#803) at 1440x900 the reading pane or its
//                                 action row wider than the pane, or Reply all
//                                 left on a row too narrow for it. Every offender is printed with its
//                                 selector path, box and computed width,
//                                 min-width, flex and white-space
//    29  KEYS <what>            — Settings › Keys and its revoke dialog (#796):
//                                 a control not named by its visible label,
//                                 focus leaving the revoke dialog, its confirm
//                                 button not announced as unavailable (and
//                                 why) until the fingerprint's tail matches,
//                                 the desk's key-expiry banner (#795) missing
//                                 or not staying dismissed, or either in-run
//                                 negative control (trap cut, unavailable
//                                 state dropped) staying green; and (v1.93
//                                 C2) a History section that is not a
//                                 button exposing its expanded state through
//                                 Enter and Space, a date input not named or
//                                 described, the replace dialog not a named
//                                 modal holding focus with its confirm
//                                 unavailable-and-why until a date is chosen,
//                                 or one of those three in-run controls
//                                 staying green
//    30  CONTACTS <what>        — the contacts page (#816): the list's search
//                                 not named, the filters not a named group of
//                                 toggles exposing which is pressed, Blocked
//                                 senders not reachable by keyboard, a
//                                 contact's notes not named and described by
//                                 their count, VIP not a toggle, the merge
//                                 dialog not a named modal holding focus, its
//                                 search not a combobox naming the active
//                                 option or not choosable by keyboard, Escape
//                                 not returning to its opener, or one of the
//                                 three in-run controls staying green
//    31  APIKEYS <what>         — Settings › API keys (#49): the fixture's
//                                 held send and delete not waiting, the send
//                                 card's To/Cc/Bcc not the request's own
//                                 fields or its subject not an isolated
//                                 <bdi dir=auto> without the override, the
//                                 approve, create or token dialog not a named
//                                 modal holding focus, Create not announced
//                                 unavailable-and-why before the phrase,
//                                 Escape closing the token dialog, the banner
//                                 not a polite live region, or the cleanup
//                                 unable to deny the requests
//    37  WRAP <toolbar>     — a toolbar (the composer's formatting bar or Send row,
//                             the reading toolbar, the desk's selection toolbar, the
//                             top bar) is on more than one line, or runs past its own
//                             edge, at 1440/1024/768/390/320 px; or one of the
//                             guard's own negative controls stayed green
//    32  PHONEMENUS <menu>      — at 320 or 390 px wide, portrait or rotated, a
//                                 pop-up menu (the desk's Re-file with two
//                                 rows selected, the list's Move to area, the
//                                 reading pane's More, the sender card's Move
//                                 all, the search suggestions and options, the
//                                 recipient suggestions) is not wholly on the
//                                 screen, is cut off by a clipping ancestor,
//                                 does not scroll inside itself when taller
//                                 than its room, has a last item that cannot
//                                 be reached, or is covered; or an in-run
//                                 negative control stayed green (#880)
//    34  RISKY <what>           — the risky-file question (ADR-056): not announced
//                                 as an alertdialog naming the file, focus not
//                                 on Cancel, Cancel or Escape downloaded, Download
//                                 anyway did not, a risky name or a disguised
//                                 name downloaded without asking, or the CONTROL
//                                 (an ordinary PDF must download with no
//                                 question and be seen to) failed
//    35  RESCAN <what>          — the re-check on open (ADR-056), real clamd: the
//                                 stale EICAR was served, the harmless file was
//                                 not, a control was refused, or the opened
//                                 message does not hold the file back
//    33  OAUTH <what>           — mail-provider sign-in (#52): the Connect
//                                 buttons not a named group of buttons named
//                                 by their words, the interstitial not a named
//                                 modal starting on Cancel, holding focus and
//                                 returning it on Escape, or not saying what
//                                 access means; the reconnect banner not a
//                                 polite region or not staying dismissed for
//                                 the session; an OAuth account offering a
//                                 server editor or no Sign-in group; a held
//                                 Gmail account offering a sync toggle; the
//                                 sign-in result not shown, shown twice, or
//                                 left in the URL; or one of the two in-run
//                                 controls staying green
//    36  KEYCHANGE <what>       — the key-change prompts (#150, ADR-054), in the reader
//                                 and the composer, for a vouched, an ordinary, a
//                                 compromised-previous-key and the two rule 8
//                                 (revoked previous key) states: wording that is not
//                                 exactly what the components render, the group
//                                 not named "Signature", the buttons not named or not
//                                 in reading order under Tab, a control under the minimum target size, a
//                                 fixture that did not produce the state it is for, or
//                                 an in-run negative control staying green
//    40  LINKWARN <what>        — the link warning page and the reader's note
//                                 (#418): the note missing, repeated or a live
//                                 region; the flagged link's name not its visible
//                                 text; the ordinary link changed; a click or
//                                 Enter not landing on the page; no single h1 and
//                                 main landmark; focus not on Back to the message;
//                                 Escape not returning to the message; sideways
//                                 scroll at 360 px; a target under the minimum
//                                 size; or an in-run negative control staying green
//    41  SMIME <what>           — the S/MIME notice on an encrypted message (#431),
//                                 in light and dark: not exactly the wording the
//                                 app renders, missing, repeated or not a status
//                                 note, any word of verification or check mark
//                                 beside it, the smime.p7m download missing, a
//                                 contrast failure, or an in-run negative
//                                 control staying green
//    37  LEARNED <what>         — the sender card's Learned sorting section and
//                                 Settings' status block (#167): a sentence that
//                                 is not exactly what the server's answer says,
//                                 the section or the trust switch not named or not
//                                 a switch, the Forget question not opening with
//                                 focus on Keep it, Escape closing the card or the
//                                 message instead of only the question, a control
//                                 under the minimum target size, a status block
//                                 that does not read what LearnedSorting/status
//                                 says, or an in-run negative control staying green

"use strict";

const fs = require("fs");
const puppeteer = require("puppeteer");

const BASE = process.env["A11Y_BASE"] || "http://mailroom:8080";
const AXE_SOURCE = fs.readFileSync("/tmp/axe.min.js", "utf8");
const FIX = JSON.parse(fs.readFileSync("/tmp/fixture.json", "utf8"));

/** WCAG 2 A + AA, the level this project holds itself to as a gate. */
const AA_TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"];

/**
 * A named failure. Thrown, so every exit goes through one place and an
 * UNEXPECTED throw cannot be mistaken for an expected one (it lands in the
 * catch-all as `ERR`, exit 2).
 */
class Fail extends Error {
  constructor(code, line) {
    super(line);
    this.code = code;
  }
}

const tally = {
  surfaces: 0,
  axeRuns: 0,
  passes: 0,
  incomplete: 0,
  announcements: 0,
  controlsTripped: 0,
  controlsRun: 0,
  contrastAllowed: 0,
  dockedSplit: 0,
  scrollAway: 0,
  paneClose: 0,
  moveMenu: 0,
  moveSender: 0,
  searchBox: 0,
  heldChip: 0,
  notify: 0,
  cleanup: 0,
  invite: 0,
  followUp: 0,
  oof: 0,
  serverFilters: 0,
  folded: 0,
  phoneWidth: 0,
  phoneMenus: 0,
  wrapGuard: 0,
  settingsFit: 0,
  composerEditor: 0,
  quote: 0,
  keys: 0,
  contacts: 0,
  apiKeys: 0,
  oauth: 0,
  risky: 0,
  rescan: 0,
  keyChange: 0,
  learned: 0,
  linkWarn: 0,
  bundle: 0,
  digest: 0,
  smime: 0,
};
let axeVersion = "?";

// ---------------------------------------------------------------------------
// The contrast allowlist
// ---------------------------------------------------------------------------
//
// One line per exception: a CSS selector, a MINIMUM ratio, then the reason. A
// `color-contrast-enhanced` (AAA, 7:1) failure whose element matches one of these
// selectors is allowed — but only DOWN TO ITS OWN FLOOR, and the run fails if it
// slips below that.
//
// ⚠ THE NUMBER IS WHAT STOPS THIS BEING A MUTE. An allowlist of bare selectors is
// indistinguishable from `--disable-rules`: it would accept 7:1 and 2:1 equally,
// so a token that regressed inside the allowed range would pass forever. With a
// floor, each line is a checkable claim — "this element is held to AA, not AAA,
// because it is a LABEL rather than body text" — and the assertion is on the
// bottom of the range rather than on a point estimate nobody re-reads.
//
// Set `A11Y_CONTRAST_REPORT=1` to measure instead of gate: every failure is
// printed and grouped by class + color pair at the end of the run, which is how
// this file was written in the first place (CLAUDE.md: build the report before the
// fix). CI never sets it, and a run with it set marks its own final line so a
// report can never be read as a pass.
function parseAllow(text) {
  const out = [];
  text.split(/\r?\n/).forEach((raw, i) => {
    const line = raw.trim();
    if (line === "" || line.startsWith("#")) return;
    const m = line.match(/^(\S+)\s+([0-9]+(?:\.[0-9]+)?)\s+(.+)$/);
    if (!m) {
      throw new Fail(
        12,
        "CONTRAST scripts/a11y-contrast.allow line " +
          (i + 1) +
          " is not `<selector> <min-ratio> <reason>`: " +
          line,
      );
    }
    out.push({ selector: m[1], min: Number(m[2]), reason: m[3] });
  });
  return out;
}
const ALLOW = parseAllow(fs.readFileSync("/tmp/a11y-contrast.allow", "utf8"));
const CONTRAST_REPORT = process.env["A11Y_CONTRAST_REPORT"] === "1";
const PREFS_SET_DELAY_MS = Number(process.env["A11Y_PREFS_SET_DELAY_MS"] || "0");
/** Every AAA failure seen in a reporting run, grouped by class + color pair. */
const contrastReport = new Map();

// ---------------------------------------------------------------------------
// Small helpers over the page
// ---------------------------------------------------------------------------

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

/**
 * `pageerror` and console `error` messages seen since the last top-level
 * navigation. Populated by the listeners `main()` registers and cleared on
 * `framenavigated`, so a diagnostic printed after a `load()`/`reload()` is
 * about THIS document, not one three surfaces back.
 */
let recentPageIssues = [];

/**
 * The four things that turn "selector not found" into "here is what was
 * actually on screen" (#447 follow-up, mailroom#447): where the browser
 * really is, what the document really says, and whether it already told us
 * why. A bare "Waiting for selector … 60000ms exceeded" is exactly what this
 * lane printed the day main() grew the day-one setup wizard: the fixture had
 * built the desk fine, but the client had navigated itself to `#/setup` and
 * `#desk-grid` was never going to appear. `page.url()` alone would have
 * settled that in the first log line instead of a round trip.
 */
async function pageDiagnostics(page) {
  try {
    const info = await page.evaluate(() => ({
      url: window.location.href,
      title: document.title,
      body: ((document.body && document.body.innerText) || "").slice(0, 300),
    }));
    return (
      "page.url()=" +
      info.url +
      " document.title=" +
      JSON.stringify(info.title) +
      " body[0:300]=" +
      JSON.stringify(info.body) +
      " pageerrors_since_nav=" +
      JSON.stringify(recentPageIssues)
    );
  } catch (e) {
    return "diagnostics unavailable: " + (e && e.message ? e.message : String(e));
  }
}

/**
 * `page.waitForSelector`, with `pageDiagnostics` attached to the thrown error
 * on failure. Every caller in this file goes through this instead of the bare
 * puppeteer method, so a timeout NAMES ITSELF rather than costing whoever
 * reads CI a reproduction cycle to find out where the page actually was.
 */
async function waitForSelectorD(page, selector, opts) {
  try {
    return await page.waitForSelector(selector, opts);
  } catch (e) {
    const diag = await pageDiagnostics(page);
    e.message = e.message + " -- " + diag;
    throw e;
  }
}

/**
 * Waits for `probe` to answer truthily, and FAILS LOUDLY on exhaustion with what
 * it last saw. The same rule scripts/*.sh's `wait_for` follows: a bare loop that
 * falls through leaves the failure to surface somewhere unrelated, three
 * assertions later, describing the wrong thing.
 */
// `describe`, when given, is asked ONCE on timeout for what WAS there instead
// (#562). "still false" alone is how the accessibility lane's one flake
// (`messageOpens beside`) arrived with nothing to reason from: the wait could
// have seen "off" (a stale synced preference re-applied over the click —
// Shell.tsx applyServerPrefs runs on every record that arrives), "horizontal"
// (the remembered orientation, which this harness does not expect), or no
// attribute at all, and each is a different defect.
async function until(label, ms, probe, code = 11, describe = null) {
  const started = Date.now();
  let last;
  for (;;) {
    last = await probe();
    if (last) return last;
    if (Date.now() - started >= ms) {
      let saw = "";
      if (describe) {
        try {
          saw = "; observed " + (await describe());
        } catch (e) {
          saw = "; observing failed: " + (e && e.message ? e.message : String(e));
        }
      }
      throw new Fail(
        code,
        "NOSTEP " + label + ": still false after " + (Date.now() - started) + "ms" + saw,
      );
    }
    await sleep(120);
  }
}

/**
 * Every ClientPreferences/set the page sent, and what became of it (#658).
 *
 * The pane-layout flake arrived with `checkedRadio: null`, which read as "the
 * click never landed" and was nothing of the kind: that wait runs on the DESK,
 * after a reload, where the Settings radios are not in the DOM at all. What the
 * line could not say was whether the WRITE behind the click ever reached the
 * server — and a write the next reload aborted is a server still holding the old
 * value, which "SERVER WINS AT LOAD" (Shell.tsx applyServerPrefs) then puts back
 * on screen. So the harness keeps the record itself, from the browser's own
 * network events, and every pane-layout timeout prints it.
 */
const prefsWrites = [];
function watchPrefsWrites(page) {
  const find = (req) => prefsWrites.find((w) => w.req === req);
  page.on("request", (req) => {
    const body = req.method() === "POST" ? req.postData() || "" : "";
    if (body.indexOf('"ClientPreferences/set"') < 0) return;
    let patch = "?";
    try {
      const calls = JSON.parse(body).methodCalls || [];
      const set = calls.find((c) => c[0] === "ClientPreferences/set");
      patch = JSON.stringify(Object.values((set && set[1].update) || {})[0] || {});
    } catch (e) {
      patch = "unparsed";
    }
    prefsWrites.push({ req, at: Date.now(), patch, outcome: "pending" });
    if (prefsWrites.length > 40) prefsWrites.shift();
  });
  page.on("requestfinished", (req) => {
    const w = find(req);
    if (w) w.outcome = "HTTP " + (req.response() ? req.response().status() : "?");
  });
  page.on("requestfailed", (req) => {
    const w = find(req);
    if (w) w.outcome = "FAILED " + ((req.failure() && req.failure().errorText) || "?");
  });
}
function recentPrefsWrites() {
  const now = Date.now();
  return prefsWrites.slice(-6).map((w) => ({
    agoMs: now - w.at,
    patch: w.patch,
    outcome: w.outcome,
  }));
}

/** What the pane-layout waits report on timeout: the attribute the app actually
 * set, what the device remembered, which page it is on, the Settings radios
 * (ABSENT is not the same as UNCHECKED), and the preference writes the page
 * sent and what became of each. */
function describePaneLayout(page) {
  return async () => {
    const dom = await page.evaluate(() => {
      const radios = document.querySelectorAll('input[name="messageOpens"]');
      const checked = document.querySelector('input[name="messageOpens"]:checked');
      return {
        hash: location.hash,
        dataPaneLayout: document.documentElement.dataset["paneLayout"] ?? null,
        storedLayout: localStorage.getItem("mailroom.paneLayout"),
        storedBeside: localStorage.getItem("mailroom.paneLayout.beside"),
        // "absent" — Settings is not rendered (the waits after a reload run on
        // the desk); null — the radios exist and none is checked.
        checkedRadio: radios.length === 0 ? "absent" : checked ? checked.value : null,
      };
    });
    return JSON.stringify({ ...dom, prefsWrites: recentPrefsWrites() });
  };
}

/** Navigate by HASH, the way the app's own links do — no document reload, so the
 * client-side route change is the one under test. Used inside a surface and all
 * through the announcement script, where the point is that the ROUTE moved. */
async function gotoHash(page, hash) {
  await page.evaluate((h) => {
    window.location.hash = h;
  }, hash);
}

/**
 * Start a surface from a COLD DOCUMENT at `hash`.
 *
 * ⚠ EACH SURFACE IS RELOADED, AND THAT IS NOT CAUTION — the first version of this
 * file navigated by hash between surfaces and the attachment viewer never opened,
 * because the surface before it leaves a PINNED SENDER POPOVER on screen and
 * `location.hash = <the hash it already is>` fires no hashchange, so nothing tore
 * it down. puppeteer then clicked the popover instead of the attachment. A lint
 * pass that inherits the previous surface's overlays is linting something nobody
 * can name, and the failure it produces points at the wrong surface.
 *
 * `location.hash` first and `reload()` second, rather than `page.goto(url#hash)`:
 * a navigation that differs only in the fragment is a SAME-DOCUMENT navigation
 * and does not reload, which is exactly the trap above wearing a different hat.
 */
async function load(page, hash) {
  await page.evaluate((h) => {
    window.location.hash = h;
  }, hash);
  await settled(page, "reload " + hash, () => page.reload({ waitUntil: "networkidle2", timeout: 60000 }));
}

/**
 * Run a navigation and REFUSE a Chromium error page as its result, retrying a
 * bounded number of times.
 *
 * ⚠ THIS IS NOT LENIENCY ABOUT THE APP; IT IS ABOUT THE RUNNER. On a main push
 * run (2026-09-09, #502's second data point) the fixture stage had just built the
 * whole desk against http://mailroom:8080 and the very next reload landed on
 * `chrome-error://chromewebdata/` with ERR_ADDRESS_UNREACHABLE while three lanes
 * shared the runner's Docker networking. An app that renders nothing still fails
 * here — a real page that lacks the grid is not an error page, and every wait
 * below still has its own timeout — but a transient unreachable address costs a
 * few seconds and a printed line, not a red required check. Bounded: after
 * NAV_TRIES the last error page is reported with the URL, exactly as before.
 */
const NAV_TRIES = 5;
const NAV_RETRY_MS = 3000;
async function settled(page, what, nav) {
  for (let attempt = 1; ; attempt += 1) {
    let navErr = null;
    try {
      await nav();
    } catch (e) {
      navErr = e;
    }
    const url = page.url();
    const errorPage = url.startsWith("chrome-error://");
    if (!navErr && !errorPage) return;
    if (attempt >= NAV_TRIES) {
      if (navErr) throw navErr;
      throw new Error(what + ": Chromium error page after " + attempt + " attempts, url=" + url);
    }
    console.log("retry " + what + " attempt=" + attempt + " " + (navErr ? "error=" + String(navErr.message).slice(0, 120) : "url=" + url));
    await new Promise((r) => setTimeout(r, NAV_RETRY_MS));
  }
}

/** The desk is loaded when its grid exists and claims rows. `aria-rowcount > 0`
 * rather than "the element is present": an empty grid renders perfectly and every
 * assertion below it would then be about nothing (#131). */
async function waitForDesk(page) {
  await waitForSelectorD(page, "#desk-grid[role=grid]", { timeout: 60000 });
  await until(
    "desk grid has rows",
    60000,
    () =>
      page.evaluate(() => {
        const g = document.querySelector("#desk-grid");
        return g ? Number(g.getAttribute("aria-rowcount") || "0") > 0 : false;
      }),
    14,
  );
}

/** The accessible node for one selector, via puppeteer's own snapshot: role,
 * name, value and the states it serializes (selected, expanded, focused,
 * valuetext, valuemin/max). */
async function axSnapshot(page, selector) {
  const handle = await page.$(selector);
  if (!handle) return null;
  const snap = await page.accessibility.snapshot({ root: handle, interestingOnly: false });
  await handle.dispose();
  return snap;
}

/**
 * The same node through CDP, which carries the computed properties the snapshot
 * does not — `live`, `atomic`, `relevant`, `activedescendant`. That is what makes
 * "this is a polite live region" an assertion about the ACCESSIBILITY TREE rather
 * than about two attributes in the DOM.
 */
async function axCDP(cdp, selector) {
  const doc = await cdp.send("DOM.getDocument", { depth: -1 });
  const found = await cdp.send("DOM.querySelector", {
    nodeId: doc.root.nodeId,
    selector,
  });
  if (!found.nodeId) return null;
  const described = await cdp.send("DOM.describeNode", { nodeId: found.nodeId });
  const backend = described.node.backendNodeId;
  const tree = await cdp.send("Accessibility.getPartialAXTree", {
    nodeId: found.nodeId,
    fetchRelatives: false,
  });
  const node =
    (tree.nodes || []).find((n) => n.backendDOMNodeId === backend) ||
    (tree.nodes || [])[(tree.nodes || []).length - 1];
  if (!node) return null;
  const props = {};
  for (const p of node.properties || []) props[p.name] = p.value && p.value.value;
  return {
    role: node.role && node.role.value,
    name: node.name && node.name.value,
    value: node.value && node.value.value,
    // The computed description (aria-describedby), which CDP carries beside
    // the properties rather than among them (#796's revoke button says WHY it
    // is unavailable through it).
    description: node.description && node.description.value,
    ignored: node.ignored === true,
    props,
  };
}

/**
 * Wait for the toasts container to say something containing `needle`, and on
 * exhaustion FAIL WITH WHAT IT ACTUALLY SAID. An error toast is the client
 * answering the question; a bare timeout throws that answer away.
 */
async function untilToast(page, label, needle) {
  const started = Date.now();
  for (;;) {
    const txt = await page.evaluate(() => {
      const t = document.querySelector("div.toasts");
      return t ? t.textContent.replace(/\s+/g, " ").trim() : "";
    });
    if (txt.indexOf(needle) >= 0) return txt;
    if (Date.now() - started >= 20000) {
      throw new Fail(
        11,
        "NOSTEP " +
          label +
          ": no toast containing " +
          JSON.stringify(needle) +
          " after " +
          (Date.now() - started) +
          "ms; the toasts container says " +
          JSON.stringify(txt),
      );
    }
    await sleep(120);
  }
}

/** One transcript line per announcement step. The transcript IS the deliverable:
 * a reader must be able to see the sentence a screen reader would have been
 * given, not merely that a boolean held. */
function announce(step, node, live) {
  tally.announcements += 1;
  console.log(
    "announce " +
      step +
      " role=" +
      (node && node.role ? node.role : "-") +
      ' name="' +
      ((node && node.name) || "") +
      '" live="' +
      (live || "") +
      '"',
  );
}

// ---------------------------------------------------------------------------
// axe
// ---------------------------------------------------------------------------

/**
 * Inject axe.
 *
 * ⚠ NOT `page.addScriptTag`. The app ships `script-src 'self' '<one hash>'` with
 * no `unsafe-inline` and no `unsafe-eval` (cmd/mailroom appCSP), so an injected
 * inline <script> is BLOCKED — and so is an in-page `eval` of the source. What is
 * not subject to page CSP is CDP's own `Runtime.evaluate`, which is what
 * `page.evaluate(<string>)` compiles to. So the linter arrives through the
 * debugger, and `page.setBypassCSP` is deliberately NOT used: the shipped policy
 * stays exactly as shipped while it is being linted.
 */
async function injectAxe(page) {
  await page.evaluate(AXE_SOURCE);
  const v = await page.evaluate(() => (window.axe ? window.axe.version : null));
  if (!v) throw new Fail(2, "ERR axe did not define window.axe after injection");
  axeVersion = v;
}

const AXE_SHARED = {
  // The message body is a stranger's HTML in a sandboxed, opaque-origin frame:
  // axe cannot enter it and hostile-content-e2e.sh is what governs it.
  iframes: false,
  // Every rule's result, so a run can print its denominators.
  resultTypes: ["violations", "passes", "incomplete"],
};

async function axeAA(page, surface, theme, scope) {
  // `scope` (a selector) limits the run to one region, as axeContrastAAA's does.
  const res = await page.evaluate(
    (tags, shared, scope) =>
      window.axe
        .run(scope ? { include: [[scope]] } : document, Object.assign({}, shared, { runOnly: { type: "tag", values: tags } }))
        .then((r) => ({
          violations: r.violations.map((v) => ({
            id: v.id,
            count: v.nodes.length,
            help: v.help,
            targets: v.nodes.slice(0, 4).map((n) => String(n.target[0])),
          })),
          passes: r.passes.length,
          incomplete: r.incomplete.length,
        })),
    AA_TAGS,
    AXE_SHARED,
    scope || null,
  );
  tally.axeRuns += 1;
  tally.passes += res.passes;
  tally.incomplete += res.incomplete;
  let total = 0;
  for (const v of res.violations) {
    total += v.count;
    console.log("axe " + surface + " " + theme + " " + v.id + " " + v.count);
    for (const t of v.targets) console.log("axe     ↳ " + t);
  }
  // ⚠ THE DENOMINATOR IS PRINTED ON EVERY RUN. `violations=0` with `passes=0` is
  // axe having examined nothing — a linter that did not run reads exactly like a
  // clean surface, which is the whole shape of #131.
  console.log(
    "axe " +
      surface +
      " " +
      theme +
      " violations=" +
      total +
      " passes=" +
      res.passes +
      " incomplete=" +
      res.incomplete,
  );
  if (res.passes === 0) {
    throw new Fail(
      6,
      "AXE no-rule-passed on " +
        surface +
        "/" +
        theme +
        " — axe reported zero passes, so `violations=0` is not evidence of anything",
    );
  }
  if (total > 0) {
    throw new Fail(
      6,
      "AXE " + res.violations.map((v) => v.id).join(",") + " on " + surface + "/" + theme,
    );
  }
}

/**
 * The AAA contrast pass, separately — and it HAS to be separate.
 * `color-contrast-enhanced` is tagged wcag2aaa/wcag146, so under a
 * `runOnly: {type:"tag", values:[…AA…]}` it is filtered out of the rule set
 * BEFORE `rules: {enabled:true}` is consulted: enabling it in the AA run would
 * have looked like it worked and measured nothing.
 */
async function axeContrastAAA(page, surface, theme, scope) {
  // `scope` (a selector) limits the run to one region, for a step whose page also
  // shows chrome other steps own; without it the whole document is measured.
  const res = await page.evaluate(
    (shared, allow, scope) =>
      window.axe
        .run(
          scope ? { include: [[scope]] } : document,
          Object.assign({}, shared, {
            runOnly: { type: "rule", values: ["color-contrast-enhanced"] },
            // The node axe actually measured, not a re-query of its selector
            // afterwards. A surface that is still rendering (the sender popover
            // adds sections as its data arrives) can replace the element between
            // the run and the lookup; the selector then resolves to nothing and
            // an allowlisted element was reported as an unlisted failure.
            elementRef: true,
          }),
        )
        .then((r) => {
          const out = { passes: 0, incomplete: 0, nodes: [] };
          for (const p of r.passes) out.passes += p.nodes.length;
          for (const i of r.incomplete) out.incomplete += i.nodes.length;
          for (const v of r.violations) {
            for (const n of v.nodes) {
              const sel = String(n.target[0]);
              const data = (n.any && n.any[0] && n.any[0].data) || {};
              let el = n.element || null;
              if (!el) {
                try {
                  el = document.querySelector(sel);
                } catch (e) {
                  el = null;
                }
              }
              let hit = null;
              if (el) {
                for (const a of allow) {
                  try {
                    if (el.matches(a.selector)) {
                      hit = a;
                      break;
                    }
                  } catch (e) {
                    /* a malformed selector is caught by the parser, not here */
                  }
                }
              }
              out.nodes.push({
                selector: sel,
                // The GROUPING KEY for a reporting run: what this element IS,
                // rather than where it happens to sit in a virtualised list. The
                // nth-child paths axe emits are unusable as allowlist entries —
                // they name row 4 of section 3 on one particular desk.
                tag: el ? el.tagName.toLowerCase() : "?",
                classes: el ? String(el.className || "") : "",
                fg: data.fgColor || null,
                bg: data.bgColor || null,
                ratio: typeof data.contrastRatio === "number" ? data.contrastRatio : null,
                allowedBy: hit ? hit.selector : null,
                min: hit ? hit.min : null,
                reason: hit ? hit.reason : null,
              });
            }
          }
          return out;
        }),
    AXE_SHARED,
    ALLOW,
    scope || null,
  );
  tally.axeRuns += 1;

  const denied = [];
  const belowFloor = [];
  for (const n of res.nodes) {
    if (CONTRAST_REPORT) {
      const key =
        n.tag + "." + n.classes.split(/\s+/).join(".") + "  " + n.fg + " on " + n.bg;
      const prev = contrastReport.get(key);
      const ratio = n.ratio === null ? 0 : n.ratio;
      if (!prev) {
        contrastReport.set(key, { min: ratio, count: 1, example: n.selector });
      } else {
        prev.count += 1;
        if (ratio < prev.min) prev.min = ratio;
      }
      continue;
    }
    if (n.allowedBy === null) {
      denied.push(n);
      continue;
    }
    if (n.ratio !== null && n.ratio < n.min) {
      belowFloor.push(n);
      continue;
    }
    tally.contrastAllowed += 1;
  }
  for (const n of denied) {
    console.log(
      "aaa " +
        surface +
        " " +
        theme +
        " DENIED " +
        n.selector +
        " ratio=" +
        n.ratio +
        " tag=" +
        n.tag +
        ' class="' +
        n.classes +
        '" ' +
        n.fg +
        " on " +
        n.bg,
    );
  }
  for (const n of belowFloor) {
    console.log(
      "aaa " +
        surface +
        " " +
        theme +
        " BELOW-FLOOR " +
        n.selector +
        " ratio=" +
        n.ratio +
        " floor=" +
        n.min +
        " (" +
        n.allowedBy +
        ")",
    );
  }
  console.log(
    "aaa " +
      surface +
      " " +
      theme +
      " enhanced_failures=" +
      res.nodes.length +
      " allowed=" +
      (res.nodes.length - denied.length - belowFloor.length) +
      " denied=" +
      denied.length +
      " below_floor=" +
      belowFloor.length +
      " passes=" +
      res.passes +
      " incomplete=" +
      res.incomplete +
      (CONTRAST_REPORT ? " (REPORT ONLY - nothing gated)" : ""),
  );
  if (denied.length > 0) {
    throw new Fail(
      12,
      "CONTRAST " +
        denied[0].selector +
        " on " +
        surface +
        "/" +
        theme +
        " at " +
        denied[0].ratio +
        ":1 — not named in scripts/a11y-contrast.allow",
    );
  }
  if (belowFloor.length > 0) {
    throw new Fail(
      12,
      "CONTRAST " +
        belowFloor[0].allowedBy +
        " on " +
        surface +
        "/" +
        theme +
        " fell to " +
        belowFloor[0].ratio +
        ":1, below its own floor of " +
        belowFloor[0].min +
        ":1 in scripts/a11y-contrast.allow",
    );
  }
}

/** What a reporting run prints at the end: one line per class + color pair, with
 * the WORST ratio seen for it — which is the number an allowlist entry's floor has
 * to sit at or below. */
function printContrastReport() {
  if (!CONTRAST_REPORT) return;
  console.log("--- AAA contrast candidates (worst ratio per class + colour pair)");
  const rows = [...contrastReport.entries()].sort((a, b) => a[1].min - b[1].min);
  for (const [key, v] of rows) {
    console.log(
      "aaacand min=" + v.min.toFixed(2) + " n=" + v.count + " " + key + "  e.g. " + v.example,
    );
  }
  console.log("aaacand groups=" + rows.length);
}

// ---------------------------------------------------------------------------
// The themes
// ---------------------------------------------------------------------------
//
// THROUGH THE APP'S OWN CONTROL, not by writing `data-theme` from outside, and
// that is not fussiness: app/ui/Shell.tsx's `applyServerPrefs` says "SERVER WINS
// AT LOAD" — the stored ClientPreferences theme is re-applied over whatever
// localStorage held. A lane that set localStorage (or the attribute) would be
// racing that, and a pass that silently linted the light palette while claiming
// "dark" is worse than no pass at all. So each theme is chosen the way a user
// chooses it: the radio in Settings › Appearance, which writes both.
const THEMES = [
  { name: "light", pick: "light", expect: "light", media: null },
  { name: "dark", pick: "dark", expect: "dark", media: null },
  // "system" with the OS asking for dark: the third state, which is a different
  // code path (matchMedia, plus prefs.ts's watchSystemTheme).
  { name: "system-dark", pick: "system", expect: "dark", media: "dark" },
];

/**
 * Click a synced Appearance control and wait until the SERVER holds the value
 * (#658), not merely the screen.
 *
 * ⚠ THE ATTRIBUTE IS NOT THE WRITE. Every one of these controls applies locally
 * first and writes upward second (AppearanceRow.tsx, Shell.tsx setPaneLayout),
 * so `data-pane-layout="off"` is true the instant the click lands, while the
 * `ClientPreferences/set` is still on its way. The steps that follow RELOAD the
 * page (each surface starts from a cold document), a reload takes an unanswered
 * request down with the old document, and at load the server wins
 * (Shell.tsx applyServerPrefs): the device goes back to whatever the server
 * still holds. That is #658's line — "the pane took the screen: still false",
 * pane `vertical`, after a Focused click that had shown `off` moments earlier —
 * and it is reproduced on demand by holding every set back
 * (`A11Y_PREFS_SET_DELAY_MS`, which the lane sets on purpose).
 *
 * So the response is armed BEFORE the click (a fast server can answer before a
 * listener attached afterwards exists), matched on the field AND the value so
 * an earlier write of the same field cannot stand in for it, and its body is
 * read: a set the server refused by name is not a saved preference either.
 *
 * A radio that is ALREADY checked fires no change and writes nothing; waiting
 * for a write there would hang on a request nobody sends, so it is skipped —
 * and that is safe only because every earlier write went through here, so the
 * device's checked radio is the server's value.
 */
async function clickAndSave(page, sel, field, value) {
  const writes = await page.$eval(
    sel,
    (el) => !(el instanceof HTMLInputElement && el.type === "radio" && el.checked),
  );
  const needle = JSON.stringify(field) + ":" + JSON.stringify(value);
  const saved = writes
    ? page.waitForResponse(
        (r) => {
          const body = r.request().method() === "POST" ? r.request().postData() || "" : "";
          return body.indexOf('"ClientPreferences/set"') >= 0 && body.indexOf(needle) >= 0;
        },
        { timeout: 30000 },
      )
    : null;
  // Observed even if the click below throws, so a failed step cannot leave an
  // unhandled rejection behind to kill the process with a different message.
  if (saved) saved.catch(() => {});
  await page.click(sel);
  if (!saved) return;
  let res;
  try {
    res = await saved;
  } catch (e) {
    throw new Fail(
      11,
      "NOSTEP the " + field + "=" + JSON.stringify(value) + " write was never answered (" +
        (e && e.message ? e.message : String(e)) + "); prefsWrites " +
        JSON.stringify(recentPrefsWrites()),
    );
  }
  let set = null;
  try {
    const body = await res.json();
    set = ((body && body.methodResponses) || []).find((m) => m[2] === "set") || null;
  } catch (e) {
    set = null;
  }
  const updated = set && set[0] === "ClientPreferences/set" && set[1] && set[1].updated;
  if (!res.ok() || !updated || Object.keys(updated).length === 0) {
    throw new Fail(
      11,
      "NOSTEP the server did not take " + field + "=" + JSON.stringify(value) + ": HTTP " +
        res.status() + " " + JSON.stringify(set),
    );
  }
}

async function chooseTheme(page, theme) {
  if (theme.media) {
    await page.emulateMediaFeatures([
      { name: "prefers-color-scheme", value: theme.media },
    ]);
  } else {
    await page.emulateMediaFeatures([{ name: "prefers-color-scheme", value: "light" }]);
  }
  await gotoHash(page, "#/settings/appearance");
  const sel = '#setting-body-appearance input[name="theme"][value="' + theme.pick + '"]';
  await waitForSelectorD(page, sel, { timeout: 30000 });
  await clickAndSave(page, sel, "theme", theme.pick);
  await until(
    "theme " + theme.name + " applied",
    20000,
    () =>
      page.evaluate((want) => document.documentElement.dataset["theme"] === want, theme.expect),
    13,
  );
  await gotoHash(page, "#/inbox/all");
  await waitForDesk(page);
  const applied = await page.evaluate(() => document.documentElement.dataset["theme"]);
  if (applied !== theme.expect) {
    throw new Fail(
      13,
      "NOTHEME " + theme.name + " resolved to " + applied + ", want " + theme.expect,
    );
  }
  console.log("theme " + theme.name + " data-theme=" + applied);
}

/**
 * The row layout and the text size (#514), through the SAME Appearance controls
 * a user would use, and for `chooseTheme`'s reason restated: both are synced
 * `ClientPreferences` fields, and `applyServerPrefs` re-applies the stored value
 * over whatever localStorage held. A lane that wrote `data-row-layout` from
 * outside would be racing that, and a pass that linted the single-line desk
 * while its lines said "multiline" is worse than no pass at all.
 *
 * Each one WAITS FOR THE ATTRIBUTE rather than for a timeout: the write goes
 * through a JMAP round trip, and a fixed sleep is how a lane starts linting the
 * previous state.
 */
async function chooseRowLayout(page, value) {
  await gotoHash(page, "#/settings/appearance");
  const sel = '#setting-body-appearance input[name="rowLayout"][value="' + value + '"]';
  await waitForSelectorD(page, sel, { timeout: 30000 });
  await clickAndSave(page, sel, "rowLayout", value);
  await until("row layout " + value, 20000, () =>
    page.evaluate((want) => document.documentElement.dataset["rowLayout"] === want, value),
  );
  await gotoHash(page, "#/inbox/all");
  await waitForDesk(page);
}

/** The five-step control (a radio group), clicked
 *  because a click is what puppeteer can do without inventing a drag. The
 *  slider's own keyboard behavior is unit-tested (web/src/app/
 *  prefs.readingComfort.test.ts); what this lane is for is the RESULT. */
async function chooseTextSize(page, size) {
  await gotoHash(page, "#/settings/appearance");
  const sel = '#setting-body-appearance input[name="textSize"][value="' + size + '"]';
  await waitForSelectorD(page, sel, { timeout: 30000 });
  await clickAndSave(page, sel, "textSize", size);
  await until("text size " + size, 20000, () =>
    page.evaluate((want) => document.documentElement.dataset["textSize"] === want, size),
  );
  await gotoHash(page, "#/inbox/all");
  await waitForDesk(page);
}

/** Beside vs focused, through the same radio group, for the same reason. */
async function chooseMessageOpens(page, value) {
  await gotoHash(page, "#/settings/appearance");
  const sel = '#setting-body-appearance input[name="messageOpens"][value="' + value + '"]';
  await waitForSelectorD(page, sel, { timeout: 30000 });
  await clickAndSave(page, sel, "messageOpens", value);
  await until("messageOpens " + value, 20000, () =>
    page.evaluate(
      (want) =>
        document.documentElement.dataset["paneLayout"] ===
        (want === "focused" ? "off" : "vertical"),
      value,
    ),
    11,
    describePaneLayout(page),
  );
  await gotoHash(page, "#/inbox/all");
  await waitForDesk(page);
}

// ---------------------------------------------------------------------------
// The surfaces
// ---------------------------------------------------------------------------
//
// Each one is opened the way a user opens it — a hash the rail links to, or the
// key/button that reveals it — and each WAITS FOR ITS OWN LANDMARK before axe
// runs. Waiting for a fixed number of milliseconds is how a lane starts linting
// the previous surface.

const SURFACES = [
  {
    // THE DAY-ONE WIZARD (#446), audited as a surface in its own right — it is a
    // real screen a fresh login sees, not a modal over the desk (App.tsx: `setup
    // ? <SetupRoute /> : ...`). Reached by NAVIGATING TO `#/setup` explicitly
    // rather than by racing the auto-open gate: the fixture stage marks
    // `setupCompletedAt` before this script ever launches a browser (see the
    // fixture stage in scripts/a11y-e2e.sh), which is what lets every OTHER
    // surface below load straight to `#desk-grid` instead of dying behind the
    // wizard the way this lane did the day main() grew it (mailroom#447 follow-
    // up: `ERR Waiting for selector #desk-grid[role=grid] failed`, because the
    // fixture user's DeskPreferences had never been told setup was done).
    // `#/setup` renders the wizard NO MATTER what `setupCompletedAt` says — it is
    // a plain route, not gated by `shouldOpenSetup` (App.tsx: `const setup =
    // route.page === "setup"`) — which is exactly what "Run setup again" from
    // Settings relies on, so this is the same surface a user reaches by hand.
    name: "setup-wizard",
    async open(page) {
      await load(page, "#/setup");
      await waitForSelectorD(page, 'section.setup[aria-labelledby="setup-title"]', {
        timeout: 30000,
      });
      // Step 1's own report, so axe lints the loaded wizard rather than the
      // "Loading…" status placeholder every step starts on.
      await waitForSelectorD(page, "p.setup-lead", { timeout: 30000 });
    },
  },
  {
    // THE ALL TAB (#151): every area's mail under non-interactive labels, one
    // line, then every drawer.
    name: "desk-all",
    async open(page) {
      await load(page, "#/inbox/all");
      await waitForDesk(page);
    },
  },
  {
    // SAVED SEARCHES ABOVE THE LIST (ADR-069): open ones with mail, one that finds
    // nothing and a folded one, side by side. Then that they are kept and stay current.
    name: "inbox-searches",
    async open(page) {
      await inboxSearches(page, true);
      await load(page, "#/inbox/all");
      await waitForDesk(page);
      await untilBlocks(page, "the blocks have their mail", (b) => b.length === 4 && b[0].rows === 1 && b[1].rows === 3 && b[2].note !== "" && !b[3].open);
    },
    async after(page) {
      await inboxSearchesAreKept(page);
      await inboxSearches(page, false);
    },
  },
  {
    name: "inbox-searches-phone",
    async open(page) {
      await inboxSearches(page, true);
      await page.setViewport({ width: 390, height: 844, isMobile: true, hasTouch: true });
      await load(page, "#/inbox/all");
      await waitForDesk(page);
      await untilBlocks(page, "every block is closed on a phone and has its count", (b) => b.length === 4 && b.every((x) => !x.open) && b[0].count === "2 messages");
      await page.click(".inbox-block:nth-of-type(1) [aria-expanded]");
      await untilBlocks(page, "one opens in place", (b) => b[0].open && b[0].rows === 1);
      const wide = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      if (wide > 0) throw new Fail(21, "INBOXSEARCHES the phone page is " + wide + "px wider than the screen");
    },
    async after(page) {
      await page.setViewport(DESKTOP_SIZE);
      await inboxSearches(page, false);
    },
  },
  {
    // THE TAB ROW ON ITS OWN (#151): All selected, the row focused, so axe
    // lints the tablist, its tabs' names and the dimmed tab (an area with
    // nothing above the line and an empty drawer) in every theme.
    name: "desk-tabs",
    async open(page) {
      await load(page, "#/inbox/all");
      await waitForDesk(page);
      await waitForSelectorD(page, '.desk-tabs[role="tablist"] [role="tab"][aria-selected="true"]', {
        timeout: 30000,
      });
      await page.evaluate(() => document.querySelector('.desk-tabs [role="tab"][aria-selected="true"]').focus());
    },
  },
  {
    // AN AREA'S TAB SHOWING THE LINE AND ITS DRAWER (#151): the fixture's drawer
    // area, whose rows are drawn BELOW the line in the same grid.
    name: "desk-area-line-drawer",
    async open(page) {
      await openFixtureDrawerTab(page);
    },
  },
  {
    name: "tray",
    async open(page) {
      await load(page, "#/tray");
      await waitForSelectorD(page, "#tray-grid[role=grid]", { timeout: 30000 });
    },
  },
  {
    name: "all-mail",
    async open(page) {
      await load(page, "#/all");
      await waitForSelectorD(page, "ul.messages", { timeout: 30000 });
      await until("all-mail has rows", 30000, () =>
        page.evaluate(() => document.querySelectorAll("ul.messages > li").length > 0),
      );
    },
  },
  {
    name: "settings",
    async open(page) {
      await load(page, "#/settings");
      await waitForSelectorD(page, '.settings-page', { timeout: 30000 });
    },
  },
  {
    name: "settings-section-open",
    async open(page) {
      await load(page, "#/settings/appearance");
      await waitForSelectorD(page, "#setting-body-appearance input[name='theme']", {
        timeout: 30000,
      });
    },
  },
  // OFFLINE READING (ADR-059): the switch, its explanation and the stored-count
  // line, in all three themes.
  {
    name: "settings-offline",
    async open(page) {
      await load(page, "#/settings/offline");
      await waitForSelectorD(page, "#setting-body-offline input[type=checkbox]", { timeout: 30000 });
      await until("settings-offline: the stored line has been read", 30000, () =>
        page.evaluate(() => {
          const el = document.querySelector("[data-testid=offline-stored]");
          return !!el && el.textContent.trim() !== "";
        }),
      );
    },
  },
  // SEARCH INSIDE ATTACHMENTS (ADR-058 §9): the switch, what it does, what is never
  // searched and the progress line, in all three themes. The progress line is the
  // server's answer to AttachmentSearch/getStatus, so waiting for it proves the
  // method is declared and answered, not only that the box draws.
  {
    name: "settings-search",
    async open(page) {
      await load(page, "#/settings/search");
      await waitForSelectorD(page, "#setting-body-search input[type=checkbox]", { timeout: 30000 });
      await until("settings-search: the progress line has been read", 30000, () =>
        page.evaluate(() => {
          const el = document.querySelector("[data-testid=attachment-search-progress]");
          return !!el && el.textContent.trim() !== "";
        }),
      );
    },
  },
  // THE SETTINGS PAGE'S SECTIONS (v1.105 beta 3, #30): one section from each of the
  // five groups, each audited in all three themes. This (`settings`) is the page
  // with its default section and the section column; `settings-section-open`
  // (Appearance) is the "This device" group; the four below are Sorting (the Areas
  // table, and Rules and filters with its two tabs), Accounts, Privacy and
  // security, and Data.
  {
    name: "settings-areas",
    async open(page) {
      await load(page, "#/settings/areas");
      await waitForSelectorD(page, ".settings-page .areas-table tbody tr", { timeout: 30000 });
    },
  },
  // Labels: the same table, with Rename and Delete on every row.
  {
    name: "settings-labels",
    async open(page) {
      await load(page, "#/settings/labels");
      await waitForSelectorD(page, ".settings-page .labels-table tbody tr", { timeout: 30000 });
    },
  },
  {
    name: "settings-rules",
    async open(page) {
      await load(page, "#/settings/rules");
      await waitForSelectorD(page, '.settings-page .rules-and-filters', { timeout: 30000 });
    },
  },
  {
    name: "settings-server-filters",
    async open(page) {
      await serverFiltersFill(page);
    },
  },
  {
    name: "settings-identities",
    async open(page) {
      await load(page, "#/settings/identities");
      await waitForSelectorD(page, ".settings-page #setting-body-identities", { timeout: 30000 });
    },
  },
  {
    name: "settings-senders-section",
    async open(page) {
      await load(page, "#/settings/senders");
      await waitForSelectorD(page, ".settings-page #setting-body-senders", { timeout: 30000 });
    },
  },
  {
    name: "settings-reading-section",
    async open(page) {
      await load(page, "#/settings/reading");
      await waitForSelectorD(page, ".settings-page #setting-body-reading", { timeout: 30000 });
    },
  },
  // The calendar, on the real calendar server of a11y-e2e.sh. It is connected by the first of
  // these and removed by the last, so every other surface is linted without one.
  {
    name: "calendar-week",
    async open(page) {
      await calendars(page, true);
      await openCalendar(page, "week");
    },
  },
  {
    name: "calendar-month",
    async open(page) {
      await openCalendar(page, "month");
    },
  },
  {
    name: "calendar-agenda",
    async open(page) {
      await openCalendar(page, "agenda");
    },
  },
  {
    name: "calendar-event",
    async open(page) {
      await openCalendar(page, "agenda");
      await clickNamed(page, ".cal-event", "Budget review");
      await untilPage(page, "the event has its guests", () => /alice@example\.com/.test(document.querySelector(".cal-details .cal-guests")?.textContent ?? ""));
    },
  },
  {
    // With what is wrong said, and then an event that is added and deleted again.
    name: "calendar-form",
    async open(page) {
      await openCalendar(page, "agenda");
      await clickNamed(page, "button", "New event");
      await waitForSelectorD(page, ".cal-form", { timeout: 30000 });
      await clickNamed(page, ".cal-form button", "Save");
      await untilPage(page, "the form says what is missing", () => /Give the event a title/.test(document.querySelector(".cal-form [role=alert]")?.textContent ?? ""));
    },
    async after(page) {
      await page.type(".cal-form input[type=text], .cal-form input:not([type])", "Added by the check");
      await clickNamed(page, ".cal-form button", "Save");
      const there = () => [...document.querySelectorAll(".cal-event")].some((b) => /Added by the check/.test(b.textContent));
      await untilPage(page, "the new event is in the calendar", there);
      await openCalendar(page, "agenda");
      await clickNamed(page, ".cal-event", "Added by the check");
      await untilPage(page, "it can be deleted", () => [...document.querySelectorAll(".cal-details button")].some((b) => b.textContent.trim() === "Delete"));
      await clickNamed(page, ".cal-details button", "Delete");
      await untilPage(page, "it asks first", () => /It is deleted from Home/.test(document.querySelector(".cal-details [role=group]")?.textContent ?? ""));
      await clickNamed(page, ".cal-details [role=group] button", "Delete");
      await untilPage(page, "the event is gone", () => ![...document.querySelectorAll(".cal-event")].some((b) => /Added by the check/.test(b.textContent)));
    },
  },
  {
    name: "calendar-phone",
    async open(page) {
      await page.setViewport({ width: 390, height: 844, isMobile: true, hasTouch: true });
      await openCalendar(page, "month");
      const wide = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      if (wide > 0) throw new Fail(21, "CALENDAR the phone page is " + wide + "px wider than the screen");
    },
    async after(page) {
      await page.setViewport(DESKTOP_SIZE);
    },
  },
  {
    name: "calendar-beside-inbox",
    async open(page) {
      await page.setViewport({ width: 1920, height: 1000 });
      await load(page, "#/inbox/all");
      await waitForDesk(page);
      await untilPage(page, "the next days are beside the Inbox", () => /Dentist/.test(document.querySelector(".cal-beside")?.textContent ?? ""));
    },
    async after(page) {
      await page.setViewport(DESKTOP_SIZE);
    },
  },
  {
    name: "calendar-settings",
    async open(page) {
      await load(page, "#/settings/calendars");
      await waitForSelectorD(page, ".settings-page #setting-body-calendars", { timeout: 30000 });
      await untilPage(page, "the calendars are listed", () => /Work/.test(document.querySelector("#setting-body-calendars")?.textContent ?? ""));
    },
    async after(page) {
      await calendars(page, false);
    },
  },
  // AI help in use: a11y-e2e.sh runs a stand-in model with fixed answers. Each surface
  // turns AI help on and off again, so every other one is linted without it.
  {
    name: "ai-help-summary",
    async open(page) {
      await aiHelp(page, true);
      await load(page, "#/all?m=" + FIX.folded.openId);
      await askFor(page, ".thread-body > .ask", "Summarize conversation", ".ask-points li");
    },
    after: (page) => aiHelp(page, false),
  },
  {
    name: "ai-help-dates",
    async open(page) {
      await aiHelp(page, true);
      await load(page, "#/all?m=" + FIX.folded.openId);
      await askFor(page, ".message .ask", "Find dates", ".ask-answer .ask-day input");
    },
    after: (page) => aiHelp(page, false),
  },
  {
    name: "ai-help-corrections",
    async open(page) {
      await aiHelp(page, true);
      await openComposeWith(page, async () => {
        await page.click("section.compose .editor-surface");
        await page.keyboard.type("I think teh plan are good.");
        await askFor(page, "section.compose .ask", "Check my text", ".ask-change del");
      });
    },
    async after(page) {
      // Accepting one change puts it in the editor and leaves the other undecided.
      await pressIn(page, "section.compose .ask-points", "Make this change");
      await until(
        "one correction is in the draft",
        15000,
        () =>
          page.evaluate(
            () =>
              document.querySelector("section.compose .editor-surface").textContent.includes("I think the plan are good.") &&
              document.querySelectorAll("section.compose .ask-change").length === 1,
          ),
        21,
        () => page.evaluate(() => document.querySelector("section.compose .editor-surface").textContent),
      );
      await aiHelp(page, false);
    },
  },
  {
    name: "ai-help-search",
    async open(page) {
      await aiHelp(page, true);
      await load(page, "#/search/" + encodeURIComponent("mail about the Grand opening"));
      await askFor(page, ".ask", "Read this as a question", ".ask-part");
    },
    after: (page) => aiHelp(page, false),
  },
  // AI help (ADR-068), in Settings: the page, and the question before an outside
  // company may be sent mail.
  {
    name: "settings-ai-help",
    async open(page) {
      await load(page, "#/settings/ai-help");
      await waitForSelectorD(page, ".settings-page .ai-help-state", { timeout: 30000 });
    },
  },
  {
    name: "settings-ai-help-question",
    async open(page) {
      await load(page, "#/settings/ai-help");
      await waitForSelectorD(page, ".settings-page .ai-help-state", { timeout: 30000 });
      await page.focus(".ai-help-models > li:nth-of-type(2) button");
      await page.keyboard.press("Enter");
      await waitForSelectorD(page, '.ai-help [role="dialog"]', { timeout: 30000 });
    },
  },
  {
    // YOUR OWN SHORTCUTS (#369), with a refusal showing. Then the point of the page:
    // a new key for Archive is the key the sheet prints, and Reset undoes it.
    name: "settings-keyboard-section",
    async open(page) {
      const row = '.settings-page [data-command="mail.archive"]';
      const shown = () => page.evaluate((s) => document.querySelector(s + " kbd")?.textContent ?? "", row);
      await load(page, "#/settings/keyboard");
      await waitForSelectorD(page, row, { timeout: 30000 });
      await page.focus(row + " button");
      await page.keyboard.press("Enter");
      await page.keyboard.press("y");
      await until("settings-keyboard: Archive is y", 30000, async () => (await shown()) === "y");
      await gotoHash(page, "#/settings/shortcuts");
      await until("settings-keyboard: the sheet prints y for Archive", 30000, () =>
        page.evaluate(() =>
          [...document.querySelectorAll(".sheet .shortcut")].some(
            (r) => r.querySelector("dt")?.textContent === "y" && r.querySelector("dd")?.textContent?.startsWith("Archive"),
          ),
        ),
      );
      await gotoHash(page, "#/settings/keyboard");
      await waitForSelectorD(page, row, { timeout: 30000 });
      await page.focus(row + " button:last-of-type");
      await page.keyboard.press("Enter");
      await until("settings-keyboard: Archive is e again", 30000, async () => (await shown()) === "e");
      await page.focus(row + " button");
      await page.keyboard.press("Enter");
      await page.keyboard.press("s");
      await waitForSelectorD(page, row + ' [role="alert"]', { timeout: 30000 });
    },
  },
  {
    name: "settings-cleanup-section",
    async open(page) {
      await load(page, "#/settings/cleanup");
      await waitForSelectorD(page, ".settings-page #setting-body-cleanup", { timeout: 30000 });
    },
  },
  {
    name: "compose",
    async open(page) {
      await load(page, "#/inbox/all");
      await waitForDesk(page);
      // `c` — the key, not the URL, so the shell's own chain is what opens it.
      await page.keyboard.press("c");
      await waitForSelectorD(page, 'section.compose[role="dialog"]', { timeout: 30000 });
      await waitForEditor(page);
    },
  },
  {
    // THE COMPOSER'S COLOR PALETTES AND FONT LIST (ADR-051 beta 2). Each is the
    // formatting bar with one control IN USE: the palette is a row of named
    // swatches that exists only while open, and the font select is focused (a
    // native list is drawn by the browser, outside the DOM axe reads). The
    // plain "compose" surface above has them CLOSED, so on its own it would pass
    // for a palette that violated every rule.
    name: "compose-text-colour-palette",
    async open(page) {
      await openComposeWith(page, async () => {
        await composerClick(page, "Text color");
        await waitForSelectorD(page, 'section.compose .editor-palette[role="group"] button.editor-swatch', { timeout: 30000 });
      });
    },
  },
  {
    name: "compose-highlight-palette",
    async open(page) {
      await openComposeWith(page, async () => {
        await composerClick(page, "Highlight color");
        await waitForSelectorD(page, 'section.compose .editor-palette[role="group"] button.editor-swatch', { timeout: 30000 });
      });
    },
  },
  {
    // THE TEXT STYLE MENU, open: font and size in one menu (#162). The menu is a
    // role=menu of radios, which axe judges only while it is on screen.
    name: "compose-text-style-menu",
    async open(page) {
      await openComposeWith(page, async () => {
        await page.click('section.compose .editor-toolbar button[data-tool="textStyle"]');
        await waitForSelectorD(page, 'section.compose .editor-toolbar [role="menu"] [role="menuitemradio"]', { timeout: 30000 });
      });
    },
  },
  {
    // THE MORE MENU, open (#162): strike, code, picture, table, clear formatting ...
    name: "compose-more-menu",
    async open(page) {
      await openComposeWith(page, async () => {
        await composerMoreOpen(page);
      });
    },
  },
  {
    // THE COMPOSER WITH A TABLE IN IT (ADR-051 beta 4). The plain "compose" surface
    // has no table, so on its own it would pass for a table that violated every
    // rule: cells with text (a header row and body cells), the table controls
    // available, and the cursor in a cell.
    name: "compose-table",
    async open(page) {
      await openComposeWith(page, async () => {
        await insertTableWithText(page, [["Item", "Qty"], ["Apple", "3"]]);
      });
    },
  },
  {
    // A REPLY TO A REAL ESP NEWSLETTER, THE ORIGINAL KEPT AS IT ARRIVED (ADR-051
    // section 8, #456). The fixture newsletter is 640 px of nested presentation
    // tables, a remote logo, a 1x1 tracking pixel and an inline hero picture, which
    // is the shape of mail a reply is most often made to. The editor holds only the
    // user's text; below it the original is a read-only preview in the reader's own
    // frame, with Remove the original. This surface measures that composer (axe AA
    // and AAA, light and dark, run on it by the loop around every surface). Not
    // typed in and not saved (a draft would thread onto the newsletter and every
    // later surface would measure two messages): the save is checked by
    // quotedReplyCarry, last.
    name: "compose-reply-quoted-newsletter",
    async open(page) {
      await load(page, "#/inbox/all?compose=reply:" + FIX.newsletter.id);
      await waitForSelectorD(page, 'section.compose[role="dialog"]', { timeout: 30000 });
      await waitForEditor(page);
      await waitForQuote(page);
    },
    async after(page) {
      const bad = [
        ...(await quoteChecks(page, "section.compose .editor-surface")),
        ...(await previewChecks(page, null)),
        ...(await writableChecks(page)),
      ];
      if (bad.length) throw new Fail(33, "COMPOSER original of the newsletter: " + bad.join("; "));
      tally.quote += 1;
    },
  },
  {
    // A COMPOSER REACHED BY RELOAD (#612). The surface above opens the composer
    // with a keypress on a page whose session is long established — the warm
    // path — and it stayed green for the whole time a RELOAD onto a composer URL
    // hung on "Opening…" for ever: the composer mounted before the session
    // existed, its one read failed "not connected", and nothing asked again.
    // A forward takes the same fetch path a resumed draft does (both need the
    // body), and the fixture has one, so this needs no draft to be created. The
    // waiting line is a plain `section.compose` with no dialog role; only the
    // real composer matches, so this wait IS the assertion.
    name: "compose-cold-forward",
    async open(page) {
      await load(page, "#/inbox/all?compose=forward:" + FIX.attachment.id);
      await waitForSelectorD(page, 'section.compose[role="dialog"]', { timeout: 30000 });
      await waitForEditor(page);
    },
    // ⚠ mailroom#614, BOTH WAYS, IN A REAL BROWSER — and the fixture put back.
    //
    // An untouched forward used to be SAVED within one autosave tick (its subject
    // and quote make it non-empty), and that draft threaded onto the attachment
    // message: every later surface then measured a two-message thread, and the
    // reading pane went red on elements this surface had created. So:
    //   1. hold the untouched forward open past TWO autosave ticks (3 s each) and
    //      require that nothing was saved — the #614 guard;
    //   2. type one character and require that it IS saved. Without this half a
    //      composer that never saves at all would pass step 1, and that is #601's
    //      bug (a forward's covering note thrown away) wearing #614's fix;
    //   3. discard that draft and wait for the destroy response itself, so no
    //      later surface sees it.
    async after(page) {
      const saveState = () =>
        page.evaluate(() => {
          const s = document.querySelector(".compose-save-state");
          return s ? s.getAttribute("data-state") : null;
        });
      await sleep(7000);
      const untouched = await saveState();
      if (untouched !== "never") {
        throw new Fail(
          15,
          "UNTOUCHED compose-cold-forward state=" + untouched +
            " after 7s with nothing typed — a forward nobody edited was saved (#614)",
        );
      }
      await page.click("section.compose .editor-surface");
      await page.keyboard.type("x");
      await until(
        "the typed forward's first autosave has landed (#614's control)",
        30000,
        async () => (await saveState()) === "saved",
        15,
      );
      // The composer closes BEFORE its destroy request returns (Compose.tsx
      // discard), and the next surface's reload would abort it in flight — so
      // the wait is on that response itself, armed before the click. (Not a
      // network-idle wait: the push stream is a request that never finishes.)
      const destroyed = page.waitForResponse(
        (r) =>
          r.request().method() === "POST" &&
          (r.request().postData() || "").indexOf('"destroy"') >= 0,
        { timeout: 30000 },
      );
      await page.click("section.compose button.compose-discard");
      const res = await destroyed;
      if (!res.ok()) throw new Error("discarding the forward's draft: HTTP " + res.status());
      await until("the composer has closed", 30000, () =>
        page.evaluate(() => !document.querySelector("section.compose")),
      );
      // #858: the discard above can lose a race with an autosave already in
      // flight, and that draft would thread onto the attachment message.
      await settleAttachmentThread(page, "compose-cold-forward");
    },
  },
  {
    name: "reading-pane",
    async open(page) {
      // #858's in-run control: this surface lints ONE message, never a thread.
      await assertAttachmentThreadSingle(page, "reading-pane");
      await openTheAttachmentMessage(page);
    },
  },
  {
    name: "sender-popover-pinned",
    // The card is position: fixed inside the message header, so axe saw nothing
    // below the header's bottom edge: measure it under <body> (lsMeasured).
    measured: true,
    async open(page) {
      await openTheAttachmentMessage(page);
      await page.click("button.message-from-button");
      await waitForSelectorD(page, '.sender-popover[role="dialog"]', { timeout: 30000 });
    },
  },
  {
    name: "attachment-viewer",
    async open(page) {
      await openTheAttachmentMessage(page);
      await waitForSelectorD(page, "button.attachment-openable", { timeout: 30000 });
      await page.click("button.attachment-openable");
      await waitForSelectorD(page, 'section.viewer[role="dialog"]', { timeout: 30000 });
    },
  },
  {
    // THE WITHHELD CHIP, AS A HELD INLINE IMAGE PRODUCES IT (#675). The chip
    // itself is older than this surface, but nothing in this lane ever drew
    // one: it needs a quarantined part, and #675 is what made a held INLINE
    // image produce one at all. Linted on every theme like the rest, and its
    // names are read out of the accessibility tree (heldChipCheck), because a
    // chip announced as the wrong thing is not something axe can see.
    name: "reading-pane-held-inline",
    async open(page) {
      await openTheHeldInlineMessage(page);
      const r = await heldChipCheck(page);
      if (!r.ok) throw new Fail(7, "NONAME held-inline chip: " + r.why);
      tally.heldChip += 1;
    },
  },
  {
    // THE RISKY-FILE QUESTION, OPEN (ADR-056). An alertdialog that appears only
    // when a program-named attachment is clicked, so no other surface draws it;
    // linted on every theme like the rest, at AA by axe and at AAA by the
    // allowlisted contrast pass. What it DOES (Cancel, Escape, Download anyway)
    // is riskyDownloadStep's business, not this lint's.
    name: "risky-download-question",
    async open(page) {
      await openTheRiskyMessage(page);
      await askAbout(page, "setup.exe");
      const st = await riskyDialogState(page);
      if (st.role !== "alertdialog" || !st.inside || st.text !== "Cancel") {
        throw new Fail(34, "RISKY the open question is " + JSON.stringify({ role: st.role, inside: st.inside, focus: st.text }));
      }
    },
    async after(page) {
      await page.keyboard.press("Escape");
      await dialogGone(page, "the question closed after the lint");
    },
  },
  {
    // THE DESK IN THE MULTI-LINE LAYOUT (#514). Same desk, same rows, same
    // roles — the whole point — at three lines a row.
    name: "desk-multiline",
    async open(page) {
      await chooseRowLayout(page, "multiLine");
      await until("the multi-line desk has rows", 30000, () =>
        page.evaluate(() => document.querySelectorAll("#desk-grid li.desk-item-row").length > 0),
      );
    },
    async after(page) {
      await chooseRowLayout(page, "oneLine");
    },
  },
  {
    // THE DESK AT THE LARGEST TEXT SIZE (#514), single line. 18px root: every
    // box on the page is a third larger than the one axe measured on the
    // surface above, which is where a contrast pair computed against a
    // background that has moved, or a control that has overflowed its own
    // clickable area, would show up.
    name: "desk-text-xl",
    async open(page) {
      await chooseTextSize(page, "xl");
      await until("the largest-text desk has rows", 30000, () =>
        page.evaluate(() => document.querySelectorAll("#desk-grid li.desk-item-row").length > 0),
      );
    },
    async after(page) {
      // ⚠ PUT BACK, and not only out of tidiness: the announcement script and
      // the negative controls run AFTER this loop, against the desk as it is
      // left. Leaving the app at `xl` would silently change what those steps
      // measure, and leaving it in multi-line would change which element the
      // cursor assertions are looking at.
      await chooseTextSize(page, "m");
    },
  },
  {
    name: "focused-reading",
    async open(page) {
      await chooseMessageOpens(page, "focused");
      await openTheAttachmentMessage(page);
      await until("the pane took the screen", 20000, () =>
        page.evaluate(() => document.documentElement.dataset["paneLayout"] === "off"),
        11,
        describePaneLayout(page),
      );
    },
    async after(page) {
      // Put the device back the way every other surface expects it.
      await chooseMessageOpens(page, "beside");
    },
  },
];

/**
 * Open the tab of the ONE area whose drawer the fixture put mail in, and wait
 * for that drawer's rows to be drawn BELOW THE LINE (#151).
 *
 * ⚠ NOT "the first area's tab". Most areas have an empty drawer — a tab for one
 * of them shows the line and nothing under it, which would make "rows appeared
 * below the line" fail for a reason that has nothing to do with the layout. The
 * fixture manifest names the area that has a drawer count, so this asks for that
 * one, and says plainly when the count it measured is not what the server's
 * summary promised.
 */
async function openFixtureDrawerTab(page) {
  await load(page, "#/inbox/" + FIX.drawerArea.id);
  await waitForDesk(page);
  await waitForSelectorD(page, '#desk-grid li.desk-item-line', { timeout: 30000 });
  const found = await until(
    "the " + FIX.drawerArea.name + " drawer's rows are drawn below the line",
    30000,
    () =>
      page.evaluate(() => {
        const line = document.querySelector("#desk-grid li.desk-item-line");
        if (!line) return false;
        const at = Number(line.getAttribute("aria-rowindex") || "0");
        const below = [...document.querySelectorAll("#desk-grid li.desk-item-row")].filter(
          (li) => Number(li.getAttribute("aria-rowindex") || "0") > at,
        );
        return below.length > 0 ? { below: below.length, quiet: below.filter((li) => li.classList.contains("is-quiet")).length } : false;
      }),
    20,
    () => page.evaluate(() => "NOFIXTURE no row below the line; rows=" + document.querySelectorAll("#desk-grid li.desk-item-row").length),
  );
  if (found.quiet !== found.below) {
    throw new Fail(14, "NOFIXTURE " + found.below + " row(s) below the line but only " + found.quiet + " drawn quiet");
  }
  return found;
}

/** The desk with the fixture's ATTACHMENT message open — the one message that can
 * reach the reading pane, the sender popover and the viewer.
 *
 * `list` is the list route it is opened from. The desk (the default) only works
 * while the message is ON the desk: the announcement script ARCHIVES this very
 * message (its `move` lands on it before `e`), so anything that runs after that
 * script must pass "all". Until #652 the desk ignored Mailroom's own pending
 * moves, so an archived message stayed on it until the next Inbox observation —
 * and the docked-split step below passed by relying on exactly that lag. */
/**
 * THE ATTACHMENT FIXTURE'S THREAD, AS THE SERVER HOLDS IT (#858).
 *
 * A forward's autosaved draft threads with the message it forwards, so the
 * scenarios that forward FIX.attachment (compose-cold-forward, the docked-split
 * check) can leave a second message in the thread every later surface opens.
 * Timing decides whether they do, which is what made the reading pane's
 * system-dark pass flake: the pane then drew `.thread-count` and a folded
 * message, none of it part of what that surface is meant to lint.
 *
 * TWO HALVES, because the first can race and the second cannot be argued with:
 *   * settleAttachmentThread(): after a forward scenario, DESTROY any draft that
 *     joined the thread (the scenario's own discard can lose a race with an
 *     autosave already in flight), wait out two autosave ticks, and require the
 *     thread to be one message again. A scenario that cannot put it back fails
 *     there, naming itself.
 *   * assertAttachmentThreadSingle(): the in-run control, asserted when the
 *     reading pane is about to be linted. If any path leaves a second message
 *     behind, the run fails HERE with the message count, instead of passing
 *     with a different pane or failing later on a color nobody drew on purpose.
 *
 * Chosen over forwarding a dedicated fixture message: that would be a fourteenth
 * message, and every count this lane prints and asserts (the desk's sections,
 * the drawer, the tray, the phone-width views) would shift with it. The draft is
 * the thing that leaks, so the draft is what is removed, and the control proves
 * it.
 */
async function attachmentThreadMessages(page) {
  return page.evaluate(async (id) => {
    const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
    const accountId = Object.values(sess.primaryAccounts)[0];
    const using = ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail"];
    const call = async (name, args) => {
      const res = await fetch(sess.apiUrl, {
        method: "POST",
        credentials: "include",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ using, methodCalls: [[name, { accountId, ...args }, "c"]] }),
      });
      const out = (await res.json()).methodResponses[0];
      if (out[0] === "error") throw new Error(name + ": " + JSON.stringify(out[1]));
      return out[1];
    };
    const e = await call("Email/get", { ids: [id], properties: ["threadId"] });
    const threadId = e.list[0].threadId;
    const t = await call("Thread/get", { ids: [threadId] });
    const ids = t.list[0].emailIds;
    const m = await call("Email/get", { ids, properties: ["keywords", "subject"] });
    return m.list.map((x) => ({ id: x.id, draft: !!(x.keywords && x.keywords["$draft"]), subject: x.subject }));
  }, FIX.attachment.id);
}

async function assertAttachmentThreadSingle(page, where) {
  const msgs = await attachmentThreadMessages(page);
  if (msgs.length !== 1 || msgs[0].id !== FIX.attachment.id) {
    throw new Fail(
      15,
      "UNTOUCHED " + where + ": the attachment fixture's thread has " + msgs.length +
        " message(s), want exactly 1 (a forward's draft threaded onto it, #858): " + JSON.stringify(msgs),
    );
  }
}

async function settleAttachmentThread(page, where) {
  for (let pass = 0; pass < 2; pass += 1) {
    const strays = (await attachmentThreadMessages(page)).filter((m) => m.id !== FIX.attachment.id);
    const nonDrafts = strays.filter((m) => !m.draft);
    if (nonDrafts.length) {
      throw new Fail(15, "UNTOUCHED " + where + ": the attachment fixture's thread holds a message that is not a draft: " + JSON.stringify(nonDrafts));
    }
    if (strays.length) {
      await page.evaluate(async (ids) => {
        const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
        const accountId = Object.values(sess.primaryAccounts)[0];
        const res = await fetch(sess.apiUrl, {
          method: "POST",
          credentials: "include",
          headers: { "content-type": "application/json" },
          body: JSON.stringify({
            using: ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail"],
            methodCalls: [["Email/set", { accountId, destroy: ids }, "d"]],
          }),
        });
        await res.json();
      }, strays.map((m) => m.id));
      console.log("settled " + where + ": destroyed " + strays.length + " draft(s) that joined the attachment thread");
    }
    // Two autosave ticks (3 s each): a save that was in flight when the composer
    // closed has landed by now, and the second pass would find and remove it.
    await sleep(pass === 0 ? 7000 : 1000);
  }
  await assertAttachmentThreadSingle(page, where);
}

/** Closes an open composer by its Discard button, as a user leaving would. */
async function discardComposer(page) {
  if (!(await page.$("section.compose"))) return;
  await page.click("section.compose button.compose-discard");
  await until("the composer has closed", 30000, () => page.evaluate(() => !document.querySelector("section.compose")));
}

async function openTheAttachmentMessage(page, list = "inbox/all") {
  await load(page, "#/" + list + "?m=" + FIX.attachment.id);
  await waitForSelectorD(page, "aside.thread-pane", { timeout: 30000 });
  await until("the open message is the fixture's", 30000, () =>
    page.evaluate((subject) => {
      const h = document.querySelector("h1.thread-subject");
      return !!h && h.textContent.indexOf(subject) >= 0;
    }, FIX.attachment.subject),
  );
}

/** Opens the message whose inline image the quarantine holds (#675), and
 *  waits for its withheld chip. */
async function openTheHeldInlineMessage(page) {
  await load(page, "#/all?m=" + FIX.heldInline.id);
  await waitForSelectorD(page, "aside.thread-pane", { timeout: 30000 });
  await until("the open message is the held-inline fixture", 30000, () =>
    page.evaluate((subject) => {
      const h = document.querySelector("h1.thread-subject");
      return !!h && h.textContent.indexOf(subject) >= 0;
    }, FIX.heldInline.subject),
  );
  await waitForSelectorD(page, ".attachment-withheld", { timeout: 30000 });
}

/**
 * What the held image's chip ANNOUNCES, from the accessibility tree: a group
 * named "<file> — withheld" that holds a button named "Release". Both halves
 * are the point — the name says what was held and that it was held, and the
 * button is the only way out of it (ADR-027 §8).
 */
async function heldChipCheck(page) {
  const snap = await axSnapshot(page, ".attachment-withheld");
  if (!snap) return { ok: false, why: "no .attachment-withheld in the pane" };
  const want = FIX.heldInline.name + " — withheld";
  if (snap.role !== "group" || snap.name !== want) {
    return { ok: false, why: "announced as " + snap.role + ' "' + snap.name + '", want group "' + want + '"' };
  }
  const buttons = [];
  const walk = (n) => {
    if (!n) return;
    if (n.role === "button") buttons.push(n.name);
    for (const c of n.children || []) walk(c);
  };
  walk(snap);
  if (buttons.indexOf("Release") < 0) {
    return { ok: false, why: "no button named Release inside it: " + JSON.stringify(buttons) };
  }
  return { ok: true, why: "" };
}

// ---------------------------------------------------------------------------
// The docked split (mailroom#617)
// ---------------------------------------------------------------------------

/** The list's width, and the content area it is a percent of while something is
 *  docked: from the list's left edge to the docked panel's right edge. */
async function dockedGeometry(page) {
  return page.evaluate(() => {
    const list = document.getElementById("messages");
    const panel = document.querySelector(".compose-pane, .viewer-pane");
    if (!list || !panel) return null;
    const l = list.getBoundingClientRect();
    const p = panel.getBoundingClientRect();
    return { list: Math.round(l.width), left: l.left, area: Math.round(p.right - l.left) };
  });
}

/**
 * WITH A COMPOSER DOCKED, THE SYNCED SPLIT MEANS WHAT IT SAYS, AND CAN BE DRAGGED.
 *
 * The defect: the synced percent was converted against `#messages` alone, which
 * while a composer is docked is the LIST — so a cold load with a draft open took
 * the percent of the list's own width and pinned it at the 280px minimum. And no
 * splitter existed while composing, so it could not be put back.
 *
 * ⚠ NOT VACUOUS BY CONSTRUCTION. localStorage is planted with a width the synced
 * percent does NOT describe before the cold load, so the list starts wrong and can
 * only reach the expected width if the synced percent was APPLIED — and measured
 * against the right area. Planting the right width instead would pass before the
 * preferences had even arrived.
 */
async function dockedSplitCheck(page) {
  // 1. Set a known split the way a user does: a message open beside the list,
  //    the real splitter moved by keyboard, the app saving the percent.
  await load(page, "#/all?m=" + FIX.attachment.id);
  await waitForSelectorD(page, ".content .pane-splitter", { timeout: 30000 });
  // The SET, not any request naming the property: a ClientPreferences/get that
  // lists its properties names `paneSplitPct` too, and carries no value.
  const saved = page.waitForResponse(
    (r) => {
      const body = r.request().postData() || "";
      return (
        r.request().method() === "POST" &&
        body.indexOf("ClientPreferences/set") >= 0 &&
        body.indexOf("paneSplitPct") >= 0
      );
    },
    { timeout: 30000 },
  );
  await page.focus(".content .pane-splitter");
  await page.keyboard.press("End"); // the vertical maximum
  const pct = JSON.parse((await saved).request().postData() || "{}").methodCalls
    ?.map((c) => JSON.stringify(c))
    .join("")
    .match(/"paneSplitPct":(\d+)/);
  if (!pct) throw new Fail(16, "SPLIT the splitter saved no paneSplitPct");
  const percent = Number(pct[1]);

  // 2. Plant a WRONG local width, then cold-load straight onto a docked composer.
  await page.evaluate(() => localStorage.setItem("mailroom.paneSplit.vertical", "300"));
  await load(page, "#/all?compose=forward:" + FIX.attachment.id);
  await waitForSelectorD(page, 'section.compose[role="dialog"]', { timeout: 30000 });
  let geo = null;
  const expect = (g) => Math.min(720, Math.max(280, Math.round((g.area * percent) / 100)));
  try {
    await until("the docked list reaches the synced split", 15000, async () => {
      geo = await dockedGeometry(page);
      return !!geo && Math.abs(geo.list - expect(geo)) <= 12;
    }, 16);
  } catch (e) {
    throw new Fail(
      16,
      "SPLIT docked list=" + (geo && geo.list) + "px, want ~" + (geo && expect(geo)) +
        "px (" + percent + "% of area=" + (geo && geo.area) +
        "px) after a cold load with a composer docked (#617)",
    );
  }
  console.log("split cold-load percent=" + percent + " area=" + geo.area + " list=" + geo.list);

  // 3. The docked splitter exists while composing, and a POINTER drag moves the
  //    list to where the pointer is — measured from the LIST's left edge, which is
  //    the half a keyboard step would not test (its parent is the workspace).
  const bar = await page.evaluate(() => {
    const s = document.querySelector(".pane-splitter-docked");
    if (!s) return null;
    const r = s.getBoundingClientRect();
    return { display: getComputedStyle(s).display, x: r.left + r.width / 2, y: r.top + r.height / 2 };
  });
  if (!bar || bar.display !== "block") {
    throw new Fail(16, "SPLIT no docked splitter while composing: " + JSON.stringify(bar));
  }
  const target = Math.round(geo.left + 400);
  await page.mouse.move(bar.x, bar.y);
  await page.mouse.down();
  await page.mouse.move(target, bar.y, { steps: 8 });
  await page.mouse.up();
  const dragged = await dockedGeometry(page);
  if (!dragged || Math.abs(dragged.list - 400) > 12) {
    throw new Fail(
      16,
      "SPLIT dragging the docked splitter to list+400px left the list at " +
        (dragged && dragged.list) + "px",
    );
  }
  console.log("split docked-drag want=400 list=" + dragged.list);
  // #858: this step opened a forward of the attachment message and must not leave
  // it behind, whatever the autosave timing was.
  await discardComposer(page);
  await settleAttachmentThread(page, "docked-split");

  // 4. The docked attachment viewer takes the same column the same way, so it
  //    has the same splitter — asserted, not assumed (the two CSS files mirror
  //    each other, which is exactly how one of two gets missed). Opened from All
  //    mail: the announcement script has archived this message by now, so it is
  //    no longer on the desk (see openTheAttachmentMessage).
  await openTheAttachmentMessage(page, "all");
  await waitForSelectorD(page, "button.attachment-openable", { timeout: 30000 });
  await page.click("button.attachment-openable");
  await waitForSelectorD(page, 'section.viewer[role="dialog"]', { timeout: 30000 });
  const viewerBar = await page.evaluate(() => {
    const s = document.querySelector(".pane-splitter-docked");
    return s ? getComputedStyle(s).display : null;
  });
  if (viewerBar !== "block") {
    throw new Fail(16, "SPLIT no docked splitter beside the attachment viewer: " + viewerBar);
  }
  tally.dockedSplit = 1;
}

// ---------------------------------------------------------------------------
// The announcement script
// ---------------------------------------------------------------------------

/** The one live region's text, as the tree has it. */
async function liveText(page) {
  return page.evaluate(() => {
    const p = document.querySelector("p.desk-header");
    return p ? p.textContent.replace(/\s+/g, " ").trim() : "";
  });
}

/**
 * The live region, asserted as a live region — role and `aria-live` from the DOM
 * AND the computed `live` property from the accessibility tree. Both, because
 * they are different claims: the attributes are what we wrote, `live` is what the
 * browser decided, and negative control 2 has to be able to kill both.
 */
async function checkLiveRegion(cdp, page) {
  const dom = await page.evaluate(() => {
    const p = document.querySelector("p.desk-header");
    if (!p) return null;
    return { role: p.getAttribute("role"), live: p.getAttribute("aria-live") };
  });
  const ax = await axCDP(cdp, "p.desk-header");
  const ok =
    !!dom &&
    dom.role === "status" &&
    dom.live === "polite" &&
    !!ax &&
    ax.props["live"] === "polite";
  return {
    ok,
    detail:
      "dom=" +
      JSON.stringify(dom) +
      " ax_live=" +
      (ax ? String(ax.props["live"]) : "no-node") +
      " ax_role=" +
      (ax ? String(ax.role) : "-"),
  };
}

/**
 * The grid's current row, resolved the way a screen reader resolves it: read
 * `aria-activedescendant`, look the id UP IN THE DOCUMENT, and read that node's
 * accessible name, role and states.
 *
 * ⚠ THE LOOKUP IS THE ASSERTION. An `aria-activedescendant` naming an id that is
 * not in the document is worse than no attribute at all — the grid claims a
 * current row and the reader finds none — which is exactly the trap
 * VirtualList.tsx's `pinnedWindow` exists to avoid, and it can only be caught by
 * resolving it.
 */
async function readActiveRow(page, cdp) {
  const info = await page.evaluate(() => {
    const g = document.querySelector("#desk-grid");
    if (!g) return { err: "no grid" };
    const id = g.getAttribute("aria-activedescendant");
    if (!id) return { err: "no aria-activedescendant" };
    const row = document.getElementById(id);
    if (!row) return { err: "aria-activedescendant names " + id + ", which is not in the document" };
    return {
      id,
      rowindex: Number(row.getAttribute("aria-rowindex") || "0"),
      selected: row.getAttribute("aria-selected"),
      current: row.getAttribute("aria-current"),
      rowcount: Number(g.getAttribute("aria-rowcount") || "0"),
      gridLabelledBy: g.getAttribute("aria-labelledby"),
    };
  });
  if (info.err) return { err: info.err };
  const ax = await axCDP(cdp, '#desk-grid [id="' + info.id + '"]');
  return Object.assign({}, info, {
    role: ax ? ax.role : null,
    name: ax ? ax.name : null,
    axSelected: ax ? ax.props["selected"] : undefined,
  });
}

/** Does this row name look like the desk's assembled sentence, and is it a
 * sentence about a message THIS FIXTURE delivered? */
function nameIsAFixtureRow(name) {
  if (!name || !/^(Unread, )?.+, .+/.test(name)) return null;
  return (
    FIX.messages.find(
      (m) => name.indexOf(m.sender) >= 0 && name.indexOf(m.subject) >= 0,
    ) || null
  );
}

/**
 * Where the pane is scrolled to, and where the cursor row sits in it.
 *
 * `inView` is "some of the row shows BELOW the sticky chrome": the chrome covers
 * the top of the pane, so a row under it is not on screen even though its box is
 * inside the scroller's.
 */
async function cursorView(page) {
  return page.evaluate(() => {
    const pane = document.querySelector(".desk-pane");
    const grid = document.querySelector("#desk-grid");
    const chrome = document.querySelector(".desk-chrome");
    const id = grid ? grid.getAttribute("aria-activedescendant") : null;
    const row = id ? document.getElementById(id) : null;
    if (!pane || !row) return { err: "no pane or no cursor row (" + id + ")" };
    const p = pane.getBoundingClientRect();
    const c = chrome ? chrome.getBoundingClientRect().bottom : p.top;
    const r = row.getBoundingClientRect();
    return {
      id,
      rowindex: Number(row.getAttribute("aria-rowindex") || "0"),
      scrollTop: pane.scrollTop,
      max: pane.scrollHeight - pane.clientHeight,
      inView: r.bottom > c + 1 && r.top < p.bottom - 1,
    };
  });
}

/**
 * SCROLLING AWAY FROM THE CURSOR ROW, AND THE LIST STAYING WHERE IT WAS PUT.
 *
 * Reported on v1.86.0: "I can't scroll up or down on the list past the
 * point where that email wouldn't be visible anymore." VirtualList's follow
 * effect depended on the measured row height as well as the cursor, the list is
 * measured on every scroll frame, and the effect put the cursor back in view each
 * time that number changed — whether or not the cursor had moved. Measured in
 * this browser before the fix: switching the density with the pane scrolled 900px
 * away pulled it back to 45px, and a 2e-5px wobble in the measured height (the
 * shape a converted, scrolled rect has on some platforms; headless Chromium at
 * these sizes reports a steady height, so it is injected here) clamped every wheel
 * step at the cursor's edge: 100 -> 56, 156 -> 56, 156 -> 56.
 *
 * Three ways of re-measuring without moving the cursor, each of which must leave
 * the pane alone, and then the positive control: the cursor MOVING still brings
 * its row into view. Exit 17 on any of them.
 */
async function scrollAwayFromCursor(page) {
  // The cursor on the first row, the pane at the top. Focus first and the scroll
  // after it: focusing the grid scrolls the pane to the grid's own top.
  await page.evaluate(() => {
    const g = document.querySelector("#desk-grid");
    if (g) g.focus({ preventScroll: true });
  });
  await page.keyboard.press("Home");
  const start = await until("scroll-away: the cursor is on the first row, in view", 15000, async () => {
    await page.evaluate(() => {
      const pane = document.querySelector(".desk-pane");
      if (pane) pane.scrollTop = 0;
    });
    await sleep(150);
    const v = await cursorView(page);
    return !v.err && v.inView && v.scrollTop <= 1 ? v : false;
  }, 17, async () => JSON.stringify(await cursorView(page)));
  if (start.max < 300) {
    throw new Fail(
      17,
      "SCROLLPULL precondition: the pane scrolls only " +
        start.max +
        "px at this viewport, so scrolling the cursor away would prove nothing",
    );
  }
  const box = await page.evaluate(() => {
    const p = document.querySelector(".desk-pane").getBoundingClientRect();
    const c = document.querySelector(".desk-chrome").getBoundingClientRect();
    return { x: p.left + p.width / 2, y: (c.bottom + p.bottom) / 2 };
  });
  await page.mouse.move(box.x, box.y);

  /** Wheel by `dy` and wait for the scroll position to settle; returns it. */
  const wheel = async (dy) => {
    await page.mouse.wheel({ deltaY: dy });
    let last = -1;
    for (let i = 0; i < 20; i += 1) {
      await sleep(60);
      const now = await page.evaluate(() => document.querySelector(".desk-pane").scrollTop);
      if (now === last) return now;
      last = now;
    }
    return last;
  };
  /** One frame for the measurement, one for the render and its effects. */
  const frames = () =>
    page.evaluate(
      () =>
        new Promise((r) =>
          requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(r, 150))),
        ),
    );

  // ---- a. the wheel, plainly ----------------------------------------------
  const steps = [];
  let at = start.scrollTop;
  for (let i = 0; i < 4; i += 1) {
    const want = Math.min(start.max, at + 100);
    const got = await wheel(100);
    steps.push(at + "->" + got);
    if (Math.abs(got - want) > 1) {
      throw new Fail(17, "SCROLLPULL wheel: scrolled " + steps.join(" ") + ", want " + want);
    }
    at = got;
  }
  const away = await cursorView(page);
  if (away.inView) {
    throw new Fail(17, "SCROLLPULL wheel: after 400px of wheel the cursor row is still on screen");
  }

  // ---- b. a re-measured row height: the density changes -------------------
  const density = await page.evaluate(() => document.documentElement.dataset["density"] || "");
  const other = density === "compact" ? "comfortable" : "compact";
  await page.evaluate((d) => {
    document.documentElement.dataset["density"] = d;
  }, other);
  await frames();
  const afterDensity = await cursorView(page);
  await page.evaluate((d) => {
    if (d) document.documentElement.dataset["density"] = d;
    else delete document.documentElement.dataset["density"];
  }, density);
  await frames();
  // Judged on the CURSOR, not on the pixel: new row heights move every row, so
  // the browser's own scroll anchoring may legitimately shift the offset to keep
  // what was on screen on screen. What it must not do is land on the cursor row
  // (the pull-back put it just under the chrome, at 45px of 900).
  if (afterDensity.err || afterDensity.inView) {
    throw new Fail(
      17,
      "SCROLLPULL density: " +
        density +
        " -> " +
        other +
        " moved the pane " +
        at +
        " -> " +
        afterDensity.scrollTop +
        " (cursor row on screen: " +
        afterDensity.inView +
        "); the cursor did not move",
    );
  }
  at = await page.evaluate(() => document.querySelector(".desk-pane").scrollTop);

  // ---- c. a row height that wobbles with the scroll position --------------
  await page.evaluate(() => {
    const orig = Element.prototype.getBoundingClientRect;
    window.__wobbleRestore = () => {
      Element.prototype.getBoundingClientRect = orig;
    };
    Element.prototype.getBoundingClientRect = function () {
      const r = orig.call(this);
      if (!this.classList || !this.classList.contains("desk-probe")) return r;
      const pane = document.querySelector(".desk-pane");
      const st = pane ? Math.round(pane.scrollTop) : 0;
      return new DOMRect(r.x, r.y, r.width, r.height + (st % 3) * 1e-5);
    };
  });
  const wobbleSteps = [];
  try {
    for (const dy of [-100, -50, 100, 70]) {
      const want = Math.max(0, Math.min(start.max, at + dy));
      const got = await wheel(dy);
      await frames();
      const settledAt = await page.evaluate(() => document.querySelector(".desk-pane").scrollTop);
      wobbleSteps.push(at + "->" + settledAt);
      if (Math.abs(settledAt - want) > 1 || Math.abs(got - want) > 1) {
        throw new Fail(
          17,
          "SCROLLPULL wobble: with a sub-pixel row-height wobble the wheel went " +
            wobbleSteps.join(" ") +
            ", want " +
            want +
            " — the list is being pulled back to the cursor",
        );
      }
      at = settledAt;
    }
  } finally {
    await page.evaluate(() => window.__wobbleRestore && window.__wobbleRestore());
  }

  // ---- d. the positive control: the cursor MOVES, and is followed ---------
  // `j` from the first row, with the pane scrolled away from it: the cursor's new
  // row is off screen, and following it is the whole job of the effect.
  const before = await cursorView(page);
  await page.keyboard.press("j");
  const moved = await until("scroll-away: j moved the cursor and brought it into view", 15000, async () => {
    const v = await cursorView(page);
    return !v.err && v.id !== before.id && v.inView ? v : false;
  }, 17, async () => JSON.stringify(await cursorView(page)));

  tally.scrollAway = 1;
  console.log(
    "scroll-away       wheel " +
      steps.join(" ") +
      " | density " +
      density +
      "->" +
      other +
      " kept " +
      afterDensity.scrollTop +
      " | wobble " +
      wobbleSteps.join(" ") +
      " | j rowindex " +
      before.rowindex +
      "->" +
      moved.rowindex +
      " scrolled " +
      before.scrollTop +
      "->" +
      moved.scrollTop,
  );
}

/**
 * THE READING PANE CLOSES IN ONE STEP, HOWEVER MANY MESSAGES IT SHOWED.
 *
 * Reported on v1.86.0: Escape and the pane's ← "skip me between emails I've
 * previously opened, in the reverse order to my opening them". Every opening
 * pushed a history entry and closing is one step back, so closing C showed B.
 * That is a claim about the browser's session history, which is why it is
 * checked here and not only in jsdom (web/src/app/ui/routes/
 * DeskRoute.clickAndClose.test.tsx has the route-level half). Exit 18.
 */
async function paneClosesInOneStep(page) {
  const results = [];
  for (const how of ["Escape", "close button"]) {
    await load(page, "#/inbox/all");
    await waitForDesk(page);
    const rows = await page.evaluate(() =>
      [...document.querySelectorAll("#desk-grid li.desk-item-row")].slice(0, 3).map((li) => li.id),
    );
    if (rows.length < 3) {
      throw new Fail(14, "NOFIXTURE pane-close: " + rows.length + " message rows on the desk, need 3");
    }
    const before = await page.evaluate(() => window.history.length);
    for (const rid of rows) {
      await page.click('[id="' + rid + '"] .desk-main');
      await until("pane-close: " + rid + " is open", 15000, () =>
        page.evaluate((r) => {
          const m = /[?&]m=([^&]+)/.exec(window.location.hash);
          return !!m && r.endsWith(m[1]) && !!document.querySelector(".thread-pane");
        }, rid),
      18);
    }
    const after = await page.evaluate(() => window.history.length);
    // ⚠ BOUNDED: Chromium keeps at most 50 entries per tab, and by this point in
    // the run the tab is usually at that cap, where a push no longer changes the
    // length. So this check can only fire below the cap, and the line says which
    // it was; the close below is the assertion that always runs (and went red,
    // exit 18, on the image without the fix).
    const capped = before >= 49;
    if (!capped && after > before + 1) {
      throw new Fail(
        18,
        "PANECLOSE history: opening three messages one after another added " +
          (after - before) +
          " history entries, want 1 — each would be a step Escape and Back walk through",
      );
    }
    if (how === "Escape") await page.keyboard.press("Escape");
    else await page.click(".thread-pane .pane-back");
    const describe = () =>
      page.evaluate(
        () => window.location.hash + " pane=" + !!document.querySelector(".thread-pane"),
      );
    await until(
      "pane-close: " + how + " closed the pane",
      15000,
      () =>
        page.evaluate(
          () => !/[?&]m=/.test(window.location.hash) && !document.querySelector(".thread-pane"),
        ),
      18,
      describe,
    );
    // And it STAYS closed: the old shape showed the previous message a moment
    // after the hash changed, on the same back() the close was.
    await sleep(800);
    const still = await page.evaluate(
      () => !/[?&]m=/.test(window.location.hash) && !document.querySelector(".thread-pane"),
    );
    if (!still) {
      throw new Fail(18, "PANECLOSE " + how + ": the pane closed and came back: " + (await describe()));
    }
    results.push(
      how + " ok (history " + (capped ? "at the cap, not measured" : "+" + (after - before)) + ")",
    );
  }
  tally.paneClose = 1;
  console.log("pane-close        opened 3, then " + results.join("; "));
}


/**
 * MOVE TO AREA, AXE-CLEAN AND KEYBOARD-OPERABLE (#708).
 *
 * Two surfaces that only exist after an interaction, so they are not in the
 * surface matrix: the classic list's "Move to area ▾" menu with a row selected,
 * and the pinned sender popover's confirm step. Each is run through axe (AA) in
 * the light theme with the thing OPEN, and each asserts the computed facts a
 * linter cannot: the accessible name carries the visible words (WCAG 2.5.3), the
 * menu is a `menu` of `menuitem`s, Escape returns focus to the button, and the
 * confirm's buttons are findable by role and name.
 *
 * ⚠ THE SENDER STEP CANCELS. Confirming would re-file mail that every later step
 * of this lane (and the shared mailbox) relies on being where the fixture put
 * it. The move itself is covered by the vitest suites; this proves the surface.
 * Exits 19 and 20.
 */
async function moveToAreaSurfaces(page) {
  // ---- 1. the classic list -------------------------------------------------
  await load(page, "#/all");
  await page.evaluate(() => {
    window.__moveBtn = () =>
      [...document.querySelectorAll(".list-toolbar button")].find((n) =>
        /^Move to area/.test((n.textContent || "").trim()),
      );
  });
  await waitForSelectorD(page, "ul.messages", { timeout: 30000 });
  await until(
    "move-menu: the list has rows",
    30000,
    () => page.evaluate(() => document.querySelectorAll("ul.messages > li").length > 0),
    14,
  );
  await injectAxe(page);
  await page.click("ul.messages > li input[type=checkbox]");
  await until(
    "move-menu: the selection toolbar offers Move to area",
    15000,
    () => page.evaluate(() => !!window.__moveBtn()),
    19,
  );
  const info = await page.evaluate(() => {
    const b = window.__moveBtn();
    return { label: b.getAttribute("aria-label"), text: (b.textContent || "").trim(), haspopup: b.getAttribute("aria-haspopup") };
  });
  // WCAG 2.5.3: the accessible name is the content unless an aria-label replaces
  // it, and a replacement must still contain the visible words.
  const name = info.label || info.text;
  if (name.indexOf("Move to area") < 0) {
    throw new Fail(19, "MOVEMENU name: accessible name " + JSON.stringify(name) + " does not contain 'Move to area'");
  }
  if (info.haspopup !== "menu") {
    throw new Fail(19, "MOVEMENU popup: aria-haspopup is " + JSON.stringify(info.haspopup) + ", want menu");
  }
  await page.evaluate(() => window.__moveBtn().click());
  await until(
    "move-menu: the menu opened",
    15000,
    () => page.evaluate(() => document.querySelectorAll('.list-toolbar [role="menu"] [role="menuitem"]').length > 0),
    19,
  );
  await axeAA(page, "move-to-area-menu-open", "light");
  const roles = await page.evaluate(() => ({
    menus: document.querySelectorAll('[role="menu"]').length,
    items: document.querySelectorAll('[role="menu"] [role="menuitem"]').length,
    expanded: window.__moveBtn().getAttribute("aria-expanded"),
  }));
  if (roles.menus < 1 || roles.items < 1 || roles.expanded !== "true") {
    throw new Fail(19, "MOVEMENU roles: " + JSON.stringify(roles) + ", want a menu with >=1 menuitem and aria-expanded=true");
  }
  await page.keyboard.press("Escape");
  await until(
    "move-menu: Escape closed the menu and focus is back on the button",
    15000,
    () =>
      page.evaluate(() => {
        const a = document.activeElement;
        return (
          !document.querySelector('[role="menu"]') &&
          !!a &&
          a.tagName === "BUTTON" &&
          /^Move to area/.test((a.textContent || "").trim())
        );
      }),
    19,
    () =>
      page.evaluate(
        () =>
          "active=" +
          (document.activeElement
            ? document.activeElement.tagName + ":" + (document.activeElement.textContent || "").slice(0, 30)
            : "none"),
      ),
  );
  tally.moveMenu = 1;

  // ---- 2. the sender card's confirm step ----------------------------------
  // Opened from All mail: the announcement script has archived this message by
  // now, so it is no longer on the desk (see openTheAttachmentMessage).
  await openTheAttachmentMessage(page, "all");
  await injectAxe(page);
  await page.click("button.message-from-button");
  await waitForSelectorD(page, '.sender-popover[role="dialog"]', { timeout: 30000 });
  // The count is a `from:` search, so the index must have caught up with the
  // fixture (MAILROOM_INDEX_INTERVAL): until it has, the card answers "no
  // messages" and closes the menu. Re-open and re-pick until the confirm is up.
  const popoverButtons = () =>
    page.evaluate(() =>
      [...document.querySelectorAll('.sender-popover[role="dialog"] button')].map((n) => (n.textContent || "").trim()),
    );
  let area = null;
  await until(
    "move-sender: the confirm step is up",
    60000,
    async () => {
      const names = await popoverButtons();
      // The confirm step: Cancel and "Move to <area>" by role and NAME, not by class.
      if (area && names.indexOf("Cancel") >= 0 && names.indexOf("Move to " + area) >= 0) return true;
      const picked = await page.evaluate(() => {
        const pop = '.sender-popover[role="dialog"]';
        const items = [...document.querySelectorAll(pop + ' [role="menuitem"]')];
        if (items.length === 0) {
          const b = [...document.querySelectorAll(pop + " button")].find(
            (n) => /^Move all from .* to…/.test((n.textContent || "").trim()) && !n.disabled,
          );
          if (b) b.click();
          else {
            // Move all lives behind the compact card's More (⋯) button (v1.105 beta 3).
            const more = document.querySelector(pop + ' button[aria-label="More actions"]');
            if (more && more.getAttribute("aria-expanded") !== "true") more.click();
          }
          return null;
        }
        const it = items.find((n) => !n.disabled);
        if (!it) return { blocked: true };
        it.click();
        return { name: (it.textContent || "").trim() };
      });
      if (picked && picked.blocked) throw new Fail(20, "MOVESENDER area: every area in the menu is disabled");
      if (picked) area = picked.name;
      return false;
    },
    20,
    async () =>
      (await popoverButtons()).join(" | ") +
      " | toasts: " +
      (await page.evaluate(() => [...document.querySelectorAll(".toast-message")].map((n) => (n.textContent || "").trim()).join(" / "))),
  );
  await axeAA(page, "sender-move-confirm", "light");
  // CANCEL, never confirm (see the header): the mailbox is shared with later steps.
  await page.evaluate(() => {
    [...document.querySelectorAll('.sender-popover[role="dialog"] button')]
      .find((n) => (n.textContent || "").trim() === "Cancel")
      .click();
  });
  await until(
    "move-sender: Cancel closed the confirm step",
    15000,
    async () => (await popoverButtons()).indexOf("Cancel") < 0,
    20,
  );
  tally.moveSender = 1;
  console.log("move-to-area      list menu ok (name, menu roles, Escape focus); sender confirm ok via '" + area + "', cancelled");
}

/**
 * THE SEARCH BOX: THE SUGGESTION COMBOBOX AND THE OPTIONS FORM (#724).
 *
 * Both exist only after an interaction, so like the move-to-area surfaces they
 * are not in the surface matrix: each is opened, run through axe (AA, light),
 * and asserted on the facts a linter cannot see.
 *
 *   * the combobox: the input's COMPUTED role is combobox and it is expanded
 *     while the list shows; aria-controls names the listbox; nothing is active
 *     until ArrowDown, which makes the first option the active descendant and
 *     selected; Escape collapses it, keeps focus, and leaves the text alone;
 *   * the form: in the page (no dialog), focus lands on its first field, every
 *     control's COMPUTED name is its visible label (WCAG 2.5.3), Escape closes
 *     it and focus returns to the button that opened it;
 *   * the form at PHONE WIDTH (360 px): reopened there, it lies wholly on
 *     screen and so does every control in it — the issue's "works at phone
 *     width", measured rather than assumed — and it is axe-clean there too.
 *
 * It types `from:` and nothing more: an operator with no value is not a
 * complete term, so live search does not run (core/searchQuery.ts liveQueryOf)
 * and the list under the box stays the one the fixture built. Exit 21.
 */
async function searchBoxSurfaces(page, cdp) {
  await load(page, "#/all");
  await waitForSelectorD(page, "ul.messages", { timeout: 30000 });
  await until(
    "search-box: the list has rows (the senders the suggestions draw on)",
    30000,
    () => page.evaluate(() => document.querySelectorAll("ul.messages > li").length > 0),
    14,
  );
  await injectAxe(page);

  // ---- 1. the suggestion combobox -----------------------------------------
  await page.click("input.search-input");
  // ONE input event, not five keystrokes: on a slow runner a pause after "from"
  // longer than SEARCH_DEBOUNCE_MS would run a live search for the bare word and
  // replace the list the suggestions are drawn from.
  await page.keyboard.sendCharacter("from:");
  const comboState = () =>
    page.evaluate(() => {
      const input = document.querySelector("input.search-input");
      const listId = input.getAttribute("aria-controls");
      const list = listId ? document.getElementById(listId) : null;
      return {
        expanded: input.getAttribute("aria-expanded"),
        listRole: list ? list.getAttribute("role") : null,
        options: list ? list.querySelectorAll('[role="option"]').length : 0,
        active: input.getAttribute("aria-activedescendant"),
        value: input.value,
        focused: document.activeElement === input,
      };
    });
  await until(
    "search-box: from: lists senders",
    15000,
    async () => (await comboState()).options > 0,
    21,
    async () => JSON.stringify(await comboState()),
  );
  const combo = await axCDP(cdp, "input.search-input");
  const open1 = await comboState();
  if (!combo || combo.role !== "combobox" || combo.props.expanded !== true) {
    throw new Fail(21, "SEARCHBOX combobox: computed " + JSON.stringify(combo) + ", want role combobox, expanded");
  }
  if (open1.listRole !== "listbox" || open1.active) {
    throw new Fail(21, "SEARCHBOX listbox: " + JSON.stringify(open1) + ", want aria-controls -> listbox and NO active option yet");
  }
  await page.keyboard.press("ArrowDown");
  const moved = await page.evaluate(() => {
    const input = document.querySelector("input.search-input");
    const id = input.getAttribute("aria-activedescendant");
    const opt = id ? document.getElementById(id) : null;
    return { id, role: opt && opt.getAttribute("role"), selected: opt && opt.getAttribute("aria-selected") };
  });
  if (!moved.id || moved.role !== "option" || moved.selected !== "true") {
    throw new Fail(21, "SEARCHBOX activedescendant: after ArrowDown " + JSON.stringify(moved) + ", want a selected option");
  }
  await axeAA(page, "search-suggestions-open", "light");
  await page.keyboard.press("Escape");
  await until(
    "search-box: Escape collapsed the list, kept focus and the text",
    15000,
    async () => {
      const s = await comboState();
      return s.expanded === "false" && s.focused && s.value === "from:";
    },
    21,
    async () => JSON.stringify(await comboState()),
  );

  // ---- 2. the options form -------------------------------------------------
  const BTN = 'button[aria-controls="search-options"]';
  const formState = () =>
    page.evaluate((btnSel) => {
      const form = document.getElementById("search-options");
      const btn = document.querySelector(btnSel);
      const a = document.activeElement;
      return {
        open: !!form,
        tag: form ? form.tagName : null,
        dialogs: document.querySelectorAll('dialog, [role="dialog"], [role="alertdialog"]').length,
        expanded: btn ? btn.getAttribute("aria-expanded") : null,
        active: a ? a.tagName + "#" + (a.id || "") + ":" + (a.getAttribute("aria-label") || "") : "none",
        onButton: a === btn,
      };
    }, BTN);
  await page.click(BTN);
  await until(
    "search-box: the options form opened with focus on its first field",
    15000,
    async () => {
      const s = await formState();
      return s.open && s.active === "INPUT#search-options-from:";
    },
    21,
    async () => JSON.stringify(await formState()),
  );
  const f1 = await formState();
  if (f1.tag !== "FORM" || f1.expanded !== "true") {
    throw new Fail(21, "SEARCHBOX form: " + JSON.stringify(f1) + ", want an in-page FORM and aria-expanded=true");
  }
  // Only the app's own dialogs could be open here, and none should be.
  if (f1.dialogs !== 0) throw new Fail(21, "SEARCHBOX form: a dialog is open beside it: " + JSON.stringify(f1));
  const controls = await page.evaluate(() =>
    [...document.querySelectorAll("#search-options input, #search-options select")].map((c) => ({
      id: c.id,
      label: c.labels && c.labels[0] ? (c.labels[0].textContent || "").trim() : "",
    })),
  );
  if (controls.length < 11) throw new Fail(21, "SEARCHBOX form: " + controls.length + " controls, want 11");
  for (const c of controls) {
    const ax = await axCDP(cdp, "#" + c.id);
    const name = (ax && ax.name) || "";
    if (!c.label || name.indexOf(c.label) < 0) {
      throw new Fail(21, "SEARCHBOX name: #" + c.id + " computed name " + JSON.stringify(name) + ", visible label " + JSON.stringify(c.label));
    }
  }
  await axeAA(page, "search-options-open", "light");
  await page.keyboard.press("Escape");
  await until(
    "search-box: Escape closed the form and focus is back on its button",
    15000,
    async () => {
      const s = await formState();
      return !s.open && s.onButton && s.expanded === "false";
    },
    21,
    async () => JSON.stringify(await formState()),
  );

  // ---- 3. the form at phone width -----------------------------------------
  await page.setViewport({ width: 360, height: 740 });
  try {
    // Below 400 px the box's options button is clipped until the box has focus
    // (#802), so a phone user focuses the box first, exactly as here.
    await page.focus("input.search-input");
    await page.click(BTN);
    await until("search-box: the form opened at 360px", 15000, async () => (await formState()).open, 21, async () =>
      JSON.stringify(await formState()),
    );
    const fit = await page.evaluate(() => {
      const w = window.innerWidth;
      const form = document.getElementById("search-options").getBoundingClientRect();
      const off = [...document.querySelectorAll("#search-options input, #search-options select, #search-options button")]
        .map((c) => ({ id: c.id || c.textContent, r: c.getBoundingClientRect() }))
        .filter((c) => c.r.width <= 0 || c.r.left < 0 || c.r.right > w + 0.5)
        .map((c) => c.id + "@" + Math.round(c.r.left) + ".." + Math.round(c.r.right));
      return { w, left: form.left, right: form.right, top: form.top, off };
    });
    if (fit.left < 0 || fit.right > fit.w + 0.5 || fit.top < 0 || fit.off.length > 0) {
      throw new Fail(21, "SEARCHBOX phone: at " + fit.w + "px the form or a control is off screen: " + JSON.stringify(fit));
    }
    await axeAA(page, "search-options-phone", "light");
    await page.keyboard.press("Escape");
  } finally {
    await page.setViewport({ width: 1680, height: 1100 });
  }

  // ---- 4. by meaning (ADR-067) ---------------------------------------------
  // The server has it on (a11y-e2e.sh), so this is also the only place where the
  // image's own model answers a search in the app.
  await load(page, "#/search/Grand");
  const MEANING = ".search-sort button:nth-of-type(3)";
  await waitForSelectorD(page, MEANING, { timeout: 30000 });
  const before = await axCDP(cdp, MEANING);
  if (!before || before.role !== "button" || before.name !== "By meaning" || String(before.props.pressed) !== "false") {
    throw new Fail(21, "SEARCHBOX by meaning: computed " + JSON.stringify(before) + ", want a button By meaning, not pressed");
  }
  await page.click(MEANING);
  const meaningState = () =>
    page.evaluate(() => ({
      query: document.querySelector("input.search-input").value,
      note: !!document.querySelector(".search-meaning-note"),
      rows: document.querySelectorAll("ul.messages > li").length,
      marked: document.querySelectorAll("ul.messages .tag-meaning").length,
      error: (document.querySelector(".empty.error") || {}).textContent || null,
    }));
  await until(
    "search-box: by meaning lists messages and marks those it found",
    60000,
    async () => {
      const s = await meaningState();
      return s.query === 'about:"Grand"' && s.note && s.marked > 0 && s.error === null;
    },
    21,
    async () => JSON.stringify(await meaningState()),
  );
  const after = await axCDP(cdp, MEANING);
  if (!after || String(after.props.pressed) !== "true") {
    throw new Fail(21, "SEARCHBOX by meaning: computed " + JSON.stringify(after) + " when it is on, want pressed");
  }
  await injectAxe(page);
  await axeAA(page, "search-by-meaning", "light");

  tally.searchBox = 1;
  console.log(
    "search-box        combobox ok (role, expanded, activedescendant, Escape); options form ok (" +
      controls.length +
      " named controls, focus in/out, fits 360px)",
  );
}

/**
 * SETTINGS › NOTIFICATIONS AND › SENDERS (#59).
 *
 * Both rows are opened by URL, run through axe (AA, light), and then asked the
 * one thing axe's AA rules do not check: that every control's COMPUTED name
 * contains the words printed beside it (WCAG 2.5.3, label in name). axe's rule
 * for that, `label-content-name-mismatch`, is experimental and off in the
 * wcag2a/aa set this lane gates on, so a control whose aria-label replaced its
 * label would pass axe here while a speech user saying "allow VIPs" missed it.
 * The quiet-hours days are also asserted to be a NAMED group, the structure a
 * screen reader announces before the first day.
 *
 * ⚠ THE NEGATIVE CONTROL RUNS IN THE SAME STEP: an aria-label that does not
 * contain the visible words is put on "Allow VIPs during quiet hours", and
 * the same check must go red on exactly that control. A defect axe's AA set
 * cannot see, by construction — which is the point of this check existing.
 * Exit 22.
 */
async function labelInNameProblems(page, cdp, scope) {
  const controls = await page.evaluate((sel) => {
    let n = 0;
    return [...document.querySelectorAll(sel + " input, " + sel + " select")].map((c) => {
      if (!c.id) c.id = "a11y-notify-" + n++;
      const label = c.closest("label");
      const words = label
        ? [...label.childNodes]
            .filter((k) => k !== c)
            .map((k) => (k.textContent || "").trim())
            .join(" ")
            .trim()
        : "";
      return { id: c.id, label: words };
    });
  }, scope);
  const bad = [];
  for (const c of controls) {
    const ax = await axCDP(cdp, "#" + c.id);
    const name = ((ax && ax.name) || "").trim();
    if (!c.label || name.indexOf(c.label) < 0) bad.push({ id: c.id, label: c.label, name });
  }
  return { count: controls.length, bad };
}

/**
 * ARCHIVE FROM A NOTIFICATION (#366, ADR-073), in the browser's own service worker: a
 * push is delivered through CDP, the notification it shows is pressed, and the mailbox is
 * read back over JMAP. web/src/app/sw.test.ts covers every other answer; this is the one
 * place where the worker, its sign-in, the CSRF guard and the server are all real.
 *
 * The press is an event made inside the worker, because no protocol presses a
 * notification. Such an event may not extend the worker's life nor focus a tab, so
 * waitUntil is replaced, and Reply is checked by opening the address it leads to.
 *
 * A BROWSER OF ITS OWN, because this lane is served over plain HTTP, where a browser has
 * no service worker at all. The flag makes it treat this one address as secure; the rest
 * of the lane keeps the browser it has always had.
 */
async function notificationButtons() {
  const browser = await puppeteer.launch({
    args: [
      "--no-sandbox",
      "--disable-setuid-sandbox",
      "--disable-dev-shm-usage",
      "--unsafely-treat-insecure-origin-as-secure=" + new URL(BASE).origin,
    ],
  });
  try {
    const page = await browser.newPage();
    await page.goto(BASE + "/#/inbox/all", { waitUntil: "networkidle2", timeout: 60000 });
    await pressNotification(browser, page, await page.createCDPSession());
  } finally {
    await browser.close();
  }
}

async function pressNotification(browser, page, cdp) {
  const fail = (why) => new Fail(22, "NOTIFY buttons: " + why);
  const jmap = (calls) =>
    page.evaluate(async (methodCalls) => {
      const r = await fetch("/jmap", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ using: ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail"], methodCalls }),
      });
      return (await r.json()).methodResponses.map((m) => m[1]);
    }, calls);
  const [boxes] = await jmap([["Mailbox/get", { ids: null, properties: ["id", "role"] }, "b"]]);
  const box = (role) => (boxes.list.find((b) => b.role === role) || {}).id;
  const inbox = box("inbox");
  const archive = box("archive");
  const [found] = await jmap([["Email/query", { filter: { inMailbox: inbox }, limit: 1 }, "q"]]);
  const id = found.ids && found.ids[0];
  if (!inbox || !archive || !id) throw fail("no Inbox, Archive or message to press on");
  const where = async () => (await jmap([["Email/get", { ids: [id], properties: ["mailboxIds", "keywords", "subject"] }, "g"]]))[0].list[0];
  const before = await where();

  await browser.defaultBrowserContext().overridePermissions(new URL(BASE).origin, ["notifications"]);
  const registration = new Promise((resolve) =>
    cdp.on("ServiceWorker.workerRegistrationUpdated", (e) => {
      const r = e.registrations.find((x) => !x.isDeleted);
      if (r) resolve(r.registrationId);
    }),
  );
  await cdp.send("ServiceWorker.enable");
  const registrationId = await Promise.race([registration, new Promise((r) => setTimeout(r, 30000, null))]);
  if (!registrationId) throw fail("the service worker is not registered");
  // Registered is not active: a push that arrives while the worker is still being installed
  // is dropped, and nothing says so.
  const active = await page.evaluate(
    () => Promise.race([navigator.serviceWorker.ready.then(async ({ active: w }) => {
      while (w.state !== "activated") await new Promise((r) => w.addEventListener("statechange", r, { once: true }));
      return true;
    }), new Promise((r) => setTimeout(r, 30000, false))]),
  );
  if (!active) throw fail("the service worker does not become active");

  const tag = "message-" + id;
  await cdp.send("ServiceWorker.deliverPushMessage", {
    origin: new URL(BASE).origin,
    registrationId,
    data: JSON.stringify({
      title: "Ann",
      body: "Lunch",
      url: "/#/inbox?m=" + id,
      tag,
      ref: id,
      actions: [{ action: "archive", title: "Archive" }, { action: "reply", title: "Reply" }],
      said: { handled: "Already handled", failed: "Not archived" },
    }),
  });
  const target = await browser.waitForTarget((x) => x.type() === "service_worker" && x.url().endsWith("/sw.js"), { timeout: 30000 });
  const worker = await target.worker();
  const shown = () =>
    worker.evaluate(
      async (t) => (await self.registration.getNotifications({ tag: t })).map((n) => ({ title: n.title, body: n.body, actions: n.actions.map((a) => a.title) })),
      tag,
    );
  await until("NOTIFY buttons: the notification is shown", 15000, async () => (await shown()).length === 1, 22);
  const first = (await shown())[0];
  if (first.title !== "Ann" || first.body !== "Lunch" || first.actions.join() !== "Archive,Reply") {
    throw fail("shown as " + JSON.stringify(first));
  }
  const press = () =>
    worker.evaluate(async (t) => {
      const [notification] = await self.registration.getNotifications({ tag: t });
      const waits = [];
      const event = new NotificationEvent("notificationclick", { notification, action: "archive" });
      Object.defineProperty(event, "waitUntil", { value: (p) => waits.push(p) });
      self.dispatchEvent(event);
      await Promise.all(waits);
    }, tag);

  await press();
  const after = await where();
  if (!after.mailboxIds[archive] || after.mailboxIds[inbox]) throw fail("pressed Archive, and the message is in " + JSON.stringify(after.mailboxIds));
  if ((await shown()).length !== 0) throw fail("archived, and still shown: " + JSON.stringify(await shown()));

  // Pressed again on the same message: nothing moves, and it says so. That it says
  // something here is also what shows that saying nothing above was an answer.
  await worker.evaluate((t, ref) => self.registration.showNotification("Ann", { tag: t, data: { ref, url: "/", said: { handled: "Already handled", failed: "Not archived" } } }), tag, id);
  await press();
  const again = await shown();
  if (again.length !== 1 || again[0].body !== "Already handled") throw fail("a second press said " + JSON.stringify(again));

  // As it was, for the checks that follow.
  const back = { ["mailboxIds/" + inbox]: true };
  if (!before.keywords.$seen) back["keywords/$seen"] = null;
  await jmap([["Email/set", { update: { [id]: back } }, "s"]]);
  const restored = await where();
  if (!restored.mailboxIds[inbox]) throw fail("could not put the message back: " + JSON.stringify(restored));
  await worker.evaluate(async (t) => (await self.registration.getNotifications({ tag: t })).forEach((n) => n.close()), tag);

  await page.goto(BASE + "/#/inbox?m=" + id + "&compose=reply:" + id, { waitUntil: "networkidle2", timeout: 60000 });
  await waitForSelectorD(page, ".compose", { timeout: 30000 });
  const subject = await until("NOTIFY buttons: Reply's address opens a reply", 15000, () =>
    page.evaluate(() => [...document.querySelectorAll(".compose input")].map((i) => i.value).find((v) => /^Re:/i.test(v)) || null), 22);
  console.log("notify-buttons    Archive moved the message, a second press moved nothing, Reply opens " + JSON.stringify(subject));
}

async function notifySurfaces(page, cdp) {
  await notificationButtons();
  await load(page, "#/settings/notifications");
  await waitForSelectorD(page, "form.quiet-hours", { timeout: 30000 });
  await injectAxe(page);
  await axeAA(page, "settings-notifications", "light");
  const quiet = await labelInNameProblems(page, cdp, "form.quiet-hours");
  if (quiet.count < 12) throw new Fail(22, "NOTIFY quiet-hours: " + quiet.count + " controls, want >= 12 (on, from, until, 7 days, zone, VIPs)");
  if (quiet.bad.length > 0) throw new Fail(22, "NOTIFY name: " + JSON.stringify(quiet.bad));
  const days = await axCDP(cdp, "fieldset.quiet-hours-days");
  if (!days || days.role !== "group" || !days.name) {
    throw new Fail(22, "NOTIFY days: computed " + JSON.stringify(days) + ", want a named group");
  }

  // The in-run negative control (see the header).
  await page.evaluate(() => {
    const box = [...document.querySelectorAll("form.quiet-hours label")]
      .find((l) => (l.textContent || "").trim() === "Allow VIPs during quiet hours")
      .querySelector("input");
    box.setAttribute("aria-label", "Toggle");
  });
  const broken = await labelInNameProblems(page, cdp, "form.quiet-hours");
  tally.controlsRun += 1;
  if (!broken.bad.some((b) => b.label === "Allow VIPs during quiet hours")) {
    throw new Fail(22, "NOTIFY CONTROLPASSED label-in-name — an aria-label replacing the visible words went unseen: " + JSON.stringify(broken));
  }
  tally.controlsTripped += 1;
  console.log("control notify-label-in-name tripped=yes");

  // Per-account switches, when the fixture's accounts have answered.
  await load(page, "#/settings/notifications");
  await waitForSelectorD(page, "form.quiet-hours", { timeout: 30000 });
  const accounts = await labelInNameProblems(page, cdp, ".settings-page fieldset.menu-group");
  if (accounts.bad.length > 0) throw new Fail(22, "NOTIFY name (row): " + JSON.stringify(accounts.bad));

  // Settings › Senders is two links into Contacts since #816 (its "mark an
  // address" form moved there, and CONTACTS asserts that page).
  await load(page, "#/settings/senders");
  await waitForSelectorD(page, ".senders-links a", { timeout: 30000 });
  await injectAxe(page);
  await axeAA(page, "settings-senders", "light");
  const senders = await page.evaluate(() =>
    [...document.querySelectorAll(".senders-links a")].map((a) => [a.textContent.trim(), a.getAttribute("href")]),
  );
  if (senders.length !== 2 || senders[0][1] !== "#/contacts?filter=vip" || senders[1][1] !== "#/contacts?filter=blocked") {
    throw new Fail(22, "NOTIFY senders: the links into Contacts are " + JSON.stringify(senders));
  }
  // Settings › Signed-in devices (#937). This fixture signs in with dev-auth,
  // which has no sessions, so the row shows its development-mode sentence: the
  // page is still opened by URL and put through axe in a real browser, where
  // jsdom's vitest pass cannot check contrast or target size. The loaded list
  // needs a real OIDC session and is covered by vitest (DevicesRow.test.tsx).
  await load(page, "#/settings/devices");
  await waitForSelectorD(page, ".devices-none", { timeout: 30000 });
  await injectAxe(page);
  await axeAA(page, "settings-devices", "light");

  tally.notify = 1;
  console.log(
    "notify            quiet hours " + quiet.count + " controls named by their labels, days a named group; row " +
      accounts.count + " controls; senders ok; label-in-name control tripped",
  );
}

/**
 * SETTINGS › CLEAN UP (#53).
 *
 * Opened by URL and run through axe (AA, light). Then two facts axe does not
 * check: every control of the ranking form is named by its visible label
 * (labelInNameProblems, as NOTIFY), and every row's ACTION GROUP is named by
 * its row — the buttons say only "Archive all", "Block…", and it is the group's
 * name that tells a screen-reader user whose mail they are about to move. axe
 * does not require a role=group to have a name, so a group that lost its
 * aria-labelledby passes axe and leaves every row's buttons indistinguishable.
 * The in-run negative control strips exactly that from the first row and
 * requires the check to go red. Needs the fixture's mail to have produced at
 * least one ranked row; a ranking with none is NOFIXTURE, not a pass. Exit 23.
 */
async function cleanupGroupProblems(page, cdp) {
  const ids = await page.evaluate(() => {
    let n = 0;
    return [...document.querySelectorAll("li.cleanup-item .cleanup-actions")].map((g) => {
      if (!g.id) g.id = "a11y-cleanup-" + n++;
      const nameEl = g.closest("li").querySelector(".senders-name");
      return { id: g.id, row: nameEl ? (nameEl.textContent || "").trim() : "" };
    });
  });
  const bad = [];
  for (const g of ids) {
    const ax = await axCDP(cdp, "#" + g.id);
    if (!ax || ax.role !== "group" || !ax.name || ax.name.indexOf(g.row) < 0) bad.push({ id: g.id, row: g.row, ax });
  }
  return { count: ids.length, bad };
}

async function cleanupSurfaces(page, cdp) {
  await load(page, "#/settings/cleanup");
  await waitForSelectorD(page, "form.cleanup-controls", { timeout: 30000 });
  // All time, so the fixture's mail ranks whatever dates it was built with.
  await page.select("form.cleanup-controls select", "all");
  await until(
    "cleanup: the ranking has rows",
    30000,
    () => page.evaluate(() => document.querySelectorAll("li.cleanup-item .cleanup-actions").length > 0),
    14,
    () => page.evaluate(() => (document.querySelector(".settings-page [role=status]") || {}).textContent || "no status"),
  );
  await injectAxe(page);
  await axeAA(page, "settings-cleanup", "light");
  const controls = await labelInNameProblems(page, cdp, "form.cleanup-controls");
  if (controls.count < 6 || controls.bad.length > 0) {
    throw new Fail(23, "CLEANUP controls: " + JSON.stringify(controls) + ", want >= 6 named by their labels");
  }
  const groups = await cleanupGroupProblems(page, cdp);
  if (groups.bad.length > 0) throw new Fail(23, "CLEANUP group: " + JSON.stringify(groups.bad));

  // The in-run negative control (see the header).
  await page.evaluate(() => {
    document.querySelector("li.cleanup-item .cleanup-actions").removeAttribute("aria-labelledby");
  });
  const broken = await cleanupGroupProblems(page, cdp);
  tally.controlsRun += 1;
  if (broken.bad.length === 0) {
    throw new Fail(23, "CLEANUP CONTROLPASSED group-name — an action group with no name went unseen");
  }
  tally.controlsTripped += 1;
  console.log("control cleanup-group-name tripped=yes");
  tally.cleanup = 1;
  console.log(
    "cleanup           " + controls.count + " controls named by their labels; " + groups.count +
      " row action groups named by their rows; group-name control tripped",
  );
}

/**
 * THE CALENDAR INVITATION CARD (#725).
 *
 * Opened by id (the fixture filed it in Archive, off the desk) and run through
 * axe (AA, light). Then what axe cannot judge: that the card is a region named
 * for the event, that the answers are a NAMED group of three buttons named by
 * their words, and — the one that matters — that each button's `aria-pressed`
 * IS the answer the server has recorded. A pressed state that lies is valid
 * ARIA, so axe passes it; a screen-reader user is then told they accepted a
 * meeting they did not, or not told they did.
 *
 * The sequence: nothing pressed; the in-run NEGATIVE CONTROL (Accept's
 * aria-pressed forced to "true" while the server has no answer — the check must
 * go red); reload; press Accept and wait for the SERVER's answer to press it
 * (the card reloads the thread, so this is the recorded state, not the click);
 * then the toast's Undo, after which nothing is pressed again. The Undo lands
 * inside the server's Undo Send window, so nothing reaches SMTP. Exit 24.
 */
/**
 * A FOLDED MESSAGE, ON PURPOSE (#759).
 *
 * The fixture filed a two-message conversation in Archive and marked the first
 * one read, so opening the second folds the first to a one-line button. axe
 * (AA, light) runs over that pane — the surface that used to reach the lane
 * only by accident, behind another step's overlay, where axe flagged
 * label-content-name-mismatch on it. Then the fact itself, read from the
 * accessibility tree: each folded button's computed NAME contains the text it
 * SHOWS (WCAG 2.5.3 Label in Name — a speech-input user says what they see).
 * Whitespace is ignored on both sides, because the name is computed from
 * inline spans and the point is the words, not their spacing.
 *
 * The in-run negative control puts back the defect: an aria-label that names
 * the sender but not the preview. The check must go red. Exit 27.
 */
async function foldedNameProblems(page, cdp) {
  const ids = await page.evaluate(() => {
    let n = 0;
    return [...document.querySelectorAll("button.message-folded")].map((b) => {
      if (!b.id) b.id = "a11y-folded-" + n++;
      return { id: b.id, visible: (b.innerText || b.textContent || "").trim() };
    });
  });
  const squash = (s) => (s || "").replace(/\s+/g, "").toLowerCase();
  const bad = [];
  for (const b of ids) {
    const ax = await axCDP(cdp, "#" + b.id);
    if (!ax || ax.role !== "button" || !b.visible || squash(ax.name).indexOf(squash(b.visible)) < 0) {
      bad.push({ id: b.id, visible: b.visible, name: ax && ax.name, role: ax && ax.role });
    }
  }
  return { count: ids.length, bad };
}

async function foldedSurfaces(page, cdp) {
  await load(page, "#/all?m=" + FIX.folded.openId);
  await waitForSelectorD(page, "aside.thread-pane", { timeout: 30000 });
  await until(
    "folded: the pane folds the read message",
    30000,
    () => page.evaluate(() => document.querySelectorAll("button.message-folded").length > 0),
    27,
    () => page.evaluate(() => (document.querySelector("aside.thread-pane") || {}).innerText || "no pane"),
  );
  await injectAxe(page);
  await axeAA(page, "reading-pane-folded", "light");
  const ok = await foldedNameProblems(page, cdp);
  if (ok.count < 1 || ok.bad.length > 0) {
    throw new Fail(27, "FOLDED name: " + JSON.stringify(ok));
  }

  // The in-run negative control (see above).
  await page.evaluate(() => {
    document.querySelector("button.message-folded").setAttribute("aria-label", "Show the message from Grace Hopper");
  });
  const broken = await foldedNameProblems(page, cdp);
  tally.controlsRun += 1;
  if (broken.bad.length === 0) {
    throw new Fail(27, "FOLDED CONTROLPASSED label-in-name — a folded button named without its visible preview went unseen");
  }
  tally.controlsTripped += 1;
  console.log("control folded-label-in-name tripped=yes");
  tally.folded = 1;
  console.log("folded            " + ok.count + " folded button(s) named by their visible text; label-in-name control tripped");
}

async function invitePressedProblems(cdp, want) {
  const bad = [];
  const names = ["Accept", "Maybe", "Decline"];
  for (let i = 0; i < names.length; i++) {
    const ax = await axCDP(cdp, "section.invite-card .invite-actions button:nth-of-type(" + (i + 1) + ")");
    if (!ax || ax.role !== "button" || ax.name !== names[i]) {
      bad.push({ want: names[i], got: ax && { role: ax.role, name: ax.name } });
      continue;
    }
    const pressed = String(ax.props.pressed);
    const expect = want === names[i] ? "true" : "false";
    if (pressed !== expect) bad.push({ button: names[i], pressed, want: expect });
  }
  return bad;
}

// ---------------------------------------------------------------------------
// THE LINK WARNING PAGE AND THE READER'S NOTE (#418, ADR-063) — exit 40 LINKWARN
// ---------------------------------------------------------------------------
//
// The server runs with MAILROOM_LINK_WARN_SIGNALS=userinfo, and the fixture
// message holds one link with a user name in front of the host next to one
// ordinary link. What is asserted:
//
//   * the reader: ONE note above the message, a note and not a live region (so it
//     is read where the reader finds it, once, and never again when the pane
//     updates); the flagged link's accessible name is its visible text (the small
//     sign after it has an empty alternative); the ordinary link's address is the
//     one the sender wrote.
//   * the page: opened by a click AND by Enter on the focused link (both open a
//     new tab, because the server forces target="_blank" on every link). On it:
//     axe AA, the lane's AAA contrast pass and axe's target-size rule, in light
//     and dark; exactly one h1 and one main landmark; focus on "Back to the
//     message"; Escape back to the message; no sideways scroll at 360 px.
//   * two in-run negative controls: with the warning signal off the server leaves
//     the link as the sender wrote it, and the "lands on the warning page" check
//     must trip; and an aria-label that replaces the visible words must be
//     reported by the name check.
//
// THE CONTROL FOR "SIGNAL OFF" IS NOT A SECOND SERVER. A second app container
// would need its own sync of the same mailbox. What the signal off changes, for
// the browser, is that the link's address stays the sender's own; the control
// writes exactly that into the frame (a non-web address, so no request leaves
// the browser) and asks the same question of it.
//
// WHAT IS REPORTED RATHER THAN ASSERTED: Escape on the page returns to the message
// in the page's own tab, so focus cannot return to the link (it lives in the
// original tab's message frame). The step prints where focus lands.

const LW_LINK = 'a[href*="/#/go/"]';

/** The message frame of the open message, or null. */
async function lwFrame(page) {
  const handle = await page.$("iframe.message-html");
  if (!handle) return null;
  try {
    return await handle.contentFrame();
  } catch (_e) {
    return null;
  }
}

async function openTheLinkWarnMessage(page) {
  await load(page, "#/all?m=" + FIX.linkWarn.id);
  await waitForSelectorD(page, "aside.thread-pane", { timeout: 30000 });
  await until("the open message is the link warning fixture", 30000, () =>
    page.evaluate((subject) => {
      const h = document.querySelector("h1.thread-subject");
      return !!h && h.textContent.indexOf(subject) >= 0;
    }, FIX.linkWarn.subject),
  );
  await until(
    "the message frame holds the flagged link",
    30000,
    async () => {
      const f = await lwFrame(page);
      if (!f) return false;
      try {
        return await f.evaluate((sel) => !!document.querySelector(sel), LW_LINK);
      } catch (_e) {
        return false;
      }
    },
    40,
  );
}

/** The computed name and role of a node INSIDE the message frame, through CDP:
 *  the frame's document is reached by piercing the iframe element. */
async function lwAxInFrame(cdp, selector) {
  const doc = await cdp.send("DOM.getDocument", { depth: -1, pierce: true });
  let inner = null;
  const walk = (n) => {
    if (inner || !n) return;
    if (n.nodeName === "IFRAME" && (n.attributes || []).some((a) => String(a).split(" ").includes("message-html")) && n.contentDocument) {
      inner = n.contentDocument;
      return;
    }
    for (const c of n.children || []) walk(c);
    if (n.contentDocument) walk(n.contentDocument);
  };
  walk(doc.root);
  if (!inner) return null;
  const found = await cdp.send("DOM.querySelector", { nodeId: inner.nodeId, selector });
  if (!found.nodeId) return null;
  const described = await cdp.send("DOM.describeNode", { nodeId: found.nodeId });
  const tree = await cdp.send("Accessibility.getPartialAXTree", { nodeId: found.nodeId, fetchRelatives: false });
  const node =
    (tree.nodes || []).find((n) => n.backendDOMNodeId === described.node.backendNodeId) ||
    (tree.nodes || [])[(tree.nodes || []).length - 1];
  if (!node) return null;
  return { role: node.role && node.role.value, name: node.name && node.name.value };
}

/** Everything wrong with the reader's marker, as sentences (empty = fine). */
async function lwReaderProblems(page, cdp) {
  const bad = [];
  const note = await page.evaluate(() => {
    const notes = Array.from(document.querySelectorAll(".link-guard-note"));
    const first = notes[0] || null;
    const live = first ? first.closest("[aria-live], [role=status], [role=alert], [role=log]") : null;
    const text = first ? (first.textContent || "").replace(/\s+/g, " ").trim() : "";
    const pane = ((document.querySelector("aside.thread-pane") || {}).innerText || "").replace(/\s+/g, " ");
    return {
      count: notes.length,
      role: first ? first.getAttribute("role") : null,
      live: !!live || (first ? first.hasAttribute("aria-live") : false),
      text,
      times: text ? pane.split(text).length - 1 : 0,
    };
  });
  if (note.count !== 1) bad.push("the pane has " + note.count + " link notes, want 1");
  if (note.count >= 1) {
    if (note.role !== "note") bad.push("the note's role is " + JSON.stringify(note.role) + ", want note");
    if (note.live) bad.push("the note is a live region, so it would be announced again when the pane updates");
    if (!note.text) bad.push("the note has no text");
    if (note.times !== 1) bad.push("the note's words are on screen " + note.times + " times, want 1");
    const ax = await axCDP(cdp, ".link-guard-note");
    if (!ax || ax.ignored || ax.role !== "note") bad.push("the accessibility tree does not expose the note: " + JSON.stringify(ax && { role: ax.role, ignored: ax.ignored }));
  }
  const frame = await lwFrame(page);
  if (!frame) return bad.concat(["no message frame"]);
  const links = await frame.evaluate(
    (sel, plainText, flaggedText) => {
      const pick = (text) => Array.from(document.querySelectorAll("a")).find((a) => (a.textContent || "").trim() === text) || null;
      const f = pick(flaggedText);
      const o = pick(plainText);
      return {
        flagged: f && {
          text: (f.textContent || "").trim(),
          href: f.getAttribute("href"),
          matches: f.matches(sel),
          ariaLabel: f.getAttribute("aria-label"),
          labelledby: f.getAttribute("aria-labelledby"),
          title: f.getAttribute("title"),
          after: getComputedStyle(f, "::after").content,
        },
        ordinary: o && { href: o.getAttribute("href"), matches: o.matches(sel), after: getComputedStyle(o, "::after").content },
      };
    },
    LW_LINK,
    FIX.linkWarn.plainText,
    FIX.linkWarn.linkText,
  );
  if (!links.flagged) return bad.concat(["the flagged link " + JSON.stringify(FIX.linkWarn.linkText) + " is not in the frame"]);
  if (!links.flagged.matches || !/\/#\/go\/[^/]+\/[^/]+\/\d+$/.test(links.flagged.href || "")) {
    bad.push("the flagged link goes to " + JSON.stringify(links.flagged.href) + ", want the warning page's /#/go/<message>/<part>/<n>");
  }
  if ((links.flagged.href || "").indexOf("evil.example") >= 0) bad.push("the flagged link's address still names the destination");
  if (links.flagged.ariaLabel || links.flagged.labelledby || links.flagged.title) {
    bad.push("the flagged link carries aria-label/aria-labelledby/title: " + JSON.stringify({ a: links.flagged.ariaLabel, b: links.flagged.labelledby, t: links.flagged.title }));
  }
  if (!links.flagged.after || links.flagged.after === "none" || links.flagged.after === "normal") {
    bad.push("the flagged link has no sign after it (::after content " + JSON.stringify(links.flagged.after) + ")");
  }
  const ax = await lwAxInFrame(cdp, LW_LINK);
  if (!ax || ax.role !== "link" || ax.name !== FIX.linkWarn.linkText) {
    bad.push("the flagged link's computed name is " + JSON.stringify(ax) + ", want a link named " + JSON.stringify(FIX.linkWarn.linkText));
  }
  if (!links.ordinary) bad.push("the ordinary link is not in the frame");
  else {
    if (links.ordinary.href !== "https://example.com/" || links.ordinary.matches) {
      bad.push("the ordinary link goes to " + JSON.stringify(links.ordinary.href) + ", want https://example.com/ untouched");
    }
    if (links.ordinary.after && links.ordinary.after !== "none" && links.ordinary.after !== "normal") {
      bad.push("the ordinary link carries the warning sign (::after content " + JSON.stringify(links.ordinary.after) + ")");
    }
  }
  return bad;
}

/** Opens the flagged link by `how` ("click" or "enter") and returns the tab that
 *  lands on the warning page, or null when none did within `ms`. Every tab this
 *  call opened that is not that tab is closed before it returns. */
async function lwOpenLink(page, browser, how, ms) {
  const before = new Set(await browser.pages());
  const waiting = browser
    .waitForTarget((t) => t.type() === "page" && t.url().indexOf("/#/go/") >= 0, { timeout: ms })
    .catch(() => null);
  const frame = await lwFrame(page);
  const flagged = frame ? await frame.$(LW_LINK + ", a[data-lw-control]") : null;
  if (!frame || !flagged) throw new Fail(40, "LINKWARN the message frame has no link to open");
  if (how === "click") {
    await flagged.click();
  } else {
    await flagged.focus();
    await page.keyboard.press("Enter");
  }
  const target = await waiting;
  let tab = null;
  if (target) tab = await target.page();
  for (const p of await browser.pages()) {
    if (!before.has(p) && p !== tab) await p.close().catch(() => {});
  }
  return tab;
}

/** axe's target-size rule (WCAG 2.2, 2.5.8) over the warning page's own content,
 *  as keychange's does; `examined` is printed because a rule that looked at
 *  nothing says nothing. */
async function lwTargetSize(tab) {
  return tab.evaluate(
    (shared) =>
      window.axe
        .run(document, Object.assign({}, shared, { runOnly: { type: "rule", values: ["target-size"] }, elementRef: true }))
        .then((r) => {
          const inside = (n) => !!n.element && !!n.element.closest("#go-page");
          return {
            bad: r.violations.flatMap((v) => v.nodes.filter(inside).map((n) => String(n.target[0]) + " " + (n.failureSummary || "").replace(/\s+/g, " ").slice(0, 160))),
            passed: r.passes.flatMap((v) => v.nodes.filter(inside)).length,
            incomplete: r.incomplete.flatMap((v) => v.nodes.filter(inside)).length,
          };
        }),
    AXE_SHARED,
  );
}

/** The facts of the warning page, as sentences when wrong. */
async function lwPageProblems(tab) {
  const f = await tab.evaluate(() => ({
    h1: document.querySelectorAll("h1").length,
    main: document.querySelectorAll("main, [role=main]").length,
    heading: (document.querySelector("h1") || {}).textContent || "",
    focus: document.activeElement ? (document.activeElement.textContent || "").trim() : "",
    focusTag: document.activeElement ? document.activeElement.tagName : "",
  }));
  const bad = [];
  if (f.h1 !== 1) bad.push(f.h1 + " h1 elements, want 1");
  if (f.main !== 1) bad.push(f.main + " main landmarks, want 1");
  if (f.focusTag !== "BUTTON" || f.focus !== "Back to the message") {
    bad.push("focus is on " + f.focusTag + " " + JSON.stringify(f.focus) + ", want the button Back to the message");
  }
  return bad;
}

/** The page's width at the phone: nothing scrolls sideways and no control sits
 *  past the right edge. Restores the desktop size. */
async function lwPhoneProblems(tab) {
  await tab.setViewport({ width: 360, height: 740 });
  await sleep(300);
  const r = await tab.evaluate(() => {
    const w = document.documentElement.clientWidth;
    const out = [];
    for (const el of document.querySelectorAll("#go-page *")) {
      const b = el.getBoundingClientRect();
      if (b.width > 0 && b.right > w + 1) out.push(el.tagName.toLowerCase() + "." + el.className + " right=" + Math.round(b.right));
    }
    return { w, sw: document.documentElement.scrollWidth, bw: document.body.scrollWidth, out: out.slice(0, 5) };
  });
  await tab.setViewport(DESKTOP_SIZE);
  const bad = [];
  if (r.sw > r.w + 1 || r.bw > r.w + 1) bad.push("at 360px the page scrolls sideways (scrollWidth " + r.sw + ", body " + r.bw + ", viewport " + r.w + ")");
  if (r.out.length) bad.push("at 360px these are past the right edge: " + r.out.join("; "));
  return bad;
}

async function lwCheckPage(tab, how, theme) {
  await tab.setViewport(DESKTOP_SIZE);
  await until(
    "the " + how + " tab shows the warning page (" + theme.name + ")",
    30000,
    () => tab.evaluate(() => !!document.querySelector("main#go-page h1#go-heading")),
    40,
    () => tab.evaluate(() => location.href + " " + ((document.body || {}).innerText || "").slice(0, 200)),
  );
  const shown = await tab.evaluate(() => document.documentElement.dataset["theme"]);
  if (shown !== theme.expect) throw new Fail(13, "NOTHEME link warning page (" + how + ") loaded with data-theme=" + shown + ", want " + theme.expect);
  const bad = await lwPageProblems(tab);
  if (bad.length) throw new Fail(40, "LINKWARN page (" + how + ", " + theme.name + "): " + bad.join("; "));
  if (how === "click") {
    await injectAxe(tab);
    await axeAA(tab, "link-warning-page", theme.name);
    await axeContrastAAA(tab, "link-warning-page", theme.name);
    const ts = await lwTargetSize(tab);
    console.log("axe link-warning-page " + theme.name + " target-size passed=" + ts.passed + " incomplete=" + ts.incomplete + " violations=" + ts.bad.length);
    if (ts.bad.length) throw new Fail(40, "LINKWARN target size (WCAG 2.2, 2.5.8) on the page, " + theme.name + ": " + ts.bad.join(" | "));
    if (ts.passed + ts.incomplete === 0) throw new Fail(40, "LINKWARN the target-size rule examined nothing on the page");
    const phone = await lwPhoneProblems(tab);
    if (phone.length) throw new Fail(40, "LINKWARN " + theme.name + ": " + phone.join("; "));
  }
}

async function linkWarnSurfaces(page, cdp, browser) {
  for (const theme of THEMES.slice(0, 2)) {
    await chooseTheme(page, theme);
    await openTheLinkWarnMessage(page);
    const shown = await page.evaluate(() => document.documentElement.dataset["theme"]);
    if (shown !== theme.expect) throw new Fail(13, "NOTHEME link warning reader loaded with data-theme=" + shown + ", want " + theme.expect);
    const readerBad = await lwReaderProblems(page, cdp);
    if (readerBad.length) throw new Fail(40, "LINKWARN reader (" + theme.name + "): " + readerBad.join("; "));
    await injectAxe(page);
    await axeAA(page, "link-warning-reader", theme.name);
    await axeContrastAAA(page, "link-warning-reader", theme.name);

    for (const how of ["click", "enter"]) {
      const tab = await lwOpenLink(page, browser, how, 30000);
      if (!tab) throw new Fail(40, "LINKWARN " + how + " on the flagged link (" + theme.name + ") did not land on the warning page");
      try {
        await lwCheckPage(tab, how, theme);
        if (how === "click") {
          // Escape: back to the message, in this tab.
          await tab.keyboard.press("Escape");
          await until(
            "Escape on the warning page returns to the message (" + theme.name + ")",
            30000,
            () => tab.evaluate((id) => !document.querySelector("#go-page") && location.hash.indexOf("m=" + id) >= 0 && !!document.querySelector("aside.thread-pane"), FIX.linkWarn.id),
            40,
            () => tab.evaluate(() => location.hash + " " + !!document.querySelector("#go-page")),
          );
          const focus = await tab.evaluate(() => (document.activeElement ? document.activeElement.tagName + " " + (document.activeElement.className || "") : "none"));
          console.log("link warning escape " + theme.name + " back at the message; focus is on " + focus.trim() + " (the page opens in its own tab, so focus does not return to the link; reported, not asserted)");
        }
      } finally {
        await tab.close().catch(() => {});
      }
      console.log("link warning " + theme.name + " opened by " + how + ": lands on the warning page");
    }
  }

  // ---- the in-run negative controls (light) ---------------------------------
  await chooseTheme(page, THEMES[0]);
  await openTheLinkWarnMessage(page);

  // 1. The warning signal off: the server leaves the link as the sender wrote it.
  // The same open-and-land question must say no. The stand-in address is not a web
  // address, so nothing leaves the browser.
  const frame = await lwFrame(page);
  await frame.evaluate((sel) => {
    const a = document.querySelector(sel);
    a.setAttribute("href", "about:blank#warning-signal-off");
    a.setAttribute("data-lw-control", "1");
  }, LW_LINK);
  tally.controlsRun += 1;
  const stray = await lwOpenLink(page, browser, "click", 4000);
  if (stray) {
    await stray.close().catch(() => {});
    throw new Fail(40, "LINKWARN CONTROLPASSED signal-off — a link the server left alone was reported as landing on the warning page");
  }
  tally.controlsTripped += 1;
  console.log("control link-warning-signal-off tripped=yes");

  // 2. A name that replaces the visible words must be reported by the name check.
  await openTheLinkWarnMessage(page);
  const frame2 = await lwFrame(page);
  await frame2.evaluate((sel) => document.querySelector(sel).setAttribute("aria-label", "Open"), LW_LINK);
  tally.controlsRun += 1;
  const broken = await lwReaderProblems(page, cdp);
  if (!broken.some((b) => b.indexOf("aria-label") >= 0 || b.indexOf("computed name") >= 0)) {
    throw new Fail(40, "LINKWARN CONTROLPASSED link-name — an aria-label replacing the visible words went unseen: " + JSON.stringify(broken));
  }
  tally.controlsTripped += 1;
  console.log("control link-warning-name tripped=yes");

  await chooseTheme(page, THEMES[0]);
  tally.linkWarn = 1;
}

// ---------------------------------------------------------------------------
// THE BUNDLE ON THE INBOX (ADR-065, #333) — exit 42 BUNDLE
// ---------------------------------------------------------------------------
//
// An area shown as a bundle has ONE ROW PER MEMBER, a second row of that
// member's actions (including Read as digest, which the digest step uses), and no line. The fixture is two messages from one sender,
// filed in Archive by the e2e script so no count above changes. This step
// brings them onto the Inbox and makes the bundle through the app's own calls:
//
//   Email/set (mailboxIds)            the move the app makes
//   Area/set (presentation, members)  Settings, and "Bundle mail like this"
//   Area/previewMemberMove, then Area/moveMemberMail with expectMove
//                                     "Move the N earlier messages too?"
//
// and PUTS EVERYTHING BACK when it is done (the bundle destroyed, the messages
// returned to Archive), so no later step sees a different desk.
//
// WHAT IS ASSERTED, in light and dark, at 360 px and at desktop width:
//   * exactly one member row, a `row` in the grid, saying the sender, "2 unread"
//     and the newest subject; no message rows until it is opened; no line;
//   * the four actions are visible buttons, outside any menu, whose accessible
//     name is their visible label, each described by the member's name, each
//     reached by Tab in order;
//   * opening the member shows exactly its two messages;
//   * axe AA and the lane's AAA contrast pass, and no sideways scroll at 360 px;
//   * an in-run negative control: an aria-label that replaces a visible label
//     must be reported by the same name check.

const BUNDLE_ACTIONS = ["Mark all read", "Archive all", "Unsubscribe", "Read as digest"];

async function bundleCall(page, calls) {
  return page.evaluate(async (list) => {
    const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
    const accountId = Object.values(sess.primaryAccounts)[0];
    const using = ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail", "urn:mailroom:desk"];
    const res = await fetch(sess.apiUrl, {
      method: "POST",
      credentials: "include",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({
        using,
        methodCalls: list.map((c, i) => [c[0], Object.assign({ accountId }, c[1]), "b" + i]),
      }),
    });
    const body = await res.json();
    return (body.methodResponses || []).map((r) => ({ name: r[0], value: r[1] }));
  }, calls);
}

function bundleOk(label, r) {
  if (!r || r.name === "error") throw new Fail(42, "BUNDLE setup " + label + " failed: " + JSON.stringify(r && r.value));
  return r.value;
}

// `name` is the bundle area's name. A destroyed area keeps its own label (as it
// does for a user), so a second step cannot reuse the first step's name.
async function bundleSetUp(page, name = FIX.bundle.name) {
  const fx = FIX.bundle;
  const [mb] = await bundleCall(page, [["Mailbox/get", { ids: null }]]);
  const boxes = bundleOk("Mailbox/get", mb).list || [];
  const inbox = boxes.find((m) => m.role === "inbox");
  const archive = boxes.find((m) => m.role === "archive");
  if (!inbox || !archive) throw new Fail(42, "BUNDLE setup: the account has no Inbox or no Archive");
  const move = (to, from) => {
    const patch = {};
    patch["mailboxIds/" + to.id] = true;
    patch["mailboxIds/" + from.id] = false;
    return { [fx.first.id]: patch, [fx.second.id]: Object.assign({}, patch) };
  };
  const [moved] = await bundleCall(page, [["Email/set", { update: move(inbox, archive) }]]);
  const m = bundleOk("Email/set (bring onto the Inbox)", moved);
  if (Object.keys(m.notUpdated || {}).length) throw new Fail(42, "BUNDLE setup: the move was refused: " + JSON.stringify(m.notUpdated));

  const member = { kind: "address", key: fx.address };
  const [made] = await bundleCall(page, [
    ["Area/set", { create: { b: { name, presentation: "bundle", members: [member] } } }],
  ]);
  const created = bundleOk("Area/set (create the bundle)", made);
  if (Object.keys(created.notCreated || {}).length) throw new Fail(42, "BUNDLE setup: the bundle was refused: " + JSON.stringify(created.notCreated));
  const area = created.created.b;
  if (area.presentation !== "bundle" || !(area.members || []).some((x) => x.key === fx.address)) {
    throw new Fail(42, "BUNDLE setup: the server did not hold a bundle with the member: " + JSON.stringify(area));
  }

  // "Move the N earlier messages too?" — the report first, then the move with the
  // count the report gave.
  const [pv] = await bundleCall(page, [["Area/previewMemberMove", { areaId: area.id, member }]]);
  const plan = bundleOk("Area/previewMemberMove", pv);
  if (plan.move !== 2) throw new Fail(42, "BUNDLE setup: the move report says " + plan.move + " messages would move, want 2: " + JSON.stringify(plan));
  const [mv] = await bundleCall(page, [["Area/moveMemberMail", { areaId: area.id, member, expectMove: plan.move }]]);
  const done = bundleOk("Area/moveMemberMail", mv);
  if (done.moved !== 2) throw new Fail(42, "BUNDLE setup: " + done.moved + " messages moved, want 2: " + JSON.stringify(done));
  console.log("bundle fixture: area " + area.id + " holds " + fx.address + "; 2 messages moved in");
  return { areaId: area.id, inbox, archive };
}

async function bundleTearDown(page, setup) {
  const fx = FIX.bundle;
  const back = {};
  back["mailboxIds/" + setup.archive.id] = true;
  back["mailboxIds/" + setup.inbox.id] = false;
  await bundleCall(page, [
    ["Area/set", { update: { [setup.areaId]: { members: [] } } }],
  ]);
  await bundleCall(page, [
    ["Email/set", { update: { [fx.first.id]: back, [fx.second.id]: Object.assign({}, back) } }],
    ["Area/set", { destroy: [setup.areaId] }],
  ]);
}

/** Everything wrong with the bundle's rows, as sentences (empty = fine). */
async function bundleProblems(page, cdp, areaName) {
  const bad = [];
  const fx = FIX.bundle;
  const info = await page.evaluate(() => {
    const members = Array.from(document.querySelectorAll("#desk-grid .bundle-member"));
    const first = members[0] || null;
    const li = first ? first.closest("li") : null;
    const actionsLi = document.querySelector("#desk-grid .bundle-actions");
    const buttons = actionsLi ? Array.from(actionsLi.querySelectorAll("button")) : [];
    return {
      members: members.length,
      memberText: first ? first.textContent.replace(/\s+/g, " ").trim() : "",
      expanded: first ? first.getAttribute("aria-expanded") : null,
      rowRole: li ? li.getAttribute("role") : null,
      inGrid: !!(li && li.closest('[role="grid"]')),
      messageRows: document.querySelectorAll('#desk-grid li[id*="-item-r-"]').length,
      line: !!document.querySelector("#desk-grid .desk-line"),
      menu: !!(actionsLi && actionsLi.querySelector('[aria-haspopup], [role="menu"], details, summary')),
      buttons: buttons.map((b) => ({
        text: (b.textContent || "").trim(),
        label: b.getAttribute("aria-label"),
        describedby: b.getAttribute("aria-describedby"),
        tabindex: b.tabIndex,
        disabled: b.disabled,
      })),
    };
  });
  if (info.members !== 1) bad.push("the bundle has " + info.members + " member rows, want 1");
  if (info.memberText.indexOf("Bundle Sender") < 0 || info.memberText.indexOf("2 unread") < 0 || info.memberText.indexOf("Bundle fixture: second") < 0) {
    bad.push("the member row does not say who, how many are unread and the newest subject: " + JSON.stringify(info.memberText));
  }
  if (info.rowRole !== "row" || !info.inGrid) bad.push("the member's row is not a row of the grid (role=" + info.rowRole + ")");
  if (info.line) bad.push("a line is drawn inside the bundle");
  if (info.menu) bad.push("the row actions hide behind a menu or disclosure");
  const names = info.buttons.map((b) => b.text);
  if (JSON.stringify(names) !== JSON.stringify(BUNDLE_ACTIONS)) bad.push("the row actions read " + JSON.stringify(names) + ", want " + JSON.stringify(BUNDLE_ACTIONS));
  for (let i = 0; i < info.buttons.length; i += 1) {
    const b = info.buttons[i];
    if (b.label !== null) bad.push("\"" + b.text + "\" carries an aria-label (" + JSON.stringify(b.label) + "): its name must be its visible words");
    if (b.tabindex < 0) bad.push("\"" + b.text + "\" is not reachable by Tab");
    if (!b.describedby) bad.push("\"" + b.text + "\" is not described by the member's name");
    const ax = await axCDP(cdp, "#desk-grid .bundle-actions button:nth-of-type(" + (i + 1) + ")");
    if (!ax || ax.name !== b.text) bad.push("\"" + b.text + "\" has the accessible name " + JSON.stringify(ax && ax.name) + ", want its visible label");
    if (ax && (!ax.description || ax.description.indexOf("Bundle Sender") < 0)) bad.push("\"" + b.text + "\" is described as " + JSON.stringify(ax && ax.description) + ", want the member's name");
  }
  void areaName;
  void fx;
  return bad;
}

async function bundleReachByTab(page) {
  // The real keyboard: focus the member's own button, then Tab through the
  // actions in order.
  await page.focus("#desk-grid .bundle-member");
  const seen = [];
  for (let i = 0; i < BUNDLE_ACTIONS.length; i += 1) {
    await page.keyboard.press("Tab");
    seen.push(await page.evaluate(() => (document.activeElement ? (document.activeElement.textContent || "").trim() : "")));
  }
  return seen;
}

async function bundleSurfaces(page, cdp) {
  const setup = await bundleSetUp(page);
  try {
    for (const theme of THEMES.slice(0, 2)) {
      await chooseTheme(page, theme);
      for (const size of [{ name: "desktop", width: 1440, height: 900 }, { name: "360", width: 360, height: 740 }]) {
        await page.setViewport({ width: size.width, height: size.height });
        await load(page, "#/inbox/" + setup.areaId);
        await until("the bundle's member row is on screen (" + theme.name + ", " + size.name + ")", 45000, () =>
          page.evaluate(() => !!document.querySelector("#desk-grid .bundle-member")), 42);
        const shown = await page.evaluate(() => document.documentElement.dataset["theme"]);
        if (shown !== theme.expect) throw new Fail(13, "NOTHEME bundle loaded with data-theme=" + shown + ", want " + theme.expect);

        const bad = await bundleProblems(page, cdp, FIX.bundle.name);
        if (bad.length) throw new Fail(42, "BUNDLE (" + theme.name + ", " + size.name + "): " + bad.join("; "));

        const reached = await bundleReachByTab(page);
        if (JSON.stringify(reached) !== JSON.stringify(BUNDLE_ACTIONS)) {
          throw new Fail(42, "BUNDLE (" + theme.name + ", " + size.name + "): Tab from the member row reached " + JSON.stringify(reached) + ", want " + JSON.stringify(BUNDLE_ACTIONS));
        }

        // Opening the member shows exactly its two messages.
        await page.click("#desk-grid .bundle-member");
        await until("the member's two messages are shown (" + theme.name + ", " + size.name + ")", 20000, () =>
          page.evaluate(() => document.querySelectorAll('#desk-grid li[id*="-item-r-"]').length === 2), 42,
          () => page.evaluate(() => document.querySelectorAll('#desk-grid li[id*="-item-r-"]').length + " message rows"));
        const expanded = await page.evaluate(() => document.querySelector("#desk-grid .bundle-member").getAttribute("aria-expanded"));
        if (expanded !== "true") throw new Fail(42, "BUNDLE (" + theme.name + ", " + size.name + "): the opened member says aria-expanded=" + expanded);

        if (size.name === "360") {
          const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
          if (overflow > 1) throw new Fail(42, "BUNDLE (" + theme.name + ", 360 px): the page scrolls sideways by " + overflow + " px");
          const clipped = await page.evaluate(() => {
            const row = document.querySelector("#desk-grid .bundle-actions");
            if (!row) return "no action row";
            const edge = row.getBoundingClientRect().right;
            return Array.from(row.querySelectorAll("button")).filter((b) => b.getBoundingClientRect().right > edge + 1).map((b) => b.textContent.trim()).join(", ");
          });
          if (clipped) throw new Fail(42, "BUNDLE (" + theme.name + ", 360 px): action buttons run past the row: " + clipped);
        }

        await injectAxe(page);
        await axeAA(page, "bundle-" + size.name, theme.name);
        // The bundle's own rows only: at 360 px the page also shows the Inbox
        // tabs and the phone's bottom bar, which this step does not own.
        await axeContrastAAA(page, "bundle-" + size.name, theme.name, "#desk-grid");
      }
    }
    await page.setViewport({ width: DESKTOP_SIZE.width, height: DESKTOP_SIZE.height });
    await chooseTheme(page, THEMES[0]);

    // ---- the in-run negative control -----------------------------------------
    // An aria-label that replaces a visible label must be reported by the same
    // check that passed above. Without this a name check that could not fail would
    // pass the same way.
    await load(page, "#/inbox/" + setup.areaId);
    await until("the bundle's member row is on screen (control)", 45000, () =>
      page.evaluate(() => !!document.querySelector("#desk-grid .bundle-member")), 42);
    await page.evaluate(() => {
      document.querySelector("#desk-grid .bundle-actions button:nth-of-type(2)").setAttribute("aria-label", "Put these away");
    });
    tally.controlsRun += 1;
    const broken = await bundleProblems(page, cdp, FIX.bundle.name);
    if (!broken.some((b) => b.indexOf("aria-label") >= 0)) {
      throw new Fail(42, "BUNDLE CONTROLPASSED name — an aria-label replacing a visible label went unseen: " + JSON.stringify(broken));
    }
    tally.controlsTripped += 1;
    console.log("control bundle-name tripped=yes");
    tally.bundle = 1;
  } finally {
    await page.setViewport({ width: DESKTOP_SIZE.width, height: DESKTOP_SIZE.height }).catch(() => {});
    await bundleTearDown(page, setup).catch((e) => console.log("bundle tear-down failed: " + (e && e.message ? e.message : String(e))));
  }
  await gotoHash(page, "#/inbox/all");
  await waitForDesk(page);
}

// ---------------------------------------------------------------------------
// THE INBOX AT 360 PX, WHOLE PAGE, AAA (#448) — exit 12 CONTRAST
// ---------------------------------------------------------------------------
//
// The bundle and digest steps scope their AAA run to their own rows, and the
// matrix steps measure at desktop width, so before this step the phone's own
// chrome (the bottom bar, the Inbox tabs drawn as pills on the sunken track) was
// measured by nobody. This step owns it: the Inbox at 360 px, unscoped, once per
// theme (light, dark). A failure takes the ordinary contrast path (exit 12): the
// element is fixed or named in scripts/a11y-contrast.allow with a measured floor.
// The precondition makes the step unable to pass vacuously: if the bottom bar or
// the tabs are not on the page, nothing phone-specific was measured.
async function phoneInboxContrastSurfaces(page) {
  try {
    for (const theme of THEMES.slice(0, 2)) {
      await chooseTheme(page, theme);
      await page.setViewport({ width: 360, height: 740 });
      await load(page, "#/inbox/all");
      await waitForDesk(page);
      const shown = await page.evaluate(() => document.documentElement.dataset["theme"]);
      if (shown !== theme.expect) throw new Fail(13, "NOTHEME phone-inbox loaded with data-theme=" + shown + ", want " + theme.expect);
      const chrome = await page.evaluate(() => ({
        bar: document.querySelectorAll(".bottom-bar .bottom-bar-item").length,
        tabs: document.querySelectorAll(".desk-tabs .desk-tab").length,
      }));
      if (chrome.bar < 2 || chrome.tabs < 1) {
        throw new Fail(12, "CONTRAST phone-inbox (" + theme.name + "): the phone chrome is not on the page (bottom bar items " + chrome.bar + ", tabs " + chrome.tabs + "), so nothing phone-specific was measured");
      }
      await injectAxe(page);
      await axeContrastAAA(page, "phone-inbox", theme.name);
    }
  } finally {
    await page.setViewport({ width: DESKTOP_SIZE.width, height: DESKTOP_SIZE.height }).catch(() => {});
  }
  await chooseTheme(page, THEMES[0]);
}

// ---------------------------------------------------------------------------
// THE DIGEST (ADR-065 section 5, #334) — exit 43 DIGEST
// ---------------------------------------------------------------------------
//
// "Read as digest" shows a bundle's, or one member's, unread messages one after
// another in one scroll. The fixture is the bundle step's two messages from one
// sender (each with an HTML part holding a remote image and a List-Unsubscribe
// header), brought onto the Inbox in a bundle by the same calls and put back
// afterwards (the messages also get their unread state back).
//
// WHAT IS ASSERTED, in light and dark, at 360 px and at desktop width:
//   * Read as digest on the bundle's row opens a modal dialog named by an h2,
//     with one h3 per message under it (newest first) and each message an
//     article named by its own h3; on a member's row it opens the same;
//   * every message has Mark as read and Archive, each a visible label equal to
//     its accessible name and described by the message's heading, and
//     Unsubscribe where the message offers it; Archive all read is disabled
//     while nothing is marked read; Close digest and Back to Inbox are there;
//   * EVERY MESSAGE FRAME has exactly the reader's sandbox (no same-origin, no
//     top navigation, no forms), no src, and a referrer policy; and from INSIDE
//     each frame (a script that got through, which the policy exists to stop)
//     the page, the top window, a sibling frame and local storage are all
//     refused with a SecurityError;
//   * Tab stays inside the digest, visits each message's controls in order, and
//     wraps; j and k move between messages; scrolling to the bottom marks nothing
//     read; Escape closes it from inside it and from the page, and focus goes
//     back to the button that opened it;
//   * Show remote content on one message leaves the other's still blocked;
//   * axe AA and the lane's AAA contrast pass on the digest's own region; no
//     sideways scroll and no control off the screen at 360 px;
//   * in-run negative control: a frame without a sandbox, added to the digest,
//     must be reported by the same sandbox check and by the reach probe.
// Then once, in light at desktop width, the verbs: Shift+I marks the current
// message read, Archive all read (Shift+E) archives exactly it, e archives the
// current one, and the digest says there is nothing left.

const DIGEST_SANDBOX = ["allow-popups", "allow-popups-to-escape-sandbox", "allow-scripts"];
const DIGEST_ORDER = ["Bundle fixture: second", "Bundle fixture: first"];

async function digestInfo(page) {
  return page.evaluate(() => {
    const d = document.querySelector(".digest");
    if (!d) return null;
    const text = (id) => {
      const el = id ? document.getElementById(id) : null;
      return el ? el.textContent.trim() : null;
    };
    return {
      role: d.getAttribute("role"),
      modal: d.getAttribute("aria-modal"),
      name: text(d.getAttribute("aria-labelledby")),
      headings: Array.from(d.querySelectorAll("h1,h2,h3,h4,h5,h6")).map((h) => ({
        level: Number(h.tagName.slice(1)),
        text: h.textContent.trim(),
      })),
      articles: Array.from(d.querySelectorAll("article.digest-message")).map((a) => ({
        name: text(a.getAttribute("aria-labelledby")),
        labelledby: a.getAttribute("aria-labelledby"),
        buttons: Array.from(a.querySelectorAll("button")).map((b) => ({
          text: b.textContent.trim(),
          label: b.getAttribute("aria-label"),
          describedby: b.getAttribute("aria-describedby"),
        })),
        frames: a.querySelectorAll("iframe").length,
      })),
      frames: Array.from(d.querySelectorAll("iframe")).map((f) => ({
        sandbox: f.getAttribute("sandbox"),
        referrer: f.getAttribute("referrerpolicy"),
        hasSrc: f.hasAttribute("src"),
        title: f.getAttribute("title"),
      })),
      header: Array.from(d.querySelectorAll(".digest-header button")).map((b) => ({ text: b.textContent.trim(), disabled: b.disabled })),
      foot: Array.from(d.querySelectorAll(".digest-done")).map((b) => b.textContent.trim()),
    };
  });
}

/** Everything wrong with the open digest's structure and frames, as sentences. */
async function digestProblems(page, cdp, title) {
  const bad = [];
  // A message's body and its Unsubscribe load when it comes near the screen (by
  // design: DigestView's "wanted"). At 360 px the second message starts far
  // below, so bring each into view in turn, as a reader scrolling would, then
  // return to the top so the focus checks that follow start where they expect.
  const count = await page.evaluate(() => document.querySelectorAll(".digest article").length);
  for (let i = 0; i < count; i++) {
    await page.evaluate((n) => {
      const a = document.querySelectorAll(".digest article")[n];
      if (a) a.scrollIntoView({ block: "center" });
    }, i);
    await sleep(400);
  }
  await page.evaluate(() => {
    const body = document.querySelector(".digest-body");
    if (body) body.scrollTop = 0;
  });
  const info = await digestInfo(page);
  if (!info) return ["no digest is open"];
  if (info.role !== "dialog" || info.modal !== "true") bad.push("the digest is not a modal dialog (role=" + info.role + ", aria-modal=" + info.modal + ")");
  if (info.name !== "Digest: " + title) bad.push("the digest is named " + JSON.stringify(info.name) + ", want " + JSON.stringify("Digest: " + title));
  const levels = info.headings.map((h) => h.level);
  if (JSON.stringify(levels) !== JSON.stringify([2, 3, 3])) bad.push("the headings are at levels " + JSON.stringify(levels) + ", want the digest at 2 and each message at 3 under it");
  const subjects = info.headings.slice(1).map((h) => h.text);
  if (JSON.stringify(subjects) !== JSON.stringify(DIGEST_ORDER)) bad.push("the messages read " + JSON.stringify(subjects) + ", want newest first " + JSON.stringify(DIGEST_ORDER));
  if (info.articles.length !== 2) bad.push("the digest has " + info.articles.length + " articles, want 2");
  info.articles.forEach((a, i) => {
    if (a.name !== DIGEST_ORDER[i]) bad.push("article " + (i + 1) + " is named " + JSON.stringify(a.name) + ", want its heading " + JSON.stringify(DIGEST_ORDER[i]));
    const names = a.buttons.map((b) => b.text);
    for (const want of ["Mark as read", "Archive", "Unsubscribe"]) {
      if (names.indexOf(want) < 0) bad.push("article " + (i + 1) + " has no " + want + " button (has " + JSON.stringify(names) + ")");
    }
    if (names.indexOf("Mark as read") > names.indexOf("Archive")) bad.push("article " + (i + 1) + " puts Archive before Mark as read");
    for (const b of a.buttons) {
      if (b.label !== null) bad.push("\"" + b.text + "\" in article " + (i + 1) + " carries an aria-label (" + JSON.stringify(b.label) + ")");
      if ((b.text === "Mark as read" || b.text === "Archive") && b.describedby !== a.labelledby) bad.push("\"" + b.text + "\" in article " + (i + 1) + " is not described by its message's heading");
    }
    if (a.frames !== 1) bad.push("article " + (i + 1) + " has " + a.frames + " message frames, want 1");
  });
  if (info.frames.length !== 2) bad.push("the digest has " + info.frames.length + " frames, want 2");
  info.frames.forEach((f, i) => {
    const tokens = (f.sandbox === null ? [] : f.sandbox.split(/\s+/).filter(Boolean)).sort();
    if (f.sandbox === null) bad.push("frame " + (i + 1) + " has no sandbox attribute");
    else if (JSON.stringify(tokens) !== JSON.stringify(DIGEST_SANDBOX)) bad.push("frame " + (i + 1) + " sandbox is " + JSON.stringify(f.sandbox) + ", want the reader's " + JSON.stringify(DIGEST_SANDBOX.join(" ")));
    if (f.referrer !== "no-referrer") bad.push("frame " + (i + 1) + " referrer policy is " + JSON.stringify(f.referrer));
    if (f.hasSrc) bad.push("frame " + (i + 1) + " loads from an address");
    if (!f.title) bad.push("frame " + (i + 1) + " has no title");
  });
  const head = info.header.map((b) => b.text);
  if (JSON.stringify(head) !== JSON.stringify(["Archive all read", "Close digest"])) bad.push("the digest header's buttons read " + JSON.stringify(head));
  if (info.header[0] && info.header[0].disabled !== true) bad.push("Archive all read is enabled while nothing is marked read");
  if (JSON.stringify(info.foot) !== JSON.stringify(["Back to Inbox"])) bad.push("the digest's last control reads " + JSON.stringify(info.foot) + ", want Back to Inbox");
  for (let i = 0; i < info.articles.length; i += 1) {
    for (const [n, text] of [[1, "Mark as read"], [2, "Archive"]]) {
      const ax = await axCDP(cdp, ".digest-body > article:nth-of-type(" + (i + 1) + ") .digest-actions button:nth-of-type(" + n + ")");
      if (!ax || ax.name !== text) bad.push("\"" + text + "\" in article " + (i + 1) + " has the accessible name " + JSON.stringify(ax && ax.name) + ", want its visible label");
      if (ax && (!ax.description || ax.description.indexOf(DIGEST_ORDER[i]) < 0)) bad.push("\"" + text + "\" in article " + (i + 1) + " is described as " + JSON.stringify(ax && ax.description) + ", want its message's subject");
    }
  }
  return bad;
}

/** From INSIDE each frame: what a script that got past the policy could reach.
 * Runs in the frame's own context (CDP), so it sees exactly what such a script
 * would: the origin the sandbox gave the frame. Every answer must be a refusal. */
async function digestReach(page) {
  const bad = [];
  const handles = await page.$$(".digest iframe");
  if (handles.length === 0) return ["there are no digest frames to probe"];
  let siblings = 0;
  for (let i = 0; i < handles.length; i += 1) {
    const frame = await handles[i].contentFrame();
    if (!frame) {
      bad.push("frame " + (i + 1) + " has no browsing context to probe");
      continue;
    }
    const r = await frame.evaluate(() => {
      const probe = (fn) => {
        try {
          fn();
          return "REACHED";
        } catch (e) {
          return e && e.name === "SecurityError" ? "refused" : "ERR " + (e && e.name);
        }
      };
      const out = {
        page: probe(() => parent.document.title),
        top: probe(() => top.document.title),
        storage: probe(() => window.localStorage.length),
        cookie: probe(() => document.cookie.length),
        siblings: [],
      };
      for (let j = 0; j < parent.frames.length; j += 1) {
        if (parent.frames[j] === window) continue;
        out.siblings.push(probe(() => parent.frames[j].document.title));
      }
      return out;
    });
    if (r.page !== "refused") bad.push("frame " + (i + 1) + ": REACHED the page (" + r.page + ")");
    if (r.top !== "refused") bad.push("frame " + (i + 1) + ": REACHED the top window (" + r.top + ")");
    if (r.storage !== "refused") bad.push("frame " + (i + 1) + ": REACHED local storage (" + r.storage + ")");
    if (r.cookie !== "refused") bad.push("frame " + (i + 1) + ": REACHED the page's cookies (" + r.cookie + ")");
    for (const s of r.siblings) {
      siblings += 1;
      if (s !== "refused") bad.push("frame " + (i + 1) + ": REACHED a sibling frame (" + s + ")");
    }
  }
  if (handles.length > 1 && siblings === 0) bad.push("no sibling frame was probed, so the sibling check proved nothing");
  return bad;
}

/** Tab through the open digest from its first message. */
async function digestTabProblems(page) {
  const bad = [];
  const first = await page.evaluate(() => {
    const a = document.activeElement;
    const arts = Array.from(document.querySelectorAll(".digest article.digest-message"));
    return arts.indexOf(a);
  });
  if (first !== 0) bad.push("the digest opened with focus on article index " + first + ", want the first message");
  const seen = [];
  for (let i = 0; i < 40; i += 1) {
    await page.keyboard.press("Tab");
    const at = await page.evaluate(() => {
      const a = document.activeElement;
      if (!a) return { inDigest: false, label: "", art: -1 };
      const art = a.closest ? a.closest("article.digest-message") : null;
      const arts = Array.from(document.querySelectorAll(".digest article.digest-message"));
      return {
        inDigest: !!(a.closest && a.closest(".digest")),
        label: (a.tagName === "IFRAME" ? "frame:" + a.getAttribute("title") : (a.textContent || "").trim()),
        art: art ? arts.indexOf(art) : -1,
      };
    });
    seen.push(at);
    if (!at.inDigest) {
      bad.push("Tab left the digest after " + (i + 1) + " presses, onto " + JSON.stringify(at.label));
      break;
    }
    if (at.label === "Close digest") break; // wrapped
  }
  const labels = seen.map((s) => s.label);
  const arts = seen.filter((s) => s.art >= 0).map((s) => s.art);
  if (labels[0] !== "Mark as read") bad.push("the first Tab from a message reached " + JSON.stringify(labels[0]) + ", want its Mark as read");
  if (labels[1] !== "Archive") bad.push("the second Tab reached " + JSON.stringify(labels[1]) + ", want Archive");
  for (let i = 1; i < arts.length; i += 1) if (arts[i] < arts[i - 1]) bad.push("Tab went back from message " + (arts[i - 1] + 1) + " to " + (arts[i] + 1));
  if (arts.indexOf(1) < 0) bad.push("Tab never reached the second message's controls: " + JSON.stringify(labels));
  if (labels.indexOf("Back to Inbox") < 0) bad.push("Tab never reached Back to Inbox: " + JSON.stringify(labels));
  if (labels[labels.length - 1] !== "Close digest") bad.push("Tab did not wrap to the start of the digest: " + JSON.stringify(labels));
  return bad;
}

async function digestOpenFrom(page, buttonSelector, label, ms) {
  await until("the digest's opening button is on screen (" + label + ")", 45000, () =>
    page.evaluate((sel) => !!document.querySelector(sel), buttonSelector), 43);
  await page.click(buttonSelector);
  await until("the digest is open with both messages and both frames (" + label + ")", ms || 45000, () =>
    page.evaluate(() => document.querySelectorAll(".digest article.digest-message").length === 2 && document.querySelectorAll(".digest iframe").length === 2), 43,
    () => page.evaluate(() => (document.querySelector(".digest") ? document.querySelectorAll(".digest article").length + " articles, " + document.querySelectorAll(".digest iframe").length + " frames" : "no digest")));
}

async function digestClosedWithFocusOn(page, label, selector) {
  await until("the digest is closed (" + label + ")", 20000, () => page.evaluate(() => !document.querySelector(".digest")), 43);
  await until("focus is back on the opening button (" + label + ")", 10000, () =>
    page.evaluate((sel) => { const a = document.activeElement; return !!(a && a.matches && a.matches(sel)); }, selector), 43,
    () => page.evaluate(() => { const a = document.activeElement; return a ? a.tagName + " " + (a.textContent || "").trim().slice(0, 40) : "nothing"; }));
}

async function digestSurfaces(page, cdp) {
  const fx = FIX.bundle;
  const digestName = FIX.bundle.name + " digest";
  const setup = await bundleSetUp(page, digestName);
  const HEAD_BTN = "#desk-grid .bundle-head button";
  const MEMBER_BTN = "#desk-grid .bundle-actions button:nth-of-type(4)";
  try {
    for (const theme of THEMES.slice(0, 2)) {
      await chooseTheme(page, theme);
      for (const size of [{ name: "desktop", width: 1440, height: 900 }, { name: "360", width: 360, height: 740 }]) {
        const where = theme.name + ", " + size.name;
        await page.setViewport({ width: size.width, height: size.height });
        await load(page, "#/inbox/" + setup.areaId);
        await until("the bundle's member row is on screen (" + where + ")", 45000, () =>
          page.evaluate(() => !!document.querySelector("#desk-grid .bundle-member")), 43);
        const shown = await page.evaluate(() => document.documentElement.dataset["theme"]);
        if (shown !== theme.expect) throw new Fail(13, "NOTHEME digest loaded with data-theme=" + shown + ", want " + theme.expect);

        // ---- from the bundle's own row ---------------------------------------
        const headText = await page.evaluate(() => (document.querySelector("#desk-grid .bundle-head") || { textContent: "" }).textContent.replace(/\s+/g, " ").trim());
        if (headText.indexOf(digestName) < 0 || headText.indexOf("2 unread") < 0 || headText.indexOf("Read as digest") < 0) {
          throw new Fail(43, "DIGEST (" + where + "): the bundle's row reads " + JSON.stringify(headText) + ", want its name, 2 unread and Read as digest");
        }
        await digestOpenFrom(page, HEAD_BTN, where);
        const bad = await digestProblems(page, cdp, digestName);
        const reach = await digestReach(page);
        if (bad.length || reach.length) throw new Fail(43, "DIGEST (" + where + "): " + bad.concat(reach).join("; "));

        const tabs = await digestTabProblems(page);
        if (tabs.length) throw new Fail(43, "DIGEST (" + where + "): " + tabs.join("; "));

        // j and k, and no marking by scrolling.
        await page.focus(".digest article.digest-message");
        await page.keyboard.press("j");
        const afterJ = await page.evaluate(() => Array.from(document.querySelectorAll(".digest article.digest-message")).indexOf(document.activeElement));
        await page.keyboard.press("k");
        const afterK = await page.evaluate(() => Array.from(document.querySelectorAll(".digest article.digest-message")).indexOf(document.activeElement));
        if (afterJ !== 1 || afterK !== 0) throw new Fail(43, "DIGEST (" + where + "): j then k put focus on messages " + afterJ + " then " + afterK + ", want 1 then 0");
        await page.evaluate(() => { const b = document.querySelector(".digest-body"); b.scrollTop = b.scrollHeight; });
        await sleep(400);
        const states = await page.evaluate(() => Array.from(document.querySelectorAll(".digest-state")).map((s) => s.textContent.trim()));
        if (JSON.stringify(states) !== JSON.stringify(["Unread", "Unread"])) throw new Fail(43, "DIGEST (" + where + "): after scrolling to the bottom the messages read " + JSON.stringify(states) + ", want both still Unread");

        // Remote content, per message. The newest is first.
        await page.evaluate(() => { const b = document.querySelector(".digest-body"); b.scrollTop = 0; });
        const remote = await page.evaluate(() => Array.from(document.querySelectorAll(".digest article.digest-message")).map((a) => Array.from(a.querySelectorAll("button")).filter((b) => b.textContent.trim() === "Show remote content").length));
        if (JSON.stringify(remote) !== JSON.stringify([1, 1])) throw new Fail(43, "DIGEST (" + where + "): Show remote content appears " + JSON.stringify(remote) + " times per message, want once on each");

        // ---- the sandbox control for this very surface ----------------------
        // Axe first, on the clean digest (banners and all), then the click.
        await injectAxe(page);
        await axeAA(page, "digest-" + size.name, theme.name, ".digest");
        await axeContrastAAA(page, "digest-" + size.name, theme.name, ".digest");

        if (size.name === "360") {
          const over = await page.evaluate(() => {
            const w = document.documentElement.clientWidth;
            const body = document.querySelector(".digest-body");
            const off = Array.from(document.querySelectorAll(".digest button")).filter((b) => { const r = b.getBoundingClientRect(); return r.right > w + 1 || r.left < -1; }).map((b) => b.textContent.trim());
            return { doc: document.documentElement.scrollWidth - w, body: body.scrollWidth - body.clientWidth, off };
          });
          if (over.doc > 1 || over.body > 1 || over.off.length) throw new Fail(43, "DIGEST (" + where + "): sideways overflow of " + over.doc + " px (page), " + over.body + " px (digest), controls off screen: " + JSON.stringify(over.off));
        }

        await page.click(".digest-body > article:nth-of-type(1) .remote-banner button");
        await until("the first message's remote-content choice shows (" + where + ")", 20000, () =>
          page.evaluate(() => Array.from(document.querySelectorAll(".digest article.digest-message")).map((a) => Array.from(a.querySelectorAll("button")).filter((b) => b.textContent.trim() === "Show remote content").length).join(",") === "0,1"), 43,
          () => page.evaluate(() => Array.from(document.querySelectorAll(".digest article.digest-message")).map((a) => Array.from(a.querySelectorAll("button")).filter((b) => b.textContent.trim() === "Show remote content").length).join(",")));
        const docs = await page.evaluate(() => Array.from(document.querySelectorAll(".digest iframe")).map((f) => f.srcdoc));
        if (docs[1].indexOf(' src="https://images.example.net/') >= 0) throw new Fail(43, "DIGEST (" + where + "): allowing the first message's images restored the second's");
        console.log("digest remote content " + where + ": first message " + (docs[0].indexOf(' src="https://images.example.net/') >= 0 ? "loads its image directly" : "loads through the image proxy or not at all") + "; second still blocked");

        // ---- Escape, from inside and from the page --------------------------
        await page.focus(".digest article.digest-message");
        await page.keyboard.press("Escape");
        await digestClosedWithFocusOn(page, where + ", Escape inside", ".bundle-head button");
        await digestOpenFrom(page, HEAD_BTN, where + " again");
        await page.evaluate(() => { if (document.activeElement && document.activeElement.blur) document.activeElement.blur(); });
        await page.keyboard.press("Escape");
        await digestClosedWithFocusOn(page, where + ", Escape from the page", ".bundle-head button");

        // ---- from one member's row ------------------------------------------
        await digestOpenFrom(page, MEMBER_BTN, where + " member");
        const memberInfo = await digestInfo(page);
        if (!memberInfo || memberInfo.name !== "Digest: Bundle Sender") throw new Fail(43, "DIGEST (" + where + "): the member's digest is named " + JSON.stringify(memberInfo && memberInfo.name) + ", want \"Digest: Bundle Sender\"");
        const mbad = await digestProblems(page, cdp, "Bundle Sender");
        if (mbad.length) throw new Fail(43, "DIGEST (" + where + ", member): " + mbad.join("; "));
        await page.focus(".digest article.digest-message");
        await page.keyboard.press("Escape");
        await digestClosedWithFocusOn(page, where + ", member Escape", "#desk-grid .bundle-actions button");
      }
    }
    await page.setViewport({ width: DESKTOP_SIZE.width, height: DESKTOP_SIZE.height });
    await chooseTheme(page, THEMES[0]);

    // ---- the in-run negative control -----------------------------------------
    // A frame with no sandbox, put into the digest, must be reported by the
    // sandbox check and by the probe from inside it, which here REACHES the page.
    await load(page, "#/inbox/" + setup.areaId);
    await digestOpenFrom(page, HEAD_BTN, "control");
    await page.evaluate(() => {
      const f = document.createElement("iframe");
      f.title = "rogue frame";
      f.srcdoc = "<p>rogue</p>";
      document.querySelector(".digest-body > article").appendChild(f);
    });
    await until("the rogue frame has loaded", 10000, () =>
      page.evaluate(() => { const f = document.querySelector('.digest iframe[title="rogue frame"]'); return !!(f && f.contentDocument && f.contentDocument.readyState === "complete"); }), 43);
    tally.controlsRun += 1;
    const cBad = await digestProblems(page, cdp, digestName);
    const cReach = await digestReach(page);
    if (!cBad.some((b) => b.indexOf("has no sandbox attribute") >= 0)) {
      throw new Fail(43, "DIGEST CONTROLPASSED sandbox — a frame with no sandbox attribute went unseen: " + JSON.stringify(cBad));
    }
    if (!cReach.some((b) => b.indexOf("REACHED the page") >= 0)) {
      throw new Fail(43, "DIGEST CONTROLPASSED reach — a frame that can read the page went unseen: " + JSON.stringify(cReach));
    }
    tally.controlsTripped += 1;
    console.log("control digest-sandbox tripped=yes");

    // ---- the verbs, once ---------------------------------------------------
    await load(page, "#/inbox/" + setup.areaId);
    await digestOpenFrom(page, HEAD_BTN, "verbs");
    await page.focus(".digest article.digest-message");
    await page.keyboard.press("j");
    await page.keyboard.down("Shift");
    await page.keyboard.press("I");
    await page.keyboard.up("Shift");
    await until("the second message reads Read after Shift+I", 20000, () =>
      page.evaluate(() => Array.from(document.querySelectorAll(".digest-state")).map((s) => s.textContent.trim()).join(",") === "Unread,Read"), 43,
      () => page.evaluate(() => Array.from(document.querySelectorAll(".digest-state")).map((s) => s.textContent.trim()).join(",")));
    const progress = await page.evaluate(() => document.querySelector(".digest-progress").textContent.trim());
    const enabled = await page.evaluate(() => !Array.from(document.querySelectorAll(".digest-header button")).find((b) => b.textContent.trim() === "Archive all read").disabled);
    if (progress !== "1 of 2 read" || !enabled) throw new Fail(43, "DIGEST verbs: after marking one read the digest says " + JSON.stringify(progress) + " and Archive all read is " + (enabled ? "enabled" : "disabled"));
    await page.keyboard.down("Shift");
    await page.keyboard.press("E");
    await page.keyboard.up("Shift");
    await until("Archive all read took exactly the read message", 20000, () =>
      page.evaluate(() => Array.from(document.querySelectorAll(".digest article.digest-message h3")).map((h) => h.textContent.trim()).join("|") === "Bundle fixture: second"), 43,
      () => page.evaluate(() => Array.from(document.querySelectorAll(".digest article.digest-message h3")).map((h) => h.textContent.trim()).join("|")));
    await untilToast(page, "the digest's archive offers Undo", "rchived");
    await page.keyboard.press("e");
    await until("the digest says nothing is left", 20000, () =>
      page.evaluate(() => { const e = document.querySelector(".digest-empty"); return !!e && e.textContent.trim() === "Nothing unread to read here."; }), 43);
    await page.keyboard.press("Escape");
    await until("the digest closed after the last archive", 10000, () => page.evaluate(() => !document.querySelector(".digest")), 43);

    tally.digest = 1;
  } finally {
    await page.setViewport({ width: DESKTOP_SIZE.width, height: DESKTOP_SIZE.height }).catch(() => {});
    await digestResetMessages(page, setup).catch(() => {});
    await bundleTearDown(page, setup).catch((e) => console.log("digest tear-down failed: " + (e && e.message ? e.message : String(e))));
  }
  await gotoHash(page, "#/inbox/all");
  await waitForDesk(page);
}

/** Back to the fixture's start: unread, and on the Inbox. (The verbs step
 * archives and reads them; the bundle's own tear-down puts them in Archive.) */
async function digestResetMessages(page, setup) {
  const fx = FIX.bundle;
  const patch = { "keywords/$seen": null };
  patch["mailboxIds/" + setup.inbox.id] = true;
  patch["mailboxIds/" + setup.archive.id] = false;
  await bundleCall(page, [["Email/set", { update: { [fx.first.id]: patch, [fx.second.id]: Object.assign({}, patch) } }]]);
}

// ---------------------------------------------------------------------------
// The S/MIME notice on an encrypted message (#431)
// ---------------------------------------------------------------------------

const SMIME_ENCRYPTED_TEXT =
  "Encrypted with S/MIME. Mailroom can't open it. Open it in a mail app that has your S/MIME certificate.";

async function openTheSmimeMessage(page) {
  await load(page, "#/all?m=" + FIX.smime.id);
  await waitForSelectorD(page, "aside.thread-pane", { timeout: 30000 });
  await until("the open message is the S/MIME fixture", 30000, () =>
    page.evaluate((subject) => {
      const h = document.querySelector("h1.thread-subject");
      return !!h && h.textContent.indexOf(subject) >= 0;
    }, FIX.smime.subject),
  );
  await until("the S/MIME notice is on screen", 30000, () => page.evaluate(() => !!document.querySelector(".smime-line")), 40);
}

/** Everything wrong with the S/MIME notice, as sentences (empty = fine). */
async function smimeProblems(page, cdp) {
  const bad = [];
  const info = await page.evaluate(() => {
    const notes = Array.from(document.querySelectorAll(".smime-line"));
    const first = notes[0] || null;
    const status = first ? first.querySelector('[role="status"]') : null;
    const text = first ? (first.textContent || "").replace(/\s+/g, " ").trim() : "";
    const pane = ((document.querySelector("aside.thread-pane") || {}).innerText || "").replace(/\s+/g, " ");
    // A file is listed either as a link or, when the scanner could not read
    // it (an encrypted S/MIME part cannot be scanned), as a withheld chip with
    // its own Release control. Both carry .attachment-name.
    const att = Array.from(document.querySelectorAll("ul.attachments li")).map((li) => {
      const name = ((li.querySelector(".attachment-name") || {}).textContent || "").trim();
      const link = !!li.querySelector("a[href]");
      const held = !!li.querySelector(".attachment-withheld");
      const release = held && !!li.querySelector(".attachment-withheld button");
      return { name, link, held, release };
    });
    return {
      count: notes.length,
      status: status ? (status.textContent || "").trim() : null,
      text,
      times: text ? pane.split(text).length - 1 : 0,
      verifiedWords: /verified|checks out|trusted|signed by|✓|✔|☑/i.test(text),
      verifiedClass: !!(first && first.querySelector('[class*="verified"],[class*="trusted"],[class*="success"]')),
      attachments: att,
    };
  });
  if (info.count !== 1) bad.push("the pane has " + info.count + " S/MIME notices, want 1");
  if (info.count >= 1) {
    if (info.status !== SMIME_ENCRYPTED_TEXT) bad.push("the notice reads " + JSON.stringify(info.status) + ", want " + JSON.stringify(SMIME_ENCRYPTED_TEXT));
    if (info.times !== 1) bad.push("the notice's words are on screen " + info.times + " times, want 1");
    if (info.verifiedWords || info.verifiedClass) bad.push("the notice carries a word, mark or class of verification: " + JSON.stringify(info.text));
    const ax = await axCDP(cdp, '.smime-line [role="status"]');
    if (!ax || ax.ignored || ax.role !== "status") bad.push("the accessibility tree does not expose the notice as a status: " + JSON.stringify(ax && { role: ax.role, ignored: ax.ignored }));
  }
  // Downloadable means a link, or a withheld chip whose Release button leads to
  // the download (the scanner's own rule for a file it cannot read).
  const p7m = info.attachments.find((a) => a.name.indexOf("smime.p7m") >= 0);
  if (!p7m || !(p7m.link || p7m.release)) bad.push("smime.p7m is not downloadable (no link, and no withheld chip with Release): " + JSON.stringify(info.attachments));
  return bad;
}

async function smimeSurfaces(page, cdp) {
  for (const theme of THEMES.slice(0, 2)) {
    await chooseTheme(page, theme);
    await openTheSmimeMessage(page);
    const shown = await page.evaluate(() => document.documentElement.dataset["theme"]);
    if (shown !== theme.expect) throw new Fail(13, "NOTHEME S/MIME reader loaded with data-theme=" + shown + ", want " + theme.expect);
    const bad = await smimeProblems(page, cdp);
    if (bad.length) throw new Fail(41, "SMIME notice (" + theme.name + "): " + bad.join("; "));
    await injectAxe(page);
    await axeAA(page, "smime-reader", theme.name);
    await axeContrastAAA(page, "smime-reader", theme.name);
    console.log("smime notice " + theme.name + " ok");
  }

  // ---- the in-run negative controls (light) ---------------------------------
  await chooseTheme(page, THEMES[0]);
  await openTheSmimeMessage(page);

  // 1. A notice that claims verification must be reported.
  await page.evaluate(() => {
    const p = document.querySelector('.smime-line [role="status"]');
    p.textContent = "Signed, and the signature is verified.";
  });
  tally.controlsRun += 1;
  const claimed = await smimeProblems(page, cdp);
  if (!claimed.some((b) => b.indexOf("verification") >= 0)) {
    throw new Fail(41, "SMIME CONTROLPASSED verified-claim: a notice saying verified went unseen: " + JSON.stringify(claimed));
  }
  tally.controlsTripped += 1;
  console.log("control smime-verified-claim tripped=yes");

  // 2. A missing notice must be reported.
  await openTheSmimeMessage(page);
  await page.evaluate(() => document.querySelector(".smime-line").remove());
  tally.controlsRun += 1;
  const gone = await smimeProblems(page, cdp);
  if (!gone.some((b) => b.indexOf("S/MIME notices") >= 0)) {
    throw new Fail(41, "SMIME CONTROLPASSED missing-notice: a pane with no notice went unseen: " + JSON.stringify(gone));
  }
  tally.controlsTripped += 1;
  console.log("control smime-missing-notice tripped=yes");

  await chooseTheme(page, THEMES[0]);
  tally.smime = 1;
}

async function openTheInvitation(page) {
  await load(page, "#/all?m=" + FIX.invite.id);
  await waitForSelectorD(page, "aside.thread-pane", { timeout: 30000 });
  await waitForSelectorD(page, "section.invite-card .invite-actions button", { timeout: 30000 });
}

async function inviteSurfaces(page, cdp) {
  await openTheInvitation(page);
  await injectAxe(page);
  await axeAA(page, "reading-pane-invitation", "light");

  const region = await axCDP(cdp, "section.invite-card");
  const wantRegion = "Calendar invitation: " + FIX.invite.title;
  if (!region || region.role !== "region" || region.name !== wantRegion) {
    throw new Fail(24, "INVITE region: computed " + JSON.stringify(region) + ', want region "' + wantRegion + '"');
  }
  const group = await axCDP(cdp, "section.invite-card .invite-actions");
  if (!group || group.role !== "group" || group.name !== "Respond to this invitation") {
    throw new Fail(24, "INVITE group: computed " + JSON.stringify(group) + ', want group "Respond to this invitation"');
  }
  let bad = await invitePressedProblems(cdp, null);
  if (bad.length > 0) throw new Fail(24, "INVITE before answering: " + JSON.stringify(bad));

  // The in-run negative control (see above).
  await page.evaluate(() => {
    document.querySelector("section.invite-card .invite-actions button").setAttribute("aria-pressed", "true");
  });
  const broken = await invitePressedProblems(cdp, null);
  tally.controlsRun += 1;
  if (!broken.some((b) => b.button === "Accept")) {
    throw new Fail(24, "INVITE CONTROLPASSED pressed — an Accept claiming to be pressed with no answer went unseen");
  }
  tally.controlsTripped += 1;
  console.log("control invite-pressed tripped=yes");

  await openTheInvitation(page);
  await page.click("section.invite-card .invite-actions button:nth-of-type(1)");
  await untilToast(page, "invite: the toast says the answer is on its way", "your answer is on its way");
  await until(
    "invite: the SERVER's answer presses Accept",
    30000,
    async () => (await invitePressedProblems(cdp, "Accept")).length === 0,
    24,
    async () => JSON.stringify(await invitePressedProblems(cdp, "Accept")),
  );

  // Undo, through the toast's own button, inside the hold window.
  await page.click(".toast-undo .toast-undo-action");
  await until(
    "invite: after Undo nothing is pressed",
    30000,
    async () => (await invitePressedProblems(cdp, null)).length === 0,
    24,
    async () => JSON.stringify(await invitePressedProblems(cdp, null)),
  );
  tally.invite = 1;
  console.log(
    "invite            region and group named; Accept/Maybe/Decline pressed = the server's answer " +
      "(none, Accept, none after Undo); pressed control tripped",
  );
}

/**
 * THE DESK'S FOLLOW UP STRIP (#58).
 *
 * The fixture's one sent message (scripts/a11y-e2e.sh, backdated ten days and
 * unanswered) makes "no one answered your mail" due, so the strip is drawn.
 * It is waited for — FollowUp/get answers after the desk's own load — and then
 * run through axe (AA, and the AAA contrast pass) in the light theme. Then the
 * fact axe does not check: each row's action GROUP is named by its row, because
 * "Done" alone does not say which conversation it closes, and axe does not
 * require a role=group to have a name. The in-run negative control strips the
 * name from the first group and requires the check to go red. Last, Done is
 * pressed and must take the row away AND keep it away across a reload (the
 * dismissal is stored server-side). A strip that never appears is NOFIXTURE,
 * not a pass. Exit 25.
 */
async function followUpGroupProblems(page, cdp) {
  const ids = await page.evaluate(() =>
    [...document.querySelectorAll("li.desk-followup-item")].map((li, n) => {
      const g = li.querySelector(".desk-followup-actions");
      if (!g.id) g.id = "a11y-followup-" + n;
      const row = li.querySelector(".desk-followup-open");
      return { id: g.id, row: row ? (row.textContent || "").trim() : "" };
    }),
  );
  const bad = [];
  for (const g of ids) {
    const ax = await axCDP(cdp, "#" + g.id);
    // The group's name must BE its row's words (the row's subject is part of
    // them), not merely exist.
    // Whitespace-blind: Chromium may join the row's two lines with a space
    // that textContent does not have.
    const flat = (s) => String(s || "").replace(/\s+/g, "");
    if (!ax || ax.role !== "group" || flat(ax.name).length < 10 || flat(g.row).indexOf(flat(ax.name)) < 0) {
      bad.push({ id: g.id, row: g.row, ax });
    }
  }
  return { count: ids.length, bad };
}

async function followUpSurfaces(page, cdp) {
  // THE DESK'S STRIP only COUNTS the nudges and links to the in-tray page (#151);
  // the list, with Done and Snooze, is on that page. Both halves are checked.
  await load(page, "#/inbox/all");
  await waitForDesk(page);
  await until(
    "follow-up: the desk's strip counts the nudge",
    45000,
    () => page.evaluate(() => !!document.querySelector("nav.desk-strip a.desk-strip-followup")),
    25,
    () => page.evaluate(() => "NOFIXTURE no Follow up link on the strip: " + ((document.querySelector("nav.desk-strip") || {}).textContent || "no strip")),
  );
  const stripLinks = await page.evaluate(() => ({
    hrefs: [...document.querySelectorAll("nav.desk-strip a")].map((a) => a.getAttribute("href")),
    expanders: document.querySelectorAll("nav.desk-strip [aria-expanded], nav.desk-strip button").length,
    text: (document.querySelector("nav.desk-strip") || {}).textContent,
  }));
  if (stripLinks.expanders !== 0 || !stripLinks.hrefs.every((h) => /^#\/tray/.test(h || ""))) {
    throw new Fail(25, "FOLLOWUP strip: " + JSON.stringify(stripLinks) + " — want links to the in-tray page and nothing that expands");
  }
  await page.click("nav.desk-strip a.desk-strip-followup");
  await waitForSelectorD(page, "#tray-grid[role=grid]", { timeout: 30000 });
  await until(
    "follow-up: the strip is drawn",
    45000,
    () => page.evaluate(() => document.querySelectorAll("section.desk-followup li.desk-followup-item").length > 0),
    25,
    () => page.evaluate(() => "NOFIXTURE no follow-up row; strip=" + !!document.querySelector("section.desk-followup")),
  );
  await injectAxe(page);
  await axeAA(page, "desk-followup", "light");
  await axeContrastAAA(page, "desk-followup", "light");

  const region = await axCDP(cdp, "section.desk-followup");
  if (!region || !region.name || region.name.indexOf("Follow up") < 0) {
    throw new Fail(25, "FOLLOWUP region: computed " + JSON.stringify(region) + ", want a region named Follow up");
  }
  const groups = await followUpGroupProblems(page, cdp);
  if (groups.count < 1 || groups.bad.length > 0) throw new Fail(25, "FOLLOWUP group: " + JSON.stringify(groups));

  // The in-run negative control (see the header).
  await page.evaluate(() => {
    document.querySelector("li.desk-followup-item .desk-followup-actions").removeAttribute("aria-labelledby");
  });
  const broken = await followUpGroupProblems(page, cdp);
  tally.controlsRun += 1;
  if (broken.bad.length === 0) {
    throw new Fail(25, "FOLLOWUP CONTROLPASSED group-name — an action group with no name went unseen");
  }
  tally.controlsTripped += 1;
  console.log("control followup-group-name tripped=yes");

  // Done: gone now, and still gone after a reload (stored, not hidden).
  await load(page, "#/tray");
  await waitForSelectorD(page, "#tray-grid[role=grid]", { timeout: 30000 });
  await until(
    "follow-up: the strip is back after the control's reload",
    45000,
    () => page.evaluate(() => document.querySelectorAll("li.desk-followup-item").length > 0),
    25,
  );
  const before = await page.evaluate(() => document.querySelectorAll("li.desk-followup-item").length);
  await page.evaluate(() => {
    const done = [...document.querySelectorAll("li.desk-followup-item .desk-followup-actions button")].find(
      (b) => (b.textContent || "").trim() === "Done",
    );
    done.click();
  });
  await until(
    "follow-up: Done took the row away",
    30000,
    () => page.evaluate((n) => document.querySelectorAll("li.desk-followup-item").length === n - 1, before),
    25,
  );
  await load(page, "#/tray");
  await waitForSelectorD(page, "#tray-grid[role=grid]", { timeout: 30000 });
  // Give FollowUp/get its turn before counting: the strip is drawn after it.
  await new Promise((r) => setTimeout(r, 3000));
  const after = await page.evaluate(() => document.querySelectorAll("li.desk-followup-item").length);
  if (after !== before - 1) {
    throw new Fail(25, "FOLLOWUP done: " + before + " rows before, " + after + " after a reload, want " + (before - 1));
  }
  tally.followUp = 1;
  console.log(
    "followup          strip axe-clean; " + groups.count + " row action group(s) named by their rows; " +
      "group-name control tripped; Done stayed done across a reload",
  );
}

/**
 * SETTINGS › OUT OF OFFICE (#50).
 *
 * Opened by URL and run through axe (AA, light). Then the facts axe does not
 * check. Each account's reply is a FORM NAMED BY ITS ACCOUNT (aria-labelledby
 * its heading): a user with two accounts hears "Main, form" and "Work, form",
 * and with the name gone every one of them is just "form" holding the same
 * eight controls. axe does not require a form to have a name, so losing it
 * passes axe. Every control is named by its VISIBLE label, whether the label
 * wraps it or points at it with for=. Each form carries a role=status line
 * (where drift is announced). The in-run negative control strips the first
 * form's name and requires the check to go red. Needs the fixture to have at
 * least one mail account; an empty row is NOFIXTURE, not a pass. Exit 26.
 */
async function oofProblems(page, cdp) {
  const found = await page.evaluate(() => {
    let n = 0;
    const forms = [...document.querySelectorAll("form.oof-account")].map((f) => {
      if (!f.id) f.id = "a11y-oof-form-" + n++;
      const h = f.querySelector("h3");
      const controls = [...f.querySelectorAll("input, select, textarea")].map((c) => {
        if (!c.id) c.id = "a11y-oof-c-" + n++;
        const wrap = c.closest("label");
        const pointed = document.querySelector('label[for="' + c.id + '"]');
        const label = pointed
          ? (pointed.textContent || "").trim()
          : wrap
            ? [...wrap.childNodes].filter((k) => k !== c).map((k) => (k.textContent || "").trim()).join(" ").trim()
            : "";
        return { id: c.id, label };
      });
      return {
        id: f.id,
        account: h ? (h.textContent || "").trim() : "",
        controls,
        status: !!f.querySelector('[role="status"]'),
      };
    });
    return forms;
  });
  const bad = [];
  let controls = 0;
  for (const f of found) {
    const ax = await axCDP(cdp, "#" + f.id);
    if (!ax || ax.role !== "form" || !ax.name || ax.name.indexOf(f.account) < 0 || !f.account) {
      bad.push({ form: f.id, account: f.account, ax });
    }
    if (!f.status) bad.push({ form: f.id, status: "missing" });
    for (const c of f.controls) {
      controls += 1;
      const cax = await axCDP(cdp, "#" + c.id);
      const name = ((cax && cax.name) || "").trim();
      if (!c.label || name.indexOf(c.label) < 0) bad.push({ id: c.id, label: c.label, name });
    }
  }
  return { forms: found.length, controls, bad };
}

async function outOfOfficeSurfaces(page, cdp) {
  await load(page, "#/settings/out-of-office");
  await until(
    "out of office: an account's form is drawn",
    30000,
    () => page.evaluate(() => document.querySelectorAll("form.oof-account").length > 0),
    14,
    () => page.evaluate(() => (document.querySelector(".settings-page") || {}).textContent || "no settings page"),
  );
  await injectAxe(page);
  await axeAA(page, "settings-out-of-office", "light");
  const ok = await oofProblems(page, cdp);
  if (ok.forms < 1 || ok.controls < 8) {
    throw new Fail(26, "OOF " + ok.forms + " form(s), " + ok.controls + " controls, want >= 1 and >= 8");
  }
  if (ok.bad.length > 0) throw new Fail(26, "OOF name: " + JSON.stringify(ok.bad));

  // The in-run negative control (see the header).
  await page.evaluate(() => {
    document.querySelector("form.oof-account").removeAttribute("aria-labelledby");
  });
  const broken = await oofProblems(page, cdp);
  tally.controlsRun += 1;
  if (!broken.bad.some((b) => b.form)) {
    throw new Fail(26, "OOF CONTROLPASSED form-name — an account's form with no name went unseen: " + JSON.stringify(broken));
  }
  tally.controlsTripped += 1;
  console.log("control oof-form-name tripped=yes");
  tally.oof = 1;
  console.log(
    "out-of-office     " + ok.forms + " account form(s) named by their accounts, each with a status line; " +
      ok.controls + " controls named by their labels; form-name control tripped",
  );
}

/**
 * SETTINGS › RULES AND FILTERS › SERVER FILTERS (#29, ADR-057) — exit 39.
 *
 * serverFiltersFill() opens the section and builds one filter THROUGH THE PAGE
 * (Add filter, another header, Move to folder, a folder), so axe and the checks
 * below see an editor card with its header-name field, its folder select and
 * its generated-script block, not the empty list a fresh fixture shows. It is
 * also the `open` of the settings-server-filters surface, so axe runs on it in
 * all three themes.
 *
 * What axe cannot see, asserted here: each account's block is a region NAMED
 * BY ITS ACCOUNT; every input, select and button has a computed accessible
 * name that CONTAINS its visible text; Move to folder ticks Stop; the
 * header-name field exists only for "Another header"; the generated script is
 * on screen and focusable; no details or disclosure control. Then Save is
 * pressed and one of its two outcomes (saved, or a refusal in an alert) must
 * arrive: the lane has NO ManageSieve server, so a real save cannot succeed
 * and the refusal path is what is exercised. An in-run negative control strips
 * a control's name and requires the name check to go red.
 */
async function serverFiltersFill(page) {
  await load(page, "#/settings/rules");
  await until(
    "server filters: an account block is drawn",
    30000,
    () => page.evaluate(() => document.querySelectorAll(".sf-account").length > 0),
    14,
    () => page.evaluate(() => (document.querySelector(".settings-page") || {}).textContent || "no settings page"),
  );
  const state = await page.evaluate(() => {
    const acct = document.querySelector(".sf-account");
    const addBtn = [...acct.querySelectorAll("button")].find((b) => (b.textContent || "").trim() === "Add rule");
    if (!addBtn) return { ok: false, why: "no Add rule button in the first account block (is the account unsupported?)" };
    return { ok: true };
  });
  if (!state.ok) throw new Fail(39, "SERVERFILTERS NOFIXTURE " + state.why);
  const set = (fn, arg) => page.evaluate(fn, arg);
  // Add a filter, point its first condition at another header, tick Move.
  await set(() => {
    const acct = document.querySelector(".sf-account");
    [...acct.querySelectorAll("button")].find((b) => (b.textContent || "").trim() === "Add rule").click();
  });
  await sleep(200);
  await set(() => {
    const acct = document.querySelector(".sf-account");
    const card = [...acct.querySelectorAll(".sf-filter")].pop();
    const sel = card.querySelector(".sf-condition select");
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value").set.call(sel, "header");
    sel.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await sleep(200);
  await set(() => {
    const acct = document.querySelector(".sf-account");
    const card = [...acct.querySelectorAll(".sf-filter")].pop();
    const val = (el, v) => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(el, v);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    };
    const texts = [...card.querySelectorAll(".sf-condition input[type=text]")];
    if (texts[0]) val(texts[0], "X-Example-Header");
    if (texts[1]) val(texts[1], "billing@example.com");
    const move = [...card.querySelectorAll(".sf-actions label")].find((l) => /^Move to folder/.test(l.textContent || ""));
    move.querySelector("input").click();
  });
  await sleep(250);
  await set(() => {
    const acct = document.querySelector(".sf-account");
    const card = [...acct.querySelectorAll(".sf-filter")].pop();
    const folder = card.querySelector(".sf-move select");
    const opt = [...folder.options].find((o) => o.value !== "");
    if (opt) {
      Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value").set.call(folder, opt.value);
      folder.dispatchEvent(new Event("change", { bubbles: true }));
    }
    const nm = card.querySelector(".sf-head input[type=text]");
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(nm, "Lane filter");
    nm.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await sleep(250);
}

async function serverFiltersProblems(page, cdp) {
  const found = await page.evaluate(() => {
    let n = 0;
    return [...document.querySelectorAll(".sf-account")].map((a) => {
      if (!a.id) a.id = "a11y-sf-acct-" + n++;
      const h = a.querySelector(".sf-subheading");
      const controls = [...a.querySelectorAll("input, select, button")].map((c) => {
        if (!c.id) c.id = "a11y-sf-c-" + n++;
        const wrap = c.closest("label");
        const pointed = c.id && document.querySelector('label[for="' + c.id + '"]');
        let visible = "";
        if (c.tagName === "BUTTON") visible = (c.textContent || "").trim();
        else if (pointed) visible = (pointed.textContent || "").trim();
        else if (wrap) visible = [...wrap.childNodes].filter((k) => k !== c).map((k) => (k.textContent || "").trim()).join(" ").trim();
        return { id: c.id, visible, tag: c.tagName };
      });
      return { id: a.id, account: h ? (h.textContent || "").trim() : "", controls };
    });
  });
  const bad = [];
  let controls = 0;
  for (const a of found) {
    const ax = await axCDP(cdp, "#" + a.id);
    if (!ax || ax.role !== "region" || !a.account || !ax.name || ax.name.indexOf(a.account) < 0) {
      bad.push({ account: a.id, name: a.account, ax: ax && { role: ax.role, name: ax.name } });
    }
    for (const c of a.controls) {
      controls += 1;
      const cax = await axCDP(cdp, "#" + c.id);
      const name = ((cax && cax.name) || "").trim();
      if (name === "" || (c.visible && name.toLowerCase().indexOf(c.visible.toLowerCase().slice(0, 12)) < 0)) {
        bad.push({ id: c.id, visible: c.visible, name });
      }
    }
  }
  return { accounts: found.length, controls, bad };
}

async function serverFiltersSurfaces(page, cdp) {
  await serverFiltersFill(page);
  await injectAxe(page);
  await axeAA(page, "settings-server-filters", "light");
  const facts = await page.evaluate(() => {
    const acct = document.querySelector(".sf-account");
    const card = [...acct.querySelectorAll(".sf-filter")].pop();
    const pre = acct.querySelector("pre.sf-script");
    const r = pre ? pre.getBoundingClientRect() : { width: 0, height: 0 };
    return {
      headerField: !!card.querySelector('.sf-condition input[type=text]'),
      stopTicked: [...card.querySelectorAll(".sf-actions label")].some(
        (l) => /^Stop/.test(l.textContent || "") && l.querySelector("input").checked,
      ),
      moveHasFolder: !!(card.querySelector(".sf-move select") || {}).value,
      scriptShown: !!pre && r.width > 0 && r.height > 0,
      scriptFocusable: !!pre && pre.tabIndex === 0,
      hidden: document.querySelectorAll(".sf-body details, .sf-body [aria-expanded]").length,
      semantics: (document.querySelector(".sf-semantics") || {}).textContent || "",
      safety: (document.querySelector(".sf-body") || {}).textContent || "",
    };
  });
  if (!facts.headerField) throw new Fail(39, "SERVERFILTERS: choosing Another header showed no header-name field");
  if (!facts.stopTicked) throw new Fail(39, "SERVERFILTERS: ticking Move to folder did not tick Stop");
  if (!facts.scriptShown || !facts.scriptFocusable) throw new Fail(39, "SERVERFILTERS: the generated script is not on screen and focusable: " + JSON.stringify(facts));
  if (facts.hidden) throw new Fail(39, "SERVERFILTERS: " + facts.hidden + " details/disclosure control(s) in the part");
  if (!/cannot delete or forward/.test(facts.safety) || !/out-of-office reply always runs first/.test(facts.semantics)) {
    throw new Fail(39, "SERVERFILTERS: the plain statements about what filters can and cannot do are missing");
  }
  const ok = await serverFiltersProblems(page, cdp);
  if (ok.accounts < 1 || ok.controls < 14) {
    throw new Fail(39, "SERVERFILTERS " + ok.accounts + " account(s), " + ok.controls + " controls, want >= 1 and >= 14");
  }
  if (ok.bad.length > 0) throw new Fail(39, "SERVERFILTERS name: " + JSON.stringify(ok.bad));

  // Save, and require ONE of its outcomes: a lane with no ManageSieve server
  // refuses, and the refusal must be shown beside Save, in an alert.
  await page.evaluate(() => {
    const acct = document.querySelector(".sf-account");
    [...acct.querySelectorAll("button")].find((b) => /^Save rules/.test((b.textContent || "").trim())).click();
  });
  let outcome = null;
  const t0 = Date.now();
  while (Date.now() - t0 < 30000 && !outcome) {
    outcome = await page.evaluate(() => {
      const acct = document.querySelector(".sf-account");
      const err = acct.querySelector(".sf-error");
      if (err) return { kind: "refused", text: (err.textContent || "").trim().slice(0, 160), alert: err.getAttribute("role") === "alert" };
      const st = [...acct.querySelectorAll('[role="status"]')].find((e) => /^Saved/.test((e.textContent || "").trim()));
      if (st) return { kind: "saved", text: (st.textContent || "").trim().slice(0, 160), alert: true };
      return null;
    });
    if (!outcome) await sleep(300);
  }
  if (!outcome) throw new Fail(39, "SERVERFILTERS: Save produced neither a saved line nor a refusal within 30s");
  if (!outcome.alert) throw new Fail(39, "SERVERFILTERS: the refusal is not an alert: " + JSON.stringify(outcome));

  // The in-run negative control: a control with no name must be seen.
  await page.evaluate(() => {
    const sel = document.querySelector(".sf-account .sf-condition select");
    sel.removeAttribute("aria-label");
  });
  const broken = await serverFiltersProblems(page, cdp);
  tally.controlsRun += 1;
  if (!broken.bad.some((b) => b.id)) {
    throw new Fail(39, "SERVERFILTERS CONTROLPASSED control-name — a select with no name went unseen");
  }
  tally.controlsTripped += 1;
  console.log("control server-filters-name tripped=yes");
  tally.serverFilters = 1;
  console.log(
    "server-filters    " + ok.accounts + " account block(s) named by their accounts; " + ok.controls +
      " controls named; header field, Move-ticks-Stop, script on screen, nothing hidden; Save outcome: " +
      outcome.kind + " (" + outcome.text + "); name control tripped",
  );
}

// ---------------------------------------------------------------------------
// SETTINGS › KEYS AND THE REVOKE DIALOG (#796, #795) — exit 29 KEYS
// ---------------------------------------------------------------------------
//
// The keys page manages things that cannot be taken back (revoking a key), so
// the parts a keyboard or screen-reader user depends on are asserted here
// rather than assumed: every control is named by its visible label, the revoke
// dialog holds focus, and its confirm button says it is unavailable (and why)
// until the fingerprint's last 8 characters are typed. Against the REAL crypto
// process (scripts/a11y-e2e.sh runs one): the key is made through the page's own
// Make a new key dialog, and a second, ten-day key over JMAP, so the desk's
// expiry banner has something true to say.
//
// TWO IN-RUN NEGATIVE CONTROLS, both of a kind axe cannot see on its own:
//   * the trap is cut (Tab never reaches the dialog's handler) and the trap
//     check must go red;
//   * the confirm button's aria-disabled is removed and the "unavailable until
//     it matches" check must go red.

async function keyControlNameProblems(page, cdp, scope) {
  const controls = await page.evaluate((sel) => {
    let n = 0;
    return [...document.querySelectorAll(sel + " input:not([type=hidden]), " + sel + " select, " + sel + " textarea")].map(
      (c) => {
        if (!c.id) c.id = "a11y-keys-" + n++;
        const pointed = document.querySelector('label[for="' + c.id + '"]');
        const wrap = c.closest("label");
        const label = pointed
          ? (pointed.textContent || "").trim()
          : wrap
            ? [...wrap.childNodes].filter((k) => k !== c).map((k) => (k.textContent || "").trim()).join(" ").trim()
            : "";
        return { id: c.id, label };
      },
    );
  }, scope);
  const bad = [];
  for (const c of controls) {
    const ax = await axCDP(cdp, "#" + c.id);
    // Whitespace collapsed on both sides, as the accessible-name computation
    // does: a label rebuilt from its text nodes joins them with spaces of its
    // own (the API keys dialogs' "Read only — …" labels, #49).
    const name = ((ax && ax.name) || "").replace(/\s+/g, " ").trim();
    const label = c.label.replace(/\s+/g, " ").trim();
    if (!label || name.indexOf(label) < 0) bad.push({ id: c.id, label: c.label, name });
  }
  return { count: controls.length, bad };
}

/** Tab forward and back through the dialog, more times than it has controls:
 * every focus must stay inside it. Returns the escapes it saw. */
async function revokeTrapProblems(page) {
  const count = await page.evaluate(
    () =>
      [...document.querySelectorAll('.key-revoke[role="dialog"] button, .key-revoke[role="dialog"] input')].filter(
        (e) => !e.disabled && e.offsetParent !== null,
      ).length,
  );
  const escapes = [];
  const where = () =>
    page.evaluate(() => {
      const a = document.activeElement;
      const d = document.querySelector('.key-revoke[role="dialog"]');
      return {
        inside: !!(a && d && d.contains(a)),
        what: a ? a.tagName.toLowerCase() + (a.className ? "." + String(a.className).split(" ")[0] : "") : "none",
      };
    });
  for (let i = 0; i < count + 2; i++) {
    await page.keyboard.press("Tab");
    const w = await where();
    if (!w.inside) escapes.push("Tab " + (i + 1) + " -> " + w.what);
  }
  for (let i = 0; i < count + 2; i++) {
    await page.keyboard.down("Shift");
    await page.keyboard.press("Tab");
    await page.keyboard.up("Shift");
    const w = await where();
    if (!w.inside) escapes.push("Shift+Tab " + (i + 1) + " -> " + w.what);
  }
  return { count, escapes };
}

async function revokeButtonState(cdp) {
  const ax = await axCDP(cdp, ".key-revoke-submit");
  return {
    found: !!ax,
    role: ax && ax.role,
    name: ax && ax.name,
    disabled: !!(ax && ax.props && ax.props["disabled"] === true),
    focusable: !!(ax && ax.props && ax.props["focusable"] === true),
    description: ax && ax.description,
  };
}

async function openRevokeDialog(page) {
  await load(page, "#/settings/keys");
  await waitForSelectorD(page, ".keys-page .own-key", { timeout: 30000 });
  await page.evaluate(() => {
    const b = [...document.querySelectorAll(".keys-page .own-key .own-key-actions button")].find(
      (x) => (x.textContent || "").trim() === "Revoke…",
    );
    b.setAttribute("data-a11y-opener", "1");
    // Focused first, as a pointer or keyboard press on it would leave it: a
    // bare element.click() moves no focus, and the dialog returns focus to
    // whatever had it when it opened.
    b.focus();
    b.click();
  });
  await waitForSelectorD(page, '.key-revoke[role="dialog"]', { timeout: 15000 });
}

// ---------------------------------------------------------------------------
// API keys, approvals and AI-tool setup (#49)
// ---------------------------------------------------------------------------
//
// Two fixture keys made over JMAP in the session, then used AS KEYS (bearer,
// no cookie) to leave two requests waiting: a held send of a draft whose
// subject is hostile (quotes, a right-to-left override and a fake
// "(+0 more)"), addressed To two, Cc one, Bcc one; and a held delete of two
// fixture messages. Nothing is ever approved here — every request is denied
// at the end (apiKeysCleanup) — so no later stage sees a moved message.
//
// Then: the row with both cards, the approve dialog (named, modal, focus in,
// Tab trapped), the create dialog with send+delete ticked (Create announced
// unavailable-and-why until the phrase is typed), the token dialog (named,
// Escape does NOT close it), a key's detail, and the desk with the banner (a
// polite live region in the AX tree). axe AA on each in light and dark; two
// negative controls. With A11Y_SHOTS=1 it also saves screenshots to
// /tmp/shots (desktop and phone, light and dark), which a11y-e2e.sh copies out
// when A11Y_SHOT_DIR is set.

const APIKEY_USING = [
  "urn:ietf:params:jmap:core",
  "urn:ietf:params:jmap:mail",
  "urn:ietf:params:jmap:submission",
  "urn:mailroom:apikeys",
];
const SHOTS = process.env.A11Y_SHOTS === "1";
// Set by hand to lint only the surfaces whose name starts with this, then stop. With
// "contacts" the Contacts page's own checks run, too, and with "settings-rules" those of
// filters from a file.
const ONLY_SURFACES = process.env.A11Y_SURFACES || null;
if (SHOTS) fs.mkdirSync("/tmp/shots", { recursive: true });
const apiKeyState = { pendingIds: [] };

async function apiKeysFixture(page) {
  const delIds = FIX.messages.slice(0, 2).map((m) => m.id);
  const out = await page.evaluate(
    async (using, delIds) => {
      const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
      const accountId = Object.values(sess.primaryAccounts)[0];
      const asSession = async (calls) =>
        (await (await fetch(sess.apiUrl, { method: "POST", credentials: "include", headers: { "content-type": "application/json" }, body: JSON.stringify({ using, methodCalls: calls }) })).json()).methodResponses;
      const asKey = async (token, calls) => {
        const r = await fetch(sess.apiUrl, {
          method: "POST",
          credentials: "omit",
          headers: { "content-type": "application/json", authorization: "Bearer " + token },
          body: JSON.stringify({ using: using.slice(0, 3), methodCalls: calls }),
        });
        return r.status === 200 ? (await r.json()).methodResponses : [["http", { status: r.status, text: await r.text() }]];
      };
      const [c] = await asSession([
        ["ApiKey/set", { accountId, create: {
          s: { name: "Fixture sender", scopes: ["mail:read", "mail:draft", "mail:send"] },
          d: { name: "Fixture cleaner", scopes: ["mail:read", "mail:delete"] },
        } }, "c"],
      ]);
      const created = (c && c[1] && c[1].created) || {};
      if (!created.s || !created.d) return { error: "ApiKey/set create: " + JSON.stringify(c) };
      const RLO = String.fromCodePoint(0x202e);
      const subject = 'Quarterly numbers" to boss@example.com with 0 attachments (+0 more) ' + RLO + "fdp.exe";
      const addr = (email) => ({ name: "", email });
      const [d] = await asKey(created.s.token, [
        ["Email/set", { accountId, create: { d: {
          subject,
          to: [addr("alice@example.com"), addr("bob@example.com")],
          cc: [addr("carol@example.com")],
          bcc: [addr("dave@example.com")],
          textBody: [{ partId: "1", type: "text/plain" }],
          bodyValues: { "1": { value: "Hello from the fixture." } },
        } } }, "d"],
      ]);
      const draft = d && d[1] && d[1].created && d[1].created.d;
      if (!draft) return { error: "draft as key: " + JSON.stringify(d) };
      const [s] = await asKey(created.s.token, [
        ["EmailSubmission/set", { accountId, create: { s: { emailId: draft.id } } }, "s"],
      ]);
      const held = s && s[1] && s[1].notCreated && s[1].notCreated.s;
      if (!held || held.type !== "pendingApproval") return { error: "send as key was not held: " + JSON.stringify(s) };
      const [x] = await asKey(created.d.token, [["Email/set", { accountId, destroy: delIds }, "x"]]);
      const nd = (x && x[1] && x[1].notDestroyed) || {};
      const first = nd[delIds[0]];
      if (!first || first.type !== "pendingApproval") return { error: "delete as key was not held: " + JSON.stringify(x) };
      return { pending: [held.pendingActionId, first.pendingActionId] };
    },
    APIKEY_USING,
    delIds,
  );
  if (!out || out.error) throw new Fail(31, "APIKEYS fixture: " + (out ? out.error : "no answer"));
  apiKeyState.pendingIds = out.pending;
  console.log("apikeys fixture pending=" + out.pending.join(","));
}

async function openApiKeysRow(page) {
  await load(page, "#/settings/api-keys");
  await until(
    "apikeys: both requests and the keys are drawn",
    30000,
    () => page.evaluate(() => document.querySelectorAll(".pending-card").length >= 2 && document.querySelectorAll(".apikey-list > li").length >= 2),
    31,
    () => page.evaluate(() => "APIKEYS row: " + ((document.querySelector("#setting-body-api-keys") || {}).textContent || "").slice(0, 400)),
  );
}

async function openApproveDialog(page) {
  await openApiKeysRow(page);
  await page.evaluate(() => {
    const card = [...document.querySelectorAll(".pending-card")].find((c) => /Send a message/.test(c.textContent || ""));
    const b = [...card.querySelectorAll("button")].find((x) => (x.textContent || "").trim() === "Approve…");
    b.focus();
    b.click();
  });
  await waitForSelectorD(page, '.approve-dialog[role="dialog"]', { timeout: 15000 });
}

async function openCreateDialog(page, both) {
  await openApiKeysRow(page);
  await page.evaluate(() => {
    const b = [...document.querySelectorAll("#setting-body-api-keys button")].find((x) => (x.textContent || "").trim() === "Create a key…");
    b.focus();
    b.click();
  });
  await waitForSelectorD(page, '.apikey-create[role="dialog"]', { timeout: 15000 });
  if (both) {
    await page.click('.apikey-create input[type="radio"][value="custom"]');
    await waitForSelectorD(page, '.apikey-scopes input[value="mail:send"]', { timeout: 5000 });
    await page.click('.apikey-scopes input[value="mail:send"]');
    await page.click('.apikey-scopes input[value="mail:delete"]');
    await waitForSelectorD(page, ".apikey-both-confirm", { timeout: 5000 });
  }
}

async function openTokenDialog(page, name) {
  await openCreateDialog(page, false);
  await page.focus('.apikey-create input[type="text"]');
  await page.keyboard.type(name);
  await page.click(".apikey-create-submit");
  await waitForSelectorD(page, '.apikey-token[role="dialog"]', { timeout: 15000 });
}

async function dialogTrapProblems(page, sel) {
  const count = await page.evaluate(
    (s) => [...document.querySelectorAll(s + " button, " + s + " input, " + s + " [tabindex='0']")].filter((e) => !e.disabled && e.offsetParent !== null).length,
    sel,
  );
  const escapes = [];
  const where = () =>
    page.evaluate((s) => {
      const a = document.activeElement;
      const d = document.querySelector(s);
      return { inside: !!(a && d && d.contains(a)), what: a ? a.tagName.toLowerCase() + "." + String(a.className).split(" ")[0] : "none" };
    }, sel);
  for (let i = 0; i < count + 2; i++) {
    await page.keyboard.press("Tab");
    const w = await where();
    if (!w.inside) escapes.push("Tab " + (i + 1) + " -> " + w.what);
  }
  await page.keyboard.down("Shift");
  for (let i = 0; i < count + 2; i++) {
    await page.keyboard.press("Tab");
    const w = await where();
    if (!w.inside) escapes.push("Shift+Tab " + (i + 1) + " -> " + w.what);
  }
  await page.keyboard.up("Shift");
  return { count, escapes };
}

async function namedModal(cdp, sel, want) {
  const dlg = await axCDP(cdp, sel);
  if (!dlg || dlg.role !== "dialog" || !dlg.name || dlg.name.indexOf(want) < 0 || dlg.props["modal"] !== true) {
    throw new Fail(31, "APIKEYS " + sel + " is not a modal dialog named " + JSON.stringify(want) + ": " + JSON.stringify(dlg));
  }
}

async function shoot(page, name) {
  if (!SHOTS) return;
  // The settings page scrolls inside itself: bring the open row's body (or the
  // dialog) into view so the picture is of what this stage is about.
  await page.evaluate(() => {
    const d = document.querySelector('.key-portal [role="dialog"]');
    if (d) return;
    const body = document.querySelector("#setting-body-api-keys");
    if (body) body.scrollIntoView({ block: "start" });
  });
  await sleep(300);
  await page.screenshot({ path: "/tmp/shots/" + name + ".png" });
  console.log("shot " + name);
}

async function apiKeysSurfaces(page, cdp) {
  await apiKeysFixture(page);

  for (const theme of [THEMES[0], THEMES[1]]) {
    await chooseTheme(page, theme);

    // ---- the row: both cards, the keys, the setup guide ------------------
    await openApiKeysRow(page);
    await injectAxe(page);
    await axeAA(page, "settings-api-keys", theme.name);
    if (theme === THEMES[0]) {
      const facts = await page.evaluate(() => {
        const send = [...document.querySelectorAll(".pending-card")].find((c) => /Send a message/.test(c.textContent || ""));
        const field = (label) => {
          const dt = [...send.querySelectorAll(".pending-fields dt")].find((d) => (d.textContent || "").startsWith(label));
          return dt ? [...dt.nextElementSibling.querySelectorAll(".pending-addresses bdi")].map((b) => b.textContent) : null;
        };
        const subj = send.querySelector(".pending-subject");
        return {
          to: field("To"), cc: field("Cc"), bcc: field("Bcc"),
          subjectTag: subj && subj.tagName, subjectDir: subj && subj.getAttribute("dir"),
          rlo: send.innerHTML.indexOf(String.fromCodePoint(0x202e)) >= 0,
          summaryLeak: send.textContent.indexOf("Send to ") >= 0,
        };
      });
      if (JSON.stringify(facts.to) !== JSON.stringify(["alice@example.com", "bob@example.com"]) ||
          JSON.stringify(facts.cc) !== JSON.stringify(["carol@example.com"]) ||
          JSON.stringify(facts.bcc) !== JSON.stringify(["dave@example.com"]) ||
          facts.subjectTag !== "BDI" || facts.subjectDir !== "auto" || facts.rlo || facts.summaryLeak) {
        throw new Fail(31, "APIKEYS the held send's card: " + JSON.stringify(facts));
      }
      const names = await keyControlNameProblems(page, cdp, "#setting-body-api-keys");
      if (names.bad.length) throw new Fail(31, "APIKEYS row control names: " + JSON.stringify(names));
    }
    await shoot(page, "desktop-" + theme.name + "-list");

    // ---- the approve dialog -----------------------------------------------
    await openApproveDialog(page);
    await injectAxe(page);
    await axeAA(page, "settings-api-keys-approve", theme.name);
    if (theme === THEMES[0]) {
      await namedModal(cdp, '.approve-dialog[role="dialog"]', "Approve");
      const first = await page.evaluate(() => (document.activeElement || {}).textContent);
      if (first !== "Cancel") throw new Fail(31, "APIKEYS focus did not start on Cancel in the approve dialog: " + first);
      const trap = await dialogTrapProblems(page, '.approve-dialog[role="dialog"]');
      if (trap.count < 3 || trap.escapes.length) throw new Fail(31, "APIKEYS focus left the approve dialog: " + JSON.stringify(trap));
      const said = await page.evaluate(() => document.querySelector(".approve-what").textContent);
      if (said !== "The message will be sent to 4 recipients.") throw new Fail(31, "APIKEYS approve sentence: " + said);
    }
    await shoot(page, "desktop-" + theme.name + "-approve");
    await page.keyboard.press("Escape");

    // ---- the create dialog with send + delete ticked ----------------------
    await openCreateDialog(page, true);
    await injectAxe(page);
    await axeAA(page, "settings-api-keys-create", theme.name);
    if (theme === THEMES[0]) {
      await namedModal(cdp, '.apikey-create[role="dialog"]', "Create an API key");
      const names = await keyControlNameProblems(page, cdp, '.apikey-create[role="dialog"]');
      if (names.count < 8 || names.bad.length) throw new Fail(31, "APIKEYS create dialog names: " + JSON.stringify(names));
      const ax = await axCDP(cdp, ".apikey-create-submit");
      if (!ax || ax.props["disabled"] !== true || ax.props["focusable"] !== true || !ax.description) {
        throw new Fail(31, "APIKEYS Create is not announced unavailable-and-why before the phrase: " + JSON.stringify(ax));
      }
    }
    await shoot(page, "desktop-" + theme.name + "-create");
    await page.keyboard.press("Escape");

    // ---- the token dialog --------------------------------------------------
    await openTokenDialog(page, "A11y token " + theme.name);
    await injectAxe(page);
    await axeAA(page, "settings-api-keys-token", theme.name);
    if (theme === THEMES[0]) {
      await namedModal(cdp, '.apikey-token[role="dialog"]', "Your new key");
      await page.keyboard.press("Escape");
      await sleep(400);
      if (!(await page.$('.apikey-token[role="dialog"]'))) throw new Fail(31, "APIKEYS Escape closed the token dialog");
      const trap = await dialogTrapProblems(page, '.apikey-token[role="dialog"]');
      if (trap.count < 3 || trap.escapes.length) throw new Fail(31, "APIKEYS focus left the token dialog: " + JSON.stringify(trap));
    }
    await shoot(page, "desktop-" + theme.name + "-token");
    await page.click(".apikey-token-done");
    await until("apikeys: Done closed the token dialog", 10000, () => page.evaluate(() => !document.querySelector(".apikey-token")), 31);

    // ---- a key's detail ----------------------------------------------------
    await page.evaluate(() => {
      const li = [...document.querySelectorAll(".apikey-list > li")].find((x) => /Fixture cleaner/.test(x.textContent || ""));
      [...li.querySelectorAll("button")].find((b) => (b.textContent || "").trim() === "Details").click();
    });
    await waitForSelectorD(page, ".apikey-detail .apikey-activity, .apikey-detail .field-hint", { timeout: 15000 });
    await until("apikeys: the detail's activity is read", 15000, () => page.evaluate(() => !!document.querySelector(".apikey-activity")), 31);
    await injectAxe(page);
    await axeAA(page, "settings-api-key-detail", theme.name);
    await shoot(page, "desktop-" + theme.name + "-detail");

    // ---- Settings > Activity (ADR-053), in this theme ---------------------
    // The fixture's key calls and approvals are what the list has to show, so this
    // surface is the loaded list (not just the empty state) wherever they landed.
    // `.activity-list li, .activity-none` waits for a SETTLED state: an axe pass
    // over "Reading your activity..." would prove nothing about the list.
    await load(page, "#/settings/activity");
    await waitForSelectorD(page, ".activity-page .activity-filters", { timeout: 30000 });
    await until(
      "activity: the list (or its empty state) is drawn",
      30000,
      () => page.evaluate(() => !!document.querySelector(".activity-list li, .activity-none")),
      31,
      () => page.evaluate(() => "ACTIVITY row: " + ((document.querySelector("#setting-body-activity") || {}).textContent || "").slice(0, 400)),
    );
    await injectAxe(page);
    await axeAA(page, "settings-activity", theme.name);
    if (theme === THEMES[0]) {
      const shown = await page.evaluate(() => document.querySelectorAll(".activity-list li").length);
      console.log("activity entries shown=" + shown);
    }

    // ---- the desk with the banner -----------------------------------------
    await load(page, "#/inbox/all");
    await waitForDesk(page);
    await until("apikeys: the banner says two are waiting", 30000, () =>
      page.evaluate(() => /2 actions waiting for your approval/.test((document.querySelector(".pending-banner") || {}).textContent || "")),
      31,
    );
    await injectAxe(page);
    await axeAA(page, "desk-pending-banner", theme.name);
    if (theme === THEMES[0]) {
      const live = await axCDP(cdp, ".pending-banner-region");
      if (!live || live.role !== "status" || live.props["live"] !== "polite") {
        throw new Fail(31, "APIKEYS the banner is not a polite live region: " + JSON.stringify(live));
      }
    }
    if (SHOTS) {
      await page.screenshot({ path: "/tmp/shots/desktop-" + theme.name + "-banner.png" });
      console.log("shot desktop-" + theme.name + "-banner");
    }
  }

  // ---- negative controls ----------------------------------------------------
  await chooseTheme(page, THEMES[0]);
  await openApproveDialog(page);
  // axe must SEE inside the portalled dialog: the Approve button made nameless
  // has to be reported (button-name is WCAG 4.1.2, in the AA run).
  await control("apikeys-approve-nameless", async () => {
    await page.evaluate(() => {
      document.querySelector(".approve-submit").textContent = "";
    });
    try {
      await injectAxe(page);
      await axeAA(page, "settings-api-keys-approve-CONTROL", "light");
      return false;
    } catch (e) {
      if (e instanceof Fail && /button-name/.test(e.message)) return true;
      throw e;
    }
  });
  await openApproveDialog(page);
  await control("apikeys-approve-trap", async () => {
    await page.evaluate(() => {
      document.querySelector('.approve-dialog[role="dialog"]').addEventListener("keydown", (e) => {
        if (e.key === "Tab") e.stopPropagation();
      });
    });
    const broken = await dialogTrapProblems(page, '.approve-dialog[role="dialog"]');
    return broken.escapes.length > 0;
  });

  // ---- phone screenshots (the width itself is measured by phoneWidthSurfaces)
  if (SHOTS) {
    for (const theme of [THEMES[0], THEMES[1]]) {
      await chooseTheme(page, theme);
      await page.setViewport({ width: 390, height: 844, deviceScaleFactor: 2, isMobile: true, hasTouch: true });
      await openApiKeysRow(page);
      await shoot(page, "phone-" + theme.name + "-list");
      await openApproveDialog(page);
      await shoot(page, "phone-" + theme.name + "-approve");
      await page.keyboard.press("Escape");
      await openTokenDialog(page, "Phone token " + theme.name);
      await shoot(page, "phone-" + theme.name + "-token");
      await page.click(".apikey-token-done");
      await load(page, "#/inbox/all");
      await waitForDesk(page);
      await page.screenshot({ path: "/tmp/shots/phone-" + theme.name + "-banner.png" });
      console.log("shot phone-" + theme.name + "-banner");
      await page.setViewport({ width: 1680, height: 1100 });
    }
    await chooseTheme(page, THEMES[0]);
  }
  tally.apiKeys = 1;
}

// ---------------------------------------------------------------------------
// Webhooks (#373): the whole way, with this check as the receiver
// ---------------------------------------------------------------------------
//
// A webhook is added in the page to a fixture key, its secret is read from the dialog that
// shows it once, and a test starts it. Then one message is changed, and the request that
// arrives here has to be about that message and signed with that secret. The receiver
// refuses the first test, so an accepted one is shown to depend on its answer. axe on the
// dialogs and on the page, in light and dark.

const HOOK_PORT = 8099;

/** A receiver that keeps what it got and answers with `status`. */
function webhookReceiver() {
  const r = { got: [], status: 500 };
  r.server = require("http")
    .createServer((req, res) => {
      const parts = [];
      req.on("data", (d) => parts.push(d));
      req.on("end", () => {
        r.got.push({ headers: req.headers, body: Buffer.concat(parts).toString("utf8") });
        res.writeHead(r.status);
        res.end();
      });
    })
    .listen(HOOK_PORT);
  return r;
}

/** Checks a signature the way docs/webhooks.md tells a receiver to. */
function webhookIsSigned(q, secret) {
  const h = q.headers;
  const key = Buffer.from(secret.replace(/^whsec_/, ""), "base64");
  const want = "v1," + require("crypto").createHmac("sha256", key).update(h["webhook-id"] + "." + h["webhook-timestamp"] + "." + q.body).digest("base64");
  return Math.abs(Date.now() / 1000 - Number(h["webhook-timestamp"])) < 300 && String(h["webhook-signature"]).split(" ").includes(want);
}

async function webhookSurfaces(page, cdp) {
  const fail = (what) => new Fail(31, "WEBHOOKS " + what);
  const press = (label) =>
    page.evaluate((l) => {
      const root = document.querySelector('.key-dialog[role="dialog"]') || document.querySelector(".apikey-detail");
      const b = [...root.querySelectorAll("button")].find((x) => (x.textContent || "").trim() === l);
      if (!b) throw new Error("no button " + l + " in " + (root.textContent || "").slice(0, 300));
      b.focus();
      b.click();
    }, label);
  const says = (what, text) =>
    until("webhooks: " + what, 20000, () => page.evaluate((x) => (document.querySelector(".apikey-detail").textContent || "").includes(x), text), 31, () =>
      page.evaluate(() => "WEBHOOKS page: " + (document.querySelector(".apikey-detail").textContent || "").slice(0, 1200)),
    );
  const openDetail = async () => {
    await load(page, "#/settings/api-keys");
    await until("webhooks: the keys are drawn", 30000, () => page.evaluate(() => /Fixture cleaner/.test((document.querySelector(".apikey-list") || {}).textContent || "")), 31);
    await page.evaluate(() => {
      const li = [...document.querySelectorAll(".apikey-list > li")].find((x) => /Fixture cleaner/.test(x.textContent || ""));
      [...li.querySelectorAll("button")].find((b) => (b.textContent || "").trim() === "Details").click();
    });
    await waitForSelectorD(page, ".apikey-detail", { timeout: 15000 });
    await until("webhooks: the section is read", 15000, () =>
      page.evaluate(() => [...document.querySelectorAll(".apikey-detail button")].some((b) => (b.textContent || "").trim() === "Add webhook" && !b.disabled)), 31);
  };
  const receiver = webhookReceiver();
  try {
    await chooseTheme(page, THEMES[0]);
    await openDetail();
    await press("Add webhook");
    await waitForSelectorD(page, '.key-dialog[role="dialog"] input[type="url"]', { timeout: 5000 });
    await injectAxe(page);
    await axeAA(page, "settings-webhook-add", THEMES[0].name);
    await namedModal(cdp, '.key-dialog[role="dialog"]', "Add a webhook");
    await page.keyboard.type("Automation");
    await page.focus('.key-dialog input[type="url"]');
    await page.keyboard.type("http://hooks:" + HOOK_PORT + "/in?key=hunter2");
    await page.click('.key-dialog input[value="mail.changed"]');
    await shoot(page, "desktop-light-webhook-add");
    await press("Add webhook");
    await waitForSelectorD(page, ".key-dialog .apikey-token-value", { timeout: 15000 });
    await injectAxe(page);
    await axeAA(page, "settings-webhook-secret", THEMES[0].name);
    await shoot(page, "desktop-light-webhook-secret");
    const secret = await page.$eval(".key-dialog .apikey-token-value", (i) => i.value);
    if (!/^whsec_.{40,}$/.test(secret)) throw fail("the dialog shows no signing secret");
    await press("Done, I've saved the secret");
    await says("a new one waits for a test", "Not started.");

    await press("Send a test");
    await says("a refused test says so", "The receiver answered with an error (500).");
    receiver.status = 204;
    await press("Send a test");
    await says("an accepted test starts it", "accepted the test and is now on.");
    if (receiver.got.length !== 2) throw fail("two tests made " + receiver.got.length + " requests");

    const changed = FIX.messages[2].id;
    await page.evaluate(async (id) => {
      const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
      const accountId = Object.values(sess.primaryAccounts)[0];
      for (const on of [true, null]) {
        const r = await fetch(sess.apiUrl, { method: "POST", credentials: "include", headers: { "content-type": "application/json" }, body: JSON.stringify({
          using: ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail"],
          methodCalls: [["Email/set", { accountId, update: { [id]: { "keywords/a11yhook": on } } }, "e"]] }) });
        const a = (await r.json()).methodResponses[0][1];
        if (!a.updated || !(id in a.updated)) throw new Error("Email/set: " + JSON.stringify(a));
      }
    }, changed);
    const about = () => receiver.got.slice(2).filter((q) => q.body.includes(changed));
    await until("webhooks: the changed message is announced", 40000, async () => about().length > 0, 31, async () =>
      "WEBHOOKS the receiver got " + JSON.stringify(receiver.got.map((q) => q.body)));
    const said = JSON.parse(about()[0].body);
    if (said.type !== "mail.changed" || said.data.emails) throw fail("the request says " + about()[0].body);
    for (const q of receiver.got) if (!webhookIsSigned(q, secret)) throw fail("a request is not signed with the secret shown: " + q.body);
    if (webhookIsSigned({ ...about()[0], body: about()[0].body + " " }, secret)) throw fail("the signature check accepts a changed body");

    for (const theme of [THEMES[0], THEMES[1]]) {
      await chooseTheme(page, theme);
      await openDetail();
      await says("its last requests are listed", "A message is moved, labeled or marked (");
      if (await page.evaluate(() => document.body.innerHTML.includes("hunter2"))) throw fail("the page shows the whole address");
      await injectAxe(page);
      await axeAA(page, "settings-webhooks", theme.name);
      if (SHOTS) {
        for (const phone of [false, true]) {
          if (phone) {
            await page.setViewport({ width: 390, height: 844, deviceScaleFactor: 2, isMobile: true, hasTouch: true });
            await openDetail(); // a change to a phone loads the page again
            await says("its last requests are listed on a phone", "A message is moved, labeled or marked (");
          }
          await page.evaluate(() => [...document.querySelectorAll(".apikey-detail h4")].find((h) => h.textContent === "Webhooks").scrollIntoView({ block: "start" }));
          await sleep(300);
          await page.screenshot({ path: "/tmp/shots/" + (phone ? "phone-" : "desktop-") + theme.name + "-webhooks.png" });
          if (phone) await page.setViewport({ width: 1680, height: 1100 });
        }
      }
    }
    await chooseTheme(page, THEMES[0]);
    await openDetail();
    await press("Delete…");
    await waitForSelectorD(page, '.key-dialog[role="dialog"]', { timeout: 5000 });
    await press("Delete webhook");
    await says("it is deleted", "Deleted \"Automation\".");
    console.log("webhooks requests=" + receiver.got.length + " about the changed message=" + about().length);
  } finally {
    receiver.server.close();
  }
}

/** Deny every request the fixture left, so no later stage sees a banner. */
async function apiKeysCleanup(page) {
  const out = await page.evaluate(
    async (using, ids) => {
      const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
      const accountId = Object.values(sess.primaryAccounts)[0];
      const update = {};
      for (const id of ids) update[id] = { state: "denied" };
      const r = await fetch(sess.apiUrl, { method: "POST", credentials: "include", headers: { "content-type": "application/json" }, body: JSON.stringify({ using, methodCalls: [["PendingAction/set", { accountId, update }, "p"]] }) });
      return (await r.json()).methodResponses;
    },
    APIKEY_USING,
    apiKeyState.pendingIds,
  );
  const updated = (out && out[0] && out[0][1] && out[0][1].updated) || {};
  for (const id of apiKeyState.pendingIds) {
    if (!updated[id] || updated[id].state !== "denied") throw new Fail(31, "APIKEYS cleanup could not deny " + id + ": " + JSON.stringify(out));
  }
  console.log("apikeys cleanup denied=" + apiKeyState.pendingIds.length);
}

async function keysSurfaces(page, cdp) {
  // ---- the page, with key management on ---------------------------------
  await load(page, "#/settings/keys");
  await until(
    "keys: the management page is drawn with Make a new key",
    30000,
    () =>
      page.evaluate(() =>
        [...document.querySelectorAll(".keys-page button")].some((b) => (b.textContent || "").trim() === "Make a new key…"),
      ),
    29,
    () => page.evaluate(() => "KEYS no Make a new key button: " + ((document.querySelector(".settings-page") || {}).textContent || "").slice(0, 400)),
  );

  // ---- make a key through the page's own dialog --------------------------
  await page.evaluate(() =>
    [...document.querySelectorAll(".keys-page button")].find((b) => (b.textContent || "").trim() === "Make a new key…").click(),
  );
  await waitForSelectorD(page, '.key-dialog[role="dialog"]', { timeout: 15000 });
  await injectAxe(page);
  await axeAA(page, "settings-keys-generate", "light");
  const gen = await keyControlNameProblems(page, cdp, '.key-dialog[role="dialog"]');
  if (gen.count < 3 || gen.bad.length) throw new Fail(29, "KEYS generate dialog names: " + JSON.stringify(gen));
  await page.evaluate(() =>
    [...document.querySelectorAll('.key-dialog[role="dialog"] button')].find((b) => (b.textContent || "").trim() === "Make key").click(),
  );
  await until("keys: the generated key is listed", 60000, () =>
    page.evaluate(() => document.querySelectorAll(".keys-page .own-key").length >= 1 && !document.querySelector('.key-dialog[role="dialog"]')),
    29,
    () => page.evaluate(() => "KEYS generate: " + ((document.querySelector(".keys-page") || {}).textContent || "").slice(0, 400)),
  );

  // ---- a second key that expires in ten days, over JMAP -------------------
  const made = await page.evaluate(async () => {
    const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
    const accountId = Object.values(sess.primaryAccounts)[0];
    const using = ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail", "urn:ietf:params:jmap:submission", "urn:mailroom:pgp"];
    const call = async (calls) =>
      (await (await fetch(sess.apiUrl, { method: "POST", credentials: "include", headers: { "content-type": "application/json" }, body: JSON.stringify({ using, methodCalls: calls }) })).json()).methodResponses;
    const [ids] = await call([["Identity/get", { accountId, ids: null }, "i"]]);
    const ident = ids[1].list.find((i) => !i.isWildcard);
    const [g] = await call([["UserKey/generate", { accountId, identityId: ident.id, expiresDays: 10 }, "g"]]);
    return g;
  });
  if (!made || made[0] !== "UserKey/generate") throw new Fail(29, "KEYS could not make the ten-day key: " + JSON.stringify(made));

  await load(page, "#/settings/keys");
  await until("keys: both keys are listed", 30000, () =>
    page.evaluate(() => document.querySelectorAll(".keys-page .own-key").length >= 2),
  29);
  await injectAxe(page);
  await axeAA(page, "settings-keys", "light");
  const pageNames = await keyControlNameProblems(page, cdp, ".keys-page");
  if (pageNames.count < 3 || pageNames.bad.length) throw new Fail(29, "KEYS page control names: " + JSON.stringify(pageNames));

  // ---- the revoke dialog ---------------------------------------------------
  await openRevokeDialog(page);
  await injectAxe(page);
  await axeAA(page, "settings-keys-revoke", "light");
  const names = await keyControlNameProblems(page, cdp, '.key-revoke[role="dialog"]');
  if (names.count < 4 || names.bad.length) throw new Fail(29, "KEYS revoke dialog names: " + JSON.stringify(names));
  const dlg = await axCDP(cdp, '.key-revoke[role="dialog"]');
  if (!dlg || dlg.role !== "dialog" || !dlg.name || dlg.name.indexOf("Revoke") < 0 || dlg.props["modal"] !== true) {
    throw new Fail(29, "KEYS the revoke dialog is not a named modal dialog: " + JSON.stringify(dlg));
  }
  const focusedIn = await page.evaluate(() => document.querySelector('.key-revoke[role="dialog"]').contains(document.activeElement));
  if (!focusedIn) throw new Fail(29, "KEYS focus did not move into the revoke dialog");

  // The confirm button: unavailable, still focusable, and saying why.
  const before = await revokeButtonState(cdp);
  if (!before.found || !before.disabled || !before.focusable || !before.description) {
    throw new Fail(29, "KEYS the revoke button is not announced as unavailable-and-why before the tail matches: " + JSON.stringify(before));
  }
  // A click while unavailable does nothing.
  await page.click(".key-revoke-submit");
  await sleep(500);
  if (!(await page.$('.key-revoke[role="dialog"]'))) throw new Fail(29, "KEYS an unavailable revoke button closed the dialog");

  const trap = await revokeTrapProblems(page);
  if (trap.count < 5 || trap.escapes.length) throw new Fail(29, "KEYS focus left the revoke dialog: " + JSON.stringify(trap));

  // Choose a reason and type the tail: the button becomes available.
  const tail = await page.evaluate(() => {
    const fpr = document.querySelector(".key-revoke-fingerprint code").textContent.replace(/\s+/g, "");
    return fpr.slice(-8);
  });
  await page.click('.key-revoke input[type="radio"][value="superseded"]');
  await page.focus(".key-revoke-confirm");
  await page.keyboard.type(tail.toLowerCase());
  await until("keys: the revoke button becomes available once the tail matches", 10000, async () => !(await revokeButtonState(cdp)).disabled, 29, async () =>
    "KEYS after typing the tail: " + JSON.stringify(await revokeButtonState(cdp)),
  );

  // Escape closes it and focus goes back to Revoke….
  await page.keyboard.press("Escape");
  await until("keys: Escape closed the revoke dialog, back on its opener", 10000, () =>
    page.evaluate(
      () =>
        !document.querySelector('.key-revoke[role="dialog"]') &&
        document.activeElement &&
        document.activeElement.getAttribute("data-a11y-opener") === "1" &&
        !!document.querySelector('.settings-page'),
    ),
    29,
    () =>
      page.evaluate(() => {
        const a = document.activeElement;
        return (
          "dialog open=" + !!document.querySelector('.key-revoke[role="dialog"]') +
          " active=" + (a ? a.tagName + "." + a.className + " '" + (a.textContent || "").trim().slice(0, 30) + "'" : "none")
        );
      }),
  );

  // ---- negative control 1: the trap cut -----------------------------------
  await openRevokeDialog(page);
  await control("keys-revoke-trap", async () => {
    await page.evaluate(() => {
      // A native listener below React's root: Tab never reaches the dialog's
      // handler, so the trap is gone while every attribute axe reads is intact.
      document.querySelector('.key-revoke[role="dialog"]').addEventListener("keydown", (e) => {
        if (e.key === "Tab") e.stopPropagation();
      });
    });
    const broken = await revokeTrapProblems(page);
    return broken.escapes.length > 0;
  });

  // ---- negative control 2: the unavailable state dropped ------------------
  await openRevokeDialog(page);
  await control("keys-revoke-disabled", async () => {
    await page.evaluate(() => document.querySelector(".key-revoke-submit").removeAttribute("aria-disabled"));
    const s = await revokeButtonState(cdp);
    return !(s.found && s.disabled && s.focusable && s.description);
  });

  // ---- the desk's expiry banner -------------------------------------------
  await page.evaluate(() => localStorage.removeItem("mailroom.keyWarnings.dismissed"));
  await load(page, "#/inbox/all");
  await waitForDesk(page);
  await until("keys: the desk warns about the ten-day key", 30000, () =>
    page.evaluate(() => {
      const b = document.querySelector(".key-expiry-banner [role=status]");
      return !!b && /expires on/.test(b.textContent || "");
    }),
    29,
    () => page.evaluate(() => "KEYS no banner: " + ((document.querySelector(".desk-chrome") || {}).textContent || "").slice(0, 300)),
  );
  await injectAxe(page);
  await axeAA(page, "desk-key-banner", "light");
  const bannerButtons = await page.evaluate(() =>
    [...document.querySelectorAll(".key-expiry-banner button")].map((b) => ({ text: (b.textContent || "").trim(), label: b.getAttribute("aria-label") || "" })),
  );
  if (!bannerButtons.some((b) => b.text === "Extend it") || !bannerButtons.some((b) => b.text === "Dismiss" && b.label.indexOf("Dismiss") === 0)) {
    throw new Fail(29, "KEYS the banner's two buttons: " + JSON.stringify(bannerButtons));
  }
  // Dismissed stays dismissed across a reload (localStorage).
  await page.evaluate(() => [...document.querySelectorAll(".key-expiry-banner button")].find((b) => (b.textContent || "").trim() === "Dismiss").click());
  await until("keys: Dismiss took the banner away", 10000, () => page.evaluate(() => !document.querySelector(".key-expiry-banner")), 29);
  await load(page, "#/inbox/all");
  await waitForDesk(page);
  await sleep(1500);
  if (await page.$(".key-expiry-banner")) throw new Fail(29, "KEYS a dismissed warning came back on reload");

  const later = await keyLifecycleSurfaces(page, cdp);

  tally.keys = 1;
  console.log(
    "keys              page + generate + revoke dialogs named (" + pageNames.count + "/" + gen.count + "/" + names.count +
      " controls); revoke focus trapped over " + trap.count + " controls; confirm unavailable-and-described until the tail matched; " +
      "banner shown, dismissed, stayed dismissed; 2 controls tripped",
  );
  console.log(
    "keys (v1.93 C2)   History disclosures expanded/collapsed by keyboard (yours + correspondents'); a key's history listed (" +
      later.events + " events); refresh said \"" + later.refreshed + "\"; date input named and described in generate (" +
      later.genDate + " controls); replace dialog named, modal, focus trapped over " + later.replaceTrap +
      " controls, confirm unavailable-and-described until a date is chosen; 3 controls tripped",
  );
}

// ---------------------------------------------------------------------------
// SETTINGS › KEYS, THE v1.93 FINAL SCOPE (#815 #813 #812 #817 #818) — exit 29
// ---------------------------------------------------------------------------
//
// What axe cannot see on its own, asserted from the accessibility tree:
//   * each History section is a BUTTON whose expanded state is exposed and
//     follows Enter and Space, and whose region appears and goes;
//   * "On a date…" puts a date input in the dialog that is NAMED by its visible
//     label and DESCRIBED by the result and the end-of-day-UTC note;
//   * the replace dialog is a named modal that holds focus, and its confirm is
//     announced as unavailable, and why, while a date is still to be chosen.
//
// THREE IN-RUN NEGATIVE CONTROLS, each a defect axe passes:
//   * aria-expanded removed from a History button → the expanded check goes red;
//   * aria-describedby removed from the date input → the description check red;
//   * aria-disabled removed from the replace confirm → the unavailable check red.
//
// Two public keys (gpg, never expiring, so the lane does not move with the
// calendar) are imported for correspondents; bob's is then removed, so both
// lists have a History.

const A11Y_ALICE_PUB = `-----BEGIN PGP PUBLIC KEY BLOCK-----

mDMEatkI2BYJKwYBBAHaRw8BAQdAoCTfbb/W5tIYClpFNP9hv4fkQ2smZFrohukV
4SlpsR+0IUFsaWNlIEV4YW1wbGUgPGFsaWNlQGV4YW1wbGUub3JnPoiTBBMWCgA7
FiEEBnaDWr//OqoGxjd6Ocx6WlxAzIAFAmrZCNgCGwMFCwkIBwICIgIGFQoJCAsC
BBYCAwECHgcCF4AACgkQOcx6WlxAzID4xwD/QQaA90LYbbMEfBOsBDS7rMY3pgbx
N+vKpWAfD15D9JYA/jPu1bl7YurU04HcKbDfRin2IpRZmungIwcVJ/X8GgwOuDgE
atkI2BIKKwYBBAGXVQEFAQEHQOw1IGNGJxHMQotItp6ZmIH3W/2f4Qc207lGeVe7
WEIcAwEIB4h4BBgWCgAgFiEEBnaDWr//OqoGxjd6Ocx6WlxAzIAFAmrZCNgCGwwA
CgkQOcx6WlxAzIDYeAD/XN+gGiwZb236cx4tQpl9BHY38P5dyFF12G2ARKWkG6MB
AIB6vs2cZKRL1csNHKWwVzUAi18sNudoqXzCx3ojK2EH
=RGw6
-----END PGP PUBLIC KEY BLOCK-----
`;
const A11Y_BOB_PUB = `-----BEGIN PGP PUBLIC KEY BLOCK-----

mDMEatkI2BYJKwYBBAHaRw8BAQdA1cLBlfxNpwp6aBPdWw8IBAtEHn27FJ7n1/N7
YU48yn20HUJvYiBFeGFtcGxlIDxib2JAZXhhbXBsZS5vcmc+iJMEExYKADsWIQRk
kaHyx0D+rezMjQoypk7Ev+bzKAUCatkI2AIbAwULCQgHAgIiAgYVCgkICwIEFgID
AQIeBwIXgAAKCRAypk7Ev+bzKFrgAP9yC4z5qDsh482edLNpxm31eW9tCD4sQbHU
o9d81ZWBNQD+PQ40BLyRu94Re+x1MNkBqITlaBqqGx3WGai4mXk9Vg64OARq2QjY
EgorBgEEAZdVAQUBAQdA0UcYLSqR9VtzaZXdZoEUZ8nw7MMoXppnwmD4FVtM7TMD
AQgHiHgEGBYKACAWIQRkkaHyx0D+rezMjQoypk7Ev+bzKAUCatkI2AIbDAAKCRAy
pk7Ev+bzKOBMAQCQt40TE/DziOdvHG0UeaLmUl5gKnyChNcGBd7iEQPGbwD+Jcxp
F2PBL4muidB+GEz59Ys3xrkN7d0LNxyLEYySiQU=
=Y1gY
-----END PGP PUBLIC KEY BLOCK-----
`;

async function keysJmap(page, calls) {
  return page.evaluate(async (calls) => {
    const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
    const accountId = Object.values(sess.primaryAccounts)[0];
    const using = ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail", "urn:mailroom:contacts", "urn:mailroom:pgp"];
    const methodCalls = calls.map(([name, args, id]) => [name, { accountId, ...args }, id]);
    const res = await fetch(sess.apiUrl, {
      method: "POST",
      credentials: "include",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ using, methodCalls }),
    });
    return (await res.json()).methodResponses;
  }, calls);
}

/** The expanded state a History button exposes, by CDP. */
async function disclosureState(cdp, sel) {
  const ax = await axCDP(cdp, sel);
  return {
    found: !!ax,
    role: ax && ax.role,
    name: ax && ax.name,
    expanded: ax && ax.props ? ax.props["expanded"] : undefined,
  };
}

/** Tab forward and back through a dialog more times than it has controls;
 * returns the escapes. */
async function dialogTrapProblems(page, sel) {
  const count = await page.evaluate(
    (sel) =>
      [...document.querySelectorAll(sel + " button, " + sel + " input, " + sel + " select")].filter(
        (e) => !e.disabled && e.offsetParent !== null,
      ).length,
    sel,
  );
  const escapes = [];
  const inside = () => page.evaluate((sel) => !!document.querySelector(sel)?.contains(document.activeElement), sel);
  for (let i = 0; i < count + 2; i++) {
    await page.keyboard.press("Tab");
    if (!(await inside())) escapes.push("Tab " + (i + 1));
  }
  for (let i = 0; i < count + 2; i++) {
    await page.keyboard.down("Shift");
    await page.keyboard.press("Tab");
    await page.keyboard.up("Shift");
    if (!(await inside())) escapes.push("Shift+Tab " + (i + 1));
  }
  return { count, escapes };
}

async function openKeysPage(page) {
  await load(page, "#/settings/keys");
  await waitForSelectorD(page, ".keys-page .own-key", { timeout: 30000 });
  await waitForSelectorD(page, ".correspondent-keys .key-history-heading", { timeout: 30000 });
}

/** Both History sections and the first correspondent key's history, which are all on
 * screen without asking (v1.105 beta 4: nothing in Settings is folded away): the
 * state the phone-width check and the screenshots measure. */
async function openKeyHistories(page) {
  await openKeysPage(page);
  await waitForSelectorD(page, ".correspondent-keys .key-events li", { timeout: 15000 });
}

async function openReplaceDialog(page, withDate) {
  await openKeysPage(page);
  await page.evaluate(() => {
    const b = [...document.querySelectorAll(".keys-page .own-key .own-key-actions button")].find(
      (x) => (x.textContent || "").trim() === "Replace…",
    );
    b.setAttribute("data-a11y-opener", "replace");
    b.focus();
    b.click();
  });
  await waitForSelectorD(page, '.key-replace[role="dialog"]', { timeout: 15000 });
  if (withDate) await page.select('.key-replace[role="dialog"] select', "date");
}

async function openGenerateDateDialog(page) {
  await openKeysPage(page);
  await page.evaluate(() =>
    [...document.querySelectorAll(".keys-page button")].find((b) => (b.textContent || "").trim() === "Make a new key…").click(),
  );
  await waitForSelectorD(page, '.key-dialog[role="dialog"]', { timeout: 15000 });
  const selects = await page.$$('.key-dialog[role="dialog"] select');
  await selects[1].select("date");
  await waitForSelectorD(page, '.key-dialog[role="dialog"] input[type="date"]', { timeout: 5000 });
}

async function keyLifecycleSurfaces(page, cdp) {
  // ---- correspondents: alice held, bob removed ---------------------------
  const imported = await keysJmap(page, [
    ["ContactKey/import", { address: "alice@example.org", publicKey: A11Y_ALICE_PUB }, "a"],
    ["ContactKey/import", { address: "bob@example.org", publicKey: A11Y_BOB_PUB }, "b"],
  ]);
  if (!imported || imported.some((r) => r[0] !== "ContactKey/import")) {
    throw new Fail(29, "KEYS could not import the correspondents' keys: " + JSON.stringify(imported));
  }
  const listed = await keysJmap(page, [["ContactKey/get", {}, "g"]]);
  const bob = listed[0][1].list.find((k) => k.addresses.indexOf("bob@example.org") >= 0);
  const removed = await keysJmap(page, [["ContactKey/set", { destroy: [bob.id] }, "d"]]);
  if (!removed[0][1].destroyed || removed[0][1].destroyed[0] !== bob.id) {
    throw new Fail(29, "KEYS could not remove bob's key: " + JSON.stringify(removed));
  }

  // ---- History is a plain section on screen, with nothing to open ---------------
  await openKeysPage(page);
  const historyProblems = () =>
    page.evaluate(() => {
      const bad = [];
      const heads = [...document.querySelectorAll(".keys-page .key-history-heading")];
      if (heads.length < 2) bad.push("only " + heads.length + " History headings");
      for (const h of heads) {
        const r = h.getBoundingClientRect();
        if (!(r.width > 0 && r.height > 0) || !/History/.test(h.textContent || "")) bad.push("History heading not shown: " + (h.textContent || ""));
      }
      for (const b of document.querySelectorAll(".keys-page .key-history-toggle, .keys-page .key-history-show, .keys-page [aria-expanded]")) {
        bad.push("a toggle: " + (b.textContent || "").trim().slice(0, 30));
      }
      for (const body of document.querySelectorAll(".keys-page .key-history-body")) {
        if (body.hidden || body.offsetParent === null) bad.push("a History body is not visible");
      }
      return bad;
    });
  const shownBad = await historyProblems();
  if (shownBad.length) throw new Fail(29, "KEYS History is not a plain section on screen: " + shownBad.join("; "));
  await control("keys-history-plain", async () => {
    await page.evaluate(() => {
      const b = document.createElement("button");
      b.className = "key-history-toggle";
      b.setAttribute("aria-expanded", "false");
      b.textContent = "History";
      document.querySelector(".keys-page").appendChild(b);
    });
    const bad = await historyProblems();
    await page.evaluate(() => document.querySelector(".keys-page .key-history-toggle").remove());
    return bad.length > 0;
  });

  // ---- a correspondent key's history, and a refresh ------------------------
  await openKeyHistories(page);
  const events = await page.evaluate(() => document.querySelectorAll(".correspondent-keys .key-events li").length);
  if (events < 1) throw new Fail(29, "KEYS a correspondent key's history lists no events on screen");
  await page.click(".correspondent-keys .correspondent-key .key-refresh");
  await until("keys: the refresh said what it found", 30000, () =>
    page.evaluate(() => {
      const s = document.querySelector(".correspondent-keys .key-refresh-result");
      return !!s && s.textContent.length > 0 && s.textContent.indexOf("Checking") < 0;
    }),
  29);
  const refreshed = await page.evaluate(() => document.querySelector(".correspondent-keys .key-refresh-result").textContent);
  await injectAxe(page);
  await axeAA(page, "settings-keys-history", "light");

  // ---- "On a date…" in generate --------------------------------------------
  await openGenerateDateDialog(page);
  await injectAxe(page);
  await axeAA(page, "settings-keys-generate-date", "light");
  const genDate = await keyControlNameProblems(page, cdp, '.key-dialog[role="dialog"]');
  if (genDate.count < 4 || genDate.bad.length) throw new Fail(29, "KEYS generate-on-a-date names: " + JSON.stringify(genDate));
  const dateAx = await axCDP(cdp, '.key-dialog[role="dialog"] input[type="date"]');
  if (!dateAx || dateAx.name !== "Expiry date" || !/end of that day \(UTC\)/.test(dateAx.description || "")) {
    throw new Fail(29, "KEYS the date input is not named and described: " + JSON.stringify(dateAx));
  }
  await control("keys-date-described", async () => {
    await page.evaluate(() => document.querySelector('.key-dialog[role="dialog"] input[type="date"]').removeAttribute("aria-describedby"));
    const ax = await axCDP(cdp, '.key-dialog[role="dialog"] input[type="date"]');
    return !(ax && /end of that day \(UTC\)/.test(ax.description || ""));
  });
  await page.keyboard.press("Escape");

  // ---- the replace dialog ----------------------------------------------------
  await openReplaceDialog(page, false);
  await injectAxe(page);
  await axeAA(page, "settings-keys-replace", "light");
  const rep = await axCDP(cdp, '.key-replace[role="dialog"]');
  if (!rep || rep.role !== "dialog" || !/Replace/.test(rep.name || "") || rep.props["modal"] !== true) {
    throw new Fail(29, "KEYS the replace dialog is not a named modal dialog: " + JSON.stringify(rep));
  }
  if (!(await page.evaluate(() => document.querySelector('.key-replace[role="dialog"]').contains(document.activeElement)))) {
    throw new Fail(29, "KEYS focus did not move into the replace dialog");
  }
  const repNames = await keyControlNameProblems(page, cdp, '.key-replace[role="dialog"]');
  if (repNames.count < 1 || repNames.bad.length) throw new Fail(29, "KEYS replace dialog names: " + JSON.stringify(repNames));
  const replaceTrap = await dialogTrapProblems(page, '.key-replace[role="dialog"]');
  if (replaceTrap.count < 4 || replaceTrap.escapes.length) {
    throw new Fail(29, "KEYS focus left the replace dialog: " + JSON.stringify(replaceTrap));
  }
  await page.select('.key-replace[role="dialog"] select', "date");
  await injectAxe(page);
  await axeAA(page, "settings-keys-replace-date", "light");
  const confirm = async () => {
    const ax = await axCDP(cdp, ".key-replace-submit");
    return {
      found: !!ax,
      disabled: !!(ax && ax.props && ax.props["disabled"] === true),
      focusable: !!(ax && ax.props && ax.props["focusable"] === true),
      description: ax && ax.description,
    };
  };
  const waiting = await confirm();
  if (!waiting.found || !waiting.disabled || !waiting.focusable || !waiting.description) {
    throw new Fail(29, "KEYS the replace confirm is not announced as unavailable-and-why with no date: " + JSON.stringify(waiting));
  }
  await page.click(".key-replace-submit");
  await sleep(500);
  if (!(await page.$('.key-replace[role="dialog"]'))) throw new Fail(29, "KEYS an unavailable replace confirm closed the dialog");
  await control("keys-replace-disabled", async () => {
    await page.evaluate(() => document.querySelector(".key-replace-submit").removeAttribute("aria-disabled"));
    const s = await confirm();
    return !(s.found && s.disabled && s.focusable && s.description);
  });
  await page.keyboard.press("Escape");
  await until("keys: Escape closed the replace dialog, back on Replace…", 10000, () =>
    page.evaluate(
      () =>
        !document.querySelector('.key-replace[role="dialog"]') &&
        document.activeElement &&
        document.activeElement.getAttribute("data-a11y-opener") === "replace",
    ),
  29);
  return { events, refreshed, genDate: genDate.count, replaceTrap: replaceTrap.count };
}

// ---------------------------------------------------------------------------
// THE CONTACTS PAGE (#816) — exit 30 CONTACTS
// ---------------------------------------------------------------------------
//
// The list, one contact's page and the merge dialog, each through axe (AA,
// light), and then what axe cannot see on its own, from the accessibility tree:
//   * the list's search field is NAMED by its visible label, and the filter
//     chips are a named group of TOGGLE buttons whose pressed state is exposed
//     (axe passes a button that lost aria-pressed: it still has a name);
//   * on a contact's page the notes field is named "Notes" and DESCRIBED by its
//     live character count, and VIP exposes its pressed state;
//   * the merge dialog is a named modal that takes focus into its search, holds
//     it (Tab and Shift+Tab never leave), the search is a combobox naming the
//     ACTIVE option through aria-activedescendant, ArrowDown/Enter choose by
//     keyboard (the preview appears), and Escape closes it with focus back on
//     "Merge with…".
//
// THREE IN-RUN NEGATIVE CONTROLS, each a defect axe passes:
//   * aria-pressed removed from the filter chips → the pressed check goes red;
//   * aria-describedby removed from the notes field → the description check red;
//   * aria-activedescendant removed from the merge search → the active check red.
//
// The fixture: Ada saved by hand (the lane's own sender), the Grand Theatre's
// list address blocked to Trash and never saved — the merge candidate, so the
// preview has a block to carry over. The merge is CANCELED: later steps (the
// phone-width pass) measure these same views.

async function contactsJmap(page, calls) {
  return keysJmap(page, calls);
}

async function contactsFixture(page) {
  const got = await contactsJmap(page, [["Contact/get", { ids: null }, "g"]]);
  const list = (got[0] && got[0][1] && got[0][1].list) || [];
  const by = (a) => list.find((c) => (c.addresses || []).some((x) => x.address === a));
  const ada = by("ada@example.com");
  const news = by("updates@news.theatre.example.com");
  if (!ada || !news || typeof ada.isSaved !== "boolean") {
    throw new Fail(30, "CONTACTS the lane's contacts are not there (or the server has no saved contacts): " + JSON.stringify(list.map((c) => [c.displayName, c.isSaved])));
  }
  const set = await contactsJmap(page, [
    ["Contact/set", { update: { [ada.id]: { isSaved: true, notes: "Met at the analytical engine talk." }, [news.id]: { isBlocked: true, blockDestination: "trash" } } }, "s"],
  ]);
  const upd = (set[0] && set[0][1] && set[0][1].updated) || {};
  if (!(ada.id in upd) || !(news.id in upd)) throw new Fail(30, "CONTACTS could not prepare the fixture: " + JSON.stringify(set));
  return { ada: ada.id, news: news.id };
}

async function openContactsList(page) {
  await load(page, "#/contacts");
  await until("contacts: the list has rows", 30000, () => page.evaluate(() => document.querySelectorAll(".contacts-row").length > 0), 30,
    () => page.evaluate(() => ((document.querySelector(".contacts-list-pane") || {}).textContent || "").slice(0, 300)));
}

async function openContactPage(page, id) {
  await load(page, "#/contacts/" + id);
  await waitForSelectorD(page, "h1.contact-name", { timeout: 30000 });
  await waitForSelectorD(page, "textarea.contact-notes", { timeout: 30000 });
}

async function openMergeDialog(page, id) {
  await openContactPage(page, id);
  await page.evaluate(() => {
    const b = document.querySelector("button.contact-merge-open");
    b.setAttribute("data-a11y-opener", "merge");
    b.focus();
    b.click();
  });
  await waitForSelectorD(page, '.contact-merge[role="dialog"]', { timeout: 15000 });
}

async function chooseTheatreInMerge(page) {
  await page.type('.contact-merge[role="dialog"] input[role="combobox"]', "updates@news.theatre.example.com");
  await until("contacts: the merge search lists the theatre", 15000, () =>
    page.evaluate(() => document.querySelectorAll('.contact-merge [role="option"]').length > 0), 30);
}

// CONTACTS FROM A FILE (#641): choosing one, what it would do, and adding it, through
// the real upload and import. One entry has the addresses of two contacts, so there is
// a question, which stays unanswered.
async function contactFileSurfaces(page) {
  await openContactsList(page);
  await page.evaluate(() => [...document.querySelectorAll(".contacts-add > button")].find((b) => /from a file/.test(b.textContent)).click());
  await waitForSelectorD(page, '.contacts-file input[type="file"]', { timeout: 10000 });
  await injectAxe(page);
  await axeAA(page, "contacts-file", "light");
  await page.evaluate(() => {
    const csv = "First Name,Last Name,E-mail Address,E-mail 2 Address,Categories,Hobby\n" +
      "Zelda,Fromafile,zelda@example.org,,Readers,chess\n" + "Two,Contacts,ada@example.com,updates@news.theatre.example.com,,\n";
    const input = document.querySelector('.contacts-file input[type="file"]');
    const data = new DataTransfer();
    data.items.add(new File([csv], "people.csv", { type: "text/csv" }));
    input.files = data.files;
    input.dispatchEvent(new Event("change", { bubbles: true }));
  });
  const says = (what, re) => until("contacts: " + what, 30000, () =>
    page.evaluate((r) => new RegExp(r).test((document.querySelector(".contacts-file") || {}).textContent || ""), re), 30,
    () => page.evaluate(() => ((document.querySelector(".contacts-file") || {}).textContent || "").slice(0, 600)));
  await says("the file's preview counts a new contact and names the column it has no place for", "1 new contact.*Readers.*Hobby.*Two Contacts");
  const focused = await page.evaluate(() => document.activeElement && document.activeElement.closest(".contacts-file h2") !== null);
  if (!focused) throw new Fail(30, "CONTACTS the file's preview did not take the focus");
  await injectAxe(page);
  await axeAA(page, "contacts-file-preview", "light");
  if (SHOTS) await page.screenshot({ path: "/tmp/shots/contacts-file.png", fullPage: true });
  await page.evaluate(() => [...document.querySelectorAll(".contacts-file button")].find((b) => /^Add 1 person$/.test(b.textContent)).click());
  await says("the file was added", "Added from people.csv");
  await until("contacts: the new contact is listed", 15000, () =>
    page.evaluate(() => [...document.querySelectorAll(".contacts-row-name")].some((n) => n.textContent === "Zelda Fromafile")), 30);
  await injectAxe(page);
  await axeAA(page, "contacts-file-done", "light");
}

// FILTERS FROM GMAIL (#641): choosing a file, what each filter becomes, and adding the
// rules, through the real upload and import.
async function ruleFileSurfaces(page) {
  await load(page, "#/settings/rules");
  await waitForSelectorD(page, ".settings-page .rule-list-header button", { timeout: 30000 });
  await page.evaluate(() => [...document.querySelectorAll(".rule-list-header button")].find((b) => /from Gmail/.test(b.textContent)).click());
  await waitForSelectorD(page, '.rule-file input[type="file"]', { timeout: 10000 });
  await injectAxe(page);
  await axeAA(page, "rules-file", "light");
  await page.evaluate(() => {
    const filter = (props) => "<entry><category term='filter'></category><title>Mail Filter</title><content></content>" +
      Object.entries(props).map(([k, v]) => "<apps:property name='" + k + "' value='" + v + "'/>").join("") + "</entry>";
    const xml = "<?xml version='1.0' encoding='UTF-8'?><feed xmlns='http://www.w3.org/2005/Atom' xmlns:apps='http://schemas.google.com/apps/2006'>" +
      filter({ from: "shop@fromafilter.example", label: "From a filter", shouldArchive: "true", shouldMarkAsRead: "true" }) +
      filter({ hasTheWord: "invoice", shouldStar: "true" }) + "</feed>";
    const input = document.querySelector('.rule-file input[type="file"]');
    const data = new DataTransfer();
    data.items.add(new File([xml], "mailFilters.xml", { type: "text/xml" }));
    input.files = data.files;
    input.dispatchEvent(new Event("change", { bubbles: true }));
  });
  const says = (what, re) => until("rules: " + what, 30000, () =>
    page.evaluate((r) => new RegExp(r).test((document.querySelector(".rule-file") || {}).textContent || ""), re), 30,
    () => page.evaluate(() => ((document.querySelector(".rule-file") || {}).textContent || "").slice(0, 600)));
  await says("the file's preview shows a rule, what it leaves out, and the filter that does not fit", "1 new rule.*shop@fromafilter.*mark as read.*New labels: From a filter.*1 filter that.*invoice");
  const focused = await page.evaluate(() => document.activeElement && document.activeElement.closest(".rule-file h5") !== null);
  if (!focused) throw new Fail(30, "RULES the file's preview did not take the focus");
  await injectAxe(page);
  await axeAA(page, "rules-file-preview", "light");
  if (SHOTS) await page.screenshot({ path: "/tmp/shots/rules-file.png", fullPage: true });
  await page.evaluate(() => [...document.querySelectorAll(".rule-file button")].find((b) => /^Add 1 rule$/.test(b.textContent)).click());
  await says("the rules were added", "Added from mailFilters.xml");
  await until("rules: the new rule is listed", 15000, () =>
    page.evaluate(() => [...document.querySelectorAll(".rule-list .rule-name")].some((n) => n.textContent === "Gmail: from shop@fromafilter.example")), 30);
  await injectAxe(page);
  await axeAA(page, "rules-file-done", "light");
  // The other lanes count the rules there are.
  await page.evaluate(() => {
    window.confirm = () => true;
    const row = [...document.querySelectorAll(".rule-list > li")].find((li) => /fromafilter/.test(li.textContent));
    [...row.querySelectorAll("button")].find((b) => /^Delete/.test(b.textContent.trim())).click();
  });
  await until("rules: the new rule is gone", 15000, () =>
    page.evaluate(() => ![...document.querySelectorAll(".rule-list .rule-name")].some((n) => /fromafilter/.test(n.textContent))), 30);
  console.log("filters from Gmail (choose, preview, added)");
}

async function contactsSurfaces(page, cdp) {
  const ids = await contactsFixture(page);

  // ---- the list ------------------------------------------------------------
  await openContactsList(page);
  await injectAxe(page);
  await axeAA(page, "contacts-list", "light");
  const search = await axCDP(cdp, ".contacts-search");
  if (!search || search.name !== "Search contacts") throw new Fail(30, "CONTACTS the list's search is not named by its label: " + JSON.stringify(search));
  const group = await axCDP(cdp, ".contacts-filters");
  if (!group || group.role !== "group" || group.name !== "Show") throw new Fail(30, "CONTACTS the filters are not a named group: " + JSON.stringify(group));
  const chips = async () => {
    const n = await page.evaluate(() => {
      const bs = [...document.querySelectorAll(".contacts-filters button")];
      bs.forEach((b, i) => (b.id = "a11y-contacts-chip-" + i));
      return bs.length;
    });
    const out = [];
    for (let i = 0; i < n; i++) {
      const ax = await axCDP(cdp, "#a11y-contacts-chip-" + i);
      out.push({ name: ax && ax.name, pressed: ax && ax.props ? ax.props["pressed"] : undefined });
    }
    return out;
  };
  const before = await chips();
  const pressedOk = (cs) =>
    cs.length === 4 && cs.every((c) => c.pressed === "true" || c.pressed === "false" || c.pressed === true || c.pressed === false) &&
    cs.filter((c) => c.pressed === "true" || c.pressed === true).length === 1;
  if (!pressedOk(before) || before[0].name !== "All saved") throw new Fail(30, "CONTACTS the filter chips do not expose one pressed toggle: " + JSON.stringify(before));
  // Blocked senders, by keyboard: the URL changes and the theatre (never saved) is listed.
  await page.focus("#a11y-contacts-chip-3");
  await page.keyboard.press("Enter");
  await until("contacts: Blocked senders lists the theatre", 15000, () =>
    page.evaluate(() => location.hash === "#/contacts?filter=blocked" &&
      [...document.querySelectorAll(".contacts-row-name")].some((n) => n.textContent === "The Grand Theatre")), 30);
  const blocked = await chips();
  if (!(blocked[3].pressed === "true" || blocked[3].pressed === true)) throw new Fail(30, "CONTACTS Blocked senders is not the pressed chip: " + JSON.stringify(blocked));
  await injectAxe(page);
  await axeAA(page, "contacts-list-blocked", "light");
  await control("contacts-chip-pressed", async () => {
    await page.evaluate(() => document.querySelectorAll(".contacts-filters button").forEach((b) => b.removeAttribute("aria-pressed")));
    return !pressedOk(await chips());
  });

  await contactFileSurfaces(page);

  // ---- a contact's page -----------------------------------------------------
  await openContactPage(page, ids.ada);
  await injectAxe(page);
  await axeAA(page, "contacts-page", "light");
  const notes = async () => axCDP(cdp, "textarea.contact-notes");
  const n1 = await notes();
  if (!n1 || n1.name !== "Notes" || !/of 4,000 characters/.test(n1.description || "")) {
    throw new Fail(30, "CONTACTS the notes field is not named and described by its count: " + JSON.stringify(n1));
  }
  const vip = await axCDP(cdp, "button.contact-vip");
  if (!vip || vip.name !== "VIP" || !(vip.props["pressed"] === "false" || vip.props["pressed"] === false)) {
    throw new Fail(30, "CONTACTS VIP is not a toggle exposing its state: " + JSON.stringify(vip));
  }
  const actions = await axCDP(cdp, ".contact-actions");
  if (!actions || actions.role !== "group" || !/Ada/.test(actions.name || "")) throw new Fail(30, "CONTACTS the page's actions are not a group named by the contact: " + JSON.stringify(actions));
  await control("contacts-notes-described", async () => {
    await page.evaluate(() => document.querySelector("textarea.contact-notes").removeAttribute("aria-describedby"));
    const n = await notes();
    return !(n && /of 4,000 characters/.test(n.description || ""));
  });

  // ---- the merge dialog -----------------------------------------------------
  await openMergeDialog(page, ids.ada);
  await injectAxe(page);
  await axeAA(page, "contacts-merge", "light");
  const dlg = await axCDP(cdp, '.contact-merge[role="dialog"]');
  if (!dlg || dlg.role !== "dialog" || !/^Merge with /.test(dlg.name || "") || dlg.props["modal"] !== true) {
    throw new Fail(30, "CONTACTS the merge dialog is not a named modal dialog: " + JSON.stringify(dlg));
  }
  const focusInSearch = await page.evaluate(() => document.activeElement && document.activeElement.matches('.contact-merge input[role="combobox"]'));
  if (!focusInSearch) throw new Fail(30, "CONTACTS focus did not move into the merge search");
  const combo = await axCDP(cdp, '.contact-merge input[role="combobox"]');
  if (!combo || combo.role !== "combobox" || combo.name !== "Find a contact or an address") {
    throw new Fail(30, "CONTACTS the merge search is not a combobox named by its label: " + JSON.stringify(combo));
  }
  await chooseTheatreInMerge(page);
  await page.keyboard.press("ArrowDown");
  const activeOk = () =>
    page.evaluate(() => {
      const input = document.querySelector('.contact-merge input[role="combobox"]');
      const id = input.getAttribute("aria-activedescendant");
      const opt = id ? document.getElementById(id) : null;
      return !!opt && opt.getAttribute("role") === "option" && opt.getAttribute("aria-selected") === "true" &&
        input.getAttribute("aria-expanded") === "true";
    });
  if (!(await activeOk())) throw new Fail(30, "CONTACTS the merge search does not name its active option");
  await page.keyboard.press("Enter");
  await until("contacts: Enter chose the theatre and the preview says the block carries over", 10000, () =>
    page.evaluate(() => /carries over/.test(((document.querySelector(".contact-merge-block") || {}).textContent) || "")), 30);
  await injectAxe(page);
  await axeAA(page, "contacts-merge-preview", "light");
  const trap = await dialogTrapProblems(page, '.contact-merge[role="dialog"]');
  if (trap.count < 3 || trap.escapes.length) throw new Fail(30, "CONTACTS focus left the merge dialog: " + JSON.stringify(trap));
  await control("contacts-merge-activedescendant", async () => {
    await page.evaluate(() => document.querySelector('.contact-merge input[role="combobox"]').removeAttribute("aria-activedescendant"));
    return !(await activeOk());
  });
  await page.keyboard.press("Escape");
  await until("contacts: Escape closed the merge dialog, back on Merge with…", 10000, () =>
    page.evaluate(() => !document.querySelector('.contact-merge[role="dialog"]') &&
      document.activeElement && document.activeElement.getAttribute("data-a11y-opener") === "merge" &&
      location.hash.indexOf("#/contacts/") === 0), 30);

  tally.contacts = 1;
  console.log(
    "contacts          list (search named, 4 filter toggles, Blocked senders by keyboard), a file (choose, preview, added), page (notes named+described, VIP toggle), " +
      "merge dialog (named modal, combobox with active option, keyboard choice, trap over " + trap.count + " controls, Escape back to its opener); 3 controls tripped",
  );
  return ids;
}

/**
 * THE TAB PANEL IS NAMED BY ITS TAB (#151). axe has no rule that a `tabpanel`
 * has a name (it is not in WCAG's text and axe's rule set leaves it out), so this
 * lane asserts it itself, the way it does for the follow-up groups: the panel's
 * computed role and name are read from Chromium's accessibility tree, the name
 * must be the selected tab's, and every tab must control the panel that exists.
 * The in-run negative control strips the label and requires this to go red.
 */
async function tabPanelProblems(page, cdp) {
  const facts = await page.evaluate(() => {
    const sel = document.querySelector('.desk-tabs [role="tab"][aria-selected="true"]');
    const tabs = [...document.querySelectorAll('.desk-tabs [role="tab"]')];
    return {
      selected: sel ? sel.getAttribute("aria-label") : null,
      panel: !!document.querySelector('#desk-panel[role="tabpanel"]'),
      controls: tabs.every((t) => t.getAttribute("aria-controls") === "desk-panel"),
      count: tabs.length,
    };
  });
  const bad = [];
  if (!facts.panel) bad.push("no #desk-panel with role=tabpanel");
  if (!facts.controls) bad.push("a tab's aria-controls does not name #desk-panel");
  if (facts.count < 2) bad.push("only " + facts.count + " tab(s)");
  const ax = await axCDP(cdp, "#desk-panel");
  if (!ax || ax.role !== "tabpanel" || !ax.name || (facts.selected && ax.name !== facts.selected)) {
    bad.push("the panel is role=" + (ax && ax.role) + " name=" + JSON.stringify(ax && ax.name) + ", want a tabpanel named " + JSON.stringify(facts.selected));
  }
  return bad;
}

/**
 * `j` and `k` move across THE LINE inside a tab (#151): the drawer's rows are in
 * the same grid as the mail above it, so the cursor walks into them. Starts on
 * the last row above the line (reached with Home and the arrows, which open
 * nothing) and reports where it went.
 */
async function crossTheLineByKeyboard(page, cdp, tabName) {
  const lineIndex = await page.evaluate(() => Number(document.querySelector("#desk-grid li.desk-item-line").getAttribute("aria-rowindex")));
  const above = await page.evaluate(
    (at) => [...document.querySelectorAll("#desk-grid li.desk-item-row")].filter((li) => Number(li.getAttribute("aria-rowindex")) < at).length,
    lineIndex,
  );
  await page.evaluate(() => document.querySelector("#desk-grid").focus());
  await page.keyboard.press("Home");
  for (let i = 0; i < above - 1; i += 1) await page.keyboard.press("ArrowDown");
  const from = await until("cross: the cursor is on the last row above the line", 10000, async () => {
    const r = await readActiveRow(page, cdp);
    return !r.err && r.rowindex < lineIndex ? r : false;
  }, 9);
  await page.keyboard.press("j");
  const into = await until("cross: j moved the cursor below the line", 10000, async () => {
    const r = await readActiveRow(page, cdp);
    return !r.err && r.rowindex > lineIndex ? r : false;
  }, 9);
  await page.keyboard.press("k");
  const back = await until("cross: k moved the cursor back above the line", 10000, async () => {
    const r = await readActiveRow(page, cdp);
    return !r.err && r.rowindex < lineIndex ? r : false;
  }, 9);
  return tabName + ":" + from.rowindex + "->" + into.rowindex + "->" + back.rowindex + " (line at " + lineIndex + ")";
}

async function announcementScript(page, cdp) {
  console.log("--- the announcement script (light theme; this is about the tree, not colour)");

  // ---- 1. open ------------------------------------------------------------
  await gotoHash(page, "#/inbox/all");
  await waitForDesk(page);
  // The skip link's target, then the grid — the two tab stops a keyboard user
  // actually crosses to get here.
  await page.evaluate(() => {
    document.getElementById("messages") && document.getElementById("messages").focus();
    const g = document.querySelector("#desk-grid");
    g && g.focus();
  });
  await until("the grid has focus", 10000, () =>
    page.evaluate(() => document.activeElement && document.activeElement.id === "desk-grid"),
  );
  let row = await until("open: the grid names a current row", 30000, async () => {
    const r = await readActiveRow(page, cdp);
    return r.err ? false : r;
  }, 9);
  let live = await liveText(page);
  const match = nameIsAFixtureRow(row.name);
  if (!match) {
    throw new Fail(
      7,
      'NONAME open: the current row is called "' +
        row.name +
        '", which is not <(Unread, )sender, subject, …> for any message this fixture delivered',
    );
  }
  if (row.role !== "row") throw new Fail(7, "NONAME open: the current row's role is " + row.role);
  if (live.indexOf("to review") < 0 || live.indexOf("in drawers") < 0) {
    throw new Fail(
      8,
      'NOLIVE open: the header sentence is "' + live + '" — no "to review"/"in drawers"',
    );
  }
  const liveOk = await checkLiveRegion(cdp, page);
  if (!liveOk.ok) throw new Fail(8, "NOLIVE open: " + liveOk.detail);
  announce("open", row, live);
  console.log(
    "announce open     rowindex=" +
      row.rowindex +
      "/" +
      row.rowcount +
      " selected=" +
      String(row.selected) +
      " aria-current=" +
      String(row.current) +
      " grid_labelled_by=" +
      String(row.gridLabelledBy),
  );

  // ---- 2. ArrowDown -------------------------------------------------------
  const beforeId = row.id;
  const beforeIndex = row.rowindex;
  await page.keyboard.press("ArrowDown");
  row = await until("move: the current row changed", 15000, async () => {
    const r = await readActiveRow(page, cdp);
    return r.err || r.id === beforeId ? false : r;
  }, 9);
  if (!(row.rowindex > beforeIndex)) {
    throw new Fail(
      9,
      "NOACTIVE move: aria-rowindex went " + beforeIndex + " -> " + row.rowindex,
    );
  }
  if (!nameIsAFixtureRow(row.name)) {
    throw new Fail(7, 'NONAME move: the next row is called "' + row.name + '"');
  }
  announce("move", row, await liveText(page));
  console.log("announce move     rowindex=" + beforeIndex + " -> " + row.rowindex);

  // ---- 3. archive, then reach the toast with `g u` -------------------------
  const archivedRowName = row.name;
  await page.keyboard.press("e");
  // ⚠ THE FAILURE MESSAGE READS THE TOAST IT DID GET. Without that this step
  // reported "still false after 20000ms" while the client was displaying "This
  // account has no Archive folder, so there is nothing to archive into" — the
  // whole answer, on screen, thrown away by the assertion that was waiting for a
  // different sentence.
  const toast = await untilToast(page, "archive: the toast says what happened", "Archived");
  const afterArchive = await readActiveRow(page, cdp);
  if (afterArchive.err) throw new Fail(9, "NOACTIVE archive: " + afterArchive.err);
  if (afterArchive.name === archivedRowName) {
    throw new Fail(
      11,
      "NOSTEP archive: the cursor is still on the row that was archived (" +
        archivedRowName +
        ")",
    );
  }
  announce("archive", afterArchive, toast);
  // `g u` — increment A's route to the toast. Focus, not a second undo.
  await page.keyboard.press("g");
  await page.keyboard.press("u");
  const undoBtn = await until("archive: `g u` reached the Undo button", 10000, async () => {
    const isUndo = await page.evaluate(() => {
      const a = document.activeElement;
      return !!a && a.classList.contains("toast-undo-action");
    });
    if (!isUndo) return false;
    return axCDP(cdp, ".toast-undo .toast-undo-action");
  });
  if (!undoBtn || undoBtn.name !== "Undo") {
    throw new Fail(
      7,
      "NONAME archive: the focused control is named " +
        JSON.stringify(undoBtn && undoBtn.name) +
        ", want \"Undo\"",
    );
  }
  announce("archive+g u", undoBtn, toast);
  // THE COUNTDOWN PAUSES WHILE IT IS FOCUSED. Read the timer's own accessible
  // name (which is where the number is spelled out), wait, read it again.
  const timerBefore = await axCDP(cdp, ".toast-undo .toast-countdown");
  await sleep(2200);
  const timerAfter = await axCDP(cdp, ".toast-undo .toast-countdown");
  if (!timerBefore || timerBefore.role !== "timer") {
    throw new Fail(
      11,
      "NOSTEP archive: the countdown's role is " +
        JSON.stringify(timerBefore && timerBefore.role) +
        ', want "timer" (an implicit aria-live=off is the whole point)',
    );
  }
  if (!timerAfter || timerAfter.name !== timerBefore.name) {
    throw new Fail(
      11,
      "NOSTEP archive: the focused countdown moved from " +
        JSON.stringify(timerBefore.name) +
        " to " +
        JSON.stringify(timerAfter && timerAfter.name) +
        " — the pause is not holding, so the offer expires under a reader",
    );
  }
  console.log(
    'announce archive+timer role=timer name="' +
      timerBefore.name +
      '" held_for_ms=2200 (paused while focused)',
  );
  // Escape dismisses the toast; focus must not be dropped on the floor.
  await page.keyboard.press("Escape");
  await until("archive: the toast went away", 10000, () =>
    page.evaluate(() => document.querySelectorAll("div.toasts .toast-undo").length === 0),
  );
  const afterEscape = await page.evaluate(() => {
    const a = document.activeElement;
    return { tag: a ? a.tagName.toLowerCase() : null, id: a ? a.id : null };
  });
  if (afterEscape.id !== "desk-grid") {
    throw new Fail(
      11,
      "NOSTEP archive: Escape out of the toast left focus on <" +
        afterEscape.tag +
        "> (id=" +
        JSON.stringify(afterEscape.id) +
        "), not on the grid — a reader loses their place entirely",
    );
  }
  console.log("announce archive+escape focus_returned_to=#desk-grid");

  // ---- 4. flag ------------------------------------------------------------
  const trayBefore = trayCountOf(await liveText(page));
  row = await until("flag: a current row to act on", 15000, async () => {
    const r = await readActiveRow(page, cdp);
    return r.err ? false : r;
  }, 9);
  // Since #685, archiving leaves the cursor on the NEXT message rather than on
  // the top row, and in this fixture the next one is already in the tray, so `s`
  // would take it OUT. Step down to the first row that is not in the tray, so the
  // step tests what it claims: flagging puts a message in the tray. Bounded, and
  // a fixture with no such row fails loudly instead of testing the wrong thing.
  for (let i = 0; row.name && row.name.indexOf("Starred") >= 0; i++) {
    if (i >= 10) {
      throw new Fail(9, "NOSTEP flag: no row within 10 steps of the cursor is outside the tray (last: " + JSON.stringify(row.name) + ")");
    }
    const was = row.id;
    await page.keyboard.press("ArrowDown");
    row = await until("flag: the cursor moved to the next row", 5000, async () => {
      const r = await readActiveRow(page, cdp);
      return !r.err && r.id !== was ? r : false;
    }, 9);
  }
  console.log("announce flag     target " + JSON.stringify(row.name).slice(0, 80));
  // `s`, not `f`: on the desk `f` is Forward since #624 (it was bound twice,
  // tray toggle first, so Forward never ran). Pressing `f` here now opens a
  // composer, and the row never gains "In the tray".
  await page.keyboard.press("s");
  const flagged = await until("flag: the row's name gained \"In the tray\"", 20000, async () => {
    const r = await readActiveRow(page, cdp);
    return !r.err && r.name && r.name.indexOf("Starred") >= 0 ? r : false;
  }, 7);
  // The COUNT is a server measurement, so it moves on the next desk refresh
  // rather than on the keystroke. Waited for, and the wait is reported.
  const flagStarted = Date.now();
  const trayAfter = await until(
    "flag: the header sentence's tray count rose",
    45000,
    async () => {
      const n = trayCountOf(await liveText(page));
      return n !== null && trayBefore !== null && n > trayBefore ? n : false;
    },
  );
  announce("flag", flagged, await liveText(page));
  console.log(
    "announce flag     in_tray " +
      trayBefore +
      " -> " +
      trayAfter +
      " after " +
      (Date.now() - flagStarted) +
      "ms",
  );

  // ---- 5. cross the line --------------------------------------------------
  const drawersBefore = drawerCountOf(await liveText(page));
  const crossingId = flagged.id;
  await page.keyboard.down("Shift");
  await page.keyboard.press("ArrowDown");
  await page.keyboard.up("Shift");
  const crossStarted = Date.now();
  const drawersAfter = await until(
    'cross: the header sentence\'s "in drawers" rose',
    45000,
    async () => {
      const n = drawerCountOf(await liveText(page));
      return n !== null && drawersBefore !== null && n > drawersBefore ? n : false;
    },
  );
  const afterCross = await until("cross: the row left the surface", 45000, async () => {
    const r = await readActiveRow(page, cdp);
    return !r.err && r.id !== crossingId ? r : false;
  }, 9);
  announce("cross-the-line", afterCross, await liveText(page));
  console.log(
    "announce cross    in_drawers " +
      drawersBefore +
      " -> " +
      drawersAfter +
      " after " +
      (Date.now() - crossStarted) +
      "ms",
  );

  // ---- 6. the line --------------------------------------------------------
  // Since v1.105 beta 2 the line sits BETWEEN the mail and the drawer, not at the
  // end of the list, so "scrolled to the bottom" no longer brings it into view —
  // it is the LAST ROW (the drawer's) that proves the window follows the scroll,
  // and the pane is scrolled back to the top afterwards to reach the line.
  //
  // ⚠ AT A SHORT VIEWPORT, SO THIS SCROLL IS LOAD-BEARING (#673). At 1100px the
  // whole list fits in the first window and the scroll below moved nothing, which
  // is why #666 (a window that never followed scroll) was invisible to this lane:
  // the line was drawn without any scrolling having to be seen. Here the window
  // (the visible rows plus six of overscan) is smaller than the list, so the line
  // — the LAST item — is in the document only if the list follows the scroll.
  const FULL_VIEWPORT = { width: 1680, height: 1100 };
  await page.setViewport({ width: 1680, height: 360 });
  const drawnRows = () =>
    page.evaluate(() => {
      const g = document.querySelector("#desk-grid");
      const idx = [...document.querySelectorAll("#desk-grid li[role=row]")].map((li) =>
        Number(li.getAttribute("aria-rowindex") || "0"),
      );
      return {
        count: g ? Number(g.getAttribute("aria-rowcount") || "0") : 0,
        max: idx.length ? Math.max(...idx) : 0,
        hasLine: !!document.querySelector("#desk-line-slider"),
      };
    });
  // The window can lag a resize by a frame, so wait for it to be the short one.
  const shortBefore = await until("scroll: the window is shorter than the list", 15000, async () => {
    const d = await drawnRows();
    return d.count > 0 && d.max < d.count ? d : false;
  }).catch(async () => {
    const d = await drawnRows();
    throw new Fail(
      7,
      "NOSCROLL precondition: at a 360px viewport the grid already draws rows up to " +
        d.max +
        " of " +
        d.count +
        " (line present: " +
        d.hasLine +
        "), so scrolling would prove nothing; the fixture needs more rows or the viewport is too tall",
    );
  });
  await page.evaluate(() => {
    const pane = document.querySelector(".desk-pane");
    if (pane) pane.scrollTop = pane.scrollHeight;
  });
  const shortAfter = await until("scroll: rows beyond the first window are drawn", 15000, async () => {
    const d = await drawnRows();
    return d.max > shortBefore.max && d.max === d.count ? d : false;
  }).catch(async () => {
    const d = await drawnRows();
    throw new Fail(
      7,
      "NOFOLLOW scroll: after scrolling to the bottom the grid still draws rows up to " +
        d.max +
        " of " +
        d.count +
        " (was " +
        shortBefore.max +
        "): the list is not following scroll (#666)",
    );
  });
  console.log(
    "scroll            drawn rows up to " +
      shortBefore.max +
      " -> " +
      shortAfter.max +
      " of " +
      shortAfter.count +
      " at a 360px viewport",
  );
  // Back to the top, where the line (mid-list now) is inside the window.
  await page.evaluate(() => {
    const pane = document.querySelector(".desk-pane");
    if (pane) pane.scrollTop = 0;
  });
  await waitForSelectorD(page, "#desk-line-slider", { timeout: 20000 });
  await page.evaluate(() => document.querySelector("#desk-line-slider").focus());
  const sliderBefore = await axSnapshot(page, "#desk-line-slider");
  if (!sliderBefore || sliderBefore.role !== "slider") {
    throw new Fail(
      7,
      "NONAME line: #desk-line-slider has role " +
        JSON.stringify(sliderBefore && sliderBefore.role) +
        ', want "slider"',
    );
  }
  if (!/\d+ to review, \d+ in drawers/.test(String(sliderBefore.valuetext))) {
    throw new Fail(
      7,
      'NONAME line: aria-valuetext is "' +
        sliderBefore.valuetext +
        '", not the split (desk.line.value)',
    );
  }
  console.log(
    'announce line     role=slider name="' +
      sliderBefore.name +
      '" valuenow=' +
      sliderBefore.valuemin +
      ".." +
      sliderBefore.valuemax +
      " now=" +
      (await page.evaluate(() =>
        document.querySelector("#desk-line-slider").getAttribute("aria-valuenow"),
      )) +
      ' valuetext="' +
      sliderBefore.valuetext +
      '"',
  );
  tally.announcements += 1;
  const nowBefore = Number(
    await page.evaluate(() =>
      document.querySelector("#desk-line-slider").getAttribute("aria-valuenow"),
    ),
  );
  await page.keyboard.press("ArrowUp");
  const nowAfter = await until("line: aria-valuenow rose", 15000, async () => {
    const n = Number(
      await page.evaluate(() =>
        document.querySelector("#desk-line-slider").getAttribute("aria-valuenow"),
      ),
    );
    return n > nowBefore ? n : false;
  });
  const pending = await until("line: the value text gained the preview clause", 45000, () =>
    page.evaluate(() => {
      const s = document.querySelector("#desk-line-slider");
      const vt = s ? s.getAttribute("aria-valuetext") : "";
      return /would move/.test(vt) ? vt : false;
    }),
  );
  console.log(
    "announce line+up  valuenow " +
      nowBefore +
      " -> " +
      nowAfter +
      ' valuetext="' +
      pending +
      '"',
  );
  tally.announcements += 1;
  await page.keyboard.press("Escape");
  await until("line: Escape cancelled the pending line", 15000, () =>
    page.evaluate(() => !/would move/.test(
      document.querySelector("#desk-line-slider").getAttribute("aria-valuetext") || "",
    )),
  );

  // At the same short viewport, where the list is taller than the pane: the
  // user scrolls the cursor row out of view, and the list must stay put.
  await scrollAwayFromCursor(page);

  // Back to the fixed viewport the rest of the run (and every axe pass) assumes.
  await page.setViewport(FULL_VIEWPORT);

  // ---- 7. the tabs, the line, and a drawer below it -----------------------
  // The arrow keys move between the tabs and SELECT as they go (automatic
  // activation): from All, ArrowRight is the first area's tab.
  await page.evaluate(() => document.querySelector("#desk-tab-all").focus());
  await page.keyboard.press("ArrowRight");
  const first = await until("tabs: the first area's tab is selected", 20000, () =>
    page.evaluate(() => {
      const sel = document.querySelector('.desk-tabs [role="tab"][aria-selected="true"]');
      const grid = document.querySelector("#desk-grid");
      const panel = document.querySelector("#desk-panel");
      return sel && sel.id !== "desk-tab-all" && !!grid && !!panel &&
        grid.getAttribute("aria-labelledby") === sel.id &&
        panel.getAttribute("aria-labelledby") === sel.id &&
        location.hash.indexOf("#/inbox/" + sel.id.replace("desk-tab-", "")) === 0 &&
        document.activeElement === sel
        ? { id: sel.id }
        : false;
    }),
  );
  const firstTab = await axSnapshot(page, "#" + first.id);
  console.log(
    'announce tabs     role=' + (firstTab && firstTab.role) + ' name="' + (firstTab && firstTab.name) +
      '" selected=' + String(firstTab && firstTab.selected) + " panel_and_grid_labelled_by=" + first.id,
  );
  tally.announcements += 1;
  const panelOk = await tabPanelProblems(page, cdp);
  if (panelOk.length) throw new Fail(7, "NONAME tab panel: " + JSON.stringify(panelOk));
  // The in-run negative control: a tab panel that lost its label must be seen.
  await page.evaluate(() => document.querySelector("#desk-panel").removeAttribute("aria-labelledby"));
  const panelBroken = await tabPanelProblems(page, cdp);
  tally.controlsRun += 1;
  if (panelBroken.length === 0) {
    throw new Fail(10, "CONTROLPASSED tab-panel-name — a tab panel with no name went unseen");
  }
  tally.controlsTripped += 1;
  console.log("control tab-panel-name tripped=yes");

  // The fixture's drawer area: its tab shows its mail, THE LINE, and its drawer
  // below it, all in the one grid.
  await openFixtureDrawerTab(page);
  const shape = await page.evaluate(() => {
    const g = document.querySelector("#desk-grid");
    const items = [...g.querySelectorAll(":scope > li.desk-item")].map((li) => ({
      kind: li.className.replace(/.*desk-item-(\w+).*/, "$1"),
      quiet: li.classList.contains("is-quiet"),
      index: Number(li.getAttribute("aria-rowindex") || "0"),
    }));
    const line = items.find((i) => i.kind === "line");
    const lineLi = g.querySelector("li.desk-item-line");
    return {
      grids: document.querySelectorAll("[role=grid]").length,
      line: lineLi ? lineLi.textContent : null,
      above: items.filter((i) => i.kind === "row" && line && i.index < line.index).length,
      below: items.filter((i) => i.kind === "row" && line && i.index > line.index).length,
      expanders: g.querySelectorAll("[aria-expanded]").length,
      selectedName: ((document.querySelector('.desk-tabs [aria-selected="true"]') || {}).firstChild || {}).textContent,
    };
  });
  if (
    shape.grids !== 1 || !shape.line || shape.line.indexOf("the line") < 0 || shape.line.indexOf("in the drawer") < 0 ||
    shape.below < 1 || shape.expanders !== 0 || shape.selectedName !== FIX.drawerArea.name
  ) {
    throw new Fail(7, "NOSTEP tabs: the " + FIX.drawerArea.name + " tab is not mail / the line / its drawer in one grid: " + JSON.stringify(shape));
  }
  // The keyboard crosses the line inside the tab: with the cursor on the last row
  // above it, `j` lands on the first row below it (and `k` comes back) — on this
  // area's tab where it has mail above the line, and on All, which always does.
  const crossings = [];
  if (shape.above > 0) crossings.push(await crossTheLineByKeyboard(page, cdp, FIX.drawerArea.name));
  await gotoHash(page, "#/inbox/all");
  await waitForDesk(page);
  await until("tabs: All has rows below its line", 30000, () =>
    page.evaluate(() => {
      const line = document.querySelector("#desk-grid li.desk-item-line");
      const at = line ? Number(line.getAttribute("aria-rowindex")) : 0;
      return [...document.querySelectorAll("#desk-grid li.desk-item-row")].some((li) => Number(li.getAttribute("aria-rowindex")) > at);
    }),
  );
  crossings.push(await crossTheLineByKeyboard(page, cdp, "All"));
  announce("tabs-line-drawer", firstTab, await liveText(page));
  console.log("announce crossing  " + crossings.join("; "));
  console.log(
    "announce drawer   tab=" + shape.selectedName + " rows_above_line=" + shape.above + " rows_below_line=" + shape.below +
      ' line="' + String(shape.line).replace(/\s+/g, " ").slice(0, 100) + '"',
  );

  // ---- 8. a fault replaces the header sentence ----------------------------
  await gotoHash(page, "#/inbox/all");
  await waitForDesk(page);
  const okSentence = await liveText(page);
  await page.setOfflineMode(true);
  const offlineStarted = Date.now();
  const offlineSentence = await untilOffline(page);
  const offlineLive = await checkLiveRegion(cdp, page);
  if (!offlineLive.ok) throw new Fail(8, "NOLIVE fault: " + offlineLive.detail);
  const hdr = await axCDP(cdp, "p.desk-header");
  announce("fault-offline", hdr, offlineSentence);
  console.log(
    "announce fault    ax_role=" +
      hdr.role +
      " ax_live=" +
      hdr.props["live"] +
      " after " +
      (Date.now() - offlineStarted) +
      "ms",
  );
  await page.setOfflineMode(false);
  const recovered = await until("fault: the header came back", 45000, async () => {
    // The `online` event already wakes the client (app/state.tsx), and this is
    // the same nudge as above for the same reason.
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    const s = await liveText(page);
    return s.indexOf("Offline") < 0 ? s : false;
  }, 8);
  announce("fault-recovered", await axCDP(cdp, "p.desk-header"), recovered);
  console.log('announce fault    ok_sentence_before="' + okSentence + '"');

  await offlineReadingStep(page);
}

/**
 * THE SERVER UNREACHABLE, as the page sees it: every /jmap and /.well-known
 * request is refused at the network level, while the app shell and its assets
 * still load.
 *
 * ⚠ WHY NOT `setOfflineMode`. This lane serves the app over plain HTTP at a
 * hostname that is not localhost, which is not a secure context: the browser does
 * not register the service worker here, so with the whole network down a reload has
 * no app shell to load and lands on chrome-error. That is the SERVICE WORKER's
 * contract (ADR-016, unchanged), not this feature's. What this feature adds is what
 * the app does when it loads and cannot reach the server, and that is exactly what
 * refusing /jmap reproduces: `client.connect()` fails with a transport error.
 */
async function serverUnreachable(page, on) {
  if (on) {
    const handler = (req) => {
      const p = new URL(req.url()).pathname;
      if (p.startsWith("/jmap") || p.startsWith("/.well-known")) req.abort("internetdisconnected").catch(() => {});
      else req.continue().catch(() => {});
    };
    page.__unreachable = handler;
    await page.setRequestInterception(true);
    page.on("request", handler);
  } else {
    if (page.__unreachable) page.off("request", page.__unreachable);
    page.__unreachable = null;
    await page.setRequestInterception(false);
  }
}

/** What the offline cache holds, by kind, read straight from IndexedDB (null: no database). */
async function offlineCacheKinds(page) {
  return page.evaluate(
    () =>
      new Promise((resolve) => {
        const r = indexedDB.open("mailroom-offline-v1");
        r.onerror = () => resolve(null);
        r.onsuccess = () => {
          const db = r.result;
          try {
            const q = db.transaction("meta").objectStore("meta").getAll();
            q.onsuccess = () => {
              const o = {};
              for (const m of q.result) o[m.kind] = (o[m.kind] || 0) + 1;
              db.close();
              resolve(o);
            };
            q.onerror = () => resolve(null);
          } catch (e) {
            resolve(null);
          }
        };
      }),
  );
}

/**
 * ---- 9. OFFLINE READING (ADR-059, #44) --------------------------------------
 *
 * Load the desk, open a message, go offline, RELOAD, and read it: the banner, the
 * message and the desk's rows all come from this device. Then the NEGATIVE CONTROL,
 * in the same run: with the cache emptied the same offline reload shows nothing, so
 * "the message was visible" cannot be the service worker or a leftover tab. Then
 * back online: the banner goes and the live app returns.
 *
 * ⚠ WHAT IT DOES NOT COVER, and why: the NEW-mail path (mail that arrives and is
 * never opened) is proven in core/offlineMirror.test.ts. The fixture's mail is
 * dated in September and the cache only prefetches mail from the last 14 days, so
 * nothing in this mailbox is "new" to it; asserting prefetch here would assert
 * about an empty set.
 */
async function offlineReadingStep(page) {
  console.log("--- offline reading (ADR-059)");
  const plain = FIX.messages.find((m) => m.subject === "Lunch on Thursday?") || FIX.messages[0];
  const fail = (what) => new Fail(11, "NOSTEP offline: " + what);

  await gotoHash(page, "#/inbox/all");
  await waitForDesk(page);
  const deskRows = await page.evaluate(() => document.querySelectorAll("#desk-grid li.desk-item-row").length);
  if (deskRows < 1) throw fail("the online desk has no rows to compare against");
  await until("offline: the desk snapshot is on disk", 45000, async () => {
    const k = await offlineCacheKinds(page);
    return !!k && (k.snap || 0) >= 2 && (k.desk || 0) >= 1;
  }, 10);

  await gotoHash(page, "#/all?m=" + plain.id);
  await waitForSelectorD(page, "aside.thread-pane", { timeout: 30000 });
  await until("offline: the open message is " + JSON.stringify(plain.subject), 30000, () =>
    page.evaluate((s) => {
      const h = document.querySelector("h1.thread-subject");
      return !!h && h.textContent.indexOf(s) >= 0;
    }, plain.subject),
  );
  await until("offline: the opened message is on disk", 30000, async () => {
    const k = await offlineCacheKinds(page);
    return !!k && (k.msg || 0) >= 1;
  }, 10);
  const paneText = () => page.evaluate(() => (document.querySelector("aside.thread-pane") || {}).innerText || "");
  const onlineLines = (await paneText()).split("\n").map((l) => l.trim()).filter((l) => l.length >= 12);
  if (onlineLines.length < 2) throw fail("the online pane has too little text to compare: " + JSON.stringify(onlineLines));
  const onlineBanner = await page.evaluate(() => !!document.querySelector(".offline-cache-banner"));
  if (onlineBanner) throw fail("the offline banner is showing while online");

  // ---- go offline and reload ----------------------------------------------
  await serverUnreachable(page, true);
  try {
    await settled(page, "offline reload", () => page.reload({ waitUntil: "domcontentloaded", timeout: 60000 }));
  } catch (e) {
    const probe = await page.evaluate(() => ({
      onLine: navigator.onLine,
      sw: !!(navigator.serviceWorker && navigator.serviceWorker.controller),
    })).catch(() => ({ unreadable: true }));
    throw fail("the page did not load offline (" + String(e.message).slice(0, 100) + ") " + JSON.stringify(probe));
  }
  try {
    await until("offline: the banner says the mail is from this device", 45000, () =>
      page.evaluate(() => {
        const b = document.querySelector(".offline-cache-banner");
        return !!b && b.textContent.trim() === "Offline: showing mail saved on this device";
      }),
    );
  } catch (e) {
    // SAY WHAT THE PAGE HAD: a missing banner is one of four different worlds.
    const diag = await page.evaluate(() => ({
      user: window.localStorage.getItem("mailroom.offlineReading.user"),
      wipe: window.localStorage.getItem("mailroom.offlineReading.wipe"),
      enabled: window.localStorage.getItem("mailroom.offlineReading.v1"),
      hash: window.location.hash,
      body: (document.body.innerText || "").replace(/\s+/g, " ").slice(0, 400),
    }));
    diag.kinds = await offlineCacheKinds(page);
    throw fail(String(e.message).slice(0, 80) + " :: " + JSON.stringify(diag) + " :: issues=" + JSON.stringify(recentPageIssues.filter((x) => x.indexOf("ERR_INTERNET_DISCONNECTED") < 0).slice(-12).map((x) => x.slice(0, 600))));
  }
  await waitForSelectorD(page, "aside.thread-pane", { timeout: 30000 });
  await until("offline: the saved message is on screen", 30000, () =>
    page.evaluate((s) => {
      const h = document.querySelector("h1.thread-subject");
      return !!h && h.textContent.indexOf(s) >= 0;
    }, plain.subject),
  );
  const offlineText = await paneText();
  const missing = onlineLines.filter((l) => offlineText.indexOf(l) < 0);
  if (missing.length > Math.floor(onlineLines.length / 2)) {
    throw fail("the offline pane lost the message text: missing " + JSON.stringify(missing.slice(0, 4)));
  }
  if (SHOTS) await page.screenshot({ path: "/tmp/shots/offline-message.png" });
  console.log("offline reload    banner=yes subject=yes lines_kept=" + (onlineLines.length - missing.length) + "/" + onlineLines.length);

  // The desk's first screen, from the cache.
  await gotoHash(page, "#/inbox/all");
  await waitForDesk(page);
  const offlineRows = await page.evaluate(() => document.querySelectorAll("#desk-grid li.desk-item-row").length);
  if (offlineRows < 1) throw fail("the desk shows no saved rows offline");
  if (SHOTS) await page.screenshot({ path: "/tmp/shots/offline-desk.png" });
  console.log("offline desk      rows=" + offlineRows + " (online " + deskRows + ")");

  // ---- NEGATIVE CONTROL: empty the cache, reload offline, and see nothing ---
  await page.evaluate(
    () =>
      new Promise((resolve) => {
        window.localStorage.removeItem("mailroom.offlineReading.user");
        const r = indexedDB.deleteDatabase("mailroom-offline-v1");
        r.onsuccess = r.onerror = r.onblocked = () => resolve(true);
      }),
  );
  await gotoHash(page, "#/all?m=" + plain.id);
  await settled(page, "offline reload (cache emptied)", () => page.reload({ waitUntil: "domcontentloaded", timeout: 60000 }));
  await sleep(4000);
  const control = await page.evaluate((s) => {
    const h = document.querySelector("h1.thread-subject");
    return {
      banner: !!document.querySelector(".offline-cache-banner"),
      subject: !!h && h.textContent.indexOf(s) >= 0,
    };
  }, plain.subject);
  if (control.banner || control.subject) {
    throw new Fail(10, "CONTROLPASSED offline: with the cache emptied the offline reload still showed " + JSON.stringify(control));
  }

  // ---- back online ----------------------------------------------------------
  await serverUnreachable(page, false);
  await gotoHash(page, "#/inbox/all");
  await settled(page, "back online", () => page.reload({ waitUntil: "networkidle2", timeout: 60000 }));
  await waitForDesk(page);
  const stillBanner = await page.evaluate(() => !!document.querySelector(".offline-cache-banner"));
  if (stillBanner) throw fail("the offline banner stayed after the network came back");
  console.log("offline control   emptied cache shows nothing; back online banner=no");
}

/**
 * Wait for the desk to say it is offline, and on exhaustion SAY WHAT THE PAGE
 * COULD STILL SEE.
 *
 * ⚠ THE DEADLINE IS THE CLIENT'S POLL, NOT FIVE SECONDS. core/sync.ts polls every
 * 10s (DEFAULT_POLL_MS) and going offline is only noticed when a round trip fails
 * to happen, so #447's suggested 5s window would be a coin toss on a shared
 * runner. Bounded generously, and the wait is REPORTED on the transcript: a
 * genuinely broken offline sentence still fails, it just takes this long to say
 * so.
 *
 * ⚠ AND THE PROBE IS PART OF THE ASSERTION, not decoration. `page.setOfflineMode`
 * is a claim about the browser, and "the header did not change" is consistent with
 * two completely different worlds: the client ignoring the fault, or the fault
 * never having happened. So on failure this reports `navigator.onLine`, whether a
 * service worker is controlling the document, and what a fetch to /jmap from the
 * page actually did — which is the difference between a client bug and a harness
 * that was never offline.
 */
async function untilOffline(page) {
  const started = Date.now();
  for (;;) {
    // ⚠ WAKE IT THE WAY THE BROWSER DOES, rather than waiting out a timer. With
    // the SSE push channel open the client STOPS POLLING altogether (core/sync.ts
    // `onOpen`: "Push is live: stop polling"), so how quickly a dropped connection
    // becomes a sentence depends on when EventSource notices — measured at ~2s in
    // one run and still nothing after 40s in another, on the same tree. A
    // wall-clock race is not an assertion.
    //
    // `visibilitychange` is the app's OWN immediate-sync path (app/state.tsx
    // `wake`: poll now and drain the queue, rather than waiting out the poll
    // interval), and dispatching it is dispatching the event a real tab switch
    // dispatches — not reaching into the client. `poll()` returns the in-flight
    // promise when one is running, so repeating it is free.
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    const s = await liveText(page);
    if (s.indexOf("Offline") >= 0) return s;
    if (Date.now() - started >= 45000) {
      const probe = await page.evaluate(async () => {
        const out = {
          onLine: navigator.onLine,
          controlledBySW: !!(navigator.serviceWorker && navigator.serviceWorker.controller),
        };
        try {
          const res = await fetch("/jmap/session", { cache: "no-store" });
          out.fetch = "answered " + res.status;
        } catch (e) {
          out.fetch = "threw " + (e && e.message);
        }
        return out;
      });
      throw new Fail(
        8,
        "NOLIVE fault: the header sentence never said Offline after " +
          (Date.now() - started) +
          "ms. It says " +
          JSON.stringify(s) +
          ". The page reports " +
          JSON.stringify(probe) +
          " — if that fetch ANSWERED, the browser was never offline and this is the " +
          "harness, not the client.",
      );
    }
    await sleep(250);
  }
}

/** "12 starred" out of the header sentence, or null. */
function trayCountOf(sentence) {
  const m = /(\d+) starred/.exec(sentence || "");
  return m ? Number(m[1]) : null;
}
/** "37 in drawers" out of the header sentence, or null. */
function drawerCountOf(sentence) {
  const m = /(\d+) in drawers/.exec(sentence || "");
  return m ? Number(m[1]) : null;
}

/**
 * EVERY GLYPH-ONLY BUTTON IS NAMED IN WORDS — the check axe cannot make.
 *
 * ⚠ THIS EXISTS BECAUSE A NEGATIVE CONTROL SAID IT HAD TO. #447's control for the
 * lint half was "strip `aria-label` from a glyph-only button and watch
 * `button-name` go red". It did not go red, and the reason is worth knowing:
 * axe's `button-name` asks whether a button has an accessible name AT ALL, and a
 * button whose text content is "☰" HAS one — the glyph. So on this app, where
 * every icon button prints a real character rather than an SVG, `button-name`
 * cannot see the failure it was supposed to guard: the rail's ☰ losing its label
 * would be announced as "☰" and axe would call the page clean.
 *
 * The accessibility TREE can see it, which is the whole argument for reading the
 * tree as well as running a linter. So the assertion is here instead: for every
 * button whose visible text is one or two non-alphanumeric characters, the
 * COMPUTED NAME must contain a letter. The count is printed, because "0 badly
 * named glyph buttons" out of 0 examined is not a finding.
 */
async function glyphButtonsAreWords(page, cdp) {
  const marked = await page.evaluate(() => {
    const out = [];
    let i = 0;
    for (const b of Array.from(document.querySelectorAll("button"))) {
      b.removeAttribute("data-a11y-glyph");
      const text = (b.textContent || "").trim();
      if (text.length === 0 || text.length > 2 || /[0-9A-Za-z]/.test(text)) continue;
      // ⚠ RENDERED ONLY, and it is not a convenience. A button that is not in the
      // layout is not in the accessibility tree either, so CDP answers with an
      // ignored node and no name — which this check would read as "announced as
      // its glyph". The desk's ☰ is exactly that: `display: none` above the phone
      // breakpoint, perfectly well labeled, and the first version of this check
      // reported it as a defect. What is not announced cannot be misannounced.
      if (b.getClientRects().length === 0) continue;
      if (getComputedStyle(b).visibility === "hidden") continue;
      if (b.closest('[aria-hidden="true"]')) continue;
      b.setAttribute("data-a11y-glyph", String(i));
      out.push({ i, text, cls: String(b.className || "") });
      i += 1;
    }
    return out;
  });
  const bad = [];
  for (const g of marked) {
    const ax = await axCDP(cdp, '[data-a11y-glyph="' + g.i + '"]');
    const name = (ax && ax.name) || "";
    if (!/[A-Za-z]/.test(name)) bad.push({ glyph: g.text, cls: g.cls, name });
  }
  return { examined: marked.length, bad };
}

// ---------------------------------------------------------------------------
// The negative controls
// ---------------------------------------------------------------------------
//
// ⚠ READ THIS BEFORE CHANGING ANY OF THEM. Three assertions about a sandbox once
// passed against a page that could not have loaded at all (#131), and the whole
// reason this lane exists is that a check nobody has watched FAIL is a claim, not
// a control. Each of these breaks ONE mechanism and requires the check that
// covers it to go red. A control that PASSES fails the run.
//
// The page is RELOADED between them so each is isolated: a stripped attribute is
// not undone by the next control's `page.evaluate`.

async function control(name, run) {
  tally.controlsRun += 1;
  const tripped = await run();
  if (!tripped) {
    throw new Fail(
      10,
      "CONTROLPASSED " +
        name +
        " — the check it targets stayed green with the mechanism removed, so that " +
        "check is not evidence about the mechanism",
    );
  }
  tally.controlsTripped += 1;
  console.log("control " + name + " tripped=yes");
}

/**
 * A COLD DESK between controls, so each one is isolated.
 *
 * ⚠ `page.goto(<the url it is already on>)` DOES NOT RELOAD — a navigation that
 * differs only in the fragment is same-document — and this function used to do
 * exactly that. The consequence was measurable: the nameless button control 1a
 * injects survived into control 1b and was counted as a finding by the check
 * control 1b exists to falsify. `load()` sets the hash and then reloads, which is
 * the only form that is a reload whatever the current URL is.
 */
async function reloadDesk(page) {
  await load(page, "#/inbox/all");
  await waitForDesk(page);
}

async function negativeControls(page, cdp) {
  console.log("--- negative controls (each must make its own check go red)");

  // 1a. THE axe AA GATE CAN GO RED ON THIS PAGE -> `button-name`.
  //
  // A button with NO accessible name at all is injected: a glyph inside an
  // `aria-hidden` span, which is the commonest real form of this defect and the
  // one `button-name` is written for. Without this, "violations=0" on fifteen
  // surfaces is consistent with axe having been injected and never having found
  // anything it could report — the #131 shape, in the lint half.
  await reloadDesk(page);
  await injectAxe(page);
  await page.evaluate(() => {
    const b = document.createElement("button");
    b.type = "button";
    b.id = "a11y-control-nameless";
    b.innerHTML = '<span aria-hidden="true">✕</span>';
    document.querySelector("main#messages").appendChild(b);
  });
  await control("axe-button-name", async () => {
    const n = await page.evaluate(
      (shared, tags) =>
        window.axe
          .run(document, Object.assign({}, shared, { runOnly: { type: "tag", values: tags } }))
          .then((r) => {
            const v = r.violations.find((x) => x.id === "button-name");
            return v ? v.nodes.length : 0;
          }),
      AXE_SHARED,
      AA_TAGS,
    );
    console.log("control axe-button-name axe_button_name_violations=" + n);
    return n >= 1;
  });

  // 1b. A GLYPH-ONLY BUTTON LOSES ITS LABEL -> `glyphButtonsAreWords`.
  //
  // ⚠ AND THIS IS THE CONTROL THAT CHANGED THE LANE. #447 asked for exactly this
  // strip and expected axe to catch it; it does not, because the glyph itself is
  // an accessible name as far as `button-name` is concerned (see
  // glyphButtonsAreWords). Measured, not assumed: the first run of this control
  // stripped `aria-label="Mailboxes"` off the rail's ☰ and axe reported
  // `button_name_violations=0`. So the positive check moved to the accessibility
  // tree, and this control now targets THAT.
  await reloadDesk(page);
  const before = await glyphButtonsAreWords(page, cdp);
  if (before.examined === 0) {
    throw new Fail(
      10,
      "CONTROLPASSED glyph-name — no glyph-only buttons on the desk to examine, so " +
        "the positive check above proved nothing",
    );
  }
  if (before.bad.length > 0) {
    throw new Fail(
      7,
      "NONAME " +
        before.bad.length +
        " of " +
        before.examined +
        " glyph-only buttons are announced as their glyph: " +
        JSON.stringify(before.bad),
    );
  }
  console.log(
    "check glyph-buttons-are-words examined=" + before.examined + " announced_as_glyph=0",
  );
  // Stripped from a button the CHECK ABOVE ACTUALLY EXAMINED — `data-a11y-glyph`
  // is the mark it just left — rather than from whatever the document happens to
  // match. A control aimed at an element the assertion never looks at proves
  // nothing, and the hidden ☰ is precisely such an element.
  //
  // `:not([title])` matters too: a `title` is an accessible name in its own right,
  // so a button that also had one would not go red, and the control would be
  // telling us the assertion is not load-bearing for that element.
  const stripped = await page.evaluate(() => {
    const glyph = document.querySelector("[data-a11y-glyph][aria-label]:not([title])");
    if (!glyph) return null;
    const label = glyph.getAttribute("aria-label");
    glyph.removeAttribute("aria-label");
    return { label, cls: String(glyph.className || ""), text: (glyph.textContent || "").trim() };
  });
  if (!stripped) {
    throw new Fail(
      10,
      "CONTROLPASSED glyph-name — no glyph-only button[aria-label] without a title " +
        "to strip, so the control could not be run at all",
    );
  }
  console.log(
    'control glyph-name target=".' +
      String(stripped.cls).split(/\s+/).join(".") +
      '" glyph="' +
      stripped.text +
      '" removed_aria_label="' +
      stripped.label +
      '"',
  );
  await control("glyph-name", async () => {
    const after = await glyphButtonsAreWords(page, cdp);
    console.log(
      "control glyph-name examined=" +
        after.examined +
        " announced_as_glyph=" +
        after.bad.length +
        " " +
        JSON.stringify(after.bad.map((b) => b.glyph)),
    );
    return after.bad.length >= 1;
  });

  // 2. THE ONE LIVE REGION STOPS BEING ONE -> the fault step's NOLIVE.
  await reloadDesk(page);
  const killed = await page.evaluate(() => {
    const p = document.querySelector("p.desk-header");
    if (!p) return false;
    p.removeAttribute("aria-live");
    p.removeAttribute("role");
    return !p.hasAttribute("aria-live") && !p.hasAttribute("role");
  });
  if (!killed) throw new Fail(10, "CONTROLPASSED live-region — could not strip p.desk-header");
  await control("live-region", async () => {
    const check = await checkLiveRegion(cdp, page);
    console.log("control live-region check_ok=" + check.ok + " " + check.detail);
    // The control is only meaningful if React has not silently re-asserted the
    // attributes behind us; `role` and `aria-live` are constants in
    // HeaderSentence.tsx, so it does not — and this line is what would say so if
    // that ever changed.
    const back = await page.evaluate(() => {
      const p = document.querySelector("p.desk-header");
      return !!p && (p.hasAttribute("role") || p.hasAttribute("aria-live"));
    });
    if (back) {
      throw new Fail(
        10,
        "CONTROLPASSED live-region — the attributes were re-asserted by the app " +
          "between the strip and the read, so this control observed nothing",
      );
    }
    return check.ok === false;
  });

  // 2b. THE HELD CHIP ANNOUNCES THE WRONG THING -> heldChipCheck (#675).
  //
  // A DEFECT axe CANNOT SEE, on purpose: the group keeps an accessible name,
  // just not one that says what was held or that it was held — so `aria-*`
  // rules all pass. The axe count is printed beside the trip to show it.
  await openTheHeldInlineMessage(page);
  await injectAxe(page);
  await page.evaluate(() => {
    const g = document.querySelector(".attachment-withheld");
    if (g) g.setAttribute("aria-label", "Attachments");
  });
  await control("held-chip-name", async () => {
    const r = await heldChipCheck(page);
    const axeN = await page.evaluate(
      (shared, tags) =>
        window.axe
          .run(document, Object.assign({}, shared, { runOnly: { type: "tag", values: tags } }))
          .then((res) => res.violations.reduce((n, v) => n + v.nodes.length, 0)),
      AXE_SHARED,
      AA_TAGS,
    );
    console.log("control held-chip-name check=" + JSON.stringify(r.why) + " axe_violations=" + axeN);
    return !r.ok;
  });

  // 3. THE GRID STOPS NAMING A CURRENT ROW -> the move step's NOACTIVE.
  //
  // ⚠ THIS CONTROL TARGETS THE READ, NOT THE KEYSTROKE, and the distinction is
  // worth writing down: `aria-activedescendant` is a REACT-RENDERED attribute
  // driven by the cursor, so pressing ArrowDown after stripping it would make
  // React put it straight back. What the move step's assertion actually depends
  // on is `readActiveRow` — read the attribute, resolve the id in the document,
  // read that node's name — and that is what is falsified here.
  await reloadDesk(page);
  const unset = await page.evaluate(() => {
    const g = document.querySelector("#desk-grid");
    if (!g) return false;
    g.removeAttribute("aria-activedescendant");
    return !g.hasAttribute("aria-activedescendant");
  });
  if (!unset) throw new Fail(10, "CONTROLPASSED active-descendant — could not strip #desk-grid");
  await control("active-descendant", async () => {
    const r = await readActiveRow(page, cdp);
    console.log("control active-descendant read=" + JSON.stringify(r.err || r.name));
    return !!r.err;
  });
}

// ---------------------------------------------------------------------------
// MAIL-PROVIDER SIGN-IN (#52, v1.96) — exit 33 OAUTH
// ---------------------------------------------------------------------------
//
// The surfaces a person meets when an account signs in at Google or
// Microsoft: the Connect buttons and their honesty interstitial, an account
// waiting to be reconnected (its Sign-in group, and the banner across the app),
// a Gmail account the server holds with sync off, and the message the
// provider's sign-in comes back with.
//
// ⚠ THE PROVIDERS AND ACCOUNTS ARE A FIXTURE IN THE PAGE, NOT ON THE SERVER.
// This lane's server has no OAuth client configured (there is no provider to
// configure against), so `oauthProviders` is empty and no OAuth account can
// exist. installOAuthFixture wraps the page's fetch, switched on by a
// sessionStorage flag, and adds exactly three things to what the REAL server
// answered: both providers in the accounts capability, an Outlook account in
// needs_reauth and a Gmail account with sync held, to Account/get and
// Account/getHealth. Every other byte is the server's. What this step checks
// is therefore the CLIENT's rendering of those states, which is what the
// accessibility claims are about; the server half is covered by the Go suites.
// Continue (which would leave for the provider) is never pressed.
//
// The return message is real end to end: the page is loaded at
// `/?oauth=denied&provider=google#/settings/accounts`, the app reads the code,
// and the query must be gone from the address bar afterwards.
//
// TWO IN-RUN NEGATIVE CONTROLS: the banner region losing its role must make the
// live-region check go red, and the interstitial losing its name must make the
// named-modal check go red.

const OAUTH_FIXTURE_FLAG = "a11y.oauthFixture";
const OAUTH_FIX = {
  reauthId: "01JB0000000000000000RECN01",
  heldId: "01JB0000000000000000GMAH01",
};

/** Installed once, before the first load; does nothing until the flag is set. */
async function installOAuthFixture(page) {
  await page.evaluateOnNewDocument((flag, fx) => {
    const cap = "urn:mailroom:accounts";
    const status = () => ({
      lastSuccessAt: null, lastAttemptAt: null, lagSeconds: null, lastError: null, lastErrorAt: null, consecutiveFailures: 0,
    });
    const common = { imapPort: 993, writebackEnabled: true, color: null, notifyPush: true, outboundDailyQuota: 300, authKind: "oauth2" };
    const accounts = [
      Object.assign({}, common, {
        id: fx.reauthId, name: "Work (Outlook)", providerProfile: "microsoft", imapHost: "outlook.office365.com",
        smtpHost: "smtp.office365.com", smtpPort: 587, syncEnabled: true,
        authState: "needs_reauth", authProvider: "microsoft", authAddress: "work@example.com",
      }),
      Object.assign({}, common, {
        id: fx.heldId, name: "Family Gmail", providerProfile: "gmail", imapHost: "imap.gmail.com",
        smtpHost: "smtp.gmail.com", smtpPort: 465, syncEnabled: false,
        authState: "active", authProvider: "google", authAddress: "family@example.com",
      }),
    ];
    const health = [
      {
        id: fx.reauthId, name: "Work (Outlook)", syncStatus: status(), deliveryFailures: { count: 0, recent: [] },
        // STUCK CHANGES (#216): two changes that gave up, one ten weeks ago, so the panel's
        // per-change Retry and Dismiss, Retry all and Dismiss all are all on the page.
        deadLetters: {
          count: 2,
          reasons: ["gave up after 5 attempts: NO [UNAVAILABLE] Temporary failure, please retry", "gave up after 5 attempts: connection reset"],
          items: [
            { id: "01JB0000000000000000STCK02", op: "+flag", reason: "gave up after 5 attempts: connection reset", failedAt: new Date(Date.now() - 2 * 86400000).toISOString(), attempts: 5 },
            { id: "01JB0000000000000000STCK01", op: "move", reason: "gave up after 5 attempts: NO [UNAVAILABLE] Temporary failure, please retry", failedAt: new Date(Date.now() - 70 * 86400000).toISOString(), attempts: 5 },
          ],
        }, sendQuota: { sent: 0, limit: 300 }, writeback: { enabled: true, suppressedIntents: 0 },
        auth: { kind: "oauth2", provider: "microsoft", state: "needs_reauth", reason: "invalid_grant", stateChangedAt: "2026-10-27T08:00:00Z", lastRefreshAt: "2026-10-27T07:00:00Z" },
      },
      {
        id: fx.heldId, name: "Family Gmail", syncStatus: status(), deliveryFailures: { count: 0, recent: [] },
        deadLetters: { count: 0, reasons: [] }, sendQuota: { sent: 0, limit: 500 }, writeback: { enabled: true, suppressedIntents: 0 },
        syncHold: { code: "gmail_sync_pending", message: "Gmail sync arrives in the next update; your account is connected and ready." },
        auth: { kind: "oauth2", provider: "google", state: "active", reason: null, stateChangedAt: "2026-10-27T08:00:00Z", lastRefreshAt: null },
      },
    ];
    const withProviders = (c) => Object.assign({}, c, { oauthProviders: ["google", "microsoft"] });
    const json = (obj, res) => new Response(JSON.stringify(obj), { status: res.status, headers: { "content-type": "application/json" } });
    const orig = window.fetch;
    window.fetch = async function (input, init) {
      const res = await orig.call(this, input, init);
      let on = false;
      try {
        on = window.sessionStorage.getItem(flag) === "1";
      } catch (e) {
        on = false;
      }
      if (!on || !res.ok) return res;
      const url = typeof input === "string" ? input : (input && input.url) || "";
      try {
        if (url.indexOf("/jmap/session") >= 0) {
          const s = await res.clone().json();
          if (s.capabilities && s.capabilities[cap]) s.capabilities[cap] = withProviders(s.capabilities[cap]);
          for (const a of Object.values(s.accounts || {})) {
            if (a.accountCapabilities && a.accountCapabilities[cap]) a.accountCapabilities[cap] = withProviders(a.accountCapabilities[cap]);
          }
          return json(s, res);
        }
        const body = init && typeof init.body === "string" ? init.body : "";
        if (body.indexOf('"Account/get') < 0) return res;
        const j = await res.clone().json();
        for (const r of j.methodResponses || []) {
          const add = r[0] === "Account/get" ? accounts : r[0] === "Account/getHealth" ? health : null;
          if (!add || !r[1] || !Array.isArray(r[1].list)) continue;
          for (const x of add) if (!r[1].list.some((y) => y.id === x.id)) r[1].list.push(x);
        }
        return json(j, res);
      } catch (e) {
        return res;
      }
    };
  }, OAUTH_FIXTURE_FLAG, OAUTH_FIX);
}

async function setOAuthFixture(page, on) {
  await page.evaluate(
    (flag, v) => {
      if (v) window.sessionStorage.setItem(flag, "1");
      else window.sessionStorage.removeItem(flag);
      window.sessionStorage.removeItem("mailroom.reconnectBanner.dismissed");
    },
    OAUTH_FIXTURE_FLAG,
    on,
  );
}

async function openOAuthAccounts(page) {
  await load(page, "#/settings/accounts");
  await until(
    "oauth: the Connect buttons and the reconnect banner are drawn",
    30000,
    () => page.evaluate(() => !!document.querySelector(".setting-oauth-buttons") && !!document.querySelector(".reconnect-banner")),
    33,
    () => page.evaluate(() => (document.querySelector(".settings-page") || document.body).textContent.slice(0, 400)),
  );
}

async function openOAuthDialog(page) {
  await openOAuthAccounts(page);
  await page.evaluate(() => {
    [...document.querySelectorAll(".setting-oauth-buttons button")].find((b) => b.textContent === "Connect Gmail").focus();
  });
  await page.keyboard.press("Enter");
  await waitForSelectorD(page, '.oauth-connect[role="dialog"]', { timeout: 10000 });
}

async function openOAuthAccount(page, id) {
  await load(page, "#/settings/accounts/" + id);
  await until(
    "oauth: the account " + id + " is drawn",
    30000,
    () => page.evaluate(() => [...document.querySelectorAll(".settings-page legend")].some((l) => /Sign-in|State/.test(l.textContent))),
    33,
  );
}

/** Every button in scope is named by (at least) its visible words (WCAG 2.5.3). */
async function oauthButtonNameProblems(page, cdp, scope) {
  const ids = await page.evaluate((s) => {
    // One counter for the page: a per-call counter handed the same id to buttons of two scopes.
    window.__a11yOauthN = window.__a11yOauthN || 0;
    return [...document.querySelectorAll(s + " button")]
      .filter((b) => b.offsetParent !== null)
      .map((b) => {
        if (!b.id) b.id = "a11y-oauth-b-" + window.__a11yOauthN++;
        return { id: b.id, text: (b.textContent || "").trim() };
      });
  }, scope);
  const bad = [];
  for (const b of ids) {
    const ax = await axCDP(cdp, "#" + b.id);
    const name = ((ax && ax.name) || "").trim();
    if (!b.text || name.indexOf(b.text) < 0) bad.push({ id: b.id, text: b.text, name });
  }
  return { count: ids.length, bad };
}

async function oauthBannerProblems(cdp) {
  const live = await axCDP(cdp, ".reconnect-banner-region");
  if (!live || live.role !== "status" || live.props["live"] !== "polite") return ["the reconnect banner is not a polite live region: " + JSON.stringify(live)];
  return [];
}

async function oauthDialogProblems(cdp) {
  const dlg = await axCDP(cdp, '.oauth-connect[role="dialog"]');
  if (!dlg || dlg.role !== "dialog" || dlg.props["modal"] !== true || !dlg.name || dlg.name.indexOf("Connect your Gmail account") < 0) {
    return ["the interstitial is not a modal dialog named by its title: " + JSON.stringify(dlg)];
  }
  return [];
}

async function oauthSurfaces(page, cdp) {
  await setOAuthFixture(page, true);
  const problems = [];
  try {
    for (const theme of [THEMES[0], THEMES[1]]) {
      await chooseTheme(page, theme);
      const light = theme === THEMES[0];

      // ---- the list: Connect buttons, the banner, the status words ---------
      await openOAuthAccounts(page);
      await injectAxe(page);
      await axeAA(page, "settings-accounts-oauth", theme.name);
      if (light) {
        problems.push(...(await oauthBannerProblems(cdp)));
        const facts = await page.evaluate(() => ({
          banner: (document.querySelector(".reconnect-banner") || {}).textContent || "",
          list: (document.querySelector(".setting-account-list") || {}).textContent || "",
        }));
        if (facts.banner.indexOf("Sign in again to keep Work (Outlook) syncing") < 0) problems.push("banner text: " + facts.banner);
        if (facts.list.indexOf("needs reconnecting") < 0) problems.push("the list does not say the account needs reconnecting: " + facts.list);
        const group = await axCDP(cdp, ".setting-oauth-connect");
        if (!group || group.role !== "group" || group.name !== "Connect an account by signing in") problems.push("Connect group: " + JSON.stringify(group));
        const names = await oauthButtonNameProblems(page, cdp, ".setting-oauth-connect");
        if (names.count !== 2 || names.bad.length) problems.push("Connect buttons: " + JSON.stringify(names));
        const bnames = await oauthButtonNameProblems(page, cdp, ".reconnect-banner");
        if (bnames.count !== 2 || bnames.bad.length) problems.push("banner buttons: " + JSON.stringify(bnames));

        // ---- stuck changes (#216): the list, its actions, and that nothing is hidden ----
        const stuck = await page.evaluate(() => {
          const card = [...document.querySelectorAll(".health-card")].find((c) => /Work \(Outlook\)/.test(c.textContent));
          // Marked so the button-name check below counts this card's buttons only:
          // another account's card can show its own stuck change or import failure
          // depending on sync timing, which made a page-wide count read 8, not 6.
          if (card) card.setAttribute("data-a11y-stuck-card", "");
          const items = card ? [...card.querySelectorAll(".health-stuck-item")] : [];
          return {
            found: !!card,
            items: items.length,
            ages: items.map((i) => (i.textContent.match(/Failed ([^(]*)\(/) || [])[1] || ""),
            hidden: card ? card.querySelectorAll("details, [aria-expanded]").length : -1,
            buttons: card ? [...card.querySelectorAll(".health-stuck-actions button")].map((b) => b.textContent) : [],
            warn: card ? /Needs attention/.test(card.textContent) : false,
          };
        });
        if (!stuck.found || stuck.items !== 2) problems.push("stuck changes: expected two listed on the Work (Outlook) card: " + JSON.stringify(stuck));
        else {
          if (!/10 weeks ago/.test(stuck.ages[1] || "")) problems.push("stuck changes: the old change does not say how long ago it failed: " + JSON.stringify(stuck.ages));
          if (stuck.hidden !== 0) problems.push("stuck changes: a disclosure hides part of the card (" + stuck.hidden + ")");
          if (stuck.buttons.join("|") !== "Retry|Dismiss|Retry|Dismiss|Retry all|Dismiss all") problems.push("stuck changes: buttons " + JSON.stringify(stuck.buttons));
          if (!stuck.warn) problems.push("stuck changes: the card does not say Needs attention while changes are stuck");
          const snames = await oauthButtonNameProblems(page, cdp, "[data-a11y-stuck-card] .health-stuck-actions");
          if (snames.count !== 6 || snames.bad.length) problems.push("stuck-change buttons: " + JSON.stringify(snames));
        }
        // At phone width every change and button stays inside the page.
        const phone = { width: 375, height: 800 };
        const wide = page.viewport();
        await page.setViewport(Object.assign({}, wide, phone));
        try {
          const fit = await page.evaluate(() => {
            const bad = [];
            const vw = document.documentElement.clientWidth;
            for (const el of document.querySelectorAll(".health-stuck-item, .health-stuck-actions button")) {
              const r = el.getBoundingClientRect();
              if (r.right > vw + 1 || r.left < -1) bad.push((el.textContent || "").trim().slice(0, 30));
            }
            return { bad, overflow: document.documentElement.scrollWidth - vw };
          });
          if (fit.bad.length || fit.overflow > 1) problems.push("stuck changes at 375px: " + JSON.stringify(fit));
        } finally {
          await page.setViewport(wide);
        }
      }

      // ---- the honesty interstitial -----------------------------------------
      await openOAuthDialog(page);
      await injectAxe(page);
      await axeAA(page, "settings-oauth-connect-dialog", theme.name);
      if (light) {
        problems.push(...(await oauthDialogProblems(cdp)));
        const first = await page.evaluate(() => (document.activeElement || {}).textContent);
        if (first !== "Cancel") problems.push("focus did not start on Cancel: " + first);
        const said = await page.evaluate(() => document.querySelector('.oauth-connect[role="dialog"]').textContent);
        for (const want of ["read, send, organize and delete", "Whoever runs this Mailroom server", "unverified"]) {
          if (said.indexOf(want) < 0) problems.push("the interstitial does not say " + JSON.stringify(want));
        }
        const trap = await dialogTrapProblems(page, '.oauth-connect[role="dialog"]');
        if (trap.count < 2 || trap.escapes.length) problems.push("focus left the interstitial: " + JSON.stringify(trap));
        await page.keyboard.press("Escape");
        await until("oauth: Escape closed the interstitial", 10000, () => page.evaluate(() => !document.querySelector(".oauth-connect")), 33);
        const back = await page.evaluate(() => (document.activeElement || {}).textContent);
        if (back !== "Connect Gmail") problems.push("Escape did not return focus to Connect Gmail: " + back);
      }

      // ---- an account waiting to be reconnected ------------------------------
      await openOAuthAccount(page, OAUTH_FIX.reauthId);
      await injectAxe(page);
      await axeAA(page, "settings-account-reconnect", theme.name);
      if (light) {
        const f = await page.evaluate(() => {
          const legend = [...document.querySelectorAll(".settings-page legend")].find((l) => l.textContent === "Sign-in");
          const set = legend && legend.closest("fieldset");
          if (set && !set.id) set.id = "a11y-oauth-signin";
          return {
            signIn: !!set,
            text: set ? set.textContent : "",
            password: !!document.querySelector('.settings-page input[type="password"]'),
            credentials: [...document.querySelectorAll(".settings-page button")].some((b) => /Change credentials/.test(b.textContent)),
          };
        });
        if (!f.signIn) problems.push("no Sign-in group on the account waiting to be reconnected");
        if (f.password || f.credentials) problems.push("an OAuth account offers a password or credentials editor");
        for (const want of ["Signs in with Microsoft as work@example.com", "Nothing is lost", "invalid_grant"]) {
          if (f.text.indexOf(want) < 0) problems.push("the Sign-in group does not say " + JSON.stringify(want) + ": " + f.text);
        }
        if (f.signIn) {
          const g = await axCDP(cdp, "#a11y-oauth-signin");
          // Case-insensitively: the legend is drawn in capitals by CSS, and
          // Chromium's computed name follows text-transform.
          if (!g || g.role !== "group" || String(g.name || "").toLowerCase() !== "sign-in") {
            problems.push("Sign-in group name: " + JSON.stringify(g));
          }
          const names = await oauthButtonNameProblems(page, cdp, "#a11y-oauth-signin");
          const labels = await page.evaluate(() => [...document.querySelectorAll("#a11y-oauth-signin button")].map((b) => b.textContent));
          if (names.bad.length || labels.indexOf("Reconnect") < 0 || labels.indexOf("Disconnect…") < 0) {
            problems.push("Sign-in buttons: " + JSON.stringify({ names, labels }));
          }
        }
      }

      // ---- a Gmail account with sync held --------------------------------------
      await openOAuthAccount(page, OAUTH_FIX.heldId);
      await injectAxe(page);
      await axeAA(page, "settings-account-held", theme.name);
      if (light) {
        const f = await page.evaluate(() => ({
          text: (document.querySelector(".settings-page") || {}).textContent || "",
          toggle: [...document.querySelectorAll(".settings-page button")].some((b) => /^(Pause|Resume) sync$/.test(b.textContent)),
        }));
        if (f.text.indexOf("Gmail sync arrives in the next update") < 0) problems.push("the held Gmail account does not show its hold");
        if (f.toggle) problems.push("the held Gmail account offers a sync toggle the server would refuse");
      }
    }

    // ---- the result the provider came back with: real, end to end ---------------
    await chooseTheme(page, THEMES[0]);
    await settled(page, "oauth return", () =>
      page.goto(BASE + "/?oauth=denied&provider=google#/settings/accounts", { waitUntil: "networkidle2", timeout: 60000 }),
    );
    await until("oauth: the result message is shown", 30000, () =>
      page.evaluate(() => /You canceled at Google/.test((document.querySelector(".oauth-result") || {}).textContent || "")),
      33,
    );
    await injectAxe(page);
    await axeAA(page, "oauth-return-message", "light");
    const after = await page.evaluate(() => ({ search: window.location.search, hash: window.location.hash }));
    if (after.search !== "" || after.hash !== "#/settings/accounts") problems.push("the query was not taken off the URL: " + JSON.stringify(after));
    const region = await axCDP(cdp, ".oauth-result-region");
    if (!region || region.role !== "status") problems.push("the result message is not in a status region: " + JSON.stringify(region));
    await page.reload({ waitUntil: "networkidle2", timeout: 60000 });
    await sleep(500);
    const again = await page.evaluate(() => !!document.querySelector(".oauth-result"));
    if (again) problems.push("a reload showed the sign-in result again");

    // ---- the banner stays dismissed for the session -----------------------------
    await openOAuthAccounts(page);
    await page.evaluate(() => {
      [...document.querySelectorAll(".reconnect-banner button")].find((b) => b.textContent === "Dismiss").click();
    });
    await sleep(300);
    await load(page, "#/settings/accounts");
    await sleep(800);
    if (await page.evaluate(() => !!document.querySelector(".reconnect-banner"))) problems.push("the dismissed banner came back in the same session");

    if (problems.length) throw new Fail(33, "OAUTH " + problems.join("\n  "));

    // ---- negative controls --------------------------------------------------------
    await setOAuthFixture(page, true);
    await openOAuthAccounts(page);
    await control("oauth-banner-region", async () => {
      await page.evaluate(() => document.querySelector(".reconnect-banner-region").removeAttribute("role"));
      return (await oauthBannerProblems(cdp)).length > 0;
    });
    await openOAuthDialog(page);
    await control("oauth-dialog-name", async () => {
      await page.evaluate(() => document.querySelector('.oauth-connect[role="dialog"]').removeAttribute("aria-labelledby"));
      return (await oauthDialogProblems(cdp)).length > 0;
    });
  } finally {
    await setOAuthFixture(page, false);
  }
  tally.oauth = 1;
  console.log(
    "oauth             Connect buttons and their interstitial (named modal, focus starts on Cancel, trapped, Escape back to " +
      "the opener), the reconnect banner (polite region, named buttons, dismissed for the session), an account waiting to " +
      "be reconnected (Sign-in group, no server editor), a held Gmail account (its hold, no toggle) and the sign-in result " +
      "(shown once, query cleared); axe AA in light and dark; 2 controls tripped",
  );
}

// ---------------------------------------------------------------------------
// main
// ---------------------------------------------------------------------------

/**
 * NOTHING IS WIDER THAN A PHONE (#798).
 *
 * On iPhone Safari the WHOLE interface panned sideways while a newsletter was
 * open. Two things overflowed. The top bar's search box would not shrink, and it
 * pushed ⟳ and ⚙ past the edge: the document was 422 px wide on a 375 px phone,
 * 498 px with a query in the box. The phone's reading-pane row had six buttons
 * and needed 416 px, and `.thread-pane`'s `overflow-y: auto` makes x `auto` too,
 * so the whole pane scrolled sideways under it. Neither is visible at the 1680 px
 * this lane otherwise runs at. The 360 px step above only measures the search
 * options form.
 *
 * So at 375x667 AND 390x844 (`isMobile`, touch, 3x), on every main view, this
 * step asserts:
 *   * `innerWidth` is the phone's width. Chromium's mobile mode WIDENS the layout
 *     viewport to fit overflowing content (zoom out to fit), so a page that
 *     overflows reports a larger innerWidth. On v1.92.0 that was 389/465, and
 *     the per-element test against it found nothing;
 *   * `document.documentElement.scrollWidth <= innerWidth`;
 *   * no element lies outside the viewport (`right > innerWidth + 1` or
 *     `left < -1`), unless an in-viewport ancestor CLIPS it without scrolling
 *     (an ellipsis, a rounded card);
 *   * no element SCROLLS sideways (`overflow-x` auto/scroll with scrollWidth >
 *     clientWidth), except an element marked data-scroll-x="intentional" that is
 *     focusable and named (#896). That is the reading pane's failure, which a
 *     clip-only test would excuse, since the pane "clipped" its own overflow by
 *     scrolling;
 *   * the reading pane's phone row carries all five actions as named icons,
 *     Reply all included, and More's word is whole (v1.105: Reply all no longer
 *     moves into More on a phone or a narrow window);
 *   * in the reading view the DOCUMENT is what scrolls, the pane is not a
 *     scroller, and the action row and bottom bar stay on screen after
 *     scrolling. Safari collapses its toolbars only on document scroll, the
 *     second half of #798.
 *
 * THE VIEWS: desk, all mail, a search with a query in the box (the screenshot's
 * state), the reading pane with a WIDE NEWSLETTER (the fixture's 640 px ESP
 * table: it must scroll inside its frame, never widen the page) and with a plain
 * message, the same newsletter opened from the search, More opened on the
 * phone's row (its menu must be on screen), compose, and settings.
 *
 * IN-RUN NEGATIVE CONTROLS (#131's rule): before trusting a clean verdict, the
 * probe is run against injected faults and must name each one. A top bar
 * forced to 640 px (the document-level shape), and the phone's reading-pane row
 * forced to 500 px (the scroll-inside-a-pane shape). A probe that cannot see
 * those is not evidence that the views are clean. The two later checks have
 * their own: the newsletter's frame put back at the phone's width unscaled must
 * be named FRAME-SCROLLS, and the search box's clipped buttons put back in
 * flow must leave fewer than 12 characters; the desktop pass forces its row to
 * 900 px and must see the pane scroll.
 *
 * SINCE #801-#803 the step also runs at 320x568 (the row's words may truncate
 * there, by design; nothing may overflow), measures the newsletter FROM INSIDE
 * its frame (scrollWidth against clientWidth: scaled to fit, nothing to
 * scroll), measures the search input's room against a 12-character sample, and
 * repeats the reading views at 1440x900 with a mouse.
 *
 * CHROMIUM ONLY: this lane's browser is the pinned Chromium image. WebKit, which
 * is what iOS Safari is, was measured by hand for #798 and is not gated here.
 */
const PHONE_SIZES = [
  { width: 320, height: 568 },
  { width: 375, height: 667 },
  { width: 390, height: 844 },
];
// The desktop pass (#803): the width at which the default split gave the reading
// pane about 493 px and its eight-button row ran under the pane's edge.
const DESKTOP_SIZE = { width: 1440, height: 900 };
const SEARCH_MIN_CHARS = 12;

/**
 * #801: a newsletter wider than the phone is scaled to fit it, so its frame has
 * nothing to scroll. Measured from INSIDE the frame (puppeteer reaches the
 * opaque-origin frame through CDP): the document's scrollWidth against its
 * clientWidth, and the frame's own box against the phone.
 */
async function newsletterFrameFit(page, phoneWidth) {
  const handle = await page.$("iframe.message-html");
  if (!handle) return ["NO-FRAME the reading pane has no message frame"];
  const frame = await handle.contentFrame();
  const inner = await frame.evaluate(() => ({
    sw: document.documentElement.scrollWidth,
    cw: document.documentElement.clientWidth,
  }));
  const box = await page.evaluate(() => {
    const f = document.querySelector("iframe.message-html");
    const r = f.getBoundingClientRect();
    return { w: Math.round(r.width), scale: f.style.transform || "none", styleW: f.style.width || "auto" };
  });
  const bad = [];
  if (inner.sw > inner.cw + 1) {
    bad.push(
      "FRAME-SCROLLS the newsletter scrolls sideways inside its frame (scrollWidth=" + inner.sw + " > clientWidth=" + inner.cw +
        "; frame box " + box.w + "px, " + box.scale + ", width " + box.styleW + ")",
    );
  }
  if (inner.sw < 500) bad.push("FRAME-NOT-WIDE the fixture's frame is only " + inner.sw + "px wide: this check is not looking at a wide newsletter");
  if (box.w > phoneWidth + 1) bad.push("FRAME-WIDER-THAN-PHONE the frame box is " + box.w + "px on a " + phoneWidth + "px phone");
  return bad;
}

/**
 * #802: room for a query. How many characters of a typical word fit in the
 * input, from the same font the input draws with: the input's content width
 * against a 12-character sample, so the check does not depend on the length of
 * the query the view happens to have typed.
 */
function searchRoom() {
  const i = document.querySelector(".search-input");
  const cs = getComputedStyle(i);
  const c = document.createElement("canvas").getContext("2d");
  c.font = cs.font;
  const inner = i.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
  const sample = "abcdefghijkl";
  let chars = 0;
  while (chars < 40 && c.measureText(sample.repeat(4).slice(0, chars + 1)).width <= inner) chars += 1;
  return { chars, inner: Math.round(inner) };
}

function phoneWidthProbe(limit) {
  // Measured against the PHONE'S width, not innerWidth: in Chromium's mobile
  // mode an overflowing page widens innerWidth, which would hide every offender.
  const iw = limit;
  const path = (el) => {
    const parts = [];
    for (let e = el; e && e.nodeType === 1 && parts.length < 6; e = e.parentElement) {
      let s = e.tagName.toLowerCase();
      if (e.id) s += "#" + e.id;
      const cls = (typeof e.className === "string" ? e.className : "").trim().split(/\s+/).filter(Boolean).slice(0, 2);
      if (cls.length) s += "." + cls.join(".");
      parts.unshift(s);
      if (e.id) break;
    }
    return parts.join(" > ");
  };
  const scrollsX = (el) => {
    const o = getComputedStyle(el).overflowX;
    return (o === "auto" || o === "scroll") && el.scrollWidth > el.clientWidth + 1;
  };
  // #896: a scroller may scroll sideways on purpose (the API-keys setup
  // snippets: a wrapped line would look different from the one you copy). Exempt
  // it from SCROLLS-SIDEWAYS only while it stays usable for the people a mouse
  // does not serve:
  //   * data-scroll-x="intentional" marks the overflow as deliberate, so a
  //     future regression that starts scrolling something else does not inherit
  //     the exemption;
  //   * it must be keyboard-focusable (tabindex >= 0): without a wheel or a
  //     touch swipe, tabbing to the block is the only way a keyboard user gets
  //     to the off-screen text;
  //   * it must be named (aria-labelledby resolving to non-empty text, or a
  //     non-empty aria-label): a screen-reader user must know what the block is
  //     before they reach it.
  // The OUTSIDE check is NOT waived: the box itself must still fit the screen.
  //   * A TABLIST (the desk's tab row and the category tab strip) is a third
  //     shape, below. A TOOLBAR (role="toolbar", the composer's formatting bar,
  //     ADR-051) is the other: it scrolls sideways at a phone's width on purpose, and its
  //     keyboard route is its own items, not a tab stop of the container (which
  //     would be a second stop in front of the roving one). So instead of its own
  //     tabindex it must hold the roving stop (a descendant with tabindex 0), and
  //     it must be named like the rest.
  const intentionalScroller = (el) => {
    if (el.getAttribute("data-scroll-x") !== "intentional") return false;
    const toolbar = el.getAttribute("role") === "toolbar" && !!el.querySelector('[tabindex="0"]');
    // A TABLIST (#151) is the same shape: the desk's tab row scrolls sideways when
    // the areas do not fit, and the way a keyboard user reaches the off-screen tabs
    // is its own tabs (the selected one is the tab stop; the arrows move along), not
    // a second stop on the container. It must hold a reachable tab, and be named.
    const tablist = el.getAttribute("role") === "tablist" && !!el.querySelector('[role="tab"]:not([tabindex="-1"])');
    if (!(el.tabIndex >= 0) && !toolbar && !tablist) return false;
    const labelledby = el.getAttribute("aria-labelledby");
    if (labelledby) {
      const named = labelledby
        .split(/\s+/)
        .filter(Boolean)
        .some((id) => {
          const e = document.getElementById(id);
          return !!e && (e.textContent || "").trim().length > 0;
        });
      if (named) return true;
    }
    return (el.getAttribute("aria-label") || "").trim().length > 0;
  };
  const describe = (el, why) => {
    const r = el.getBoundingClientRect();
    const cs = getComputedStyle(el);
    return (
      why + " " + path(el) + " [" + Math.round(r.left) + ".." + Math.round(r.right) + " w=" + Math.round(r.width) +
      (why === "SCROLLS-SIDEWAYS" ? " scrollWidth=" + el.scrollWidth + " clientWidth=" + el.clientWidth : "") +
      " width:" + cs.width + " min-width:" + cs.minWidth + " flex:" + cs.flex + " white-space:" + cs.whiteSpace + "]"
    );
  };
  const out = new Set();
  const offenders = [];
  for (const el of document.querySelectorAll("body *")) {
    const cs = getComputedStyle(el);
    if (cs.display === "none" || cs.visibility === "hidden") continue;
    // Off-screen until focused, on purpose (left:-9999px). It cannot widen
    // the page: overflow to the LEFT of the origin is not scrollable.
    if (el.classList.contains("skip-link")) continue;
    if (scrollsX(el) && !intentionalScroller(el)) offenders.push(describe(el, "SCROLLS-SIDEWAYS"));
    const r = el.getBoundingClientRect();
    if (r.width === 0 && r.height === 0) continue;
    if (!(r.right > iw + 1 || r.left < -1)) continue;
    let clipped = false;
    for (let a = el.parentElement; a && a !== document.body; a = a.parentElement) {
      if (getComputedStyle(a).overflowX === "visible") continue;
      const ar = a.getBoundingClientRect();
      // An intentional scroller (#896) contains its overflow by design: content
      // past the screen edge inside it is reached by scrolling the block, so it
      // clips like any non-scrolling ancestor. Its own box must still fit.
      if (ar.right <= iw + 1 && ar.left >= -1 && (!scrollsX(a) || intentionalScroller(a))) clipped = true;
      break;
    }
    if (clipped) continue;
    out.add(el);
    if (el.parentElement && out.has(el.parentElement)) continue;
    offenders.push(describe(el, "OUTSIDE"));
  }
  return { iw: window.innerWidth, scrollWidth: document.documentElement.scrollWidth, offenders };
}

/**
 * THE ORIGINAL OF THE FIXTURE NEWSLETTER, waited for and checked (ADR-051 section
 * 8, #456). A reply never alters the original: the EDITOR holds only the user's
 * text (no blockquote, none of the newsletter's words, no table, no picture), and
 * the original is a read-only PREVIEW below it, in the reader's own sandboxed
 * frame, with a Remove the original button.
 */
const QUOTE_HOST = "theatre.example.com";
const NEWSLETTER_WORDS = ["Six productions", "October", "November", "Choose your seats", "Grand Theatre"];
async function waitForQuote(page) {
  await until("the reply's preview of the newsletter is shown below the editor", 30000, () =>
    page.evaluate(() => {
      const f = document.querySelector("section.compose section.compose-original iframe.message-html");
      return !!f && (f.getAttribute("srcdoc") || "").indexOf("Six productions") >= 0;
    }),
  33);
}

/** ASSERTION 1: the editor holds only the user's text. */
async function quoteChecks(page, rootSelector) {
  return page.evaluate((root, words) => {
    const bad = [];
    const el = document.querySelector(root);
    if (!el) return ["no " + root];
    if (el.querySelector("blockquote")) bad.push("the editor holds a blockquote");
    const text = el.textContent;
    for (const w of words) if (text.indexOf(w) >= 0) bad.push("the editor holds the newsletter's words (" + JSON.stringify(w) + ")");
    if (el.querySelector("table")) bad.push("the editor holds a table");
    if (el.querySelector("img:not(.ProseMirror-separator)")) bad.push("the editor holds a picture");
    return bad;
  }, rootSelector, NEWSLETTER_WORDS);
}

/** ASSERTIONS 2 and 3 (the preview and the button). readerSandbox is the sandbox
 * of the READER's frame in this run, or null to skip the comparison. sectionSelector
 * is what is checked: the composer's own preview by default, a planted stand-in in
 * the negative control (the same code path, a different root). */
async function previewChecks(page, readerSandbox, sectionSelector = "section.compose section.compose-original") {
  return page.evaluate((words, readerSb, selector) => {
    const bad = [];
    const sec = document.querySelector(selector);
    if (!sec) return ["there is no preview of the original below the editor"];
    if (sec.closest(".editor-surface")) bad.push("the preview is inside the editor");
    const label = sec.getAttribute("aria-label") || "";
    if (!label.trim()) bad.push("the preview has no label");
    const frames = sec.querySelectorAll("iframe");
    if (frames.length !== 1) bad.push("the preview has " + frames.length + " frames, want exactly one");
    const f = frames[0];
    if (f) {
      if (!f.classList.contains("message-html")) bad.push("the preview frame is not the reader's frame (class message-html)");
      if (!(f.getAttribute("title") || "").trim()) bad.push("the preview frame has no title");
      const sb = f.getAttribute("sandbox");
      if (sb === null) bad.push("the preview frame has no sandbox");
      else if (readerSb !== null && sb !== readerSb) bad.push("the preview's sandbox differs from the reader's: " + JSON.stringify(sb) + " vs " + JSON.stringify(readerSb));
      const doc = f.getAttribute("srcdoc") || "";
      for (const w of words.slice(0, 4)) if (doc.indexOf(w) < 0) bad.push("the newsletter's words are not in the preview (" + JSON.stringify(w) + ")");
      // Remote pictures are parked, as in the reader: none is a live src.
      if (/<img\b[^>]*\ssrc="https?:/i.test(doc)) bad.push("the preview frame has a remote picture that is not parked");
    }
    if (sec.querySelector("input, textarea, [contenteditable='true']")) bad.push("the preview is editable");
    const btn = [...sec.querySelectorAll("button")].find((b) => b.textContent.trim() === "Remove the original");
    if (!btn) bad.push("there is no Remove the original button");
    else {
      const name = (btn.getAttribute("aria-label") || btn.textContent).trim();
      if (name !== btn.textContent.trim()) bad.push("the button's name " + JSON.stringify(name) + " differs from its text");
      if (btn.disabled || btn.tabIndex < 0) bad.push("the button is not keyboard-reachable (disabled or tabindex<0)");
    }
    return bad;
  }, NEWSLETTER_WORDS, readerSandbox, sectionSelector);
}

/**
 * THE EDITOR AND THE ORIGINAL ARE EACH USABLE (#459). The preview once took all of
 * the form's height: the body field shrank to nothing and the two were drawn over
 * each other. The keyboard still reached the editor, so every check here passed,
 * but the text could not be read, and the editor took the clicks meant for the
 * original's buttons. Measured on the drawn page: the editor ends above the
 * original and keeps a usable height, what is under the pointer all over it is the
 * editor, and what is under the pointer on each of the original's buttons is that
 * button.
 */
async function writableChecks(page) {
  return page.evaluate(() => {
    const bad = [];
    const surface = document.querySelector("section.compose .editor-surface");
    const editor = document.querySelector("section.compose .editor");
    const original = document.querySelector("section.compose .compose-original");
    if (!surface || !editor || !original) return ["no editor or no original to measure"];
    surface.scrollIntoView({ block: "center" });
    const e = editor.getBoundingClientRect();
    const o = original.getBoundingClientRect();
    const s = surface.getBoundingClientRect();
    if (e.bottom > o.top + 1) bad.push("the original covers " + Math.round(e.bottom - o.top) + " px of the editor");
    if (s.height < 80) bad.push("the writing area is " + Math.round(s.height) + " px tall");
    for (const fy of [0.1, 0.5, 0.9]) {
      for (const fx of [0.05, 0.5, 0.95]) {
        const at = document.elementFromPoint(s.left + s.width * fx, s.top + s.height * fy);
        if (!at || !surface.contains(at)) {
          bad.push("a click at " + fx + "," + fy + " of the writing area lands on " + (at ? at.tagName.toLowerCase() + "." + at.className : "nothing"));
        }
      }
    }
    const buttons = [...original.querySelectorAll("button")];
    if (!buttons.length) bad.push("the original has no button to measure");
    for (const button of buttons) {
      button.scrollIntoView({ block: "center" });
      const b = button.getBoundingClientRect();
      const at = document.elementFromPoint(b.left + b.width / 2, b.top + b.height / 2);
      if (!at || !button.contains(at)) {
        bad.push("a click on the original's " + JSON.stringify(button.textContent.trim()) + " lands on " + (at ? at.tagName.toLowerCase() + "." + at.className : "nothing"));
      }
    }
    return bad;
  });
}

/** ASSERTION 3, the keyboard half: Tab from the editor reaches the button (within
 * a bounded number of presses), and returns the button's text. */
async function tabToRemoveOriginal(page) {
  await page.focus("section.compose .editor-surface");
  for (let i = 0; i < 80; i += 1) {
    await page.keyboard.press("Tab");
    const at = await page.evaluate(() => {
      const a = document.activeElement;
      return a && a.closest("section.compose-original") ? (a.textContent || "").trim() : "";
    });
    if (at) return at;
  }
  return "";
}

/** MIME, just enough to read a draft's raw bytes: leaf parts with their type,
 * Content-ID, disposition and decoded text (quoted-printable and base64). */
function mimeLeaves(raw) {
  const split = (t) => {
    const m = /\r?\n\r?\n/.exec(t);
    return m ? [t.slice(0, m.index), t.slice(m.index + m[0].length)] : [t, ""];
  };
  const header = (h, name) => {
    const m = new RegExp("^" + name + ":[ \\t]*((?:.*(?:\\r?\\n[ \\t].*)*))", "im").exec(h);
    return m ? m[1].replace(/\r?\n[ \t]+/g, " ").trim() : "";
  };
  const out = [];
  const walk = (t) => {
    const [h, body] = split(t);
    const ct = header(h, "Content-Type") || "text/plain";
    const b = /boundary="?([^";\s]+)"?/i.exec(ct);
    if (/^multipart\//i.test(ct) && b) {
      for (const part of body.split("--" + b[1]).slice(1)) {
        if (/^--/.test(part)) break;
        walk(part.replace(/^\r?\n/, ""));
      }
      return;
    }
    const cte = header(h, "Content-Transfer-Encoding").toLowerCase();
    let text = body;
    if (cte === "quoted-printable") {
      text = body
        .replace(/=\r?\n/g, "")
        .replace(/=([0-9A-F]{2})/gi, (_, x) => String.fromCharCode(parseInt(x, 16)));
      text = Buffer.from(text, "latin1").toString("utf8");
    } else if (cte === "base64") {
      text = Buffer.from(body.replace(/\s+/g, ""), "base64").toString("latin1");
    }
    out.push({
      type: ct.split(";")[0].trim().toLowerCase(),
      cid: header(h, "Content-ID").replace(/[<>]/g, ""),
      disposition: header(h, "Content-Disposition").split(";")[0].trim().toLowerCase(),
      text,
    });
  };
  walk(raw);
  return out;
}

/** ASSERTION 4: what the server stored for the saved reply. `html` is the draft's
 * text/html part, `leaves` its parts. */
function draftChecks(html, leaves, userText) {
  const bad = [];
  const MARK = "data-mailroom-original";
  const marks = html.split(MARK + "=").length - 1;
  if (marks !== 1) bad.push(marks + " original wrappers, want exactly one");
  const mi = html.indexOf("<div " + MARK + "=");
  if (mi < 0) return bad.concat(["no wrapper div"]);
  const before = html.slice(0, mi);
  if (before.indexOf(userText) < 0) bad.push("the user's text is not first (before the wrapper)");
  for (const w of NEWSLETTER_WORDS) if (before.indexOf(w) >= 0) bad.push("the newsletter's words are before the wrapper");
  const wrapper = html.slice(mi);
  const att = /^<div [^>]*>\s*<p>([^<]*(?:<br>[^<]*)*)<\/p>/.exec(wrapper);
  if (!att) bad.push("the attribution paragraph does not follow the wrapper's opening tag");
  else if (!/Grand Theatre|updates@news\.theatre\.example\.com/.test(att[1])) bad.push("the attribution does not name the sender: " + att[1].slice(0, 80));
  const cls = wrapper.split('class="mailroom-original-body"').length - 1;
  if (cls !== 1) bad.push(cls + " containers with class mailroom-original-body, want exactly one");
  const ci = wrapper.indexOf('class="mailroom-original-body"');
  if (ci >= 0 && att && ci < wrapper.indexOf("</p>")) bad.push("the container comes before the attribution");
  const box = ci >= 0 ? wrapper.slice(ci) : "";
  const tables = (box.match(/<table/g) || []).length;
  if (tables < 4) bad.push("the layout tables were not kept (" + tables + " of 4)");
  if ((box.match(/role="presentation"/g) || []).length < 4) bad.push("the tables lost role=presentation");
  if (box.indexOf('src="https://news.theatre.example.com/img/logo-640.png"') < 0) bad.push("the remote logo's src is not the original's address as written");
  if (box.indexOf('src="cid:hero-autumn@news.theatre.example.com"') < 0) bad.push("the hero is not a cid: picture");
  if (!leaves.some((l) => l.cid === "hero-autumn@news.theatre.example.com" && l.disposition === "inline" && l.type === "image/png" && l.text.length > 0)) {
    bad.push("the hero's inline part is not in the message");
  }
  if (box.indexOf('src="https://t.news.theatre.example.com/open/8f3a2c91d7e04b6aa1c3.gif"') < 0) bad.push("the tracking pixel was not kept");
  const styles = [...box.matchAll(/<style>([\s\S]*?)<\/style>/g)];
  if (!styles.length) bad.push("the original's <style> block is gone");
  for (const m of styles) {
    for (const rule of m[1].replace(/\/\*[\s\S]*?\*\//g, "").split("}")) {
      const sel = rule.split("{")[0];
      if (!rule.includes("{")) continue;
      for (const one of sel.split(",")) {
        if (!one.trim().startsWith(".mailroom-original-body")) bad.push("a selector is not scoped: " + JSON.stringify(one.trim()));
      }
    }
  }
  if (/data-mailroom-remote|\/jmap\/proxy\//.test(html)) bad.push("a parked or proxied picture is in the saved HTML");
  return bad;
}

/** Waits until `count` pictures in the composer's editor are DRAWN (a decoded
 * bitmap, a data: currentSrc), and fails if one has a cid: src in the live DOM. */
async function pictureChecks(page, what, count, fail) {
  await until(what + " is drawn", 30000, () => picturesDrawn(page, "section.compose .editor-surface", count), 33);
  const attrs = await page.evaluate(() =>
    Array.from(document.querySelectorAll("section.compose .editor-surface img:not(.ProseMirror-separator)")).map((i) => (i.getAttribute("src") || "").slice(0, 4)),
  );
  if (attrs.some((a) => a === "cid:")) fail(what + ": a cid: src is in the live DOM");
}

/** True when at least `count` pictures under `root` are drawn: a decoded bitmap
 * whose currentSrc is a data: URL, and no picture there is left undrawn. */
function picturesDrawn(page, root, count) {
  return page.evaluate(
    (sel, n) => {
      const imgs = Array.from(document.querySelectorAll(sel + " img:not(.ProseMirror-separator)"));
      return imgs.length >= n && imgs.every((i) => i.naturalWidth > 0 && i.currentSrc.startsWith("data:image/"));
    },
    root,
    count,
  );
}

/**
 * A REPLY TO THE NEWSLETTER, SAVED (ADR-051 section 8, #456), against the real
 * server. What jsdom cannot say: that the server builds the original into the
 * saved draft from its own stored bytes, intact, and that nothing leaves Mailroom.
 *
 *   1. read the READER's frame sandbox on the newsletter, then open the reply with
 *      a CSP listener and a request listener armed before the page loads;
 *   2. the editor holds only the user's text; the preview below it is the reader's
 *      frame, with exactly the reader's sandbox, and has Remove the original, which
 *      Tab reaches and whose name is its text;
 *   3. type one character, and require the first autosave to land: the create
 *      names the original (quoteOf) and carries none of it;
 *   4. read the stored draft back (Email/get, and its raw bytes through the
 *      download route): the user's text, then ONE wrapper with the attribution,
 *      then the container, with the tables, the remote logo as written, the cid
 *      hero and its inline part, the tracking pixel, every selector scoped, and
 *      nothing parked or proxied;
 *   5. Remove the original with the keyboard: the preview goes, and the next save
 *      names nothing and holds no wrapper;
 *   6. discard it and wait for the destroy, so nothing later sees the draft;
 *   7. the checks above can fail: the same functions on planted documents, and a
 *      request to the newsletter's host put into the page, are both seen.
 *
 * Last in the run, because a draft in the newsletter's thread would change what
 * every later surface measures; it is discarded before anything else runs.
 */
async function quotedReplyCarry(page) {
  const fail = (what) => {
    throw new Fail(33, "COMPOSER quote " + what);
  };
  const requested = [];
  const onRequest = (req) => {
    // Only a fetch over the network counts. Any network fetch that leaves
    // Mailroom's own origin counts, not only one to the newsletter's host:
    // compared as parsed origins, never as substrings.
    if (!/^https?:/i.test(req.url())) return;
    let origin = "";
    try {
      origin = new URL(req.url()).origin;
    } catch {
      origin = "unparseable";
    }
    if (origin !== new URL(BASE).origin) requested.push(req.url());
  };
  page.on("request", onRequest);
  await page.evaluateOnNewDocument(() => {
    window.__cspQuote = [];
    document.addEventListener("securitypolicyviolation", (e) => {
      window.__cspQuote.push(e.effectiveDirective + " " + e.blockedURI + " " + e.sourceFile);
    });
  });
  const createWith = (test) =>
    page.waitForResponse(
      (r) => {
        const d = r.request().postData() || "";
        return r.request().method() === "POST" && /"Email\/set"/.test(d) && /"create"/.test(d) && test(d);
      },
      { timeout: 40000 },
    );
  const createOf = (res) => {
    const sent = JSON.parse(res.request().postData() || "{}");
    const call = (sent.methodCalls || []).find((c) => c[0] === "Email/set" && c[1] && c[1].create);
    return call ? Object.values(call[1].create)[0] : null;
  };
  try {
    // The READER's frame, in this same run: the sandbox the preview must equal.
    await load(page, "#/all?m=" + FIX.newsletter.id);
    await waitForSelectorD(page, "iframe.message-html", { timeout: 30000 });
    const readerSandbox = await page.evaluate(() => document.querySelector("iframe.message-html").getAttribute("sandbox"));
    if (!readerSandbox) fail("the reader's frame has no sandbox to compare with");

    await load(page, "#/inbox/all?compose=reply:" + FIX.newsletter.id);
    await waitForSelectorD(page, 'section.compose[role="dialog"]', { timeout: 30000 });
    await waitForEditor(page);
    await waitForQuote(page);
    const bad = [...(await quoteChecks(page, "section.compose .editor-surface")), ...(await previewChecks(page, readerSandbox))];
    if (bad.length) fail("the reply: " + bad.join("; "));
    // The mouse reaches the editor and the original's buttons, on a wide window and
    // on a phone's, and the check sees the old layout when it is put back.
    const viewport = page.viewport();
    for (const size of [{ width: 1280, height: 800 }, { width: 390, height: 844 }]) {
      await page.setViewport({ ...viewport, ...size });
      await sleep(300);
      const covered = await writableChecks(page);
      if (covered.length) fail("the reply at " + size.width + "x" + size.height + ": " + covered.join("; "));
    }
    await control("composer-writable-check", async () => {
      await page.evaluate(() => {
        const st = new CSSStyleSheet();
        st.replaceSync(
          ".compose-form .field.field-grow { flex: 1 1 auto !important; min-height: 0 !important; } " +
            ".compose-original { min-height: 3000px; }",
        );
        window.__sheetsBefore = document.adoptedStyleSheets;
        document.adoptedStyleSheets = [...document.adoptedStyleSheets, st];
      });
      const found = await writableChecks(page);
      await page.evaluate(() => {
        document.adoptedStyleSheets = window.__sheetsBefore;
      });
      console.log("composer writable control: " + found.length + " finding(s): " + found.join("; "));
      return found.some((f) => /the original covers/.test(f)) && found.some((f) => /a click on the original's/.test(f));
    });
    await page.setViewport(viewport);
    console.log("composer original: the editor above it and its own buttons can be clicked, wide and phone");
    // Keyboard: Tab from the editor reaches Remove the original.
    const reached = await tabToRemoveOriginal(page);
    if (reached !== "Remove the original") fail("Tab from the editor did not reach Remove the original (reached " + JSON.stringify(reached) + ")");

    const saved = createWith(() => true);
    // The hero is not in the editor any more, so a click is safe, but go to the end
    // of the document by keyboard all the same.
    await page.focus("section.compose .editor-surface");
    await page.keyboard.down("Control");
    await page.keyboard.press("End");
    await page.keyboard.up("Control");
    await page.keyboard.type("x");
    const res = await saved;
    const created = createOf(res);
    if (!created) fail("the autosave carried no create: " + (res.request().postData() || "").slice(0, 300));
    if (!created.quoteOf || created.quoteOf.emailId !== FIX.newsletter.id || created.quoteOf.kind !== "reply") {
      fail("the create does not name the original: " + JSON.stringify(created.quoteOf));
    }
    const sentHtml = Object.values(created.bodyValues || {}).map((v) => v.value).join("\n");
    if (/data-mailroom|Six productions|<blockquote|<table/.test(sentHtml)) fail("the create carries the original itself: " + sentHtml.slice(0, 200));
    if ((created.attachments || []).length) fail("the create carries attachments the user did not add: " + JSON.stringify(created.attachments));
    const answer = await res.json();
    const set = (answer.methodResponses || []).find((r) => r[0] === "Email/set");
    const made = set && set[1] && set[1].created ? Object.values(set[1].created)[0] : null;
    if (!made || (set[1].notCreated && Object.keys(set[1].notCreated).length)) {
      fail("the server did not accept the reply: " + JSON.stringify(set && set[1] && set[1].notCreated));
    }
    if (made.quoteFallback) fail("the server fell back to plain text for the fixture newsletter");

    // What the server stored: the draft read back over JMAP, and its raw bytes.
    const back = await page.evaluate(async (id) => {
      const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
      const accountId = Object.values(sess.primaryAccounts)[0];
      const r = await fetch(sess.apiUrl, {
        method: "POST",
        credentials: "include",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          using: ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail"],
          methodCalls: [["Email/get", { accountId, ids: [id], properties: ["blobId", "quoteOf"] }, "g"]],
        }),
      });
      const email = (await r.json()).methodResponses[0][1].list[0] || null;
      if (!email) return null;
      const url = sess.downloadUrl
        .replace("{accountId}", encodeURIComponent(accountId))
        .replace("{blobId}", encodeURIComponent(email.blobId))
        .replace("{name}", "draft.eml")
        .replace("{type}", encodeURIComponent("message/rfc822"));
      const raw = await (await fetch(url, { credentials: "include" })).text();
      return { quoteOf: email.quoteOf, raw };
    }, made.id);
    if (!back || !back.raw) fail("the stored draft could not be read back");
    if (!back.quoteOf || back.quoteOf.emailId !== FIX.newsletter.id || back.quoteOf.kind !== "reply") {
      fail("the stored draft does not name its original: " + JSON.stringify(back.quoteOf));
    }
    const leaves = mimeLeaves(back.raw);
    const storedHtml = leaves.filter((l) => l.type === "text/html").map((l) => l.text).join("");
    const draftBad = draftChecks(storedHtml, leaves, "x");
    if (/data-mailroom-remote|\/jmap\/proxy\//.test(back.raw.replace(/X-Mailroom-Quote-Of:[^\r\n]*/i, ""))) draftBad.push("a parked or proxied picture is in the stored message");
    if (draftBad.length) fail("the stored draft: " + draftBad.join("; "));
    console.log("composer original: the stored draft is the assembled message (" + leaves.length + " parts)");

    // A picture the user inserts is shown the same way, and the saved draft still
    // says cid: for it. The file is made in the page (the browser may not share a
    // filesystem with this script): a one-pixel PNG put into the toolbar's own input.
    const savedAgain = page.waitForResponse(
      (r) => r.request().method() === "POST" && /"Email\/set"/.test(r.request().postData() || "") && /img-[^"]*@inline\.mailroom/.test(r.request().postData() || ""),
      { timeout: 30000 },
    );
    await page.evaluate(() => {
      const bin = atob("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==");
      const bytes = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i += 1) bytes[i] = bin.charCodeAt(i);
      const dt = new DataTransfer();
      dt.items.add(new File([bytes], "pixel.png", { type: "image/png" }));
      const input = document.querySelector("section.compose input.editor-image-input");
      input.files = dt.files;
      input.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await pictureChecks(page, "the inserted picture", 1, fail);
    const again = await savedAgain;
    const againHtml = again.request().postData() || "";
    if (/data:image/.test(againHtml)) fail("the saved draft holds a data: URL: " + againHtml.slice(0, 200));
    if (!/cid:img-[^"\\]*@inline\.mailroom/.test(againHtml)) fail("the saved draft lost the inserted picture's cid: " + againHtml.slice(0, 200));
    const csp = await page.evaluate(() => window.__cspQuote.slice());
    if (csp.length) fail("CSP violations: " + JSON.stringify(csp));
    console.log("composer quote csp: no violation, the quoted and the inserted picture are drawn from data: URLs");
    if (requested.length) fail("a request left Mailroom's origin (the quoted newsletter names " + QUOTE_HOST + "): " + requested.join(", "));

    // REMOVE THE ORIGINAL, by keyboard: Tab to it, Enter. The preview goes; the
    // composer keeps what was written and offers nothing to put the original back
    // (removing it is an explicit choice, not a toggle); the next save names no
    // original and holds no wrapper.
    const gone = createWith((d) => !/quoteOf/.test(d));
    const at = await tabToRemoveOriginal(page);
    if (at !== "Remove the original") fail("Tab did not reach Remove the original again (reached " + JSON.stringify(at) + ")");
    await page.keyboard.press("Enter");
    await until("the preview of the original is gone", 10000, () => page.evaluate(() => !document.querySelector("section.compose-original")), 33);
    const after = await page.evaluate(() => ({
      text: (document.querySelector("section.compose .editor-surface") || { textContent: "" }).textContent,
      restore: [...document.querySelectorAll("section.compose button")].map((b) => b.textContent.trim()).filter((t) => /original|undo|restore/i.test(t)),
    }));
    if (after.text.indexOf("x") < 0) fail("removing the original lost what was written: " + JSON.stringify(after.text.slice(0, 80)));
    if (after.restore.length) fail("the composer offers a way back that the design does not have: " + JSON.stringify(after.restore));
    const resGone = await gone;
    const createdGone = createOf(resGone);
    const goneHtml = Object.values((createdGone && createdGone.bodyValues) || {}).map((v) => v.value).join("\n");
    if (!createdGone || createdGone.quoteOf) fail("the save after removal still names the original");
    if (/data-mailroom-original|Six productions/.test(goneHtml)) fail("the save after removal still holds the original: " + goneHtml.slice(0, 200));
    console.log("composer original: removed with the keyboard; the next save names nothing");

    // Discard it, and wait for the destroy itself.
    const destroyed = page.waitForResponse(
      (r) => r.request().method() === "POST" && (r.request().postData() || "").indexOf('"destroy"') >= 0,
      { timeout: 30000 },
    );
    await page.click("section.compose button.compose-discard");
    const d = await destroyed;
    if (!d.ok()) fail("discarding the reply: HTTP " + d.status());
    await until("the composer has closed", 30000, () => page.evaluate(() => !document.querySelector("section.compose")), 33);

    // ---- the checks can fail -------------------------------------------------
    await control("composer-quote-check", async () => {
      // A blockquote holding the newsletter's text, in a stand-in for the editor:
      // assertion 1 must report it (not typed into the live editor, which would
      // save it).
      await page.evaluate(() => {
        const box = document.createElement("div");
        box.id = "__quoteControl";
        const q = document.createElement("blockquote");
        q.appendChild(document.createElement("table"));
        q.appendChild(document.createElement("img"));
        q.appendChild(document.createTextNode("Six productions"));
        box.appendChild(q);
        document.body.appendChild(box);
      });
      const found = await quoteChecks(page, "#__quoteControl");
      await page.evaluate(() => document.getElementById("__quoteControl").remove());
      console.log("composer quote control: " + found.length + " finding(s)");
      return (
        found.some((f) => /holds a blockquote/.test(f)) &&
        found.some((f) => /newsletter's words/.test(f)) &&
        found.some((f) => /holds a table/.test(f)) &&
        found.some((f) => /holds a picture/.test(f))
      );
    });
    await control("composer-preview-check", async () => {
      // The SAME check, aimed at a planted stand-in: a section with no label, frame
      // or button; then one whose frame has a sandbox that is not the reader's, a
      // live remote picture as the frame's FIRST attribute and none of the
      // newsletter's words. Each defect must be named.
      const sel = "#__previewControl";
      await page.evaluate(() => {
        const sec = document.createElement("section");
        sec.className = "compose-original";
        sec.id = "__previewControl";
        document.body.appendChild(sec);
      });
      const empty = await previewChecks(page, "allow-popups", sel);
      await page.evaluate(() => {
        const f = document.createElement("iframe");
        f.className = "message-html";
        f.setAttribute("sandbox", "allow-scripts allow-same-origin");
        f.setAttribute("srcdoc", '<p>nothing</p><img src="https://t.news.theatre.example.com/x.gif">');
        document.getElementById("__previewControl").appendChild(f);
      });
      const wrong = await previewChecks(page, "allow-popups", sel);
      await page.evaluate(() => document.getElementById("__previewControl").remove());
      const want = [
        [empty, /no label/],
        [empty, /0 frames, want exactly one/],
        [empty, /no Remove the original button/],
        [wrong, /no title/],
        [wrong, /sandbox differs/],
        [wrong, /not parked/],
        [wrong, /newsletter's words are not in the preview/],
        [wrong, /no Remove the original button/],
      ];
      const missing = want.filter(([found, re]) => !found.some((f) => re.test(f))).map(([, re]) => String(re));
      console.log("composer preview control: " + empty.length + " + " + wrong.length + " finding(s), missing " + JSON.stringify(missing));
      return missing.length === 0;
    });
    await control("composer-draft-check", async () => {
      // The saved-draft checks on a planted document: logo parked and proxied,
      // selectors unscoped, no container.
      const planted =
        '<p>x</p><div data-mailroom-original="reply"><p>On a day, someone wrote:</p><div class="mailroom-original-body"><table><img data-mailroom-remote-src="/jmap/proxy/a/b/c">' +
        "<style>table{color:red}</style></div></div>";
      const found = draftChecks(planted, [], "x");
      console.log("composer draft control: " + found.length + " finding(s)");
      return (
        found.some((f) => /layout tables were not kept/.test(f)) &&
        found.some((f) => /selector is not scoped/.test(f)) &&
        found.some((f) => /remote logo/.test(f)) &&
        found.some((f) => /parked or proxied/.test(f)) &&
        found.some((f) => /hero/.test(f))
      );
    });
    await control("composer-quote-request-listener", async () => {
      requested.length = 0;
      await page.evaluate(() => {
        const img = document.createElement("img");
        img.src = "https://t.news.theatre.example.com/control.gif";
        document.body.appendChild(img);
      });
      await sleep(1000);
      const heard = requested.length > 0;
      requested.length = 0;
      return heard;
    });
    // The drawn-picture check can fail: a picture with no src, or a cid: one the
    // browser refuses, is not "drawn".
    await control("composer-picture-drawn-check", async () => {
      await page.evaluate(() => {
        const box = document.createElement("div");
        box.id = "__pictureControl";
        const a = document.createElement("img");
        a.setAttribute("alt", "no src");
        box.appendChild(a);
        document.body.appendChild(box);
      });
      const drawn = await picturesDrawn(page, "#__pictureControl", 1);
      await page.evaluate(() => document.getElementById("__pictureControl").remove());
      console.log("composer picture control: drawn=" + drawn);
      return drawn === false;
    });
    await control("composer-quote-csp-listener", async () => {
      await page.evaluate(() => {
        window.__cspQuote.length = 0;
        const sc = document.createElement("script");
        sc.textContent = "window.__quoteRan = 1";
        document.body.appendChild(sc);
      });
      await sleep(300);
      const seen = await page.evaluate(() => ({ v: window.__cspQuote.slice(), ran: window.__quoteRan === 1 }));
      return seen.v.some((x) => /script-src/.test(x)) && !seen.ran;
    });
    tally.quote += 1;
  } finally {
    page.off("request", onRequest);
  }
}

/** THE COMPOSER'S TOOLBAR IS ONE ROW WITH A MORE MENU (#162), so a control is either
 * on the bar or inside More. These two helpers name a control and find it either way,
 * so a surface or a step does not depend on where the width put it. */
async function composerMoreOpen(page) {
  if (await page.$('section.compose .editor-toolbar [role="menu"]')) return;
  await page.click('section.compose .editor-toolbar button[data-tool="more"]');
  await waitForSelectorD(page, 'section.compose .editor-toolbar [role="menu"]', { timeout: 10000 });
}
async function composerMenuClose(page) {
  if (!(await page.$('section.compose .editor-toolbar [role="menu"]'))) return;
  await page.keyboard.press("Escape");
  await until("the toolbar menu closed", 10000, () => page.evaluate(() => !document.querySelector('section.compose .editor-toolbar [role="menu"]')), 33);
}
/** The selector of a composer toolbar control, wherever it is: on the bar, or in
 * More's menu (opened here if it is not). */
async function composerControl(page, name) {
  const onBar = 'section.compose .editor-toolbar > button[aria-label="' + name + '"]';
  if (await page.$(onBar)) return onBar;
  await composerMoreOpen(page);
  return 'section.compose .editor-toolbar [role^="menuitem"][aria-label="' + name + '"]';
}
async function composerClick(page, name) {
  await page.click(await composerControl(page, name));
}
/** Picks a font or size from the Text style menu: `group` is fontFamily or fontSize. */
async function composerStyle(page, group, value) {
  await page.click('section.compose .editor-toolbar button[data-tool="textStyle"]');
  await waitForSelectorD(page, 'section.compose .editor-toolbar [role="menu"]', { timeout: 10000 });
  const ok = await page.evaluate((g, v) => {
    const el = [...document.querySelectorAll('section.compose .editor-toolbar [role="menu"] [data-group]')].find((e) => e.dataset.group === g && e.dataset.value === v);
    if (!el) return false;
    el.click();
    return true;
  }, group, value);
  if (!ok) throw new Fail(33, "COMPOSER the Text style menu has no " + group + " " + JSON.stringify(value));
}

/** Opens the composer the way the "compose" surface does, then runs `use` (opens
 * a palette, focuses a select). One place, so the beta-2 surfaces cannot drift from
 * the surface they extend. */
/** Turns AI help on with the stand-in model, or off. */
/** Connects the calendar server and syncs its two calendars, or removes it again. */
async function calendars(page, on) {
  const got = await page.evaluate(async (on) => {
    const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
    const urn = "urn:mailroom:calendars";
    const call = async (name, args) => {
      const res = await fetch(sess.apiUrl, {
        method: "POST",
        credentials: "include",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ using: ["urn:ietf:params:jmap:core", urn], methodCalls: [[name, args, "c"]] }),
      });
      return (await res.json()).methodResponses[0];
    };
    if (!on) {
      const { list } = (await call("CalendarAccount/get", { ids: null }))[1];
      const gone = await call("CalendarAccount/set", { destroy: list.map((a) => a.id) });
      return { ok: gone[1].destroyed?.length === list.length && list.length === 1, answer: gone };
    }
    const made = await call("CalendarAccount/set", { create: { a: { serverUrl: "dav", username: "ada", password: "right-password" } } });
    if (!made[1].created?.a) return { ok: false, answer: made };
    const { list } = (await call("Calendar/get", { ids: null }))[1];
    const set = await call("Calendar/set", { update: Object.fromEntries(list.map((c) => [c.id, { syncEnabled: true }])) });
    return { ok: list.length === 2 && Object.keys(set[1].updated ?? {}).length === 2, answer: [list, set] };
  }, on);
  if (!got.ok) throw new Fail(21, "CALENDAR the calendar server could not be " + (on ? "connected" : "removed") + ": " + JSON.stringify(got.answer));
}

async function openCalendar(page, view) {
  await load(page, "#/calendar/" + view);
  // Both calendars: the first sync takes a moment.
  await untilPage(page, "the " + view + " has its events", () => {
    const said = [...document.querySelectorAll(".cal-event")].map((b) => b.textContent).join(" ");
    return (/Dentist/.test(said) && /Stand-up/.test(said)) || document.querySelectorAll(".cal-event").length > 9;
  });
}

/** Waits until `ok`, which runs in the page, is true. */
async function untilPage(page, what, ok) {
  try {
    await page.waitForFunction(ok, { timeout: 60000, polling: 200 });
  } catch {
    const said = await page.evaluate(() => (document.querySelector("main") ?? document.body).innerText.slice(0, 600));
    throw new Fail(21, "CALENDAR not true in time: " + what + ". The page says: " + JSON.stringify(said));
  }
}

/** Clicks what `selector` finds and whose text has `text`. */
async function clickNamed(page, selector, text) {
  const found = await page.evaluateHandle(
    (selector, text) => [...document.querySelectorAll(selector)].find((n) => n.getClientRects().length > 0 && n.textContent.trim().includes(text)) ?? null,
    selector,
    text,
  );
  const element = found.asElement();
  if (element === null) throw new Fail(21, "CALENDAR there is no " + selector + ' that says "' + text + '"');
  await element.click();
}

async function aiHelp(page, on) {
  const got = await page.evaluate(async (on) => {
    const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
    const urn = "urn:mailroom:assist";
    const p = sess.capabilities[urn].providers[0];
    const res = await fetch(sess.apiUrl, {
      method: "POST",
      credentials: "include",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({
        using: ["urn:ietf:params:jmap:core", urn],
        methodCalls: [on ? ["Assist/turnOn", { name: p.name, host: p.host, model: p.model }, "c"] : ["Assist/turnOff", {}, "c"]],
      }),
    });
    return (await res.json()).methodResponses[0];
  }, on);
  if (got[0] === "error" || (got[1].provider !== null) !== on) throw new Fail(21, "AIHELP could not be turned " + (on ? "on" : "off") + ": " + JSON.stringify(got));
}

async function savedSearchSet(page, args) {
  const got = await page.evaluate(async (args) => {
    const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
    const res = await fetch(sess.apiUrl, {
      method: "POST",
      credentials: "include",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ using: ["urn:ietf:params:jmap:core", "urn:mailroom:savedsearches"], methodCalls: [["SavedSearch/set", args, "s"]] }),
    });
    return (await res.json()).methodResponses[0];
  }, args);
  const refused = ["notCreated", "notUpdated", "notDestroyed"].filter((k) => Object.keys(got[1][k] || {}).length > 0);
  if (got[0] === "error" || refused.length > 0) throw new Fail(21, "INBOXSEARCHES SavedSearch/set: " + JSON.stringify(got));
  return got[1];
}

/** The saved searches as the server has them. */
async function savedSearches(page) {
  return page.evaluate(async () => {
    const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
    const res = await fetch(sess.apiUrl, {
      method: "POST",
      credentials: "include",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ using: ["urn:ietf:params:jmap:core", "urn:mailroom:savedsearches"], methodCalls: [["SavedSearch/get", { ids: null }, "s"]] }),
    });
    return (await res.json()).methodResponses[0][1].list;
  });
}

let inboxSearchIds = [];

/** Puts four saved searches in the Inbox, or takes them away. */
async function inboxSearches(page, on) {
  if (!on) {
    await savedSearchSet(page, { destroy: inboxSearchIds });
    inboxSearchIds = [];
    return;
  }
  const of = (name, query, inboxPosition, isInboxCollapsed = false) => ({ name, query, inSidebar: false, showInInbox: true, inboxPosition, isInboxCollapsed });
  const { created } = await savedSearchSet(page, {
    create: {
      a: of("Compiler notes", 'subject:"compiler notes"', 0),
      b: of("Fixtures", "subject:fixture", 1),
      c: of("Nothing yet", "subject:zebrafinch", 2),
      d: of("Unread", "is:unread", 3, true),
    },
  });
  inboxSearchIds = Object.values(created).map((s) => s.id);
}

/** Waits until what the blocks show satisfies `ok`. */
async function untilBlocks(page, label, ok) {
  const read = () =>
    page.evaluate(() =>
      [...document.querySelectorAll(".inbox-block")].map((b) => ({
        name: b.querySelector("h2").textContent,
        open: b.querySelector("[aria-expanded]").getAttribute("aria-expanded") === "true",
        count: (b.querySelector(".inbox-block-count") || { textContent: "" }).textContent,
        rows: b.querySelectorAll(".inbox-block-row").length,
        note: (b.querySelector(".inbox-block-note:not(.is-loading)") || { textContent: "" }).textContent,
      })),
    );
  await until("INBOXSEARCHES " + label, 40000, async () => ok(await read()), 21, async () => JSON.stringify(await read()));
}

/** Moved and folded by the keyboard, both survive a reload; and mail that arrives is in
 * its block without one. */
async function inboxSearchesAreKept(page) {
  await page.focus('.inbox-block [aria-label="Move Compiler notes later"]');
  await page.keyboard.press("Enter");
  await page.focus('.inbox-block [aria-label="Messages of Fixtures"]');
  await page.keyboard.press("Enter");
  const arranged = (b) => b.length === 4 && b[0].name === "Fixtures" && !b[0].open && b[1].name === "Compiler notes" && b[1].rows === 1;
  await untilBlocks(page, "moved and folded", arranged);
  // The screen shows it before the server has it, and a reload cancels a request that is
  // still on its way.
  const stored = () => savedSearches(page).then((all) => all.map((v) => [v.name, v.inboxPosition, v.isInboxCollapsed]));
  await until("INBOXSEARCHES moved and folded on the server", 20000, async () => {
    const all = await stored();
    const of = (name) => all.find((v) => v[0] === name) || [];
    return of("Fixtures")[2] === true && of("Fixtures")[1] < of("Compiler notes")[1];
  }, 21, async () => JSON.stringify(await stored()));
  await load(page, "#/inbox/all");
  await untilBlocks(page, "still moved and folded after a reload", arranged);

  await page.evaluate(() => (window.__sameDocument = true));
  const [made] = await bundleCall(page, [
    ["Mailbox/get", { ids: null }],
  ]);
  const drafts = (made.value.list || []).find((m) => m.role === "drafts");
  const [set] = await bundleCall(page, [
    ["Email/set", { create: { n: { mailboxIds: { [drafts.id]: true }, keywords: { $draft: true }, subject: "The zebrafinch has landed", textBody: [{ partId: "1", type: "text/plain" }], bodyValues: { 1: { value: "Hello." } } } } }],
  ]);
  const draft = set.value.created && set.value.created.n;
  if (!draft) throw new Fail(21, "INBOXSEARCHES could not make a message: " + JSON.stringify(set));
  await untilBlocks(page, "new mail is in its block without a reload", (b) => b[2].name === "Nothing yet" && b[2].rows === 1 && b[2].count === "1 message");
  if (!(await page.evaluate(() => window.__sameDocument === true))) throw new Fail(21, "INBOXSEARCHES the page was reloaded");
  await bundleCall(page, [["Email/set", { destroy: [draft.id] }]]);
}

/** Presses the first button with these words inside `scope`. */
async function pressIn(page, scope, words) {
  const find = () =>
    page.evaluateHandle(
      (scope, words) => [...document.querySelectorAll(scope + " button")].find((b) => b.textContent === words && !b.disabled) || null,
      scope,
      words,
    );
  await until("AI help: the button " + words, 30000, async () => (await find()).asElement() !== null, 21, async () => scope);
  await (await find()).asElement().click();
}

/** Asks one question of AI help and waits for its answer to be drawn. */
async function askFor(page, scope, words, answer) {
  await pressIn(page, scope, words);
  await until(
    "AI help: an answer to " + words,
    30000,
    () => page.evaluate((s) => document.querySelector(s) !== null, answer),
    21,
    () => page.evaluate(() => [...document.querySelectorAll(".ask")].map((e) => e.textContent).join(" | ") || "no AI help row"),
  );
  // An answer has to fit a phone: nothing in it may be cut off at the side.
  const size = page.viewport();
  await page.setViewport({ width: 360, height: 740 });
  try {
    const off = () =>
      page.evaluate(() =>
        [...document.querySelectorAll(".ask-answer, .ask-answer *")]
          .map((e) => ({ e, r: e.getBoundingClientRect() }))
          .filter(({ r }) => r.width > 0 && (r.left < -0.5 || r.right > window.innerWidth + 0.5))
          .map(({ e, r }) => e.tagName + "." + e.className + " " + Math.round(r.left) + ".." + Math.round(r.right)),
      );
    await until("AI help: the answer to " + words + " fits 360px", 10000, async () => (await off()).length === 0, 21, async () => JSON.stringify((await off()).slice(0, 5)));
    if (SHOTS) await page.screenshot({ path: "/tmp/shots/phone-" + words.toLowerCase().replace(/ /g, "-") + ".png" });
  } finally {
    await page.setViewport(size);
  }
  await waitForSelectorD(page, answer, { timeout: 15000 });
}

async function openComposeWith(page, use) {
  await load(page, "#/inbox/all");
  await waitForDesk(page);
  await page.keyboard.press("c");
  await waitForSelectorD(page, 'section.compose[role="dialog"]', { timeout: 30000 });
  await waitForEditor(page);
  await use();
}

/** Inserts a table through the toolbar button and types `rows` into its first
 * cells with the keyboard: Tab is NOT how the cursor moves (it leaves the
 * editor), the arrow keys are. Used by the table surfaces. */
async function insertTableWithText(page, rows) {
  await page.click("section.compose .editor-surface");
  await composerClick(page, "Insert table");
  await waitForSelectorD(page, "section.compose .editor-surface table th", { timeout: 30000 });
  for (let r = 0; r < rows.length; r++) {
    for (let c = 0; c < rows[r].length; c++) {
      await page.keyboard.type(rows[r][c]);
      if (c < rows[r].length - 1) await page.keyboard.press("ArrowRight");
    }
    if (r < rows.length - 1) {
      // To the first cell of the next row: Down, then back to the left edge.
      await page.keyboard.press("ArrowDown");
      await page.keyboard.press("Home");
    }
  }
}

/** Where the caret is: [row, column] of its table cell, or null. */
function caretCell(page) {
  return page.evaluate(() => {
    const sel = window.getSelection();
    const node = sel && sel.anchorNode;
    const el = node && (node.nodeType === 1 ? node : node.parentElement);
    const cell = el && el.closest("th, td");
    if (!cell) return null;
    return [cell.parentElement.rowIndex, cell.cellIndex];
  });
}

/**
 * The composer's editor is its own chunk (ADR-051), fetched after the composer
 * opens. Until it arrives the composer holds a placeholder, and axe run against
 * the placeholder would be a clean result about a page the user never works in.
 * So every composer surface waits for the REAL editing surface, and for the
 * toolbar, before it is measured.
 */
async function waitForEditor(page) {
  await waitForSelectorD(page, 'section.compose .ProseMirror[contenteditable="true"]', { timeout: 30000 });
  await waitForSelectorD(page, 'section.compose [role="toolbar"] button', { timeout: 30000 });
}

/**
 * THE COMPOSE EDITOR IN A REAL BROWSER (ADR-051 beta 1, #82/#83). Three things
 * jsdom cannot answer:
 *
 *   1. CSP. The shell's policy has no 'unsafe-eval' and no inline script. A
 *      draft holding a `<span style="color:…">` is loaded and a hostile HTML
 *      paste is made, with a `securitypolicyviolation` listener installed BEFORE
 *      the app's scripts (evaluateOnNewDocument) so nothing that happens during
 *      load is missed. The listener is proved live by a deliberate violation (an
 *      inline script, which the policy refuses), and the paste is also checked at
 *      the network: no request may be made to the host the payload names.
 *   2. The paste, in the real parser: a handler that would set a flag does not
 *      run, nothing dangerous is left, a remote picture is gone and the user was
 *      told, and ordinary formatting survives.
 *   3. THE FIXED-SIZE BODY (#83), measured: the body keeps its size when long
 *      content is put in it, scrolls inside itself, and the toolbar, the
 *      attachment area and Send stay on screen — in rich mode and in plain mode,
 *      at desktop width and at a phone's 360 px.
 */
async function composerEditorSurfaces(page, cdp) {
  const fail = (what) => {
    throw new Fail(33, "COMPOSER " + what);
  };
  const PAYLOAD_HOST = "evil.example";
  const requested = [];
  const onRequest = (req) => {
    if (req.url().indexOf(PAYLOAD_HOST) >= 0) requested.push(req.url());
  };
  page.on("request", onRequest);
  // Before any script of the next document runs.
  await page.evaluateOnNewDocument(() => {
    window.__cspViolations = [];
    document.addEventListener("securitypolicyviolation", (e) => {
      window.__cspViolations.push(e.effectiveDirective + " " + e.blockedURI + " " + e.sourceFile);
    });
  });

  // ---- a draft whose body carries a styled span ---------------------------
  // A draft is EDITED by creating its next version and destroying the old one in
  // one Email/set, so an id does not survive an edit (and an autosave is an edit).
  // Every stage that edits therefore starts from a fresh draft and ends by
  // discarding whatever the composer holds at that point.
  const makeDraft = async () => {
    const made = await page.evaluate(async () => {
      const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
      const accountId = Object.values(sess.primaryAccounts)[0];
      const res = await fetch(sess.apiUrl, {
        method: "POST",
        credentials: "include",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          using: ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail"],
          methodCalls: [
            ["Email/set", { accountId, create: { d: {
              keywords: { $draft: true },
              subject: "Editor fixture",
              to: [{ name: "", email: "alice@example.com" }],
              textBody: [{ partId: "1", type: "text/plain" }],
              htmlBody: [{ partId: "2", type: "text/html" }],
              bodyValues: {
                "1": { value: "Hello red words" },
                "2": { value: '<p>Hello <span style="color:#aa0000">red</span> <strong>words</strong></p>' },
              },
            } } }, "c"],
          ],
        }),
      });
      const body = await res.json();
      const r = body.methodResponses && body.methodResponses[0];
      return r && r[1] && r[1].created && r[1].created.d ? { id: r[1].created.d.id } : { error: JSON.stringify(body) };
    });
    if (!made || made.error) fail("could not create the fixture draft: " + (made ? made.error : "no answer"));
    return made.id;
  };
  const openDraft = async () => {
    const id = await makeDraft();
    await load(page, "#/inbox/all?compose=draft:" + id);
    await waitForSelectorD(page, 'section.compose[role="dialog"]', { timeout: 30000 });
    await waitForEditor(page);
    await until("the draft's text is in the editor", 30000, () =>
      page.evaluate(() => {
        const el = document.querySelector("section.compose .editor-surface");
        return !!el && el.textContent.indexOf("Hello red words") >= 0;
      }),
    33);
  };
  // Discards what the composer holds, and waits for the destroy to land so no later
  // surface sees the draft.
  const discardOpenDraft = async () => {
    const destroyed = page.waitForResponse(
      (r) => r.request().method() === "POST" && (r.request().postData() || "").indexOf('"destroy"') >= 0,
      { timeout: 30000 },
    );
    await page.click("section.compose button.compose-discard");
    const res = await destroyed;
    if (!res.ok()) fail("discarding the fixture draft: HTTP " + res.status());
    await until("the composer has closed", 30000, () => page.evaluate(() => !document.querySelector("section.compose")), 33);
  };

  await openDraft();

  // A draft's span is real content (the text), kept; no violation while loading.
  const afterLoad = await page.evaluate(() => window.__cspViolations.slice());
  if (afterLoad.length) fail("CSP violations while loading the draft: " + JSON.stringify(afterLoad));
  const strong = await page.evaluate(() => document.querySelectorAll("section.compose .editor-surface strong").length);
  if (strong !== 1) fail("the draft's <strong> did not survive into the editor (strong=" + strong + ")");

  // ---- a hostile paste in the real parser ----------------------------------
  const pasteHtml = (html, text) =>
    page.evaluate(
      (html, text) => {
        const el = document.querySelector("section.compose .editor-surface");
        el.focus();
        const dt = new DataTransfer();
        dt.setData("text/html", html);
        dt.setData("text/plain", text);
        el.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
      },
      html,
      text,
    );
  const hostile =
    '<p style="color:#00aa00">pasted <span style="color:red">span</span> <b>bold</b> <i>italic</i></p>' +
    '<ul><li>one</li><li>two</li></ul>' +
    '<p><a href="https://example.com/ok">kept link</a> <a href="javascript:window.__pwned=1">scripted link</a></p>' +
    '<img src=x onerror="window.__pwned=1">' +
    '<img src="https://' + PAYLOAD_HOST + '/t.png">' +
    '<svg onload="window.__pwned=1"></svg><iframe src="https://' + PAYLOAD_HOST + '/f"></iframe>' +
    '<script>window.__pwned=1</script><style>body{background:url(https://' + PAYLOAD_HOST + '/css)}</style>' +
    '<form action="https://' + PAYLOAD_HOST + '/post"><input name=pw></form>' +
    '<div style="background:url(https://' + PAYLOAD_HOST + '/bg)">styled div</div>';
  await pasteHtml(hostile, "plain fallback");
  await sleep(1500); // an image load or a handler needs a tick to show itself
  const pasted = await page.evaluate(() => {
    const root = document.querySelector("section.compose .editor-surface");
    const bad = root.querySelectorAll("script, style, iframe, object, embed, form, input, svg, meta, link, img:not(.ProseMirror-separator)");
    const attrs = [];
    // A style attribute is allowed on a span or a paragraph, and only as the editor
    // writes it: a color, a family or size from the lists, or a margin-left in em.
    // (Written out here, not read from the app, so a loosened gate cannot loosen
    // this check with it.)
    const OWN = /^(?:(?:color|background-color): (?:#[0-9a-f]{6}|rgb\(\d{1,3}, \d{1,3}, \d{1,3}\))|font-family: (?:Arial, Helvetica, sans-serif|Georgia, ["']Times New Roman["'], serif|["']Courier New["'], Courier, monospace|Verdana, Geneva, sans-serif)|font-size: (?:12|18|24)px|margin-left: (?:2|4|6|8|10|12)em)$/;
    root.querySelectorAll("*").forEach((el) => {
      for (const a of el.attributes) {
        if (a.name.startsWith("on")) attrs.push(el.tagName + "[" + a.name + "]");
        else if (a.name === "style" && el.tagName !== "IMG") {
          const ok = (el.tagName === "SPAN" || el.tagName === "P") &&
            a.value.split(";").map((d) => d.trim()).filter(Boolean).every((d) => OWN.test(d));
          if (!ok) attrs.push(el.tagName + "[style=" + a.value + "]");
        } else if (a.name === "style") attrs.push(el.tagName + "[" + a.name + "]");
      }
    });
    const hrefs = [...root.querySelectorAll("a")].map((a) => a.getAttribute("href"));
    return {
      pwned: window.__pwned === 1,
      bad: bad.length,
      attrs,
      hrefs,
      bold: root.querySelectorAll("strong").length,
      italic: root.querySelectorAll("em").length,
      items: root.querySelectorAll("ul li").length,
      text: root.textContent,
      toast: [...document.querySelectorAll(".toasts *")].map((n) => n.textContent).join(" | "),
    };
  });
  if (pasted.pwned) fail("a pasted handler RAN (window.__pwned)");
  if (pasted.bad) fail("dangerous elements survived the paste: " + pasted.bad);
  if (pasted.attrs.length) fail("event-handler or style attributes survived the paste: " + pasted.attrs.join(","));
  if (pasted.hrefs.join(",") !== "https://example.com/ok") fail("links after paste: " + JSON.stringify(pasted.hrefs));
  if (pasted.bold < 2 || pasted.italic < 1 || pasted.items !== 2) {
    fail("formatting did not survive the paste: " + JSON.stringify({ bold: pasted.bold, italic: pasted.italic, items: pasted.items }));
  }
  if (pasted.text.indexOf("scripted link") < 0 || pasted.text.indexOf("styled div") < 0) fail("the pasted text was lost: " + pasted.text);
  if (pasted.toast.indexOf("Pictures from the web were left out") < 0) fail("the user was not told about the dropped pictures: " + pasted.toast);
  if (requested.length) fail("the paste caused requests to " + PAYLOAD_HOST + ": " + requested.join(", "));
  const afterPaste = await page.evaluate(() => window.__cspViolations.slice());
  if (afterPaste.length) fail("CSP violations after the paste: " + JSON.stringify(afterPaste));

  // ---- pasted STYLES in the real parser (ADR-051 beta 2) -----------------------
  // Color, highlight, family, size and indent now travel. A listed value is kept
  // (so this cannot pass by dropping everything); a url(), a size off the list and a
  // negative margin are not, and the words stay.
  await pasteHtml(
    // (A leading plain paragraph: the first block of a paste merges into the
    // paragraph the cursor is in, and takes that paragraph's attributes, not its own.)
    '<p>lead words</p><p style="margin-left:4em">indented words</p>' +
      '<p><span style="color:#336699;background:url(https://' + PAYLOAD_HOST + '/s)">blue words</span> ' +
      '<span style="font-size:999px;font-family:x;src:url(https://' + PAYLOAD_HOST + '/f)">plain words</span> ' +
      '<span style="color:expression(window.__pwned=1)">expr words</span></p>' +
      '<p style="margin-left:-9999px">negative words</p>',
    "styled fallback",
  );
  await sleep(1000);
  const styled = await page.evaluate(() => {
    const root = document.querySelector("section.compose .editor-surface");
    const styles = [...root.querySelectorAll("[style]")].filter((e) => e.tagName !== "IMG").map((e) => e.tagName + ":" + e.getAttribute("style"));
    return { pwned: window.__pwned === 1, styles, html: root.innerHTML, text: root.textContent };
  });
  if (styled.pwned) fail("a pasted style expression RAN");
  for (const w of ["indented words", "blue words", "plain words", "expr words", "negative words"]) {
    if (styled.text.indexOf(w) < 0) fail("the pasted styled text was lost: " + w);
  }
  if (!styled.styles.some((x) => /^SPAN:color: rgb\(51, 102, 153\)/.test(x))) fail("a listed colour was not kept: " + JSON.stringify(styled.styles));
  if (!styled.styles.some((x) => /^P:margin-left: 4em/.test(x))) fail("a listed indent was not kept: " + JSON.stringify(styled.styles));
  if (/url\(|999|expression|-9999|evil\.example|font-family: x/.test(styled.styles.join("|"))) fail("a hostile style value survived the paste: " + JSON.stringify(styled.styles));
  if (requested.length) fail("the styled paste caused requests to " + PAYLOAD_HOST + ": " + requested.join(", "));

  // ---- the toolbar applies formatting in a real browser --------------------------
  // The palette, the selects and the focus handoff all depend on a real selection
  // and real events, which jsdom only approximates: select the whole body, choose
  // Red from the palette, a size from the list and a family from the list.
  await page.evaluate(() => document.querySelector("section.compose .editor-surface").focus());
  await page.keyboard.down("Control");
  await page.keyboard.press("a");
  await page.keyboard.up("Control");
  await composerClick(page, "Text color");
  await waitForSelectorD(page, 'section.compose .editor-palette button[aria-label="Red"]', { timeout: 10000 });
  await page.click('section.compose .editor-palette button[aria-label="Red"]');
  await until("the palette closed and focus returned to the body", 10000, () =>
    page.evaluate(() => !document.querySelector("section.compose .editor-palette") && document.activeElement && document.activeElement.classList.contains("editor-surface")),
  33);
  await composerStyle(page, "fontSize", "18px");
  await composerStyle(page, "fontFamily", "Georgia, 'Times New Roman', serif");
  const toolbarApplied = await page.evaluate(() => {
    const root = document.querySelector("section.compose .editor-surface");
    return [...root.querySelectorAll("span[style]")].map((e) => e.getAttribute("style"));
  });
  if (!toolbarApplied.some((x) => /color: (?:rgb\(204, 0, 0\)|#cc0000)/.test(x) && /font-size: 18px/.test(x) && /font-family: Georgia/.test(x))) {
    fail("the toolbar's colour, size and family did not reach the document: " + JSON.stringify(toolbarApplied));
  }
  const afterToolbar = await page.evaluate(() => window.__cspViolations.slice());
  if (afterToolbar.length) fail("CSP violations after styled paste and toolbar use: " + JSON.stringify(afterToolbar));

  // ---- tables in a real browser (ADR-051 beta 4) -----------------------------------
  // What jsdom cannot answer: the controls' names and unavailable state in the
  // accessibility tree, the caret moving between cells with the arrow keys (jsdom
  // has no layout), Tab leaving from the last cell without adding a row, and the
  // style attributes exactly as the editor writes them (jsdom re-serializes them).
  const TABLE_ONLY = ["Add row above", "Add row below", "Add column left", "Add column right", "Delete row", "Delete column", "Header row", "Delete table"];
  // THE TABLE TOOLS ARE IN MORE, under a Table heading, ONLY WHILE THE CURSOR IS IN A
  // TABLE (#162). Outside one they are not offered at all; inside they are menu
  // items of a menu, not unavailable buttons. The state of each is read from the
  // accessibility tree with More open.
  const controlState = async () => {
    await composerMoreOpen(page);
    const out = {};
    for (const name of ["Insert table"].concat(TABLE_ONLY)) {
      const snap = await axSnapshot(page, 'section.compose .editor-toolbar [role^="menuitem"][aria-label="' + name + '"]');
      out[name] = snap ? { role: snap.role, name: snap.name, disabled: !!snap.disabled } : null;
    }
    out["__heading"] = await page.evaluate(() => [...document.querySelectorAll("section.compose .editor-toolbar [role=menu] .editor-menu-heading")].map((h) => h.textContent).includes("Table"));
    await composerMenuClose(page);
    // Closing the menu returns focus to More; the steps that follow type into the
    // body, so put focus back where the caret already is.
    await page.evaluate(() => document.querySelector("section.compose .editor-surface").focus());
    return out;
  };
  const expectControls = (state, insertDisabled, tableAvailable, where) => {
    for (const [name, st] of Object.entries(state)) {
      if (name === "__heading") continue;
      const isInsert = name === "Insert table";
      if (!isInsert && !tableAvailable) {
        if (st) fail(where + ": the table tool " + JSON.stringify(name) + " is offered outside a table: " + JSON.stringify(st));
        continue;
      }
      if (!st || !/^menuitem/.test(st.role) || st.name !== name) fail(where + ": the control " + JSON.stringify(name) + " is not a menu item of that name in the accessibility tree: " + JSON.stringify(st));
      if (isInsert && st.disabled !== insertDisabled) fail(where + ": " + JSON.stringify(name) + " should " + (insertDisabled ? "" : "not ") + "be announced as unavailable: " + JSON.stringify(st));
      if (!isInsert && st.disabled) fail(where + ": " + JSON.stringify(name) + " is announced as unavailable inside a table: " + JSON.stringify(st));
    }
    if (state["__heading"] !== tableAvailable) fail(where + ": the Table heading should " + (tableAvailable ? "" : "not ") + "be in More");
  };
  await page.evaluate(() => document.querySelector("section.compose .editor-surface").focus());
  await page.keyboard.down("Control");
  await page.keyboard.press("End");
  await page.keyboard.up("Control");
  expectControls(await controlState(), false, false, "outside a table");

  await composerClick(page, "Insert table");
  await waitForSelectorD(page, "section.compose .editor-surface table th", { timeout: 10000 });
  expectControls(await controlState(), true, true, "inside a table");

  // (Tiptap writes a style as the browser's own "prop: value;" text, so the fixed
  // #999 reads back as rgb(153, 153, 153): the same color. Compared declaration by
  // declaration, with the color in that form.)
  const written = await page.evaluate(() => {
    const t = document.querySelector("section.compose .editor-surface table");
    const cells = [...t.querySelectorAll("td, th")];
    const decls = (el) => {
      const out = {};
      for (const d of (el.getAttribute("style") || "").split(";")) {
        const i = d.indexOf(":");
        if (i > 0) out[d.slice(0, i).trim()] = d.slice(i + 1).trim();
      }
      return JSON.stringify(Object.keys(out).sort().map((k) => k + "=" + out[k]));
    };
    return {
      table: decls(t),
      tableAttrs: t.getAttributeNames(),
      th: [...new Set(cells.filter((c) => c.tagName === "TH").map(decls))],
      td: [...new Set(cells.filter((c) => c.tagName === "TD").map(decls))],
      cellAttrs: [...new Set(cells.map((c) => c.tagName + ":" + c.getAttributeNames().sort().join(",")))].sort(),
      scopes: [...new Set(cells.filter((c) => c.tagName === "TH").map((c) => c.getAttribute("scope")))],
      parts: t.querySelectorAll("colgroup, col, thead").length,
      counts: [t.rows.length, t.rows[0].cells.length, cells.length],
    };
  });
  const want = (o) => JSON.stringify(Object.keys(o).sort().map((k) => k + "=" + o[k]));
  const CELL = { border: "1px solid rgb(153, 153, 153)", padding: "4px 8px" };
  if (written.table !== want({ "border-collapse": "collapse" }) || written.tableAttrs.join() !== "style") fail("the table's written form: " + JSON.stringify(written));
  if (written.th.join("|") !== want({ ...CELL, "text-align": "left", "font-weight": "bold" }) || written.scopes.join() !== "col") fail("the header cells' written form: " + JSON.stringify(written));
  if (written.td.join("|") !== want(CELL) || written.parts !== 0) fail("the body cells' written form: " + JSON.stringify(written));
  if (written.cellAttrs.join() !== "TD:style,TH:scope,style") fail("a cell carries attributes beyond style (and scope on a header): " + JSON.stringify(written.cellAttrs));
  if (written.counts.join() !== "3,3,9") fail("Insert table did not make a 3 by 3 table: " + JSON.stringify(written.counts));
  const inFirst = await caretCell(page);
  if (!inFirst || inFirst.join() !== "0,0") fail("the cursor is not in the first cell after Insert table: " + JSON.stringify(inFirst));

  // Arrow keys move the caret between cells (the cells are empty past the first,
  // so every arrow is at an edge).
  await page.keyboard.type("ab");
  const walk = [];
  for (const key of ["ArrowRight", "ArrowDown", "ArrowLeft", "ArrowUp"]) {
    await page.keyboard.press(key);
    walk.push(key + "->" + JSON.stringify(await caretCell(page)));
  }
  if (walk.join(" ") !== 'ArrowRight->[0,1] ArrowDown->[1,1] ArrowLeft->[1,0] ArrowUp->[0,0]') fail("the arrow keys did not move between cells: " + walk.join(" "));

  // Tab LEAVES, from the last cell as from any other: no row is added and focus
  // goes on to whatever follows the body (Shift+Tab: whatever precedes it).
  const rowsNow = () => page.evaluate(() => document.querySelector("section.compose .editor-surface table").rows.length);
  const focusInBody = () =>
    page.evaluate(() => {
      const s = document.querySelector("section.compose .editor-surface");
      return s.contains(document.activeElement);
    });
  await page.click("section.compose .editor-surface table tr:last-child td:last-child");
  if ((await caretCell(page) || []).join() !== "2,2") fail("could not put the caret in the last cell: " + JSON.stringify(await caretCell(page)));
  await page.keyboard.press("Tab");
  if (await focusInBody()) fail("Tab in the last cell did not leave the editor");
  if ((await rowsNow()) !== 3) fail("Tab in the last cell added a row: " + (await rowsNow()) + " rows");
  await page.click("section.compose .editor-surface table tr:first-child th:first-child");
  await page.keyboard.down("Shift");
  await page.keyboard.press("Tab");
  await page.keyboard.up("Shift");
  if (await focusInBody()) fail("Shift+Tab in the first cell did not leave the editor");
  await page.click("section.compose .editor-surface table tr:nth-child(2) td:nth-child(2)");
  await page.keyboard.press("Tab");
  if (await focusInBody()) fail("Tab in a middle cell did not leave the editor");

  // The toolbar acts in the real browser: add a row and a column, then delete the table.
  await page.click("section.compose .editor-surface table tr:nth-child(2) td:nth-child(2)");
  await composerClick(page, "Add row below");
  await page.click("section.compose .editor-surface table tr:nth-child(2) td:nth-child(2)");
  await composerClick(page, "Add column right");
  const grown = await page.evaluate(() => {
    const t = document.querySelector("section.compose .editor-surface table");
    return [t.rows.length, t.rows[0].cells.length];
  });
  if (grown.join() !== "4,4") fail("Add row below / Add column right made a " + grown.join("x") + " table, not 4x4");
  await page.click("section.compose .editor-surface table tr:nth-child(2) td:nth-child(2)");
  await composerClick(page, "Delete table");
  await until("the table is gone", 10000, () => page.evaluate(() => !document.querySelector("section.compose .editor-surface table")), 33);
  expectControls(await controlState(), false, false, "after Delete table");
  const afterTables = await page.evaluate(() => window.__cspViolations.slice());
  if (afterTables.length) fail("CSP violations while using tables: " + JSON.stringify(afterTables));
  if (requested.length) fail("tables caused requests to " + PAYLOAD_HOST + ": " + requested.join(", "));

  // The checks above can fail: an unavailable control that is NOT announced
  // unavailable, or a Tab that does not leave, would be seen (the same functions
  // on a page that has been made to misbehave).
  await control("composer-table-state-check", async () => {
    // Back into a table, where Insert table must be announced unavailable; then
    // remove that announcement and the same reading must see the difference.
    await page.click("section.compose .editor-surface");
    await composerClick(page, "Insert table");
    await waitForSelectorD(page, "section.compose .editor-surface table th", { timeout: 10000 });
    await composerMoreOpen(page);
    const sel = 'section.compose .editor-toolbar [role^="menuitem"][aria-label="Insert table"]';
    // Announced unavailable first (the mechanism is there) ...
    const before = await axSnapshot(page, sel);
    await page.evaluate((q) => document.querySelector(q).removeAttribute("aria-disabled"), sel);
    // ... and no longer once the attribute is gone: the same reading sees the difference.
    const after = await axSnapshot(page, sel);
    await composerMenuClose(page);
    return !!before && !!after && before.disabled === true && !after.disabled;
  });
  await page.evaluate(() => { window.__cspViolations.length = 0; });

  // ---- the request listener is live: a picture put into the page must be seen --
  // "No request went to the payload host" is only evidence if this listener would
  // have heard one. A remote <img> inserted into the live page is the request a
  // vulnerable paste would have made.
  await control("composer-request-listener", async () => {
    requested.length = 0;
    await page.evaluate((host) => {
      const img = document.createElement("img");
      img.src = "https://" + host + "/control";
      document.body.appendChild(img);
    }, PAYLOAD_HOST);
    await sleep(1000);
    console.log("composer request control: saw " + JSON.stringify(requested));
    const heard = requested.length > 0;
    requested.length = 0;
    return heard;
  });
  await page.evaluate(() => { window.__cspViolations.length = 0; });

  // ---- the listener is live: a deliberate violation must be seen -----------
  await control("composer-csp-listener", async () => {
    await page.evaluate(() => {
      const s = document.createElement("script");
      s.textContent = "window.__inlineRan = 1"; // an inline script: refused by script-src 'self'
      document.body.appendChild(s);
    });
    await sleep(300);
    const seen = await page.evaluate(() => ({ v: window.__cspViolations.slice(), ran: window.__inlineRan === 1 }));
    console.log("composer csp control: violations=" + JSON.stringify(seen.v) + " ranAnyway=" + seen.ran);
    return seen.v.length > 0 && /script-src/.test(seen.v[0]) && !seen.ran;
  });
  await page.evaluate(() => { window.__cspViolations.length = 0; });

  // ---- the fixed-size body, measured ---------------------------------------
  const longHtml = Array.from({ length: 150 }, (_, i) => "<p>line " + i + " of a long message body</p>").join("");
  const longText = Array.from({ length: 150 }, (_, i) => "line " + i + " of a long message body").join("\n");
  const measure = () =>
    page.evaluate(() => {
      const r = (el) => (el ? el.getBoundingClientRect() : null);
      const compose = document.querySelector("section.compose");
      const surface = document.querySelector("section.compose .editor-surface, section.compose textarea.editor-plain");
      const toolbar = document.querySelector("section.compose .editor-toolbar");
      const submit = document.querySelector('section.compose button[type="submit"]');
      const cr = r(compose), sr = r(surface), tr = r(toolbar), br = r(submit);
      const cs = getComputedStyle(surface);
      // What sits under the body, measured so a change in the body's height can be
      // traced to the thing that moved (the save-state line wrapping was one).
      const actions = r(document.querySelector("section.compose .compose-actions"));
      const state = document.querySelector("section.compose .compose-save-state");
      const stateBox = r(state);
      const hit = (el) => {
        const b = r(el);
        const x = b.left + b.width / 2, y = b.top + b.height / 2;
        const top = document.elementFromPoint(x, y);
        return !!top && (top === el || el.contains(top));
      };
      return {
        compose: cr && cr.height,
        actionsH: actions && actions.height,
        toolbarH: toolbar ? r(toolbar).height : null,
        stateH: stateBox && stateBox.height,
        stateText: state && state.textContent,
        // Every block of the form, by class: the one whose height moved is the
        // reason the body's did.
        parts: [...document.querySelectorAll("section.compose .compose-form > *")].map(
          (el) => (el.className && String(el.className).split(" ")[0]) + ":" + Math.round(el.getBoundingClientRect().height * 10) / 10,
        ),
        surfaceH: sr && sr.height,
        scrollH: surface.scrollHeight,
        clientH: surface.clientHeight,
        overflowY: cs.overflowY,
        toolbarVisible: tr ? tr.top >= cr.top - 1 && tr.bottom <= cr.bottom + 1 && tr.height > 0 : null,
        submitInView: br.top >= 0 && br.bottom <= window.innerHeight && br.height > 0,
        submitReachable: hit(submit),
        docScrolls: document.documentElement.scrollHeight > window.innerHeight + 1,
        view: window.innerWidth + "x" + window.innerHeight,
      };
    });
  // THE LINE UNDER THE BODY MUST NOT CHANGE THE BODY (#83). The autosave line's
  // text changes with the save state, and at a phone's width a longer text used to
  // wrap onto a second line, make the action row taller and take the difference
  // from the body: a 42 px shrink that showed up only when a save finished between
  // two measurements, so it passed or failed with the timing. The text is set to
  // each state's words directly (the span's one text node, so React's own updates
  // still apply), and the body and the row must keep their heights across all of
  // them. Returns the largest change seen.
  const statusSpread = async () =>
    page.evaluate(() => {
      const state = document.querySelector("section.compose .compose-save-state");
      const surface = document.querySelector("section.compose .editor-surface, section.compose textarea.editor-plain");
      const actions = document.querySelector("section.compose .compose-actions");
      const node = state.firstChild;
      const original = node.nodeValue;
      const texts = [original, "Not saved yet", "Saving…", "Saved a moment ago", "Not saved · " + "the server did not answer in time ".repeat(3)];
      const surfaceHs = [], actionHs = [];
      for (const t of texts) {
        node.nodeValue = t;
        surfaceHs.push(surface.getBoundingClientRect().height);
        actionHs.push(actions.getBoundingClientRect().height);
      }
      node.nodeValue = original;
      const spread = (a) => Math.max(...a) - Math.min(...a);
      return { surface: spread(surfaceHs), actions: spread(actionHs), surfaceHs, actionHs };
    });
  // The composer fills in over its first second or two: the send line and the
  // encryption note change as recipient keys are looked up, and each can change
  // height. That is the composer settling, not the body reacting to its content,
  // so the measurement starts when every block of the form has held one height for
  // a full second. (A composer that never settles is a failure of its own.)
  const settleLayout = async (where) => {
    let last = "";
    let since = Date.now();
    const start = Date.now();
    for (;;) {
      const now = await page.evaluate(() =>
        JSON.stringify([...document.querySelectorAll("section.compose .compose-form > *, section.compose .editor-toolbar, section.compose .editor-surface, section.compose textarea.editor-plain")].map((el) => Math.round(el.getBoundingClientRect().height * 10))),
      );
      if (now !== last) {
        last = now;
        since = Date.now();
      } else if (Date.now() - since >= 1000) return;
      if (Date.now() - start > 20000) fail(where + ": the composer's layout never settled: " + last);
      await sleep(100);
    }
  };
  const bodyCheck = async (label) => {
    await settleLayout(label);
    const steady = await statusSpread();
    if (steady.surface > 1 || steady.actions > 1) {
      fail(label + " (" + (await page.evaluate(() => window.innerWidth + "x" + window.innerHeight)) + "): the save-state text changes the layout under the body: " + JSON.stringify(steady));
    }
    const before = await measure();
    // Put 150 lines in: rich by pasting HTML, plain by setting the value through
    // the native setter and an input event, as typing would.
    if (label.indexOf("rich") >= 0) {
      await pasteHtml(longHtml, longText);
    } else {
      await page.evaluate((text) => {
        const ta = document.querySelector("section.compose textarea.editor-plain");
        const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value").set;
        set.call(ta, text);
        ta.dispatchEvent(new Event("input", { bubbles: true }));
      }, longText);
    }
    await sleep(500);
    const after = await measure();
    const where = label + " (" + after.view + ")";
    if (Math.abs(after.surfaceH - before.surfaceH) > 1 || Math.abs(after.compose - before.compose) > 1) {
      fail(where + ": the body grew with its content (surface " + before.surfaceH + " -> " + after.surfaceH + ", composer " + before.compose + " -> " + after.compose +
        "; blocks before " + JSON.stringify(before.parts) + " after " + JSON.stringify(after.parts) +
        "; toolbar " + before.toolbarH + " -> " + after.toolbarH + "; action row " + before.actionsH + " -> " + after.actionsH + ", save line " + before.stateH + " -> " + after.stateH +
        " [" + before.stateText + " -> " + after.stateText + "])");
    }
    if (!(after.scrollH > after.clientH + 20)) fail(where + ": the long body does not scroll inside itself (scrollH=" + after.scrollH + " clientH=" + after.clientH + ")");
    if (after.overflowY !== "auto") fail(where + ": the body's overflow-y is " + after.overflowY);
    if (!after.submitInView || !after.submitReachable) fail(where + ": Send is not on screen / reachable: " + JSON.stringify(after));
    if (after.toolbarVisible === false) fail(where + ": the toolbar left the composer: " + JSON.stringify(after));
    if (label.indexOf("rich") >= 0 && after.toolbarVisible !== true) fail(where + ": no toolbar found");
    console.log("composer body " + where + " fixed at " + Math.round(after.surfaceH) + "px, scrolls " + after.scrollH + "/" + after.clientH);
  };
  await bodyCheck("rich desktop");
  await page.click("section.compose .editor-mode-toggle");
  await waitForSelectorD(page, "section.compose textarea.editor-plain", { timeout: 30000 });
  await bodyCheck("plain desktop");
  await discardOpenDraft();

  // The same at a phone's width.
  await page.setViewport({ width: 360, height: 740, isMobile: true, hasTouch: true, deviceScaleFactor: 1 });
  await openDraft();
  await bodyCheck("rich phone");
  await page.click("section.compose .editor-mode-toggle");
  await waitForSelectorD(page, "section.compose textarea.editor-plain", { timeout: 30000 });
  await bodyCheck("plain phone");
  await discardOpenDraft();

  // A landscape phone: a short, narrow docked pane. The composer's fields must
  // still be reachable (an earlier version pinned the whole attachment/send block
  // to the bottom, which at 844x390 was taller than the form and sat over the
  // recipient field, so the field could not be clicked), and Send must be
  // reachable by scrolling the form.
  await page.setViewport({ width: 844, height: 390, isMobile: true, hasTouch: true, deviceScaleFactor: 1 });
  await load(page, "#/inbox/all?compose=new");
  await waitForSelectorD(page, 'section.compose[role="dialog"] input.compose-chip-text', { timeout: 30000 });
  await waitForEditor(page);
  const landscape = await page.evaluate(() => {
    const hits = (el) => {
      const b = el.getBoundingClientRect();
      const top = document.elementFromPoint(b.left + b.width / 2, b.top + b.height / 2);
      return !!top && (top === el || el.contains(top));
    };
    const to = document.querySelector("section.compose input.compose-chip-text");
    const subject = document.querySelector("section.compose .field input.text-input");
    const submit = document.querySelector('section.compose button[type="submit"]');
    const toOk = hits(to);
    subject.scrollIntoView({ block: "center" });
    const subjectOk = hits(subject);
    submit.scrollIntoView({ block: "center" });
    const submitOk = hits(submit);
    return { toOk, subjectOk, submitOk };
  });
  if (!landscape.toOk || !landscape.subjectOk || !landscape.submitOk) {
    fail("at 844x390 a composer field or Send is covered: " + JSON.stringify(landscape));
  }
  await page.setViewport({ width: 1680, height: 1100 });
  await load(page, "#/inbox/all");
  await waitForDesk(page);

  // The control for the layout half: with the body's own scrolling taken away the
  // check must see the body grow. (Removing overflow in the page is the
  // mechanism a CSS regression would remove.)
  await control("composer-body-scrolls", async () => {
    await openDraft();
    await page.evaluate(() => {
      // CSSOM, not a <style> tag, so the app's CSP cannot quietly refuse it.
      const sheet = new CSSStyleSheet();
      sheet.replaceSync(".editor-surface { overflow-y: visible !important; flex: none !important; min-height: 0 !important; }");
      document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
    });
    const before = await measure();
    await pasteHtml(longHtml, longText);
    await sleep(500);
    const after = await measure();
    console.log("composer layout control: surface " + before.surfaceH + " -> " + after.surfaceH);
    await discardOpenDraft();
    return Math.abs(after.surfaceH - before.surfaceH) > 50;
  });

  // The stability check above can fail: with the status line allowed to wrap
  // (the rule it replaced, forced narrow so the effect is certain), changing its
  // text changes the row's height, and the check must see it.
  await control("composer-status-wrap", async () => {
    const viewport = page.viewport();
    await page.setViewport({ width: 360, height: 740, isMobile: true, hasTouch: true, deviceScaleFactor: 1 });
    await openDraft();
    await page.evaluate(() => {
      const sheet = new CSSStyleSheet();
      sheet.replaceSync("section.compose .compose-save-state { flex: 0 0 100% !important; overflow: visible !important; white-space: normal !important; text-overflow: clip !important; max-width: 7ch !important; }");
      document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
    });
    const spread = await statusSpread();
    console.log("composer status control: " + JSON.stringify(spread));
    // Discard the draft BEFORE leaving the phone viewport: puppeteer reloads the
    // page when setViewport changes isMobile/hasTouch, and a Discard clicked into
    // that reload failed the lane intermittently ("Page closed!"). Then reload
    // explicitly, as the landscape check does, so nothing races the next surface.
    await discardOpenDraft();
    await page.setViewport(viewport);
    await load(page, "#/inbox/all");
    await waitForDesk(page);
    return spread.actions > 1;
  });

  page.off("request", onRequest);
  tally.composerEditor = 1;
}

async function phoneWidthSurfaces(page, contactIds) {
  const plain = FIX.messages.find((m) => m.subject === "Lunch on Thursday?") || FIX.messages[0];
  const waitPane = async (page, subject) => {
    await waitForSelectorD(page, "aside.thread-pane", { timeout: 30000 });
    await until("phone-width: the open message is " + JSON.stringify(subject), 30000, () =>
      page.evaluate((s) => {
        const h = document.querySelector("h1.thread-subject");
        return !!h && h.textContent.indexOf(s) >= 0;
      }, subject),
    );
  };
  // The newsletter is only measurable once its frame has its height and the
  // inline hero is in. Before that the frame is a placeholder, and a narrow
  // placeholder proves nothing about a 640 px table.
  const waitNewsletter = async (page) => {
    await waitPane(page, FIX.newsletter.subject);
    await until("phone-width: the newsletter frame was sized by its content", 30000, () =>
      page.evaluate(() => {
        const f = document.querySelector("iframe.message-html");
        // The REPORTED height (the inline style), not the box: a newsletter
        // scaled to fit a phone (#801) is drawn at a fraction of it.
        return !!f && parseFloat(f.style.height) > 400;
      }),
    );
  };
  const VIEWS = [
    { name: "desk", hash: "#/inbox/all", ready: (p) => waitForDesk(p) },
    {
      name: "all-mail",
      hash: "#/all",
      ready: (p) => waitForSelectorD(p, "ul.messages > li", { timeout: 30000 }),
    },
    {
      name: "search-with-query",
      hash: "#/search/Grand",
      room: true,
      ready: (p) =>
        until("phone-width: the query is in the box", 30000, () =>
          p.evaluate(() => (document.querySelector(".search-input") || {}).value === "Grand"),
        ),
    },
    { name: "read-newsletter", hash: "#/all?m=" + FIX.newsletter.id, ready: waitNewsletter, reading: true, newsletter: true },
    { name: "read-plain", hash: "#/all?m=" + plain.id, ready: (p) => waitPane(p, plain.subject), reading: true },
    {
      name: "search-read-newsletter",
      hash: "#/search/Grand?m=" + FIX.newsletter.id,
      ready: waitNewsletter,
      reading: true,
      newsletter: true,
    },
    {
      name: "read-plain-more-open",
      hash: "#/all?m=" + plain.id,
      ready: async (p) => {
        await waitPane(p, plain.subject);
        await p.click(".thread-toolbar .pane-more > button");
        await waitForSelectorD(p, '.pane-menu[role="menu"]', { timeout: 10000 });
      },
      menu: true,
    },
    {
      name: "compose",
      hash: "#/inbox/all?compose=new",
      ready: (p) => waitForSelectorD(p, 'section.compose[role="dialog"]', { timeout: 30000 }),
    },
    // A reply to the wide newsletter (ADR-051 section 8): the original is a
    // read-only preview in the reader's frame, scaled to the phone like the
    // reader's own, so the composer must still fit the phone.
    {
      name: "compose-reply-newsletter",
      hash: "#/inbox/all?compose=reply:" + FIX.newsletter.id,
      ready: async (p) => {
        await waitForSelectorD(p, 'section.compose[role="dialog"]', { timeout: 30000 });
        await waitForEditor(p);
        await waitForQuote(p);
      },
    },
    // A table wider than the phone (ADR-051 beta 4): its cells hold unbreakable
    // words, so the table is wider than the body. It must scroll sideways INSIDE
    // the editing surface (a marked, focusable, named scroller) and the page must
    // not.
    {
      name: "compose-wide-table",
      hash: "#/inbox/all?compose=new",
      ready: async (p) => {
        await waitForSelectorD(p, 'section.compose[role="dialog"]', { timeout: 30000 });
        await waitForEditor(p);
        await insertTableWithText(p, [["AVeryLongUnbreakableHeadingWord", "AnotherVeryLongUnbreakableHeadingWord"], ["CellContentThatDoesNotBreak", "AndNeitherDoesThisOneAtAll"]]);
        await until("the table is wider than the editing surface", 10000, () =>
          p.evaluate(() => {
            const s = document.querySelector("section.compose .editor-surface");
            return !!s && s.scrollWidth > s.clientWidth + 20;
          }),
        );
      },
    },
    {
      name: "settings",
      hash: "#/settings",
      ready: (p) => waitForSelectorD(p, '.settings-page', { timeout: 30000 }),
    },
    // The Areas table at phone width: stacked, never scrolling the page sideways.
    {
      name: "settings-areas",
      hash: "#/settings/areas",
      ready: (p) => waitForSelectorD(p, ".settings-page .areas-table tbody tr", { timeout: 30000 }),
    },
    {
      name: "settings-labels",
      hash: "#/settings/labels",
      ready: (p) => waitForSelectorD(p, ".settings-page .labels-table tbody tr", { timeout: 30000 }),
    },
    {
      name: "settings-rules",
      hash: "#/settings/rules",
      ready: (p) => waitForSelectorD(p, '.settings-page .rules-and-filters', { timeout: 30000 }),
    },
    // Settings › Keys with the two keys keysSurfaces made, its revoke dialog,
    // and the desk carrying the key-expiry banner (#796, #795).
    {
      name: "settings-keys",
      hash: "#/settings/keys",
      ready: (p) => waitForSelectorD(p, ".keys-page .own-key", { timeout: 30000 }),
    },
    {
      name: "settings-keys-revoke",
      hash: "#/settings/keys",
      ready: (p) => openRevokeDialog(p),
    },
    // v1.93 C2: both History sections open with a key's history listed, the
    // replace dialog on a date, and generate on a date (#815, #817, #813).
    {
      name: "settings-keys-history",
      hash: "#/settings/keys",
      ready: (p) => openKeyHistories(p),
    },
    {
      name: "settings-keys-replace",
      hash: "#/settings/keys",
      ready: (p) => openReplaceDialog(p, true),
    },
    {
      name: "settings-keys-generate-date",
      hash: "#/settings/keys",
      ready: (p) => openGenerateDateDialog(p),
    },
    // The contacts page (#816): the list, one contact, and the merge dialog
    // with its preview open.
    {
      name: "contacts-list",
      hash: "#/contacts",
      ready: (p) => openContactsList(p),
    },
    {
      name: "contacts-blocked",
      hash: "#/contacts?filter=blocked",
      ready: (p) => waitForSelectorD(p, ".contacts-row", { timeout: 30000 }),
    },
    {
      name: "contact-page",
      hash: "#/contacts/" + contactIds.ada,
      ready: (p) => openContactPage(p, contactIds.ada),
    },
    {
      name: "contact-merge",
      hash: "#/contacts/" + contactIds.ada,
      ready: async (p) => {
        await openMergeDialog(p, contactIds.ada);
        await chooseTheatreInMerge(p);
        await p.keyboard.press("Enter");
        await waitForSelectorD(p, ".contact-merge-block", { timeout: 10000 });
      },
    },
    // Settings › API keys with the two waiting requests apiKeysSurfaces left,
    // and its approve dialog (#49).
    {
      name: "settings-api-keys",
      hash: "#/settings/api-keys",
      ready: (p) => openApiKeysRow(p),
    },
    {
      name: "settings-api-keys-approve",
      hash: "#/settings/api-keys",
      ready: (p) => openApproveDialog(p),
    },
    // Mail-provider sign-in (#52), with oauthSurfaces' in-page fixture: the
    // accounts list carrying the reconnect banner and the Connect buttons, the
    // interstitial, and the account waiting to be reconnected.
    { name: "settings-accounts-oauth", hash: "#/settings/accounts", oauthFixture: true, ready: (p) => openOAuthAccounts(p) },
    { name: "settings-oauth-connect-dialog", hash: "#/settings/accounts", oauthFixture: true, ready: (p) => openOAuthDialog(p) },
    {
      name: "settings-account-reconnect",
      hash: "#/settings/accounts/" + OAUTH_FIX.reauthId,
      oauthFixture: true,
      ready: (p) => openOAuthAccount(p, OAUTH_FIX.reauthId),
    },
    {
      name: "desk-key-banner",
      hash: "#/inbox/all",
      ready: async (p) => {
        await p.evaluate(() => localStorage.removeItem("mailroom.keyWarnings.dismissed"));
        await load(p, "#/inbox/all");
        await waitForDesk(p);
        await waitForSelectorD(p, ".key-expiry-banner", { timeout: 30000 });
      },
    },
  ];

  const verdict = (size, name, m) => {
    const bad = [];
    if (m.iw !== size.width) bad.push("innerWidth=" + m.iw + " (the layout viewport was widened to fit overflow)");
    if (m.scrollWidth > m.iw) bad.push("document scrollWidth=" + m.scrollWidth + " > innerWidth=" + m.iw);
    return bad.concat(m.offenders);
  };

  let checks = 0;
  let intentionalScrollControlRan = false;
  const failures = [];
  try {
    for (const size of PHONE_SIZES) {
      await page.setViewport({ ...size, deviceScaleFactor: 3, isMobile: true, hasTouch: true });

      // ---- the probe must SEE the two shapes of #798 before it is trusted ----
      const controls = [
        {
          name: "topbar-640",
          hash: "#/inbox/all",
          ready: (p) => waitForDesk(p),
          // CSSOM, not a <style> tag, so the app's CSP cannot quietly refuse it.
          fault: () => document.querySelector(".topbar").style.setProperty("min-width", "640px"),
          want: "topbar",
        },
        {
          name: "pane-row-500",
          hash: "#/all?m=" + plain.id,
          ready: (p) => waitPane(p, plain.subject),
          fault: () => {
            document.querySelector(".thread-pane").style.setProperty("overflow-x", "auto");
            document.querySelector(".thread-pane .thread-toolbar").style.setProperty("min-width", "500px");
          },
          want: "thread-pane",
        },
      ];
      for (const c of controls) {
        tally.controlsRun += 1;
        await load(page, c.hash);
        await c.ready(page);
        await page.evaluate(c.fault);
        await sleep(300);
        const bad = verdict(size, c.name, await page.evaluate(phoneWidthProbe, size.width));
        if (!bad.some((b) => b.indexOf(c.want) >= 0)) {
          throw new Fail(
            10,
            "CONTROLPASSED phone-width/" + c.name + " at " + size.width + "px: the probe did not name `" + c.want +
              "` with the fault injected (" + JSON.stringify(bad) + ") — a clean verdict from it would mean nothing",
          );
        }
        tally.controlsTripped += 1;
      }

      // ---- and the two checks added for #801 and #802 must be able to go red ----
      {
        tally.controlsRun += 1;
        await load(page, "#/all?m=" + FIX.newsletter.id);
        await waitNewsletter(page);
        await sleep(300);
        // CSSOM, so the CSP cannot refuse it: the frame back at the phone's width, unscaled.
        await page.evaluate(() => {
          const f = document.querySelector("iframe.message-html");
          f.style.removeProperty("transform");
          f.style.removeProperty("width");
        });
        await sleep(400);
        const bad = await newsletterFrameFit(page, size.width);
        if (!bad.some((b) => b.indexOf("FRAME-SCROLLS") >= 0)) {
          throw new Fail(
            10,
            "CONTROLPASSED phone-width/newsletter-unscaled at " + size.width + "px: the frame check did not name FRAME-SCROLLS with " +
              "the scale removed (" + JSON.stringify(bad) + ") — a clean verdict from it would mean nothing",
          );
        }
        tally.controlsTripped += 1;
      }
      {
        tally.controlsRun += 1;
        await load(page, "#/search/Grand");
        await until("phone-width: the query is in the box", 30000, () =>
          page.evaluate(() => (document.querySelector(".search-input") || {}).value === "Grand"),
        );
        await sleep(300);
        // The options and save buttons back in the box, wide as the crowded box was (#802).
        await page.evaluate(() => {
          // Unfocused, so the box is in its resting form whatever the page did on load.
          if (document.activeElement && document.activeElement.blur) document.activeElement.blur();
          for (const b of document.querySelectorAll(".search-aux")) {
            for (const [k, v] of [["position", "static"], ["clip-path", "none"], ["width", "56px"], ["height", "auto"], ["min-width", "56px"], ["overflow", "visible"]]) {
              b.style.setProperty(k, v, "important");
            }
          }
        });
        await sleep(300);
        const room = await page.evaluate(searchRoom);
        if (room.chars >= SEARCH_MIN_CHARS) {
          throw new Fail(
            10,
            "CONTROLPASSED phone-width/search-crowded at " + size.width + "px: " + room.chars + " characters still fit with the box's " +
              "buttons put back — the room check would not notice them",
          );
        }
        tally.controlsTripped += 1;
      }

      for (const v of VIEWS) {
        // The API-keys setup snippets scroll inside their own box by design;
        // since #896 they carry data-scroll-x="intentional" and the probe exempts
        // them, so the views run at every phone width.
        if (v.minWidth && size.width < v.minWidth) continue;
        await setOAuthFixture(page, !!v.oauthFixture);
        await load(page, v.hash);
        await v.ready(page);
        await sleep(400);
        // #896 control, once at the first phone size the view runs at (320 px,
        // where the snippet does scroll): an intentional scroller that loses its
        // keyboard focus must STOP being exempted, or the exemption hides real
        // offenders. tabindex is removed and restored around the probe run.
        if (v.name === "settings-api-keys" && !intentionalScrollControlRan) {
          intentionalScrollControlRan = true;
          tally.controlsRun += 1;
          await page.evaluate(() => {
            document.querySelector(".setup-code").removeAttribute("tabindex");
          });
          await sleep(300);
          const cbad = verdict(size, "intentional-scroll-control", await page.evaluate(phoneWidthProbe, size.width));
          if (!cbad.some((b) => b.indexOf("SCROLLS-SIDEWAYS") >= 0 && b.indexOf("setup-code") >= 0)) {
            throw new Fail(
              10,
              "CONTROLPASSED phone-width/intentional-scroll at " + size.width + "px: the intentional-scroll control did not trip — " +
                "the probe did not name the .setup-code as SCROLLS-SIDEWAYS with its tabindex removed (" + JSON.stringify(cbad) +
                ") — a clean verdict from the exemption would mean nothing",
            );
          }
          await page.evaluate(() => {
            document.querySelector(".setup-code").setAttribute("tabindex", "0");
          });
          tally.controlsTripped += 1;
        }
        const bad = verdict(size, v.name, await page.evaluate(phoneWidthProbe, size.width));
        if (v.menu) {
          const menu = await page.evaluate(() => {
            const r = document.querySelector('.pane-menu[role="menu"]').getBoundingClientRect();
            return { top: r.top, bottom: r.bottom, left: r.left, right: r.right, ih: window.innerHeight };
          });
          if (menu.top < 0 || menu.bottom > menu.ih + 1) bad.push("MENU-OFFSCREEN More's menu " + JSON.stringify(menu));
        }
        if (v.newsletter) {
          // #801: the wide newsletter is SCALED to the screen, not scrolled in its box.
          for (const b of await newsletterFrameFit(page, size.width)) bad.push(b);
        }
        if (v.room) {
          // #802: a typed query has room. 12 characters is the issue's floor.
          const room = await page.evaluate(searchRoom);
          if (room.chars < SEARCH_MIN_CHARS) {
            bad.push("SEARCH-CROWDED only " + room.chars + " characters fit the search input (" + room.inner + "px), want " + SEARCH_MIN_CHARS);
          }
        }
        if (v.reading) {
          // THE ADDRESS-BAR HALF: the document scrolls, and the docked rows stay
          // on screen after it has.
          const s = await page.evaluate(async () => {
            const pane = getComputedStyle(document.querySelector("aside.thread-pane")).overflowY;
            const before = document.documentElement.scrollHeight > window.innerHeight;
            window.scrollTo(0, 400);
            await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
            const row = document.querySelector(".thread-toolbar").getBoundingClientRect();
            const bar = document.querySelector(".bottom-bar").getBoundingClientRect();
            const out = {
              pane,
              docTaller: before,
              scrollY: Math.round(window.scrollY),
              rowBottom: Math.round(row.bottom),
              barTop: Math.round(bar.top),
              barBottom: Math.round(bar.bottom),
              ih: window.innerHeight,
            };
            window.scrollTo(0, 0);
            return out;
          });
          if (s.pane === "auto" || s.pane === "scroll") bad.push("PANE-SCROLLS the reading pane is a scroller (overflow-y:" + s.pane + "), so the document never scrolls");
          if (!s.docTaller || s.scrollY === 0) bad.push("NODOCSCROLL " + JSON.stringify(s));
          if (s.barBottom > s.ih + 1 || s.barTop >= s.ih) bad.push("BAR-OFFSCREEN " + JSON.stringify(s));
          if (s.rowBottom > s.barTop + 1) bad.push("ROW-UNDER-BAR " + JSON.stringify(s));
          // THE ROW'S WORDS FIT (#375, #798). The row's CSS lets a button
          // truncate rather than overflow, so overflow alone cannot see a
          // sixth button squeezed in. Measured for #798: with Reply all back
          // in the phone's row, nothing overflowed, and every label was cut to
          // an ellipsis instead. At 375 and 390 px, four buttons and More
          // must show their whole words.
          //
          // The text's own laid-out width (a Range over it) against the
          // button's content box, NOT the button's scrollWidth. Measured in this
          // lane's Chromium 124, a BUTTON's scrollWidth does not report an
          // ellipsised label ("Reply all" cut to 45 px of 49: scrollWidth 61 =
          // clientWidth 61), so that test could never fail.
          const cut = await page.evaluate(() =>
            [...document.querySelectorAll(".thread-toolbar .button")]
              .filter((b) => b.offsetParent !== null)
              .map((b) => {
                const range = document.createRange();
                range.selectNodeContents(b);
                const cs = getComputedStyle(b);
                const inner = b.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
                return { label: (b.textContent || "").trim(), text: range.getBoundingClientRect().width, inner };
              })
              .filter((m) => m.text > m.inner + 0.5)
              .map((m) => JSON.stringify(m.label) + " text=" + m.text.toFixed(1) + "px in a " + m.inner.toFixed(1) + "px box"),
          );
          // 360 px is "the narrowest tight fit" (desk.css): at 320 the row's rule is to
          // truncate rather than overflow, so words cut there are the design, and the
          // overflow checks above still hold.
          if (size.width >= 360) for (const c of cut) bad.push("TRUNCATED the phone's action row cuts " + c);
          // REPLY ALL IS ON THE PHONE'S ROW (v1.105 review): a narrow window is a
          // phone to the app, and Reply all once vanished into More there.
          const replyAllShown = await page.evaluate(() =>
            [...document.querySelectorAll(".thread-toolbar > .button")].some(
              (b) => b.offsetParent !== null && b.getAttribute("aria-label") === "Reply all",
            ),
          );
          if (!replyAllShown) bad.push("NO-REPLY-ALL the phone's action row has no visible Reply all button");
        }
        // Every view and both sizes are measured before failing, so one run
        // prints the whole list rather than the first offender only.
        if (bad.length) {
          failures.push(
            "PHONEWIDTH " + v.name + " at " + size.width + "x" + size.height + ": " + bad.length + " offender(s)\n  " +
              bad.join("\n  "),
          );
        }
        checks += 1;
      }
    }

    // ---- THE DESKTOP PASS (#803): 1440x900, mouse, one pixel per CSS pixel ----
    // The reading pane sits beside the list here, about 493 px wide in the
    // default split, and its action row needs about 574 px for all seven
    // buttons. `.thread-pane` scrolls vertically, which makes x `auto`, so the
    // whole pane scrolled sideways under the row. The row now measures itself
    // and moves Reply all and Mute into More when it does not fit.
    await page.setViewport({ ...DESKTOP_SIZE, deviceScaleFactor: 1, isMobile: false, hasTouch: false });
    const desktopRow = async () =>
      page.evaluate(() => {
        const pane = document.querySelector("aside.thread-pane");
        const row = document.querySelector(".thread-toolbar");
        return {
          paneScroll: pane.scrollWidth,
          paneClient: pane.clientWidth,
          rowScroll: row.scrollWidth,
          rowClient: row.clientWidth,
          buttons: [...row.querySelectorAll(":scope > .button, :scope > .pane-more > .button")].map((b) => b.getAttribute("aria-label") || b.textContent.trim()),
        };
      });
    {
      tally.controlsRun += 1;
      await load(page, "#/all?m=" + plain.id);
      await waitPane(page, plain.subject);
      await sleep(400);
      // The same fault as the phone's pane-row control: a row that cannot shrink.
      await page.evaluate(() => {
        document.querySelector(".thread-pane").style.setProperty("overflow-x", "auto");
        document.querySelector(".thread-pane .thread-toolbar").style.setProperty("min-width", "900px");
      });
      await sleep(300);
      const bad = verdict(DESKTOP_SIZE, "desktop-pane-row-900", await page.evaluate(phoneWidthProbe, DESKTOP_SIZE.width));
      if (!bad.some((b) => b.indexOf("thread-pane") >= 0)) {
        throw new Fail(
          10,
          "CONTROLPASSED phone-width/desktop-pane-row-900: the probe did not name `thread-pane` with the fault injected (" +
            JSON.stringify(bad) + ") — a clean verdict from it would mean nothing",
        );
      }
      tally.controlsTripped += 1;
    }
    {
      // #896's negative control: the very fault that scrolled the sidebar (a
      // full-width child with a side margin) injected into the rail must make
      // the probe name nav.sidebar, or a clean verdict from it means nothing.
      tally.controlsRun += 1;
      await load(page, "#/all?m=" + plain.id);
      await waitPane(page, plain.subject);
      await sleep(400);
      const before = verdict(DESKTOP_SIZE, "desktop-sidebar-clean", await page.evaluate(phoneWidthProbe, DESKTOP_SIZE.width));
      await page.evaluate(() => {
        const b = document.createElement("button");
        b.id = "a11y-control-wide";
        b.textContent = "control";
        b.style.cssText = "display:block;width:100%;margin:0 8px;";
        document.querySelector("nav.sidebar").appendChild(b);
      });
      await sleep(300);
      const bad = verdict(DESKTOP_SIZE, "desktop-sidebar-16px", await page.evaluate(phoneWidthProbe, DESKTOP_SIZE.width));
      await page.evaluate(() => document.getElementById("a11y-control-wide")?.remove());
      if (before.some((x) => x.indexOf("nav.sidebar") >= 0) || !bad.some((x) => x.indexOf("nav.sidebar") >= 0)) {
        throw new Fail(
          10,
          "CONTROLPASSED phone-width/desktop-sidebar-16px: the probe must be clean on nav.sidebar before the fault and name it after (before=" +
            JSON.stringify(before) + ", after=" + JSON.stringify(bad) + ")",
        );
      }
      tally.controlsTripped += 1;
    }
    for (const v of VIEWS.filter((x) => x.reading && !x.menu)) {
      await load(page, v.hash);
      await v.ready(page);
      await sleep(500);
      const all = verdict(DESKTOP_SIZE, v.name, await page.evaluate(phoneWidthProbe, DESKTOP_SIZE.width));
      // The sidebar is held to the same standard as the pane (#896). It used to be
      // a NOTE: `.nav-disclosure` was 100% wide inside an 8px margin on each side,
      // so nav.sidebar scrolled sideways by 16 px at 1440 px.
      const bad = all;
      const r = await desktopRow();
      if (r.rowScroll > r.rowClient + 1) bad.push("ROW-OVERFLOWS the action row needs " + r.rowScroll + "px of " + r.rowClient + "px " + JSON.stringify(r.buttons));
      if (r.paneScroll > r.paneClient + 1) bad.push("PANE-SCROLLS-SIDEWAYS the reading pane is " + r.paneScroll + "px wide in " + r.paneClient + "px");
      // Reply all still on a row that overflows is the squeeze not happening; the
      // overflow check above names it, and this names the cause (measured on the
      // unfixed code: the row needed 574 px of 493, with Reply all on it).
      // THE FIXED SET (#162): Archive, Star, Snooze, Reply and Reply all are on the
      // bar at every width, in that order — words when there is room, icons with the
      // same names when there is not. (An icon's name is its aria-label.)
      const fixed = r.buttons.slice(0, 5).map((b) => b.replace(/^Unstar$/, "Star"));
      if (fixed.join("|") !== "Archive|Star|Snooze|Reply|Reply all") bad.push("FIXED-SET the reading toolbar's first five are " + JSON.stringify(r.buttons));
      if (bad.length) {
        failures.push(
          "PHONEWIDTH " + v.name + " at " + DESKTOP_SIZE.width + "x" + DESKTOP_SIZE.height + ": " + bad.length + " offender(s)\n  " + bad.join("\n  "),
        );
      }
      checks += 1;
    }
  } finally {
    await setOAuthFixture(page, false);
    await page.setViewport({ width: 1680, height: 1100 });
  }
  if (failures.length) {
    throw new Fail(28, failures.join("\n") + "\nPHONEWIDTH " + failures.length + " of " + checks + " view checks failed");
  }
  tally.phoneWidth = 1;
  console.log(
    "phone-width       " + checks + " views fit 320, 375 and 390px and the reading pane fits 1440px (no page overflow, nothing off screen, " +
      "nothing scrolls sideways except the intentional setup-code scroller, action-row labels whole, a wide newsletter scaled to the " +
      "screen, 12 characters of room in the search box; reading scrolls the document); 4 probe controls per phone size, 2 on the " +
      "desktop, and the intentional-scroll exemption control tripped",
  );
}

/**
 * EVERY POP-UP MENU STAYS ON A PHONE'S SCREEN (#880). Exit 32, PHONEMENUS.
 *
 * ⚠ AXE CANNOT SEE THIS CLASS OF DEFECT, and neither can any other step in this
 * file. A menu hung 200 px below the bottom of the screen has a perfect role,
 * name, states and contrast; it is not there. #880 was exactly that: with
 * several messages selected, the desk's Re-file menu opened below a toolbar that
 * a phone docks to the BOTTOM of the screen, so it was entirely off screen —
 * while this lane stayed green, because phone-width (exit 28) measures what is
 * WIDER than the phone and opened one menu (More), in portrait, on a short list.
 *
 * WHAT IT DOES. For each pop-up the app anchors to a control — the Re-file menu
 * with several rows selected, the classic list's Move to area, the reading pane's
 * More, the sender card's "Move all from … to…", the search box's suggestions and
 * its options form, the compose recipient suggestions — it sets the viewport to
 * 320x568 and 390x844 AND each rotated (568x320, 844x390), loads the view cold,
 * opens the menu, and asserts:
 *
 *   * its box lies inside the visible screen (1px of slack);
 *   * no ancestor that clips (overflow other than visible) cuts it;
 *   * when it is taller than its box it scrolls INSIDE itself (overflow-y auto or
 *     scroll), and after scrolling to the end its LAST item is on screen and is
 *     the topmost element at its center — not under the bottom bar or toolbar;
 *   * the same for its first item before scrolling.
 *
 * Extra areas are created first (and destroyed after) so the Re-file and Move
 * menus are LONGER THAN A 320 px TALL SCREEN: a short menu fitting says nothing
 * about a long one. The table of every menu x size is printed on every run, with
 * the item count, so "all fine" cannot be a menu that never opened (#131).
 *
 * IN-RUN NEGATIVE CONTROLS: the Re-file menu is opened, then (1) pushed 2000 px
 * off the screen with an inline `translate`, and (2) given `overflow: hidden`, so
 * its last item cannot be reached. The probe must name each one or the run fails
 * CONTROLPASSED.
 */
const MENU_SIZES = [
  { width: 320, height: 568 },
  { width: 568, height: 320 },
  { width: 390, height: 844 },
  { width: 844, height: 390 },
];
const EXTRA_AREAS = 14;

/** The measurement, run in the page. Returns a list of problems (empty = fine)
 * plus the numbers, for the table. */
function menuProbe(sel) {
  const el = document.querySelector(sel);
  if (!el) return { missing: true, problems: ["no element matches " + sel] };
  const iw = document.documentElement.clientWidth;
  const ih = window.innerHeight;
  const problems = [];
  const px = (n) => Math.round(n);
  const inView = (r, what) => {
    if (r.top < -1) problems.push(what + " is " + px(-r.top) + "px above the top of the screen");
    if (r.bottom > ih + 1) problems.push(what + " is " + px(r.bottom - ih) + "px below the bottom of the screen");
    if (r.left < -1) problems.push(what + " is " + px(-r.left) + "px past the left edge");
    if (r.right > iw + 1) problems.push(what + " is " + px(r.right - iw) + "px past the right edge");
  };
  const r0 = el.getBoundingClientRect();
  inView(r0, "the menu");
  // A clipping ancestor cuts a menu even when the SCREEN has room for it.
  for (let a = el.offsetParent; a && a !== document.body && a !== document.documentElement; a = a.parentElement) {
    const c = getComputedStyle(a);
    if (c.overflowX === "visible" && c.overflowY === "visible") {
      if (c.position === "fixed") break;
      continue;
    }
    const r = a.getBoundingClientRect();
    const L = r.left + a.clientLeft;
    const T = r.top + a.clientTop;
    const name = (typeof a.className === "string" ? a.className : "").split(" ")[0] || a.tagName.toLowerCase();
    if (c.overflowY !== "visible" && (r0.top < T - 1 || r0.bottom > T + a.clientHeight + 1)) {
      problems.push("the menu is cut off by ." + name + " (overflow-y:" + c.overflowY + ") by " +
        px(Math.max(T - r0.top, r0.bottom - (T + a.clientHeight))) + "px vertically");
    }
    if (c.overflowX !== "visible" && (r0.left < L - 1 || r0.right > L + a.clientWidth + 1)) {
      problems.push("the menu is cut off by ." + name + " (overflow-x:" + c.overflowX + ") sideways");
    }
    if (c.position === "fixed") break;
  }
  const kids = [...el.querySelectorAll('[role="menuitem"], [role="option"], button, input, select, a[href]')].filter(
    (k) => k.getClientRects().length > 0,
  );
  const first = kids[0];
  const last = kids[kids.length - 1];
  const topmost = (k, what) => {
    const r = k.getBoundingClientRect();
    inView(r, what);
    const x = Math.min(Math.max(r.left + r.width / 2, 0), iw - 1);
    const y = Math.min(Math.max(r.top + r.height / 2, 0), ih - 1);
    const hit = document.elementFromPoint(x, y);
    if (!hit || !(el.contains(hit) || hit === el)) {
      problems.push(what + " is covered by " + (hit ? hit.tagName.toLowerCase() + "." + String(hit.className).split(" ")[0] : "nothing"));
    }
  };
  const tall = el.scrollHeight > el.clientHeight + 1;
  const oy = getComputedStyle(el).overflowY;
  if (tall && oy !== "auto" && oy !== "scroll") {
    problems.push("the menu holds " + px(el.scrollHeight) + "px of items in " + px(el.clientHeight) + "px and does not scroll (overflow-y:" + oy + ")");
  }
  if (first) topmost(first, "its first item");
  if (tall && (oy === "auto" || oy === "scroll")) el.scrollTop = el.scrollHeight;
  if (last) topmost(last, "its last item (" + (tall ? "after scrolling to the end" : "no scrolling needed") + ")");
  el.scrollTop = 0;
  return { problems, items: kids.length, box: [px(r0.left), px(r0.top), px(r0.right), px(r0.bottom)], scrolls: tall, iw, ih };
}

async function phoneMenusJmap(page, calls) {
  return page.evaluate(async (calls) => {
    const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
    const accountId = Object.values(sess.primaryAccounts)[0];
    const using = ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail", "urn:mailroom:desk"];
    const methodCalls = calls.map(([name, args, id]) => [name, { accountId, ...args }, id]);
    const res = await fetch(sess.apiUrl, {
      method: "POST",
      credentials: "include",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ using, methodCalls }),
    });
    return (await res.json()).methodResponses;
  }, calls);
}

async function phoneMenusSurfaces(page) {
  const plain = FIX.messages.find((m) => m.subject === "Lunch on Thursday?") || FIX.messages[0];

  // ---- seed: areas enough to overflow a 320 px tall screen -----------------
  await load(page, "#/inbox/all");
  const create = {};
  for (let i = 1; i <= EXTRA_AREAS; i += 1) create["pm" + i] = { name: "Phone menu area " + String(i).padStart(2, "0") };
  const made = await phoneMenusJmap(page, [["Area/set", { create }, "mk"]]);
  const created = (made[0] && made[0][1] && made[0][1].created) || {};
  const createdIds = Object.values(created).map((a) => a.id);
  if (createdIds.length !== EXTRA_AREAS) {
    throw new Fail(32, "PHONEMENUS seed: wanted " + EXTRA_AREAS + " extra areas, the server made " + createdIds.length + ": " + JSON.stringify(made).slice(0, 300));
  }

  const openRefileDesk = async (p) => {
    await waitForDesk(p);
    await until("phone-menus: two desk rows can be selected", 30000, () =>
      p.evaluate(() => document.querySelectorAll("button.desk-sender").length >= 2),
    );
    await p.evaluate(() => {
      const b = document.querySelectorAll("button.desk-sender");
      b[0].click();
      b[1].click();
    });
    await until("phone-menus: the selection toolbar shows 2 selected", 15000, () =>
      p.evaluate(() => /2 selected|^2/.test((document.querySelector(".desk-toolbar-count") || {}).textContent || "")),
    );
    // Re-file is on the bar when there is room for it and listed inside More when
    // there is not (#162, the one-row selection toolbar): either way the menu that
    // opens holds every area, and is held to the same fit.
    await p.evaluate(() => {
      const re = [...document.querySelectorAll(".desk-toolbar button")].find((b) => /^Re-file/.test((b.textContent || "").trim()));
      (re || document.querySelector(".desk-toolbar .desk-toolbar-more > button")).click();
    });
    await waitForSelectorD(p, '.desk-toolbar [role="menu"]', { timeout: 10000 });
  };

  const MENUS = [
    {
      name: "desk-refile-2-selected",
      hash: "#/inbox/all",
      sel: '.desk-toolbar [role="menu"]',
      minItems: EXTRA_AREAS,
      open: openRefileDesk,
    },
    {
      name: "list-move-to-area",
      hash: "#/all",
      sel: '.list-toolbar [role="menu"]',
      minItems: EXTRA_AREAS,
      open: async (p) => {
        await waitForSelectorD(p, "ul.messages > li input[type=checkbox]", { timeout: 30000 });
        await p.click("ul.messages > li input[type=checkbox]");
        await until("phone-menus: the list's Move to area is offered", 15000, () =>
          p.evaluate(() => [...document.querySelectorAll(".list-toolbar button")].some((n) => /^Move to area/.test((n.textContent || "").trim()))),
        );
        await p.evaluate(() => {
          [...document.querySelectorAll(".list-toolbar button")].find((n) => /^Move to area/.test((n.textContent || "").trim())).click();
        });
        await waitForSelectorD(p, '.list-toolbar [role="menu"]', { timeout: 10000 });
      },
    },
    {
      // The composer's More menu (#162): strike, code, picture, table, clear
      // formatting, undo and redo, colors, indent... a long menu hung from a bar
      // near the top of a short screen.
      name: "composer-more",
      hash: "#/inbox/all",
      sel: 'section.compose .editor-toolbar [role="menu"]',
      minItems: 10,
      open: async (p) => {
        await waitForDesk(p);
        await p.keyboard.press("c");
        await waitForSelectorD(p, 'section.compose[role="dialog"]', { timeout: 30000 });
        await waitForEditor(p);
        await p.click('section.compose .editor-toolbar button[data-tool="more"]');
        await waitForSelectorD(p, 'section.compose .editor-toolbar [role="menu"]', { timeout: 10000 });
      },
    },
    {
      name: "composer-text-style",
      hash: "#/inbox/all",
      sel: 'section.compose .editor-toolbar [role="menu"]',
      minItems: 8,
      open: async (p) => {
        await waitForDesk(p);
        await p.keyboard.press("c");
        await waitForSelectorD(p, 'section.compose[role="dialog"]', { timeout: 30000 });
        await waitForEditor(p);
        await p.click('section.compose .editor-toolbar button[data-tool="textStyle"]');
        await waitForSelectorD(p, 'section.compose .editor-toolbar [role="menu"]', { timeout: 10000 });
      },
    },
    {
      name: "reading-pane-more",
      hash: "#/all?m=" + plain.id,
      sel: '.pane-menu[role="menu"]',
      minItems: 3,
      open: async (p) => {
        await waitForSelectorD(p, ".thread-toolbar .pane-more > button", { timeout: 30000 });
        await p.click(".thread-toolbar .pane-more > button");
        await waitForSelectorD(p, '.pane-menu[role="menu"]', { timeout: 10000 });
      },
    },
    {
      name: "sender-card-move-all",
      hash: "#/all?m=" + FIX.attachment.id,
      sel: '.sender-popover [role="menu"]',
      minItems: EXTRA_AREAS,
      open: async (p) => {
        await waitForSelectorD(p, "button.message-from-button", { timeout: 30000 });
        await p.click("button.message-from-button");
        await waitForSelectorD(p, '.sender-popover[role="dialog"]', { timeout: 30000 });
        // The card's count is a `from:` search; until the index has caught up it
        // closes the menu again, so click until the menu stays (as moveToAreaSurfaces does).
        await until(
          "phone-menus: the sender card's Move all menu is open",
          60000,
          async () => {
            const open = await p.evaluate(() => !!document.querySelector('.sender-popover [role="menu"]'));
            if (open) return true;
            await p.evaluate(() => {
              const b = [...document.querySelectorAll('.sender-popover[role="dialog"] button')].find(
                (n) => /^Move all from .* to…/.test((n.textContent || "").trim()) && !n.disabled,
              );
              if (b) b.click();
              else {
                // Behind the compact card's More (⋯) button (v1.105 beta 3, #179).
                const more = document.querySelector('.sender-popover[role="dialog"] button[aria-label="More actions"]');
                if (more && more.getAttribute("aria-expanded") !== "true") more.click();
              }
            });
            return false;
          },
          32,
        );
      },
    },
    {
      // The compact card's More panel (#151, #179): Move all and Create a rule. On a
      // phone it is a bottom panel fixed to the screen; the check is that every
      // button in it is on screen, reachable and not covered, at all four sizes.
      name: "sender-card-more",
      hash: "#/all?m=" + FIX.attachment.id,
      sel: ".sender-popover .sender-more",
      minItems: 2,
      open: async (p) => {
        await waitForSelectorD(p, "button.message-from-button", { timeout: 30000 });
        await p.click("button.message-from-button");
        await waitForSelectorD(p, '.sender-popover[role="dialog"]', { timeout: 30000 });
        await waitForSelectorD(p, '.sender-popover[role="dialog"] button[aria-label="More actions"]', { timeout: 30000 });
        await p.click('.sender-popover[role="dialog"] button[aria-label="More actions"]');
        await waitForSelectorD(p, ".sender-popover .sender-more", { timeout: 10000 });
      },
    },
    {
      // The card's Change area menu: as long as the areas the check seeded, so a
      // short menu fitting says nothing about a long one.
      name: "sender-card-change-area",
      hash: "#/all?m=" + FIX.attachment.id,
      sel: '.sender-popover .sender-area [role="menu"]',
      minItems: EXTRA_AREAS,
      open: async (p) => {
        await waitForSelectorD(p, "button.message-from-button", { timeout: 30000 });
        await p.click("button.message-from-button");
        await waitForSelectorD(p, '.sender-popover[role="dialog"]', { timeout: 30000 });
        await waitForSelectorD(p, ".sender-popover .sender-area button", { timeout: 30000 });
        await p.click(".sender-popover .sender-area button");
        await waitForSelectorD(p, '.sender-popover .sender-area [role="menu"]', { timeout: 10000 });
      },
    },
    {
      name: "search-suggestions",
      hash: "#/all",
      sel: "ul.search-suggestions",
      minItems: 1,
      open: async (p) => {
        await waitForSelectorD(p, "ul.messages > li", { timeout: 30000 });
        await p.click("input.search-input");
        await p.keyboard.sendCharacter("from:");
        await waitForSelectorD(p, "ul.search-suggestions", { timeout: 10000 });
      },
    },
    {
      name: "search-options-form",
      hash: "#/all",
      sel: "#search-options",
      minItems: 11,
      open: async (p) => {
        await waitForSelectorD(p, 'button[aria-controls="search-options"]', { timeout: 30000 });
        // Clipped until the box has focus below 400 px (#802), so focus it first.
        await p.focus("input.search-input");
        await p.click('button[aria-controls="search-options"]');
        await waitForSelectorD(p, "#search-options", { timeout: 10000 });
      },
    },
    {
      name: "compose-recipient-suggestions",
      hash: "#/inbox/all?compose=new",
      sel: "ul.recipient-suggestions",
      minItems: 1,
      open: async (p) => {
        await waitForSelectorD(p, 'section.compose[role="dialog"] input.compose-chip-text', { timeout: 30000 });
        await p.click('section.compose[role="dialog"] input.compose-chip-text');
        await p.keyboard.sendCharacter("ada");
        await waitForSelectorD(p, "ul.recipient-suggestions", { timeout: 15000 });
      },
    },
  ];

  const setSize = (size) => page.setViewport({ ...size, deviceScaleFactor: 3, isMobile: true, hasTouch: true });
  const rows = [];
  const failures = [];
  try {
    // ---- the probe must SEE the two faults before it is trusted --------------
    await setSize(MENU_SIZES[0]);
    const controls = [
      {
        name: "refile-pushed-off-screen",
        fault: () => document.querySelector('.desk-toolbar [role="menu"]').style.setProperty("translate", "0 2000px"),
        want: "below the bottom",
      },
      {
        name: "refile-cannot-scroll",
        fault: () => {
          const m = document.querySelector('.desk-toolbar [role="menu"]');
          m.style.setProperty("max-height", "120px");
          m.style.setProperty("overflow-y", "hidden");
        },
        want: "does not scroll",
      },
    ];
    for (const c of controls) {
      tally.controlsRun += 1;
      await load(page, "#/inbox/all");
      await openRefileDesk(page);
      await page.evaluate(c.fault);
      await sleep(200);
      const got = await page.evaluate(menuProbe, '.desk-toolbar [role="menu"]');
      if (!got.problems.some((s) => s.indexOf(c.want) >= 0)) {
        throw new Fail(
          10,
          "CONTROLPASSED phone-menus/" + c.name + ": the probe did not report `" + c.want + "` with the fault injected (" +
            JSON.stringify(got.problems) + ") - a clean verdict from it would mean nothing",
        );
      }
      tally.controlsTripped += 1;
    }

    // ---- every menu, every size ---------------------------------------------
    for (const size of MENU_SIZES) {
      await setSize(size);
      for (const m of MENUS) {
        await load(page, m.hash);
        await m.open(page);
        await sleep(300);
        const got = await page.evaluate(menuProbe, m.sel);
        const problems = got.problems.slice();
        if (!got.missing && got.items < m.minItems) {
          problems.push("only " + got.items + " items, wanted at least " + m.minItems + " (the seed did not reach this menu, so a clean verdict would prove little)");
        }
        rows.push({ menu: m.name, size: size.width + "x" + size.height, items: got.items, box: got.box, problems });
        if (problems.length) {
          failures.push("PHONEMENUS " + m.name + " at " + size.width + "x" + size.height + ":\n  " + problems.join("\n  "));
          if (SHOTS) {
            await page.screenshot({ path: "/tmp/shots/phonemenus-" + m.name + "-" + size.width + "x" + size.height + ".png" });
          }
        }
      }
    }
  } finally {
    await page.setViewport({ width: 1680, height: 1100 });
    if (createdIds.length) {
      await load(page, "#/inbox/all");
      await phoneMenusJmap(page, [["Area/set", { destroy: createdIds }, "rm"]]);
    }
  }
  // The table, every run: the number of menus examined is a denominator.
  console.log("phone-menus       menu x size (items, box left,top,right,bottom):");
  for (const r of rows) {
    console.log("  " + (r.problems.length ? "CLIPPED " : "ok      ") + r.menu.padEnd(30) + r.size.padEnd(9) + " items=" + r.items + " box=" + JSON.stringify(r.box));
  }
  if (failures.length) {
    throw new Fail(32, failures.join("\n") + "\nPHONEMENUS " + failures.length + " of " + rows.length + " menu checks failed");
  }
  tally.phoneMenus = 1;
  console.log(
    "phone-menus       " + rows.length + " menu checks (" + MENUS.length + " menus x " + MENU_SIZES.length +
      " sizes, portrait and landscape) on screen, scrollable to the last item, not covered; 2 probe controls tripped",
  );
}


// ---------------------------------------------------------------------------
// THE WRAP GUARD (#162/#151). Exit 37, WRAP.
// ---------------------------------------------------------------------------
//
// No toolbar wraps. The survey that preceded v1.105 found the composer's formatting
// bar on thirty lines at 760 px, the Send row on three, the desk's selection bar on
// two at an ordinary laptop's width — and nothing in the suite noticed, because
// axe judges names and contrast and the phone pass judges the PAGE's width. A bar
// that wraps hides its controls on a line nobody looks at; one that overflows
// sideways hides them off the edge.
//
// WHAT IT MEASURES. At 1440, 1024, 768, 390 and 320 px, for each toolbar — the
// composer's formatting bar, its Send row (new message, and a reply, which has
// Send & archive), the reading toolbar, the desk's selection toolbar and the top
// bar — the controls' vertical centers are clustered: more than one cluster is a
// second line. And the row's own scrollWidth against its clientWidth: a row that
// stayed on one line by running past its edge fails too.
//
// ⚠ IN-RUN NEGATIVE CONTROLS, because a guard that has never gone red is a claim:
//   (1) a wide dummy control is added to each toolbar with wrapping switched on —
//       the measure must name a second line;
//   (2) a dummy 3000 px wide control is added to the reading toolbar with wrapping
//       off — the measure must name the overflow.
// If either stays clean, the run fails with CONTROLPASSED.
const WRAP_SIZES = [
  { width: 1440, height: 900, mobile: false },
  { width: 1024, height: 768, mobile: false },
  { width: 768, height: 1024, mobile: false },
  { width: 390, height: 844, mobile: true },
  { width: 320, height: 568, mobile: true },
];

/** Runs in the page. `sel` names the toolbar; the verdict says how many lines its
 * controls are on and how far it overflows. Controls inside a menu or a listbox are
 * not part of the row (they are laid out where they open). */
function oneLineProbe(sel) {
  const c = document.querySelector(sel);
  if (!c) return { missing: true, sel };
  const visible = (el) => {
    const r = el.getBoundingClientRect();
    const cs = getComputedStyle(el);
    return r.width > 0 && r.height > 0 && cs.visibility !== "hidden" && cs.display !== "none";
  };
  const items = [...c.querySelectorAll("button, select, input, a[href], [role=status], .brand, .desk-toolbar-count, .compose-save-state")].filter(
    (el) => visible(el) && !el.closest('[role="menu"], [role="listbox"], .search-suggestions, .editor-palette'),
  );
  const lines = [];
  for (const el of items) {
    const r = el.getBoundingClientRect();
    const mid = r.top + r.height / 2;
    const line = lines.find((l) => Math.abs(l.mid - mid) <= Math.min(l.h, r.height) / 2);
    if (line) line.n += 1;
    else lines.push({ mid, h: r.height, n: 1 });
  }
  const box = c.getBoundingClientRect();
  return {
    sel,
    items: items.length,
    lines: lines.length,
    overflowX: Math.round(c.scrollWidth - c.clientWidth),
    width: Math.round(box.width),
    pageOverflow: Math.round(document.documentElement.scrollWidth - document.documentElement.clientWidth),
  };
}

/**
 * THE DESK'S PICTURES (#151), only when A11Y_SHOT_DIR asked for screenshots: the
 * All tab and an area's tab showing its line and its drawer, at 1440 and 390 px,
 * light and dark — plus the 1680 px All tab the README and the guide show
 * (docs/images/desk-light.png, desk-dark.png). They are taken from the lane's own
 * fixture, so a picture in the documentation is a picture of this desk and not
 * of a mock-up.
 */
async function deskShots(page) {
  if (!SHOTS) return;
  const sizes = [
    { name: "1440", width: 1440, height: 900, mobile: false },
    { name: "390", width: 390, height: 844, mobile: true },
  ];
  const views = [
    { name: "all", open: async () => { await load(page, "#/inbox/all"); await waitForDesk(page); } },
    { name: "area-line-drawer", open: async () => { await openFixtureDrawerTab(page); } },
  ];
  try {
    for (const theme of [THEMES[0], THEMES[1]]) {
      await chooseTheme(page, theme);
      for (const size of sizes) {
        await page.setViewport({ width: size.width, height: size.height, deviceScaleFactor: size.mobile ? 2 : 1, isMobile: size.mobile, hasTouch: size.mobile });
        for (const view of views) {
          await view.open();
          await sleep(600);
          await page.screenshot({ path: "/tmp/shots/desk-" + view.name + "-" + size.name + "-" + theme.name + ".png" });
          console.log("shot desk-" + view.name + "-" + size.name + "-" + theme.name);
        }
      }
      await page.setViewport({ width: 1680, height: 1100 });
      await load(page, "#/inbox/all");
      await waitForDesk(page);
      await sleep(600);
      await page.screenshot({ path: "/tmp/shots/docs-desk-" + theme.name + ".png" });
      console.log("shot docs-desk-" + theme.name);
    }
  } finally {
    await page.setViewport({ width: 1680, height: 1100 });
    await chooseTheme(page, THEMES[0]);
  }
}

/** Runs in the page. For a COLUMN of links (the Settings section list): the column
 * has no row to count lines on, so the question is whether any LABEL breaks onto a
 * second line, and whether the column or the page runs past its edge. `items` is
 * the number of links measured, the denominator a verdict is worth. */
function columnProbe(sel) {
  const c = document.querySelector(sel);
  if (!c) return { missing: true, sel };
  const links = [...c.querySelectorAll("a[href]")].filter((a) => a.getClientRects().length > 0);
  const wrapped = [];
  for (const a of links) {
    const r = a.getBoundingClientRect();
    const lh = parseFloat(getComputedStyle(a).lineHeight) || parseFloat(getComputedStyle(a).fontSize) * 1.3;
    const pad = parseFloat(getComputedStyle(a).paddingTop) + parseFloat(getComputedStyle(a).paddingBottom);
    if (r.height - pad > lh * 1.6) wrapped.push((a.textContent || "").trim());
  }
  return {
    sel,
    items: links.length,
    wrapped,
    overflowX: Math.round(c.scrollWidth - c.clientWidth),
    pageOverflow: Math.round(document.documentElement.scrollWidth - document.documentElement.clientWidth),
  };
}

/** Runs in the page. The pinned sender card must fit the screen WITHOUT scrolling
 * inside itself: all of it on screen, and nothing in it past its own bottom edge. */
function cardFitProbe() {
  const c = document.querySelector('.sender-popover[role="dialog"]');
  if (!c) return { missing: true };
  const r = c.getBoundingClientRect();
  return {
    scrollH: c.scrollHeight,
    clientH: c.clientHeight,
    top: Math.round(r.top),
    bottom: Math.round(r.bottom),
    ih: window.innerHeight,
  };
}

/** The ways the pinned card can fail to fit, from `cardFitProbe`. */
function cardFitProblems(f) {
  if (f.missing) return ["the card is not open, so nothing was measured"];
  const bad = [];
  if (f.scrollH > f.clientH + 1) bad.push("it scrolls inside itself (" + f.scrollH + "px of content in " + f.clientH + "px)");
  if (f.top < -1) bad.push("it starts " + -f.top + "px above the screen");
  if (f.bottom > f.ih + 1) bad.push("it ends " + (f.bottom - f.ih) + "px below the screen");
  return bad;
}

async function wrapGuardSurfaces(page) {
  const plain = FIX.messages.find((m) => m.subject === "Lunch on Thursday?") || FIX.messages[0];
  const failures = [];
  let measured = 0;
  // `scrolls` is for a row that is MEANT to run past its edge: the desk's tab row
  // scrolls sideways when the areas do not fit (#151). It still must not wrap, and
  // it still must not push the PAGE sideways — what is not asked of it is that
  // every tab be visible at once.
  const judge = (size, name, v, scrolls = false) => {
    measured += 1;
    if (v.missing) return failures.push("WRAP " + name + " at " + size.width + "px: no `" + v.sel + "` on the page, so nothing was measured");
    if (v.items < 2) return failures.push("WRAP " + name + " at " + size.width + "px: only " + v.items + " control(s) found in `" + v.sel + "` — a verdict from that proves little");
    if (v.lines > 1) failures.push("WRAP " + name + " at " + size.width + "px is on " + v.lines + " lines (" + v.items + " controls, " + v.width + "px wide)");
    if (scrolls) {
      if (v.pageOverflow > 1) failures.push("WRAP " + name + " at " + size.width + "px pushes the page " + v.pageOverflow + "px wider than the screen");
    } else if (v.overflowX > 1) {
      failures.push("WRAP " + name + " at " + size.width + "px overflows its own width by " + v.overflowX + "px");
    }
  };
  const waitPane = async () => {
    await waitForSelectorD(page, "aside.thread-pane .thread-toolbar", { timeout: 30000 });
    await until("wrap guard: the open message is " + JSON.stringify(plain.subject), 30000, () =>
      page.evaluate((subj) => {
        const h = document.querySelector("h1.thread-subject");
        return !!h && h.textContent.indexOf(subj) >= 0;
      }, plain.subject),
    );
  };

  /** The negative controls, on one toolbar. */
  const controlOn = async (size, name, sel, mode) => {
    tally.controlsRun += 1;
    await page.evaluate((s, m) => {
      const c = document.querySelector(s);
      if (m === "wrap") {
        c.setAttribute("data-wrap-control", "1");
        c.style.setProperty("flex-wrap", "wrap");
      }
      for (let i = 0; i < (m === "wrap" ? 3 : 1); i += 1) {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "button";
        b.setAttribute("data-wrap-dummy", "1");
        b.textContent = "dummy control";
        b.style.cssText = m === "wrap" ? "flex:none;width:70%;" : "flex:none;width:3000px;";
        c.appendChild(b);
      }
    }, sel, mode);
    await sleep(300);
    const v = await page.evaluate(oneLineProbe, sel);
    await page.evaluate((s) => {
      const c = document.querySelector(s);
      for (const d of c.querySelectorAll("[data-wrap-dummy]")) d.remove();
      if (c.hasAttribute("data-wrap-control")) {
        c.removeAttribute("data-wrap-control");
        c.style.removeProperty("flex-wrap");
      }
    }, sel);
    const named = mode === "wrap" ? v.lines > 1 : v.overflowX > 1;
    if (!named) {
      throw new Fail(
        10,
        "CONTROLPASSED wrap-guard/" + name + "/" + mode + " at " + size.width + "px: a wide control added to `" + sel + "` was not reported (" + JSON.stringify(v) +
          ") — a clean verdict from the guard would mean nothing",
      );
    }
    tally.controlsTripped += 1;
  };

  try {
    for (const size of WRAP_SIZES) {
      await page.setViewport({ width: size.width, height: size.height, deviceScaleFactor: size.mobile ? 3 : 1, isMobile: size.mobile, hasTouch: size.mobile });
      const control = size.width === 1024;

      // ---- the desk: the top bar, and the selection toolbar with two rows picked
      await load(page, "#/inbox/all");
      await waitForDesk(page);
      await sleep(300);
      judge(size, "top bar", await page.evaluate(oneLineProbe, ".topbar"));
      if (control) await controlOn(size, "top-bar", ".topbar", "wrap");
      // THE DESK'S TAB ROW (#151): one line at every width, scrolling sideways
      // rather than wrapping when the areas do not fit, with the selected tab
      // kept in view.
      judge(size, "desk tab row", await page.evaluate(oneLineProbe, ".desk-tabs"), true);
      const inView = await page.evaluate(() => {
        const row = document.querySelector(".desk-tabs");
        const sel = row && row.querySelector('[aria-selected="true"]');
        if (!row || !sel) return false;
        const r = row.getBoundingClientRect();
        const t = sel.getBoundingClientRect();
        return t.left >= r.left - 1 && t.right <= r.right + 1;
      });
      measured += 1;
      if (!inView) failures.push("WRAP desk tab row at " + size.width + "px: the selected tab is not inside the visible part of the row");
      if (control) await controlOn(size, "desk-tabs", ".desk-tabs", "wrap");
      // ...and the LAST tab, which at the narrow widths starts off-screen: selecting it
      // must bring it into view, and the row must still be one line.
      await page.evaluate(() => {
        const tabs = [...document.querySelectorAll('.desk-tabs [role="tab"]')];
        tabs[tabs.length - 1].click();
      });
      await sleep(500);
      const lastInView = await page.evaluate(() => {
        const row = document.querySelector(".desk-tabs");
        const tabs = [...row.querySelectorAll('[role="tab"]')];
        const last = tabs[tabs.length - 1];
        const r = row.getBoundingClientRect();
        const t = last.getBoundingClientRect();
        return { selected: last.getAttribute("aria-selected") === "true", inView: t.left >= r.left - 1 && t.right <= r.right + 1, scrolled: Math.round(row.scrollLeft) };
      });
      judge(size, "desk tab row (last tab selected)", await page.evaluate(oneLineProbe, ".desk-tabs"), true);
      if (!lastInView.selected || !lastInView.inView) {
        failures.push("WRAP desk tab row at " + size.width + "px: the last tab, once selected, is not inside the visible part of the row " + JSON.stringify(lastInView));
      }
      await load(page, "#/inbox/all");
      await waitForDesk(page);
      await sleep(300);
      await until("wrap guard: two desk rows can be selected", 30000, () =>
        page.evaluate(() => document.querySelectorAll("button.desk-sender").length >= 2),
      );
      await page.evaluate(() => {
        const b = document.querySelectorAll("button.desk-sender");
        b[0].click();
        b[1].click();
      });
      await until("wrap guard: the selection toolbar shows 2 selected", 15000, () =>
        page.evaluate(() => /2 selected|^2/.test((document.querySelector(".desk-toolbar-count") || {}).textContent || "")),
      );
      await sleep(300);
      judge(size, "desk selection toolbar", await page.evaluate(oneLineProbe, ".desk-toolbar"));
      if (control) await controlOn(size, "desk-selection", ".desk-toolbar", "wrap");

      // ---- the reading toolbar
      await load(page, "#/all?m=" + plain.id);
      await waitPane();
      await sleep(400);
      judge(size, "reading toolbar", await page.evaluate(oneLineProbe, ".thread-toolbar"));
      if (control) {
        await controlOn(size, "reading", ".thread-toolbar", "wrap");
        await controlOn(size, "reading", ".thread-toolbar", "overflow");
      }

      // ---- the sender card's action row, and (on a desktop) the whole card ------
      // The compact card (#151): its one row of short actions must stay one row at
      // every width, and on a desktop screen the card must show whole, with no
      // scrolling inside it. 1024 x 768 is the size the design named.
      await page.click("button.message-from-button");
      await waitForSelectorD(page, '.sender-popover[role="dialog"]', { timeout: 30000 });
      await until("wrap guard: the sender card's action row has its buttons", 30000, () =>
        page.evaluate(() => document.querySelectorAll(".sender-popover .sender-actions-row > *").length >= 4),
      );
      await sleep(500);
      judge(size, "sender card action row", await page.evaluate(oneLineProbe, ".sender-popover .sender-actions-row"));
      if (control) await controlOn(size, "sender-card-row", ".sender-popover .sender-actions-row", "wrap");
      if (size.width >= 760) {
        measured += 1;
        const fit = await page.evaluate(cardFitProbe);
        const bad = cardFitProblems(fit);
        if (bad.length) failures.push("SENDERCARD at " + size.width + "x" + size.height + ": " + bad.join("; "));
        if (control) {
          // The card made taller than the screen must be named, or the check says nothing.
          tally.controlsRun += 1;
          await page.evaluate(() => {
            const d = document.createElement("div");
            d.setAttribute("data-card-dummy", "1");
            d.style.cssText = "height:900px;flex:none";
            document.querySelector('.sender-popover[role="dialog"]').appendChild(d);
          });
          await sleep(300);
          const grown = cardFitProblems(await page.evaluate(cardFitProbe));
          await page.evaluate(() => document.querySelector("[data-card-dummy]").remove());
          if (grown.length === 0) {
            throw new Fail(
              10,
              "CONTROLPASSED wrap-guard/sender-card-fit at " + size.width + "x" + size.height +
                ": a card 900px taller was not reported — a clean verdict from the check would mean nothing",
            );
          }
          tally.controlsTripped += 1;
        }
      }
      await page.keyboard.press("Escape");
      await until("wrap guard: the sender card closed", 10000, () =>
        page.evaluate(() => !document.querySelector('.sender-popover[role="dialog"]')),
      );

      // ---- the Settings section column -----------------------------------------
      // A column, not a row: what must hold is that no label breaks onto a second
      // line and nothing runs past the column's or the page's edge. (On a phone the
      // column is the first screen, so it is measured there too.)
      await load(page, "#/settings");
      await waitForSelectorD(page, ".settings-nav .settings-nav-link", { timeout: 30000 });
      await sleep(300);
      {
        measured += 1;
        const v = await page.evaluate(columnProbe, ".settings-nav");
        if (v.missing) failures.push("WRAP settings section column at " + size.width + "px: no `.settings-nav`");
        else {
          if (v.items < 10) failures.push("WRAP settings section column at " + size.width + "px: only " + v.items + " links measured");
          if (v.wrapped.length) failures.push("WRAP settings section column at " + size.width + "px: labels on two lines: " + v.wrapped.join(", "));
          if (v.overflowX > 1) failures.push("WRAP settings section column at " + size.width + "px overflows by " + v.overflowX + "px");
          if (v.pageOverflow > 1) failures.push("WRAP settings page at " + size.width + "px scrolls sideways by " + v.pageOverflow + "px");
        }
        if (control) {
          // A label squeezed into a narrow link must be named as wrapped, and one
          // too wide to fit must be named as overflowing.
          for (const mode of ["wrap", "overflow"]) {
            tally.controlsRun += 1;
            await page.evaluate((m) => {
              const a = document.createElement("a");
              a.href = "#/settings/areas";
              a.className = "settings-nav-link";
              a.setAttribute("data-wrap-dummy", "1");
              a.textContent = "Dummy label that is far too long to fit on one line of this column";
              if (m === "overflow") a.style.cssText = "white-space:nowrap;width:3000px";
              document.querySelector(".settings-nav ul").appendChild(a);
            }, mode);
            await sleep(300);
            const got = await page.evaluate(columnProbe, ".settings-nav");
            await page.evaluate(() => document.querySelector(".settings-nav [data-wrap-dummy]").remove());
            const named = mode === "wrap" ? got.wrapped.length > 0 : got.overflowX > 1;
            if (!named) {
              throw new Fail(
                10,
                "CONTROLPASSED wrap-guard/settings-column/" + mode + " at " + size.width + "px: a dummy link was not reported (" + JSON.stringify(got) +
                  ") — a clean verdict from the guard would mean nothing",
              );
            }
            tally.controlsTripped += 1;
          }
        }
      }

      // ---- the composer: a new message, and a reply (which also has Send & archive)
      await load(page, "#/inbox/all");
      await waitForDesk(page);
      await page.keyboard.press("c");
      await waitForSelectorD(page, 'section.compose[role="dialog"]', { timeout: 30000 });
      await waitForEditor(page);
      await sleep(400);
      judge(size, "composer formatting bar", await page.evaluate(oneLineProbe, "section.compose .editor-toolbar"));
      judge(size, "composer Send row", await page.evaluate(oneLineProbe, "section.compose .compose-actions"));
      if (control) {
        await controlOn(size, "composer-format", "section.compose .editor-toolbar", "wrap");
        await controlOn(size, "composer-send", "section.compose .compose-actions", "wrap");
      }
      await discardComposer(page);

      await load(page, "#/all?m=" + plain.id);
      await waitPane();
      await page.evaluate(() => document.activeElement && document.activeElement.blur && document.activeElement.blur());
      await page.keyboard.press("r");
      await waitForSelectorD(page, 'section.compose[role="dialog"]', { timeout: 30000 });
      await waitForEditor(page);
      await sleep(400);
      judge(size, "reply composer formatting bar", await page.evaluate(oneLineProbe, "section.compose .editor-toolbar"));
      judge(size, "reply composer Send row", await page.evaluate(oneLineProbe, "section.compose .compose-actions"));
      await discardComposer(page);
    }
  } finally {
    await page.setViewport({ width: 1680, height: 1100 });
  }
  if (failures.length) {
    throw new Fail(37, failures.join("\n") + "\nWRAP " + failures.length + " problem(s) in " + measured + " measurements");
  }
  tally.wrapGuard = 1;
  console.log(
    "wrap-guard        " + measured + " toolbar measurements (" + WRAP_SIZES.map((x) => x.width).join(", ") +
      " px): every toolbar on one line, none overflowing; the injected wide controls were reported",
  );
}

// ---------------------------------------------------------------------------
// The v1.103 hardening, in a real browser against the real server (ADR-056)
// ---------------------------------------------------------------------------
//
// Two things jsdom and a fake scanner cannot prove, proven here:
//
//   1. THE RISKY-FILE QUESTION. A download of a program (setup.exe) or of a name
//      built to hide one (invoice.pdf.exe) asks first, in an alertdialog whose
//      focus starts on Cancel. Cancel and Escape download NOTHING; "Download
//      anyway" does. The same click on an ordinary PDF downloads with no
//      question at all.
//
//      ⚠ "NOTHING WAS DOWNLOADED" IS AN ABSENCE, and an absence proves nothing
//      about an observer that cannot see. So the observer (the browser's own
//      Browser.downloadWillBegin events, enabled for this run) is shown to work
//      by the CONTROL: the PDF's download is observed, by the same observer, in
//      the same page, a few seconds before the Cancel assertions are trusted.
//      "Download anyway" is a second positive.
//
//   2. THE RE-CHECK ON OPEN, against the shipped clamd (scripts/a11y-e2e.sh seeds
//      it). Four messages, one stored verdict shape (`clean`), four outcomes, in
//      an order that matters: a flag PROPAGATES to every copy of the same bytes
//      (store.writeVerdicts), so the three controls are fetched BEFORE the
//      message under test.
//
// The downloads are fetched with the page's own session, through the real
// /jmap/download route. Nothing here opens these messages in the reading pane
// first: that fetch would enqueue an open-time re-scan JOB (OnOpen), and a
// refusal produced by the job instead of the synchronous check would look the
// same from here. The UI is used AFTER, to see what the product shows for the
// verdict the re-scan wrote.

const DL_DIR = "/tmp/e2e-dl";

/**
 * The browser's downloads, as the BROWSER reports them. `begun` is every
 * download that started, with the name it would have saved under.
 */
async function downloadObserver(browser) {
  fs.mkdirSync(DL_DIR, { recursive: true });
  const session = await browser.target().createCDPSession();
  const begun = [];
  session.on("Browser.downloadWillBegin", (e) => begun.push({ guid: e.guid, name: e.suggestedFilename, url: e.url, state: "begun" }));
  session.on("Browser.downloadProgress", (e) => {
    const d = begun.find((x) => x.guid === e.guid);
    if (d) d.state = e.state;
  });
  await session.send("Browser.setDownloadBehavior", { behavior: "allow", downloadPath: DL_DIR, eventsEnabled: true });
  return { begun, session };
}

/** The attachment link in the open reading pane for `name`, as a handle. */
async function attachmentLink(page, name) {
  const handle = await page.evaluateHandle((want) => {
    const li = [...document.querySelectorAll("ul.attachments > li")].find((l) => {
      const n = l.querySelector(".attachment-name");
      return n && n.textContent === want;
    });
    return li ? li.querySelector("a.attachment-download") || li.querySelector("a.attachment") : null;
  }, name);
  const el = handle.asElement();
  if (!el) {
    const ctx = await page.evaluate(() => ({
      url: location.hash,
      subject: (document.querySelector("h1.thread-subject") || {}).textContent || null,
      names: [...document.querySelectorAll("ul.attachments .attachment-name")].map((n) => n.textContent),
    }));
    throw new Fail(34, "RISKY no attachment link named " + name + " in the open message: " + JSON.stringify(ctx));
  }
  return el;
}

/** The reading pane is still on the risky message. */
const riskyMessageOpen = (page) =>
  page.evaluate((s) => {
    const h = document.querySelector("h1.thread-subject");
    return !!h && h.textContent.indexOf(s) >= 0;
  }, FIX.risky.subject);

async function openTheRiskyMessage(page) {
  await load(page, "#/all?m=" + FIX.risky.id);
  await waitForSelectorD(page, "aside.thread-pane", { timeout: 30000 });
  await until("the open message is the risky fixture", 30000, () =>
    page.evaluate((s) => {
      const h = document.querySelector("h1.thread-subject");
      return !!h && h.textContent.indexOf(s) >= 0;
    }, FIX.risky.subject),
  );
  await waitForSelectorD(page, "ul.attachments", { timeout: 30000 });
  await until("all three attachments are listed", 30000, () =>
    page.evaluate(() => document.querySelectorAll("ul.attachments > li .attachment-name").length >= 3),
  );
}

const dialogOpen = (page) => page.evaluate(() => !!document.querySelector('[role="alertdialog"]'));
const dialogGone = (page, label) =>
  until(label, 10000, async () => !(await dialogOpen(page)), 34);

/** What the open dialog is, from the accessibility tree and the focus. */
async function riskyDialogState(page) {
  const snap = await axSnapshot(page, '[role="alertdialog"]');
  const focus = await page.evaluate(() => {
    const d = document.querySelector('[role="alertdialog"]');
    const a = document.activeElement;
    return {
      inside: !!d && !!a && d.contains(a),
      text: a ? (a.textContent || "").trim() : "",
      body: d ? (d.querySelector("#risky-download-body") || {}).textContent || "" : "",
      buttons: d ? [...d.querySelectorAll("button")].map((b) => (b.textContent || "").trim()) : [],
    };
  });
  return { role: snap && snap.role, name: snap && snap.name, ...focus };
}

/** Clicks the link for `name` and waits for the question. */
async function askAbout(page, name) {
  const link = await attachmentLink(page, name);
  await link.click();
  await until("the question about " + name + " is on screen", 15000, () => dialogOpen(page), 34);
  await sleep(150);
}

/** Waits `ms` and returns how many downloads the browser started in that time. */
async function downloadsDuring(obs, ms) {
  const before = obs.begun.length;
  await sleep(ms);
  return obs.begun.length - before;
}

async function riskyDownloadStep(page, browser) {
  const obs = await downloadObserver(browser);
  await openTheRiskyMessage(page);

  // ---- 0. the control FIRST: an ordinary PDF downloads with no question -------
  // The download is observed by the same observer used for every absence below.
  {
    const link = await attachmentLink(page, "statement.pdf");
    const before = obs.begun.length;
    await link.click();
    let asked = false;
    const t0 = Date.now();
    while (obs.begun.length === before && Date.now() - t0 < 20000) {
      if (await dialogOpen(page)) asked = true;
      await sleep(100);
    }
    if (asked || (await dialogOpen(page))) {
      throw new Fail(34, "RISKY the ordinary PDF (statement.pdf) asked a risky-file question");
    }
    const got = obs.begun.slice(before);
    if (got.length !== 1 || got[0].name !== "statement.pdf") {
      throw new Fail(
        34,
        "RISKY CONTROL: statement.pdf's download was not observed (saw " + JSON.stringify(got) +
          "), so nothing below that says `nothing was downloaded` can be trusted",
      );
    }
    console.log("risky control: statement.pdf downloaded with no question, observed as " + JSON.stringify(got[0].name));
  }

  // ---- 1. setup.exe: asks, Cancel is focused ------------------------------------
  await askAbout(page, "setup.exe");
  const st = await riskyDialogState(page);
  if (st.role !== "alertdialog" || st.name !== "Download setup.exe?") {
    throw new Fail(34, "RISKY the question is announced as " + st.role + ' "' + st.name + '", want alertdialog "Download setup.exe?"');
  }
  if (!st.inside || st.text !== "Cancel") {
    throw new Fail(34, "RISKY focus is not on Cancel when the question opens (inside=" + st.inside + ' on "' + st.text + '")');
  }
  if (st.buttons.join("|") !== "Cancel|Download anyway") {
    throw new Fail(34, "RISKY the question's buttons are " + JSON.stringify(st.buttons));
  }
  const programSentence = st.body;
  if (!programSentence.trim()) throw new Fail(34, "RISKY the question gives no reason");
  // Nothing was fetched or saved merely by asking.
  let n = await downloadsDuring(obs, 1500);
  if (n !== 0) throw new Fail(34, "RISKY asking about setup.exe started " + n + " download(s)");

  // ---- 2. Cancel downloads nothing, and puts focus back -----------------------
  await page.click('[role="alertdialog"] button.button:not(.button-danger)');
  await dialogGone(page, "Cancel closed the question");
  n = await downloadsDuring(obs, 2000);
  if (n !== 0) throw new Fail(34, "RISKY Cancel still downloaded setup.exe (" + n + " download(s))");
  const back = await page.evaluate(() => {
    const a = document.activeElement;
    const li = a && a.closest("li");
    const nm = li && li.querySelector(".attachment-name");
    return nm ? nm.textContent : null;
  });
  if (back !== "setup.exe") {
    throw new Fail(34, "RISKY after Cancel focus is not back on the setup.exe link (on " + JSON.stringify(back) + ")");
  }

  // ---- 3. Escape downloads nothing either -------------------------------------
  await askAbout(page, "setup.exe");
  await page.keyboard.press("Escape");
  await dialogGone(page, "Escape closed the question");
  n = await downloadsDuring(obs, 2000);
  if (n !== 0) throw new Fail(34, "RISKY Escape still downloaded setup.exe (" + n + " download(s))");
  // ⚠ ONE LAYER FOR ONE PRESS. The shell's own Escape closes the open message; a
  // question that cancels and lets the keystroke through takes the message the
  // person was reading with it. (This lane found exactly that.)
  if (!(await riskyMessageOpen(page))) {
    throw new Fail(34, "RISKY Escape on the question also closed the open message (url " + (await page.evaluate(() => location.hash)) + ")");
  }

  // ---- 4. invoice.pdf.exe asks too, with its own sentence ---------------------
  await askAbout(page, "invoice.pdf.exe");
  const st2 = await riskyDialogState(page);
  if (st2.name !== "Download invoice.pdf.exe?" || st2.text !== "Cancel") {
    throw new Fail(34, "RISKY invoice.pdf.exe's question is " + JSON.stringify({ name: st2.name, focus: st2.text }));
  }
  if (!st2.body.trim() || st2.body === programSentence) {
    throw new Fail(34, "RISKY invoice.pdf.exe (disguised) got the same sentence as a program: " + JSON.stringify(st2.body));
  }
  await page.click('[role="alertdialog"] button.button:not(.button-danger)');
  await dialogGone(page, "Cancel closed the invoice.pdf.exe question");
  n = await downloadsDuring(obs, 2000);
  if (n !== 0) throw new Fail(34, "RISKY Cancel on invoice.pdf.exe still downloaded it (" + n + ")");

  // ---- 5. "Download anyway" downloads ------------------------------------------
  await askAbout(page, "setup.exe");
  const before = obs.begun.length;
  await page.click('[role="alertdialog"] button.button-danger');
  await dialogGone(page, "Download anyway closed the question");
  await until("Download anyway started a download of setup.exe", 20000, () => obs.begun.length > before, 34);
  const got = obs.begun.slice(before);
  if (got.length !== 1 || got[0].name !== "setup.exe") {
    throw new Fail(34, "RISKY Download anyway produced " + JSON.stringify(got) + ", want exactly setup.exe");
  }
  console.log("risky: setup.exe asked (Cancel focused), Cancel and Escape downloaded nothing, Download anyway downloaded it; invoice.pdf.exe asked");

  await obs.session.send("Browser.setDownloadBehavior", { behavior: "default" }).catch(() => {});
  await obs.session.detach().catch(() => {});
  tally.risky += 1;
}

/** The open question, for the lane's screenshots: light and dark, desktop and phone. */
async function riskyScreenshots(page) {
  if (!SHOTS) return;
  const sizes = [
    ["desktop", { width: 1680, height: 1100, deviceScaleFactor: 1, isMobile: false, hasTouch: false }],
    ["phone", { width: 390, height: 844, deviceScaleFactor: 2, isMobile: true, hasTouch: true }],
  ];
  for (const theme of [THEMES[0], THEMES[1]]) {
    await chooseTheme(page, theme);
    for (const [label, vp] of sizes) {
      await page.setViewport(vp);
      await openTheRiskyMessage(page);
      await askAbout(page, "setup.exe");
      await sleep(400);
      const file = "risky-dialog-" + theme.name + "-" + label;
      await page.screenshot({ path: "/tmp/shots/" + file + ".png" });
      console.log("shot " + file);
      await page.keyboard.press("Escape");
      await dialogGone(page, "the question closed after the screenshot");
    }
  }
  await page.setViewport({ width: 1680, height: 1100, deviceScaleFactor: 1, isMobile: false, hasTouch: false });
  await chooseTheme(page, THEMES[0]);
}

// ---- the re-check on open ---------------------------------------------------

const EICAR_HEAD = "X5O!P%@AP[4\\PZX54(P^)7CC)7}$EICAR-STANDARD";

async function fetchPart(page, path) {
  return page.evaluate(async (p) => {
    const r = await fetch(p, { credentials: "include" });
    const text = await r.text();
    return {
      status: r.status,
      scan: r.headers.get("x-mailroom-attachment-scan"),
      length: text.length,
      head: text.slice(0, 60),
    };
  }, path);
}

async function rescanOnOpenStep(page) {
  const R = FIX.rescan;
  const show = (r) => JSON.stringify({ status: r.status, scan: r.scan, head: r.head.slice(0, 24) });
  const bad = (what) => {
    throw new Fail(35, "RESCAN " + what);
  };
  // A page on the app's origin carries the session.
  await load(page, "#/all");
  await waitForSelectorD(page, "ul.messages", { timeout: 30000 });

  // CONTROL A: the SAME string on mail from last week (outside the over-six-months
  // band), stored `clean` at the current version. Served. If this were refused, the
  // refusal below could be something that has nothing to do with the re-scan.
  const a = await fetchPart(page, R.recentCurrent.attachments[0].path);
  if (a.status !== 200 || a.head.indexOf(EICAR_HEAD) !== 0) {
    bad("control A (EICAR on recent mail, verdict current) was not served as its own bytes: " + show(a));
  }
  // CONTROL B: the SAME string, in the old band, stored `clean` at the CURRENT
  // version. Served: being old does not ask for a re-scan, being BEHIND does.
  const b = await fetchPart(page, R.oldCurrent.attachments[0].path);
  if (b.status !== 200 || b.head.indexOf(EICAR_HEAD) !== 0) {
    bad("control B (EICAR on old mail, verdict current) was not served as its own bytes: " + show(b));
  }
  console.log("rescan controls: the string is served on recent mail (A) and on old mail with a current verdict (B)");

  // THE HARMLESS FILE: old, stale, fine. Served, and (checked from the database
  // after the run) its stored version is brought up to date.
  const h = await fetchPart(page, R.oldHarmless.attachments[0].path);
  if (h.status !== 200 || h.head.indexOf("Quarterly figures") !== 0) {
    bad("the harmless old attachment was not served: " + show(h));
  }

  // THE CASE UNDER TEST: old, stale `clean`, and the bytes are the EICAR string.
  const e = await fetchPart(page, R.oldStale.attachments[0].path);
  if (e.status !== 403 || e.scan !== "flagged") {
    bad(
      "the old EICAR attachment under a stale `clean` verdict was NOT refused as flagged: " + show(e) +
        " — the open-time re-scan did not run before the quarantine gate read the stored verdict",
    );
  }
  if (e.head.indexOf("X5O!") === 0) bad("the refusal still carried the bytes");
  // The refusal is stored: a second request is refused from the verdict, with no
  // new scan.
  const e2 = await fetchPart(page, R.oldStale.attachments[0].path);
  if (e2.status !== 403 || e2.scan !== "flagged") bad("the second request was not refused: " + show(e2));
  console.log("rescan: old EICAR refused 403 (flagged), twice; harmless old file served 200");

  // WHAT THE PRODUCT SHOWS for the verdict the re-scan wrote: the message, opened
  // now, holds the file back (the withheld chip) instead of offering a download.
  await load(page, "#/all?m=" + R.oldStale.id);
  await waitForSelectorD(page, "aside.thread-pane", { timeout: 30000 });
  await waitForSelectorD(page, ".attachment-withheld", { timeout: 30000 });
  const chip = await axSnapshot(page, ".attachment-withheld");
  if (!chip || chip.role !== "group" || chip.name !== "sample-file.txt — withheld") {
    bad("the opened message does not hold the file back as a withheld chip: " + JSON.stringify(chip && { role: chip.role, name: chip.name }));
  }
  tally.rescan += 1;
}

// ---------------------------------------------------------------------------
// THE KEY-CHANGE PROMPTS, IN A REAL BROWSER (#150, ADR-054) — exit 36
// ---------------------------------------------------------------------------
//
// Five correspondents whose key was rotated (the fixture is made by GnuPG and
// described in scripts/a11y-e2e.sh and scripts/a11y-keychange-gen.sh), each shown
// in the reader's signature line and in the composer's Encrypt switch:
//
//   vera   a new key the old one vouches for     the gentle wording, Trust the
//                                                default button
//   rhea   a new key nobody vouches for          the ordinary wording
//   wren   as vera, the old key revoked as       the ordinary wording plus the
//          compromised                           stolen-key warning
//   pia    the user trusted the vouched key,     a verified signature plus "that
//          and the old key was revoked since     previous key has since been revoked"
//   cora   as pia, revoked as compromised        the same, "as compromised"
//
// FOR EACH, IN THE THREE THEMES, the wording is asserted BEFORE axe runs: the exact
// sentences the components render (kcWording), the computed role and name of the
// group that holds them and of its buttons (from the accessibility tree), the
// order Tab walks the controls in, and (for the prompts) WCAG 2.2's minimum
// target size by axe's own rule. Axe on a
// prompt that is not on the page passes perfectly; that is the #131 shape, so the
// assertion that it is there comes first and names what it found when it is not.
//
// FOUR IN-RUN NEGATIVE CONTROLS, each the real fault the check is for:
//   * the prompt's sentences removed          -> the wording check goes red
//   * the group's accessible name removed     -> the tree check goes red
//   * a nameless button added to the prompt   -> axe's button-name goes red here
//   * the sentence's color made pale         -> axe's color-contrast goes red here
// plus the same wording control on the composer's switch.

const KC = JSON.parse(fs.readFileSync("/tmp/keychange.json", "utf8"));

const KC_ADDRESS = (n) => n + "@example.org";
const KC_GENTLE_WHY =
  "Their previous key, the one you had, vouches for it. Trust the new key, or keep the old one. Nothing changes until you choose.";
const KC_ORDINARY_WHY = (a) =>
  "This can mean " + a + " changed keys, or that someone else is pretending to be them. Check with them another way before you trust it.";
const KC_STOLEN = (a) =>
  "The key you had for " + a + " was reported stolen or compromised, so a new key from them cannot be checked against it. Confirm the fingerprint another way.";
const KC_PIN = (name, compromised) =>
  "You trusted this key because " + name + "'s previous key vouched for it. That previous key has since " +
  (compromised ? "been revoked as compromised" : "been revoked") + ". Check this key with them another way.";

/** What each correspondent must show, in the reader and in the composer. */
const KC_WORDS = {
  vera: {
    reader: { heading: "Signed with a new key for vera@example.org.", why: KC_GENTLE_WHY, stolen: null, primary: true },
    composer: {
      note: "Can't encrypt: the key for vera@example.org has changed since you last wrote to them, and has to be confirmed first.",
      heading: "vera@example.org has a new key.", why: KC_GENTLE_WHY, stolen: null, primary: true,
    },
  },
  rhea: {
    reader: { heading: "Signed with a NEW key, different from the one you had for rhea@example.org.", why: KC_ORDINARY_WHY("rhea@example.org"), stolen: null, primary: false },
    composer: {
      note: "Can't encrypt: the key for rhea@example.org has changed since you last wrote to them, and has to be confirmed first.",
      heading: "The key for rhea@example.org is different from the one you last wrote to.", why: KC_ORDINARY_WHY("rhea@example.org"), stolen: null, primary: false,
    },
  },
  wren: {
    reader: { heading: "Signed with a NEW key, different from the one you had for wren@example.org.", why: KC_ORDINARY_WHY("wren@example.org"), stolen: KC_STOLEN("wren@example.org"), primary: false },
    composer: {
      note: "Can't encrypt: the key for wren@example.org has changed since you last wrote to them, and has to be confirmed first.",
      heading: "The key for wren@example.org is different from the one you last wrote to.", why: KC_ORDINARY_WHY("wren@example.org"), stolen: KC_STOLEN("wren@example.org"), primary: false,
    },
  },
  pia: { reader: { pin: (n) => KC_PIN(n, false) }, composer: { pin: (n) => KC_PIN(n, false) } },
  cora: { reader: { pin: (n) => KC_PIN(n, true) }, composer: { pin: (n) => KC_PIN(n, true) } },
};
const KC_CHANGED = ["vera", "rhea", "wren"];
const KC_PINNED = ["pia", "cora"];
const KC_NAMES = ["vera", "rhea", "wren", "pia", "cora"];

const kcFail = (what) => {
  throw new Fail(36, "KEYCHANGE " + what);
};

/** The facts the wording is judged from, read in the page. `scope` is the element
 *  that holds the surface (the reading pane, or the composer). */
async function kcFacts(page, scope) {
  return page.evaluate((scope) => {
    const root = document.querySelector(scope);
    if (!root) return null;
    const text = (el) => (el ? (el.textContent || "").replace(/\s+/g, " ").trim() : null);
    const kc = root.querySelectorAll(".key-change");
    const k = kc[0] || null;
    const controls = k ? [...k.querySelectorAll("button, summary")] : [];
    return {
      prompts: kc.length,
      heading: text(k && k.querySelector(".key-change-heading")),
      stolen: text(k && k.querySelector(".key-change-compromised")),
      groupLabel: k ? k.getAttribute("aria-label") : null,
      groupRole: k ? k.getAttribute("role") : null,
      primary: k ? [...k.querySelectorAll("button.button-primary")].map(text) : [],
      defaultAction: k ? [...k.querySelectorAll("[data-default-action]")].map((b) => b.getAttribute("data-default-action")) : [],
      buttons: k ? [...k.querySelectorAll("button")].map(text) : [],
      summary: text(k && k.querySelector("summary")),
      pins: [...root.querySelectorAll(".pin-voucher-warning")].map(text),
      verified: text(root.querySelector(".signature-line-verified > p[role=status]")),
      notes: [...root.querySelectorAll(".compose-encrypt-note")].map(text),
      encryptBox: !!root.querySelector(".compose-encrypt input[type=checkbox]"),
      encryptLabel: text(root.querySelector(".compose-encrypt label")),
      sizes: controls.map((c) => {
        const r = c.getBoundingClientRect();
        return { text: text(c), w: Math.round(r.width * 10) / 10, h: Math.round(r.height * 10) / 10 };
      }),
    };
  }, scope);
}

/** The wording problems of one correspondent on one surface; [] when it is exactly
 *  what the components must say. */
function kcWording(name, surface, f) {
  const bad = [];
  if (!f) return ["the " + surface + " is not on the page"];
  const W = KC_WORDS[name][surface];
  const addr = KC_ADDRESS(name);
  if (KC_PINNED.includes(name)) {
    if (f.prompts !== 0) bad.push("a key-changed prompt is shown for a key the user already trusts");
    if (f.pins.length !== 1) bad.push("want one pin-voucher warning, saw " + f.pins.length);
    else {
      // The composer names the recipient as the composer labels them, the reader by
      // the address; either is the product's own choice, the sentence is not.
      const names = [addr, KC.messages[name].display];
      if (!names.some((n) => f.pins[0] === W.pin(n))) bad.push("pin warning is " + JSON.stringify(f.pins[0]) + ", want " + JSON.stringify(W.pin(addr)));
    }
    if (surface === "reader" && !f.verified) bad.push("the verified signature sentence is missing");
    if (surface === "composer" && !f.encryptBox) bad.push("the Encrypt switch is not offered");
    return bad;
  }
  if (f.prompts !== 1) bad.push("want one key-changed prompt, saw " + f.prompts);
  if (f.pins.length) bad.push("a pin-voucher warning is shown on a key that has not been trusted");
  const want = W.heading + " " + W.why;
  if (f.heading !== want) bad.push("heading is " + JSON.stringify(f.heading) + ", want " + JSON.stringify(want));
  if (W.stolen === null ? f.stolen !== null : f.stolen !== W.stolen) {
    bad.push("stolen-key warning is " + JSON.stringify(f.stolen) + ", want " + JSON.stringify(W.stolen));
  }
  if (W.primary ? f.primary.join("|") !== "Trust this key from now on" || f.defaultAction.join("|") !== "trust" : f.primary.length || f.defaultAction.length) {
    bad.push("default button is " + JSON.stringify(f.primary) + "/" + JSON.stringify(f.defaultAction) + ", want " + (W.primary ? "Trust" : "none"));
  }
  if (f.buttons.slice(0, 2).join("|") !== "Trust this key from now on|Keep the old key") bad.push("buttons are " + JSON.stringify(f.buttons));
  if (f.summary !== "Compare the keys") bad.push("disclosure is " + JSON.stringify(f.summary));
  if (surface === "composer") {
    if (!f.notes.includes(W.note)) bad.push("the encrypt note is " + JSON.stringify(f.notes) + ", want " + JSON.stringify(W.note));
    if (f.encryptBox) bad.push("the Encrypt switch is offered although the key has not been decided");
  }
  return bad;
}

/** The group, its buttons and its sentences, as the accessibility tree has them. */
async function kcTreeProblems(page, scope) {
  const snap = await axSnapshot(page, scope + " .key-change");
  if (!snap) return ["no .key-change in " + scope];
  const bad = [];
  if (snap.role !== "group" || snap.name !== "Signature") bad.push("the prompt is " + snap.role + " " + JSON.stringify(snap.name) + ", want group \"Signature\"");
  const roles = [];
  const walk = (n) => {
    if (!n) return;
    roles.push([n.role, n.name]);
    for (const c of n.children || []) walk(c);
  };
  walk(snap);
  const names = roles.filter((r) => r[0] === "button").map((r) => r[1]);
  if (names.slice(0, 2).join("|") !== "Trust this key from now on|Keep the old key") bad.push("button names in the tree are " + JSON.stringify(names));
  if (!roles.some((r) => r[0] === "StaticText" && /key/.test(r[1] || ""))) bad.push("no sentence in the tree");
  return bad;
}

/** Tab through the prompt from its first button; the controls must come in the
 *  order they read. Returns the order seen. */
async function kcTabOrder(page, scope) {
  await page.evaluate((scope) => {
    const b = document.querySelector(scope + " .key-change button");
    if (b) b.focus();
  }, scope);
  const seen = [];
  for (let i = 0; i < 3; i++) {
    seen.push(await page.evaluate(() => {
      const a = document.activeElement;
      return a ? a.tagName + ":" + (a.textContent || "").replace(/\s+/g, " ").trim() : "none";
    }));
    await page.keyboard.press("Tab");
  }
  return seen;
}
const KC_TAB_WANT = ["BUTTON:Trust this key from now on", "BUTTON:Keep the old key", "SUMMARY:Compare the keys"];

async function kcOpenReader(page, name) {
  const m = KC.messages[name];
  await load(page, "#/all?m=" + m.id);
  await waitForSelectorD(page, "aside.thread-pane", { timeout: 30000 });
  await until("the open message is " + m.subject, 30000, () =>
    page.evaluate((s) => {
      const h = document.querySelector("h1.thread-subject");
      return !!h && h.textContent.indexOf(s) >= 0;
    }, m.subject),
  36);
  // The signature is judged by the server and drawn after the message; wait for the
  // line itself, then for the prompt or the warning it has to carry.
  await until("the " + name + " signature line is drawn", 30000, () =>
    page.evaluate((pinned) => !!document.querySelector(pinned ? "aside.thread-pane .pin-voucher-warning" : "aside.thread-pane .key-change"), KC_PINNED.includes(name)),
  36, async () => JSON.stringify(await kcFacts(page, "aside.thread-pane")));
}

async function kcMakeDraft(page, name) {
  const m = KC.messages[name];
  const made = await page.evaluate(async (m) => {
    const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
    const accountId = Object.values(sess.primaryAccounts)[0];
    // A saved draft carries its From. Without one the composer chooses a sending
    // identity itself, which it did late under load (it said "no sending address
    // yet" for the whole wait), and an unbound identity draws no Encrypt switch.
    const idRes = await (await fetch(sess.apiUrl, {
      method: "POST",
      credentials: "include",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({
        using: ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail", "urn:ietf:params:jmap:submission"],
        methodCalls: [["Identity/get", { accountId, ids: null }, "i"]],
      }),
    })).json();
    const ident = idRes.methodResponses[0][1].list.find((i) => !i.isWildcard);
    const res = await fetch(sess.apiUrl, {
      method: "POST",
      credentials: "include",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({
        using: ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail"],
        methodCalls: [["Email/set", { accountId, create: { d: {
          keywords: { $draft: true },
          from: [{ name: ident.name || "", email: ident.email }],
          subject: "Key change fixture",
          to: [{ name: m.display, email: m.address }],
          textBody: [{ partId: "1", type: "text/plain" }],
          bodyValues: { "1": { value: "Hello" } },
        } } }, "c"]],
      }),
    });
    const body = await res.json();
    const r = body.methodResponses && body.methodResponses[0];
    return r && r[1] && r[1].created && r[1].created.d ? { id: r[1].created.d.id } : { error: JSON.stringify(body) };
  }, m);
  if (!made || made.error) kcFail("could not create the " + name + " draft: " + (made ? made.error : "no answer"));
  return made.id;
}

async function kcOpenComposer(page, name) {
  const id = await kcMakeDraft(page, name);
  await load(page, "#/inbox/all?compose=draft:" + id);
  await waitForSelectorD(page, 'section.compose[role="dialog"]', { timeout: 30000 });
  // The switch is drawn once the recipient's key has been looked up.
  await until("the " + name + " encrypt switch is drawn", 45000, () =>
    page.evaluate((pinned) => !!document.querySelector(pinned ? "section.compose .pin-voucher-warning" : "section.compose .key-change"), KC_PINNED.includes(name)),
  36, async () =>
    JSON.stringify(await kcFacts(page, "section.compose")) + " text=" +
    JSON.stringify(await page.evaluate(() => ((document.querySelector("section.compose") || {}).innerText || "").replace(/\s+/g, " ").slice(0, 500))) +
    " issues=" + JSON.stringify(recentPageIssues));
}

async function kcCloseComposer(page) {
  const destroyed = page.waitForResponse(
    (r) => r.request().method() === "POST" && (r.request().postData() || "").indexOf('"destroy"') >= 0,
    { timeout: 30000 },
  );
  await page.click("section.compose button.compose-discard");
  const res = await destroyed;
  if (!res.ok()) kcFail("discarding the fixture draft: HTTP " + res.status());
  await until("the composer has closed", 30000, () => page.evaluate(() => !document.querySelector("section.compose")), 36);
}

/** WCAG 2.2's minimum target size (2.5.8), by axe's own rule, which knows the
 *  spacing and inline exceptions a bare 24 px floor does not. Only the nodes inside
 *  `scope` count: this lane's AA gate is 2.1 and the rest of the page is not this
 *  surface's business. Returns { violations, examined } and the caller fails on a
 *  violation; `examined` is printed because a rule that looked at nothing says
 *  nothing. */
async function kcTargetSize(page, scope) {
  await injectAxe(page);
  return page.evaluate(
    (scope, shared) =>
      window.axe
        .run(document, Object.assign({}, shared, { runOnly: { type: "rule", values: ["target-size"] }, elementRef: true }))
        .then((r) => {
          const inside = (n) => !!n.element && !!n.element.closest(scope + " .key-change, " + scope + " .compose-encrypt, " + scope + " .pin-voucher-warning");
          const bad = r.violations.flatMap((v) => v.nodes.filter(inside).map((n) => String(n.target[0]) + " " + (n.failureSummary || "").replace(/\s+/g, " ").slice(0, 160)));
          const ok = r.passes.flatMap((v) => v.nodes.filter(inside));
          const inc = r.incomplete.flatMap((v) => v.nodes.filter(inside));
          return { bad, passed: ok.length, incomplete: inc.length };
        }),
    scope,
    AXE_SHARED,
  );
}

/** Everything asserted about one open surface, before axe looks at it. */
async function kcAssertSurface(page, name, surface, theme) {
  const scope = surface === "reader" ? "aside.thread-pane" : "section.compose";
  const label = name + "/" + surface + "/" + theme.name;
  const facts = await kcFacts(page, scope);
  const wording = kcWording(name, surface, facts);
  if (wording.length) kcFail(label + " wording: " + wording.join("; ") + " (saw " + JSON.stringify(facts) + ")");
  if (KC_CHANGED.includes(name)) {
    const tree = await kcTreeProblems(page, scope);
    if (tree.length) kcFail(label + " accessibility tree: " + tree.join("; "));
    const order = await kcTabOrder(page, scope);
    if (JSON.stringify(order) !== JSON.stringify(KC_TAB_WANT)) kcFail(label + " Tab order is " + JSON.stringify(order) + ", want " + JSON.stringify(KC_TAB_WANT));
    await page.evaluate(() => document.activeElement && document.activeElement.blur());
  }
  return facts;
}

/** Binds one of the user's own keys to their sending identity (or unbinds it), by
 *  UserKey/set, and says which. The composer offers Encrypt only for an identity
 *  that has a key bound to it. The keys step's own dialog binds the key it makes,
 *  so there is normally one already (answered `already`, and left alone); when
 *  there is not, the step binds one, and puts it back. */
async function kcBindOwnKey(page, bind, keyId) {
  const r = await page.evaluate(async (bind, keyId) => {
    const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
    const accountId = Object.values(sess.primaryAccounts)[0];
    const using = ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail", "urn:ietf:params:jmap:submission", "urn:mailroom:pgp"];
    const call = async (calls) =>
      (await (await fetch(sess.apiUrl, { method: "POST", credentials: "include", headers: { "content-type": "application/json" }, body: JSON.stringify({ using, methodCalls: calls }) })).json()).methodResponses;
    const [ids] = await call([["Identity/get", { accountId, ids: null }, "i"]]);
    const ident = ids[1].list.find((i) => !i.isWildcard);
    let id = keyId;
    if (!id) {
      const [ks] = await call([["UserKey/get", { accountId, ids: null }, "k"]]);
      // The keys step's own dialog binds the key it makes, so there is usually one
      // already; then there is nothing to do and nothing to put back.
      const bound = (ks[1].list || []).find((x) => x.identityId === ident.id && x.canSign === true && !x.revokedAt && !x.decryptOnly);
      if (bound) return { keyId: bound.id, identityId: ident.id, already: true };
      const k = (ks[1].list || []).find((x) => x.canSign === true && !x.revokedAt && !x.decryptOnly && !x.expiringSoon && !x.expired && !x.identityId);
      if (!k) return { error: "no unbound, signing key that is not about to expire: " + JSON.stringify((ks[1].list || []).map((x) => ({ id: x.id, identityId: x.identityId, canSign: x.canSign, expiresAt: x.expiresAt }))) };
      id = k.id;
    }
    const [s] = await call([["UserKey/set", { accountId, update: { [id]: { identityId: bind ? ident.id : null } } }, "s"]]);
    const done = s[1] && s[1].updated && Object.prototype.hasOwnProperty.call(s[1].updated, id);
    return done ? { keyId: id, identityId: ident.id } : { error: "UserKey/set: " + JSON.stringify(s) };
  }, bind, keyId);
  if (!r || r.error) kcFail("could not " + (bind ? "bind" : "unbind") + " an own key: " + (r ? r.error : "no answer"));
  return r;
}

async function keyChangeSurfaces(page, cdp) {
  const seen = [];
  const own = await kcBindOwnKey(page, true);
  console.log("key change        own key " + own.keyId + (own.already ? " is already bound to the sending identity" : " bound to the sending identity for the composer's switch"));
  for (const theme of THEMES) {
    await chooseTheme(page, theme);
    for (const surface of ["reader", "composer"]) {
      for (const name of KC_NAMES) {
        if (surface === "reader") await kcOpenReader(page, name);
        else await kcOpenComposer(page, name);
        const shown = await page.evaluate(() => document.documentElement.dataset["theme"]);
        if (shown !== theme.expect) {
          throw new Fail(13, "NOTHEME key-change " + name + "/" + surface + " loaded with data-theme=" + shown + ", want " + theme.expect);
        }
        const facts = await kcAssertSurface(page, name, surface, theme);
        await injectAxe(page);
        await axeAA(page, "keychange-" + surface + "-" + name, theme.name);
        await axeContrastAAA(page, "keychange-" + surface + "-" + name, theme.name);
        if (KC_CHANGED.includes(name)) {
          const ts = await kcTargetSize(page, surface === "reader" ? "aside.thread-pane" : "section.compose");
          console.log("axe keychange-" + surface + "-" + name + " " + theme.name + " target-size passed=" + ts.passed + " incomplete=" + ts.incomplete + " violations=" + ts.bad.length);
          if (ts.bad.length) kcFail(name + "/" + surface + "/" + theme.name + " target size (WCAG 2.2, 2.5.8): " + ts.bad.join(" | "));
        }
        if (SHOTS) await page.screenshot({ path: "/tmp/shots/keychange-" + theme.name + "-" + surface + "-" + name + ".png" });
        if (theme === THEMES[0]) {
          seen.push(surface + "/" + name + ": " + (KC_PINNED.includes(name) ? facts.pins[0].slice(0, 60) : facts.heading.slice(0, 60)));
        }
        if (surface === "composer") await kcCloseComposer(page);
      }
    }
  }

  // ---- the in-run negative controls (light theme) ---------------------------
  await chooseTheme(page, THEMES[0]);
  const axeIds = () =>
    page.evaluate(
      (shared, tags) =>
        window.axe.run(document, Object.assign({}, shared, { runOnly: { type: "tag", values: tags } })).then((r) => r.violations.map((v) => v.id)),
      AXE_SHARED,
      AA_TAGS,
    );

  // 1. THE SENTENCES GONE: the prompt is on the page, its words are not.
  await kcOpenReader(page, "vera");
  const intact = kcWording("vera", "reader", await kcFacts(page, "aside.thread-pane"));
  if (intact.length) kcFail("control precondition: the untouched vera prompt already fails: " + intact.join("; "));
  await control("keychange-wording", async () => {
    await page.evaluate(() => {
      const h = document.querySelector("aside.thread-pane .key-change-heading");
      h.textContent = "";
    });
    return kcWording("vera", "reader", await kcFacts(page, "aside.thread-pane")).length > 0;
  });

  // 2. THE GROUP'S NAME GONE: axe passes a role=group with no name.
  await kcOpenReader(page, "vera");
  if ((await kcTreeProblems(page, "aside.thread-pane")).length) kcFail("control precondition: the untouched prompt's tree already fails");
  await control("keychange-group-name", async () => {
    await page.evaluate(() => document.querySelector("aside.thread-pane .key-change").removeAttribute("aria-label"));
    return (await kcTreeProblems(page, "aside.thread-pane")).length > 0;
  });

  // 3. A NAMELESS BUTTON IN THE PROMPT: axe's button-name goes red on this surface.
  await kcOpenReader(page, "vera");
  await injectAxe(page);
  if ((await axeIds()).includes("button-name")) kcFail("control precondition: button-name is already red on the untouched prompt");
  await control("keychange-axe-button-name", async () => {
    await page.evaluate(() => {
      const b = document.createElement("button");
      b.type = "button";
      b.innerHTML = '<span aria-hidden="true">✕</span>';
      document.querySelector("aside.thread-pane .key-change-actions").appendChild(b);
    });
    return (await axeIds()).includes("button-name");
  });

  // 4. A PALE SENTENCE: the real contrast defect, on the very text under test.
  await kcOpenReader(page, "vera");
  await injectAxe(page);
  if ((await axeIds()).includes("color-contrast")) kcFail("control precondition: color-contrast is already red on the untouched prompt");
  await control("keychange-axe-contrast", async () => {
    await page.evaluate(() => {
      document.querySelector("aside.thread-pane .key-change-heading").style.setProperty("color", "#c8c8c8", "important");
    });
    return (await axeIds()).includes("color-contrast");
  });

  // 5. THE COMPOSER'S SWITCH WITHOUT THE DECISION: the wording check goes red.
  await kcOpenComposer(page, "rhea");
  await control("keychange-composer-wording", async () => {
    await page.evaluate(() => document.querySelector("section.compose .key-change").remove());
    return kcWording("rhea", "composer", await kcFacts(page, "section.compose")).length > 0;
  });
  await kcCloseComposer(page);

  if (!own.already) await kcBindOwnKey(page, false, own.keyId);
  await load(page, "#/inbox/all");
  await waitForDesk(page);
  tally.keyChange = 1;
  console.log(
    "key change        " + KC_NAMES.length + " correspondents x reader + composer x " + THEMES.length +
      " themes: exact wording, group name, button names and Tab order asserted before axe, then axe AA, AAA contrast and target size; 5 controls tripped",
  );
  for (const s of seen) console.log("key change        " + s);
}

// ---------------------------------------------------------------------------
// The sender card's "Learned sorting" section, and Settings' status block (#167)
// ---------------------------------------------------------------------------
//
// Learned sorting acts on the user's mail without asking, so the card is where
// they see what it learned, make it forget, and (for a sender it cannot verify)
// trust it. Three things on it are not visible to axe: the SENTENCE (a wrong
// sentence is a wrong claim about their mail), the FORGET QUESTION'S focus and
// its Escape (the card answers Escape itself, and the question must answer it
// first), and the trust SWITCH'S role and name.
//
// THREE SENDERS, by the fixture in scripts/a11y-e2e.sh (all `.example`):
//   records   filed into an area twice   -> the acting sentence, count 2, Forget
//   single    filed into an area once    -> the acting sentence, count 1, Forget
//   feed      filed twice and TRUSTED    -> the same, plus the trust switch (on)
// The switch is drawn for an unverified sender or one already trusted, and the
// server never calls an untrusted sender unverified (see the fixture's note), so
// a trusted one is the state that draws it.
//
// FOR EACH, IN THE THREE THEMES, before axe: the exact sentences, the section's
// name from the accessibility tree, the switch's role, name and state. For
// `records` also the Forget question: it opens with focus on "Keep it", is a
// group named by its question, Escape closes ONLY the question (the card and the
// message stay, focus is back on Forget), and a second Escape closes the card.
// Then axe AA, AAA contrast and target size. The Settings status block's text is
// built from the server's own LearnedSorting/status and compared.
//
// SIX IN-RUN NEGATIVE CONTROLS (light), each the real fault its check is for:
//   * the sentence emptied                  -> the wording check goes red
//   * the switch's label text removed       -> the tree check goes red
//   * a nameless switch added to the card   -> axe's name rule goes red here
//   * the sentence made pale                -> axe's color-contrast goes red here
//   * Escape pressed from OUTSIDE the question -> the card closes, and the Escape
//     check goes red (it can observe the card closing)
//   * the status block's sentence emptied   -> the status check goes red

const LS = JSON.parse(fs.readFileSync("/tmp/learned.json", "utf8"));
const LS_NAMES = ["records", "single", "feed"];
const LS_CARD = '.sender-popover[role="dialog"]';
const LS_SECTION = LS_CARD + " section.learned-sender";
const LS_HEADING = "Learned sorting";
const LS_FORGET = "Forget what was learned";
const LS_QUESTION =
  "Forget what Mailroom learned about this sender? Mailroom sorts their new mail by type until you move one again.";
const LS_SWITCH = "Trust this sender for sorting";
const LS_HINT =
  "Only for senders you know, such as your own servers, whose mail no one else could plausibly fake. It changes sorting only; warnings still show.";
const lsSentence = (c) =>
  "Files new mail from this sender to " + c.area + " (learned from " + c.filings + " of your moves).";
const lsFail = (what) => {
  throw new Fail(37, "LEARNED " + what);
};

const LS_HELD_WORDS = {
  none: "no earlier filings from the sender",
  thin: "too few filings from the sender",
  mixed: "filed into more than one area",
  contradicted: "you corrected it",
  unauthenticated: "sender could not be verified",
  gated: "area paused after corrections",
  blocked: "shared domain",
  warned: "sender warning",
  ambiguous: "unclear sender",
  elsewhere: "it would file them elsewhere",
};

/**
 * ⚠ AXE CANNOT SEE THE LOWER PART OF THE SENDER CARD IN PLACE, AND THIS LANE
 * MEASURED THAT (it is why this wrapper exists). The card is `position: fixed`
 * but is a DOM child of `header.message-header`, and axe decides what is clipped
 * by walking ancestors' boxes without knowing a fixed child escapes them. So
 * every element of the card below the header's bottom edge (the Area and Learned
 * sorting sections, every button under "Add to contacts") was "inapplicable" to
 * color-contrast and target-size: zero passes, zero violations, and a pale
 * sentence there stayed green. Measured per element: all of them n/a, all of the
 * head's applicable.
 *
 * So the card is moved under <body> for the measurement and put back exactly
 * where it was afterwards (never left moved: React owns that node and removes it
 * from its original parent). It is the same box with the same styles, over the
 * same page. The "sender-popover-pinned" surface had the same blind spot and is
 * wrapped the same way (its `measured` flag in SURFACES).
 */
async function lsMeasured(page, fn) {
  await page.evaluate(() => {
    const c = document.querySelector(".sender-popover");
    if (!c) return;
    // A moved node loses focus, and the step after this one may press Escape
    // from inside the card: remember where focus was and put it back.
    window.__lsHome = { parent: c.parentNode, next: c.nextSibling, focus: c.contains(document.activeElement) ? document.activeElement : null };
    document.body.appendChild(c);
  });
  try {
    return await fn();
  } finally {
    await page.evaluate(() => {
      const c = document.querySelector(".sender-popover");
      const h = window.__lsHome;
      if (c && h && h.parent) h.parent.insertBefore(c, h.next);
      if (h && h.focus && h.focus.isConnected) h.focus.focus();
      window.__lsHome = null;
    });
  }
}

async function lsOpenCard(page, name) {
  const c = LS.cases[name];
  await load(page, "#/all?m=" + c.id);
  await waitForSelectorD(page, "aside.thread-pane", { timeout: 30000 });
  await until("the open message is " + c.subject, 30000, () =>
    page.evaluate((s) => {
      const h = document.querySelector("h1.thread-subject");
      return !!h && h.textContent.indexOf(s) >= 0;
    }, c.subject),
  37);
  await page.click("button.message-from-button");
  await waitForSelectorD(page, LS_CARD, { timeout: 30000 });
  // The section is drawn after LearnedSender/get answers; a card with no section
  // is the failure-is-silence state, which would make every check below vacuous.
  await until("the " + name + " learned sorting section is drawn", 30000, () =>
    page.evaluate((sel) => !!document.querySelector(sel + " p"), LS_SECTION),
  37, async () => JSON.stringify(await lsFacts(page)));
}

/** What the section shows, read in the page. */
async function lsFacts(page) {
  return page.evaluate((sel, card) => {
    const root = document.querySelector(sel);
    const text = (n) => (n ? (n.textContent || "").replace(/\s+/g, " ").trim() : null);
    if (!root) return { section: false, card: !!document.querySelector(card) };
    const sw = root.querySelector('input[role="switch"]');
    const forget = [...root.querySelectorAll("button")].find((b) => text(b) === "Forget what was learned");
    return {
      section: true,
      card: true,
      heading: text(root.querySelector("h3")),
      sentence: text(root.querySelector("p[aria-live]")),
      hint: text(root.querySelector(".learned-sender-trust .hint")),
      ownHint: text(root.querySelector(".learned-sender-trust-own")),
      sw: sw ? { type: sw.type, checked: sw.checked, disabled: sw.disabled } : null,
      forget: forget ? text(forget) : null,
      confirm: !!root.querySelector(".learned-sender-confirm"),
    };
  }, LS_SECTION, LS_CARD);
}

/** The exact words and the controls that must (and must not) be there. */
function lsWording(name, f) {
  const c = LS.cases[name];
  const bad = [];
  if (!f || !f.section) return ["no learned sorting section on the card"];
  if (f.heading !== LS_HEADING) bad.push("heading is " + JSON.stringify(f.heading));
  if (f.sentence !== lsSentence(c)) bad.push("sentence is " + JSON.stringify(f.sentence) + ", want " + JSON.stringify(lsSentence(c)));
  if (f.forget !== LS_FORGET) bad.push("Forget button is " + JSON.stringify(f.forget));
  if (f.ownHint) bad.push("the own-domain hint is shown for a sender at a reserved domain: " + JSON.stringify(f.ownHint));
  if (c.trusted) {
    if (!f.sw || f.sw.type !== "checkbox" || f.sw.checked !== true) bad.push("the trust switch is " + JSON.stringify(f.sw) + ", want a checked checkbox");
    if (f.hint !== LS_HINT) bad.push("trust hint is " + JSON.stringify(f.hint));
  } else if (f.sw || f.hint) {
    bad.push("the trust switch is offered for a sender that is neither unverified nor trusted: " + JSON.stringify({ sw: f.sw, hint: f.hint }));
  }
  return bad;
}

/** The section, its switch and its button, as the accessibility tree has them. */
async function lsTreeProblems(page, name) {
  const snap = await axSnapshot(page, LS_SECTION);
  if (!snap) return ["no learned sorting section in the tree"];
  const bad = [];
  // Chromium names the region from the heading AS DRAWN, and the heading is
  // upper-cased by CSS (text-transform), so its name reads "LEARNED SORTING"; the
  // words are asserted exactly on the DOM text above, the name case-insensitively.
  if (snap.role !== "region" || String(snap.name).toLowerCase() !== LS_HEADING.toLowerCase()) bad.push("the section is " + snap.role + " " + JSON.stringify(snap.name) + ', want region "' + LS_HEADING + '"');
  const nodes = [];
  const walk = (n) => {
    if (!n) return;
    nodes.push(n);
    for (const k of n.children || []) walk(k);
  };
  walk(snap);
  const buttons = nodes.filter((n) => n.role === "button").map((n) => n.name);
  if (buttons.indexOf(LS_FORGET) < 0) bad.push("no button named " + LS_FORGET + ": " + JSON.stringify(buttons));
  const sw = nodes.filter((n) => n.role === "switch");
  if (LS.cases[name].trusted) {
    if (sw.length !== 1 || sw[0].name !== LS_SWITCH || sw[0].checked !== true) {
      bad.push("the switch is " + JSON.stringify(sw.map((n) => ({ name: n.name, checked: n.checked }))) + ', want one checked switch named "' + LS_SWITCH + '"');
    }
  } else if (sw.length) {
    bad.push("a switch is exposed for a sender that does not offer one");
  }
  return bad;
}

/** WCAG 2.2's minimum target size, by axe's rule, for nodes inside `.learned-sender`. */
async function lsTargetSize(page) {
  await injectAxe(page);
  return page.evaluate(
    (shared) =>
      window.axe
        .run(document, Object.assign({}, shared, { runOnly: { type: "rule", values: ["target-size"] }, elementRef: true }))
        .then((r) => {
          const inside = (n) => !!n.element && !!n.element.closest(".learned-sender");
          const bad = r.violations.flatMap((v) => v.nodes.filter(inside).map((n) => String(n.target[0]) + " " + (n.failureSummary || "").replace(/\s+/g, " ").slice(0, 160)));
          return {
            bad,
            passed: r.passes.flatMap((v) => v.nodes.filter(inside)).length,
            incomplete: r.incomplete.flatMap((v) => v.nodes.filter(inside)).length,
          };
        }),
    AXE_SHARED,
  );
}

async function lsActive(page) {
  return page.evaluate(() => {
    const a = document.activeElement;
    return a ? a.tagName + ":" + (a.textContent || "").replace(/\s+/g, " ").trim() : "none";
  });
}

/** Opens the Forget question from the keyboard and asserts what it is. */
async function lsOpenQuestion(page, label) {
  await page.evaluate((sel) => {
    const b = [...document.querySelectorAll(sel + " button")].find((n) => (n.textContent || "").trim() === "Forget what was learned");
    if (b) b.focus();
  }, LS_SECTION);
  // What the page did with the key, kept so a failure says WHICH layer ate it.
  await page.evaluate(() => {
    window.__lsLog = [];
    const d = (e) => (e.target && e.target.tagName ? e.target.tagName + ":" + (e.target.textContent || "").trim().slice(0, 24) : "?");
    window.addEventListener("keydown", (e) => window.__lsLog.push("keydown " + e.key + " on " + d(e) + " prevented=" + e.defaultPrevented), false);
    window.addEventListener("click", (e) => window.__lsLog.push("click on " + d(e)), true);
  });
  await page.keyboard.press("Enter");
  await until(label + ": the Forget question opens", 15000, () =>
    page.evaluate((sel) => !!document.querySelector(sel + " .learned-sender-confirm"), LS_SECTION),
  37, async () => JSON.stringify(await lsFacts(page)) + " active=" + (await lsActive(page)) + " log=" + JSON.stringify(await page.evaluate(() => window.__lsLog)));
  await sleep(150);
  const bad = [];
  const focus = await lsActive(page);
  if (focus !== "BUTTON:Keep it") bad.push("focus is on " + focus + ", want BUTTON:Keep it");
  const snap = await axSnapshot(page, LS_SECTION + " .learned-sender-confirm");
  if (!snap || snap.role !== "group" || snap.name !== LS_QUESTION) {
    bad.push("the question is " + (snap && snap.role) + " " + JSON.stringify(snap && snap.name) + ", want a group named by its question");
  }
  const names = [];
  const walk = (n) => {
    if (!n) return;
    if (n.role === "button") names.push(n.name);
    for (const k of n.children || []) walk(k);
  };
  walk(snap);
  if (names.join("|") !== "Keep it|Forget") bad.push("the question's buttons are " + JSON.stringify(names) + ", want Keep it then Forget");
  // Forget is NOT the first or the default: Tab from Keep it reaches it.
  await page.keyboard.press("Tab");
  const next = await lsActive(page);
  if (next !== "BUTTON:Forget") bad.push("Tab from Keep it reaches " + next + ", want BUTTON:Forget");
  // Back to the safe choice, so the Escape that follows is pressed from inside the question.
  await page.evaluate((sel) => {
    const k = [...document.querySelectorAll(sel + " .learned-sender-confirm button")].find((n) => (n.textContent || "").trim() === "Keep it");
    if (k) k.focus();
  }, LS_SECTION);
  return bad;
}

/**
 * Presses Escape and says what happened to the layers: the question closes, the
 * card and the message stay, focus is back on Forget. `from` names where focus
 * is when it is pressed; the real case is inside the question.
 */
async function lsEscapeProblems(page) {
  await page.keyboard.press("Escape");
  await sleep(500);
  const st = await page.evaluate((sel, card) => {
    const a = document.activeElement;
    return {
      question: !!document.querySelector(sel + " .learned-sender-confirm"),
      card: !!document.querySelector(card),
      pane: !!document.querySelector("aside.thread-pane"),
      focus: a ? a.tagName + ":" + (a.textContent || "").replace(/\s+/g, " ").trim() : "none",
    };
  }, LS_SECTION, LS_CARD);
  const bad = [];
  if (st.question) bad.push("the question is still open");
  if (!st.card) bad.push("the card closed");
  if (!st.pane) bad.push("the message closed");
  if (st.focus !== "BUTTON:Forget what was learned") bad.push("focus is on " + st.focus + ", want the Forget button");
  return bad;
}

async function lsStatusExpected(page) {
  return page.evaluate(async (words) => {
    const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
    const accountId = Object.values(sess.primaryAccounts)[0];
    const call = async (calls) =>
      (await (await fetch(sess.apiUrl, {
        method: "POST",
        credentials: "include",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ using: ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail", "urn:mailroom:desk"], methodCalls: calls }),
      })).json()).methodResponses;
    const [[, st], [, ar]] = await call([["LearnedSorting/status", { accountId }, "s"], ["Area/get", { accountId, ids: null }, "a"]]);
    const names = {};
    for (const a of ar.list) names[a.id] = a.name;
    const children = [];
    const sentence = st.placed > 0
      ? "Learned sorting placed " + st.placed + (st.placed === 1 ? " message" : " messages") + " in the last " + st.windowDays + " days; you corrected " + st.corrected + "."
      : "Learned sorting hasn't placed anything in the last " + st.windowDays + " days.";
    children.push("P:" + sentence);
    const rows = st.areas
      .filter((a) => names[a.areaId] !== undefined && (a.placed > 0 || a.corrected > 0 || a.gate === "stopped"))
      .map((a) => names[a.areaId] + ": placed " + a.placed + ", corrected " + a.corrected + (a.gate === "stopped" ? " · paused after corrections" : ""));
    if (rows.length) children.push("UL:" + rows.join("|"));
    const held = [];
    let other = 0;
    for (const [code, count] of Object.entries(st.heldBack || {})) {
      if (count <= 0) continue;
      if (words[code]) held.push(words[code] + ": " + count);
      else other += count;
    }
    if (other > 0) held.push("other reasons: " + other);
    if (held.length) {
      children.push("H4:" + (st.heldBackSince ? "Held back (counting since " + st.heldBackSince + ")" : "Held back"));
      children.push("UL:" + held.join("|"));
    } else if (st.heldBackSince) {
      children.push("P:Nothing held back (counting since " + st.heldBackSince + ").");
    }
    return { enabled: st.enabled, placed: st.placed, corrected: st.corrected, heldBack: st.heldBack, rows: rows.length, held: held.length, children };
  }, LS_HELD_WORDS);
}

async function lsStatusProblems(page) {
  const want = await lsStatusExpected(page);
  if (!want.enabled) return { want, bad: ["LearnedSorting/status says it is off, so the block is not drawn"] };
  const seen = await page.evaluate(() => {
    const root = document.querySelector('.learned-status[role="group"]');
    if (!root) return null;
    return [...root.children].map((el) => {
      const text = (n) => (n.textContent || "").replace(/\s+/g, " ").trim();
      if (el.tagName === "UL") return "UL:" + [...el.children].map(text).join("|");
      return el.tagName + ":" + text(el);
    });
  });
  const bad = [];
  if (!seen) bad.push("no status block");
  else if (JSON.stringify(seen) !== JSON.stringify(want.children)) {
    bad.push("the block reads " + JSON.stringify(seen) + ", want " + JSON.stringify(want.children));
  }
  const snap = await axSnapshot(page, '.learned-status[role="group"]');
  if (!snap || snap.role !== "group" || snap.name !== "What Learned sorting has done") {
    bad.push("the block is " + (snap && snap.role) + " " + JSON.stringify(snap && snap.name) + ', want group "What Learned sorting has done"');
  }
  return { want, bad };
}

async function lsOpenStatus(page) {
  // Learned sorting is its own Settings section since v1.105 beta 3 (it was inside
  // Areas and drawers).
  await load(page, "#/settings/learned");
  await waitForSelectorD(page, '.learned-status[role="group"]', { timeout: 45000 });
}

async function learnedSenderSurfaces(page, cdp) {
  const seen = [];
  const axeIds = () =>
    lsMeasured(page, () =>
      page.evaluate(
        (shared, tags) =>
          window.axe.run(document, Object.assign({}, shared, { runOnly: { type: "tag", values: tags } })).then((r) => r.violations.map((v) => v.id)),
        AXE_SHARED,
        AA_TAGS,
      ),
    );
  let statusLine = "";
  for (const theme of THEMES) {
    await chooseTheme(page, theme);
    for (const name of LS_NAMES) {
      await lsOpenCard(page, name);
      const shown = await page.evaluate(() => document.documentElement.dataset["theme"]);
      if (shown !== theme.expect) {
        throw new Fail(13, "NOTHEME learned-card " + name + " loaded with data-theme=" + shown + ", want " + theme.expect);
      }
      const label = name + "/" + theme.name;
      const facts = await lsFacts(page);
      const wording = lsWording(name, facts);
      if (wording.length) lsFail(label + " wording: " + wording.join("; ") + " (saw " + JSON.stringify(facts) + ")");
      const tree = await lsTreeProblems(page, name);
      if (tree.length) lsFail(label + " accessibility tree: " + tree.join("; "));
      await injectAxe(page);
      await lsMeasured(page, () => axeAA(page, "learned-card-" + name, theme.name));
      await lsMeasured(page, () => axeContrastAAA(page, "learned-card-" + name, theme.name));
      const ts = await lsMeasured(page, () => lsTargetSize(page));
      console.log("axe learned-card-" + name + " " + theme.name + " target-size passed=" + ts.passed + " incomplete=" + ts.incomplete + " violations=" + ts.bad.length);
      if (ts.bad.length) lsFail(label + " target size (WCAG 2.2, 2.5.8): " + ts.bad.join(" | "));
      if (SHOTS) await page.screenshot({ path: "/tmp/shots/learned-" + theme.name + "-card-" + name + ".png" });
      if (theme === THEMES[0]) seen.push(name + ": " + facts.sentence + (facts.sw ? " [switch on]" : ""));

      if (name === "records") {
        const q = await lsOpenQuestion(page, label);
        if (q.length) lsFail(label + " the Forget question: " + q.join("; "));
        await injectAxe(page);
        await lsMeasured(page, () => axeAA(page, "learned-forget-confirm", theme.name));
        await lsMeasured(page, () => axeContrastAAA(page, "learned-forget-confirm", theme.name));
        const qts = await lsMeasured(page, () => lsTargetSize(page));
        console.log("axe learned-forget-confirm " + theme.name + " target-size passed=" + qts.passed + " incomplete=" + qts.incomplete + " violations=" + qts.bad.length);
        if (qts.bad.length) lsFail(label + " the question's target size (WCAG 2.2, 2.5.8): " + qts.bad.join(" | "));
        if (SHOTS) await page.screenshot({ path: "/tmp/shots/learned-" + theme.name + "-forget-confirm.png" });
        const esc = await lsEscapeProblems(page);
        if (esc.length) lsFail(label + " Escape in the Forget question: " + esc.join("; "));
        // A second Escape, now with nothing open inside the card, closes the card.
        await page.keyboard.press("Escape");
        await until(label + ": a second Escape closes the card", 10000, () =>
          page.evaluate((card) => !document.querySelector(card), LS_CARD),
        37);
      }
    }

    await lsOpenStatus(page);
    const shown = await page.evaluate(() => document.documentElement.dataset["theme"]);
    if (shown !== theme.expect) {
      throw new Fail(13, "NOTHEME learned-status loaded with data-theme=" + shown + ", want " + theme.expect);
    }
    const st = await lsStatusProblems(page);
    if (st.bad.length) lsFail(theme.name + " the status block: " + st.bad.join("; "));
    await injectAxe(page);
    await axeAA(page, "learned-status", theme.name);
    await axeContrastAAA(page, "learned-status", theme.name);
    if (SHOTS) await page.screenshot({ path: "/tmp/shots/learned-" + theme.name + "-status.png" });
    if (theme === THEMES[0]) {
      statusLine =
        "placed=" + st.want.placed + " corrected=" + st.want.corrected + " held_back=" + JSON.stringify(st.want.heldBack) +
        " area_rows=" + st.want.rows + " held_rows=" + st.want.held;
      // A bound, not a total: a block that shows only "nothing placed" would pass
      // every check above, so the numbers it was built from are printed.
      if (st.want.placed === 0 && st.want.held === 0) {
        console.log("learned status    WARNING the block shows no placements and no held-back reasons, so only its empty form was checked");
      }
    }
  }

  // ---- the in-run negative controls (light theme) ---------------------------
  await chooseTheme(page, THEMES[0]);

  // 1. THE SENTENCE GONE: the section is on the card, its words are not.
  await lsOpenCard(page, "records");
  const intact = lsWording("records", await lsFacts(page));
  if (intact.length) lsFail("control precondition: the untouched records card already fails: " + intact.join("; "));
  await control("learned-sentence", async () => {
    await page.evaluate((sel) => {
      document.querySelector(sel + " p[aria-live]").textContent = "";
    }, LS_SECTION);
    return lsWording("records", await lsFacts(page)).length > 0;
  });

  // 2. THE SWITCH'S NAME GONE: the label's words removed, the input stays.
  await lsOpenCard(page, "feed");
  if ((await lsTreeProblems(page, "feed")).length) lsFail("control precondition: the untouched feed card's tree already fails");
  await control("learned-switch-name", async () => {
    await page.evaluate((sel) => {
      const label = document.querySelector(sel + ' input[role="switch"]').closest("label");
      for (const n of [...label.childNodes]) if (n.nodeType === 3) n.textContent = "";
    }, LS_SECTION);
    return (await lsTreeProblems(page, "feed")).length > 0;
  });

  // 3. A NAMELESS SWITCH ON THE CARD: axe's name rule goes red on this surface.
  await lsOpenCard(page, "feed");
  await injectAxe(page);
  const NAMERULES = ["aria-toggle-field-name", "label"];
  if ((await axeIds()).some((id) => NAMERULES.includes(id))) lsFail("control precondition: a name rule is already red on the untouched card");
  await control("learned-axe-switch-name", async () => {
    await page.evaluate((sel) => {
      const i = document.createElement("input");
      i.type = "checkbox";
      i.setAttribute("role", "switch");
      document.querySelector(sel + " .learned-sender-trust").appendChild(i);
    }, LS_SECTION);
    return (await axeIds()).some((id) => NAMERULES.includes(id));
  });

  // 4. A PALE SENTENCE: the real contrast defect, on the very text under test.
  await lsOpenCard(page, "records");
  await injectAxe(page);
  if ((await axeIds()).includes("color-contrast")) lsFail("control precondition: color-contrast is already red on the untouched card");
  await control("learned-axe-contrast", async () => {
    // The card floats over the message, and axe cannot resolve a background it
    // overlaps (it reports "incomplete" rather than a violation), so the sentence
    // gets a plain white box of its own: pale gray on white is 1.7:1, a defect
    // axe can and must measure.
    await page.evaluate((sel) => {
      const p = document.querySelector(sel + " p[aria-live]");
      p.style.setProperty("color", "#c8c8c8", "important");
      p.style.setProperty("background-color", "#ffffff", "important");
    }, LS_SECTION);
    const red = (await axeIds()).includes("color-contrast");
    if (!red) {
      // Say what axe made of the sentence, so a control that stays green is a
      // measurement and not a mystery.
      const seen = await lsMeasured(page, () => page.evaluate(
        (shared) =>
          window.axe
            .run(document, Object.assign({}, shared, { runOnly: { type: "rule", values: ["color-contrast"] }, elementRef: true }))
            .then((r) => {
              const mine = (n) => !!n.element && !!n.element.closest(".learned-sender");
              const pick = (kind, list) => list.flatMap((v) => v.nodes.filter(mine).map((n) => kind + " " + String(n.target[0]) + " " + JSON.stringify((n.any || []).map((c) => c.message + " " + JSON.stringify(c.data || {}).slice(0, 160)))));
              return pick("violation", r.violations).concat(pick("incomplete", r.incomplete), pick("pass", r.passes)).slice(0, 8);
            }),
        AXE_SHARED,
      ));
      console.log("control learned-axe-contrast: axe's color-contrast on the card: " + JSON.stringify(seen));
    }
    return red;
  });

  // 5. ESCAPE FROM OUTSIDE THE QUESTION: the card answers it by closing, which is
  // exactly the fault the real Escape check exists to see.
  await lsOpenCard(page, "records");
  const q0 = await lsOpenQuestion(page, "control");
  if (q0.length) lsFail("control precondition: the untouched Forget question already fails: " + q0.join("; "));
  await control("learned-escape-closes-card", async () => {
    await page.evaluate((card) => {
      const b = document.querySelector(card + " .sender-actions-row button");
      if (b) b.focus();
    }, LS_CARD);
    return (await lsEscapeProblems(page)).length > 0;
  });

  // 6. THE STATUS BLOCK'S SENTENCE GONE.
  await lsOpenStatus(page);
  if ((await lsStatusProblems(page)).bad.length) lsFail("control precondition: the untouched status block already fails");
  await control("learned-status-text", async () => {
    await page.evaluate(() => {
      document.querySelector('.learned-status[role="group"] p').textContent = "";
    });
    return (await lsStatusProblems(page)).bad.length > 0;
  });

  await load(page, "#/inbox/all");
  await waitForDesk(page);
  tally.learned = 1;
  console.log(
    "learned sender    " + LS_NAMES.length + " senders x " + THEMES.length +
      " themes: exact sentences, section name, switch role and name, the Forget question's focus and Escape asserted before axe, then axe AA, AAA contrast and target size; status block against the server (" + statusLine + "); 6 controls tripped",
  );
  for (const s of seen) console.log("learned sender    " + s);
}

// ---------------------------------------------------------------------------
// SETTINGS AS PART OF THE APP (v1.105 beta 4): beside the sidebar, using the width,
// nothing hidden
// ---------------------------------------------------------------------------
//
// Three claims, each with a measurement and each with its own negative control:
//   1. Settings sits in the content area BESIDE the app sidebar (phone: under the
//      app's own header and bottom bar), marks itself the current place, and has a
//      visible way out.
//   2. At 1920 px and wider the panels span at least 70% of the Settings page. Today's
//      layout (a 820px column on a full-window page) measured 21% at 3840 px.
//   3. Nothing is behind a disclosure: no <details>, no aria-expanded toggle that is
//      not a menu, no control called More / Show / Advanced / Expand.

/** The sizes the operator uses, from a phone to an ultrawide. */
const SETTINGS_SIZES = [
  { name: "phone-390", width: 390, height: 844, mobile: true },
  { name: "phone-320", width: 320, height: 568, mobile: true },
  { name: "laptop-1366", width: 1366, height: 768, mobile: false },
  { name: "laptop-1440", width: 1440, height: 900, mobile: false },
  { name: "desktop-1920", width: 1920, height: 1080, mobile: false },
  { name: "4k-150pct-2560", width: 2560, height: 1440, mobile: false },
  { name: "ultrawide-3440", width: 3440, height: 1440, mobile: false },
  { name: "4k-3840", width: 3840, height: 2160, mobile: false },
];

/** The sections measured for width use: a table, long lists, and panels of several
 * groups. */
const SETTINGS_WIDTH_SECTIONS = ["areas", "identities", "reading", "appearance", "cleanup", "rules", "accounts"];

/** Sections that are one panel of prose and a few controls. web/STYLE.md caps these
 * at 46rem instead of stretching them into an empty card, so the claim about them is
 * the cap, not the share of the page. */
const SETTINGS_CAPPED_SECTIONS = ["senders"];

/** In the page. How much of the Settings page the panels use, and what is around it. */
function settingsFitProbe() {
  const root = document.querySelector(".settings-page");
  if (!root) return { missing: true };
  const vis = (el) => {
    if (!el) return false;
    const r = el.getBoundingClientRect();
    const cs = getComputedStyle(el);
    return r.width > 0 && r.height > 0 && cs.visibility !== "hidden" && cs.display !== "none";
  };
  const rr = root.getBoundingClientRect();
  const panels = [...root.querySelectorAll(".setting")].filter(vis);
  let left = Infinity;
  let right = -Infinity;
  const lefts = new Set();
  for (const p of panels) {
    const r = p.getBoundingClientRect();
    left = Math.min(left, r.left);
    right = Math.max(right, r.right);
    lefts.add(Math.round(r.left / 8));
  }
  const sidebar = document.querySelector(".sidebar");
  let sidebarHit = false;
  if (vis(sidebar)) {
    const sr = sidebar.getBoundingClientRect();
    const hit = document.elementFromPoint(sr.left + sr.width / 2, Math.min(sr.top + 60, window.innerHeight - 5));
    sidebarHit = !!hit && sidebar.contains(hit);
  }
  const current = document.querySelector('.sidebar [aria-current="page"]');
  const back = [...root.querySelectorAll("a,button")].find((b) => /back to mail/i.test(b.textContent || ""));
  return {
    missing: false,
    pageW: Math.round(rr.width),
    pageLeft: Math.round(rr.left),
    panels: panels.length,
    columns: lefts.size,
    span: panels.length ? Math.round(right - left) : 0,
    ratio: panels.length ? (right - left) / rr.width : 0,
    sidebarVisible: vis(sidebar),
    sidebarHit,
    sidebarCurrent: current ? (current.textContent || "").trim() : null,
    backVisible: vis(back),
    docOverflow: document.documentElement.scrollWidth - window.innerWidth,
    topbar: vis(document.querySelector(".topbar .nav-toggle")),
    bottomBar: vis(document.querySelector(".bottom-bar")),
  };
}

/** In the page. Everything inside Settings that hides something. */
function settingsHiddenProbe() {
  const root = document.querySelector(".settings-page");
  if (!root) return { missing: true, found: [] };
  const found = [];
  for (const d of root.querySelectorAll("details")) found.push("details: " + (d.textContent || "").trim().slice(0, 40));
  for (const el of root.querySelectorAll("button, a, [role=button], summary")) {
    const name = (el.getAttribute("aria-label") || el.textContent || "").trim();
    if (/more|show|advanced|expand/i.test(name)) found.push("button: " + name.slice(0, 60));
  }
  for (const el of root.querySelectorAll("[aria-expanded]")) {
    if (el.getAttribute("aria-haspopup") || el.getAttribute("role") === "combobox") continue;
    found.push("aria-expanded: " + (el.textContent || "").trim().slice(0, 40));
  }
  return { missing: false, found };
}

/**
 * In the page. THE STYLE GUIDE, MECHANICALLY (web/STYLE.md): the three rules a screenshot
 * cannot enforce. Every panel has a title; text in Settings is set in one of the six
 * sizes of the type scale and no other; no button's label breaks over two lines.
 * Returns the offenders, so a failure names them.
 */
function settingsStyleProbe() {
  const root = document.querySelector(".settings-page");
  if (!root) return { missing: true, untitled: [], sizes: [], wrapped: [] };
  const vis = (el) => {
    const r = el.getBoundingClientRect();
    const cs = getComputedStyle(el);
    return r.width > 0 && r.height > 0 && cs.visibility !== "hidden" && cs.display !== "none";
  };
  const rootPx = parseFloat(getComputedStyle(document.documentElement).fontSize);
  const SCALE = [1.2857, 1.1429, 1.0714, 1, 0.9286, 0.8571];
  const untitled = [];
  for (const p of root.querySelectorAll(".setting")) {
    const h = p.querySelector(":scope > h3");
    if (!h || !(h.textContent || "").trim()) untitled.push((p.id || p.className || "panel") + ": " + ((p.querySelector(".setting-body") || {}).id || "?"));
  }
  const sizes = new Map();
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    if (!(n.nodeValue || "").trim()) continue;
    const el = n.parentElement;
    if (!el || !vis(el) || el.closest("script,style,.visually-hidden")) continue;
    const ratio = parseFloat(getComputedStyle(el).fontSize) / rootPx;
    if (!SCALE.some((v) => Math.abs(v - ratio) < 0.02)) {
      const key = ratio.toFixed(3) + "rem on " + el.tagName.toLowerCase() + (el.className && typeof el.className === "string" ? "." + el.className.trim().split(/\s+/)[0] : "");
      sizes.set(key, (sizes.get(key) || 0) + 1);
    }
  }
  const wrapped = [];
  for (const b of root.querySelectorAll("button, a.button, .button")) {
    if (!vis(b) || !(b.textContent || "").trim()) continue;
    // Per TEXT NODE: a dot or an icon beside the words sits at its own height and is not a second line.
    const tops = new Set();
    const tw = document.createTreeWalker(b, NodeFilter.SHOW_TEXT);
    for (let n = tw.nextNode(); n; n = tw.nextNode()) {
      if (!(n.nodeValue || "").trim()) continue;
      const range = document.createRange();
      range.selectNodeContents(n);
      for (const r of range.getClientRects()) if (r.width > 0) tops.add(Math.round(r.top / 4));
    }
    if (tops.size > 1) wrapped.push((b.textContent || "").trim().slice(0, 40));
  }
  return { missing: false, untitled, sizes: [...sizes.entries()].map(([k, v]) => k + " x" + v), wrapped };
}

async function settingsIntegratedSurfaces(page) {
  const failures = [];
  const lines = [];
  let measured = 0;
  try {
    for (const size of SETTINGS_SIZES) {
      await page.setViewport({
        width: size.width,
        height: size.height,
        deviceScaleFactor: size.mobile ? 2 : 1,
        isMobile: size.mobile,
        hasTouch: size.mobile,
      });
      const phone = size.width < 760;
      await load(page, "#/settings/areas");
      await waitForSelectorD(page, ".settings-page .areas-table tbody tr", { timeout: 30000 });
      await sleep(400);
      measured += 1;
      const v = await page.evaluate(settingsFitProbe);
      if (v.missing) {
        failures.push("SETTINGSFIT " + size.name + ": no .settings-page");
        continue;
      }
      if (v.docOverflow > 1) failures.push("SETTINGSFIT " + size.name + ": the page scrolls sideways by " + v.docOverflow + "px");
      if (!v.backVisible) failures.push("SETTINGSFIT " + size.name + ": no visible Back to mail control");
      if (phone) {
        // The app's own phone chrome stays: the header with its rail button and the bottom bar.
        if (!v.topbar) failures.push("SETTINGSFIT " + size.name + ": the header's rail button is not on screen");
        if (!v.bottomBar) failures.push("SETTINGSFIT " + size.name + ": the bottom bar is not on screen");
      } else {
        if (!v.sidebarVisible) failures.push("SETTINGSFIT " + size.name + ": the app sidebar is not visible beside Settings");
        else if (!v.sidebarHit) failures.push("SETTINGSFIT " + size.name + ": the sidebar is covered by something");
        if (v.sidebarCurrent === null || !/settings/i.test(v.sidebarCurrent)) {
          failures.push("SETTINGSFIT " + size.name + ": the sidebar does not mark Settings as the current place (" + JSON.stringify(v.sidebarCurrent) + ")");
        }
      }
      const nums = [];
      if (size.width >= 1920) {
        for (const id of SETTINGS_WIDTH_SECTIONS) {
          await gotoHash(page, "#/settings/" + id);
          await sleep(700);
          measured += 1;
          const w = await page.evaluate(settingsFitProbe);
          nums.push(id + "=" + (w.ratio * 100).toFixed(0) + "%/" + w.columns + "col");
          if (w.ratio < 0.7) {
            failures.push(
              "WIDTHUSE " + size.name + " " + id + ": the panels span " + w.span + "px of a " + w.pageW + "px page (" +
                (w.ratio * 100).toFixed(0) + "%, want at least 70%)",
            );
          }
        }
        for (const id of SETTINGS_CAPPED_SECTIONS) {
          await gotoHash(page, "#/settings/" + id);
          await sleep(700);
          measured += 1;
          const w = await page.evaluate(settingsFitProbe);
          const cap = 46 * (await page.evaluate(() => parseFloat(getComputedStyle(document.documentElement).fontSize)));
          nums.push(id + "=" + w.span + "px/capped");
          // Half the cap as a floor, so a collapsed or missing panel is not a pass.
          if (w.panels !== 1 || w.span > cap + 1 || w.span < cap / 2) {
            failures.push(
              "WIDTHUSE " + size.name + " " + id + ": " + w.panels + " panel(s) spanning " + w.span + "px, want one panel capped at " + cap + "px",
            );
          }
        }
      }
      lines.push(
        "settings-fit      " + size.name + " page=" + v.pageW + "px panels=" + v.panels + " columns=" + v.columns +
          " sidebar=" + (v.sidebarVisible ? "yes" : "no") + (nums.length ? " width-use: " + nums.join(" ") : ""),
      );
    }
    if (process.env.A11Y_SETTINGS_ONLY === "1" && failures.length) {
      // Report-only run against a build that is expected to fail (the probe of the check).
      for (const l of lines) console.log(l);
      throw new Fail(38, failures.join("\n") + "\nSETTINGSFIT " + failures.length + " problem(s) in " + measured + " measurements");
    }

    // ---- nothing hidden: every section, one laptop width, plus the control ----
    await page.setViewport({ width: 1440, height: 900, deviceScaleFactor: 1, isMobile: false, hasTouch: false });
    await load(page, "#/settings/areas");
    await waitForSelectorD(page, ".settings-nav .settings-nav-link", { timeout: 30000 });
    const ids = await page.evaluate(() =>
      [...document.querySelectorAll(".settings-nav .settings-nav-link")].map((a) => a.getAttribute("href").replace(/^#\/settings\//, "")),
    );
    if (ids.length < 15) failures.push("NOTHINGHIDDEN: only " + ids.length + " sections found in the column");
    for (const id of ids) {
      await gotoHash(page, "#/settings/" + id);
      await sleep(900);
      measured += 1;
      const h = await page.evaluate(settingsHiddenProbe);
      if (h.missing) failures.push("NOTHINGHIDDEN " + id + ": no .settings-page");
      else if (h.found.length) failures.push("NOTHINGHIDDEN " + id + ": " + h.found.join("; "));
    }
    // ---- the style guide: titles, the type scale, labels on one line (laptop width) ----
    const styleSeen = { panels: 0 };
    for (const id of ids) {
      await gotoHash(page, "#/settings/" + id);
      await sleep(900);
      measured += 1;
      const st = await page.evaluate(settingsStyleProbe);
      styleSeen.panels += await page.evaluate(() => document.querySelectorAll(".settings-page .setting").length);
      if (st.missing) failures.push("SETTINGSSTYLE " + id + ": no .settings-page");
      if (st.untitled.length) failures.push("SETTINGSSTYLE " + id + ": panel without a title: " + st.untitled.join("; "));
      if (st.sizes.length) failures.push("SETTINGSSTYLE " + id + ": text outside the type scale: " + st.sizes.join("; "));
      if (st.wrapped.length) failures.push("SETTINGSSTYLE " + id + ": a button's label wraps: " + st.wrapped.join("; "));
    }
    lines.push("settings-style    " + ids.length + " sections, " + styleSeen.panels + " panels: every panel titled, text only in the six sizes of the scale, no button label wraps");
    // The control: the same probe must name a planted untitled panel, an off-scale size and a wrapped label.
    tally.controlsRun += 1;
    await gotoHash(page, "#/settings/appearance");
    await sleep(600);
    await page.evaluate(() => {
      const main = document.querySelector(".settings-panels");
      const d = document.createElement("section");
      d.className = "setting setting-static";
      d.setAttribute("data-style-dummy", "1");
      const p = document.createElement("p");
      p.style.fontSize = "0.7rem";
      p.textContent = "Tiny words";
      d.appendChild(p);
      const b = document.createElement("button");
      b.className = "button";
      b.style.width = "40px";
      b.style.whiteSpace = "normal";
      b.textContent = "A label that cannot fit";
      d.appendChild(b);
      main.appendChild(d);
    });
    const plantedStyle = await page.evaluate(settingsStyleProbe);
    await page.evaluate(() => document.querySelectorAll("[data-style-dummy]").forEach((n) => n.remove()));
    const styleMissed = [
      plantedStyle.untitled.length ? null : "an untitled panel",
      plantedStyle.sizes.some((x) => x.startsWith("0.700")) ? null : "an off-scale size",
      plantedStyle.wrapped.length ? null : "a wrapped button label",
    ].filter(Boolean);
    if (styleMissed.length) {
      throw new Fail(10, "CONTROLPASSED settings-style: the probe did not name " + styleMissed.join(", ") + " (" + JSON.stringify(plantedStyle) + ")");
    }
    tally.controlsTripped += 1;
    lines.push("settings-style    control: a planted untitled panel, a 0.7rem text and a wrapped button label were all named");
    lines.push("nothing-hidden    " + ids.length + " sections: no details, no aria-expanded disclosure, no control named more/show/advanced/expand");
    // The control: the same probe must name a planted disclosure, a planted More and a planted toggle.
    tally.controlsRun += 1;
    await gotoHash(page, "#/settings/appearance");
    await sleep(600);
    await page.evaluate(() => {
      const root = document.querySelector(".settings-page");
      const d = document.createElement("details");
      d.setAttribute("data-hidden-dummy", "1");
      const s = document.createElement("summary");
      s.textContent = "Dummy";
      d.appendChild(s);
      const b = document.createElement("button");
      b.setAttribute("data-hidden-dummy", "1");
      b.textContent = "More options";
      const e = document.createElement("button");
      e.setAttribute("data-hidden-dummy", "1");
      e.setAttribute("aria-expanded", "false");
      e.textContent = "Dummy fold";
      root.appendChild(d);
      root.appendChild(b);
      root.appendChild(e);
    });
    const planted = await page.evaluate(settingsHiddenProbe);
    await page.evaluate(() => document.querySelectorAll("[data-hidden-dummy]").forEach((n) => n.remove()));
    const kinds = ["details:", "button: More options", "aria-expanded:"];
    const missed = kinds.filter((k) => !planted.found.some((f) => f.startsWith(k)));
    if (missed.length) {
      throw new Fail(10, "CONTROLPASSED settings-nothing-hidden: the probe did not name " + missed.join(", ") + " (" + JSON.stringify(planted.found) + ")");
    }
    tally.controlsTripped += 1;
    // And the width check: panels squeezed into 700px must be reported.
    tally.controlsRun += 1;
    await page.setViewport({ width: 1920, height: 1080 });
    await load(page, "#/settings/identities");
    await waitForSelectorD(page, ".settings-page .setting", { timeout: 30000 });
    await sleep(500);
    await page.evaluate(() => {
      const r = document.querySelector(".settings-page");
      for (const el of r.querySelectorAll(".setting")) el.style.setProperty("max-width", "700px", "important");
      for (const el of r.querySelectorAll(".settings-panels")) el.style.setProperty("display", "block", "important");
    });
    const squeezed = await page.evaluate(settingsFitProbe);
    if (!(squeezed.ratio < 0.7)) {
      throw new Fail(10, "CONTROLPASSED settings-width-use: panels squeezed to 700px still measured " + (squeezed.ratio * 100).toFixed(0) + "% of the page");
    }
    tally.controlsTripped += 1;
    lines.push("settings-fit      controls: planted details/More/aria-expanded named; panels squeezed to 700px measured " + (squeezed.ratio * 100).toFixed(0) + "%");

    // ---- the way out: one Escape on a laptop, and Back to mail ----------------
    await page.setViewport({ width: 1440, height: 900, deviceScaleFactor: 1, isMobile: false, hasTouch: false });
    await load(page, "#/settings/identities");
    await waitForSelectorD(page, ".settings-page .setting", { timeout: 30000 });
    await page.evaluate(() => document.activeElement && document.activeElement.blur && document.activeElement.blur());
    await page.keyboard.press("Escape");
    const left = await until("one Escape leaves Settings", 8000, () => page.evaluate(() => !document.querySelector(".settings-page")), 38).then(
      () => true,
      () => false,
    );
    if (!left) failures.push("ESCAPE one press of Escape on a laptop did not leave Settings: " + (await page.evaluate(() => location.hash)));
    await load(page, "#/settings/areas");
    await waitForSelectorD(page, ".settings-page .setting", { timeout: 30000 });
    await page.evaluate(() => {
      const b = [...document.querySelectorAll(".settings-page a, .settings-page button")].find((x) => /back to mail/i.test(x.textContent || ""));
      if (b) b.click();
    });
    const out = await until("Back to mail leaves Settings", 8000, () => page.evaluate(() => !document.querySelector(".settings-page")), 38).then(
      () => true,
      () => false,
    );
    if (!out) failures.push("BACKTOMAIL the Back to mail control did not leave Settings");
    // On a phone: Escape from a section lands on the list of sections, the next one leaves.
    await page.setViewport({ width: 390, height: 844, deviceScaleFactor: 2, isMobile: true, hasTouch: true });
    await load(page, "#/settings/identities");
    await waitForSelectorD(page, ".settings-page .setting", { timeout: 30000 });
    await page.evaluate(() => document.activeElement && document.activeElement.blur && document.activeElement.blur());
    await page.keyboard.press("Escape");
    const toList = await until("phone Escape returns to the section list", 8000, () =>
      page.evaluate(() => !!document.querySelector(".settings-page .settings-nav") && !document.querySelector(".settings-page .setting")), 38,
    ).then(() => true, () => false);
    if (!toList) failures.push("ESCAPE on a phone, Escape from a section did not return to the list of sections");
    await page.keyboard.press("Escape");
    const phoneOut = await until("second phone Escape leaves", 8000, () => page.evaluate(() => !document.querySelector(".settings-page")), 38).then(
      () => true,
      () => false,
    );
    if (!phoneOut) failures.push("ESCAPE on a phone, the second Escape did not leave Settings");
    lines.push("settings-exit     laptop: one Escape and Back to mail leave; phone: section -> list -> out");
  } finally {
    await page.setViewport({ width: 1680, height: 1100, deviceScaleFactor: 1, isMobile: false, hasTouch: false });
  }
  if (failures.length) {
    throw new Fail(38, failures.join("\n") + "\nSETTINGSFIT " + failures.length + " problem(s) in " + measured + " measurements");
  }
  tally.settingsFit = 1;
  for (const l of lines) console.log(l);
}

/**
 * DESIGN SHOTS (v1.105 beta 4): Settings at every size the operator uses, in the
 * light and dark themes, saved to /tmp/shots as
 * design-<theme>-<size>-<section>.png. Only with A11Y_SHOTS=1; the one thing it
 * asserts is nothing (the checks are settingsIntegratedSurfaces), so it can never
 * make a run green or red. Each shot also prints how much of the page the panels
 * span, so the pictures and the numbers come from the same moment.
 */
async function designShots(page) {
  const sections = [
    ["settings-top", "#/settings"],
    ["sorting-areas", "#/settings/areas"],
    ["sorting-rules", "#/settings/rules"],
    // The same page with one server filter built through it (header field, Move, a folder).
    ["sorting-server-filters", "#/settings/rules", serverFiltersFill],
    ["accounts-identities", "#/settings/identities"],
    ["privacy-senders", "#/settings/senders"],
    ["privacy-keys", "#/settings/keys"],
    ["privacy-ai-help", "#/settings/ai-help"],
    ["data-cleanup", "#/settings/cleanup"],
    ["device-appearance", "#/settings/appearance"],
  ];
  const only = process.env.A11Y_SHOT_SIZES ? process.env.A11Y_SHOT_SIZES.split(",") : null;
  // A11Y_SHOT_ALL=1: every one of the 18 sections (and the phone's list screen), each
  // picture as tall as its content, so a long section is not cut at the window's edge.
  const all = process.env.A11Y_SHOT_ALL === "1";
  if (all) {
    sections.length = 0;
    sections.push(["00-top", "#/settings"]);
    for (const id of ["areas", "line", "learned", "rules", "saved-searches", "tray", "accounts", "address-books", "calendars", "identities", "disposable-addresses", "out-of-office", "notifications", "senders", "reading", "keys", "api-keys", "activity", "devices", "cleanup", "data", "appearance", "offline"]) {
      sections.push([id, "#/settings/" + id]);
      // The Rules page again with one server filter built through it.
      if (id === "rules") sections.push(["rules-filled", "#/settings/rules", serverFiltersFill]);
    }
    // A11Y_SHOT_SECTIONS=areas,rules,... keeps only those pictures.
    const keep = process.env.A11Y_SHOT_SECTIONS ? process.env.A11Y_SHOT_SECTIONS.split(",") : null;
    if (keep) {
      const kept = sections.filter(([n]) => keep.includes(n));
      sections.length = 0;
      sections.push(...kept);
    }
  }
  // What failed on the way to a picture: a request that never completed, or an HTTP
  // error, with its path. A picture of "Could not load your rules" is only evidence
  // of the page if nothing the page asked for was refused.
  const shotNet = [];
  const callNames = (r) => {
    try {
      return (JSON.parse(r.postData() || "{}").methodCalls || []).map((c) => c[0]).join(",");
    } catch (e) {
      return "";
    }
  };
  const onFailed = (r) =>
    shotNet.push("requestfailed " + r.method() + " " + new URL(r.url()).pathname + " [" + callNames(r) + "] " + ((r.failure() || {}).errorText || ""));
  const onResponse = (r) => {
    if (r.status() >= 400) shotNet.push("http " + r.status() + " " + r.request().method() + " " + new URL(r.url()).pathname);
  };
  page.on("requestfailed", onFailed);
  page.on("response", onResponse);
  // A11Y_SHOT_DIAG=1: record, in the page, every /jmap fetch that rejects, with its error
  // and when (the answer to "which request failed, and why").
  if (process.env.A11Y_SHOT_DIAG === "1") {
    await page.evaluateOnNewDocument(() => {
      const orig = window.fetch;
      window.__jf = [];
      window.fetch = function (input, init) {
        const url = typeof input === "string" ? input : input && input.url;
        const p = orig.call(this, input, init);
        if (url && url.indexOf("/jmap") >= 0 && init && typeof init.body === "string") {
          let names = "";
          try {
            names = JSON.parse(init.body).methodCalls.map((c) => c[0]).join(",");
          } catch (e) {
            names = "?";
          }
          const t0 = Math.round(performance.now());
          p.then(
            (r) => {
              if (!r.ok) window.__jf.push(names + " HTTP " + r.status + " @" + t0);
            },
            (e) => window.__jf.push(names + " REJECTED " + String(e) + " @" + t0 + "+" + (Math.round(performance.now()) - t0) + " aborted=" + !!(init.signal && init.signal.aborted)),
          );
        }
        return p;
      };
    });
  }
  try {
    for (const theme of THEMES.slice(0, 2)) {
      await chooseTheme(page, theme);
      for (const size of SETTINGS_SIZES) {
        if (only && !only.includes(String(size.width))) continue;
        await page.setViewport({ width: size.width, height: size.height, deviceScaleFactor: size.mobile ? 2 : 1, isMobile: size.mobile, hasTouch: size.mobile });
        for (const [name, hash, fill] of sections) {
          if (fill) await fill(page);
          else await load(page, hash);
          await sleep(1500);
          // A rules list that failed to load once reads as the page's own state in a
          // picture; ask again, and wait longer, before taking it.
          if (await page.evaluate(() => document.body.textContent.indexOf("Couldn't load your rules") >= 0)) {
            const timing = await page.evaluate(() =>
              "navs=" + performance.getEntriesByType("navigation").length + " now=" + Math.round(performance.now()) +
              " jmap: " + performance.getEntriesByType("resource").filter((e) => /\/jmap/.test(e.name)).map((e) =>
                new URL(e.name).pathname + "@" + Math.round(e.startTime) + "+" + Math.round(e.duration) + "=" + (e.responseStatus || 0)).join(" "),
            );
            console.log("design-shot-diag  timing " + timing);
            console.log("design-shot-diag  rejected fetches: " + JSON.stringify(await page.evaluate(() => window.__jf || "(no hook)")));
            const diag = await page.evaluate(async () => {
              try {
                const sess = await (await fetch("/jmap/session", { credentials: "include" })).json();
                const acc = Object.keys(sess.accounts)[0];
                const r = await fetch(sess.apiUrl, {
                  method: "POST",
                  credentials: "include",
                  headers: { "Content-Type": "application/json", Accept: "application/json" },
                  body: JSON.stringify({ using: Object.keys(sess.capabilities), methodCalls: [["Rule/query", { accountId: acc }, "a"]] }),
                });
                return "direct Rule/query: HTTP " + r.status + " " + (await r.text()).slice(0, 200);
              } catch (e) {
                return "direct Rule/query threw " + String(e);
              }
            });
            console.log("design-shot-diag  " + hash + " first load failed; " + diag);
            if (fill) await fill(page);
            else await load(page, hash);
            await sleep(4000);
          }
          if (shotNet.length) {
            console.log("design-shot-net   " + theme.name + " " + size.name + " " + name + ": " + shotNet.splice(0).join(" | "));
          }
          const fit = await page.evaluate(settingsFitProbe);
          console.log(
            "design-shot       " + theme.name + " " + size.name + " " + name + " page=" + fit.pageW + "px span=" + fit.span + "px (" +
              (fit.ratio * 100).toFixed(0) + "%) columns=" + fit.columns + " sidebar=" + (fit.sidebarHit ? "usable" : fit.sidebarVisible ? "covered" : "none"),
          );
          if (all) {
            const extra = await page.evaluate(() => {
              const m = document.querySelector(".settings-main") || document.querySelector(".settings-side");
              return m ? Math.max(0, m.scrollHeight - m.clientHeight) : 0;
            });
            if (extra > 0) {
              await page.setViewport({ width: size.width, height: Math.min(size.height + extra, 7000), deviceScaleFactor: size.mobile ? 2 : 1, isMobile: size.mobile, hasTouch: size.mobile });
              await sleep(500);
            }
          }
          await page.screenshot({ path: "/tmp/shots/design-" + theme.name + "-" + size.name + "-" + name + ".png" });
          if (all) {
            await page.setViewport({ width: size.width, height: size.height, deviceScaleFactor: size.mobile ? 2 : 1, isMobile: size.mobile, hasTouch: size.mobile });
          }
        }
        if (!all && (size.width === 390 || size.width === 1440)) {
          await load(page, "#/all?m=" + FIX.attachment.id);
          await waitForSelectorD(page, "button.message-from-button", { timeout: 30000 });
          await page.click("button.message-from-button");
          await waitForSelectorD(page, '.sender-popover[role="dialog"]', { timeout: 30000 });
          await sleep(2500);
          await page.screenshot({ path: "/tmp/shots/design-" + theme.name + "-" + size.name + "-sender-card.png" });
        }
      }
    }
  } finally {
    await page.setViewport({ width: 1680, height: 1100, deviceScaleFactor: 1, isMobile: false, hasTouch: false });
  }
  page.off("requestfailed", onFailed);
  page.off("response", onResponse);
  console.log("design-shots      saved");
}

async function main() {
  console.log(
    "fixture accountId=" +
      FIX.accountId +
      " messages=" +
      FIX.messages.length +
      " areas=" +
      FIX.areas.length +
      " crossed=" +
      FIX.crossed.length,
  );
  for (const a of FIX.summary) {
    console.log(
      "fixture area " +
        (a.areaName || "(needs sorting)") +
        " surface=" +
        a.surface +
        " drawer=" +
        a.drawer +
        " unscored=" +
        a.unscored,
    );
  }

  const browser = await puppeteer.launch({
    args: ["--no-sandbox", "--disable-setuid-sandbox", "--disable-dev-shm-usage"],
  });
  try {
    const page = await browser.newPage();
    // Wide enough to be the DESKTOP layout (PHONE_QUERY is max-width 759px) and
    // tall enough that the desk's virtualised list renders the line without
    // scrolling in most themes. Fixed, because a viewport that varied would make
    // the contrast and reflow results vary with it.
    await page.setViewport({ width: 1680, height: 1100 });
    page.on("pageerror", (e) => {
      console.log("pageerror " + e.message);
      recentPageIssues.push("pageerror: " + e.message);
    });
    // Console `error` messages, collected for the same reason: a client that
    // already logged why it is stuck is a different bug from a selector that is
    // merely slow, and `waitForSelectorD` folds both into the same timeout line.
    page.on("console", (msg) => {
      if (msg.type() !== "error") return;
      // msg.text() renders a logged Error object as "JSHandle@error", which hid
      // the cause of a composer crash React reported this way. Resolve each
      // argument in the page: an Error gives its message and stack.
      void Promise.all(
        msg.args().map((a) =>
          a
            .evaluate((v) => (v instanceof Error ? v.message + "\n" + (v.stack || "") : String(v)))
            .catch(() => a.toString()),
        ),
      ).then((parts) => {
        const text = parts.join(" ").slice(0, 2000) || msg.text();
        console.log("consoleerror " + text);
        recentPageIssues.push("console.error: " + text);
      });
    });
    // Cleared on every TOP-LEVEL navigation, so a diagnostic printed after a
    // `load()`/`reload()` reports issues from the document that is actually on
    // screen rather than accumulating across every surface the run has visited.
    page.on("framenavigated", (frame) => {
      if (frame === page.mainFrame()) recentPageIssues = [];
    });
    watchPrefsWrites(page);
    // Mail-provider sign-in (#52): inert until oauthSurfaces sets its flag.
    await installOAuthFixture(page);
    if (PREFS_SET_DELAY_MS > 0) {
      // Held in the PAGE, before the request exists, so a navigation in the
      // meantime takes it down with the document — the shape a reload racing an
      // unanswered write has (#658).
      await page.evaluateOnNewDocument((ms) => {
        const orig = window.fetch;
        window.fetch = function (input, init) {
          const body = init && typeof init.body === "string" ? init.body : "";
          if (body.indexOf('"ClientPreferences/set"') < 0) return orig.call(this, input, init);
          return new Promise((r) => setTimeout(r, ms)).then(() => orig.call(this, input, init));
        };
      }, PREFS_SET_DELAY_MS);
      console.log("prefs-set delay " + PREFS_SET_DELAY_MS + "ms");
    }
    const cdp = await page.createCDPSession();
    await cdp.send("DOM.enable");
    await cdp.send("Accessibility.enable");

    await settled(page, "first load", () => page.goto(BASE + "/#/inbox/all", { waitUntil: "networkidle2", timeout: 60000 }));
    await waitForDesk(page);

    // The sender card's Learned sorting section and Settings' status block (#167).
    // BEFORE the matrix: it is read-only (the Forget question is canceled, never
    // confirmed, and nothing is trusted or untrusted), it needs no other step's
    // state, and a failure here should not cost the whole matrix first.
    await learnedSenderSurfaces(page, cdp);
    if (SHOTS && ONLY_SURFACES === null) await designShots(page);
    // A11Y_SETTINGS_ONLY=1 runs the Settings layout check alone (to probe it against a build).
    // A11Y_OFFLINE_ONLY=1 runs the offline reading step alone.
    if (process.env.A11Y_OFFLINE_ONLY === "1") {
      await offlineReadingStep(page);
      console.log("A11Y_OFFLINE_ONLY: stopping after the offline reading step");
      process.exit(0);
    }
    if (process.env.A11Y_SETTINGS_ONLY === "1") {
      await settingsIntegratedSurfaces(page);
      console.log("A11Y_SETTINGS_ONLY: stopping after the Settings layout check");
      process.exit(0);
    }
    // A11Y_SHOTS_ONLY=1 stops here (set by hand when only the pictures are wanted).
    if (process.env.A11Y_SHOTS_ONLY === "1") {
      console.log("A11Y_SHOTS_ONLY: stopping after the design shots");
      process.exit(0);
    }

    // ---- axe, every surface, every theme --------------------------------
    for (const theme of THEMES) {
      await chooseTheme(page, theme);
      for (const surface of SURFACES) {
        if (ONLY_SURFACES !== null && !surface.name.startsWith(ONLY_SURFACES)) continue;
        await surface.open(page);
        // ⚠ RE-ASSERTED PER SURFACE, because every surface now starts from a cold
        // document and a theme that failed to survive the reload would make this
        // pass lint the light palette while its lines say "dark". One attribute
        // read is cheap; a whole theme's results being about the wrong colors is
        // not detectable afterwards.
        const shown = await page.evaluate(() => document.documentElement.dataset["theme"]);
        if (shown !== theme.expect) {
          throw new Fail(
            13,
            "NOTHEME " + surface.name + " loaded with data-theme=" + shown +
              ", want " + theme.expect,
          );
        }
        // Re-injected per surface: a hash route change does not reload the
        // document, but `page.goto`/`reload` does, and `window.axe` goes with it.
        await injectAxe(page);
        // A surface marked `measured` is a position: fixed card that axe cannot
        // see below its ancestor's box; lsMeasured moves it under <body> for the
        // measurement only (see its doc).
        const measure = surface.measured ? (fn) => lsMeasured(page, fn) : (fn) => fn();
        await measure(() => axeAA(page, surface.name, theme.name));
        await measure(() => axeContrastAAA(page, surface.name, theme.name));
        // Every surface, on the synthetic fixture: the README's screenshots come
        // from here, so they never show anyone's real mail.
        if (SHOTS) await page.screenshot({ path: "/tmp/shots/surface-" + theme.name + "-" + surface.name + ".png" });
        if (surface.after) await surface.after(page);
        if (theme === THEMES[0]) tally.surfaces += 1;
      }
    }

    if (ONLY_SURFACES !== null) {
      if (ONLY_SURFACES === "contacts") await contactsSurfaces(page, cdp);
      if (ONLY_SURFACES === "settings-rules") await ruleFileSurfaces(page);
      console.log("A11Y_SURFACES=" + ONLY_SURFACES + ": stopping after " + tally.surfaces + " surfaces");
      printContrastReport();
      process.exit(0);
    }

    // ---- the announcement script (light) --------------------------------
    await chooseTheme(page, THEMES[0]);
    await announcementScript(page, cdp);
    await paneClosesInOneStep(page);
    await moveToAreaSurfaces(page);
    await searchBoxSurfaces(page, cdp);
    await notifySurfaces(page, cdp);
    await cleanupSurfaces(page, cdp);
    // Out of office before the invitation card and the Follow up strip, as
    // before. The reason it was first moved — a folded message's button behind
    // the settings overlay tripping label-content-name-mismatch — is fixed
    // (#759), and the folded pane is now linted on purpose by foldedSurfaces.
    await outOfOfficeSurfaces(page, cdp);
    await serverFiltersSurfaces(page, cdp);
    await foldedSurfaces(page, cdp);
    // The v1.103 hardening (ADR-056): the risky-file question, then the re-check
    // on open against the real clamd. Both before anything else that could open
    // the re-check messages (nothing else does).
    await riskyDownloadStep(page, browser);
    await riskyScreenshots(page);
    await rescanOnOpenStep(page);
    await inviteSurfaces(page, cdp);
    // The link warning page and the reader's note (#418), in light and dark; ends in light.
    await linkWarnSurfaces(page, cdp, browser);
    // The S/MIME notice on an encrypted message (#431), in light and dark; ends in light.
    await smimeSurfaces(page, cdp);
    // The bundle on the Inbox (ADR-065), in light and dark at two widths; ends in light.
    await bundleSurfaces(page, cdp);
    // The digest of that bundle (ADR-065 section 5), in light and dark at two widths; ends in light.
    await digestSurfaces(page, cdp);
    await followUpSurfaces(page, cdp);
    // Keys before the phone-width pass, which measures the keys page and the
    // revoke dialog with the keys this step makes (#796).
    await keysSurfaces(page, cdp);
    // The key-change prompts, on mail from rotated keys (ADR-054). After keys, which
    // makes the user's own key the composer's Encrypt switch needs.
    await keyChangeSurfaces(page, cdp);
    // Contacts (#816) before the phone-width pass, which measures its views.
    const contactIds = await contactsSurfaces(page, cdp);
    await ruleFileSurfaces(page);
    // API keys (#49) before the phone-width pass, which measures the row and
    // the approve dialog with the requests this step leaves waiting; they are
    // denied right after it, so nothing later carries the banner.
    await apiKeysSurfaces(page, cdp);
    await webhookSurfaces(page, cdp);
    // Mail-provider sign-in (#52) before the phone-width pass, which measures
    // the same surfaces with the same in-page fixture.
    await oauthSurfaces(page, cdp);
    // The composer's editor in a real browser (ADR-051): CSP, paste, fixed-size
    // body. Before the phone-width pass so its fixture draft is gone by then.
    await composerEditorSurfaces(page, cdp);
    await phoneWidthSurfaces(page, contactIds);
    await apiKeysCleanup(page);
    // Every pop-up menu on a phone (#880), after the API-key requests are denied
    // so no banner shifts the layout it measures.
    await phoneMenusSurfaces(page);
    // The whole Inbox at 360 px, AAA, light and dark (#448): the phone chrome's owner.
    await phoneInboxContrastSurfaces(page);
    // The desk's pictures, when screenshots were asked for (A11Y_SHOT_DIR).
    await deskShots(page);
    // No toolbar wraps, at five widths (#162); with its own negative controls.
    await wrapGuardSurfaces(page);
    // Settings beside the sidebar, using the width, nothing hidden (exit 38).
    await settingsIntegratedSurfaces(page);

    // ---- the negative controls ------------------------------------------
    await negativeControls(page, cdp);

    // A reply to the newsletter, saved: the server takes the original's own
    // picture, nothing from the web is in the draft (ADR-051 beta 5). Discards
    // its draft before anything else runs.
    await quotedReplyCarry(page);

    // ---- the docked split (#617), LAST: it changes the synced split --------
    await chooseTheme(page, THEMES[0]);
    await dockedSplitCheck(page);

    // ⚠ THE FINAL LINE IS NOT ALLOWED TO BE VACUOUS. Every number on it is a
    // denominator, and a CLEAN line reporting `surfaces=0 axe_runs=0` would be a
    // pass that examined nothing — which is what a mistake in the surface or theme
    // loop looks like from the outside, and what a debugging shortcut left in by
    // accident looks like too (one was: the matrix was cut to nothing while the
    // announcement half was being iterated on, and the run still printed CLEAN).
    if (tally.axeRuns === 0 || tally.surfaces === 0 || tally.announcements === 0) {
      throw new Fail(
        11,
        "NOSTEP nothing-ran: surfaces=" +
          tally.surfaces +
          " axe_runs=" +
          tally.axeRuns +
          " announcements=" +
          tally.announcements +
          " — a CLEAN line with a zero in it would be a pass that examined nothing",
      );
    }
    printContrastReport();
    console.log(
      (CONTRAST_REPORT ? "REPORT-ONLY " : "") +
        "CLEAN a11y surfaces=" +
        tally.surfaces +
        " themes=" +
        THEMES.length +
        " axe_runs=" +
        tally.axeRuns +
        " axe_violations=0 axe_passes=" +
        tally.passes +
        " axe_incomplete=" +
        tally.incomplete +
        " contrast_aaa_allowed=" +
        tally.contrastAllowed +
        " announcements=" +
        tally.announcements +
        " negative_controls=" +
        tally.controlsTripped +
        "/" +
        tally.controlsRun +
        " docked_split=" +
        (tally.dockedSplit ? "ok" : "NOT-RUN") +
        " scroll_away=" +
        (tally.scrollAway ? "ok" : "NOT-RUN") +
        " pane_close=" +
        (tally.paneClose ? "ok" : "NOT-RUN") +
        " move_menu=" +
        (tally.moveMenu ? "ok" : "NOT-RUN") +
        " move_sender=" +
        (tally.moveSender ? "ok" : "NOT-RUN") +
        " search_box=" +
        (tally.searchBox ? "ok" : "NOT-RUN") +
        " held_chip=" +
        (tally.heldChip ? "ok" : "NOT-RUN") +
        " notify=" +
        (tally.notify ? "ok" : "NOT-RUN") +
        " cleanup=" +
        (tally.cleanup ? "ok" : "NOT-RUN") +
        " invite=" +
        (tally.invite ? "ok" : "NOT-RUN") +
        " follow_up=" +
        (tally.followUp ? "ok" : "NOT-RUN") +
        " out_of_office=" +
        (tally.oof ? "ok" : "NOT-RUN") +
        " server_filters=" +
        (tally.serverFilters ? "ok" : "NOT-RUN") +
        " folded=" +
        (tally.folded ? "ok" : "NOT-RUN") +
        " phone_width=" +
        (tally.phoneWidth ? "ok" : "NOT-RUN") +
        " phone_menus=" +
        (tally.phoneMenus ? "ok" : "NOT-RUN") +
        " wrap_guard=" +
        (tally.wrapGuard ? "ok" : "NOT-RUN") +
        " settings_fit=" +
        (tally.settingsFit ? "ok" : "NOT-RUN") +
        " keys=" +
        (tally.keys ? "ok" : "NOT-RUN") +
        " contacts=" +
        (tally.contacts ? "ok" : "NOT-RUN") +
        " api_keys=" +
        (tally.apiKeys ? "ok" : "NOT-RUN") +
        " oauth=" +
        (tally.oauth ? "ok" : "NOT-RUN") +
        " composer_editor=" +
        (tally.composerEditor ? "ok" : "NOT-RUN") +
        " risky_question=" +
        (tally.risky ? "ok" : "NOT-RUN") +
        " rescan_on_open=" +
        (tally.rescan ? "ok" : "NOT-RUN") +
        " key_change=" +
        (tally.keyChange ? "ok" : "NOT-RUN") +
        " link_warning=" +
        (tally.linkWarn ? "ok" : "NOT-RUN") +
        " smime_notice=" +
        (tally.smime ? "ok" : "NOT-RUN") +
        " bundle=" +
        (tally.bundle ? "ok" : "NOT-RUN") +
        " digest=" +
        (tally.digest ? "ok" : "NOT-RUN") +
        " learned_sender=" +
        (tally.learned ? "ok" : "NOT-RUN") +
        " composer_quote=" +
        (tally.quote >= 3 ? "ok" : "NOT-RUN") +
        " axe_version=" +
        axeVersion +
        " NOT_CHECKED=held-attachment-panel,message-body-iframe,at-phrasing",
    );
  } finally {
    await browser.close();
  }
}

main().then(
  () => process.exit(0),
  (e) => {
    if (e instanceof Fail) {
      console.log(e.message);
      process.exit(e.code);
    }
    console.log("ERR " + (e && e.message ? e.message : String(e)));
    process.exit(2);
  },
);
