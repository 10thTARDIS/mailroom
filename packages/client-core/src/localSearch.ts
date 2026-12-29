// SPDX-License-Identifier: AGPL-3.0-only

// SEARCHING THE MAIL THIS DEVICE KEEPS, for when the server can't be asked.
//
// The words in the search box mean what they mean to the server: this is
// internal/search/parse.go again, evaluated against Email objects instead of an
// index. localSearch.cases.json holds queries, messages and the answers, and both this
// module and the server's own backend are tested against it
// (internal/search/local_search_cases_test.go), so the two can't drift apart.
//
// Three things are different, on purpose:
//   * words match by a simple rule for endings ("invoices" finds "invoice"), not by the
//     index's stemmer, and a word with a typo in it finds nothing;
//   * the text of a message is searched only when the device has it. Of an encrypted
//     message it never is, as on the server;
//   * what only the server knows (`about:`, `area:`, the text inside attachments and a
//     few more) is NAMED in `cannot`. Leaving such a part out would show mail that
//     nobody asked for, and treating it as "no match" would say that there is none.

import { KEYWORD_JUNK } from "./jmap/types";
import type { Email, EmailAddress, EmailBodyPart, EmailFilter, Id, Label, Mailbox } from "./jmap/types";
import { ABOUT, LIKE, type Quote, groupValue, isOperatorName, quoteAfter } from "./searchQuery";

/** What a search of this device needs to know besides the messages. */
export interface LocalSearchContext {
  labels: Readonly<Record<Id, Label>>;
  mailboxes: Readonly<Record<Id, Mailbox>>;
  now: number;
  /** The last word is still being typed. */
  prefix?: boolean;
}

export type LocalSearch =
  /** The parts of the query that only the server can answer, as they are typed. */
  | { cannot: string[]; ids: null }
  /** What was found, newest first. */
  | { cannot: null; ids: Id[] };

/** A message, as far as a query asks about it. Each part is worked out when it is asked for. */
class Held {
  private words = new Map<string, string[]>();
  constructor(
    readonly email: Email,
    private readonly ctx: LocalSearchContext,
  ) {}

  tokens(field: TextField): string[] {
    let got = this.words.get(field);
    if (!got) this.words.set(field, (got = analyze(this.text(field))));
    return got;
  }

  private text(field: TextField): string {
    const e = this.email;
    switch (field) {
      case "subject":
        return e.subject ?? "";
      case "people":
        return [...(e.from ?? []), ...this.to()].map((a) => `${a.name ?? ""} ${a.email}`).join(" ");
      case "filename":
        return this.files().map((f) => f.name ?? "").join(" ");
      case "body":
        return bodyText(e);
    }
  }

  to(): EmailAddress[] {
    return [...(this.email.to ?? []), ...(this.email.cc ?? [])];
  }

  files(): EmailBodyPart[] {
    return this.email.attachments ?? [];
  }

  inRole(role: Mailbox["role"]): boolean {
    return Object.keys(this.email.mailboxIds ?? {}).some((id) => this.ctx.mailboxes[id]?.role === role);
  }

  flag(atom: string): boolean {
    const e = this.email;
    const has = (keyword: string): boolean => e.keywords[keyword] === true;
    switch (atom) {
      case "unread":
        return !has("$seen");
      case "read":
        return has("$seen");
      case "starred":
        return has("$flagged");
      case "answered":
        return has("$answered");
      case "draft":
        return has("$draft");
      case "junk":
        return has(KEYWORD_JUNK) || this.inRole("junk");
      case "trashed":
        return this.inRole("trash");
      case "attachment":
        return e.hasAttachment === true;
      case "unsubscribe":
        return e.unsubscribe != null;
      case "snoozed":
        return e.snoozedUntil != null && Date.parse(e.snoozedUntil) > this.ctx.now;
      case "pinned":
        return e.isPinned === true;
      case "important":
        return e.isImportant === true;
      default:
        return this.files().some((f) => familyOf(f) === atom);
    }
  }
}

type TextField = "subject" | "people" | "body" | "filename";
type Test = (m: Held) => boolean;
const NOTHING: Test = () => false;
const FREE_TEXT: readonly TextField[] = ["subject", "people", "body"];

/** Finds the messages of `emails` that `query` asks for. */
export function searchLocally(query: string, emails: Iterable<Email>, ctx: LocalSearchContext): LocalSearch {
  return listLocally([ctx.prefix ? { query, queryPrefix: true } : { query }], emails, ctx) as LocalSearch;
}

/**
 * The messages of `emails` that at least one of `filters` asks for: the filters of a view
 * (planFor in views.ts), so that a folder or a label can be shown from this device as well.
 * Null when one of them asks for something that is not known here, such as an area.
 */
export function listLocally(
  filters: readonly EmailFilter[],
  emails: Iterable<Email>,
  ctx: LocalSearchContext,
): LocalSearch | null {
  const cannot = new Set<string>();
  const any: Test[] = [];
  for (const filter of filters) {
    const all: Test[] = [];
    let scoped = false;
    for (const [name, value] of Object.entries(filter)) {
      switch (name) {
        case "query": {
          const read = new Reader(value as string, { ...ctx, prefix: filter.queryPrefix === true }).read();
          read.cannot.forEach((part) => cannot.add(part));
          all.push(read.test);
          scoped = true;
          break;
        }
        case "queryPrefix":
          break;
        case "inMailbox":
          all.push((m) => m.email.mailboxIds[value as Id] === true);
          scoped ||= ctx.mailboxes[value as Id]?.role === "trash";
          break;
        case "inAccount":
          all.push((m) => Object.keys(m.email.mailboxIds).some((id) => ctx.mailboxes[id]?.accountId === value));
          break;
        case "hasKeyword":
          all.push((m) => m.email.keywords[value as string] === true);
          break;
        case "notKeyword":
          all.push((m) => m.email.keywords[value as string] !== true);
          break;
        case "isSnoozed":
          all.push((m) => m.flag("snoozed") === value);
          break;
        default:
          return null;
      }
    }
    // As on the server: deleted mail is in Trash, and only where that is what is asked for.
    any.push((m) => (scoped || !m.flag("trashed")) && all.every((t) => t(m)));
  }
  if (cannot.size > 0) return { cannot: [...cannot], ids: null };
  const found: Email[] = [];
  for (const e of emails) {
    const m = new Held(e, ctx);
    if (any.some((t) => t(m))) found.push(e);
  }
  const at = (e: Email): number => Date.parse(e.receivedAt) || 0;
  found.sort((a, b) => at(b) - at(a) || (a.id < b.id ? 1 : -1));
  return { cannot: null, ids: found.map((e) => e.id) };
}

// ---------------------------------------------------------------------------
// The query: tokenize() and parser of parse.go
// ---------------------------------------------------------------------------

interface Word {
  kind: "word";
  field: string;
  value: string;
  raw: string;
  quoted: boolean;
  negated: boolean;
}
type Item = Word | { kind: "open"; negated: boolean } | { kind: "close" } | { kind: "or" };

const MAX_DEPTH = 32;

function tokenize(q: string): Item[] {
  const out: Item[] = [];
  let cur = "";
  let field = "";
  let inQ: Quote = "";
  let negated = false;
  let had = false;
  let quoted = false;
  let depth = 0;
  let inWord = 0;
  const flush = (): void => {
    if (had) {
      if (field === "" && !quoted && !negated && cur === "OR") out.push({ kind: "or" });
      else out.push({ kind: "word", field, value: cur, raw: field === "" ? cur : `${field}:${cur}`, quoted, negated });
    }
    cur = "";
    field = "";
    negated = had = quoted = false;
    inWord = 0;
  };
  for (const c of q) {
    const fresh = cur === "" && field === "";
    const next = quoteAfter(inQ, c);
    if (next !== inQ) {
      inQ = next;
      had = quoted = true;
    } else if (inQ) {
      cur += c;
    } else if (c === " " || c === "\t" || c === "\n" || c === "\r") {
      flush();
    } else if (c === "-" && fresh && !negated) {
      negated = true;
    } else if (c === "(" && fresh && !had && depth < MAX_DEPTH) {
      out.push({ kind: "open", negated });
      negated = false;
      depth += 1;
    } else if (c === ")" && inWord === 0 && depth > 0) {
      flush();
      out.push({ kind: "close" });
      depth -= 1;
    } else if (c === ")" && inWord === 0 && fresh && !had) {
      // It closes nothing.
    } else if (c === ":" && field === "" && cur !== "" && !quoted && isOperatorName(cur)) {
      field = cur.toLowerCase();
      cur = "";
    } else {
      if (c === "(") inWord += 1;
      else if (c === ")" && inWord > 0) inWord -= 1;
      cur += c;
      had = true;
    }
  }
  flush();
  return out;
}

class Reader {
  private readonly items: Item[];
  private at = 0;
  private readonly cannot = new Set<string>();
  /** What the query says about deleted mail and junk, which are left out otherwise. As on
   * the server, nothing inside a negation counts, not even a double one. */
  private anywhere = false;
  private readonly named = new Set<string>();
  private not = 0;

  constructor(
    query: string,
    private readonly ctx: LocalSearchContext,
  ) {
    this.items = tokenize(query);
  }

  read(): { test: Test; cannot: string[] } {
    const asked = this.either(false) ?? (() => true);
    const hidden = ["trashed", "junk"].filter((atom) => !this.anywhere && !this.named.has(atom));
    return {
      test: (m) => asked(m) && !hidden.some((atom) => m.flag(atom)),
      cannot: [...this.cannot],
    };
  }

  private either(inGroup: boolean): Test | null {
    const any: Test[] = [];
    for (;;) {
      const all = this.every(inGroup);
      if (all.length > 0) any.push((m) => all.every((t) => t(m)));
      if (this.items[this.at]?.kind !== "or") break;
      this.at += 1;
    }
    return any.length === 0 ? null : (m) => any.some((t) => t(m));
  }

  private every(inGroup: boolean): Test[] {
    const out: Test[] = [];
    for (; this.at < this.items.length; ) {
      const item = this.items[this.at] as Item;
      if (item.kind === "or" || (item.kind === "close" && inGroup)) break;
      this.at += 1;
      if (item.kind === "close") continue;
      if (item.negated) this.not += 1;
      let test: Test | null;
      if (item.kind === "open") {
        test = this.either(true);
        if (this.items[this.at]?.kind === "close") this.at += 1;
      } else {
        test = this.word(item, this.at === this.items.length);
      }
      if (item.negated) this.not -= 1;
      if (test === null) continue;
      const asked = test;
      out.push(item.negated ? (m) => !asked(m) : asked);
    }
    return out;
  }

  private refuse(part: string): Test {
    this.cannot.add(part);
    return NOTHING;
  }

  /** `from:` and `to:`. This device keeps no contact groups. */
  private addressOrGroup(w: Word, v: string, of: (m: Held) => readonly EmailAddress[]): Test {
    const group = groupValue(v);
    if (group === null) return address(v, of);
    return group === "" ? NOTHING : this.refuse(`${w.field}:group:`);
  }

  private flag(atom: string): Test {
    if (this.not === 0) this.named.add(atom);
    return (m) => m.flag(atom);
  }

  private word(w: Word, last: boolean): Test | null {
    const v = w.value.trim();
    switch (w.field) {
      case "":
        return this.freeText(w, last);
      case "from":
        return this.addressOrGroup(w, v, (m) => m.email.from ?? []);
      case "to":
      case "cc":
      case "recipient":
        return this.addressOrGroup(w, v, (m) => m.to());
      case "alias":
      case "deliveredto":
        return address(v, (m) => (m.email.deliveredTo ? [{ name: null, email: m.email.deliveredTo }] : []));
      case "subject":
      case "body":
        return text([w.field], w.value, w.quoted);
      case "filename":
        if (!w.quoted && !v.endsWith("*") && v.replace(/^\.+|\.+$/g, "").includes(".")) return text(["filename"], v, true);
        return text(["filename"], w.quoted ? w.value : v.replace(/^\.+/, ""), w.quoted);
      case "label": {
        const name = v.toLowerCase();
        const label = Object.values(this.ctx.labels).find((l) => l.name.toLowerCase() === name);
        if (!label) return NOTHING;
        return (m) => m.email.labelIds?.[label.id] === true || (!!label.keyword && m.email.keywords[label.keyword] === true);
      }
      case "list": {
        const want = listId(v);
        return (m) => {
          const id = listId(m.email.listId ?? "");
          return want !== "" && (id === want || (want.includes(".") && id.endsWith(`.${want}`)));
        };
      }
      case "larger":
      case "smaller": {
        if (v === "") return NOTHING;
        const size = bytes(v);
        if (size === null) return NOTHING;
        return w.field === "larger" ? (m) => m.email.size > size : (m) => m.email.size < size;
      }
      case "is":
      case "has": {
        const atom = STATES[v.toLowerCase()];
        if (atom === undefined) return NOTHING;
        return ONLY_SERVER.has(atom) ? this.refuse(`${w.field}:${v}`) : this.flag(atom);
      }
      case "in": {
        const where = v.toLowerCase();
        if (where === "anywhere") {
          if (!w.negated) this.anywhere = true;
          return null;
        }
        if (["trash", "trashed", "bin"].includes(where)) return this.flag("trashed");
        return where === "junk" || where === "spam" ? this.flag("junk") : NOTHING;
      }
      case "keyword":
        return (m) => m.email.keywords[v] === true;
      case "after":
      case "since":
      case "before":
      case "until":
      case "on":
      case "date": {
        const days = period(v);
        if (days === null) return text(FREE_TEXT, w.raw, false);
        if (w.field === "after" || w.field === "since") return between(days.from, Infinity);
        if (w.field === "before" || w.field === "until") return between(-Infinity, days.from);
        return between(days.from, w.field === "on" ? days.from + DAY : days.to);
      }
      case "newer_than":
      case "older_than": {
        const from = cutoff(v, this.ctx.now);
        if (from === null) return NOTHING;
        return w.field === "newer_than" ? between(from, Infinity) : between(-Infinity, from);
      }
      case ABOUT:
      case LIKE:
      case "area":
      case "account":
      case "attachment":
        return v === "" ? NOTHING : this.refuse(`${w.field}:`);
      default:
        return NOTHING;
    }
  }

  private freeText(w: Word, last: boolean): Test | null {
    const v = w.value;
    if (v === "") return null;
    if (w.quoted) return text(FREE_TEXT, v, true);
    if (v.endsWith("*")) return text(FREE_TEXT, v, false);
    if (this.ctx.prefix && last && !w.negated) return text(FREE_TEXT, `${v}*`, false);
    if (isAddress(v)) {
      return address(v, (m) => [
        ...(m.email.from ?? []),
        ...m.to(),
        ...(m.email.deliveredTo ? [{ name: null, email: m.email.deliveredTo }] : []),
      ]);
    }
    return text(FREE_TEXT, v, isDomain(v) && v.includes("."));
  }
}

// ---------------------------------------------------------------------------
// Words
// ---------------------------------------------------------------------------

/** Lower case, split at everything that is neither a letter nor a digit. */
function analyze(s: string): string[] {
  return s.toLowerCase().match(/[\p{L}\p{Nd}]+/gu) ?? [];
}

/** A word without its ending, so that "invoices" finds "invoice" and "booked" finds
 * "booking". Rough: the server's index knows English better. */
export function wordStem(w: string): string {
  if (w.length < 4 || !/^[a-z]+$/.test(w)) return w;
  let s = w;
  if (s.endsWith("ies")) s = `${s.slice(0, -3)}y`;
  else if (/(ss|x|z|ch|sh)es$/.test(s)) s = s.slice(0, -2);
  else if (s.endsWith("s") && !/(ss|us|is)$/.test(s)) s = s.slice(0, -1);
  const cut = s.replace(/(ing|ed)$/, "");
  // "sing" and "bed" have no ending, and "need" only looks like it.
  if (cut !== s && cut.length > 2 && /[aeiouy]/.test(cut) && !cut.endsWith("e")) {
    s = /([bdfgmnprt])\1$/.test(cut) ? cut.slice(0, -1) : cut;
  }
  return s.length > 3 ? s.replace(/e$/, "").replace(/y$/, "i") : s;
}

function text(fields: readonly TextField[], value: string, phrase: boolean): Test | null {
  if (!phrase && value.endsWith("*")) {
    const typed = value.slice(0, -1);
    if (typed === "") return null;
    const start = analyze(typed)[0];
    return start === undefined ? NOTHING : (m) => fields.some((f) => m.tokens(f).some((w) => w.startsWith(start)));
  }
  const want = analyze(value).map(wordStem);
  if (want.length === 0) return NOTHING;
  return (m) =>
    fields.some((f) => {
      const have = m.tokens(f);
      if (!phrase) return want.every((w) => have.some((h) => wordStem(h) === w));
      return have.some((_, i) => want.every((w, j) => i + j < have.length && wordStem(have[i + j] as string) === w));
    });
}

const ENTITIES: Record<string, string> = { nbsp: " ", amp: "&", lt: "<", gt: ">", quot: '"', "#39": "'", apos: "'" };

function bodyText(e: Email): string {
  // Decrypted text may be in memory. A search doesn't look at it, here as on the server.
  if (e.encrypted === true) return "";
  const read = (parts: EmailBodyPart[] | null | undefined, type: string): string =>
    (parts ?? [])
      .filter((p) => p.type === type && p.partId !== null)
      .map((p) => e.bodyValues?.[p.partId as string]?.value ?? "")
      .join("\n");
  // A tag is a gap between words, as it is for the server: <b>in</b>voice is two.
  const html = read(e.htmlBody, "text/html")
    .replace(/<(script|style)\b[^]*?<\/\1\s*>/gi, " ")
    .replace(/<[^>]*>/g, " ")
    .replace(/&(nbsp|amp|lt|gt|quot|#39|apos);/g, (_, name: string) => ENTITIES[name] ?? " ");
  return [read(e.textBody, "text/plain"), html, e.preview ?? ""].join("\n");
}

// ---------------------------------------------------------------------------
// Addresses and lists: address.go, backend.go
// ---------------------------------------------------------------------------

const isDomain = (d: string): boolean => d.split(".").every((part) => /^[\p{L}\p{Nd}-]+$/u.test(part));

function isAddress(w: string): boolean {
  const at = w.indexOf("@");
  if (at < 1) return false;
  const domain = w.slice(at + 1);
  return domain.includes(".") && isDomain(domain) && /^[\p{L}\p{Nd}._\-+']+$/u.test(w.slice(0, at));
}

function address(value: string, of: (m: Held) => readonly EmailAddress[]): Test {
  let v = value.toLowerCase();
  const marker = ["*.", "@", "."].find((m) => v.startsWith(m)) ?? "";
  v = v.slice(marker.length).replace(/\.+$/, "");
  if (v === "" || v.includes("*")) return NOTHING;
  const addresses = (m: Held): string[] => of(m).map((a) => a.email.trim().toLowerCase());
  if (marker === "" && (v.includes("@") || !v.includes("."))) return (m) => addresses(m).includes(v);
  if (!isDomain(v) || !v.includes(".")) return NOTHING;
  return (m) =>
    addresses(m).some((a) => {
      const domain = a.slice(a.lastIndexOf("@") + 1).replace(/^\.+|\.+$/g, "");
      return a.includes("@") && (domain === v || domain.endsWith(`.${v}`));
    });
}

function listId(raw: string): string {
  const v = /<([^>]*)>[^<]*$/.exec(raw)?.[1] ?? raw;
  return v
    .trim()
    .toLowerCase()
    .replace(/^[<>]+|[<>]+$/g, "")
    .replace(/^\*\./, "")
    .replace(/@/g, ".")
    .replace(/^\.+|\.+$/g, "");
}

// ---------------------------------------------------------------------------
// States and files: flagAtom, storeStateKind, attachtype.go
// ---------------------------------------------------------------------------

const names = (atom: string, ...more: string[]): [string, string][] => [atom, ...more].map((n) => [n, atom]);

const STATES: Readonly<Record<string, string>> = Object.fromEntries([
  ...names("unread", "new"),
  ...names("read", "seen"),
  ...names("starred", "flagged", "star", "intray", "in-tray"),
  ...names("answered", "replied"),
  ...names("draft"),
  ...names("junk", "spam"),
  ...names("trashed", "trash", "deleted"),
  ...names("attachment", "attachments", "file"),
  ...names("unsubscribe"),
  ...names("snoozed"),
  ...names("pinned"),
  ...names("important", "above-line", "aboveline", "above_line"),
  ...names("muted"),
  ...names("vip"),
  ...names("pdf"),
  ...names("image", "images", "photo", "photos"),
  ...names("document", "documents", "doc"),
  ...names("spreadsheet", "spreadsheets", "sheet"),
  ...names("presentation", "presentations", "slides"),
]);

const ONLY_SERVER: ReadonlySet<string> = new Set(["muted", "vip"]);

const OFFICE = "application/vnd.openxmlformats-officedocument.";
const ODF = "application/vnd.oasis.opendocument.";
const FAMILIES: readonly { name: string; types: RegExp | readonly string[]; ends: readonly string[] }[] = [
  { name: "pdf", types: ["application/pdf", "application/x-pdf"], ends: ["pdf"] },
  {
    name: "image",
    types: /^image\//,
    ends: ["jpg", "jpeg", "png", "gif", "webp", "heic", "heif", "bmp", "tif", "tiff", "svg"],
  },
  {
    name: "document",
    types: [
      "application/msword",
      `${OFFICE}wordprocessingml.document`,
      `${ODF}text`,
      "application/rtf",
      "text/rtf",
      "text/plain",
      "text/markdown",
    ],
    ends: ["doc", "docx", "odt", "rtf", "txt", "md"],
  },
  {
    name: "spreadsheet",
    types: ["application/vnd.ms-excel", `${OFFICE}spreadsheetml.sheet`, `${ODF}spreadsheet`, "text/csv"],
    ends: ["xls", "xlsx", "ods", "csv"],
  },
  {
    name: "presentation",
    types: ["application/vnd.ms-powerpoint", `${OFFICE}presentationml.presentation`, `${ODF}presentation`],
    ends: ["ppt", "pptx", "odp", "key"],
  },
];

function familyOf(part: EmailBodyPart): string {
  const type = ((part.type ?? "").split(";")[0] as string).trim().toLowerCase();
  const byType = FAMILIES.find((f) => (f.types instanceof RegExp ? f.types.test(type) : f.types.includes(type)));
  if (byType) return byType.name;
  const end = /\.([^./]*)$/.exec((part.name ?? "").trim().toLowerCase())?.[1] ?? "";
  return end === "" ? "" : FAMILIES.find((f) => f.ends.includes(end))?.name ?? "";
}

// ---------------------------------------------------------------------------
// Sizes and dates: sizerange.go, daterange.go. Days are UTC days, as on the server.
// ---------------------------------------------------------------------------

const DAY = 86_400_000;

const between =
  (from: number, to: number): Test =>
  (m) => {
    const at = Date.parse(m.email.receivedAt);
    return at >= from && at < to;
  };

/** `5M`, `100K`, `1.5g`, `2000`: bytes, or null for what isn't a size. */
function bytes(v: string): number | null {
  const [, digits, unit] = /^(\d+\.?\d*|\.\d+)([kmg]?)b?$/.exec(v.toLowerCase()) ?? [];
  if (digits === undefined) return null;
  return Math.round(+digits * 1024 ** ["", "k", "m", "g"].indexOf(unit ?? ""));
}

/** A day, a month or a year, up to but not including its end. */
function period(v: string): { from: number; to: number } | null {
  const [, y, m, d] = /^(\d{4})(?:-(\d\d)(?:-(\d\d))?)?$/.exec(v) ?? [];
  if (y === undefined) return null;
  const at = (year: number, month: number, day: number): number => new Date(0).setUTCFullYear(year, month, day);
  const from = at(+y, m === undefined ? 0 : +m - 1, d === undefined ? 1 : +d);
  // Not 2026-02-30, which would be a day in March.
  if (new Date(from).toISOString().slice(0, v.length) !== v) return null;
  if (d !== undefined) return { from, to: from + DAY };
  return { from, to: m === undefined ? at(+y + 1, 0, 1) : at(+y, +m, 1) };
}

/** The day that lies so long before now: `7d`, `2w`, `6m`, `1y`. */
function cutoff(v: string, now: number): number | null {
  const [, digits, unit] = /^(\d{1,4})([dwmy])$/.exec(v.toLowerCase()) ?? [];
  if (digits === undefined) return null;
  const n = +digits;
  const today = new Date(now);
  const [y, m, d] = [today.getUTCFullYear(), today.getUTCMonth(), today.getUTCDate()];
  if (unit === "d" || unit === "w") return Date.UTC(y, m, d) - (unit === "d" ? n : 7 * n) * DAY;
  const months = y * 12 + m - (unit === "m" ? n : 12 * n);
  const month = new Date(0);
  month.setUTCFullYear(Math.floor(months / 12), (((months % 12) + 12) % 12) + 1, 0); // its last day
  month.setUTCDate(Math.min(d, month.getUTCDate()));
  return month.getTime();
}
