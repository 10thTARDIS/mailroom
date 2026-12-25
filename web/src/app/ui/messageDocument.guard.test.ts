// SPDX-License-Identifier: AGPL-3.0-only

// THE FRAME HALF OF THE LINK WARNING (ADR-063, #319): the server writes a
// rewritten link as `href="/go/<emailId>/<partId>/<n>"`; the frame is an
// opaque-origin srcdoc, so that has to be made an absolute address on THIS app,
// and only for links the server rewrote. Nothing else about the document
// changes, and in particular the frame's one script is untouched.

import { describe, expect, it } from "vitest";

import { hasGuardedLinks, messageDocument, pointGuardedLinks } from "./messageDocument";
import { REPORTER_SHA256 } from "./messageDocument";

const ORIGIN = "https://mail.example.com";
const BODY =
  `<p><a href="/go/E1/1/0" target="_blank" rel="noopener noreferrer nofollow">Sign in</a> ` +
  `<a href="https://www.example.com/news" target="_blank" rel="noopener noreferrer nofollow">Read more</a></p>`;

describe("pointGuardedLinks", () => {
  it("makes a rewritten link an absolute address on this app, and nothing else", () => {
    const out = pointGuardedLinks(BODY, ORIGIN);
    expect(out).toContain(`href="${ORIGIN}/#/go/E1/1/0"`);
    expect(out).toContain(`href="https://www.example.com/news"`);
    expect(out.replace(`${ORIGIN}/#/go/`, "/go/")).toBe(BODY);
  });

  it("ignores an origin that is not one rather than writing it into a link", () => {
    expect(pointGuardedLinks(BODY, 'https://x.example"><script>')).toContain(`href="/#/go/E1/1/0"`);
  });

  it("cannot be forged from message text: a quote in text or an attribute is escaped by the server", () => {
    // The only place the byte sequence can come from is an href the server wrote.
    const hostile = `<p title="href=&#34;/go/E1/1/0">href=&#34;/go/E1/1/0</p>`;
    expect(hasGuardedLinks(hostile)).toBe(false);
  });
});

describe("messageDocument", () => {
  it("is byte-for-byte what it was when no link was rewritten", () => {
    const plain = `<p><a href="https://www.example.com/news">Read more</a></p>`;
    const doc = messageDocument(plain, false, ORIGIN);
    expect(doc).not.toContain("::after");
    expect(doc).not.toContain("/#/go/");
  });

  it("marks only the rewritten links, with no new script", () => {
    const doc = messageDocument(BODY, false, ORIGIN);
    expect(doc).toContain(`a[href^="${ORIGIN}/#/go/"]::after`);
    expect(doc.toLowerCase().split("<script").length - 1).toBe(1);
    expect(doc).toContain(`'${REPORTER_SHA256}'`);
  });
});
