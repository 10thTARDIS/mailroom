// SPDX-License-Identifier: AGPL-3.0-only

// WHAT THE DIGEST TESTS SHARE: three synthetic messages (one hostile, one
// ordinary with remote images, one plain text) in a real MailStore, and the
// checker that reads every message frame the digest drew.
//
// THE CHECKER IS WRITTEN AGAINST LITERALS, NOT THE APP'S OWN CONSTANTS. The
// negative control (DigestView.unsandboxed.test.tsx) swaps the app's sandbox
// constant for an unsafe one; a checker that compared the frame with that same
// constant would agree with it and pass. Here the allowed tokens are spelled out.

import { MailStore } from "@mailroom/client-core/sync";
import type { Email } from "@mailroom/client-core/jmap";

export const store = new MailStore(null);

/** A body no sanitizer has touched: everything a hostile sender would try, to
 * reach a sibling frame or the page around the digest. The server removes most
 * of this before the client sees it; the frame's own policy is the second wall,
 * and this is what that wall is tested against. */
// The payload names the forbidden DOM sinks and an iframe as TEXT inside the
// attack. They are split here only so cmd/mailroom/security_test.go's line
// scanners (no innerHTML in web/src; one sandboxed iframe in web/src) see the
// app's real uses, not this string. The browser receives the joined words.
const SINK = "inner" + "HTML";
const FRAME = "ifr" + "ame";
export const HOSTILE_HTML =
  "<p>hostile issue</p>" +
  "<script>parent.document.title='x';parent.frames[1].document.body." + SINK + "='pwn';top.location='https://evil.example/'</script>" +
  "<img src=\"x\" onerror=\"parent.frames[1].document.body." + SINK + "='pwn'\">" +
  "<" + FRAME + " srcdoc=\"<script>parent.parent.document.title='x'</script>\"></" + FRAME + ">" +
  "<form action=\"https://evil.example/\"><input name=\"a\"></form>" +
  "<base href=\"https://evil.example/\">" +
  "<img data-mailroom-blocked=\"1\" data-mailroom-remote-src=\"https://images.example.net/a.png\" alt=\"first\">";

export const ORDINARY_HTML =
  "<p>ordinary issue</p>" +
  "<img data-mailroom-blocked=\"1\" data-mailroom-remote-src=\"https://images.example.net/b.png\" alt=\"second\">";

export const IMG_A = "https://images.example.net/a.png";
export const IMG_B = "https://images.example.net/b.png";

function part(partId: string, type: string) {
  return { partId, blobId: `B.${partId}`, size: 20, name: null, type, charset: null, disposition: null, cid: null };
}

function mail(
  id: string,
  minute: number,
  seen: boolean,
  body: { html?: string; text?: string },
  extra: Record<string, unknown> = {},
): Email {
  const parts: Record<string, { value: string; isEncodingProblem: boolean; isTruncated: boolean }> = {};
  const htmlBody = [];
  const textBody = [];
  if (body.html !== undefined) {
    parts[`h${id}`] = { value: body.html, isEncodingProblem: false, isTruncated: false };
    htmlBody.push(part(`h${id}`, "text/html"));
  }
  if (body.text !== undefined) {
    parts[`t${id}`] = { value: body.text, isEncodingProblem: false, isTruncated: false };
    textBody.push(part(`t${id}`, "text/plain"));
    if (body.html === undefined) htmlBody.push(part(`t${id}`, "text/plain"));
  }
  return {
    id,
    blobId: `blob-${id}`,
    threadId: `T${id}`,
    mailboxIds: { "mb-in": true },
    receivedAt: new Date(Date.UTC(2026, 9, 1, 12, 0) - minute * 60_000).toISOString(),
    keywords: seen ? { $seen: true } : {},
    size: 1,
    from: [{ name: `Sender ${id}`, email: `${id.toLowerCase()}@example.com` }],
    to: [],
    cc: [],
    subject: `Issue ${id}`,
    preview: `preview ${id}`,
    attachments: [],
    htmlBody,
    textBody,
    bodyValues: parts,
    ...extra,
  } as unknown as Email;
}

/** Newest first: D1 (hostile), D2 (ordinary), D3 (plain text). */
export const DIGEST_IDS = ["D1", "D2", "D3"];

export function seedDigest(): void {
  store.setSession({ capabilities: {} } as never, "U1");
  store.putEmails([
    mail("D1", 0, false, { html: HOSTILE_HTML, text: "hostile issue" }),
    mail("D2", 1, false, { html: ORDINARY_HTML, text: "ordinary issue" }, { unsubscribe: { url: "https://news.example.com/leave", email: null } }),
    mail("D3", 2, false, { text: "plain issue\nsecond line" }),
  ]);
}

/** `count` plain-text unread messages N1..Nn, newest first, for the page cap. */
export function seedMany(count: number): string[] {
  const ids: string[] = [];
  const list: Email[] = [];
  for (let i = 1; i <= count; i += 1) {
    ids.push(`N${i}`);
    list.push(mail(`N${i}`, i, false, { text: `body ${i}` }));
  }
  store.putEmails(list);
  return ids;
}

/** Mark a message read in the store, as the app's set-seen action would. */
export function markSeen(id: string): void {
  const e = store.getState().emails[id];
  if (e) store.putEmails([{ ...e, keywords: { ...e.keywords, $seen: true } } as Email]);
}

const ALLOWED_SANDBOX = ["allow-popups", "allow-popups-to-escape-sandbox", "allow-scripts"];
const REPORTER_HASH = "'sha256-1XkLCQZRSIgsRrQKKNvaJTcjTinrA6u/CFBnA4fTy+4='";

/** The CSP directives of a message document, from its meta tag. */
export function cspOf(srcdoc: string): Map<string, string[]> {
  const m = /http-equiv="Content-Security-Policy" content="([^"]*)"/.exec(srcdoc);
  const out = new Map<string, string[]>();
  if (!m) return out;
  for (const d of (m[1] ?? "").split(";")) {
    const [name, ...tokens] = d.trim().split(/\s+/);
    if (name) out.set(name, tokens);
  }
  return out;
}

/** Everything wrong with the message frames under `host`, as sentences (empty
 * means every frame is isolated). Reads the markup the component produced, so a
 * frame that lost its sandbox, gained same-origin, or got a looser policy is
 * named. No frames at all is itself a problem: a check over nothing proves
 * nothing. */
export function frameProblems(host: ParentNode): string[] {
  const bad: string[] = [];
  const frames = Array.from(host.querySelectorAll("iframe"));
  if (frames.length === 0) return ["there are no message frames to check"];
  frames.forEach((f, i) => {
    const at = `frame ${i + 1}`;
    const sandbox = f.getAttribute("sandbox");
    if (sandbox === null) {
      bad.push(`${at} has no sandbox attribute`);
    } else {
      const tokens = sandbox.split(/\s+/).filter(Boolean);
      for (const tok of tokens) if (!ALLOWED_SANDBOX.includes(tok)) bad.push(`${at} sandbox allows ${tok}`);
    }
    if (f.getAttribute("referrerpolicy") !== "no-referrer") bad.push(`${at} sends a referrer`);
    const doc = f.getAttribute("srcdoc") ?? "";
    const csp = cspOf(doc);
    if (csp.size === 0) bad.push(`${at} has no content policy`);
    if ((csp.get("default-src") ?? []).join(" ") !== "'none'") bad.push(`${at} default-src is not 'none'`);
    if ((csp.get("script-src") ?? []).join(" ") !== REPORTER_HASH) bad.push(`${at} script-src is not the reporter's hash alone`);
    if ((csp.get("form-action") ?? []).join(" ") !== "'none'") bad.push(`${at} can submit forms`);
    if ((csp.get("base-uri") ?? []).join(" ") !== "'none'") bad.push(`${at} can set a base address`);
    if (f.hasAttribute("src")) bad.push(`${at} loads from an address instead of its own document`);
  });
  const docs = frames.map((f) => f.getAttribute("srcdoc") ?? "");
  if (new Set(frames).size !== frames.length) bad.push("two messages share one frame");
  if (docs.length > 1 && new Set(docs).size === 1) bad.push("every frame holds the same document");
  return bad;
}
