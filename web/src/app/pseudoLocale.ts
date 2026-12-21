// SPDX-License-Identifier: AGPL-3.0-only

// The development locale. Every letter becomes an accented look-alike and the
// string is padded by about a third, so a hard-coded string (it stays plain), a
// clipped layout (the long text does not fit) and a broken encoding all show at a
// glance. `{params}` are left exactly as written, because the code fills them in.

const MAP: Record<string, string> = {
  a: "á", b: "ƀ", c: "ç", d: "ð", e: "é", f: "ƒ", g: "ĝ", h: "ĥ", i: "í", j: "ĵ", k: "ķ", l: "ĺ", m: "ɱ",
  n: "ñ", o: "ö", p: "þ", q: "ǫ", r: "ŕ", s: "š", t: "ţ", u: "ü", v: "ṽ", w: "ŵ", x: "ẋ", y: "ý", z: "ž",
  A: "Á", B: "Ɓ", C: "Ç", D: "Ð", E: "É", F: "Ƒ", G: "Ĝ", H: "Ĥ", I: "Í", J: "Ĵ", K: "Ķ", L: "Ĺ", M: "Ṁ",
  N: "Ñ", O: "Ö", P: "Þ", Q: "Ǫ", R: "Ŕ", S: "Š", T: "Ţ", U: "Ü", V: "Ṽ", W: "Ŵ", X: "Ẋ", Y: "Ý", Z: "Ž",
};

/**
 * True for text that went through the transform: it holds an accented letter, or no
 * letters at all (a number, punctuation). Plain English text fails, which is how a
 * string written directly in JSX is caught.
 */
export function isPseudo(text: string): boolean {
  if (!/[A-Za-z]/.test(text)) return true;
  return Object.values(MAP).some((c) => text.includes(c));
}

export function pseudoize(text: string): string {
  const out = text
    .split(/(\{\w+\})/)
    .map((part) => (/^\{\w+\}$/.test(part) ? part : [...part].map((c) => MAP[c] ?? c).join("")))
    .join("");
  const letters = (text.replace(/\{\w+\}/g, "").match(/[A-Za-z]/g) ?? []).length;
  if (letters === 0) return out;
  return `${out} ${"~".repeat(Math.max(2, Math.ceil(letters / 3)))}`;
}

export function pseudoCatalog(source: Record<string, string>): Record<string, string> {
  return Object.fromEntries(Object.entries(source).map(([k, v]) => [k, pseudoize(v)]));
}
