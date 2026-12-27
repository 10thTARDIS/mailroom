// SPDX-License-Identifier: AGPL-3.0-only

// What a reply or a forward starts with, beside its recipients (recipients.ts) and
// its sending address (sendingAddress.ts).

import type { Email } from "./jmap/types";

/** `Fwd: x` or `Re: x`, added only when it is not already there. */
export function prefixedSubject(subject: string, prefix: "Re" | "Fwd"): string {
  const re = prefix === "Re" ? /^re:/i : /^fwd?:/i;
  return re.test(subject) ? subject : `${prefix}: ${subject}`;
}

/** Whether a reply's or forward's original is an encrypted message, in any state.
 * ADR-037: its plaintext is never stored, so the server is not asked to quote it
 * (ADR-051 section 8 item 8). */
export function isEncryptedOriginal(parent: Pick<Email, "encrypted" | "decrypted"> | null): boolean {
  if (!parent) return false;
  return parent.encrypted === true || (parent.decrypted !== undefined && parent.decrypted !== null);
}

/** The threading fields of an answer to `parent` (RFC 5322 section 3.6.4): a parent
 * without a Message-ID still hands on the conversation it is in. */
export function threadingOf(parent: Pick<Email, "messageId" | "references"> | null): {
  inReplyTo: string[];
  references: string[];
} {
  const own = parent?.messageId ?? [];
  return { inReplyTo: own, references: [...(parent?.references ?? []), ...own].filter(Boolean) };
}
