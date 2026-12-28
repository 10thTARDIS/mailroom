// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import { isEncryptedOriginal, prefixedSubject, threadingOf } from "./replying";

describe("the subject of an answer", () => {
  it.each([
    ["Plans", "Re", "Re: Plans"],
    ["RE: Plans", "Re", "RE: Plans"],
    ["Re: Plans", "Fwd", "Fwd: Re: Plans"],
    ["fw: Plans", "Fwd", "fw: Plans"],
    ["", "Re", "Re: "],
    ["Regarding", "Re", "Re: Regarding"],
  ] as const)("%s with %s is %s", (subject, prefix, want) => {
    expect(prefixedSubject(subject, prefix)).toBe(want);
  });
});

describe("the thread of an answer", () => {
  it("continues the original's, and ends with the original", () => {
    expect(threadingOf({ messageId: ["b@x"], references: ["a@x"] })).toEqual({
      inReplyTo: ["b@x"],
      references: ["a@x", "b@x"],
    });
  });

  it("is empty without an original", () => {
    expect(threadingOf(null)).toEqual({ inReplyTo: [], references: [] });
  });

  it("is still the original's when that has no Message-ID", () => {
    expect(threadingOf({ messageId: [], references: ["a@x"] })).toEqual({ inReplyTo: [], references: ["a@x"] });
  });
});

describe("an encrypted original", () => {
  it("is one whether or not it was opened", () => {
    expect(isEncryptedOriginal(null)).toBe(false);
    expect(isEncryptedOriginal({})).toBe(false);
    expect(isEncryptedOriginal({ encrypted: true })).toBe(true);
    expect(isEncryptedOriginal({ decrypted: {} as never })).toBe(true);
  });
});
