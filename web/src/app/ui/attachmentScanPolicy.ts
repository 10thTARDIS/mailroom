// SPDX-License-Identifier: AGPL-3.0-only

// What the WITHHELD-attachment chip needs to decide (#396/#412), split out of
// the JSX for the same reason attachmentPreviewPolicy.ts is: this repo's web
// tests are all pure-function tests (no React Testing Library / jsdom is
// installed — see attachmentPreviewPolicy.test.ts's own note), so the
// load-bearing decisions have to live somewhere a test can reach them without a
// renderer. AttachmentList in ThreadPane.tsx just prints whatever this returns.

import type { MessageKey } from "../i18n";

export { isWithheld, scanStateFor } from "@mailroom/client-core/mail";

/**
 * The i18n key for WHY a withheld part was withheld.
 *
 * Only `"flagged"` and `"unknown"` ever reach `quarantined` in practice —
 * `attachscan.Blocked` admits no other status — but an unrecognised value
 * still gets a true, generic sentence rather than nothing, so a future scan
 * state does not ship a withheld chip with no explanation on it at all.
 *
 * The two real cases are deliberately DIFFERENT sentences, not one generic
 * "withheld" message: "flagged" is a verdict and "unknown" is the scanner
 * failing to reach one, and conflating them would tell a user the scanner
 * caught something it never actually looked at.
 */
export function withheldReasonKey(state: string | undefined): MessageKey {
  switch (state) {
    case "flagged":
      return "attachment.withheldReason.flagged";
    case "unknown":
      return "attachment.withheldReason.unknown";
    default:
      return "attachment.withheldReason.generic";
  }
}
