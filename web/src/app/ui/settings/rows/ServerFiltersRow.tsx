// SPDX-License-Identifier: AGPL-3.0-only

// SERVER FILTERS (#29, ADR-057): the provider's own filters, per mail account,
// written to the provider as part of the one Sieve script the out-of-office
// reply shares. They run at delivery, so they keep working in any other mail
// program and while Mailroom is down.
//
// NOTHING HERE IS HIDDEN (Settings' rule): every filter is shown whole, as an
// editable card, with its conditions and actions open; the generated script is
// on screen under the editor, not behind a toggle. There is no control that
// deletes, rejects or forwards mail: the model does not have one.
//
// WHAT THE EDITOR PROMISES, AND WHAT IT CANNOT:
//
//   * Save sends the WHOLE ordered list for that account. The provider is
//     asked first; a refusal shows the server's sentence beside Save and the
//     editor keeps what was typed.
//   * While another filter script is active on the provider, the list is saved
//     in Mailroom but not put on the server, and the status line says so.
//   * A new Move ticks Stop as well, so a later filter that moves the same
//     message does not file a second copy. The person may untick it.

import { useCallback, useEffect, useId, useState } from "react";
import type { JSX } from "react";

import type { ServerFilters, ServerFiltersCapability } from "../../../../core/jmap/types";
import { t } from "../../../i18n";
import { useApp, useMailState } from "../../../state";
import {
  FIELDS,
  OPS,
  draftsFrom,
  isDirty,
  moveItem,
  newCondition,
  newFilter,
  problem,
  setMove,
  statusLine,
  toPatch,
} from "../serverFilters";
import type { ConditionDraft, FilterDraft } from "../serverFilters";

const DEFAULTS = { maxFilters: 100, maxConditions: 10, maxValueLen: 500, maxHeaderLen: 100, maxNameLen: 100 };

export interface ServerFiltersState {
  /** null until read, or when this server has no server-filters API. */
  list: ServerFilters[] | null;
  loaded: boolean;
}

export function useServerFilters(): ServerFiltersState {
  const { client } = useApp();
  const accountId = useMailState().accountId;
  const [list, setList] = useState<ServerFilters[] | null>(null);
  const [loaded, setLoaded] = useState(false);
  useEffect(() => {
    if (!accountId) return;
    let cancelled = false;
    void client.serverFiltersGet().then((l) => {
      if (cancelled) return;
      setList(l);
      setLoaded(true);
    });
    return () => {
      cancelled = true;
    };
  }, [client, accountId]);
  return { list, loaded };
}

/** The whole Server filters part: one block per mail account, then what the
 * filters do, said once. */
export function ServerFiltersBody(): JSX.Element {
  const sf = useServerFilters();
  const { client } = useApp();
  const cap: ServerFiltersCapability = client.serverFiltersCapability?.() ?? {};
  const bounds = {
    maxFilters: cap.maxFilters ?? DEFAULTS.maxFilters,
    maxConditions: cap.maxConditions ?? DEFAULTS.maxConditions,
    maxValueLen: cap.maxValueLen ?? DEFAULTS.maxValueLen,
    maxHeaderLen: cap.maxHeaderLen ?? DEFAULTS.maxHeaderLen,
    maxNameLen: cap.maxNameLen ?? DEFAULTS.maxNameLen,
  };
  if (!sf.loaded) return <p className="field-hint">{t("sf.loading")}</p>;
  if (sf.list === null) return <p className="field-hint">{t("sf.unavailable")}</p>;
  if (sf.list.length === 0) return <p className="field-hint">{t("sf.noAccounts")}</p>;
  return (
    <div className="sf-body">
      <p className="field-hint">{t("sf.intro")}</p>
      <p className="field-hint">{t("sf.safety")}</p>
      <div className="sf-accounts">
        {sf.list.map((o) => (
          <AccountFilters key={o.id} initial={o} bounds={bounds} />
        ))}
      </div>
      <section className="sf-semantics" aria-labelledby="sf-semantics-heading">
        <h5 id="sf-semantics-heading" className="sf-subheading">
          {t("sf.semantics.title")}
        </h5>
        <ul className="sf-notes">
          <li>{t("sf.semantics.reply")}</li>
          <li>{t("sf.semantics.order")}</li>
          <li>{t("sf.semantics.case")}</li>
          <li>{t("sf.semantics.twoMoves")}</li>
          <li>{t("sf.semantics.afterMove")}</li>
          <li>{t("sf.semantics.stopDefault")}</li>
          <li>{t("sf.semantics.mailroom")}</li>
        </ul>
      </section>
    </div>
  );
}

/** A value wrapped in quote marks. Filters match quotes as ordinary characters
 * (nothing typed ever becomes script syntax), so `"invoice"` only matches text
 * that contains the quote marks too. A user who quotes a phrase out of habit
 * gets a filter that never fires, which is worth a sentence under the field. */
export function isQuoted(v: string): boolean {
  const s = v.trim();
  if (s.length < 2) return false;
  const pairs: Array<[string, string]> = [['"', '"'], ["'", "'"], ["\u201C", "\u201D"], ["\u2018", "\u2019"]];
  return pairs.some(([a, b]) => s.startsWith(a) && s.endsWith(b));
}

type Bounds = typeof DEFAULTS;

function AccountFilters({ initial, bounds }: { initial: ServerFilters; bounds: Bounds }): JSX.Element {
  const { client } = useApp();
  const mailState = useMailState();
  const id = useId();
  const [obj, setObj] = useState(initial);
  const [drafts, setDrafts] = useState<FilterDraft[]>(() => draftsFrom(initial));
  const [busy, setBusy] = useState(false);
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState<string | null>(null);

  const folders = Object.values(mailState.mailboxes ?? {})
    .filter((m) => m.accountId === obj.id)
    .sort((a, b) => a.name.localeCompare(b.name));
  const folderIds = new Set(folders.map((f) => f.id));

  const edit = useCallback((next: (d: FilterDraft[]) => FilterDraft[]): void => {
    setDrafts(next);
    setSaved(null);
  }, []);
  const patchFilter = (i: number, f: (d: FilterDraft) => FilterDraft): void =>
    edit((all) => all.map((d, j) => (j === i ? f(d) : d)));
  const patchCondition = (i: number, c: number, f: (d: ConditionDraft) => ConditionDraft): void =>
    patchFilter(i, (d) => ({ ...d, conditions: d.conditions.map((x, k) => (k === c ? f(x) : x)) }));

  const save = (): void => {
    const why = problem(drafts, folderIds);
    if (why) {
      setError(why);
      return;
    }
    setBusy(true);
    setError(null);
    setSaved(null);
    void client
      .serverFiltersSet(obj.id, toPatch(drafts))
      .then((r) => {
        if (r.ok) {
          setObj(r.value);
          setDrafts(draftsFrom(r.value));
          setSaved(t(r.value.serverState === "not_on_server" ? "sf.saved.notOnServer" : "sf.saved"));
        } else {
          setError(r.error || t("sf.err.failed"));
        }
      })
      .catch(() => setError(t("sf.err.failed")))
      .finally(() => setBusy(false));
  };

  const check = (): void => {
    setChecking(true);
    void client
      .serverFiltersCheck(obj.id)
      .then((fresh) => {
        // The check writes nothing: only what the server holds is taken, never the draft.
        if (fresh) setObj(fresh);
        else setError(t("sf.err.checkFailed"));
      })
      .catch(() => setError(t("sf.err.checkFailed")))
      .finally(() => setChecking(false));
  };

  const headingId = `${id}-h`;
  const status = statusLine(obj);

  if (!obj.isSupported) {
    return (
      <section className="sf-account" aria-labelledby={headingId}>
        <h5 id={headingId} className="sf-subheading sf-account-title">
          {obj.accountName}
        </h5>
        <p className="field-hint">{status.text}</p>
      </section>
    );
  }

  const dirty = isDirty(drafts, obj);
  return (
    <section className="sf-account" aria-labelledby={headingId}>
      <h5 id={headingId} className="sf-subheading sf-account-title">
        {obj.accountName}
      </h5>
      <p className={status.warn ? "field-hint sf-status warn" : "field-hint sf-status"} role="status">
        {status.text}
      </p>
      {obj.legacyScriptKept && <p className="field-hint">{t("sf.legacyKept")}</p>}
      <div className="sf-toolbar">
        <button type="button" className="button" disabled={checking} onClick={check}>
          {checking ? t("sf.checking") : t("sf.check")}
        </button>
      </div>
      <p className="field-hint">
        {t("sf.limits", { filters: String(bounds.maxFilters), conditions: String(bounds.maxConditions) })}
      </p>

      {drafts.length === 0 && <p className="field-hint">{t("sf.empty")}</p>}
      <ol className="sf-list">
        {drafts.map((d, i) => {
          const fid = `${id}-f${d.key}`;
          const n = String(i + 1);
          const title = d.name.trim() ? t("sf.filterTitle", { n, name: d.name.trim() }) : t("sf.filterN", { n });
          return (
            <li key={d.key} className="sf-filter">
              <fieldset className="sf-card">
                <legend>{title}</legend>
                <div className="sf-head">
                  <label htmlFor={`${fid}-name`}>{t("sf.name")}</label>
                  <input
                    className="text-input"
                    id={`${fid}-name`}
                    type="text"
                    value={d.name}
                    maxLength={bounds.maxNameLen}
                    onChange={(e) => patchFilter(i, (x) => ({ ...x, name: e.target.value }))}
                  />
                  <label className="checkbox">
                    <input
                      type="checkbox"
                      checked={d.isEnabled}
                      onChange={(e) => patchFilter(i, (x) => ({ ...x, isEnabled: e.target.checked }))}
                    />
                    {t("sf.enabled")}
                  </label>
                </div>
                <div className="sf-match">
                  <label htmlFor={`${fid}-match`}>{t("sf.match")}</label>
                  <select
                    className="select"
                    id={`${fid}-match`}
                    value={d.match}
                    onChange={(e) => patchFilter(i, (x) => ({ ...x, match: e.target.value === "any" ? "any" : "all" }))}
                  >
                    <option value="all">{t("sf.match.all")}</option>
                    <option value="any">{t("sf.match.any")}</option>
                  </select>
                </div>
                <ul className="sf-conditions">
                  {d.conditions.map((c, k) => {
                    const cn = String(k + 1);
                    return (
                      <li key={c.key} className="sf-condition">
                        <select
                          className="select"
                          aria-label={t("sf.cond.field", { c: cn, n })}
                          value={c.field}
                          onChange={(e) =>
                            patchCondition(i, k, (x) => ({ ...x, field: e.target.value as ConditionDraft["field"] }))
                          }
                        >
                          {FIELDS.map((f) => (
                            <option key={f} value={f}>
                              {t(`sf.field.${f}`)}
                            </option>
                          ))}
                        </select>
                        {c.field === "header" && (
                          <input
                            className="text-input"
                            type="text"
                            aria-label={t("sf.cond.header", { c: cn, n })}
                            placeholder={t("sf.cond.headerPlaceholder")}
                            value={c.headerName}
                            maxLength={bounds.maxHeaderLen}
                            onChange={(e) => patchCondition(i, k, (x) => ({ ...x, headerName: e.target.value }))}
                          />
                        )}
                        <select
                          className="select"
                          aria-label={t("sf.cond.op", { c: cn, n })}
                          value={c.op}
                          onChange={(e) =>
                            patchCondition(i, k, (x) => ({ ...x, op: e.target.value as ConditionDraft["op"] }))
                          }
                        >
                          {OPS.map((o) => (
                            <option key={o} value={o}>
                              {t(`sf.op.${o}`)}
                            </option>
                          ))}
                        </select>
                        <input
                          className="text-input"
                          type="text"
                          aria-label={t("sf.cond.value", { c: cn, n })}
                          value={c.value}
                          maxLength={bounds.maxValueLen}
                          {...(isQuoted(c.value) ? { "aria-describedby": `sf-quoted-${i}-${k}` } : {})}
                          onChange={(e) => patchCondition(i, k, (x) => ({ ...x, value: e.target.value }))}
                        />
                        <button
                          type="button"
                          className="button button-quiet"
                          aria-label={t("sf.cond.remove", { c: cn, n })}
                          disabled={d.conditions.length <= 1}
                          onClick={() =>
                            patchFilter(i, (x) => ({ ...x, conditions: x.conditions.filter((_, j) => j !== k) }))
                          }
                        >
                          {t("sf.remove")}
                        </button>
                        {isQuoted(c.value) ? (
                          <p className="field-hint sf-quote-hint" id={`sf-quoted-${i}-${k}`}>
                            {t("sf.cond.quoted")}
                          </p>
                        ) : null}
                      </li>
                    );
                  })}
                </ul>
                <div className="sf-add-condition">
                  <button
                    type="button"
                    className="button"
                    aria-label={t("sf.addConditionTo", { n })}
                    disabled={d.conditions.length >= bounds.maxConditions}
                    onClick={() => patchFilter(i, (x) => ({ ...x, conditions: [...x.conditions, newCondition()] }))}
                  >
                    {t("sf.addCondition")}
                  </button>
                </div>
                <fieldset className="sf-actions">
                  <legend>{t("sf.actions")}</legend>
                  <div className="sf-move">
                    <label className="checkbox">
                      <input
                        type="checkbox"
                        checked={d.move}
                        onChange={(e) => patchFilter(i, (x) => setMove(x, e.target.checked))}
                      />
                      {t("sf.act.move")}
                    </label>
                    <select
                      className="select"
                      aria-label={t("sf.act.folder", { n })}
                      value={folderIds.has(d.mailboxId) ? d.mailboxId : ""}
                      disabled={!d.move}
                      onChange={(e) => patchFilter(i, (x) => ({ ...x, mailboxId: e.target.value }))}
                    >
                      <option value="">{t("sf.act.chooseFolder")}</option>
                      {folders.map((f) => (
                        <option key={f.id} value={f.id}>
                          {f.name}
                        </option>
                      ))}
                    </select>
                    {d.needsFolder && <span className="chip chip-warn sf-needs warn">{t("sf.needsFolder")}</span>}
                  </div>
                  <label className="checkbox">
                    <input
                      type="checkbox"
                      checked={d.markRead}
                      onChange={(e) => patchFilter(i, (x) => ({ ...x, markRead: e.target.checked }))}
                    />
                    {t("sf.act.markRead")}
                  </label>
                  <label className="checkbox">
                    <input
                      type="checkbox"
                      checked={d.flag}
                      onChange={(e) => patchFilter(i, (x) => ({ ...x, flag: e.target.checked }))}
                    />
                    {t("sf.act.flag")}
                  </label>
                  <label className="checkbox">
                    <input
                      type="checkbox"
                      checked={d.stop}
                      onChange={(e) => patchFilter(i, (x) => ({ ...x, stop: e.target.checked }))}
                    />
                    {t("sf.act.stop")}
                  </label>
                </fieldset>
                <div className="sf-order">
                  <button
                    type="button"
                    className="button button-quiet"
                    aria-label={t("sf.upN", { n })}
                    disabled={i === 0}
                    onClick={() => edit((all) => moveItem(all, i, i - 1))}
                  >
                    {t("sf.up")}
                  </button>
                  <button
                    type="button"
                    className="button button-quiet"
                    aria-label={t("sf.downN", { n })}
                    disabled={i === drafts.length - 1}
                    onClick={() => edit((all) => moveItem(all, i, i + 1))}
                  >
                    {t("sf.down")}
                  </button>
                  <button
                    type="button"
                    className="button button-quiet button-danger"
                    aria-label={t("sf.deleteN", { n })}
                    onClick={() => edit((all) => all.filter((_, j) => j !== i))}
                  >
                    {t("sf.delete")}
                  </button>
                </div>
              </fieldset>
            </li>
          );
        })}
      </ol>

      <div className="sf-toolbar">
        <button
          type="button"
          className="button"
          disabled={drafts.length >= bounds.maxFilters}
          onClick={() => edit((all) => [...all, newFilter()])}
        >
          {t("sf.addFilter")}
        </button>
        <button
          type="button"
          className="button button-primary"
          disabled={busy}
          aria-label={t("sf.saveFor", { name: obj.accountName })}
          onClick={save}
        >
          {busy ? t("sf.saving") : t("sf.save")}
        </button>
      </div>
      {dirty && !error && (
        <p className="sf-dirty" role="status">
          {t("sf.unsaved")}
        </p>
      )}
      {error && (
        <p className="field-hint sf-error warn" role="alert">
          {error}
        </p>
      )}
      {saved && !error && (
        <p className="field-hint" role="status">
          {saved}
        </p>
      )}

      <h5 className="sf-subheading">
        {t("sf.script.title")}
      </h5>
      <pre className="sf-script" role="region" tabIndex={0} data-scroll-x="intentional" aria-label={t("sf.script.label", { name: obj.accountName })}>
        {obj.script.trim() === "" ? t("sf.script.empty") : obj.script}
      </pre>
    </section>
  );
}
