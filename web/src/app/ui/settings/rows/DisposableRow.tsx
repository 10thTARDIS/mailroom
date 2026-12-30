// SPDX-License-Identifier: AGPL-3.0-only

// DISPOSABLE ADDRESSES (#17, ADR-084): make one, turn it off, delete it, write from it; and
// connect the services that make them.
//
// THE API KEY lives in the form's state, goes into one call, and is cleared when that call
// has worked or the form closes.
//
// Every refusal is one of a fixed list of types, worded here. A service's own words never
// reach the page.

import { useCallback, useEffect, useId, useState } from "react";
import type { FormEvent, JSX, ReactNode } from "react";

import type { DisposableAddress, DisposableService, Identity, JmapClient, SetError } from "@mailroom/client-core/jmap";

import { t, tCount } from "../../../i18n";
import type { MessageKey } from "../../../i18n";
import { ConfirmDialog } from "../../desk/ConfirmDialog";
import { CopyButton } from "../apikeys/SetupGuide";
import type { StateFact } from "../SettingsRow";

export type DisposableApi = Pick<
  JmapClient,
  | "disposableCapability"
  | "disposables"
  | "connectDisposableService"
  | "updateDisposableService"
  | "disconnectDisposableService"
  | "makeDisposableAddress"
  | "updateDisposableAddress"
  | "deleteDisposableAddress"
  | "disposableRelay"
>;

type Notify = (n: { kind: "info" | "error"; message: string }) => void;

export type DisposableReading =
  | { kind: "asking" }
  | { kind: "unavailable" }
  | { kind: "unread" }
  | { kind: "loaded"; services: DisposableService[]; addresses: DisposableAddress[] };

export function useDisposables(api: DisposableApi, sessionReady: boolean): { reading: DisposableReading; reload: () => void } {
  const [reading, setReading] = useState<DisposableReading>({ kind: "asking" });
  const [generation, setGeneration] = useState(0);
  useEffect(() => {
    if (!sessionReady) return;
    if (api.disposableCapability() === null) {
      setReading({ kind: "unavailable" });
      return;
    }
    let cancelled = false;
    void api.disposables().then((r) => {
      if (cancelled) return;
      // A failed re-read keeps what is on screen.
      setReading((prev) => (r === null ? (prev.kind === "loaded" ? prev : { kind: "unread" }) : { kind: "loaded", ...r }));
    });
    return () => {
      cancelled = true;
    };
  }, [api, sessionReady, generation]);
  const reload = useCallback(() => setGeneration((g) => g + 1), []);
  return { reading, reload };
}

/** The state line: `3 addresses`. */
export function disposableFacts(reading: DisposableReading): StateFact[] {
  if (reading.kind === "unavailable") return [{ text: t("disposable.unavailable") }];
  if (reading.kind !== "loaded") return [];
  if (reading.addresses.length === 0) return [{ text: t("disposable.state.none") }];
  return [{ text: tCount("disposable.state.count", reading.addresses.length) }];
}

const FAILED: Record<string, MessageKey> = {
  serviceKey: "disposable.failed.key",
  servicePlan: "disposable.failed.plan",
  serviceBusy: "disposable.failed.busy",
  serviceRefused: "disposable.failed.refused",
  serviceGone: "disposable.failed.gone",
  serviceUnreachable: "disposable.failed.unreachable",
  forbidden: "disposable.failed.limit",
  unavailable: "disposable.unavailableLong",
};

export function disposableRefusal(e: SetError): string {
  if (e.type === "invalidProperties" && e.properties?.includes("url")) return t("disposable.failed.url");
  return t(FAILED[e.type] ?? "disposable.failed.other");
}

const SERVICES: Record<string, { name: MessageKey; hint: MessageKey }> = {
  simplelogin: { name: "disposable.service.simplelogin", hint: "disposable.connect.hint.simplelogin" },
  addy: { name: "disposable.service.addy", hint: "disposable.connect.hint.addy" },
  fastmail: { name: "disposable.service.fastmail", hint: "disposable.connect.hint.fastmail" },
  migadu: { name: "disposable.service.migadu", hint: "disposable.connect.hint.migadu" },
};

const kindName = (kind: string): string => (SERVICES[kind] ? t(SERVICES[kind].name) : kind);

function serviceName(s: DisposableService): string {
  if (s.url === null) return kindName(s.kind);
  return t("disposable.service.as", { service: kindName(s.kind), server: s.url.replace(/^https:\/\//, "") });
}

function Problem({ children }: { children: string | null }): JSX.Element | null {
  return children === null ? null : (
    <p className="banner banner-warn" role="alert">
      {children}
    </p>
  );
}

/** A label, its control and what to know about it. The control names the hint as `<id>h`. */
function Field({ id, label, hint = null, children }: { id: string; label: string; hint?: string | null; children: ReactNode }): JSX.Element {
  return (
    <div className="field">
      <label className="field-label" htmlFor={id}>
        {label}
      </label>
      {children}
      {hint !== null ? (
        <p id={`${id}h`} className="field-hint">
          {hint}
        </p>
      ) : null}
    </div>
  );
}

/** Where an address can be made: a service, a whole domain, or an address with a +. */
interface Place {
  key: string;
  label: string;
  hint: string | null;
  where: { serviceId: string } | { identityId: string };
}

function places(services: DisposableService[], own: Identity[]): Place[] {
  return [
    ...services.map((s): Place => ({ key: s.id, label: serviceName(s), hint: null, where: { serviceId: s.id } })),
    ...own.filter((i) => i.isWildcard).map((i): Place => {
      const domain = i.email.replace(/^\*@/, "");
      return { key: i.id, label: t("disposable.where.domain", { domain }), hint: t("disposable.where.domainHint", { domain }), where: { identityId: i.id } };
    }),
    ...own.filter((i) => !i.isWildcard && !i.email.split("@")[0]!.includes("+")).map((i): Place => ({
      key: i.id,
      label: t("disposable.where.plus", { address: i.email }),
      hint: t("disposable.where.plusHint"),
      where: { identityId: i.id },
    })),
  ];
}

function MakeForm({ all, api, reload }: { all: Place[]; api: DisposableApi; reload: () => void }): JSX.Element {
  const uid = useId();
  const [chosen, setChosen] = useState("");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [made, setMade] = useState<string | null>(null);
  const place = all.find((p) => p.key === chosen) ?? all[0];
  if (!place) return <p className="field-hint">{t("disposable.nowhere")}</p>;
  const make = async (e: FormEvent): Promise<void> => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    setMade(null);
    const r = await api.makeDisposableAddress(place.where, note.trim());
    setBusy(false);
    if (!r.ok) {
      setError(disposableRefusal(r.error));
      return;
    }
    setNote("");
    setMade(r.address.email);
    reload();
  };
  return (
    <form className="setting-subform" aria-labelledby={`${uid}h`} onSubmit={(e) => void make(e)}>
      <h4 id={`${uid}h`} className="sheet-section">
        {t("disposable.make")}
      </h4>
      <Field id={`${uid}w`} label={t("disposable.where")} hint={place.hint}>
        <select id={`${uid}w`} className="select" value={place.key} disabled={busy} onChange={(e) => setChosen(e.target.value)} aria-describedby={place.hint ? `${uid}wh` : undefined}>
          {all.map((p) => (
            <option key={p.key} value={p.key}>
              {p.label}
            </option>
          ))}
        </select>
      </Field>
      <Field id={`${uid}n`} label={t("disposable.note")} hint={t("disposable.noteHint")}>
        <input id={`${uid}n`} className="text-input" value={note} maxLength={100} disabled={busy} autoComplete="off" onChange={(e) => setNote(e.target.value)} aria-describedby={`${uid}nh`} />
      </Field>
      <Problem>{error}</Problem>
      <p className="field-hint" role="status">
        {busy ? t("disposable.making") : made !== null ? t("disposable.made", { email: made }) : ""}
      </p>
      <div className="sheet-actions">
        {made !== null ? <CopyButton key={made} text={made} label={t("disposable.copy")} /> : null}
        <button type="submit" className="button button-primary" disabled={busy}>
          {t("disposable.makeButton")}
        </button>
      </div>
    </form>
  );
}

/** For a service that sends through an address of its own. */
function RelayForm({ address, api, onClose }: { address: DisposableAddress; api: DisposableApi; onClose: () => void }): JSX.Element {
  const uid = useId();
  const [to, setTo] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [got, setGot] = useState<{ recipient: string; address: string } | null>(null);
  const ask = async (e: FormEvent): Promise<void> => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    setGot(null);
    const r = await api.disposableRelay(address.id, to.trim());
    setBusy(false);
    if (r.ok) setGot({ recipient: to.trim(), address: r.address });
    else setError(disposableRefusal(r.error));
  };
  return (
    <form className="setting-subform" aria-label={t("disposable.relayFor", { email: address.email })} onSubmit={(e) => void ask(e)}>
      <p id={`${uid}h`} className="field-hint">
        {t("disposable.relay.hint", { email: address.email })}
      </p>
      <Field id={`${uid}t`} label={t("disposable.relay.to")}>
        <input id={`${uid}t`} className="text-input" type="email" required value={to} disabled={busy} autoFocus autoComplete="off" onChange={(e) => setTo(e.target.value)} aria-describedby={`${uid}h`} />
      </Field>
      <Problem>{error}</Problem>
      <div role="status">
        {got !== null ? (
          <>
            <p className="field-hint">{t("disposable.relay.got", { recipient: got.recipient })}</p>
            <p className="own-key-heading">{got.address}</p>
          </>
        ) : null}
      </div>
      <div className="sheet-actions">
        {got !== null ? <CopyButton key={got.address} text={got.address} label={t("disposable.copy")} /> : null}
        <button type="button" className="button" onClick={onClose}>
          {t("disposable.close")}
        </button>
        <button type="submit" className="button button-primary" disabled={busy || to.trim() === ""}>
          {t("disposable.relay.get")}
        </button>
      </div>
    </form>
  );
}

function AddressItem({ address, service, api, reload, notify }: { address: DisposableAddress; service: DisposableService | null; api: DisposableApi; reload: () => void; notify: Notify }): JSX.Element {
  const [busy, setBusy] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [writing, setWriting] = useState(false);
  const { id, email, enabled } = address;
  const own = address.serviceId === null;
  const change = async (what: Promise<SetError | null>, done: string): Promise<void> => {
    setBusy(true);
    const no = await what;
    setBusy(false);
    setConfirming(false);
    notify(no === null ? { kind: "info", message: done } : { kind: "error", message: disposableRefusal(no) });
    reload();
  };
  const facts = [address.note, service ? serviceName(service) : own ? t("disposable.own") : ""].filter((f) => f !== "");
  return (
    <li className="own-key">
      <p className="own-key-heading">{email}</p>
      <p className="own-key-facts">
        {enabled ? t("disposable.on") : <span className="is-warn">{t("disposable.off")}</span>}
        {facts.map((f) => ` · ${f}`).join("")}
      </p>
      {address.writeFrom === "relay" ? null : <p className="field-hint">{t(address.writeFrom === "itself" ? "disposable.write.itself" : "disposable.write.no")}</p>}
      {writing ? <RelayForm address={address} api={api} onClose={() => setWriting(false)} /> : null}
      <div className="own-key-actions">
        <CopyButton text={email} label={t("disposable.copy")} />
        {address.writeFrom === "relay" && !writing ? (
          <button type="button" className="button" aria-label={t("disposable.relayFor", { email })} onClick={() => setWriting(true)}>
            {t("disposable.relay")}
          </button>
        ) : null}
        <button
          type="button"
          className="button"
          disabled={busy}
          aria-label={t(enabled ? "disposable.turnOffFor" : "disposable.turnOnFor", { email })}
          onClick={() =>
            void change(
              api.updateDisposableAddress(id, { enabled: !enabled }),
              t(!enabled ? "disposable.turnedOn" : own ? "disposable.turnedOffOwn" : "disposable.turnedOff", { email }),
            )
          }
        >
          {t(enabled ? "disposable.turnOff" : "disposable.turnOn")}
        </button>
        <button type="button" className="button" disabled={busy} aria-label={t("disposable.deleteFor", { email })} onClick={() => setConfirming(true)}>
          {t("disposable.delete")}
        </button>
      </div>
      {confirming ? (
        <ConfirmDialog
          title={t("disposable.delete.title", { email })}
          body={t(own ? "disposable.delete.bodyOwn" : "disposable.delete.body")}
          confirmLabel={t("disposable.delete.confirm")}
          busy={busy}
          onConfirm={() => void change(api.deleteDisposableAddress(id), t("disposable.deleted", { email }))}
          onCancel={() => setConfirming(false)}
        />
      ) : null}
    </li>
  );
}

function ServiceItem({ service, api, reload, notify }: { service: DisposableService; api: DisposableApi; reload: () => void; notify: Notify }): JSX.Element {
  const uid = useId();
  const [form, setForm] = useState(false);
  const [key, setKey] = useState("");
  const [busy, setBusy] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const name = serviceName(service);
  const close = (): void => {
    setForm(false);
    setKey("");
    setError(null);
  };
  const save = async (e: FormEvent): Promise<void> => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const no = await api.updateDisposableService(service.id, { key: key.trim() });
    setBusy(false);
    if (no !== null) {
      setError(disposableRefusal(no));
      return;
    }
    close();
    notify({ kind: "info", message: t("disposable.newKey.saved") });
    reload();
  };
  const disconnect = async (): Promise<void> => {
    setBusy(true);
    const no = await api.disconnectDisposableService(service.id);
    setBusy(false);
    setConfirming(false);
    notify(no === null ? { kind: "info", message: t("disposable.disconnected", { service: name }) } : { kind: "error", message: disposableRefusal(no) });
    reload();
  };
  return (
    <li className="own-key">
      <p className="own-key-heading">{name}</p>
      {service.mailbox ? <p className="own-key-facts">{t("disposable.service.mailTo", { mailbox: service.mailbox })}</p> : null}
      {form ? (
        <form className="setting-subform" aria-label={t("disposable.newKeyFor", { service: name })} onSubmit={(e) => void save(e)}>
          <Field id={`${uid}k`} label={t("disposable.connect.key")}>
            <input id={`${uid}k`} className="text-input" type="password" required autoFocus autoComplete="off" value={key} disabled={busy} onChange={(e) => setKey(e.target.value)} />
          </Field>
          <Problem>{error}</Problem>
          <div className="sheet-actions">
            <button type="button" className="button" disabled={busy} onClick={close}>
              {t("disposable.cancel")}
            </button>
            <button type="submit" className="button button-primary" disabled={busy || key.trim() === ""}>
              {t("disposable.newKey.save")}
            </button>
          </div>
        </form>
      ) : (
        <div className="own-key-actions">
          <button type="button" className="button" aria-label={t("disposable.newKeyFor", { service: name })} onClick={() => setForm(true)}>
            {t("disposable.newKey")}
          </button>
          <button type="button" className="button" aria-label={t("disposable.disconnectFor", { service: name })} onClick={() => setConfirming(true)}>
            {t("disposable.disconnect")}
          </button>
        </div>
      )}
      {confirming ? (
        <ConfirmDialog
          title={t("disposable.disconnect.title", { service: name })}
          body={t("disposable.disconnect.body", { service: name })}
          confirmLabel={t("disposable.disconnect.confirm")}
          busy={busy}
          onConfirm={() => void disconnect()}
          onCancel={() => setConfirming(false)}
        />
      ) : null}
    </li>
  );
}

function ConnectForm({ kinds, selfHosted, own, api, onConnected }: { kinds: string[]; selfHosted: string[]; own: Identity[]; api: DisposableApi; onConnected: (kind: string) => void }): JSX.Element | null {
  const uid = useId();
  const mailboxes = own.filter((i) => !i.isWildcard);
  const [chosenKind, setKind] = useState("");
  const [url, setUrl] = useState("");
  const [username, setUsername] = useState("");
  const [key, setKey] = useState("");
  const [chosenBox, setBox] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const kind = kinds.includes(chosenKind) ? chosenKind : kinds[0];
  const mailbox = mailboxes.find((m) => m.id === chosenBox) ?? mailboxes[0];
  if (kind === undefined || mailbox === undefined) return null;
  const migadu = kind === "migadu";
  const canSelfHost = selfHosted.includes(kind);
  const connect = async (e: FormEvent): Promise<void> => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const no = await api.connectDisposableService({
      kind,
      key: key.trim(),
      identityId: mailbox.id,
      ...(canSelfHost && url.trim() !== "" ? { url: url.trim() } : {}),
      ...(migadu ? { username: username.trim() } : {}),
    });
    setBusy(false);
    if (no !== null) {
      setError(disposableRefusal(no));
      return;
    }
    setKey("");
    setUrl("");
    setUsername("");
    onConnected(kind);
  };
  return (
    <form className="setting-subform" aria-labelledby={`${uid}h`} onSubmit={(e) => void connect(e)}>
      <h4 id={`${uid}h`} className="sheet-section">
        {t("disposable.connect")}
      </h4>
      <Field id={`${uid}s`} label={t("disposable.connect.kind")}>
        <select id={`${uid}s`} className="select" value={kind} disabled={busy} onChange={(e) => setKind(e.target.value)}>
          {kinds.map((k) => (
            <option key={k} value={k}>
              {kindName(k)}
            </option>
          ))}
        </select>
      </Field>
      {canSelfHost ? (
        <>
          <Field id={`${uid}u`} label={t("disposable.connect.url")} hint={t("disposable.connect.urlHint", { service: kindName(kind) })}>
            <input id={`${uid}u`} className="text-input" type="url" placeholder="https://" value={url} disabled={busy} autoComplete="off" onChange={(e) => setUrl(e.target.value)} aria-describedby={`${uid}uh`} />
          </Field>
        </>
      ) : null}
      {migadu ? (
        <>
          <Field id={`${uid}n`} label={t("disposable.connect.username")}>
            <input id={`${uid}n`} className="text-input" required value={username} disabled={busy} autoComplete="off" onChange={(e) => setUsername(e.target.value)} />
          </Field>
        </>
      ) : null}
      <Field id={`${uid}k`} label={t("disposable.connect.key")} hint={SERVICES[kind] ? t(SERVICES[kind].hint) : null}>
        <input id={`${uid}k`} className="text-input" type="password" required autoComplete="off" value={key} disabled={busy} onChange={(e) => setKey(e.target.value)} aria-describedby={`${uid}kh`} />
      </Field>
      <Field id={`${uid}m`} label={t("disposable.connect.mailbox")} hint={t(migadu ? "disposable.connect.mailboxMigadu" : "disposable.connect.mailboxHint")}>
        <select id={`${uid}m`} className="select" value={mailbox.id} disabled={busy} onChange={(e) => setBox(e.target.value)} aria-describedby={`${uid}mh`}>
          {mailboxes.map((m) => (
            <option key={m.id} value={m.id}>
              {m.email}
            </option>
          ))}
        </select>
      </Field>
      <Problem>{error}</Problem>
      <p className="field-hint" role="status">
        {busy ? t("disposable.connecting") : ""}
      </p>
      <div className="sheet-actions">
        <button type="submit" className="button button-primary" disabled={busy}>
          {t("disposable.connect.button")}
        </button>
      </div>
    </form>
  );
}

export function DisposableBody({ reading, reload, api, notify, identities }: { reading: DisposableReading; reload: () => void; api: DisposableApi; notify: Notify; identities: Identity[] }): JSX.Element {
  const uid = useId();
  if (reading.kind === "unavailable") return <p className="field-hint">{t("disposable.unavailableLong")}</p>;
  if (reading.kind === "asking") return <p className="field-hint">{t("disposable.asking")}</p>;
  if (reading.kind === "unread") return <p className="field-hint">{t("disposable.unread")}</p>;
  const { services, addresses } = reading;
  // The person's own addresses: one a service made is an identity too.
  const made = new Set(addresses.map((a) => a.email.toLowerCase()));
  const own = identities.filter((i) => i.enabled && !made.has(i.email.toLowerCase()));
  const capability = api.disposableCapability() ?? {};
  return (
    <div className="disposable">
      <p className="field-hint">{t("disposable.intro")}</p>
      <MakeForm all={places(services, own)} api={api} reload={reload} />
      {addresses.length > 0 ? (
        <section className="setting-block" aria-labelledby={`${uid}a`}>
          <h4 id={`${uid}a`} className="sheet-section">
            {t("disposable.list")}
          </h4>
          <ul className="own-key-list">
            {addresses.map((a) => (
              <AddressItem key={a.id} address={a} service={services.find((s) => s.id === a.serviceId) ?? null} api={api} reload={reload} notify={notify} />
            ))}
          </ul>
        </section>
      ) : null}
      {services.length > 0 ? (
        <section className="setting-block" aria-labelledby={`${uid}s`}>
          <h4 id={`${uid}s`} className="sheet-section">
            {t("disposable.services")}
          </h4>
          <ul className="own-key-list">
            {services.map((s) => (
              <ServiceItem key={s.id} service={s} api={api} reload={reload} notify={notify} />
            ))}
          </ul>
        </section>
      ) : null}
      <ConnectForm
        kinds={capability.services ?? []}
        selfHosted={capability.selfHosted ?? []}
        own={own}
        api={api}
        onConnected={(kind) => {
          notify({ kind: "info", message: t("disposable.connected", { service: kindName(kind) }) });
          reload();
        }}
      />
    </div>
  );
}
