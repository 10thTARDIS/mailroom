// SPDX-License-Identifier: AGPL-3.0-only

// What a sent message says about the receipts that came back (Email.receipts).
//
// THE RULE: only a VERIFIED receipt is stated as fact ("Read by X on ..."). An
// unverified one is somebody's claim, because anyone who knows a Message-ID can
// write a receipt, and is said as one: "Receipt claimed by X, not verified". It
// never says what the claim was.

import type { Receipt } from "@mailroom/client-core/jmap";
import { stripBidiControls } from "@mailroom/client-core/mail";
import { t } from "../../i18n";
import type { MessageKey } from "../../i18n";
import { formatDateTime } from "../../format";

const VERIFIED_KEYS: Record<Receipt["type"], MessageKey> = {
  displayed: "receipt.read",
  deleted: "receipt.deleted",
  dispatched: "receipt.dispatched",
  processed: "receipt.processed",
  denied: "receipt.denied",
  failed: "receipt.failed",
};

export function receiptLine(r: Receipt): string {
  const who = stripBidiControls(r.recipient);
  if (!r.verified) return t("receipt.unverified", { who });
  const d = new Date(r.reportedAt);
  const when = Number.isNaN(d.getTime()) ? "" : formatDateTime(d);
  return t(VERIFIED_KEYS[r.type] ?? "receipt.unverified", { who, when });
}
