// SPDX-License-Identifier: AGPL-3.0-only

// THE READ-RECEIPT PROMPT (RFC 8098): "<sender> asked for a read receipt", with
// Send and Don't send.
//
// A receipt is a tracking signal, like a remote image, so this component is built
// around one rule: NOTHING IS SENT UNTIL A BUTTON IS PRESSED. Rendering it, and
// opening the message it sits on, call nothing. There is no "always" setting; the
// only settings are Never (this renders nothing) and Ask each time.
//
// Both buttons end the question for good: Send makes MDN/send build and submit
// the receipt, and Don't send writes the same `$mdnsent` keyword without sending
// anything, so the message never asks again on any client. The prompt is an
// ordinary block above the body, not a modal: reading goes on beside it.
//
// Sender-authored text (the name) is shown as text, bidi-stripped.

import { useState } from "react";
import type { JSX } from "react";

import type { Email } from "@mailroom/client-core/jmap";
import { stripBidiControls } from "@mailroom/client-core/mail";
import { receiptPolicyOf } from "../../receiptPolicy";
import { useApp, useMailState } from "../../state";
import { t } from "../../i18n";

/** Whether the keyword list says a receipt was already answered (case-insensitive). */
export function receiptAnswered(email: Email): boolean {
  return Object.keys(email.keywords ?? {}).some((k) => k.toLowerCase() === "$mdnsent");
}

export function ReceiptPrompt({ email }: { email: Email }): JSX.Element | null {
  const { actions, pushToast } = useApp();
  const { deskPreferences } = useMailState();
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(false);

  const rr = email.receiptRequest;
  // NEVER (the default) draws nothing and, by never reaching a button, sends nothing.
  if (receiptPolicyOf(deskPreferences) !== "ask") return null;
  if (!rr || !rr.answerable || done || receiptAnswered(email)) return null;

  const from = email.from?.[0];
  const sender = stripBidiControls(from?.name || from?.email || rr.name || rr.address || "").trim();

  const answer = async (send: boolean): Promise<void> => {
    setBusy(true);
    const ok = await actions.answerReceiptRequest(email.threadId, email.id, send);
    setBusy(false);
    if (!ok) return;
    setDone(true);
    pushToast({ kind: "info", message: t(send ? "receipt.sent" : "receipt.declined") });
  };

  return (
    <section className="receipt-prompt" aria-label={t("receipt.region")}>
      <p className="receipt-asked">{t("receipt.asked", { sender })}</p>
      <p className="field-hint">{t("receipt.explain")}</p>
      <div className="receipt-actions">
        <button type="button" className="button" disabled={busy} onClick={() => void answer(true)}>
          {t("receipt.send")}
        </button>
        <button type="button" className="button button-quiet" disabled={busy} onClick={() => void answer(false)}>
          {t("receipt.dontSend")}
        </button>
      </div>
    </section>
  );
}
