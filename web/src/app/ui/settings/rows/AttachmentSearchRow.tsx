// SPDX-License-Identifier: AGPL-3.0-only

// SEARCH INSIDE ATTACHMENTS (ADR-058 §9, #21): the one switch, a plain sentence on
// what it does, what is never searched, and how far the first pass has got.
//
// The switch is a DeskPreferences field the SERVER reads (the extraction job and
// ingest both check it), so turning it off stops it for every device and also
// deletes the stored attachment text; turning it back on starts the pass again from
// the newest mail. Default ON.
//
// THE ACCESSIBLE NAME IS THE VISIBLE TEXT (WCAG 2.5.3, label in name): the <label>
// wraps the input, no aria-label.
//
// NOT SHOWN AT ALL against a server that does not send the field: a box drawn
// checked there would claim a feature that does not exist.
//
// NOTHING IS FOLDED AWAY (Settings' rule): the explanation, the exclusions and the
// progress are printed. The progress line is a status the user can ask for by
// reading it. It is not a live region: it changes by itself as the pass runs, and
// an announcement per minute would be noise. FAILURE IS SILENCE for the progress
// (a status line, never an error toast); a failed switch is a toast, because the
// user did something.

import { useEffect, useState } from "react";
import type { JSX } from "react";

import type { AttachmentSearchStatus } from "@mailroom/client-core/jmap";
import { t, tCount } from "../../../i18n";
import { useApp, useMailState } from "../../../state";
import { formatNumber } from "../../../format";

const num = (n: number): string => formatNumber(n);

/** "1,240 of 3,500 attachments searched so far", or the sentence for none yet. */
export function progressLine(s: AttachmentSearchStatus): string {
  if (s.total === 0) return t("settings.search.progress.none");
  return t("settings.search.progress", { done: num(s.searched), total: num(s.total) });
}

/** How many attachments could not be searched, in a sentence; "" when none. */
export function skippedLine(s: AttachmentSearchStatus): string {
  const n = s.refused + s.failed;
  return n > 0 ? tCount("settings.search.skipped", n, { count: num(n) }) : "";
}

/** "About 3 hours left." from minutes; "" when nothing is waiting. */
export function leftLine(minutes: number): string {
  if (minutes <= 0) return "";
  if (minutes < 90) return t("settings.search.left.minutes", { n: minutes });
  if (minutes < 60 * 48) return t("settings.search.left.hours", { n: Math.round(minutes / 60) });
  return t("settings.search.left.days", { n: Math.round(minutes / (60 * 24)) });
}

/** The state line of the row, from the setting alone (known as soon as DeskPreferences lands). */
export function searchStateKey(on: boolean | undefined): "settings.search.state.on" | "settings.search.state.off" | null {
  if (typeof on !== "boolean") return null;
  return on ? "settings.search.state.on" : "settings.search.state.off";
}

export function AttachmentSearchBody(): JSX.Element | null {
  const { actions } = useApp();
  const prefs = useMailState().deskPreferences;
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<AttachmentSearchStatus | null>(null);
  const enabled = prefs?.attachmentSearchEnabled;

  useEffect(() => {
    if (enabled !== true) {
      setStatus(null);
      return;
    }
    let live = true;
    const load = (): void => {
      void actions.attachmentSearchStatus().then((s) => {
        if (live) setStatus(s);
      });
    };
    load();
    // The pass moves a few messages a minute, so a slow poll is plenty.
    const timer = setInterval(load, 30_000);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, [actions, enabled]);

  if (prefs === null || typeof enabled !== "boolean") return null;

  return (
    <fieldset className="menu-group">
      <legend>{t("settings.panel.search")}</legend>
      <label className="checkbox">
        <input
          type="checkbox"
          checked={enabled}
          disabled={busy}
          onChange={() => {
            setBusy(true);
            // Written from the server's answer, not optimistically:
            // updateDeskPreferences re-reads the record, and the box follows it.
            void actions
              .updateDeskPreferences({ attachmentSearchEnabled: !enabled }, t("settings.search.failed"))
              .finally(() => setBusy(false));
          }}
        />
        {t("settings.search.toggle")}
      </label>
      <p className="field-hint">{t("settings.search.explain")}</p>
      <p className="field-hint">{t("settings.search.never")}</p>
      {enabled ? (
        <>
          <p className="field-hint" data-testid="attachment-search-progress">
            {status === null ? "" : progressLine(status)}
          </p>
          {status !== null && skippedLine(status) !== "" ? (
            <p className="field-hint" data-testid="attachment-search-skipped">
              {skippedLine(status)}
            </p>
          ) : null}
          {status !== null && leftLine(status.estimatedMinutes) !== "" ? (
            <p className="field-hint" data-testid="attachment-search-left">
              {leftLine(status.estimatedMinutes)}
            </p>
          ) : null}
        </>
      ) : (
        <p className="field-hint" data-testid="attachment-search-off">
          {t("settings.search.off")}
        </p>
      )}
    </fieldset>
  );
}
