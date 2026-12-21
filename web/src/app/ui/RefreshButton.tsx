// SPDX-License-Identifier: AGPL-3.0-only

// THE TOP BAR'S CHECK-FOR-MAIL BUTTON (#251). It used to fetch only what the
// server already had (sync.poll), which looked like checking for new mail and
// was not: the server checks the provider on its own schedule. Now it asks the
// server to check every account with its provider now (Account/syncNow), then
// polls, and polls once more a little later for what that check brought in.
// The server allows one such check a minute per account; a press inside that
// gap says when the next one is allowed instead of pretending.

import { useCallback, useEffect, useRef, useState } from "react";

import { t } from "../i18n";
import { useApp } from "../state";
import { formatDate } from "../format";

/** How long after asking before the follow-up poll: long enough for a pass to
 * bring in new mail, short enough to feel like an answer. Pushed changes arrive
 * before it anyway when the event stream is up. */
export const FOLLOW_UP_MS = 8_000;

type Status = { kind: "idle" } | { kind: "checking" } | { kind: "wait"; at: string } | { kind: "unavailable" };

export function RefreshButton() {
  const { client, sync, pushToast } = useApp();
  const [status, setStatus] = useState<Status>({ kind: "idle" });
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => () => {
    if (timer.current) clearTimeout(timer.current);
  }, []);

  const check = useCallback(async () => {
    if (status.kind === "checking") return;
    setStatus({ kind: "checking" });
    let next: Status = { kind: "idle" };
    try {
      const res = await client.accountSyncNow();
      if (res.started.length === 0) {
        const waits = Object.values(res.notBefore).sort();
        if (waits.length > 0) {
          const at = formatDate(new Date(waits[0]!), { hour: "numeric", minute: "2-digit" });
          next = { kind: "wait", at };
        }
      }
    } catch {
      // An older server, or a failure: still show what the server has.
      next = { kind: "unavailable" };
    }
    await sync.poll();
    if (next.kind !== "idle") {
      setStatus(next);
      // Said on screen, not only to a screen reader: a press that does
      // nothing visible reads as a broken button.
      pushToast({
        kind: "info",
        message: next.kind === "wait" ? t("refresh.wait", { time: next.at }) : t("refresh.unavailable"),
      });
      return;
    }
    timer.current = setTimeout(() => {
      void sync.poll().finally(() => setStatus({ kind: "idle" }));
    }, FOLLOW_UP_MS);
  }, [client, sync, status.kind]);

  const message =
    status.kind === "checking"
      ? t("refresh.checking")
      : status.kind === "wait"
        ? t("refresh.wait", { time: status.at })
        : status.kind === "unavailable"
          ? t("refresh.unavailable")
          : "";

  return (
    <>
      <button
        type="button"
        className="icon-button"
        aria-label={t("action.refresh")}
        title={message || t("action.refresh")}
        aria-busy={status.kind === "checking"}
        onClick={() => void check()}
      >
        ⟳
      </button>
      <span className="visually-hidden" role="status">
        {message}
      </span>
    </>
  );
}
