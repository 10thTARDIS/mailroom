// SPDX-License-Identifier: AGPL-3.0-only

// CALENDARS (#15, ADR-085): connect a server and choose which of its calendars sync, or
// subscribe with a link.
//
// THE PASSWORD AND THE LINK live in the form's state, go into one call, and are cleared when
// that call has worked or the form closes. A link is as secret as a password: whoever has it
// can read the calendar.

import { useCallback, useEffect, useId, useState } from "react";
import type { FormEvent, JSX } from "react";

import type { Calendar, CalendarAccount, SetError } from "@mailroom/client-core/jmap";
import type { JmapClient } from "@mailroom/client-core/jmap";
import { t, tCount } from "../../../i18n";
import type { MessageKey } from "../../../i18n";
import { ConfirmDialog } from "../../desk/ConfirmDialog";
import type { StateFact } from "../SettingsRow";
import { PasswordField, SignInStatus, hostOf, useSignIn } from "./davSignIn";

export type CalendarsApi = Pick<
  JmapClient,
  "calendarsCapability" | "calendars" | "connectCalendars" | "updateCalendarAccount" | "disconnectCalendars" | "updateCalendar"
>;

export type CalendarsReading =
  | { kind: "unavailable" }
  | { kind: "asking" }
  | { kind: "unread" }
  | { kind: "loaded"; accounts: CalendarAccount[]; calendars: Calendar[] };

type Notify = (toast: { kind: "info" | "error"; message: string }) => void;

/** Reads the calendars once the session has landed, on reload(), and when the server says
 * that one changed (`moved`). */
export function useCalendars(api: Pick<CalendarsApi, "calendarsCapability" | "calendars">, sessionReady: boolean, moved: number): { reading: CalendarsReading; reload: () => void } {
  const [reading, setReading] = useState<CalendarsReading>({ kind: "asking" });
  const [generation, setGeneration] = useState(0);
  useEffect(() => {
    if (!sessionReady) return;
    if (api.calendarsCapability() === null) {
      setReading({ kind: "unavailable" });
      return;
    }
    let cancelled = false;
    void api.calendars().then((r) => {
      if (cancelled) return;
      // A failed re-read keeps what is on screen.
      setReading((prev) => (r === null ? (prev.kind === "loaded" ? prev : { kind: "unread" }) : { kind: "loaded", ...r }));
    });
    return () => {
      cancelled = true;
    };
  }, [api, sessionReady, generation, moved]);
  const reload = useCallback(() => setGeneration((g) => g + 1), []);
  return { reading, reload };
}

/** The state line: `2 calendars syncing`. */
export function calendarsFacts(reading: CalendarsReading): StateFact[] {
  if (reading.kind === "unavailable") return [{ text: t("calendars.unavailable") }];
  if (reading.kind !== "loaded") return [];
  if (reading.accounts.length === 0) return [{ text: t("calendars.state.none") }];
  return [{ text: tCount("calendars.state.count", reading.calendars.filter((c) => c.syncEnabled).length) }];
}

const REASONS: Record<string, MessageKey> = {
  password: "addressBooks.failed.password",
  notFound: "calendars.failed.notFound",
  privateAddress: "addressBooks.failed.privateAddress",
  authMethod: "calendars.failed.authMethod",
  insecure: "addressBooks.failed.insecure",
  unreachable: "addressBooks.failed.unreachable",
  host: "addressBooks.failed.host",
  link: "calendars.failed.link",
  notACalendar: "calendars.failed.notACalendar",
  tooLarge: "calendars.failed.tooLarge",
};

/** Why a change was refused, in the reader's language. */
export function calendarRefusal(e: SetError): string {
  if (e.type === "unavailable") return t("calendars.unavailableLong");
  if (e.type === "validationFailed") return t(REASONS[e.reason ?? ""] ?? "addressBooks.failed.other");
  if (e.type === "alreadyExists") return t("calendars.failed.exists");
  if (e.type === "overQuota") return t("calendars.failed.limit");
  if (e.type === "invalidProperties" && e.properties?.includes("link")) return t("calendars.failed.linkForm");
  if (e.type === "invalidProperties" && e.properties?.includes("serverUrl")) return t("calendars.failed.server");
  if (e.type === "invalidProperties" && e.properties?.includes("username")) return t("addressBooks.failed.username");
  if (e.type === "invalidProperties" && e.properties?.includes("password")) return t("addressBooks.failed.password");
  return t("addressBooks.failed.other");
}

export const calendarName = (c: Calendar): string => (c.name === "" ? t("calendars.unnamed") : c.name);

function TextField({ label, hint, value, onChange, disabled }: { label: string; hint?: string; value: string; onChange: (v: string) => void; disabled: boolean }): JSX.Element {
  const id = useId();
  return (
    <div className="field">
      <label className="field">
        <span className="field-label">{label}</span>
        <input
          className="text-input"
          type="text"
          required
          value={value}
          onChange={(e) => onChange(e.target.value)}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          aria-describedby={hint === undefined ? undefined : id}
          disabled={disabled}
        />
      </label>
      {hint === undefined ? null : (
        <span id={id} className="field-hint">
          {hint}
        </span>
      )}
    </div>
  );
}

function ConnectForm({ api, onConnected }: { api: CalendarsApi; onConnected: () => void }): JSX.Element {
  const [server, setServer] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const signIn = useSignIn(
    calendarRefusal,
    (allowedHosts) => api.connectCalendars({ serverUrl: server.trim(), username: username.trim(), password, allowedHosts }),
    () => {
      setServer("");
      setUsername("");
      setPassword("");
      onConnected();
    },
  );
  const submit = (e: FormEvent): void => {
    e.preventDefault();
    signIn.start();
  };
  return (
    <form className="setting-subform address-book-connect" onSubmit={submit}>
      <fieldset className="menu-group">
        <legend>{t("calendars.connect")}</legend>
        <p className="field-hint">{t("calendars.connect.hint")}</p>
        <SignInStatus signIn={signIn} server={server} busyText={t("calendars.connecting")} />
        <TextField label={t("addressBooks.server")} hint={t("calendars.server.hint")} value={server} onChange={setServer} disabled={signIn.busy} />
        <TextField label={t("addressBooks.username")} value={username} onChange={setUsername} disabled={signIn.busy} />
        <PasswordField value={password} onChange={setPassword} disabled={signIn.busy} />
        <div className="sheet-actions">
          <button type="submit" className="button button-primary" disabled={signIn.busy}>
            {t("addressBooks.connectButton")}
          </button>
        </div>
      </fieldset>
    </form>
  );
}

function SubscribeForm({ api, onSubscribed }: { api: CalendarsApi; onSubscribed: () => void }): JSX.Element {
  const [link, setLink] = useState("");
  const signIn = useSignIn(calendarRefusal, () => api.connectCalendars({ link: link.trim() }), () => {
    setLink("");
    onSubscribed();
  });
  return (
    <form
      className="setting-subform address-book-connect"
      onSubmit={(e) => {
        e.preventDefault();
        signIn.start();
      }}
    >
      <fieldset className="menu-group">
        <legend>{t("calendars.subscribe")}</legend>
        <p className="field-hint">{t("calendars.subscribe.hint")}</p>
        <SignInStatus signIn={signIn} server="" busyText={t("calendars.subscribing")} />
        <TextField label={t("calendars.link")} hint={t("calendars.link.hint")} value={link} onChange={setLink} disabled={signIn.busy} />
        <div className="sheet-actions">
          <button type="submit" className="button button-primary" disabled={signIn.busy}>
            {t("calendars.subscribeButton")}
          </button>
        </div>
      </fieldset>
    </form>
  );
}

/** A new password for a server, or a new link for a subscription. */
function SecretForm({ account, api, onDone, onCancel }: { account: CalendarAccount; api: CalendarsApi; onDone: () => void; onCancel: () => void }): JSX.Element {
  const [secret, setSecret] = useState("");
  const isLink = account.kind === "link";
  const signIn = useSignIn(
    calendarRefusal,
    (allowedHosts) => api.updateCalendarAccount(account.id, isLink ? { link: secret.trim() } : { password: secret, allowedHosts }),
    onDone,
  );
  return (
    <form
      className="setting-subform"
      onSubmit={(e) => {
        e.preventDefault();
        signIn.start(account.allowedHosts);
      }}
    >
      <SignInStatus signIn={signIn} server={account.serverUrl} busyText={t(isLink ? "calendars.subscribing" : "calendars.connecting")} />
      {isLink ? (
        <TextField label={t("calendars.link")} hint={t("calendars.link.hint")} value={secret} onChange={setSecret} disabled={signIn.busy} />
      ) : (
        <PasswordField value={secret} onChange={setSecret} disabled={signIn.busy} />
      )}
      <div className="sheet-actions">
        <button type="button" className="button button-quiet" onClick={onCancel} disabled={signIn.busy}>
          {t("action.cancel")}
        </button>
        <button type="submit" className="button button-primary" disabled={signIn.busy}>
          {t(isLink ? "calendars.linkSave" : "addressBooks.passwordSave")}
        </button>
      </div>
    </form>
  );
}

/** What is wrong with an account, or null. */
function accountProblem(a: CalendarAccount): string | null {
  switch (a.state) {
    case "needsPassword":
      return t(a.kind === "link" ? "calendars.linkRefused" : "addressBooks.needsPassword");
    case "needsHost":
      return t("addressBooks.needsHost", { host: a.stateDetail });
    case "error":
      return t("addressBooks.error", { detail: a.stateDetail });
    default:
      return null;
  }
}

function Account({ account, calendars, api, reload, notify }: { account: CalendarAccount; calendars: Calendar[]; api: CalendarsApi; reload: () => void; notify: Notify }): JSX.Element {
  const [form, setForm] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const isLink = account.kind === "link";
  const change = async (what: Promise<SetError | null>, done?: string): Promise<void> => {
    setBusy(true);
    const no = await what;
    setBusy(false);
    setConfirming(false);
    if (no !== null) notify({ kind: "error", message: calendarRefusal(no) });
    else if (done) notify({ kind: "info", message: done });
    reload();
  };
  // A stored password may be used on a new host only while the account waits for that very
  // host, so agreeing here needs no password.
  const signIn = useSignIn(calendarRefusal, (allowedHosts) => api.updateCalendarAccount(account.id, { allowedHosts }), reload);
  const problem = accountProblem(account);
  return (
    <li className="own-key address-book-account">
      <p className="own-key-heading">{account.name}</p>
      <p className="own-key-facts">
        {isLink ? t("calendars.link.from", { server: hostOf(account.serverUrl) }) : t("addressBooks.as", { server: hostOf(account.serverUrl), username: account.username })}
      </p>
      {problem ? (
        <p className="own-key-facts">
          <span className="is-warn">{problem}</span>
        </p>
      ) : null}
      <SignInStatus signIn={signIn} server={account.serverUrl} busyText={t("calendars.connecting")} />
      {calendars.length === 0 ? (
        <p className="field-hint">{t("calendars.empty")}</p>
      ) : (
        <ul className="remote-allow-list" aria-label={t("calendars.list", { name: account.name })}>
          {calendars.map((c) => (
            <li key={c.id} className="remote-allow">
              <label className="checkbox">
                <input type="checkbox" checked={c.syncEnabled} disabled={busy} onChange={(e) => void change(api.updateCalendar(c.id, { syncEnabled: e.target.checked }))} />
                <span>{t("calendars.sync", { name: calendarName(c) })}</span>
              </label>
              {c.isReadOnly ? <span className="remote-allow-kind">{t("addressBooks.readOnly")}</span> : null}
              {c.syncEnabled && c.state === "idle" && problem === null ? <span className="remote-allow-kind">{t("calendars.waiting")}</span> : null}
              {c.syncEnabled && c.state === "error" ? <span className="remote-allow-kind is-warn">{t("addressBooks.bookError", { detail: c.stateDetail })}</span> : null}
              {c.syncEnabled && c.unreadableEvents > 0 ? <span className="remote-allow-kind">{tCount("calendars.unreadable", c.unreadableEvents)}</span> : null}
            </li>
          ))}
        </ul>
      )}
      {form ? (
        <SecretForm
          account={account}
          api={api}
          onCancel={() => setForm(false)}
          onDone={() => {
            setForm(false);
            notify({ kind: "info", message: t(isLink ? "calendars.linkSaved" : "addressBooks.passwordSaved", { name: account.name }) });
            reload();
          }}
        />
      ) : (
        <div className="own-key-actions">
          {account.state === "needsHost" ? (
            <button type="button" className="button button-primary" disabled={signIn.busy} onClick={() => signIn.start([...account.allowedHosts, account.stateDetail])}>
              {t("addressBooks.host.agree")}
            </button>
          ) : null}
          <button type="button" className="button" aria-label={t(isLink ? "calendars.changeLinkFor" : "addressBooks.changePasswordFor", { name: account.name })} onClick={() => setForm(true)}>
            {t(isLink ? "calendars.changeLink" : "addressBooks.changePassword")}
          </button>
          <button type="button" className="button" aria-label={t("addressBooks.disconnectFor", { name: account.name })} onClick={() => setConfirming(true)}>
            {t("addressBooks.disconnect")}
          </button>
        </div>
      )}
      {confirming ? (
        <ConfirmDialog
          title={t("addressBooks.disconnect.title", { name: account.name })}
          body={t(isLink ? "calendars.disconnect.link.body" : "calendars.disconnect.body")}
          confirmLabel={t("addressBooks.disconnect.confirm")}
          busy={busy}
          onConfirm={() => void change(api.disconnectCalendars(account.id), t("addressBooks.disconnected", { name: account.name }))}
          onCancel={() => setConfirming(false)}
        />
      ) : null}
    </li>
  );
}

export function CalendarsBody({ reading, reload, api, notify }: { reading: CalendarsReading; reload: () => void; api: CalendarsApi; notify: Notify }): JSX.Element {
  if (reading.kind === "unavailable") return <p className="field-hint">{t("calendars.unavailableLong")}</p>;
  if (reading.kind === "asking") return <p className="field-hint">{t("calendars.asking")}</p>;
  if (reading.kind === "unread") return <p className="field-hint">{t("calendars.unread")}</p>;
  const done = (message: string) => () => {
    notify({ kind: "info", message });
    reload();
  };
  return (
    <div className="address-books">
      <p className="field-hint">{t("calendars.intro")}</p>
      {reading.accounts.length > 0 ? (
        <ul className="own-key-list">
          {reading.accounts.map((a) => (
            <Account key={a.id} account={a} calendars={reading.calendars.filter((c) => c.calendarAccountId === a.id)} api={api} reload={reload} notify={notify} />
          ))}
        </ul>
      ) : null}
      <ConnectForm api={api} onConnected={done(t("calendars.connected"))} />
      <SubscribeForm api={api} onSubscribed={done(t("calendars.subscribed"))} />
    </div>
  );
}
