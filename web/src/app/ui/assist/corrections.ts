// SPDX-License-Identifier: AGPL-3.0-only

// CORRECTIONS TO A PERSON'S OWN TEXT (#358): what is sent to be corrected, what came
// back as separate changes, and putting one change into the draft.
//
// Only the person's own words are sent. A quote, and everything from the signature on,
// stays here: the server can't tell a quote of encrypted mail from the reply to it.
//
// A change is a place in the text that was sent. It is put in by changing the letters at
// that place and nothing around them, so formatting, links and pictures are untouched.

/** One change: `was` at `at` becomes `now`. */
export interface Correction {
  at: number;
  was: string;
  now: string;
  /** A few words around it, to show where it is. */
  before: string;
  after: string;
}

/** A run of the text, and how to put other letters in its place in the draft. */
interface Piece {
  at: number;
  text: string;
  write: (text: string) => void;
}

const BLOCK = /^(p|div|li|ul|ol|h[1-6]|pre|table|tr|td|th|hr)$/i;
/** Not the person's words, or not words at all. */
const NOT_OWN = /^(blockquote|style|script|template)$/i;

/** One character for one character, so that places in the text stay places in the draft. */
const plainSpaces = (s: string): string => s.replace(/[\s\u00a0]/g, " ");

function piecesOfHtml(doc: Document): { text: string; pieces: Piece[] } {
  const pieces: Piece[] = [];
  let text = "";
  const newLine = (): void => {
    if (text !== "" && !text.endsWith("\n")) text += "\n";
  };
  const walk = (node: Node): void => {
    if (node.nodeType === Node.TEXT_NODE) {
      const s = plainSpaces(node.nodeValue ?? "");
      if (s === "") return;
      pieces.push({ at: text.length, text: s, write: (v) => (node.nodeValue = v) });
      text += s;
      return;
    }
    const name = node.nodeName;
    if (NOT_OWN.test(name)) return newLine();
    if (/^br$/i.test(name)) {
      text += "\n";
      return;
    }
    const block = BLOCK.test(name);
    if (block) newLine();
    node.childNodes.forEach(walk);
    if (block) newLine();
  };
  walk(doc.body);
  return { text, pieces };
}

function piecesOfText(lines: string[]): { text: string; pieces: Piece[] } {
  const pieces: Piece[] = [];
  let text = "";
  lines.forEach((line, i) => {
    if (/^\s*>/.test(line)) return;
    pieces.push({ at: text.length, text: line, write: (v) => (lines[i] = v) });
    text += `${line}\n`;
  });
  return { text, pieces };
}

const parse = (html: string): Document => new DOMParser().parseFromString(html, "text/html");

/** Where these lines stand last in the text, as whole lines, or -1. A signature that is
 * only a name must not be found inside a sentence. */
function lastWholeLines(text: string, lines: string): number {
  if (lines === "") return -1;
  for (let i = text.lastIndexOf(lines); i >= 0; i = i === 0 ? -1 : text.lastIndexOf(lines, i - 1)) {
    if ((i === 0 || text[i - 1] === "\n") && /^[^\S\n]*(\n|$)/.test(text.slice(i + lines.length))) return i;
  }
  return -1;
}

/** The person's own words in a draft. `signatures` are the ones that can be in it, in the
 * same form: a draft opened again does not say which it has. */
export function ownText(body: string, rich: boolean, signatures: readonly string[]): string {
  const { text } = rich ? piecesOfHtml(parse(body)) : piecesOfText(body.split("\n"));
  const ends = signatures.map((s) => lastWholeLines(text, ownText(s, rich, []).trim()));
  ends.push(text.search(/^-- ?$/m));
  return text.slice(0, Math.min(text.length, ...ends.filter((e) => e >= 0))).trimEnd();
}

/** The draft's HTML again. The app reads and writes no markup through the page's own
 * elements (a test holds it to that), so this goes by the serializer, whose output is
 * XHTML: a namespace on each outermost element, and `<br />`. In that output `<` and `>`
 * stand only around tags, so neither change can touch the person's text. */
function htmlOf(body: HTMLElement): string {
  const xml = new XMLSerializer();
  return [...body.childNodes]
    .map((n) => xml.serializeToString(n))
    .join("")
    .replace(/<([a-z0-9]+) xmlns="http:\/\/www\.w3\.org\/1999\/xhtml"/g, "<$1")
    .replace(/ ?\/>/g, ">");
}

/** The draft with one change made. */
export function withCorrection(body: string, rich: boolean, c: Correction): string {
  const doc = rich ? parse(body) : null;
  const lines = body.split("\n");
  const { pieces } = doc ? piecesOfHtml(doc) : piecesOfText(lines);
  const end = c.at + c.was.length;
  let left: string | null = c.now;
  for (const p of pieces) {
    const stop = p.at + p.text.length;
    // New letters go into the first run that the change touches.
    const touched = c.was === "" ? left !== null && p.at <= c.at && c.at <= stop : p.at < end && c.at < stop;
    if (!touched) continue;
    const from = Math.max(0, c.at - p.at);
    p.write(p.text.slice(0, from) + (left ?? "") + p.text.slice(Math.min(p.text.length, end - p.at)));
    left = null;
  }
  return doc ? htmlOf(doc.body) : lines.join("\n");
}

const TOKEN = /\n|[^\S\n]+|[\p{L}\p{N}\p{M}'’]+|\S/gu;
/** More separate changes than this is another text, not a corrected one. */
const MOST = 400;

/** Which tokens of a and b are not in the other, in order (Myers). Null past MOST. */
function edits(a: readonly string[], b: readonly string[]): { a: Set<number>; b: Set<number> } | null {
  const trace: Map<number, number>[] = [];
  let v = new Map<number, number>([[1, 0]]);
  for (let d = 0; d <= MOST * 2; d++) {
    trace.push(new Map(v));
    for (let k = -d; k <= d; k += 2) {
      let x = k === -d || (k !== d && (v.get(k - 1) ?? -1) < (v.get(k + 1) ?? -1)) ? (v.get(k + 1) ?? 0) : (v.get(k - 1) ?? 0) + 1;
      while (x < a.length && x - k < b.length && a[x] === b[x - k]) x++;
      v.set(k, x);
      if (x < a.length || x - k < b.length) continue;
      const gone = new Set<number>();
      const come = new Set<number>();
      let kk = k;
      for (let dd = d; dd > 0; dd--) {
        const prev = trace[dd]!;
        const down = kk === -dd || (kk !== dd && (prev.get(kk - 1) ?? -1) < (prev.get(kk + 1) ?? -1));
        const from = down ? kk + 1 : kk - 1;
        const px = prev.get(from) ?? 0;
        if (down) come.add(px - from);
        else gone.add(px);
        kk = from;
      }
      return { a: gone, b: come };
    }
    v = new Map(v);
  }
  return null;
}

/** The changes between a text and its corrected form, first to last. Null when it is
 * so different that it is not a correction. */
export function corrections(text: string, corrected: string): Correction[] | null {
  const a = text.match(TOKEN) ?? [];
  const b = corrected.match(TOKEN) ?? [];
  const diff = edits(a, b);
  if (!diff) return null;
  const out: { at: number; was: string; now: string }[] = [];
  let i = 0;
  let j = 0;
  let at = 0;
  while (i < a.length || j < b.length) {
    const start = at;
    let was = "";
    let now = "";
    for (;;) {
      if (diff.a.has(i)) {
        was += a[i];
        at += a[i++]!.length;
      } else if (diff.b.has(j)) now += b[j++];
      else break;
    }
    if (was !== "" || now !== "") out.push({ at: start, was, now });
    if (i < a.length) {
      at += a[i]!.length;
      i++;
      j++;
    } else if (j < b.length) j++;
  }
  // "in the" to "at" is one change to read, not a swap and a removal. Two swaps beside
  // each other stay two, so each word keeps its own formatting.
  const joined: typeof out = [];
  for (const c of out) {
    const last = joined[joined.length - 1];
    const gap = last ? text.slice(last.at + last.was.length, c.at) : "";
    const swaps = last && last.was !== "" && last.now !== "" && c.was !== "" && c.now !== "";
    if (last && !swaps && /^[^\S\n]+$/.test(gap)) {
      last.was += gap + c.was;
      last.now += gap + c.now;
    } else joined.push(c);
  }
  const squeezed = (s: string): string => s.replace(/\s+/g, " ");
  return (
    joined
      // Line breaks are the person's own, and a change of spaces alone can't be seen.
      .filter((c) => !/\n/.test(c.was + c.now) && squeezed(c.was) !== squeezed(c.now))
      .filter((c) => (c.was + c.now).trim() !== "" || c.at + c.was.length < text.trimEnd().length)
      .map((c) => {
        const end = c.at + c.was.length;
        return {
          ...c,
          before: /(?:\S+[^\S\n]+){0,4}\S*$/.exec(text.slice(Math.max(0, c.at - 60), c.at).split("\n").pop()!)![0],
          after: /^\S*(?:[^\S\n]+\S+){0,4}/.exec(text.slice(end, end + 60).split("\n")[0]!)![0],
        };
      })
  );
}

/** The rest of the changes once one was made: the later ones have moved. */
export function afterMaking(list: readonly Correction[], made: Correction): Correction[] {
  return list
    .filter((c) => c !== made)
    .map((c) => (c.at > made.at ? { ...c, at: c.at + made.now.length - made.was.length } : c));
}
