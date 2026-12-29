// SPDX-License-Identifier: AGPL-3.0-only

// ADDRESS BOOKS ON OTHER SERVERS (#339, ADR-066): connect a server, choose which
// of its address books sync, give a new password, disconnect.
//
// THE PASSWORD lives in the form's state, goes into one call, and is cleared when
// that call has worked or the form closes. It is kept across "sign in to another
// host?", so agreeing does not mean typing it again.
//
// THAT QUESTION IS THE READER'S TO ANSWER. A server can send Mailroom to another
// host; nothing has been sent there until they choose "Sign in there".
//
// GOOGLE CONTACTS (#344, ADR-081) have no form: they use the sign-in of a connected
// Gmail account. When that doesn't cover the contacts, the person allows it at Google
// and comes back here, and useGoogleContactsReturn finishes what they started.
//
// TURNING SYNC ON SHOWS WHAT IT WOULD DO FIRST, and Import is what turns it on.

import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent, JSX } from "react";

import type { Account as MailAccount, AddressBook, AddressBookAccount, AddressBookPreview, AddressBookQuestion, AddressBookReport, Contact, SetError } from "@mailroom/client-core/jmap";
import type { JmapClient } from "@mailroom/client-core/jmap";
import { t, tCount } from "../../../i18n";
import type { MessageKey } from "../../../i18n";
import { ConfirmDialog } from "../../desk/ConfirmDialog";
import { startOAuth, takeOAuthReturn } from "../../oauthReturn";
import type { OAuthReturn } from "../../../../core/oauth";
import { startErrorText } from "../../oauthWords";
import { DeletedCards } from "../../contacts/DeletedCards";
import type { DeletedCardsApi } from "../../contacts/DeletedCards";
import { LostEdits } from "../../contacts/LostEdits";
import type { LostEditsApi } from "../../contacts/LostEdits";
import type { StateFact } from "../SettingsRow";

export type AddressBooksApi = Pick<
  JmapClient,
  | "hasAddressBooks"
  | "addressBooks"
  | "connectAddressBooks"
  | "updateAddressBookAccount"
  | "disconnectAddressBooks"
  | "setAddressBookSync"
  | "previewAddressBook"
  | "removeMissingCards"
  | "addressBookQuestions"
  | "answerAddressBookQuestion"
  | "hasGoogleContacts"
  | "connectGoogleContacts"
  | "accountOAuthStart"
> &
  LostEditsApi &
  DeletedCardsApi;

export type AddressBooksReading =
  | { kind: "unavailable" }
  | { kind: "asking" }
  | { kind: "unread" }
  | { kind: "loaded"; accounts: AddressBookAccount[]; books: AddressBook[] };

type Notify = (toast: { kind: "info" | "error"; message: string }) => void;

/** Reads the address books once the session has landed, and on reload(). */
export function useAddressBooks(api: AddressBooksApi, sessionReady: boolean): { reading: AddressBooksReading; reload: () => void } {
  const [reading, setReading] = useState<AddressBooksReading>({ kind: "asking" });
  const [generation, setGeneration] = useState(0);
  useEffect(() => {
    if (!sessionReady) return;
    if (!api.hasAddressBooks()) {
      setReading({ kind: "unavailable" });
      return;
    }
    let cancelled = false;
    void api.addressBooks().then((r) => {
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

/** The state line: `2 address books syncing`. */
export function addressBooksFacts(reading: AddressBooksReading): StateFact[] {
  if (reading.kind === "unavailable") return [{ text: t("addressBooks.unavailable") }];
  if (reading.kind !== "loaded") return [];
  if (reading.accounts.length === 0) return [{ text: t("addressBooks.state.none") }];
  return [{ text: tCount("addressBooks.state.count", reading.books.filter((b) => b.syncEnabled).length) }];
}

const REASONS: Record<string, MessageKey> = {
  password: "addressBooks.failed.password",
  permission: "addressBooks.failed.permission",
  notFound: "addressBooks.failed.notFound",
  privateAddress: "addressBooks.failed.privateAddress",
  authMethod: "addressBooks.failed.authMethod",
  insecure: "addressBooks.failed.insecure",
  unreachable: "addressBooks.failed.unreachable",
  tooManyCards: "addressBooks.failed.tooManyCards",
  busy: "addressBooks.failed.busy",
  host: "addressBooks.failed.host",
  unavailable: "addressBooks.unavailableLong",
};

/** Why a change was refused, in the reader's language. */
export function addressBookRefusal(e: SetError): string {
  if (e.type === "validationFailed") return t(REASONS[e.reason ?? ""] ?? "addressBooks.failed.other");
  if (e.type === "alreadyExists") return t("addressBooks.failed.exists");
  if (e.type === "overQuota") return t("addressBooks.failed.limit");
  if (e.type === "invalidProperties" && e.properties?.includes("serverUrl")) return t("addressBooks.failed.server");
  if (e.type === "invalidProperties" && e.properties?.includes("username")) return t("addressBooks.failed.username");
  if (e.type === "invalidProperties" && e.properties?.includes("password")) return t("addressBooks.failed.password");
  return t("addressBooks.failed.other");
}

/** The host name in what the reader typed, for a sentence. */
function hostOf(server: string): string {
  return server.trim().replace(/^https?:\/\//i, "").replace(/\/.*$/, "");
}

/**
 * One sign-in, repeated with one more agreed host for as long as the server
 * names another and the reader agrees.
 */
function useSignIn(attempt: (allowedHosts: string[]) => Promise<SetError | null>, onDone: () => void) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [ask, setAsk] = useState<string | null>(null);
  const agreed = useRef<string[]>([]);
  const run = async (hosts: string[]): Promise<void> => {
    agreed.current = hosts;
    setBusy(true);
    setError(null);
    setAsk(null);
    const no = await attempt(hosts);
    setBusy(false);
    if (no === null) onDone();
    else if (no.reason === "host" && no.host && !hosts.includes(no.host)) setAsk(no.host);
    else setError(addressBookRefusal(no));
  };
  return {
    busy,
    error,
    ask,
    start: (hosts: string[] = []) => void run(hosts),
    agree: () => {
      if (ask !== null) void run([...agreed.current, ask]);
    },
    cancel: () => setAsk(null),
  };
}

type SignIn = ReturnType<typeof useSignIn>;

/** What went wrong, what is happening, or the question about another host. */
function SignInStatus({ signIn, server }: { signIn: SignIn; server: string }): JSX.Element | null {
  const { ask, busy, error } = signIn;
  if (ask !== null) {
    return (
      <ConfirmDialog
        title={t("addressBooks.host.title", { host: ask })}
        body={t("addressBooks.host.body", { server: hostOf(server), host: ask })}
        confirmLabel={t("addressBooks.host.agree")}
        busy={busy}
        onConfirm={signIn.agree}
        onCancel={signIn.cancel}
      />
    );
  }
  if (error !== null) {
    return (
      <p className="banner banner-warn" role="alert">
        {error}
      </p>
    );
  }
  return busy ? (
    <p className="field-hint" role="status">
      {t("addressBooks.connecting")}
    </p>
  ) : null;
}

function PasswordField({ value, onChange, disabled }: { value: string; onChange: (v: string) => void; disabled: boolean }): JSX.Element {
  const hint = useId();
  return (
    <div className="field">
      <label className="field">
        <span className="field-label">{t("addressBooks.password")}</span>
        <input
          className="text-input"
          type="password"
          required
          value={value}
          onChange={(e) => onChange(e.target.value)}
          autoComplete="new-password"
          aria-describedby={hint}
          disabled={disabled}
        />
      </label>
      <span id={hint} className="field-hint">
        {t("addressBooks.password.hint")}
      </span>
    </div>
  );
}

function ConnectForm({ api, onConnected }: { api: AddressBooksApi; onConnected: () => void }): JSX.Element {
  const [server, setServer] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const serverHint = useId();
  const signIn = useSignIn(
    (allowedHosts) => api.connectAddressBooks({ serverUrl: server.trim(), username: username.trim(), password, allowedHosts }),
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
      <legend>{t("addressBooks.connect")}</legend>
      <SignInStatus signIn={signIn} server={server} />
      <div className="field">
        <label className="field">
          <span className="field-label">{t("addressBooks.server")}</span>
          <input
            className="text-input"
            type="text"
            inputMode="url"
            required
            value={server}
            onChange={(e) => setServer(e.target.value)}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            aria-describedby={serverHint}
            disabled={signIn.busy}
          />
        </label>
        <span id={serverHint} className="field-hint">
          {t("addressBooks.server.hint")}
        </span>
      </div>
      <label className="field">
        <span className="field-label">{t("addressBooks.username")}</span>
        <input
          className="text-input"
          type="text"
          required
          value={username}
          onChange={(e) => setUsername(e.target.value)}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          disabled={signIn.busy}
        />
      </label>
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

function PasswordForm({ account, api, onDone, onCancel }: { account: AddressBookAccount; api: AddressBooksApi; onDone: () => void; onCancel: () => void }): JSX.Element {
  const [password, setPassword] = useState("");
  const signIn = useSignIn((allowedHosts) => api.updateAddressBookAccount(account.id, { password, allowedHosts }), onDone);
  return (
    <form
      className="setting-subform"
      onSubmit={(e) => {
        e.preventDefault();
        signIn.start(account.allowedHosts);
      }}
    >
      <SignInStatus signIn={signIn} server={account.serverUrl} />
      <PasswordField value={password} onChange={setPassword} disabled={signIn.busy} />
      <div className="sheet-actions">
        <button type="button" className="button button-quiet" onClick={onCancel} disabled={signIn.busy}>
          {t("action.cancel")}
        </button>
        <button type="submit" className="button button-primary" disabled={signIn.busy}>
          {t("addressBooks.passwordSave")}
        </button>
      </div>
    </form>
  );
}

const isGoogle = (a: AddressBookAccount): boolean => hostOf(a.serverUrl) === "www.googleapis.com";

/** What is wrong with an account, or null. */
function accountProblem(a: AddressBookAccount): string | null {
  switch (a.state) {
    case "needsPassword":
      if (isGoogle(a)) return a.mailAccountId ? t("addressBooks.google.needsSignIn") : t("addressBooks.google.noAccount", { username: a.username });
      return t("addressBooks.needsPassword");
    case "needsHost":
      return t("addressBooks.needsHost", { host: a.stateDetail });
    case "error":
      return t("addressBooks.error", { detail: a.stateDetail });
    default:
      return null;
  }
}

/** The lines of a report, leaving out what does not happen. */
export function previewLines(r: AddressBookReport): string[] {
  const lines: [string, number][] = [
    ["addressBooks.preview.new", r.newContacts + r.newWithoutAddress],
    ["addressBooks.preview.linked", r.linked],
    ["addressBooks.preview.keepsName", r.keepsName],
    ["addressBooks.preview.unclear", r.askSeveral + r.askSecond],
    ["addressBooks.preview.groups", r.groups],
    ["addressBooks.preview.unreadable", r.unreadable + r.notFetched],
    ["addressBooks.preview.alreadyHere", r.alreadyHere],
  ];
  return lines.filter(([, n]) => n > 0).map(([key, n]) => tCount(key, n));
}

const PREVIEW_POLL_MS = 3000;

/** Reads the address book on the server, says what importing would do, and asks. */
function ImportPreview({ book, name, api, busy, onImport, onCancel }: { book: AddressBook; name: string; api: AddressBooksApi; busy: boolean; onImport: () => void; onCancel: () => void }): JSX.Element {
  const [preview, setPreview] = useState<AddressBookPreview>({ status: "running", reason: null, report: null });
  const [attempt, setAttempt] = useState(0);
  const title = useId();
  const panel = useRef<HTMLDivElement | null>(null);
  useEffect(() => panel.current?.focus(), []);
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    let stopped = false;
    const ask = async (refresh: boolean): Promise<void> => {
      const p = await api.previewAddressBook(book.id, refresh);
      if (stopped) return;
      setPreview(p ?? { status: "failed", reason: "unreachable", report: null });
      if (p?.status === "running") timer = setTimeout(() => void ask(false), PREVIEW_POLL_MS);
    };
    setPreview({ status: "running", reason: null, report: null });
    void ask(attempt > 0);
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [api, book.id, attempt]);
  const { status, reason, report } = preview;
  const lines = report === null ? [] : previewLines(report);
  return (
    <div className="setting-subform address-book-preview" role="group" aria-labelledby={title} tabIndex={-1} ref={panel}>
      <p id={title} className="field-label">
        {t("addressBooks.preview.title", { name })}
      </p>
      <div role="status">
        {status === "running" ? <p className="field-hint">{t("addressBooks.preview.running", { name })}</p> : null}
        {status === "failed" ? <p className="banner banner-warn">{t(REASONS[reason ?? ""] ?? "addressBooks.failed.other")}</p> : null}
        {status === "done" && lines.length === 0 ? <p>{t("addressBooks.preview.none")}</p> : null}
        {lines.length > 0 ? (
          <ul>
            {lines.map((l) => (
              <li key={l}>{l}</li>
            ))}
          </ul>
        ) : null}
        {status === "done" ? <p className="field-hint">{t("addressBooks.preview.after")}</p> : null}
      </div>
      <div className="sheet-actions">
        <button type="button" className="button" disabled={busy} onClick={onCancel}>
          {t("action.cancel")}
        </button>
        {status === "failed" ? (
          <button type="button" className="button button-primary" onClick={() => setAttempt((n) => n + 1)}>
            {t("addressBooks.preview.retry")}
          </button>
        ) : (
          <button type="button" className="button button-primary" disabled={busy || status !== "done"} onClick={onImport}>
            {t("addressBooks.preview.import")}
          </button>
        )}
      </div>
    </div>
  );
}

const QUESTIONS = 10;
const MAX_QUESTIONS = 50;

const contactName = (c: Contact): string => c.name || c.displayName || c.addresses[0]?.address || t("addressBooks.ask.unnamed");

/** The cards that could belong to more than one person, each with its answers. */
function Questions({ book, api, notify }: { book: AddressBook; api: AddressBooksApi; notify: Notify }): JSX.Element | null {
  const [found, setFound] = useState<{ questions: AddressBookQuestion[]; total: number } | null>(null);
  const [limit, setLimit] = useState(QUESTIONS);
  const [generation, setGeneration] = useState(0);
  const [busy, setBusy] = useState(false);
  const title = useId();
  const heading = useRef<HTMLParagraphElement | null>(null);
  useEffect(() => {
    let cancelled = false;
    void api.addressBookQuestions(book.id, limit).then((r) => {
      if (cancelled) return;
      setBusy(false);
      // A failed read keeps what is on screen.
      if (r !== null) setFound(r);
    });
    return () => {
      cancelled = true;
    };
  }, [api, book.id, limit, generation]);
  if (found === null || found.total === 0) return null;
  const answer = async (q: AddressBookQuestion, contacts: Contact[], done: string): Promise<void> => {
    setBusy(true);
    const no = await api.answerAddressBookQuestion(q.cardId, contacts.map((c) => c.id));
    if (no === null) notify({ kind: "info", message: done });
    else
      notify({
        kind: "error",
        message: t(no === "stateMismatch" || no === "notFound" ? "addressBooks.ask.changed" : no === "notesTooLong" ? "addressBooks.ask.notes" : "addressBooks.failed.other"),
      });
    // The button that had the focus goes away with its card.
    if (no === null) heading.current?.focus();
    setGeneration((g) => g + 1);
  };
  return (
    <div className="setting-subform address-book-preview" role="group" aria-labelledby={title}>
      <p id={title} className="field-label" tabIndex={-1} ref={heading}>
        {tCount("addressBooks.ask.title", found.total)}
      </p>
      <p className="field-hint">{t("addressBooks.ask.body")}</p>
      <ul className="address-book-questions">
        {found.questions.map((q) => {
          const name = q.name || t("addressBooks.ask.unnamed");
          return (
            <li key={q.cardId}>
              <div role="group" aria-label={name}>
                <p className="own-key-heading">{name}</p>
                <p className="own-key-facts">{q.addresses.join(", ")}</p>
                {/* A contact known only by its one address has nothing more to say. */}
                {q.contacts.filter((c) => c.addresses.length !== 1 || contactName(c) !== c.addresses[0]?.address).map((c) => (
                  <p key={c.id} className="field-hint">
                    {c.addresses.length === 0
                      ? t("addressBooks.ask.hasNone", { name: contactName(c) })
                      : t("addressBooks.ask.has", { name: contactName(c), addresses: c.addresses.map((a) => a.address).join(", ") })}
                  </p>
                ))}
                {q.hasOtherCard && q.contacts[0] ? <p className="field-hint">{t("addressBooks.ask.second", { name: contactName(q.contacts[0]) })}</p> : null}
                <div className="own-key-actions">
                  {q.contacts.map((c) => (
                    <button key={c.id} type="button" className="button" disabled={busy} onClick={() => void answer(q, [c], t("addressBooks.ask.joined", { name: contactName(c) }))}>
                      {t("addressBooks.ask.join", { name: contactName(c) })}
                    </button>
                  ))}
                  {q.contacts.length > 1 ? (
                    <button type="button" className="button" disabled={busy} onClick={() => void answer(q, q.contacts, t("addressBooks.ask.merged", { name: contactName(q.contacts[0]!) }))}>
                      {t("addressBooks.ask.all")}
                    </button>
                  ) : null}
                  <button type="button" className="button" disabled={busy} onClick={() => void answer(q, [], t("addressBooks.ask.added"))}>
                    {t("addressBooks.ask.new")}
                  </button>
                </div>
              </div>
            </li>
          );
        })}
      </ul>
      {found.total > found.questions.length && limit < MAX_QUESTIONS ? (
        <div className="sheet-actions">
          <button type="button" className="button" disabled={busy} onClick={() => setLimit((n) => n + QUESTIONS)}>
            {t("addressBooks.ask.more")}
          </button>
        </div>
      ) : null}
    </div>
  );
}

function Account({ account, books, api, reload, notify }: { account: AddressBookAccount; books: AddressBook[]; api: AddressBooksApi; reload: () => void; notify: Notify }): JSX.Element {
  const [form, setForm] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [removeImported, setRemoveImported] = useState(false);
  const removeHint = useId();
  const [busy, setBusy] = useState(false);
  const [previewing, setPreviewing] = useState<string | null>(null);
  const change = async (what: Promise<SetError | null>, done?: string): Promise<void> => {
    setBusy(true);
    const no = await what;
    setBusy(false);
    setConfirming(false);
    setPreviewing(null);
    if (no !== null) notify({ kind: "error", message: addressBookRefusal(no) });
    else if (done) notify({ kind: "info", message: done });
    reload();
  };
  // A stored password may be used on a new host only while the account waits for
  // that very host, so agreeing here needs no password.
  const signIn = useSignIn((allowedHosts) => api.updateAddressBookAccount(account.id, { allowedHosts }), reload);
  const problem = accountProblem(account);
  const google = isGoogle(account);
  const mailAccount = account.mailAccountId ?? null;
  const signInToGoogle = async (id: string): Promise<void> => {
    setBusy(true);
    const no = await allowGoogleContacts(api, id);
    if (no === null) return; // the page is leaving
    setBusy(false);
    notify({ kind: "error", message: no });
  };
  return (
    <li className="own-key address-book-account">
      <p className="own-key-heading">{account.name}</p>
      <p className="own-key-facts">{google ? t("addressBooks.google.as", { username: account.username }) : t("addressBooks.as", { server: hostOf(account.serverUrl), username: account.username })}</p>
      {problem ? (
        <p className="own-key-facts">
          <span className="is-warn">{problem}</span>
        </p>
      ) : null}
      <SignInStatus signIn={signIn} server={account.serverUrl} />
      {books.length === 0 ? (
        <p className="field-hint">{t("addressBooks.empty")}</p>
      ) : (
        <ul className="remote-allow-list" aria-label={t("addressBooks.list", { name: account.name })}>
          {books.map((b) => {
            const name = b.name === "" ? t("addressBooks.unnamed") : b.name;
            return (
              <li key={b.id} className="remote-allow">
                <label className="checkbox">
                  <input
                    type="checkbox"
                    checked={b.syncEnabled || previewing === b.id}
                    disabled={busy}
                    onChange={(e) => {
                      if (b.syncEnabled) void change(api.setAddressBookSync(b.id, false));
                      else setPreviewing(e.target.checked ? b.id : null);
                    }}
                  />
                  <span>{t("addressBooks.sync", { name })}</span>
                </label>
                {b.isReadOnly ? <span className="remote-allow-kind">{t("addressBooks.readOnly")}</span> : null}
                {b.syncEnabled && b.state === "error" ? <span className="remote-allow-kind is-warn">{t("addressBooks.bookError", { detail: b.stateDetail })}</span> : null}
                {previewing === b.id && !b.syncEnabled ? (
                  <ImportPreview
                    book={b}
                    name={name}
                    api={api}
                    busy={busy}
                    onImport={() => void change(api.setAddressBookSync(b.id, true), t("addressBooks.preview.started", { name }))}
                    onCancel={() => setPreviewing(null)}
                  />
                ) : null}
                {b.syncEnabled ? <Questions book={b} api={api} notify={notify} /> : null}
                {b.syncEnabled && b.state === "paused" ? (
                  <div className="setting-subform address-book-preview" role="group" aria-label={name}>
                    <p className="is-warn">{tCount("addressBooks.paused", b.missingCards)}</p>
                    <p className="field-hint">{t("addressBooks.paused.body")}</p>
                    <div className="sheet-actions">
                      <button type="button" className="button" disabled={busy} onClick={() => void change(api.removeMissingCards(b.id, 0))}>
                        {t("addressBooks.paused.again")}
                      </button>
                      <button type="button" className="button button-primary" disabled={busy} onClick={() => void change(api.removeMissingCards(b.id, b.missingCards))}>
                        {t("addressBooks.paused.remove")}
                      </button>
                    </div>
                  </div>
                ) : null}
              </li>
            );
          })}
        </ul>
      )}
      {form ? (
        <PasswordForm
          account={account}
          api={api}
          onCancel={() => setForm(false)}
          onDone={() => {
            setForm(false);
            notify({ kind: "info", message: t("addressBooks.passwordSaved", { name: account.name }) });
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
          {google ? (
            problem !== null && mailAccount !== null ? (
              <button type="button" className="button button-primary" disabled={busy} aria-label={t("addressBooks.google.signInFor", { name: account.name })} onClick={() => void signInToGoogle(mailAccount)}>
                {t("addressBooks.google.signIn")}
              </button>
            ) : null
          ) : (
            <button type="button" className="button" aria-label={t("addressBooks.changePasswordFor", { name: account.name })} onClick={() => setForm(true)}>
              {t("addressBooks.changePassword")}
            </button>
          )}
          <button type="button" className="button" aria-label={t("addressBooks.disconnectFor", { name: account.name })} onClick={() => {
            setRemoveImported(false);
            setConfirming(true);
          }}>
            {t("addressBooks.disconnect")}
          </button>
        </div>
      )}
      {confirming ? (
        <ConfirmDialog
          title={t("addressBooks.disconnect.title", { name: account.name })}
          body={t(google ? "addressBooks.google.disconnect.body" : "addressBooks.disconnect.body")}
          confirmLabel={t("addressBooks.disconnect.confirm")}
          busy={busy}
          onConfirm={() => void change(api.disconnectAddressBooks(account.id, removeImported), t("addressBooks.disconnected", { name: account.name }))}
          onCancel={() => setConfirming(false)}
        >
          <label className="checkbox">
            <input type="checkbox" checked={removeImported} onChange={(e) => setRemoveImported(e.target.checked)} aria-describedby={removeHint} />
            <span>{t("addressBooks.disconnect.remove")}</span>
          </label>
          <p id={removeHint} className="field-hint">
            {t("addressBooks.disconnect.remove.hint")}
          </p>
        </ConfirmDialog>
      ) : null}
    </li>
  );
}

/** Leaves for Google to allow the contacts too; the sentence to show when it can't. */
async function allowGoogleContacts(api: AddressBooksApi, mailAccount: string): Promise<string | null> {
  const err = await startOAuth(api, "google", mailAccount, undefined, true);
  return err === null ? null : startErrorText(err, "google");
}

/** The sign-in result that was acted on, so that coming back to Settings later in
 * the same visit doesn't do it again. */
let finished: OAuthReturn | null = null;

/** Adds the contacts the person has just allowed at Google. */
export function useGoogleContactsReturn(api: AddressBooksApi, sessionReady: boolean, reload: () => void, notify: Notify): void {
  useEffect(() => {
    if (!sessionReady) return;
    const back = takeOAuthReturn();
    if (back === null || back === finished || back.code !== "contacts_allowed" || back.account === null) return;
    finished = back;
    void api.connectGoogleContacts(back.account).then((no) => {
      notify(no === null ? { kind: "info", message: t("addressBooks.google.added") } : { kind: "error", message: addressBookRefusal(no) });
      reload();
    });
  }, [api, sessionReady, reload, notify]);
}

/** One button for each connected Google account whose contacts aren't here. */
function GoogleContacts({ accounts, api, reload, notify }: { accounts: MailAccount[]; api: AddressBooksApi; reload: () => void; notify: Notify }): JSX.Element {
  const [busy, setBusy] = useState(false);
  const [ask, setAsk] = useState<MailAccount | null>(null);
  const [error, setError] = useState<string | null>(null);
  const address = (a: MailAccount): string => a.authAddress ?? a.name;
  const add = async (a: MailAccount): Promise<void> => {
    setBusy(true);
    setError(null);
    const no = await api.connectGoogleContacts(a.id);
    setBusy(false);
    if (no === null) {
      notify({ kind: "info", message: t("addressBooks.google.added") });
      reload();
    } else if (no.reason === "permission" || no.reason === "password") setAsk(a);
    else setError(addressBookRefusal(no));
  };
  const allow = async (a: MailAccount): Promise<void> => {
    setBusy(true);
    const no = await allowGoogleContacts(api, a.id);
    if (no === null) return; // the page is leaving
    setBusy(false);
    setAsk(null);
    setError(no);
  };
  return (
    <fieldset className="menu-group">
      <legend>{t("addressBooks.google")}</legend>
      <p className="field-hint">{t("addressBooks.google.hint")}</p>
      {error !== null ? (
        <p className="banner banner-warn" role="alert">
          {error}
        </p>
      ) : null}
      {busy && ask === null ? (
        <p className="field-hint" role="status">
          {t("addressBooks.google.adding")}
        </p>
      ) : null}
      <div className="own-key-actions">
        {accounts.map((a) => (
          <button key={a.id} type="button" className="button" disabled={busy} onClick={() => void add(a)}>
            {t("addressBooks.google.add", { address: address(a) })}
          </button>
        ))}
      </div>
      {ask !== null ? (
        <ConfirmDialog
          title={t("addressBooks.google.ask.title")}
          body={t("addressBooks.google.ask.body", { address: address(ask) })}
          confirmLabel={t("oauth.dialog.continue", { provider: t("oauth.provider.google") })}
          busy={busy}
          onConfirm={() => void allow(ask)}
          onCancel={() => setAsk(null)}
        />
      ) : null}
    </fieldset>
  );
}

export function AddressBooksBody({ reading, reload, api, notify, mailAccounts = [] }: { reading: AddressBooksReading; reload: () => void; api: AddressBooksApi; notify: Notify; mailAccounts?: MailAccount[] }): JSX.Element {
  if (reading.kind === "unavailable") return <p className="field-hint">{t("addressBooks.unavailableLong")}</p>;
  if (reading.kind === "asking") return <p className="field-hint">{t("addressBooks.asking")}</p>;
  if (reading.kind === "unread") return <p className="field-hint">{t("addressBooks.unread")}</p>;
  const google = api.hasGoogleContacts()
    ? mailAccounts.filter((m) => m.authProvider === "google" && m.authState === "active" && !reading.accounts.some((a) => a.mailAccountId === m.id))
    : [];
  return (
    <div className="address-books">
      <p className="field-hint">{t("addressBooks.intro")}</p>
      {reading.accounts.length > 0 ? <LostEdits api={api} contact={null} onMessage={(message, kind) => notify({ kind: kind ?? "info", message })} /> : null}
      {reading.accounts.length > 0 ? (
        <ul className="own-key-list">
          {reading.accounts.map((a) => (
            <Account key={a.id} account={a} books={reading.books.filter((b) => b.addressBookAccountId === a.id)} api={api} reload={reload} notify={notify} />
          ))}
        </ul>
      ) : null}
      {reading.accounts.length > 0 ? <DeletedCards api={api} books={reading.books} onMessage={(message, kind) => notify({ kind: kind ?? "info", message })} /> : null}
      {google.length > 0 ? <GoogleContacts accounts={google} api={api} reload={reload} notify={notify} /> : null}
      <ConnectForm
        api={api}
        onConnected={() => {
          notify({ kind: "info", message: t("addressBooks.connected") });
          reload();
        }}
      />
    </div>
  );
}
