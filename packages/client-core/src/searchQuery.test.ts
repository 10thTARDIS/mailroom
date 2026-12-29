// SPDX-License-Identifier: AGPL-3.0-only

// The query tokenizer the search box shares between suggestions and the options
// form (#724), and the live-search gate.

import { describe, expect, it } from "vitest";

import { aboutOf, isByMeaning, likeOf, likeQuery, liveQueryOf, operatorTerm, quoteValue, searchByMeaning, searchByWords, segments, tokenAtCaret } from "./searchQuery";

describe("segments", () => {
  it("takes the curly quotes phones type for quotes", () => {
    const got = segments("“end of year” label:„Client Work“ x");
    expect(got.map((s) => [s.raw, s.field, s.value, s.quoted])).toEqual([
      ["“end of year”", "", "end of year", true],
      ["label:„Client Work“", "label", "Client Work", true],
      ["x", "", "x", false],
    ]);
    expect(liveQueryOf("“end of")).toBeNull();
    expect(liveQueryOf("“end of year”")).toEqual({ query: "“end of year”", prefix: false });
    // Between straight quotes they are characters, so a name can have them.
    expect(segments(quoteValue("the “big” one"))[0]?.value).toBe("the “big” one");
  });

  it("splits where the server's tokenizer does", () => {
    const got = segments('from:alice "end of year" -spam (a OR b) -(c d) OR x https://example.com/y');
    expect(got.map((s) => [s.kind, s.raw])).toEqual([
      ["word", "from:alice"],
      ["word", '"end of year"'],
      ["word", "-spam"],
      ["group", "(a OR b)"],
      ["group", "-(c d)"],
      ["or", "OR"],
      ["word", "x"],
      ["word", "https://example.com/y"],
    ]);
  });

  it("reads operators case-insensitively and only for real operator names", () => {
    const [a, b, c] = segments('FROM:x nope:y "from":z');
    expect([a?.field, a?.value]).toEqual(["from", "x"]);
    expect(b?.field).toBe("");
    expect(c?.field).toBe("");
  });

  it("unquotes a quoted value and remembers that it was quoted", () => {
    const [s] = segments('subject:"end of year"');
    expect(s).toMatchObject({ field: "subject", value: "end of year", quoted: true });
  });

  it("is total: the segments tile the input, separated only by whitespace", () => {
    for (const q of ['(unclosed "quote', ") stray (", "--x", "-", "a\tb\nc", '""', "((()))", ' x "a b" (c d) ']) {
      let at = 0;
      for (const s of segments(q)) {
        expect(q.slice(at, s.start).trim()).toBe("");
        expect(q.slice(s.start, s.end)).toBe(s.raw);
        at = s.end;
      }
      expect(q.slice(at).trim()).toBe("");
    }
  });
});

describe("quoteValue / operatorTerm", () => {
  it("quotes only what the parser would split", () => {
    expect(quoteValue("alice@example.com")).toBe("alice@example.com");
    expect(quoteValue("Side Projects")).toBe('"Side Projects"');
    expect(quoteValue("Work (old)")).toBe('"Work (old)"');
    expect(operatorTerm("area", 'say "hi"')).toBe('area:"say hi"');
  });
});

describe("tokenAtCaret", () => {
  it("finds the token around the caret and its decoration", () => {
    expect(tokenAtCaret("a -(from:al b", 9)).toEqual({ start: 2, end: 11, lead: "-(", text: "from:al" });
    expect(tokenAtCaret("a b ", 4)).toEqual({ start: 4, end: 4, lead: "", text: "" });
  });
});

describe("liveQueryOf: what a pause in typing runs", () => {
  it("runs a finished or half-typed bare word, as a prefix while it is still being typed", () => {
    expect(liveQueryOf("from:alice invo")).toEqual({ query: "from:alice invo", prefix: true });
    // A trailing space says the word is finished: whole-word matching, typo tolerance on.
    expect(liveQueryOf("from:alice invoice ")).toEqual({ query: "from:alice invoice", prefix: false });
  });

  it("never prefixes an operator value, a phrase or an exclusion", () => {
    expect(liveQueryOf("from:alice")?.prefix).toBe(false);
    expect(liveQueryOf("invoice from:group:")).toBeNull();
    expect(liveQueryOf("invoice from:group:Fam")?.prefix).toBe(false);
    expect(liveQueryOf('"end of year"')?.prefix).toBe(false);
    expect(liveQueryOf("invoice -spa")?.prefix).toBe(false);
  });

  it("waits while a term is incomplete", () => {
    for (const raw of ["", "   ", "from:", "invoice from:", 'subject:"end of', "invoice -", "invoice ("]) {
      expect(liveQueryOf(raw)).toBeNull();
    }
  });
});

describe("search by meaning (ADR-067)", () => {
  it("puts the words in about: and keeps the operators", () => {
    for (const [words, meaning] of [
      ["money", 'about:"money"'],
      ["money I lent", 'about:"money I lent"'],
      ['from:bo "money I" lent* is:unread -tax -(a OR b)', 'about:"money I lent" from:bo is:unread -tax -(a OR b)'],
      ["https://x.example/a", 'about:"https://x.example/a"'],
    ] as const) {
      expect(searchByMeaning(words)).toBe(meaning);
      expect(aboutOf(meaning)).not.toBeNull();
      expect(aboutOf(words)).toBeNull();
    }
  });

  it("refuses what about: doesn't go with", () => {
    for (const q of ["", "is:unread", "a OR b", "(a b) c", "about:money", "about:money more", '""', "*"]) {
      expect(searchByMeaning(q), q).toBeNull();
    }
  });

  it("goes back to words that mean the same", () => {
    expect(searchByWords('about:"money I lent" from:bo')).toBe("money I lent from:bo");
    expect(searchByWords("ABOUT:money")).toBe("money");
    expect(searchByWords('about:"this OR -that from:x (y"')).toBe('this "OR" "-that" "from:x" "(y"');
    expect(searchByWords("no about here")).toBe("no about here");
    expect(searchByWords("-about:x")).toBe("-about:x");
  });

  it("waits while the quoted text is being typed", () => {
    expect(liveQueryOf("about:")).toBeNull();
    expect(liveQueryOf('about:"money I')).toBeNull();
    expect(liveQueryOf("about:mon")).toEqual({ query: "about:mon", prefix: false });
  });
});

describe("messages like another one (#629)", () => {
  it("writes and reads the query, and has no words to switch to", () => {
    const q = likeQuery("01J9ZK3V8N4T5W6X7Y8Z9A0B1C");
    expect(q).toBe("like:01J9ZK3V8N4T5W6X7Y8Z9A0B1C");
    expect(likeOf(`${q} from:alice`)).toBe("01J9ZK3V8N4T5W6X7Y8Z9A0B1C");
    expect(likeOf(`-${q}`)).toBeNull();
    expect(likeOf("like:")).toBeNull();
    expect(likeOf("something like that")).toBeNull();
    expect(isByMeaning(q)).toBe(true);
    expect(isByMeaning("invoice")).toBe(false);
    expect(searchByMeaning(`${q} invoice`)).toBeNull();
  });
});
