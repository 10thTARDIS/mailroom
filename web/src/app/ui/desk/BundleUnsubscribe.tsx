// SPDX-License-Identifier: AGPL-3.0-only

// UNSUBSCRIBE FROM A BUNDLE MEMBER, THROUGH THE EXISTING AFFORDANCE (ADR-065
// section 1, #58).
//
// The unsubscribe details are read with a message's body, and a bundle's rows are
// list rows, so this reads the member's NEWEST message first, then shows the same
// panel the message view shows. That panel always asks, and says what an
// unsubscribe tells a sender, before it does anything; this dialog adds no way
// around it. It never acts on its own.

import { useEffect, useRef, useState } from "react";
import type { JSX } from "react";

import { effectiveEmail } from "@mailroom/client-core/sync";
import type { BundleGroup } from "@mailroom/client-core/mail";

import { t } from "../../i18n";
import { useApp, useMailState } from "../../state";
import { trapTab } from "../focusTrap";
import { UnsubscribePanel } from "../UnsubscribePanel";

export function BundleUnsubscribe({
  group,
  onClose,
}: {
  group: BundleGroup;
  onClose: () => void;
}): JSX.Element {
  const { sync } = useApp();
  const state = useMailState();
  const [loaded, setLoaded] = useState(false);
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const closeRef = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    closeRef.current?.focus();
    let live = true;
    void sync.loadEmails([group.newestId], { body: true }).then(() => {
      if (live) setLoaded(true);
    });
    return () => {
      live = false;
    };
  }, [sync, group.newestId]);

  const email = effectiveEmail(state, group.newestId);
  const offers = email?.unsubscribe && (email.unsubscribe.url !== "" || email.unsubscribe.email);

  return (
    <div
      className="modal-backdrop"
      onMouseDown={(ev) => {
        if (ev.target === ev.currentTarget) onClose();
      }}
      onKeyDown={(ev) => {
        if (ev.key === "Escape") {
          ev.stopPropagation();
          onClose();
          return;
        }
        trapTab(dialogRef.current, ev);
      }}
    >
      <div
        className="sheet desk-confirm"
        role="dialog"
        aria-modal="true"
        aria-label={t("bundle.unsubscribe.title", { name: group.name })}
        ref={dialogRef}
      >
        <header className="sheet-header">
          <h2>{t("bundle.unsubscribe.title", { name: group.name })}</h2>
        </header>
        <div className="sheet-body">
          {!loaded && !email ? (
            <p role="status">{t("bundle.loading")}</p>
          ) : offers && email ? (
            <UnsubscribePanel email={email} />
          ) : (
            <p>{t("bundle.unsubscribe.none")}</p>
          )}
          <div className="sheet-actions">
            <button type="button" className="button" onClick={onClose} ref={closeRef}>
              {t("action.close")}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
