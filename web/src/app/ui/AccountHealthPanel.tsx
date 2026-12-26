// SPDX-License-Identifier: AGPL-3.0-only

// The account-health panel (mailroom#43, spec §12): a read-only, on-demand view
// of how each mail account's sync is doing. It surfaces five operational signals
// the server folds into Account/getHealth (urn:mailroom:accounts):
//
//   * sync status — "synced N ago", "never synced", or the last sync error, plus
//     a consecutive-failure count when an account is stuck;
//   * writeback — whether Mailroom is actually writing to this account right
//     now (ADR-028's ingest-only mode, #521) and how many changes have piled up
//     recorded-but-unsent because it is not;
//   * delivery failures — recent bounces the account's sends produced;
//   * stuck changes — writeback intents that dead-lettered, with their reasons;
//   * send quota — today's outbound spend against the provider's daily cap.
//
// A sixth, envelope-level (not per-account) signal is shown when the server has
// search installed: search staleness (spec §7's "search may be N minutes stale",
// mailroom#41) — how far behind the change log the user's ONE search index is.
// It is a single line under the account cards, since the index is per-user, not
// per-account, and is omitted entirely when the response has no
// searchStalenessSeconds (search not installed on this server).
//
// Account health is OPERATIONAL telemetry, not a synced object, so it is
// fetched rather than read from the mail store: a snapshot, refreshed when this
// is opened. Every string goes through t() (i18n), colors are theme tokens
// (light/dark), and no status is conveyed by color alone.
//
// IT IS CONTENT, NOT A DIALOG, SINCE #375. It used to be a ♥ button in the rail
// that opened a modal sheet; the rail's account switcher is now the one place
// the app talks about accounts, so this renders INSIDE it — under the list of
// accounts, where "which account, and how is it doing" is one question asked
// once instead of a list in one place and its health behind a button beside it.
// The fetch itself moved to ui/useAccounts.ts, which the switcher and the desk
// row share; this component is now only the rendering of it.

import { useEffect, useState } from "react";
import type { JSX } from "react";

import { formatLocale, t, tCount } from "../i18n";
import type { MessageKey } from "../i18n";
import type {
  AccountHealth,
  AccountImportFailure,
  ImportFailuresResponse,
  SearchByMeaningHealth,
  StuckChange,
  StuckChangesResponse,
} from "@mailroom/client-core/jmap";
import { useAccounts } from "./useAccounts";
import { SettingsLink } from "./settings/SettingsLink";
import "./accountHealth.css";
import { formatDate } from "../format";

type Severity = "ok" | "warn" | "error";

/** Worst-first severity for an account: a failing/erroring sync is an error; a
 * healthy sync with stuck changes or recent bounces is a warning; otherwise ok. */
function severityOf(h: AccountHealth): Severity {
  if (h.syncStatus.consecutiveFailures > 0 || h.syncStatus.lastError) return "error";
  if (h.deadLetters.count > 0 || h.deliveryFailures.count > 0 || (h.importFailures?.setAside ?? 0) > 0)
    return "warn";
  return "ok";
}

/** A localized "N units ago" for a non-negative age in seconds, via the platform
 * Intl formatter (a Web API, not a UI dependency). Clamps negatives to now. */
function formatAgo(seconds: number): string {
  const rtf = new Intl.RelativeTimeFormat(formatLocale(), { numeric: "auto" });
  const abs = Math.max(0, Math.floor(seconds));
  const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ["day", 86400],
    ["hour", 3600],
    ["minute", 60],
  ];
  for (const [unit, secs] of units) {
    if (abs >= secs) return rtf.format(-Math.floor(abs / secs), unit);
  }
  return rtf.format(-abs, "second");
}

/**
 * Signed in again, and no sync has succeeded since (#395): the grant became
 * active after the last successful sync. The first sync after a reconnect can
 * take minutes, and until it lands "Synced 3 days ago" is true but reads as if
 * the reconnect did nothing. A never-synced account is a new connection, not a
 * reconnect, so it is excluded.
 */
export function reconnectedAwaitingSync(h: AccountHealth): boolean {
  const changed = h.auth?.stateChangedAt;
  const last = h.syncStatus.lastSuccessAt;
  if (h.auth?.state !== "active" || !changed || !last) return false;
  return Date.parse(last) < Date.parse(changed);
}

function SyncStatus({ h }: { h: AccountHealth }): JSX.Element {
  const s = h.syncStatus;
  return (
    <div className="health-section">
      <p className="health-section-title">{t("health.sync")}</p>
      {s.lastError ? (
        <p className="banner banner-error" role="status">
          {t("health.syncError", { error: s.lastError })}
        </p>
      ) : reconnectedAwaitingSync(h) ? (
        <p className="health-line" role="status">
          {t("health.reconnectedChecking")}
        </p>
      ) : s.lagSeconds != null ? (
        <p className="health-line">{t("health.syncedAgo", { ago: formatAgo(s.lagSeconds) })}</p>
      ) : (
        <p className="health-line health-muted">{t("health.neverSynced")}</p>
      )}
      {s.consecutiveFailures > 0 ? (
        <p className="health-line health-muted">
          {t("health.consecutiveFailures", { count: s.consecutiveFailures })}
        </p>
      ) : null}
    </div>
  );
}

function DeliveryFailures({ h }: { h: AccountHealth }): JSX.Element {
  const df = h.deliveryFailures;
  return (
    <div className="health-section">
      <p className="health-section-title">{t("health.delivery")}</p>
      {df.count === 0 ? (
        <p className="health-line health-muted">{t("health.deliveryNone")}</p>
      ) : (
        <>
          <p className="health-line">{t("health.deliveryCount", { count: df.count })}</p>
          <ul className="health-reasons">
            {df.recent.map((f, i) => (
              <li key={`${f.recipient}-${i}`}>
                {f.recipient}
                {f.statusCode ? ` · ${f.statusCode}` : ""}
              </li>
            ))}
          </ul>
        </>
      )}
    </div>
  );
}

/** "10 weeks ago" for a stuck change: weeks, not months, because a change that
 * has been stuck for ten weeks should read as exactly that. */
function formatStuckAgo(seconds: number): string {
  const rtf = new Intl.RelativeTimeFormat(formatLocale(), { numeric: "auto" });
  const abs = Math.max(0, Math.floor(seconds));
  const units: [Intl.RelativeTimeFormatUnit, number][] = [
    ["week", 604800],
    ["day", 86400],
    ["hour", 3600],
    ["minute", 60],
  ];
  for (const [unit, secs] of units) {
    if (abs >= secs) return rtf.format(-Math.floor(abs / secs), unit);
  }
  return rtf.format(-abs, "second");
}

function opLabel(op: string): string {
  const key = `health.stuck.op.${op}` as MessageKey;
  const label = t(key);
  return label === key ? t("health.stuck.op.other") : label;
}

/** The one-line answer to a retry or dismiss, from the server's counts. */
function stuckSummary(res: StuckChangesResponse): string[] {
  const out: string[] = [];
  if (res.requeued > 0) out.push(tCount("health.stuck.summary.requeued", res.requeued));
  if (res.resolved > 0) out.push(tCount("health.stuck.summary.resolved", res.resolved));
  if (res.refused > 0) out.push(tCount("health.stuck.summary.refused", res.refused));
  if (res.dismissed > 0) out.push(tCount("health.stuck.summary.dismissed", res.dismissed));
  if (res.notFound > 0) out.push(t("health.stuck.summary.gone"));
  return out;
}

/** The writeback's refusal for two labels that differ only in capital letters
 * (internal/writeback/gmail_labels.go): the fix is renaming one of them. */
export function isLabelCaseConflict(item: StuckChange): boolean {
  return item.reason.includes("differs only in capitalisation");
}

function StuckItem({
  item,
  why,
  busy,
  onRetry,
  onDismiss,
}: {
  item: StuckChange;
  why: string | undefined;
  busy: boolean;
  onRetry: () => void;
  onDismiss: () => void;
}): JSX.Element {
  const when = Date.parse(item.failedAt);
  const ago = Number.isNaN(when) ? "" : formatStuckAgo((Date.now() - when) / 1000);
  const date = Number.isNaN(when)
    ? ""
    : formatDate(new Date(when), { year: "numeric", month: "short", day: "numeric" });
  const what = opLabel(item.op);
  return (
    <li className="health-stuck-item">
      <p className="health-line health-stuck-what">{what}</p>
      {item.reason ? <p className="health-line health-muted health-stuck-reason">{item.reason}</p> : null}
      {isLabelCaseConflict(item) ? (
        <p className="health-line">
          <SettingsLink to={{ page: "settings", section: "labels" }}>{t("health.stuck.renameLabel")}</SettingsLink>
        </p>
      ) : null}
      {ago ? <p className="health-line health-muted">{t("health.stuck.failed", { ago, date })}</p> : null}
      {why ? (
        <p className="health-line health-stuck-why" role="status">
          {t("health.stuck.refusedWhy", { reason: why })}
        </p>
      ) : null}
      <div className="health-stuck-actions">
        <button
          type="button"
          className="button button-quiet"
          disabled={busy}
          aria-label={t("health.stuck.retryLabel", { what })}
          onClick={onRetry}
        >
          {t("health.stuck.retry")}
        </button>
        <button
          type="button"
          className="button button-quiet"
          disabled={busy}
          aria-label={t("health.stuck.dismissLabel", { what })}
          onClick={onDismiss}
        >
          {t("health.stuck.dismiss")}
        </button>
      </div>
    </li>
  );
}

/**
 * The account's stuck changes (#216): each with when it failed and Retry /
 * Dismiss, and Retry all / Dismiss all for the account. Everything is on the
 * page: no disclosure, no "more". The server bounds the list it sends; when it
 * has cut it, the line says so and the two "all" buttons still cover every one.
 *
 * Both actions are answered per change: a refusal (the message is gone, a newer
 * change replaced it, writing back is switched off) stays in the list with its
 * reason beside it, so "nothing happened" never looks like "done".
 */
function DeadLetters({
  h,
  resolve,
}: {
  h: AccountHealth;
  resolve: (
    action: "retry" | "dismiss",
    ids: string[] | "all",
  ) => Promise<StuckChangesResponse>;
}): JSX.Element {
  const dl = h.deadLetters;
  const items = dl.items ?? [];
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [summary, setSummary] = useState<string[]>([]);
  const [why, setWhy] = useState<Record<string, string>>({});

  async function run(action: "retry" | "dismiss", ids: string[] | "all"): Promise<void> {
    setBusy(true);
    setError(null);
    try {
      const res = await resolve(action, ids);
      setSummary(stuckSummary(res));
      const reasons: Record<string, string> = {};
      for (const r of res.results) if (r.outcome === "refused" && r.reason) reasons[r.id] = r.reason;
      setWhy(reasons);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="health-section">
      <p className="health-section-title">{t("health.deadLetters")}</p>
      {dl.count === 0 ? (
        <p className="health-line health-muted">{t("health.deadLettersNone")}</p>
      ) : (
        <>
          <p className="health-line">{t("health.deadLettersCount", { count: dl.count })}</p>
          {items.length > 0 ? (
            <>
              <ul className="health-stuck-list">
                {items.map((it) => (
                  <StuckItem
                    key={it.id}
                    item={it}
                    why={why[it.id]}
                    busy={busy}
                    onRetry={() => void run("retry", [it.id])}
                    onDismiss={() => void run("dismiss", [it.id])}
                  />
                ))}
              </ul>
              {items.length < dl.count ? (
                <p className="health-line health-muted">
                  {t("health.stuck.bounded", { shown: items.length, count: dl.count })}
                </p>
              ) : null}
              <p className="health-line health-muted">{t("health.stuck.explain")}</p>
              <div className="health-stuck-actions">
                <button type="button" className="button" disabled={busy} onClick={() => void run("retry", "all")}>
                  {t("health.stuck.retryAll")}
                </button>
                <button
                  type="button"
                  className="button button-quiet"
                  disabled={busy}
                  onClick={() => void run("dismiss", "all")}
                >
                  {t("health.stuck.dismissAll")}
                </button>
              </div>
            </>
          ) : (
            // A server that predates Retry and Dismiss sends only the reasons.
            <ul className="health-reasons">
              {dl.reasons.map((r, i) => (
                <li key={`${r}-${i}`}>{r}</li>
              ))}
            </ul>
          )}
        </>
      )}
      {busy ? (
        <p className="health-line health-muted" role="status">
          {t("health.stuck.working")}
        </p>
      ) : null}
      {summary.map((s) => (
        <p key={s} className="health-line" role="status">
          {s}
        </p>
      ))}
      {error ? (
        <p className="banner banner-error" role="alert">
          {t("health.stuck.failedCall", { error })}
        </p>
      ) : null}
    </div>
  );
}

function ImportFailureItem({
  item,
  busy,
  onRetry,
  onDismiss,
}: {
  item: AccountImportFailure;
  busy: boolean;
  onRetry: () => void;
  onDismiss: () => void;
}): JSX.Element {
  const when = Date.parse(item.lastFailedAt);
  const ago = Number.isNaN(when) ? "" : formatStuckAgo((Date.now() - when) / 1000);
  const date = Number.isNaN(when)
    ? ""
    : formatDate(new Date(when), { year: "numeric", month: "short", day: "numeric" });
  const retrying = item.state === "retrying";
  const what = retrying
    ? t("health.importFailures.itemRetrying", { mailbox: item.mailbox })
    : t("health.importFailures.item", { mailbox: item.mailbox });
  return (
    <li className="health-stuck-item">
      <p className="health-line health-stuck-what">{what}</p>
      {item.error ? <p className="health-line health-muted health-stuck-reason">{item.error}</p> : null}
      {ago ? (
        <p className="health-line health-muted">
          {t("health.importFailures.failed", { ago, date, attempts: item.attempts })}
        </p>
      ) : null}
      <div className="health-stuck-actions">
        {retrying ? null : (
          <button
            type="button"
            className="button button-quiet"
            disabled={busy}
            aria-label={t("health.importFailures.retryLabel", { what })}
            onClick={onRetry}
          >
            {t("health.stuck.retry")}
          </button>
        )}
        <button
          type="button"
          className="button button-quiet"
          disabled={busy}
          aria-label={t("health.importFailures.dismissLabel", { what })}
          onClick={onDismiss}
        >
          {t("health.stuck.dismiss")}
        </button>
      </div>
    </li>
  );
}

/**
 * Messages sync could not import (#228). Each was stepped over so the rest of
 * its mailbox imported; sync retries it on its own and sets it aside after the
 * third failure. Set-aside messages need a person: Retry (after an update, say)
 * or Dismiss. Everything is on the page, like stuck changes.
 */
function ImportFailures({
  h,
  resolve,
}: {
  h: AccountHealth;
  resolve: (action: "retry" | "dismiss", ids: string[] | "all") => Promise<ImportFailuresResponse>;
}): JSX.Element | null {
  const f = h.importFailures;
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [summary, setSummary] = useState<string | null>(null);
  if (!f) return null; // a server before v1.108

  async function run(action: "retry" | "dismiss", ids: string[] | "all"): Promise<void> {
    setBusy(true);
    setError(null);
    try {
      const res = await resolve(action, ids);
      setSummary(
        res.changed > 0
          ? tCount(`health.importFailures.summary.${action}`, res.changed)
          : t("health.importFailures.summary.none"),
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  const total = f.setAside + f.retrying;
  return (
    <div className="health-section">
      <p className="health-section-title">{t("health.importFailures")}</p>
      {total === 0 ? (
        <p className="health-line health-muted">{t("health.importFailuresNone")}</p>
      ) : (
        <>
          {f.setAside > 0 ? (
            <p className="health-line">{tCount("health.importFailures.setAside", f.setAside)}</p>
          ) : null}
          {f.retrying > 0 ? (
            <p className="health-line">{tCount("health.importFailures.retrying", f.retrying)}</p>
          ) : null}
          <ul className="health-stuck-list">
            {f.items.map((it) => (
              <ImportFailureItem
                key={it.id}
                item={it}
                busy={busy}
                onRetry={() => void run("retry", [it.id])}
                onDismiss={() => void run("dismiss", [it.id])}
              />
            ))}
          </ul>
          {f.items.length < total ? (
            <p className="health-line health-muted">
              {t("health.importFailures.bounded", { shown: f.items.length, count: total })}
            </p>
          ) : null}
          <p className="health-line health-muted">{t("health.importFailures.explain")}</p>
          <div className="health-stuck-actions">
            {f.setAside > 0 ? (
              <button type="button" className="button" disabled={busy} onClick={() => void run("retry", "all")}>
                {t("health.stuck.retryAll")}
              </button>
            ) : null}
            <button
              type="button"
              className="button button-quiet"
              disabled={busy}
              onClick={() => void run("dismiss", "all")}
            >
              {t("health.stuck.dismissAll")}
            </button>
          </div>
        </>
      )}
      {busy ? (
        <p className="health-line health-muted" role="status">
          {t("health.stuck.working")}
        </p>
      ) : null}
      {summary ? (
        <p className="health-line" role="status">
          {summary}
        </p>
      ) : null}
      {error ? (
        <p className="banner banner-error" role="alert">
          {t("health.stuck.failedCall", { error })}
        </p>
      ) : null}
    </div>
  );
}

/**
 * Ingest-only mode (ADR-028, #521): whether Mailroom is actually writing to
 * this account right now, read from `h.writeback.enabled` — the EFFECTIVE
 * value, already ANDed with any instance-level switch (ADR-028 §2), rather
 * than the account's own column.
 *
 * Always rendered, on or off, like every other section here: "writing
 * normally" is itself the fact a settings toggle nobody opened would leave
 * unstated, and the whole reason this mode ships with a persistent banner is
 * that a state left to speak for itself by its absence is how ADR-028's
 * silent divergence gets manufactured again.
 */
function WritebackStatus({ h }: { h: AccountHealth }): JSX.Element {
  const w = h.writeback;
  return (
    <div className="health-section">
      <p className="health-section-title">{t("health.writeback")}</p>
      {w.enabled ? (
        <p className="health-line health-muted">{t("health.writeback.on")}</p>
      ) : (
        <>
          <p className="health-line">{t("health.writeback.off")}</p>
          <p className="health-line health-muted">{t("health.writeback.flagsProvisional")}</p>
          <p className="health-line health-muted">{t("health.writeback.localDurable")}</p>
          <p className="health-line">{tCount("health.writeback.suppressed", w.suppressedIntents)}</p>
        </>
      )}
    </div>
  );
}

function SendQuota({ h }: { h: AccountHealth }): JSX.Element {
  const q = h.sendQuota;
  const label = t("health.sendQuotaMeter", { sent: q.sent, limit: q.limit });
  return (
    <div className="health-section">
      <p className="health-section-title">{t("health.sendQuota")}</p>
      <p className="health-line">{label}</p>
      {q.limit > 0 ? (
        <progress
          className={`health-meter${q.sent >= q.limit ? " health-meter-full" : ""}`}
          max={q.limit}
          value={Math.min(q.sent, q.limit)}
          aria-label={label}
        />
      ) : null}
    </div>
  );
}

/** The one per-user "search may be N minutes stale" line (spec §7, mailroom#41).
 * `staleness` is undefined when the server has no search backend installed
 * (Account/getHealth omits the field), in which case this renders nothing —
 * there is no index to report on. Below a minute reads as "up to date" rather
 * than "stale for 0 minutes", which would read as a problem that isn't one. */
function SearchStaleness({ staleness }: { staleness: number | undefined }): JSX.Element | null {
  if (staleness == null) return null;
  return staleness < 60 ? (
    <p className="health-line health-muted">{t("health.searchUpToDate")}</p>
  ) : (
    <p className="health-line health-muted">
      {t("health.searchStale", { minutes: Math.ceil(staleness / 60) })}
    </p>
  );
}

/** How far search by meaning is, while it can't be used yet. Nothing once it can: then
 * it is a part of search like any other. */
export function MeaningProgress({ health }: { health: SearchByMeaningHealth | undefined }): JSX.Element | null {
  if (!health || health.ready) return null;
  return (
    <p className="health-line health-muted">
      {health.messages > 0
        ? t("health.meaningPreparing", {
            // Mail can arrive meanwhile, and "105 of 100" would look broken.
            prepared: Math.min(health.prepared, health.messages),
            messages: health.messages,
          })
        : t("health.meaningPreparingStart")}
    </p>
  );
}

/**
 * The backlog of changes queued while sync is paused (ADR-028 A10): they keep
 * queueing and are all applied on resume, so the user sees how many before
 * turning sync back on. Rendered only when paused AND there is something
 * waiting; while sync is on a live queue drains in moments and a flickering
 * number is noise. Plain text, so it does not depend on color.
 */
export function PendingChanges({
  paused,
  count,
}: {
  paused: boolean;
  count: number;
}): JSX.Element | null {
  if (!paused || count <= 0) return null;
  return <p className="health-line">{tCount("health.pending", count)}</p>;
}

function HealthCard({
  h,
  paused,
  resolve,
  resolveImports,
}: {
  h: AccountHealth;
  paused: boolean;
  resolve: (
    action: "retry" | "dismiss",
    ids: string[] | "all",
  ) => Promise<StuckChangesResponse>;
  resolveImports: (action: "retry" | "dismiss", ids: string[] | "all") => Promise<ImportFailuresResponse>;
}): JSX.Element {
  const sev = severityOf(h);
  const sevLabel =
    sev === "error"
      ? t("health.statusError")
      : sev === "warn"
        ? t("health.statusWarn")
        : t("health.statusOk");
  return (
    <li className="health-card">
      <div className="health-card-head">
        <span className={`health-dot health-dot-${sev}`} aria-hidden="true" />
        <span className="health-name">{h.name}</span>
        <span className="health-muted">· {sevLabel}</span>
      </div>
      <SyncStatus h={h} />
      <PendingChanges paused={paused} count={h.pendingIntentCount ?? 0} />
      <WritebackStatus h={h} />
      <DeliveryFailures h={h} />
      <DeadLetters h={h} resolve={resolve} />
      <ImportFailures h={h} resolve={resolveImports} />
      <SendQuota h={h} />
    </li>
  );
}

/**
 * The health of every account, as the switcher shows it.
 *
 * Refreshed each time it is MOUNTED — i.e. each time the switcher is opened —
 * because it is a snapshot of a moment and a stale one is exactly the sort of
 * reassurance that is worse than none. It never renders "nothing": the loading,
 * failed and empty cases each say which of the three they are, since "no
 * accounts have problems" and "we could not ask" must not look alike.
 */
export function AccountHealthContent({ refresh = true }: { refresh?: boolean } = {}): JSX.Element {
  const {
    accounts,
    healthCards,
    loading,
    error,
    loaded,
    searchStalenessSeconds,
    searchByMeaning,
    reload,
    resolveStuck,
    resolveImportFailures,
  } = useAccounts();

  // Mount-only: opening the switcher is the gesture that asks for a fresh
  // snapshot, and re-running on every change of the snapshot itself would be a
  // request per response.
  useEffect(() => {
    // Settings shows the same cards beside the account list, which has just been
    // read from the same snapshot: it asks for no second request (`refresh={false}`).
    if (refresh) void reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // EVERY card the server returned, not one per switcher entry: the switcher
  // derives its list from Identities, and an account with no identity yet is
  // exactly the one whose health is worth reading.
  const cards = healthCards;

  if (loading && !loaded) {
    return (
      <p className="health-line health-muted" role="status">
        {t("health.loading")}
      </p>
    );
  }
  if (error) {
    return (
      <p className="banner banner-error" role="alert">
        {t("health.error", { error })}
      </p>
    );
  }
  if (cards.length === 0) {
    return <p className="health-line health-muted">{t("health.empty")}</p>;
  }
  return (
    <>
      <ul className="health-list">
        {cards.map((h) => (
          <HealthCard
            key={h.id}
            h={h}
            paused={accounts.find((a) => a.id === h.id)?.status === "paused"}
            resolve={(action, ids) => resolveStuck(action, h.id, ids)}
            resolveImports={(action, ids) => resolveImportFailures(action, h.id, ids)}
          />
        ))}
      </ul>
      <SearchStaleness staleness={searchStalenessSeconds} />
      <MeaningProgress health={searchByMeaning} />
    </>
  );
}
