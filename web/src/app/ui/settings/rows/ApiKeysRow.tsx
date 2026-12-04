// SPDX-License-Identifier: AGPL-3.0-only

// API KEYS AND AI TOOLS (#49, ADR-042, ADR-044).
//
// The row has the Keys row's four states (rows/KeysRow.tsx), for the same
// reason: `urn:mailroom:apikeys` may be absent, and a server that cannot be
// asked has not said you have no keys.
//
//   capability absent → "not available on this server"
//   still asking      → no facts (a number nobody has read is not a zero)
//   asked             → the requests waiting for approval FIRST (they are
//                       the only thing here with a deadline), then the keys,
//                       then Create, then "Connect an AI tool"
//   a key's detail    → `#/settings/api-keys/<id>` (apikeys/KeyDetail.tsx)
//
// OAuth APPS (ADR-050) are the same rows with `kind: "oauth"`. They are listed
// apart, as "Connected apps" and visibly not keys (they have no token), and open
// the same detail. Below them, the apps the person registers by hand.
//
// Keys are not JMAP-synced objects (ADR-042 §1): the list is read when the row
// opens and again after every change made here.

import { SettingsLink } from "../SettingsLink";
import { useCallback, useEffect, useState } from "react";
import type { JSX } from "react";

import type { ApiKey, Id, PendingAction } from "../../../../core/jmap/types";
import { t, tCount } from "../../../i18n";
import { keyDateLong } from "../../../../core/userKeys";
import type { StateFact } from "../SettingsRow";
import type { ApiKeysApi } from "../apikeys/api";
import { CreateKeyDialog } from "../apikeys/CreateKeyDialog";
import { KeyDetail } from "../apikeys/KeyDetail";
import { appIdentityText, keyState, limitsText, restrictionText, scopeSummary, splitKeysAndApps, usageText } from "../apikeys/model";
import { ManualClients } from "../apikeys/ManualClients";
import { PendingList } from "../apikeys/PendingList";
import { SetupGuide } from "../apikeys/SetupGuide";
import { Untrusted } from "../apikeys/Untrusted";

export type ApiKeysReading = { kind: "unavailable" } | { kind: "asking" } | { kind: "loaded"; keys: ApiKey[] };

/** Reads the keys once the session has landed (KeysRow's gate), and on reload(). */
export function useApiKeys(api: ApiKeysApi, sessionReady: boolean): { reading: ApiKeysReading; reload: () => void } {
  const [reading, setReading] = useState<ApiKeysReading>({ kind: "asking" });
  const [generation, setGeneration] = useState(0);
  useEffect(() => {
    if (!sessionReady) return;
    if (api.capability() === null) {
      setReading({ kind: "unavailable" });
      return;
    }
    let cancelled = false;
    void api.list().then((keys) => {
      if (!cancelled) setReading(keys === null ? { kind: "unavailable" } : { kind: "loaded", keys });
    });
    return () => {
      cancelled = true;
    };
  }, [api, sessionReady, generation]);
  const reload = useCallback(() => setGeneration((g) => g + 1), []);
  return { reading, reload };
}

/** The state line: `2 active · 1 suspended · 3 waiting for approval`. */
export function apiKeysFacts(reading: ApiKeysReading, waiting: readonly PendingAction[] | null): StateFact[] {
  if (reading.kind === "unavailable") return [{ text: t("apiKeys.unavailable") }];
  if (reading.kind === "asking") return [];
  const live = reading.keys.filter((k) => !k.revokedAt);
  const facts: StateFact[] = [];
  if (live.length === 0) facts.push({ text: t("apiKeys.state.none") });
  const active = live.filter((k) => !k.suspendedAt).length;
  const suspended = live.length - active;
  if (active > 0) facts.push({ text: tCount("apiKeys.state.activeCount", active) });
  if (suspended > 0) facts.push({ text: tCount("apiKeys.state.suspendedCount", suspended), tone: "warn" });
  if (waiting && waiting.length > 0) facts.push({ text: tCount("apiKeys.state.waiting", waiting.length), tone: "warn" });
  return facts;
}

export function ApiKeysBody({
  reading,
  reload,
  api,
  waiting,
  refreshPending,
  accounts,
  apiKeyId,
  openKey,
  origin,
}: {
  reading: ApiKeysReading;
  reload: () => void;
  api: ApiKeysApi;
  waiting: readonly PendingAction[] | null;
  refreshPending: () => void;
  accounts: readonly { id: Id; name: string }[];
  /** The key whose detail is open, from the route. */
  apiKeyId: Id | null;
  /** Navigate to a key's detail (null: back to the list). */
  openKey: (id: Id | null) => void;
  origin: string;
}): JSX.Element {
  const [creating, setCreating] = useState(false);
  const [done, setDone] = useState("");
  const names = new Map(accounts.map((a) => [a.id, a.name] as const));

  // Re-read the waiting list when the row opens, rather than waiting out the
  // banner's poll: the person came here to decide.
  useEffect(() => {
    refreshPending();
    // Once per opening of the row.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  if (reading.kind === "unavailable") return <p className="field-hint">{t("apiKeys.unavailableLong")}</p>;
  if (reading.kind === "asking") return <p className="field-hint">{t("apiKeys.asking")}</p>;

  if (apiKeyId) {
    const k = reading.keys.find((x) => x.id === apiKeyId);
    if (!k) {
      return (
        <div className="apikeys-page">
          <p>{t("apiKeys.detail.missing")}</p>
          <SettingsLink to={{ page: "settings", section: "api-keys" }}>
            ‹ {t("apiKeys.detail.back")}
          </SettingsLink>
        </div>
      );
    }
    return (
      <div className="apikeys-page">
        <KeyDetail keyItem={k} api={api} accountNames={names} origin={origin} onChanged={reload} />
      </div>
    );
  }

  const { keys, apps } = splitKeysAndApps(reading.keys);
  const live = keys.filter((k) => !k.revokedAt);
  const revoked = keys.filter((k) => k.revokedAt);
  const liveApps = apps.filter((k) => !k.revokedAt);
  const revokedApps = apps.filter((k) => k.revokedAt);

  return (
    <div className="apikeys-page setting-blocks">
      <section className="setting-block" aria-labelledby="apikeys-pending-h">
      <h4 id="apikeys-pending-h">{t("apiKeys.pending.heading")}</h4>
      {waiting === null ? (
        <p className="field-hint">{t("apiKeys.pending.asking")}</p>
      ) : (
        <PendingList waiting={waiting} api={api} onDecided={refreshPending} />
      )}
      </section>

      <section className="setting-block" aria-labelledby="apikeys-list-h">
      <h4 id="apikeys-list-h">{t("apiKeys.list.heading")}</h4>
      <p className="setting-done" role="status">
        {done}
      </p>
      {live.length === 0 ? <p className="field-hint">{t("apiKeys.list.none")}</p> : null}
      <ul className="own-key-list apikey-list">
        {live.map((k) => (
          <KeyItem key={k.id} k={k} names={names} onOpen={() => openKey(k.id)} />
        ))}
      </ul>
      <div className="own-key-actions">
        <button type="button" className="button button-primary" onClick={() => setCreating(true)}>
          {t("apiKeys.create.open")}
        </button>
      </div>
      {revoked.length > 0 ? (
        // ON SCREEN, WITH ITS COUNT (v1.105 beta 4): these were behind a <details>.
        <div className="apikey-revoked">
          <h5 className="apikey-revoked-heading">{tCount("apiKeys.list.revoked", revoked.length)}</h5>
          <ul className="own-key-list apikey-list">
            {revoked.map((k) => (
              <KeyItem key={k.id} k={k} names={names} onOpen={() => openKey(k.id)} />
            ))}
          </ul>
        </div>
      ) : null}
      </section>

      <section className="setting-block" aria-labelledby="apikeys-apps-h">
      <h4 id="apikeys-apps-h">{t("apiKeys.apps.heading")}</h4>
      <p className="field-hint">{t("apiKeys.apps.intro")}</p>
      {liveApps.length === 0 ? <p className="field-hint">{t("apiKeys.apps.none")}</p> : null}
      <ul className="own-key-list apikey-list apikey-app-list">
        {liveApps.map((k) => (
          <AppItem key={k.id} k={k} names={names} onOpen={() => openKey(k.id)} />
        ))}
      </ul>
      {revokedApps.length > 0 ? (
        <div className="apikey-revoked">
          <h5 className="apikey-revoked-heading">{tCount("apiKeys.apps.revoked", revokedApps.length)}</h5>
          <ul className="own-key-list apikey-list apikey-app-list">
            {revokedApps.map((k) => (
              <AppItem key={k.id} k={k} names={names} onOpen={() => openKey(k.id)} />
            ))}
          </ul>
        </div>
      ) : null}
      </section>

      <section className="setting-block">
      <ManualClients api={api} />
      </section>

      <section className="setting-block setting-span" aria-labelledby="apikeys-setup-h">
      <h4 id="apikeys-setup-h">{t("apiKeys.setup.heading")}</h4>
      <SetupGuide origin={origin} token={null} scopes={null} />
      </section>

      {creating ? (
        <CreateKeyDialog
          api={api}
          accounts={accounts}
          origin={origin}
          onCreated={(key) => {
            setDone(t("apiKeys.create.done", { name: key.name }));
            reload();
          }}
          onClose={() => setCreating(false)}
        />
      ) : null}
    </div>
  );
}

/** A connected app: not a key, so no hint and no token, and it says who the app is. */
function AppItem({ k, names, onOpen }: { k: ApiKey; names: ReadonlyMap<Id, string>; onOpen: () => void }): JSX.Element {
  const state = keyState(k);
  const usage = usageText(k);
  return (
    <li className="own-key apikey-item apikey-app">
      <p className="own-key-heading">
        <Untrusted text={k.name} /> <span className="apikey-app-badge">{t("apiKeys.apps.badge")}</span>
      </p>
      {k.oauthClient ? (
        <p className="own-key-facts">
          <span>{appIdentityText(k.oauthClient)}</span>
          {" · "}
          <span>
            {t("apiKeys.apps.returns")} <Untrusted text={k.oauthClient.redirectHost} />
          </span>
        </p>
      ) : null}
      <p className="own-key-facts">
        <span>{scopeSummary(k.scopes)}</span>
        {" · "}
        <span>{restrictionText(k.accountIds, names)}</span>
        {" · "}
        <span>{limitsText(k)}</span>
        {" · "}
        <span className={state.kind === "active" ? undefined : "is-warn"}>
          {state.kind === "active"
            ? t("apiKeys.state.active")
            : state.kind === "revoked"
              ? t("apiKeys.state.revokedShort", { when: keyDateLong(state.at) })
              : t("apiKeys.state.suspendedShort", { reason: state.reason ?? t("apiKeys.state.noReason") })}
        </span>
      </p>
      <p className="own-key-facts field-hint">
        {t("apiKeys.apps.created", { when: keyDateLong(k.createdAt) })}
        {" · "}
        {k.lastUsedAt ? t("apiKeys.lastUsed", { when: keyDateLong(k.lastUsedAt) }) : t("apiKeys.neverUsed")}
        {usage ? ` · ${usage}` : null}
      </p>
      <div className="own-key-actions">
        <button type="button" className="button" onClick={onOpen} aria-label={t("apiKeys.list.openFor", { name: k.name })}>
          {t("apiKeys.list.open")}
        </button>
      </div>
    </li>
  );
}

function KeyItem({ k, names, onOpen }: { k: ApiKey; names: ReadonlyMap<Id, string>; onOpen: () => void }): JSX.Element {
  const state = keyState(k);
  const usage = usageText(k);
  return (
    <li className="own-key apikey-item">
      <p className="own-key-heading">
        {k.name} {k.tokenHint ? <code className="apikey-hint">{k.tokenHint}…</code> : null}
      </p>
      <p className="own-key-facts">
        <span>{scopeSummary(k.scopes)}</span>
        {" · "}
        <span>{restrictionText(k.accountIds, names)}</span>
        {" · "}
        <span className={state.kind === "active" ? undefined : "is-warn"}>
          {state.kind === "active"
            ? t("apiKeys.state.active")
            : state.kind === "revoked"
              ? t("apiKeys.state.revokedShort", { when: keyDateLong(state.at) })
              : t("apiKeys.state.suspendedShort", { reason: state.reason ?? t("apiKeys.state.noReason") })}
        </span>
      </p>
      <p className="own-key-facts field-hint">
        {k.lastUsedAt ? t("apiKeys.lastUsed", { when: keyDateLong(k.lastUsedAt) }) : t("apiKeys.neverUsed")}
        {usage ? ` · ${usage}` : null}
      </p>
      <div className="own-key-actions">
        <button type="button" className="button" onClick={onOpen} aria-label={t("apiKeys.list.openFor", { name: k.name })}>
          {t("apiKeys.list.open")}
        </button>
      </div>
    </li>
  );
}
