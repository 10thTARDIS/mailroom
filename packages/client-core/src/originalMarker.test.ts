// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { splitDraftHtml } from "./originalMarker";

describe("resuming a draft that quotes an original", () => {
  it("keeps the user's part for the editor and leaves the original to the preview", () => {
    const html = '<p>My note</p><p>Thanks</p><div data-mailroom-original="reply"><p>On a day, Alice wrote:</p><blockquote><table><tr><td>x</td></tr></table></blockquote></div>';
    expect(splitDraftHtml(html)).toEqual({ user: "<p>My note</p><p>Thanks</p>", hasOriginal: true });
  });
  it("a draft with no original comes back whole", () => {
    expect(splitDraftHtml("<p>Just me</p>")).toEqual({ user: "<p>Just me</p>", hasOriginal: false });
  });
  it("an empty user part is empty, not the original", () => {
    expect(splitDraftHtml('<div data-mailroom-original="forward"><p>x</p></div>').user).toBe("");
  });
  it("a look-alike inside the user's own text is not a marker", () => {
    expect(splitDraftHtml("<p>&lt;div data-mailroom-original=&quot;reply&quot;&gt;</p>").hasOriginal).toBe(false);
  });
});
