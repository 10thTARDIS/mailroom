// SPDX-License-Identifier: AGPL-3.0-only

// OFFLINE READING (ADR-059, #44) — one switch, what it keeps, and how much.
//
// A per-DEVICE setting (it lives in this browser's localStorage and never
// syncs: whether mail may rest on a particular computer is that computer's
// owner's decision, not the account's). Default ON. Turning it off clears the
// cache before the box looks unchecked.
//
// NOTHING IS HIDDEN (Settings' rule): the explanation, the exclusions and the
// order new mail is saved in are all printed, not behind a disclosure.
//
// THE ACCESSIBLE NAME IS THE VISIBLE TEXT (WCAG 2.5.3): the <label> wraps the
// input. The stored line is a status the user can ask for by reading it; it is
// not a live region, because it changes by itself as mail arrives and an
// announcement per message would be noise.

import { useEffect, useState, useSyncExternalStore } from "react";
import type { JSX } from "react";

import type { MirrorStats } from "@mailroom/client-core/host";
import type { OfflineMirror } from "@mailroom/client-core/host";
import { t, tCount } from "../../../i18n";
import { offlineMirror } from "../../../offline";
import { useApp } from "../../../state";
import { formatDecimal } from "../../../format";

/** "12 KB" / "3.4 MB", rounded the way a person would say it. */
export function offlineSize(bytes: number): string {
  if (bytes < 1024 * 1024) return t("settings.offline.size.kb", { n: Math.max(1, Math.round(bytes / 1024)) });
  return t("settings.offline.size.mb", { n: formatDecimal(bytes / (1024 * 1024), 1) });
}

/** The line under the switch, from the stats. Pure, for the test. */
export function storedLine(s: MirrorStats): string {
  if (!s.enabled) return t("settings.offline.stored.off");
  const total = s.opened + s.fresh;
  if (total === 0) return t("settings.offline.stored.none");
  return tCount("settings.offline.stored", total, {
    opened: s.opened,
    fresh: s.fresh,
    size: offlineSize(s.bytes),
  });
}

export function useOfflineEnabled(mirror: OfflineMirror): boolean {
  return useSyncExternalStore(mirror.subscribeEnabled, () => mirror.isEnabled(), () => true);
}

export function OfflineBody(): JSX.Element {
  const { store } = useApp();
  const mirror = offlineMirror(store);
  const enabled = useOfflineEnabled(mirror);
  const [stats, setStats] = useState<MirrorStats | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let live = true;
    const load = (): void => {
      void mirror.stats().then((s) => {
        if (live) setStats(s);
      });
    };
    load();
    const timer = setInterval(load, 5000);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, [mirror, enabled]);

  return (
    <fieldset className="menu-group">
      <legend>{t("settings.offline")}</legend>
      <label className="checkbox">
        <input
          type="checkbox"
          checked={enabled}
          disabled={busy}
          onChange={() => {
            setBusy(true);
            void mirror
              .setEnabled(!enabled)
              .finally(() => {
                setBusy(false);
                void mirror.stats().then(setStats);
              });
          }}
        />
        {t("settings.offline.toggle")}
      </label>
      <p className="field-hint">{t("settings.offline.explain")}</p>
      <p className="field-hint">{t("settings.offline.excluded")}</p>
      <p className="field-hint">{t("settings.offline.order")}</p>
      <p className="field-hint" data-testid="offline-stored">
        {stats === null ? "" : stats.available ? storedLine(stats) : t("settings.offline.unavailable")}
      </p>
    </fieldset>
  );
}
