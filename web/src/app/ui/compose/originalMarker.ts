// SPDX-License-Identifier: AGPL-3.0-only

// THE ORIGINAL A REPLY OR FORWARD CARRIES (ADR-051 section 8, #456).
//
// The server builds the outgoing body: the user's HTML, then a wrapper
// `<div data-mailroom-original="reply|forward">` holding the attribution and the
// original. The editor holds only the user's part, so a resumed draft is split at
// that wrapper. The marker is written only by the server (the outbound sanitizer
// drops every data-* attribute from the user's own HTML) and the reader keeps it
// on a div, so the body the API returns for a draft still has it, in exactly this
// serialization.

const MARKER = '<div data-mailroom-original="';

/** The user's part of a draft's HTML, and whether an original followed it. A draft
 * with no marker comes back whole. */
export function splitDraftHtml(html: string): { user: string; hasOriginal: boolean } {
  const i = html.indexOf(MARKER);
  return i < 0 ? { user: html, hasOriginal: false } : { user: html.slice(0, i), hasOriginal: true };
}
