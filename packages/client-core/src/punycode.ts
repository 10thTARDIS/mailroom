// SPDX-License-Identifier: AGPL-3.0-only

// HOST NAMES WITH LETTERS OUTSIDE a-z, IN BOTH THEIR FORMS (RFC 3492, RFC 5891).
//
// Written here because the package has no dependencies and may not count on `URL`: React
// Native's does not convert such a name. Internal, not part of the published interface.
//
// This is the encoding, not all of IDNA. A name that maps differently elsewhere leads to
// another host, never to another host SHOWN as this one: both forms come from here, and
// the ASCII one is what is asked and what is shown.

const BASE = 36;
const TMIN = 1;
const TMAX = 26;
const SKEW = 38;
const DAMP = 700;
const MAX = 0x10ffff;

function adapt(delta: number, count: number, first: boolean): number {
  let d = first ? Math.floor(delta / DAMP) : delta >> 1;
  d += Math.floor(d / count);
  let k = 0;
  for (; d > ((BASE - TMIN) * TMAX) >> 1; k += BASE) d = Math.floor(d / (BASE - TMIN));
  return k + Math.floor(((BASE - TMIN + 1) * d) / (d + SKEW));
}

const threshold = (k: number, bias: number): number => Math.min(TMAX, Math.max(TMIN, k - bias));
const DIGITS = "abcdefghijklmnopqrstuvwxyz0123456789";

function encodeLabel(label: string): string {
  const points = [...label].map((c) => c.codePointAt(0) as number);
  let out = points.filter((p) => p < 0x80).map((p) => String.fromCharCode(p)).join("");
  let done = out.length;
  const basic = done;
  if (basic > 0) out += "-";
  let n = 0x80;
  let delta = 0;
  let bias = 72;
  while (done < points.length) {
    const next = Math.min(...points.filter((p) => p >= n));
    delta += (next - n) * (done + 1);
    n = next;
    for (const p of points) {
      if (p < n) delta += 1;
      if (p !== n) continue;
      let q = delta;
      for (let k = BASE; ; k += BASE) {
        const t = threshold(k, bias);
        if (q < t) break;
        out += DIGITS.charAt(t + ((q - t) % (BASE - t)));
        q = Math.floor((q - t) / (BASE - t));
      }
      out += DIGITS.charAt(q);
      bias = adapt(delta, done + 1, done === basic);
      delta = 0;
      done += 1;
    }
    delta += 1;
    n += 1;
  }
  return out;
}

/** The label behind `xn--`, or null when it is not valid. */
function decodeLabel(text: string): string | null {
  const cut = text.lastIndexOf("-");
  const out = cut > 0 ? [...text.slice(0, cut)].map((c) => c.charCodeAt(0)) : [];
  let n = 0x80;
  let i = 0;
  let bias = 72;
  for (let at = cut > 0 ? cut + 1 : 0; at < text.length; ) {
    const before = i;
    let weight = 1;
    for (let k = BASE; ; k += BASE) {
      const digit = at < text.length ? DIGITS.indexOf(text.charAt(at)) : -1;
      at += 1;
      if (digit < 0) return null;
      i += digit * weight;
      if (i > MAX * 64) return null;
      const t = threshold(k, bias);
      if (digit < t) break;
      weight *= BASE - t;
    }
    bias = adapt(i - before, out.length + 1, before === 0);
    n += Math.floor(i / (out.length + 1));
    i %= out.length + 1;
    if (n > MAX || (n >= 0xd800 && n <= 0xdfff)) return null;
    out.splice(i, 0, n);
    i += 1;
  }
  return String.fromCodePoint(...out);
}

// Letters, marks, digits and the hyphen. Everything that is invisible, changes the
// direction of text or looks like punctuation is out.
const LABEL = /^[\p{L}\p{M}\p{Nd}-]+$/u;

/** `host` as it is asked for: lower case, every label ASCII. Null when it is not a host
 * name: an empty or overlong label, or a character that no name has. */
export function asciiHost(host: string): string | null {
  const labels = host.normalize("NFKC").toLowerCase().replace(/[\u3002]/g, ".").split(".");
  const out: string[] = [];
  for (const label of labels) {
    if (!LABEL.test(label) || label.startsWith("-") || label.endsWith("-")) return null;
    // eslint-disable-next-line no-control-regex
    const ascii = /^[\x00-\x7f]*$/.test(label) ? label : "xn--" + encodeLabel(label);
    if (ascii.length > 63) return null;
    out.push(ascii);
  }
  const name = out.join(".");
  return name.length > 253 ? null : name;
}

/** `ascii` as people write it, or null when it has no other form or its other form is
 * not one that leads back to it. */
export function unicodeHost(ascii: string): string | null {
  if (!/(^|\.)xn--/.test(ascii)) return null;
  const labels = ascii.split(".").map((l) => (l.startsWith("xn--") ? decodeLabel(l.slice(4)) : l));
  if (labels.includes(null)) return null;
  const text = labels.join(".");
  return text !== ascii && asciiHost(text) === ascii ? text : null;
}
