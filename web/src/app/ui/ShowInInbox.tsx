// SPDX-License-Identifier: AGPL-3.0-only

// "Show above the Inbox list" (ADR-069), beside "Show in the sidebar" wherever a search
// is saved or edited. Absent on a server that cannot do it. When the Inbox is full it
// is there, disabled, and says why.

import { useId } from "react";
import type { JSX } from "react";

import { inboxSearches } from "@mailroom/client-core/sync";
import { t } from "../i18n";
import { useApp, useMailState } from "../state";

export function ShowInInbox({
  checked,
  already = false,
  onChange,
}: {
  checked: boolean;
  /** The Inbox shows this search now, so there is a place for it. */
  already?: boolean;
  onChange: (show: boolean) => void;
}): JSX.Element | null {
  const { client } = useApp();
  const { savedSearches } = useMailState();
  const hint = useId();
  const max = client.maxInInbox();
  if (max === 0) return null;
  const full = !already && inboxSearches(savedSearches).length >= max;
  return (
    <>
      <label className="field field-inline">
        <input
          type="checkbox"
          checked={checked}
          disabled={full}
          aria-describedby={full ? hint : undefined}
          onChange={(e) => onChange(e.target.checked)}
        />
        <span className="field-label">{t("search.showInInbox")}</span>
      </label>
      {full ? (
        <span id={hint} className="field-hint">
          {t("search.showInInbox.full", { max })}
        </span>
      ) : null}
    </>
  );
}
