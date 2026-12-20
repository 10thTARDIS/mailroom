// SPDX-License-Identifier: AGPL-3.0-only

// The receipts that came back to a message the user sent, under its header.
// See ./receipts.ts for the rule about verified and unverified.

import type { JSX } from "react";

import type { Email } from "@mailroom/client-core/jmap";
import { t } from "../../i18n";
import { receiptLine } from "./receipts";

export function ReceiptsLine({ email }: { email: Email }): JSX.Element | null {
  const list = email.receipts ?? [];
  if (list.length === 0) return null;
  return (
    <ul className="receipts-line" aria-label={t("receipt.sentRegion")}>
      {list.map((r, i) => (
        <li key={`${r.recipient}-${r.reportedAt}-${i}`} className={r.verified ? "receipt" : "receipt receipt-unverified"}>
          {receiptLine(r)}
        </li>
      ))}
    </ul>
  );
}
