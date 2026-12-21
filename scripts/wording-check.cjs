#!/usr/bin/env node
// SPDX-License-Identifier: AGPL-3.0-only
//
// Checks the rules of docs/wording.md that a script can check: retired terms,
// filler words, British spellings and "click here", in app text, the docs in
// scope and code comments.
//
//   node scripts/wording-check.cjs            enforce: exit 1 on any finding
//   node scripts/wording-check.cjs --report   print per-rule counts and samples, exit 0
//   node scripts/wording-check.cjs --verbose  every finding, not a sample
//   node scripts/wording-check.cjs --self-test
//
// A line keeps a word on purpose with `wording-ok: <reason>` on the same line
// (a comment, or <!-- --> in Markdown). A whole file is exempt only through
// scripts/wording-allow.txt, one "path  # reason" per line.
"use strict";

const fs = require("fs");
const path = require("path");

// ---- rules --------------------------------------------------------------------
// where: "app" (i18n string values), "docs" (Markdown in scope), "comments" (code).
const RULES = [
  // Retired terms (glossary, "Not" column). App text and docs only: code comments
  // may name the code's own concepts, quoted as identifiers.
  { id: "retired:desk", re: /\bdesk(s|'s)?\b/i, where: ["app", "docs"], say: 'use "Inbox"' },
  { id: "retired:in-tray", re: /\bin-?tray\b|\btray\b/i, where: ["app", "docs"], say: 'use "Starred"' },
  { id: "retired:sweep", re: /\bsweep(s|ing)?\b/i, where: ["app", "docs"], say: 'use "auto-archive"' },
  { id: "retired:clears-after", re: /\bclears? after\b/i, where: ["app", "docs"], say: 'use "archives after"' },
  { id: "retired:server-filter", re: /\bserver filters?\b/i, where: ["app", "docs"], say: 'use "mail server rules"' },
  { id: "retired:category-tab", re: /\bcategory tabs?\b|\bgmail categor(y|ies)\b/i, where: ["app", "docs"], say: 'use "category" (Mailroom\'s own five, not Gmail\'s)' },
  // The categories were renamed so they do not share names with the areas (Primary, Updates,
  // Promotions stay right for areas, so only the exact phrases that name a category are retired).
  { id: "retired:category-name", re: /\b(primary|promotions|updates) categor(y|ies)\b|\bcategor(y|ies) (primary|promotions|updates)\b/i, where: ["app", "docs"], say: 'the categories are Personal, Promotional and Notifications (areas keep Primary, Promotions and Updates)' },
  { id: "retired:surface", re: /\b(on the surface|the surface|surfaced?)\b/i, where: ["app", "docs"], say: 'use "Important"' },
  { id: "retired:needs-you", re: /\bneeds you\b/i, where: ["app", "docs"], say: 'use "Important"' },
  { id: "retired:nag", re: /\bnag(s|ging)?\b/i, where: ["app", "docs"], say: 'use "remind"' },
  { id: "retired:spam", re: /\bspam\b/i, where: ["app", "docs"], say: 'use "Junk" (a provider\'s own folder name may stay, marked wording-ok)' },
  // Not in comments: there "login" mostly names a route (/auth/login) or the IMAP
  // LOGIN command, which are identifiers.
  { id: "retired:login", re: /\blog ?(in|out)\b|\blog(in|out)s?\b/i, where: ["app", "docs"], say: 'use "sign in" / "sign out"' },
  { id: "retired:priority", re: /\bpriority\b/i, where: ["app"], say: 'use "Important" / "Not important"' },
  { id: "retired:thread", re: /\bthreads?\b/i, where: ["app"], say: 'use "conversation"' },
  { id: "retired:identity", re: /\bidentit(y|ies)\b/i, where: ["app"], say: 'use "address"' },
  // Filler and hedging (rule 8).
  { id: "filler", re: /\b(simply|basically|in order to|note that|actually|very)\b/i, where: ["app", "docs"], say: "cut it" },
  // In comments "actually" and "very" mostly carry meaning: "actually" marks the
  // difference between what is claimed and what happens, which this codebase
  // writes about on purpose. Only pure filler is checked there.
  { id: "filler", re: /\b(simply|basically|in order to|note that)\b/i, where: ["comments"], say: "cut it" },
  { id: "filler:please", re: /\bplease\b/i, where: ["app", "docs"], say: "cut it" },
  // Links (rule 13).
  { id: "link-text", re: /\bclick here\b|\[(here|this link|link)\]/i, where: ["app", "docs", "comments"], say: "say where the link goes" },
  // American spelling (rule 15). Whole words only, so code identifiers in
  // backticks are still caught; quote those with wording-ok if they must stay.
  {
    id: "spelling",
    re: /\b(colours?|coloured|behaviours?|favou?rite?s?(?<=ou\w*)|honours?|centres?|centred|licences?|cancell(ed|ing)|labell(ed|ing)|modell(ed|ing)|travell(ed|ing)|signalled|fulfil|catalogue|dialogue|programme|grey|analys(e|ed|es|ing)|paralys(e|ed)|(organi|recogni|apologi|priori|mini|maxi|summari|customi|optimi|normali|authori|initiali|seriali|synchroni|utili|categori|emphasi|reali|finali|personali|standardi|visuali|memori|sanitis)s(e|ed|es|ing|ation|ations|er|ers))\b/i,
    where: ["app", "docs", "comments"],
    say: "use American spelling",
  },
];

// ---- what is in scope ---------------------------------------------------------
const HISTORICAL = new Set([
  "docs/mailroom-design-review.md",
  "docs/mailroom-spec.md",
  "docs/client-design-exploration.md",
  "docs/search-spike.md",
  "docs/production-cutover-runbook.md",
  "docs/wording.md", // the framework quotes the retired words on purpose
]);
const SKIP_DIRS = new Set(["node_modules", ".git", "dist", "testdata", "vendor", "images"]);

function walk(dir, out) {
  let entries;
  try {
    entries = fs.readdirSync(dir, { withFileTypes: true });
  } catch {
    return out;
  }
  for (const e of entries) {
    if (SKIP_DIRS.has(e.name)) continue;
    const p = path.join(dir, e.name);
    if (e.isDirectory()) walk(p, out);
    else out.push(p);
  }
  return out;
}

function loadAllow(root) {
  const set = new Set();
  let text = "";
  try {
    text = fs.readFileSync(path.join(root, "scripts/wording-allow.txt"), "utf8");
  } catch {
    return set;
  }
  for (const raw of text.split("\n")) {
    const line = raw.trim();
    if (!line || line.startsWith("#")) continue;
    const [p, reason] = line.split(/\s+#\s*/);
    if (!reason) throw new Error(`scripts/wording-allow.txt: "${p}" has no reason`);
    set.add(p.trim());
  }
  return set;
}

// Each source yields {file, line, text, where}.
function* appText(root) {
  // English only: the other locales are other languages, and the wording rules are English words.
  const file = "web/src/app/locales/en.ts";
  let lines;
  try {
    lines = fs.readFileSync(path.join(root, file), "utf8").split("\n");
  } catch {
    return;
  }
  for (let i = 0; i < lines.length; i++) {
    // Only the string value: `"key.name": "the text",` -> the text. Keys are identifiers.
    const m = /^\s*"[^"]+"\s*:\s*(".*")\s*,?\s*(\/\/.*)?$/.exec(lines[i]);
    if (m) yield { file, line: i + 1, text: m[1] + (m[2] || ""), where: "app" };
  }
}

function* docsText(root, allow) {
  const roots = ["README.md", "CONTRIBUTING.md", "SECURITY.md", "web", "deploy", "docs", "packages/client-core"];
  const files = [];
  for (const r of roots) {
    const p = path.join(root, r);
    if (r.endsWith(".md")) files.push(p);
    else walk(p, files);
  }
  for (const abs of files) {
    const rel = path.relative(root, abs).split(path.sep).join("/");
    if (!rel.endsWith(".md") || HISTORICAL.has(rel) || rel.startsWith("docs/adr/") || allow.has(rel)) continue;
    let inFence = false;
    let lines;
    try {
      lines = fs.readFileSync(abs, "utf8").split("\n");
    } catch {
      continue; // a root file this tree does not have
    }
    // YAML front matter (a leading --- block) holds identifiers, not prose.
    let start = 0;
    if (lines[0] === "---") {
      const end = lines.indexOf("---", 1);
      if (end > 0) start = end + 1;
    }
    for (let i = start; i < lines.length; i++) {
      if (/^\s*```/.test(lines[i])) {
        inFence = !inFence;
        continue;
      }
      if (inFence) continue; // code blocks show code, not prose
      // Inline code, and link and image TARGETS, are names, not prose: the text
      // of a link is still checked.
      yield { file: rel, line: i + 1, text: lines[i].replace(/`[^`]*`/g, "``").replace(/\]\([^)]*\)/g, "]()").replace(/\b(src|href)="[^"]*"/g, '$1=""'), where: "docs" };
    }
  }
  // The changelog's [Unreleased] section only: released sections are records.
  try {
    const lines = fs.readFileSync(path.join(root, "CHANGELOG.md"), "utf8").split("\n");
    let on = false;
    for (let i = 0; i < lines.length; i++) {
      if (/^## \[/.test(lines[i])) on = /^## \[Unreleased\]/.test(lines[i]);
      else if (on) yield { file: "CHANGELOG.md", line: i + 1, text: lines[i].replace(/`[^`]*`/g, "``"), where: "docs" };
    }
  } catch {
    /* no changelog */
  }
}

function* commentText(root, allow) {
  const files = [];
  for (const r of ["cmd", "internal", "web/src", "packages/client-core/src", "scripts"]) walk(path.join(root, r), files);
  for (const abs of files) {
    const rel = path.relative(root, abs).split(path.sep).join("/");
    if (!/\.(go|ts|tsx|cjs|mjs|js|sh)$/.test(rel) || allow.has(rel) || rel === "scripts/wording-check.cjs") continue;
    const lines = fs.readFileSync(abs, "utf8").split("\n");
    const hash = rel.endsWith(".sh");
    for (let i = 0; i < lines.length; i++) {
      const l = lines[i];
      const m = hash ? /(^|\s)#\s?(.*)$/.exec(l) : /\/\/\s?(.*)$|^\s*\/?\*+\s?(.*)$/.exec(l);
      if (!m) continue;
      const text = (hash ? m[2] : m[1] ?? m[2] ?? "").replace(/`[^`]*`/g, "``");
      if (text.trim()) yield { file: rel, line: i + 1, text, where: "comments" };
    }
  }
}

function check(root) {
  const allow = loadAllow(root);
  const findings = [];
  const sources = [appText(root), docsText(root, allow), commentText(root, allow)];
  for (const src of sources) {
    for (const item of src) {
      if (/wording-ok:/.test(item.text)) continue;
      for (const rule of RULES) {
        if (!rule.where.includes(item.where)) continue;
        const m = rule.re.exec(item.text);
        if (m) findings.push({ ...item, rule: rule.id, match: m[0], say: rule.say });
      }
    }
  }
  return findings;
}

function print(findings, verbose) {
  const by = new Map();
  for (const f of findings) {
    const k = `${f.rule} [${f.where}]`;
    if (!by.has(k)) by.set(k, []);
    by.get(k).push(f);
  }
  const keys = [...by.keys()].sort();
  for (const k of keys) {
    const list = by.get(k);
    console.log(`${k}: ${list.length} (${list[0].say})`);
    for (const f of verbose ? list : list.slice(0, 3)) console.log(`  ${f.file}:${f.line}  "${f.match}"`);
    if (!verbose && list.length > 3) console.log(`  … and ${list.length - 3} more (--verbose lists them all)`);
  }
  const byWhere = { app: 0, docs: 0, comments: 0 };
  for (const f of findings) byWhere[f.where]++;
  console.log(`wording: ${findings.length} finding(s): app ${byWhere.app}, docs ${byWhere.docs}, comments ${byWhere.comments}`);
}

// ---- self-test: every rule can fire, and an exempt line cannot --------------------
function selfTest() {
  const tmp = fs.mkdtempSync(path.join(require("os").tmpdir(), "wording-"));
  const w = (p, s) => {
    fs.mkdirSync(path.dirname(path.join(tmp, p)), { recursive: true });
    fs.writeFileSync(path.join(tmp, p), s);
  };
  w("web/src/app/locales/en.ts", [
    '  "a": "Open the desk",',
    '  "b": "Put it in the in-tray",',
    '  "c": "Drawer clears after 7 days",',
    '  "d": "Your server filters",',
    '  "e": "Log in to continue",',
    '  "f": "Please wait",',
    '  "g": "Pick a colour",',
    '  "g2": "Add emphasis",',
    '  "h": "Gmail calls it Spam", // wording-ok: the provider\'s own folder name',
    '  "cat1": "Mail in the Promotions category",',
    '  "desk.key": "Archive",',
  ].join("\n"));
  w("docs/guide/x.md", "Simply click here to organise mail.\n```\ndesk inside a code block\n```\nUse `desk` in code.\n");
  w("docs/guide/area.md", "The Promotions area is fed by Promotional mail. Updates is an area, and so is Primary.\n");
  w("docs/api/fm.md", "---\nurn: urn:mailroom:desk\n---\n# Inbox\n");
  w("docs/guide/links.md", "See [the Inbox](desk-and-areas.md) and ![The Inbox](images/desk-light.png).\nSee [the desk](inbox.md).\n<img src=\"images/desk-dark.png\" alt=\"The Inbox\">\n");
  w("docs/adr/ADR-001-x.md", "The desk, in a historical record.\n");
  w("internal/x/x.go", "package x\n// This colour is basically fine.\nvar deskPreferences = 1 // the desk preference identifier\n");
  const got = check(tmp);
  const has = (rule, file) => got.some((f) => f.rule === rule && (!file || f.file === file));
  const cases = [
    ["retired:desk fires in app text", has("retired:desk", "web/src/app/locales/en.ts")],
    ["retired:in-tray fires", has("retired:in-tray")],
    ["retired:category-name fires on a category phrase", has("retired:category-name", "web/src/app/locales/en.ts")],
    ["retired:category-name leaves an area name alone", !got.some((f) => f.rule === "retired:category-name" && f.file === "docs/guide/area.md")],
    ["retired:clears-after fires", has("retired:clears-after")],
    ["retired:server-filter fires", has("retired:server-filter")],
    ["retired:login fires", has("retired:login")],
    ["filler:please fires", has("filler:please")],
    ["spelling fires in app text", has("spelling", "web/src/app/locales/en.ts")],
    ["a word that only looks British (emphasis) is not a spelling finding", !got.some((f) => f.rule === "spelling" && /emphasis/i.test(f.match))],
    ["filler and link-text and spelling fire in docs", has("filler", "docs/guide/x.md") && has("link-text", "docs/guide/x.md") && has("spelling", "docs/guide/x.md")],
    ["spelling and filler fire in comments", has("spelling", "internal/x/x.go") && has("filler", "internal/x/x.go")],
    ["wording-ok exempts its line", !got.some((f) => f.file === "web/src/app/locales/en.ts" && f.match.toLowerCase() === "spam")],
    ["an i18n key is never checked", !got.some((f) => f.file === "web/src/app/locales/en.ts" && f.line === 9)],
    ["code blocks and inline code in docs are not prose", got.filter((f) => f.file === "docs/guide/x.md" && f.rule === "retired:desk").length === 0],
    ["ADRs are historical records", !got.some((f) => f.file.startsWith("docs/adr/"))],
    ["YAML front matter holds identifiers, not prose", !got.some((f) => f.file === "docs/api/fm.md")],
    ["link and image targets are names, not prose", !got.some((f) => f.file === "docs/guide/links.md" && (f.line === 1 || f.line === 3))],
    ["a link's own text is still prose", got.some((f) => f.file === "docs/guide/links.md" && f.line === 2 && f.rule === "retired:desk")],
    ["retired terms are not checked in comments", !got.some((f) => f.where === "comments" && f.rule === "retired:desk")],
  ];
  let bad = 0;
  for (const [name, ok] of cases) {
    console.log(`${ok ? "ok  " : "FAIL"} ${name}`);
    if (!ok) bad++;
  }
  fs.rmSync(tmp, { recursive: true, force: true });
  if (bad) {
    console.log(`self-test: ${bad} case(s) failed`);
    process.exit(1);
  }
  console.log("self-test: all cases passed");
}

const args = process.argv.slice(2);
if (args.includes("--self-test")) {
  selfTest();
} else {
  const root = path.resolve(__dirname, "..");
  const findings = check(root);
  print(findings, args.includes("--verbose"));
  if (!args.includes("--report") && findings.length > 0) process.exit(1);
}
