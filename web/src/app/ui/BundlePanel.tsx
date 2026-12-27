// SPDX-License-Identifier: AGPL-3.0-only

// "BUNDLE MAIL LIKE THIS" AND "STOP BUNDLING", IN THE MESSAGE VIEW (ADR-065).
//
// The two verbs sit in the pane itself, as visible labeled buttons, beside
// Unsubscribe: like it they are about the SENDER, not about this message.
//
// ADDING IS TWO STEPS AND THE SECOND ONE ASKS. The first adds the sender or list
// to a bundle (a new one or an existing one). That changes where FUTURE mail
// goes. Mail already in the mailbox moves only when the person says so, with the
// count first ("Move the 34 earlier messages too?", Area/previewMemberMove), the
// same rule block and the clean-up assistant follow. The move carries the count
// that was shown (`expectMove`); if the count has changed since, the server moves
// nothing, and this says so and asks again with the new count.
//
// THE MEMBER IS KEYED AS THE SERVER KEYS IT (client-core bundles.ts): the
// message's list when it has one, else its From address.

import { useEffect, useState } from "react";
import type { JSX } from "react";

import { matchMember, memberKeyOf } from "@mailroom/client-core/mail";
import type { AreaMember, AreaMemberMovePreview, Id } from "@mailroom/client-core/jmap";
import type { EffectiveEmail } from "@mailroom/client-core/sync";

import { t, tCount } from "../i18n";
import { useApp, useMailState } from "../state";
import { bundleRefusalText } from "./bundleText";

type Phase =
  | { kind: "idle" }
  | { kind: "picking" }
  | { kind: "working" }
  | { kind: "move"; areaId: Id; member: AreaMember; preview: AreaMemberMovePreview; stale: boolean };

const NEW = "";

export function BundlePanel({ email }: { email: EffectiveEmail }): JSX.Element | null {
  const { actions, pushToast } = useApp();
  const state = useMailState();
  const [phase, setPhase] = useState<Phase>({ kind: "idle" });
  const [chosen, setChosen] = useState<string>(NEW);
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);

  // A different message is a different sender: nothing half-done carries over.
  useEffect(() => {
    setPhase({ kind: "idle" });
    setError(null);
    setName("");
  }, [email.id]);

  const key = memberKeyOf({ listId: email.listId ?? null, fromEmail: email.from?.[0]?.email ?? null });
  const bundles = Object.values(state.areas)
    .filter((a) => a.presentation === "bundle")
    .sort((a, b) => (a.position !== b.position ? a.position - b.position : a.id.localeCompare(b.id)));
  if (!key) return null;

  const holding = bundles.find((a) => matchMember({ listId: email.listId ?? null, fromEmail: email.from?.[0]?.email ?? null }, a.members ?? []));
  const heldAs = holding
    ? matchMember({ listId: email.listId ?? null, fromEmail: email.from?.[0]?.email ?? null }, holding.members ?? [])
    : null;
  const sender = key.key;

  const askToMove = async (areaId: Id, member: AreaMember, stale: boolean): Promise<void> => {
    const preview = await actions.previewMemberMove(areaId, member);
    if (preview && preview.move > 0) {
      setPhase({ kind: "move", areaId, member, preview, stale });
      return;
    }
    setPhase({ kind: "idle" });
    if (stale) pushToast({ kind: "info", message: t("bundle.move.none") });
  };

  const add = (): void => {
    const creating = chosen === NEW;
    setPhase({ kind: "working" });
    setError(null);
    void (async () => {
      const res = creating
        ? await actions.createBundle(name, key)
        : await actions.setBundleMember(chosen, key, true);
      if (!res.ok) {
        setError(bundleRefusalText(res.refusal));
        setPhase({ kind: "picking" });
        return;
      }
      const areaId = creating ? res.area?.id : chosen;
      const areaName = creating ? name.trim() : (state.areas[chosen]?.name ?? "");
      pushToast({ kind: "info", message: t("bundle.added", { sender, name: areaName }) });
      setName("");
      if (areaId) await askToMove(areaId, key, false);
      else setPhase({ kind: "idle" });
    })();
  };

  const stop = (): void => {
    if (!holding || !heldAs) return;
    setError(null);
    void (async () => {
      const res = await actions.setBundleMember(holding.id, heldAs, false);
      if (!res.ok) {
        setError(bundleRefusalText(res.refusal));
        return;
      }
      pushToast({ kind: "info", message: t("bundle.removed", { sender: heldAs.key }) });
    })();
  };

  const move = (areaId: Id, member: AreaMember, expect: number): void => {
    setPhase({ kind: "working" });
    void (async () => {
      const { result, stale } = await actions.moveMemberMail(areaId, member, expect);
      if (stale) {
        await askToMove(areaId, member, true);
        return;
      }
      if (!result) {
        pushToast({ kind: "error", message: t("bundle.move.failed") });
        setPhase({ kind: "idle" });
        return;
      }
      pushToast({
        kind: "info",
        message: tCount("bundle.move.done", result.moved, { name: state.areas[areaId]?.name ?? "" }),
      });
      setPhase({ kind: "idle" });
    })();
  };

  if (phase.kind === "move") {
    const { areaId, member, preview, stale } = phase;
    return (
      <div className="bundle-panel" role="group" aria-label={t("bundle.add")}>
        {stale ? <p role="status">{t("bundle.move.stale")}</p> : null}
        <p>
          {preview.capped
            ? tCount("bundle.move.promptCapped", preview.move)
            : tCount("bundle.move.prompt", preview.move)}
        </p>
        <div className="bundle-panel-actions">
          <button type="button" className="button" onClick={() => setPhase({ kind: "idle" })}>
            {t("bundle.move.skip")}
          </button>
          <button
            type="button"
            className="button button-primary"
            onClick={() => move(areaId, member, preview.move)}
          >
            {tCount("bundle.move.go", preview.move)}
          </button>
        </div>
      </div>
    );
  }

  if (holding && heldAs) {
    return (
      <div className="bundle-panel">
        <p>{t("bundle.in", { sender: heldAs.key, name: holding.name })}</p>
        {error ? (
          <p className="banner banner-warn" role="alert">
            {error}
          </p>
        ) : null}
        <button type="button" className="button button-quiet" onClick={stop}>
          {t("bundle.stop")}
        </button>
      </div>
    );
  }

  if (phase.kind === "idle") {
    return (
      <div className="bundle-panel">
        <button
          type="button"
          className="button button-quiet"
          aria-expanded={false}
          onClick={() => {
            setChosen(bundles[0]?.id ?? NEW);
            setPhase({ kind: "picking" });
          }}
        >
          {t("bundle.add")}
        </button>
      </div>
    );
  }

  const busy = phase.kind === "working";
  const creating = chosen === NEW;
  return (
    <form
      className="bundle-panel"
      aria-label={t("bundle.pick.legend", { sender })}
      onSubmit={(ev) => {
        ev.preventDefault();
        if (!busy && (!creating || name.trim() !== "")) add();
      }}
    >
      <p>{t("bundle.pick.legend", { sender })}</p>
      {error ? (
        <p className="banner banner-warn" role="alert">
          {error}
        </p>
      ) : null}
      <label className="field">
        <span>{t("bundle.pick.select")}</span>
        <select className="select" value={chosen} disabled={busy} onChange={(e) => setChosen(e.target.value)}>
          {bundles.map((a) => (
            <option key={a.id} value={a.id}>
              {a.name}
            </option>
          ))}
          <option value={NEW}>{t("bundle.pick.new")}</option>
        </select>
      </label>
      {creating ? (
        <label className="field">
          <span>{t("bundle.pick.name")}</span>
          <input
            className="text-input"
            type="text"
            value={name}
            disabled={busy}
            placeholder={t("bundle.pick.namePlaceholder")}
            onChange={(e) => setName(e.target.value)}
          />
        </label>
      ) : null}
      <div className="bundle-panel-actions">
        <button type="button" className="button" disabled={busy} onClick={() => setPhase({ kind: "idle" })}>
          {t("action.cancel")}
        </button>
        <button
          type="submit"
          className="button button-primary"
          disabled={busy || (creating && name.trim() === "")}
        >
          {t("bundle.pick.confirm")}
        </button>
      </div>
    </form>
  );
}
