// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { imageRoom, INLINED_IMAGE_CHARS, rewriteCidImages } from "./inlineImages";
import { inlineProxiedImages } from "./remoteImages";

// One image, named many times: it is fetched once, and every name would become a copy of it.
const big = "data:image/png;base64," + "A".repeat(1024 * 1024);
const fit = Math.floor(INLINED_IMAGE_CHARS / big.length);
const copies = (html: string): number => html.split(big).length - 1;

describe("the image data of one document", () => {
  it("has a limit for attached images", () => {
    const html = '<img alt="logo" src="cid:one">'.repeat(200);
    const out = rewriteCidImages(html, new Map([["one", big]]));
    expect(copies(out)).toBe(fit);
    expect(out.length).toBeLessThan(INLINED_IMAGE_CHARS + html.length);
    // The rest keeps its words, and no reference that is not an image.
    expect(out.match(/alt="logo"/g)).toHaveLength(200);
    expect(out).not.toContain("cid:");
  });

  it("has a limit for images from other servers", () => {
    const path = `/jmap/proxy/${"0".repeat(26)}/${"1".repeat(26)}/${"a".repeat(32)}`;
    const html = `<img data-mailroom-remote-src="${path}"><td data-mailroom-remote-background="${path}">`.repeat(100);
    const out = inlineProxiedImages(html, new Map([[path, big]]));
    expect(copies(out)).toBe(fit);
    expect(out).not.toContain("proxy");
  });

  it("leaves an ordinary message alone", () => {
    const html = '<img src="cid:one"><img src="cid:two"><img src="cid:one">';
    const images = new Map([["one", "data:image/png;base64,AA"], ["two", "data:image/gif;base64,BB"]]);
    expect(rewriteCidImages(html, images).match(/data:/g)).toHaveLength(3);
  });

  it("still takes a small image after one that did not fit", () => {
    const fits = imageRoom(10);
    expect(["12345678", "12345678", "12", "1"].map(fits)).toEqual([true, false, true, false]);
  });
});
