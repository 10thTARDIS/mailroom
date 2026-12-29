// SPDX-License-Identifier: AGPL-3.0-only

// A KEY'S WEBHOOKS (#373, ADR-076): what each one is told, whether it runs, its last
// requests, and the controls. A webhook runs once its receiver accepted a test.
//
// The signing secret is shown once, in a dialog that only its own button closes, like a new
// key's token. The address can hold a password, so the list shows its host and only the
// edit dialog shows all of it.

import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { JSX } from "react";

import type { ApiKey, Id, SetError, Webhook, WebhookAttempt, WebhookSettings } from "@mailroom/client-core/jmap";
import { keyDateLong } from "@mailroom/client-core/mail";
import { t } from "../../../i18n";
import { clockText } from "../../desk/format";
import { KeyConfirmDialog, KeyDialog } from "../keys/KeyDialog";
import type { WebhooksApi } from "./api";
import { CopyButton } from "./SetupGuide";
import {
  changedSettings,
  eventAllowed,
  eventLabel,
  formProblem,
  offeredEvents,
  resultText,
  stateWords,
  webhookRefusalText,
} from "./webhookModel";
import type { WebhookForm } from "./webhookModel";

type Reading = { kind: "asking" } | { kind: "unavailable" } | { kind: "loaded"; list: Webhook[]; attempts: ReadonlyMap<Id, WebhookAttempt[] | null> };

type Open =
  | { kind: "form"; webhook: Webhook | null }
  | { kind: "secret"; name: string; secret: string; isNew: boolean }
  | { kind: "newSecret" | "delete"; webhook: Webhook }
  | null;

function when(iso: string): string {
  return `${keyDateLong(iso)} ${clockText(iso)}`;
}

export function Webhooks({ keyItem, api }: { keyItem: ApiKey; api: WebhooksApi }): JSX.Element {
  const [reading, setReading] = useState<Reading>({ kind: "asking" });
  const [generation, setGeneration] = useState(0);
  const [open, setOpen] = useState<Open>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState("");
  const cap = api.capability();
  const reload = useCallback(() => setGeneration((g) => g + 1), []);
  const canRead = keyItem.scopes.includes("mail:read");
  const suspended = keyItem.suspendedAt !== null;

  useEffect(() => {
    let canceled = false;
    void (async () => {
      const all = await api.list();
      if (all === null) {
        if (!canceled) setReading({ kind: "unavailable" });
        return;
      }
      const list = all.filter((w) => w.apiKeyId === keyItem.id);
      const attempts = await Promise.all(list.map((w) => api.attempts(w.id)));
      if (!canceled) setReading({ kind: "loaded", list, attempts: new Map(list.map((w, i) => [w.id, attempts[i] ?? null])) });
    })();
    return () => {
      canceled = true;
    };
    // `suspended`: a suspended key pauses its webhooks.
  }, [api, keyItem.id, suspended, generation]);

  const start = (o: Open): void => {
    setError(null);
    setDone("");
    setOpen(o);
  };

  /** Runs one change. On success `then` says what comes next. */
  const run = async <R extends { ok: true } | { ok: false; error: SetError }>(
    op: () => Promise<R>,
    then: (r: Extract<R, { ok: true }>) => void,
    refusal: (e: SetError) => string = (e) => webhookRefusalText(e, cap),
  ): Promise<void> => {
    setBusy(true);
    setError(null);
    setDone("");
    const r = await op();
    setBusy(false);
    if (!r.ok) {
      setError(refusal(r.error));
      return;
    }
    setOpen(null);
    then(r as Extract<R, { ok: true }>);
    reload();
  };

  const save = (w: Webhook | null, settings: WebhookSettings): Promise<void> =>
    w === null
      ? run(
          () => api.create({ ...settings, apiKeyId: keyItem.id }),
          (r) => setOpen({ kind: "secret", name: r.webhook.name, secret: r.secret, isNew: true }),
        )
      : run(
          () => api.update(w.id, settings),
          () => setDone(settings.url === undefined ? t("webhooks.saved") : t("webhooks.savedNewAddress")),
        );

  const test = (w: Webhook): Promise<void> =>
    run(
      () => api.test(w.id),
      (r) => {
        const result = resultText(r.attempt);
        if (!r.attempt.accepted) setError(t("webhooks.test.failed", { name: w.name, result }));
        else setDone(w.state === "new" && r.state === "on" ? t("webhooks.test.started", { name: w.name }) : t("webhooks.test.accepted", { name: w.name }));
      },
      (e) => (e.type === "forbidden" ? t("webhooks.error.tests") : webhookRefusalText(e, cap)),
    );

  const inDialog = open !== null && open.kind !== "secret";
  return (
    <>
      <h4>{t("webhooks.heading")}</h4>
      <p className="field-hint">{t("webhooks.intro")}</p>
      <p className="setting-done" role="status">
        {busy && !inDialog ? t("webhooks.busy") : done}
      </p>
      {error && !inDialog ? (
        <p className="field-error" role="alert">
          {error}
        </p>
      ) : null}
      {reading.kind === "asking" ? <p className="field-hint">{t("webhooks.asking")}</p> : null}
      {reading.kind === "unavailable" ? <p className="field-hint">{t("webhooks.unavailable")}</p> : null}
      {reading.kind === "loaded" && reading.list.length > 0 ? (
        <ul className="own-key-list webhook-list">
          {reading.list.map((w) => (
            <Item
              key={w.id}
              w={w}
              attempts={reading.attempts.get(w.id) ?? null}
              busy={busy}
              onTest={() => void test(w)}
              onSwitch={() =>
                void run(
                  () => api.update(w.id, { enabled: w.state === "off" }),
                  () => setDone(w.state === "off" ? t("webhooks.turnedOn", { name: w.name }) : t("webhooks.turnedOff", { name: w.name })),
                )
              }
              onEdit={() => start({ kind: "form", webhook: w })}
              onNewSecret={() => start({ kind: "newSecret", webhook: w })}
              onDelete={() => start({ kind: "delete", webhook: w })}
            />
          ))}
        </ul>
      ) : null}
      {canRead ? (
        <div className="own-key-actions">
          <button type="button" className="button" disabled={busy || reading.kind !== "loaded"} onClick={() => start({ kind: "form", webhook: null })}>
            {t("webhooks.add")}
          </button>
        </div>
      ) : (
        <p className="field-hint">{t("webhooks.cannotRead")}</p>
      )}

      {open?.kind === "form" ? (
        <FormDialog
          webhook={open.webhook}
          keyItem={keyItem}
          events={offeredEvents(cap)}
          busy={busy}
          error={error}
          onSave={(s) => void save(open.webhook, s)}
          onClose={() => setOpen(null)}
        />
      ) : null}
      {open?.kind === "secret" ? <SecretDialog {...open} onDone={() => setOpen(null)} /> : null}
      {open?.kind === "newSecret" ? (
        <KeyConfirmDialog
          title={t("webhooks.newSecret.title", { name: open.webhook.name })}
          paragraphs={[t("webhooks.newSecret.what")]}
          confirmLabel={t("webhooks.newSecret.submit")}
          busyLabel={t("webhooks.busy")}
          busy={busy}
          error={error}
          onConfirm={() => {
            const name = open.webhook.name;
            void run(
              () => api.update(open.webhook.id, { newSecret: true }),
              (r) => {
                if (r.secret !== null) setOpen({ kind: "secret", name, secret: r.secret, isNew: false });
              },
            );
          }}
          onClose={() => setOpen(null)}
        />
      ) : null}
      {open?.kind === "delete" ? (
        <KeyConfirmDialog
          title={t("webhooks.delete.title", { name: open.webhook.name })}
          paragraphs={[t("webhooks.delete.what")]}
          confirmLabel={t("webhooks.delete.submit")}
          busyLabel={t("webhooks.busy")}
          busy={busy}
          error={error}
          onConfirm={() => {
            const name = open.webhook.name;
            void run(
              () => api.remove(open.webhook.id),
              () => setDone(t("webhooks.deleted", { name })),
            );
          }}
          onClose={() => setOpen(null)}
        />
      ) : null}
    </>
  );
}

function Item({
  w,
  attempts,
  busy,
  onTest,
  onSwitch,
  onEdit,
  onNewSecret,
  onDelete,
}: {
  w: Webhook;
  attempts: readonly WebhookAttempt[] | null;
  busy: boolean;
  onTest: () => void;
  onSwitch: () => void;
  onEdit: () => void;
  onNewSecret: () => void;
  onDelete: () => void;
}): JSX.Element {
  const headingId = useId();
  const attemptsId = useId();
  const state = stateWords(w);
  const act = (label: string, onClick: () => void, className = "button button-quiet"): JSX.Element => (
    <button type="button" className={className} disabled={busy} aria-describedby={headingId} onClick={onClick}>
      {label}
    </button>
  );
  return (
    <li className="own-key webhook">
      <p className="own-key-heading" id={headingId}>
        {w.name}
      </p>
      <p className="own-key-facts">
        <span className={state.warn ? "is-warn" : undefined}>{state.text}</span>
      </p>
      <p className="own-key-facts">
        <span>{t("webhooks.sendsTo", { host: w.host })}</span>
        {" · "}
        <span>{w.events.map(eventLabel).join(", ")}</span>
        {" · "}
        <span>{w.includeDetails ? t("webhooks.details.on") : t("webhooks.details.off")}</span>
      </p>
      <div className="own-key-actions">
        {act(t("webhooks.test"), onTest)}
        {w.state === "new" ? null : act(w.state === "off" ? t("webhooks.turnOn") : t("webhooks.turnOff"), onSwitch)}
        {act(t("webhooks.edit"), onEdit)}
        {act(t("webhooks.newSecret"), onNewSecret)}
        {act(t("webhooks.delete"), onDelete, "button button-danger button-quiet")}
      </div>
      <h5 id={attemptsId}>{t("webhooks.attempts")}</h5>
      {attempts === null ? (
        <p className="field-hint">{t("webhooks.attempts.unavailable")}</p>
      ) : attempts.length === 0 ? (
        <p className="field-hint">{t("webhooks.attempts.none")}</p>
      ) : (
        <ol className="apikey-activity webhook-attempts" aria-labelledby={attemptsId} tabIndex={0}>
          {attempts.map((a) => (
            <li key={`${a.deliveryId}-${a.at}`} className={`apikey-event${a.accepted ? "" : " is-warn"}`}>
              <span className="apikey-event-time">{when(a.at)}</span>{" "}
              {a.messages > 0 ? t("webhooks.attempt.messages", { event: eventLabel(a.event), n: a.messages }) : eventLabel(a.event)}: {resultText(a)}
            </li>
          ))}
        </ol>
      )}
    </li>
  );
}

function FormDialog({
  webhook,
  keyItem,
  events,
  busy,
  error,
  onSave,
  onClose,
}: {
  webhook: Webhook | null;
  keyItem: ApiKey;
  events: readonly string[];
  busy: boolean;
  error: string | null;
  onSave: (s: WebhookSettings) => void;
  onClose: () => void;
}): JSX.Element {
  const [form, setForm] = useState<WebhookForm>(() =>
    webhook === null
      ? { name: "", url: "", events: ["mail.received"], includeDetails: false }
      : { name: webhook.name, url: webhook.url, events: webhook.events, includeDetails: webhook.includeDetails },
  );
  const [problem, setProblem] = useState<string | null>(null);
  const nameRef = useRef<HTMLInputElement | null>(null);
  const ids = { name: useId(), url: useId(), urlHint: useId() };
  const set = (part: Partial<WebhookForm>): void => setForm((f) => ({ ...f, ...part }));

  const submit = (): void => {
    const p = formProblem(form);
    if (p !== null) return setProblem(t(`webhooks.problem.${p}`));
    const settings =
      webhook === null
        ? { name: form.name.trim(), url: form.url.trim(), events: [...form.events], includeDetails: form.includeDetails }
        : changedSettings(form, webhook);
    if (Object.keys(settings).length === 0) return setProblem(t("apiKeys.detail.nothingChanged"));
    setProblem(null);
    onSave(settings);
  };

  const shown = problem ?? error;
  return (
    <KeyDialog title={webhook === null ? t("webhooks.add.title") : t("webhooks.edit.title", { name: webhook.name })} busy={busy} onClose={onClose} initialFocus={nameRef}>
      <label htmlFor={ids.name} className="field-label">
        {t("webhooks.name")}
      </label>
      <input id={ids.name} ref={nameRef} className="text-input" type="text" maxLength={100} autoComplete="off" value={form.name} disabled={busy} onChange={(e) => set({ name: e.target.value })} />
      <label htmlFor={ids.url} className="field-label">
        {t("webhooks.url")}
      </label>
      <input
        id={ids.url}
        className="text-input"
        type="url"
        maxLength={2048}
        autoComplete="off"
        spellCheck={false}
        placeholder="https://"
        aria-describedby={ids.urlHint}
        value={form.url}
        disabled={busy}
        onChange={(e) => set({ url: e.target.value })}
      />
      <p className="field-hint" id={ids.urlHint}>
        {webhook === null ? t("webhooks.url.hint") : t("webhooks.url.editHint")}
      </p>
      <fieldset className="key-fieldset">
        <legend>{t("webhooks.events")}</legend>
        {events.map((ev) => {
          const allowed = eventAllowed(ev, keyItem);
          return (
            <label key={ev} className="key-radio">
              <input
                type="checkbox"
                value={ev}
                checked={form.events.includes(ev)}
                disabled={busy || !allowed}
                onChange={(e) => {
                  const next = e.target.checked ? [...form.events, ev] : form.events.filter((x) => x !== ev);
                  set({ events: events.filter((x) => next.includes(x)) });
                }}
              />{" "}
              {eventLabel(ev)}
              {allowed ? null : <span className="field-hint"> {t("webhooks.events.limited")}</span>}
            </label>
          );
        })}
        <p className="field-hint">{t("webhooks.events.loop")}</p>
      </fieldset>
      <label className="key-checkbox">
        <input type="checkbox" checked={form.includeDetails} disabled={busy} onChange={(e) => set({ includeDetails: e.target.checked })} />{" "}
        {t("webhooks.details")}
      </label>
      <p className="field-hint">{t("webhooks.details.hint")}</p>
      {shown ? (
        <p className="field-error" role="alert">
          {shown}
        </p>
      ) : null}
      {busy ? (
        <p className="field-hint" role="status">
          {t("webhooks.busy")}
        </p>
      ) : null}
      <div className="sheet-actions">
        <button type="button" className="button" disabled={busy} onClick={onClose}>
          {t("action.cancel")}
        </button>
        <button type="button" className="button button-primary" disabled={busy} onClick={submit}>
          {webhook === null ? t("webhooks.add.submit") : t("action.save")}
        </button>
      </div>
    </KeyDialog>
  );
}

/** The signing secret, once. */
function SecretDialog({ name, secret, isNew, onDone }: { name: string; secret: string; isNew: boolean; onDone: () => void }): JSX.Element {
  const id = useId();
  const ref = useRef<HTMLInputElement | null>(null);
  return (
    <KeyDialog title={t("webhooks.secret.title", { name })} onClose={onDone} dismissable={false} initialFocus={ref}>
      <p>
        <strong>{t("webhooks.secret.once")}</strong>
      </p>
      <label htmlFor={id} className="field-label">
        {t("webhooks.secret.label")}
      </label>
      <input id={id} ref={ref} className="text-input apikey-token-value" type="text" readOnly autoComplete="off" spellCheck={false} value={secret} onFocus={(e) => e.currentTarget.select()} />
      <CopyButton text={secret} label={t("webhooks.secret.copy")} />
      <p>{isNew ? t("webhooks.secret.next") : t("webhooks.newSecret.next")}</p>
      <div className="sheet-actions">
        <button type="button" className="button button-primary" onClick={onDone}>
          {t("webhooks.secret.done")}
        </button>
      </div>
    </KeyDialog>
  );
}
