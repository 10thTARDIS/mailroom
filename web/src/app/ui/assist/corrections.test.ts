// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

import { describe, expect, it } from "vitest";

import { afterMaking, corrections, ownText, withCorrection } from "./corrections";

/** Every change, made one after the other in this order. */
function makeAll(body: string, rich: boolean, better: string, last = false): string {
  let list = corrections(ownText(body, rich, []), better)!;
  while (list.length > 0) {
    const c = last ? list[list.length - 1]! : list[0]!;
    body = withCorrection(body, rich, c);
    list = afterMaking(list, c);
  }
  return body;
}
const pairs = (a: string, b: string): string[] => corrections(a, b)!.map((c) => `${c.was}|${c.now}`);

describe("what is sent to be corrected", () => {
  it("is only what the person wrote: no quote, and nothing from the signature on", () => {
    expect(ownText("Hello Ann\n\n> SECRET quote\n>> older\nIt are fine.\n", false, [])).toBe("Hello Ann\n\nIt are fine.");
    expect(ownText("Fine.\n\nSam\n555 0100\nOn Monday Ann wrote:\n> SECRET", false, ["Sam\n555 0100"])).toBe("Fine.");
    expect(ownText("Sam said Sam is in.\nSam\n", false, ["Sam"])).toBe("Sam said Sam is in.");
    expect(ownText("Sam said Sam is in.", false, ["Sam"])).toBe("Sam said Sam is in.");
    expect(ownText("Fine.\n-- \nSam\n555 0100", false, [])).toBe("Fine.");
    const html = "<p>It are <b>fine</b>.</p><ul><li>one</li><li>two</li></ul><p>Sam<br>555 0100</p><p>Ann wrote:</p><blockquote><p>SECRET</p></blockquote>";
    expect(ownText(html, true, ["<p>Other</p>", "<p>Sam<br>555 0100</p>"])).toBe("It are fine.\none\ntwo");
    expect(ownText("<p>Fine.</p><blockquote><p>SECRET <b>x</b></p></blockquote><p>And you?</p>", true, [])).toBe("Fine.\nAnd you?");
  });
});

describe("changes", () => {
  it("are single words with the words around them, not whole sentences", () => {
    const [c, ...rest] = corrections("I think that it are fine for all of us.", "I think that it is fine for all of us.")!;
    expect(rest).toEqual([]);
    expect(c).toEqual({ at: 16, was: "are", now: "is", before: "I think that it ", after: " fine for all of" });
  });
  it("covers a missing word, one too many, punctuation, and two words in a row", () => {
    expect(pairs("We went the shop.", "We went to the shop.")).toEqual([" |to "].map(() => expect.stringContaining("to")));
    expect(pairs("We went to to the shop.", "We went to the shop.")).toHaveLength(1);
    expect(pairs("Hello Ann how are you", "Hello Ann, how are you?")).toEqual(["|,", "|?"]);
    expect(pairs("They was hapy here.", "They were happy here.")).toEqual(["was|were", "hapy|happy"]);
    expect(pairs("Same.", "Same.")).toEqual([]);
  });
  it("leaves line breaks and invisible changes alone", () => {
    expect(pairs("One.\n\nTwo  three.\n", "One.\nTwo three.")).toEqual([]);
    expect(pairs("One.\nTwo are.", "One.\n\nTwo is.")).toEqual(["are|is"]);
  });
  it("is not a correction when it is another text", () => {
    const long = (w: string): string => Array.from({ length: 900 }, (_, i) => `${w}${i}`).join(" ");
    expect(corrections(long("a"), long("b"))).toBeNull();
  });
});

describe("making one", () => {
  it("changes the letters and nothing around them, in any order", () => {
    const html = '<p>It are <b>vry</b> fine. <a href="https://example.com/are">are</a></p><blockquote>It are quoted.</blockquote><p>We <i>go</i>es <img src="cid:are"> home.</p>';
    const want = '<p>It is <b>very</b> fine. <a href="https://example.com/are">are</a></p><blockquote>It are quoted.</blockquote><p>We <i>go</i> <img src="cid:are"> home.</p>';
    const better = "It is very fine. are\nWe go  home.";
    for (const last of [false, true]) expect(makeAll(html, true, better, last)).toBe(want);
  });
  it("keeps what the text says as text", () => {
    expect(makeAll("<p>a tag</p>", true, "a <b>tag</b>")).toBe("<p>a &lt;b&gt;tag&lt;/b&gt;</p>");
  });
  it("writes the draft back as it was, whatever is in it", () => {
    const html =
      '<p>It are &lt;p xmlns="http://www.w3.org/1999/xhtml"/&gt; &amp; a /&gt; b<br>next</p><p><br></p><p title="a &quot;b&quot; / &lt;c&gt;" style="color: red">x</p><table><tbody><tr><td></td></tr></tbody></table>';
    const own = ownText(html, true, []);
    expect(makeAll(html, true, own.replace("are", "is"))).toBe(html.replace("are", "is"));
  });
  it("works in plain text, around the quote", () => {
    for (const last of [false, true])
      expect(makeAll("It are fine.\n> It are quoted.\n\nThey was here.", false, "It is fine.\n\nThey were here.", last)).toBe("It is fine.\n> It are quoted.\n\nThey were here.");
  });
  it("arrives at the corrected text for any mix of changes", () => {
    const words = ["a", "bb", "ccc", "it", "is", ",", "."];
    let seed = 7;
    const rnd = (n: number): number => (seed = (seed * 1103515245 + 12345) & 0x7fffffff) % n;
    for (let i = 0; i < 300; i++) {
      const make = (): string => Array.from({ length: 1 + rnd(9) }, () => words[rnd(words.length)]).join(" ");
      const [from, to] = [make(), make()];
      const html = `<p>${from.split(" ").map((w, n) => (n % 3 === 1 ? `<b>${w}</b>` : w)).join(" ")}</p>`;
      const squeeze = (s: string): string => s.replace(/\s+/g, " ").trim();
      for (const last of [false, true]) {
        expect(squeeze(makeAll(from, false, to, last)), `${from} -> ${to}`).toBe(squeeze(to));
        expect(squeeze(ownText(makeAll(html, true, to, last), true, [])), `${html} -> ${to}`).toBe(squeeze(to));
      }
    }
    // 300 texts take a few seconds, and a busy machine needs longer than the usual limit.
  }, 30_000);
});
