// SPDX-License-Identifier: AGPL-3.0-only

// SETTINGS → AI HELP (ADR-068): whether a language model may be asked about mail, and
// which one. It exists only on a server whose operator set one up (SettingsRoute).
//
// What is sent and what never is stands on the page before anything can be turned on.
// A model at an outside company also needs an answer to a question that names the
// company's host, because mail that went there cannot be called back.

import { useCallback, useEffect, useState } from "react";
import type { JSX } from "react";

import type { AIHelp, AIProvider } from "@mailroom/client-core/jmap";
import { keyDateLong } from "@mailroom/client-core/mail";
import { formatNumber } from "../../../format";
import { t } from "../../../i18n";
import { ConfirmDialog } from "../../desk/ConfirmDialog";
import { SettingsLink } from "../SettingsLink";
import type { StateFact } from "../SettingsRow";

export interface AIHelpApi {
  aiProviders(): AIProvider[] | null;
  aiHelp(): Promise<AIHelp | null>;
  aiHelpOn(p: AIProvider): Promise<AIHelp | null>;
  aiHelpOff(): Promise<AIHelp | null>;
}

export type AIHelpReading = { kind: "asking" } | { kind: "failed" } | { kind: "loaded"; help: AIHelp };

export function useAIHelp(
  api: AIHelpApi,
  sessionReady: boolean,
): { reading: AIHelpReading; change: (h: AIHelp) => void } {
  const [reading, setReading] = useState<AIHelpReading>({ kind: "asking" });
  useEffect(() => {
    if (!sessionReady || api.aiProviders() === null) return;
    let live = true;
    void api.aiHelp().then((help) => {
      if (live) setReading(help === null ? { kind: "failed" } : { kind: "loaded", help });
    });
    return () => {
      live = false;
    };
  }, [api, sessionReady]);
  const change = useCallback((help: AIHelp) => setReading({ kind: "loaded", help }), []);
  return { reading, change };
}

export function aiHelpFacts(r: AIHelpReading): StateFact[] {
  if (r.kind !== "loaded") return [];
  const { provider, askAgain } = r.help;
  if (askAgain) return [{ text: t("aiHelp.state.askAgain"), tone: "warn" }];
  return [{ text: t(provider ? "aiHelp.state.on" : "aiHelp.state.off") }];
}

function stateText({ provider, askAgain }: AIHelp): string {
  if (provider === null) return t("aiHelp.off");
  return t(askAgain ? "aiHelp.askAgain" : "aiHelp.on", { name: provider.name, date: keyDateLong(provider.agreedAt) });
}

export function AIHelpBody({
  providers,
  reading,
  change,
  client,
}: {
  providers: readonly AIProvider[];
  reading: AIHelpReading;
  change: (h: AIHelp) => void;
  client: AIHelpApi;
}): JSX.Element {
  const [asking, setAsking] = useState<AIProvider | null>(null);
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState<{ text: string; failed: boolean } | null>(null);

  const run = async (call: Promise<AIHelp | null>, done: string): Promise<void> => {
    setBusy(true);
    const help = await call;
    setBusy(false);
    setAsking(null);
    if (help !== null) change(help);
    setSaid(help === null ? { text: t("aiHelp.changeFailed"), failed: true } : { text: done, failed: false });
  };
  const turnOn = (p: AIProvider): void => void run(client.aiHelpOn(p), t("aiHelp.turnedOn"));

  const help = reading.kind === "loaded" ? reading.help : null;
  const current = help !== null && !help.askAgain ? (help.provider?.name ?? null) : null;
  return (
    <div className="ai-help">
      <p>{t("aiHelp.about")}</p>
      {reading.kind === "asking" ? <p className="field-hint">{t("aiHelp.asking")}</p> : null}
      {reading.kind === "failed" ? (
        <p className="banner banner-warn" role="alert">
          {t("aiHelp.failed")}
        </p>
      ) : null}
      {help !== null ? (
        <>
          <p className={help.askAgain ? "banner banner-warn" : "ai-help-state"}>{stateText(help)}</p>
          {help.provider !== null ? (
            <p>
              <button type="button" className="button" disabled={busy} onClick={() => void run(client.aiHelpOff(), t("aiHelp.turnedOff"))}>
                {t("aiHelp.turnOff")}
              </button>
            </p>
          ) : null}
          <p className="field-hint">{t("aiHelp.used", { used: formatNumber(help.tokensUsed), limit: formatNumber(help.tokenLimit) })}</p>
        </>
      ) : null}
      <p role={said?.failed ? "alert" : "status"} className="ai-help-said">
        {said?.text ?? ""}
      </p>

      <h3>{t("aiHelp.sent.heading")}</h3>
      <ul>
        <li>{t("aiHelp.sent.text")}</li>
        <li>{t("aiHelp.sent.links")}</li>
      </ul>
      <h3>{t("aiHelp.notSent.heading")}</h3>
      <ul>
        <li>{t("aiHelp.notSent.encrypted")}</li>
        <li>{t("aiHelp.notSent.attachments")}</li>
        <li>{t("aiHelp.notSent.hidden")}</li>
        <li>{t("aiHelp.notSent.other")}</li>
      </ul>
      <p>{t("aiHelp.answers")}</p>

      <h3>{t("aiHelp.choose")}</h3>
      <ul className="ai-help-models">
        {providers.map((p) => (
          <li key={p.name}>
            <strong>{p.name}</strong>
            <span>{t(p.isExternal ? "aiHelp.outside" : "aiHelp.local", { host: p.host })}</span>
            <span className="field-hint">{t("aiHelp.model", { model: p.model })}</span>
            {p.name === current ? (
              <span className="ai-help-in-use">{t("aiHelp.inUse")}</span>
            ) : (
              <button
                type="button"
                className="button"
                disabled={busy || help === null}
                onClick={() => {
                  setSaid(null);
                  if (p.isExternal) setAsking(p);
                  else turnOn(p);
                }}
              >
                {t("aiHelp.turnOn", { name: p.name })}
              </button>
            )}
          </li>
        ))}
      </ul>
      <p className="setting-activity-link">
        <SettingsLink to={{ page: "settings", section: "activity" }}>{t("aiHelp.activity")}</SettingsLink>
      </p>
      {asking !== null ? (
        <ConfirmDialog
          title={t("aiHelp.agree.title", { host: asking.host })}
          body={t("aiHelp.agree.body", { name: asking.name, host: asking.host })}
          confirmLabel={t("aiHelp.agree.confirm")}
          busy={busy}
          onConfirm={() => turnOn(asking)}
          onCancel={() => setAsking(null)}
        />
      ) : null}
    </div>
  );
}
