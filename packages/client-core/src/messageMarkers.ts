// SPDX-License-Identifier: AGPL-3.0-only

// What the server wrote into a message body, read back: what it blocked, and which links it
// points at the warning page. Every marker is an attribute the server wrote itself, and a
// sender cannot write one: every `"` in text and in a value is escaped.

/** The marker the SERVER puts on an element whose remote src it stripped
 * (internal/api/sanitize.go). Its presence in a body is the ONLY thing that
 * makes the "Show remote content" banner appear — so the banner is a fact about
 * the message, not a guess. */
const BLOCKED_MARKER = "data-mailroom-blocked";

/** Reports whether the server blocked remote content in this body. */
export function hasBlockedRemoteContent(html: string): boolean {
  return html.includes(BLOCKED_MARKER);
}

/** The names the server parks a TRACKING PIXEL's URL under (#55 increment 2).
 *
 * ⚠ THE POINT IS THAT restoreRemoteContent (the web app's messageDocument.ts) DOES NOT MENTION THEM. A beacon
 * is parked under a name this module never restores, so suppressing it is not a
 * decision made here and cannot be got wrong here — there is no branch to
 * mis-write and no state to be in. The server decides what IS a beacon; this
 * file only counts them, to say so.
 *
 * They must never be prefixed by a restorable name, or the replacement above
 * would match and resurrect them; internal/api's TestRemoteContentContract
 * asserts that in the same commit these strings live in. */
const PIXEL_MARKERS = [
  'data-mailroom-pixel-src="',
  'data-mailroom-pixel-srcset="',
] as const;

/** How many tracking pixels the server withheld from this body.
 *
 * Counted so the reading pane can SAY it happened. #202 added a line explaining
 * why images loaded from a remembered decision, on the grounds that "a pane that
 * silently behaves differently for one sender than another erodes trust in the
 * default" — withholding part of what the user allowed is the same situation,
 * and on a real mailbox it applies to every message from an allowed
 * sender rather than to a rare one.
 *
 * It also explains an otherwise puzzling outcome: a "show remote content" click
 * on a message whose ONLY remote content was a beacon correctly loads nothing. */
export function blockedPixelCount(html: string): number {
  let n = 0;
  for (const marker of PIXEL_MARKERS) {
    let from = 0;
    for (;;) {
      const i = html.indexOf(marker, from);
      if (i < 0) break;
      n += 1;
      from = i + marker.length;
    }
  }
  return n;
}

/** What the server writes as the href of a link it judged worth a warning
 * (ADR-063): the index route `/go/<emailId>/<partId>/<n>`, in an attribute the
 * server itself quoted with `"`. */
export const GUARDED_HREF = 'href="/go/';

/** Whether the server rewrote any link in this body to the warning page. The
 * same kind of fact as hasBlockedRemoteContent: it is the SERVER'S marker, and it
 * can only occur as an attribute name+value the server wrote (every `"` in text
 * and in an attribute value is escaped), so the note it drives is true. */
export function hasGuardedLinks(html: string): boolean {
  return html.includes(GUARDED_HREF);
}
