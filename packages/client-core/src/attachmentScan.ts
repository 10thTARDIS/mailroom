// SPDX-License-Identifier: AGPL-3.0-only

// Whether an attachment is withheld (#396/#412).

import type { AttachmentScan, AttachmentScanPart } from "./jmap/types";

/** The scan record for one part, or null when this message carries no
 * projected-parts scan at all (`attachmentScan` is null) or this partId is not
 * one of its projected parts. */
export function scanStateFor(
  scan: AttachmentScan | null | undefined,
  partId: string | null,
): AttachmentScanPart | null {
  if (!scan || !partId) return null;
  return scan.parts[partId] ?? null;
}

/**
 * Whether the download route will refuse this part right now.
 *
 * ⚠ MEMBERSHIP IN `quarantined`, NOT A CLIENT-SIDE RE-DERIVATION FROM
 * `state`/`released`. The server computes that list from the exact same
 * `attachscan.Blocked` rule the download gate itself calls
 * (internal/api/attachment_scan.go) — reimplementing "blocked" here from the
 * two fields would agree today and silently diverge the moment that rule
 * changes, which is exactly the kind of two-readings-of-one-decision bug
 * `quarantined` exists to prevent.
 */
export function isWithheld(scan: AttachmentScan | null | undefined, partId: string | null): boolean {
  if (!scan || !partId) return false;
  return scan.quarantined.includes(partId);
}
