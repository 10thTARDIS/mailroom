// SPDX-License-Identifier: AGPL-3.0-only

// Which body a message is shown as is decided in client-core, for the web app and the
// phone app alike. What needs a browser is here.

import { htmlToRender, type BodySource } from "@mailroom/client-core/mail";

export {
  chooseBody,
  escapeHtml,
  hasHtmlPart,
  htmlBodyTruncated,
  htmlToRender,
  plainAsHtml,
  plainBody,
  type BodyChoice,
} from "@mailroom/client-core/mail";

/** The words of a message, for telling its language. Never shown. */
export function wordsOf(src: BodySource): string {
  const html = htmlToRender(src);
  if (html === "") return (src.textBody ?? []).map((p) => (p.partId ? (src.bodyValues?.[p.partId]?.value ?? "") : "")).join("\n");
  // An inert document: nothing in it runs or loads.
  const doc = new DOMParser().parseFromString(html, "text/html");
  doc.querySelectorAll("style, script, title").forEach((el) => el.remove());
  return doc.body.textContent ?? "";
}
