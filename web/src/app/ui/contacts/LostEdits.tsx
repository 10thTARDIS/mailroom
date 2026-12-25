// SPDX-License-Identifier: AGPL-3.0-only

// EDITS THAT DID NOT REACH THE ADDRESS BOOK (#341, ADR-066 section 3): what each
// was, why it did not get there, and "Apply again" where that can work. On a
// contact's page those of that contact; in Settings all of them, with whose
// they are.
//
// Values come from a card or from the user, so each goes through cleanContactText.

import { useEffect, useId, useRef, useState } from "react";
import type { JSX } from "react";

import { cleanContactText, contactLabel } from "@mailroom/client-core/mail";
import type { Contact, JmapClient, LostDetail, LostEdit } from "@mailroom/client-core/jmap";
import { formatRoute } from "../../../core/routes";
import { t, tCount } from "../../i18n";
import type { MessageKey } from "../../i18n";
import { KIND_TEXT, dayText } from "./ContactDetails";

export type LostEditsApi = Pick<JmapClient, "lostEdits" | "applyLostEdit" | "dismissLostEdit">;

const STEP = 10;
const MOST = 50;

const WHY: Record<string, MessageKey> = {
  changedThere: "addressBooks.lost.why.changedThere",
  deletedThere: "addressBooks.lost.why.deletedThere",
  refused: "addressBooks.lost.why.refused",
  readOnly: "addressBooks.lost.why.readOnly",
  cantHold: "addressBooks.lost.why.cantHold",
  trouble: "addressBooks.lost.why.trouble",
};

function detailText(d: LostDetail): string {
  const value = d.kind === "birthday" ? dayText(d.value) : cleanContactText(d.value);
  return d.label === "" ? value : t("addressBooks.lost.labeled", { value, label: cleanContactText(d.label) });
}

/** One line for each field of the edit. */
export function lostLines(e: LostEdit): string[] {
  const line = (field: string, was: string | null, now: string | null): string =>
    now === null
      ? t("addressBooks.lost.removed", { field, was: was ?? "" })
      : was === null || was === ""
        ? t("addressBooks.lost.field", { field, now })
        : t("addressBooks.lost.changed", { field, was, now });
  const g = e.group;
  if (g && e.op !== "update") return [t(e.op === "add" ? "addressBooks.lost.group.add" : e.op === "delete" ? "addressBooks.lost.group.delete" : "addressBooks.lost.group.putBack")];
  if (g && e.contactId !== null) {
    const group = cleanContactText(g.name);
    return [t(g.adds === 0 ? "addressBooks.lost.group.stillIn" : g.removes === 0 ? "addressBooks.lost.group.notIn" : "addressBooks.lost.group.renamed", { group })];
  }
  if (e.op === "add") return [t("addressBooks.lost.add")];
  if (e.op === "putBack") return [t("addressBooks.lost.putBack")];
  if (e.op === "delete") return [t("addressBooks.lost.delete")];
  const out = e.name ? [line(t(g ? "contacts.groups.name" : "addressBooks.lost.name"), cleanContactText(e.name.was), cleanContactText(e.name.now))] : [];
  if (e.photo) out.push(t(e.photo === "removed" ? "addressBooks.lost.photo.removed" : "addressBooks.lost.photo.chosen"));
  if (g && g.adds > 0) out.push(tCount("addressBooks.lost.group.adds", g.adds));
  if (g && g.removes > 0) out.push(tCount("addressBooks.lost.group.removes", g.removes));
  for (const { was, now } of e.details) {
    const kind = (now ?? was)?.kind;
    if (kind) out.push(line(t(kind === "email" ? "addressBooks.lost.email" : (KIND_TEXT[kind] ?? "contacts.details.kind.other")), was && detailText(was), now && detailText(now)));
  }
  return out;
}

export function LostEdits({
  api,
  contact,
  onMessage,
  onApplied,
}: {
  api: LostEditsApi;
  /** Null: of every contact. */
  contact: Contact | null;
  onMessage: (message: string, kind?: "error") => void;
  onApplied?: () => void;
}): JSX.Element | null {
  const [found, setFound] = useState<Awaited<ReturnType<LostEditsApi["lostEdits"]>>>(null);
  const [limit, setLimit] = useState(STEP);
  const [generation, setGeneration] = useState(0);
  const [busy, setBusy] = useState(false);
  const title = useId();
  const heading = useRef<HTMLHeadingElement | null>(null);
  const id = contact?.id ?? null;
  // `contact` is a new object after each read of the page, which is when an edit
  // may have been lost since.
  useEffect(() => {
    let cancelled = false;
    void api.lostEdits(id, limit).then((r) => {
      if (cancelled) return;
      setBusy(false);
      // A failed read keeps what is on screen.
      if (r !== null) setFound(r);
    });
    return () => {
      cancelled = true;
    };
  }, [api, id, contact, limit, generation]);
  if (found === null || found.total === 0) return null;
  const act = async (what: Promise<string | null>, done: string | null): Promise<void> => {
    setBusy(true);
    const no = await what;
    // One that is gone was dealt with elsewhere, which the new list shows.
    if (no === null) {
      if (done !== null) onMessage(done);
    } else if (no !== "notFound") onMessage(t(no === "stateMismatch" ? "addressBooks.lost.cant" : "addressBooks.failed.other"), "error");
    heading.current?.focus();
    setGeneration((g) => g + 1);
    if (no === null && done !== null) onApplied?.();
  };
  const Heading = contact === null ? "h4" : "h2";
  return (
    <section className="contact-section lost-edits" aria-labelledby={title}>
      <Heading id={title} className="contact-section-heading" tabIndex={-1} ref={heading}>
        {tCount("addressBooks.lost.title", found.total)}
      </Heading>
      <p className="field-hint">{t("addressBooks.lost.body")}</p>
      <ul className="address-book-questions">
        {found.edits.map((e) => {
          const group = e.group && e.contactId === null ? cleanContactText(e.group.name) || t("addressBooks.lost.group.gone") : null;
          const name = group ?? (contact === null ? (e.contact && contactLabel(e.contact)) || t(e.contactId === null ? "addressBooks.lost.gone" : "contacts.noName") : null);
          const lines = lostLines(e);
          return (
            <li key={e.id}>
              <div role="group" aria-label={name ?? lines[0]}>
                {name !== null ? <p className="own-key-heading">{name}</p> : null}
                {lines.map((l, i) => (
                  <p key={i} className="own-key-facts">
                    {l}
                  </p>
                ))}
                <p className="field-hint">{t(WHY[e.reason] ?? "addressBooks.lost.why.other")}</p>
                <div className="own-key-actions">
                  {e.canApply ? (
                    <button type="button" className="button" disabled={busy} onClick={() => void act(api.applyLostEdit(e.id), t("addressBooks.lost.applied"))}>
                      {t("addressBooks.lost.apply")}
                    </button>
                  ) : null}
                  <button type="button" className="button" disabled={busy} onClick={() => void act(api.dismissLostEdit(e.id), null)}>
                    {t("addressBooks.lost.dismiss")}
                  </button>
                  {contact === null && e.contactId !== null ? <a href={formatRoute({ page: "contacts", id: e.contactId })}>{t("addressBooks.lost.open")}</a> : null}
                </div>
              </div>
            </li>
          );
        })}
      </ul>
      {found.total > found.edits.length && limit < MOST ? (
        <div className="sheet-actions">
          <button type="button" className="button" disabled={busy} onClick={() => setLimit((n) => n + STEP)}>
            {t("addressBooks.lost.more")}
          </button>
        </div>
      ) : null}
    </section>
  );
}
