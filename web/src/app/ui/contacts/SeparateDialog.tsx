// SPDX-License-Identifier: AGPL-3.0-only

// SEPARATE (#816, ADR-041 §4): split addresses off a merged contact. Each chosen
// address goes to a NEW contact made from what it had before it was merged
// (its own name, notes, VIP and block). When the chosen addresses are all of
// a merge's, the contact they leave goes back to how it was before that merge,
// keeping the user's later edits (#834; the page says which). A contact merged
// in without an address is chosen by its name (#338). Something is chosen, and
// an address is left unless the contact had none of its own — the server
// refuses either, and the dialog says so before asking it.

import { useId, useState } from "react";
import type { JSX } from "react";

import { cleanContactText, contactLabel, separateAllowed } from "@mailroom/client-core/mail";
import type { Contact, ContactSeparateResult, Id } from "@mailroom/client-core/jmap";
import { t } from "../../i18n";
import { KeyDialog } from "../settings/keys/KeyDialog";
import type { ContactsApi } from "./api";
import { contactErrorText } from "./text";

/** What a contact merged in without an address went by. */
export function mergedName(name: string): string {
  return cleanContactText(name) || t("contacts.noName");
}

export function SeparateDialog({
  api,
  contact,
  onClose,
  onSeparated,
}: {
  api: ContactsApi;
  contact: Contact;
  onClose: () => void;
  onSeparated: (result: ContactSeparateResult) => void;
}): JSX.Element {
  const [chosen, setChosen] = useState<Set<Id>>(new Set());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const whyId = useId();
  const name = contactLabel(contact);
  const allowed = separateAllowed(contact, chosen);
  const noAddress = contact.mergedNoAddress ?? [];

  const toggle = (id: Id, on: boolean): void => {
    setChosen((cur) => {
      const next = new Set(cur);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });
  };

  const go = async (): Promise<void> => {
    if (allowed !== "ok") return;
    setBusy(true);
    setError(null);
    const merged = noAddress.map((m) => m.id).filter((id) => chosen.has(id));
    const out = await api.separate(contact.id, [...chosen].filter((id) => !merged.includes(id)), merged);
    setBusy(false);
    if (!out.ok) {
      setError(contactErrorText(out.error));
      return;
    }
    onSeparated(out.value);
  };

  return (
    <KeyDialog title={t("contacts.separate.title", { name })} className="contact-separate" busy={busy} onClose={onClose}>
      <p>{t("contacts.separate.explain")}</p>
      <fieldset className="contact-separate-addresses">
        <legend>{t("contacts.separate.legend")}</legend>
        {contact.addresses.map((a) =>
          a.id ? (
            <label key={a.id} className="checkbox">
              <input
                type="checkbox"
                checked={chosen.has(a.id)}
                onChange={(ev) => toggle(a.id as Id, ev.target.checked)}
              />
              {cleanContactText(a.address)}
            </label>
          ) : null,
        )}
        {noAddress.map((m) => (
          <label key={m.id} className="checkbox">
            <input type="checkbox" checked={chosen.has(m.id)} onChange={(ev) => toggle(m.id, ev.target.checked)} />
            {t("contacts.separate.noAddress", { name: mergedName(m.name) })}
          </label>
        ))}
      </fieldset>
      <p id={whyId} className={allowed === "all" ? "field-error" : "field-hint"}>
        {allowed === "none"
          ? t("contacts.separate.none")
          : allowed === "all"
            ? t("contacts.separate.all", { name })
            : t("contacts.separate.ready")}
      </p>
      {error ? (
        <p className="field-error" role="alert">
          {error}
        </p>
      ) : null}
      <div className="sheet-actions">
        <button type="button" className="button" disabled={busy} onClick={onClose}>
          {t("action.cancel")}
        </button>
        <button
          type="button"
          className="button button-primary contact-separate-submit"
          disabled={busy || allowed !== "ok"}
          aria-describedby={whyId}
          onClick={() => void go()}
        >
          {busy ? t("contacts.separate.busy") : t("contacts.separate.submit")}
        </button>
      </div>
    </KeyDialog>
  );
}
