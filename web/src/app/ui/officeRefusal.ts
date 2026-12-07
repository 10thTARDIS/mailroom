// SPDX-License-Identifier: AGPL-3.0-only

// The sentence for a refused Office/ODF preview (ADR-058).
//
// The server sends a reason CODE and its own English sentence. This keeps a
// per-code wording of the client's own (so it can be translated and tested), and
// falls back to the server's sentence for a code it has never heard of, then to a
// generic one. The server's sentence is plain text and is only ever rendered as a
// text node.

import { t } from "../i18n";
import type { MessageKey } from "../i18n";

const CODES = [
  "tooLarge",
  "tooManyEntries",
  "tooDeep",
  "tooLong",
  "timeout",
  "macroEnabled",
  "legacyFormat",
  "encrypted",
  "typeMismatch",
  "malformed",
  "unsupported",
  "quarantined",
  "risky",
  "unavailable",
  "busy",
] as const;

export function officeRefusalText(reason: string, serverMessage: string): string {
  if ((CODES as readonly string[]).includes(reason)) {
    return t(`attachment.office.${reason}` as MessageKey);
  }
  return serverMessage.startsWith("Can't preview") ? serverMessage : t("attachment.noPreview");
}

export const OFFICE_REFUSAL_CODES: readonly string[] = CODES;
