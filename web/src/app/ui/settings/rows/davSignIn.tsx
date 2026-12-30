// SPDX-License-Identifier: AGPL-3.0-only

// SIGNING IN TO A SERVER for address books (#339) or calendars (#15), which are often the
// same server. A server can send Mailroom to another host; nothing has been sent there
// until the reader agrees.

import { useId, useRef, useState } from "react";
import type { JSX } from "react";

import type { SetError } from "@mailroom/client-core/jmap";
import { t } from "../../../i18n";
import { ConfirmDialog } from "../../desk/ConfirmDialog";

/** The host name in what the reader typed, for a sentence. */
export function hostOf(server: string): string {
  return server.trim().replace(/^https?:\/\//i, "").replace(/\/.*$/, "");
}

/**
 * One sign-in, repeated with one more agreed host for as long as the server
 * names another and the reader agrees.
 */
export function useSignIn(refusal: (e: SetError) => string, attempt: (allowedHosts: string[]) => Promise<SetError | null>, onDone: () => void) {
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
    else setError(refusal(no));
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

export type SignIn = ReturnType<typeof useSignIn>;

/** What went wrong, what is happening, or the question about another host. */
export function SignInStatus({ signIn, server, busyText }: { signIn: SignIn; server: string; busyText?: string }): JSX.Element | null {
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
      {busyText ?? t("addressBooks.connecting")}
    </p>
  ) : null;
}

export function PasswordField({ value, onChange, disabled }: { value: string; onChange: (v: string) => void; disabled: boolean }): JSX.Element {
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
