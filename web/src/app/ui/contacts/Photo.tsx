// SPDX-License-Identifier: AGPL-3.0-only

// A CONTACT'S PHOTO (#343, ADR-072). Always beside the name, so it says nothing of
// its own to a screen reader: alt is empty. One that doesn't load goes away rather
// than leaving a broken picture.

import { useEffect, useId, useRef, useState } from "react";
import type { JSX } from "react";

import { contactIdentity, contactLabel, senderAuthNotice, senderWarningsList } from "@mailroom/client-core/mail";
import type { Contact, Email } from "@mailroom/client-core/jmap";
import { refreshRowPhotos, useRowPhoto } from "../../rowPhotos";
import { useApp } from "../../state";
import { t } from "../../i18n";
import { KeyConfirmDialog } from "../settings/keys/KeyDialog";
import type { ContactsApi } from "./api";
import { asJpeg } from "./picture";
import { contactErrorText } from "./text";

export function Photo({ blobId, size }: { blobId: string; size: "row" | "list" | "card" | "page" }): JSX.Element | null {
  const { client } = useApp();
  const [broken, setBroken] = useState<string | null>(null);
  if (broken === blobId) return null;
  return (
    <img
      className={`contact-photo is-${size}`}
      src={client.blobUrl(blobId, "photo.jpg", "image/jpeg")}
      alt=""
      loading="lazy"
      decoding="async"
      draggable={false}
      onError={() => setBroken(blobId)}
    />
  );
}

/** The photo of whoever wrote a message, when the message list shows photos. It says
 * "you know them", so it shows only when the sender's domain was vouched for, and
 * nothing that is known of the message speaks against it. */
export function RowPhoto({ email: e }: { email: Pick<Email, "from" | "fromVerified" | "senderWarnings" | "authResults"> }): JSX.Element | null {
  const blobId = useRowPhoto(e.from?.[0]?.email);
  const sure = e.fromVerified === true && senderWarningsList(e.senderWarnings).length === 0 && senderAuthNotice(e.authResults) === null;
  return blobId === null || !sure ? null : <Photo blobId={blobId} size="row" />;
}

/** The first letter of the name, where others in the list have a photo. */
export function PhotoOrLetter({ contact: c }: { contact: Contact }): JSX.Element {
  if (c.photo) return <Photo blobId={c.photo.blobId} size="list" />;
  const [letter = ""] = contactIdentity(c).name.match(/[\p{L}\p{N}]/u) ?? [];
  return (
    <span className="contact-photo is-list is-letter" aria-hidden="true">
      {letter.toLocaleUpperCase()}
    </span>
  );
}

/** The photo on the contact's page: choose, change, remove. */
export function PhotoOfContact({
  api,
  contact: c,
  onMessage,
  onChanged,
}: {
  api: ContactsApi;
  contact: Contact;
  onMessage: (message: string) => void;
  onChanged: () => void;
}): JSX.Element | null {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [asking, setAsking] = useState(false);
  const file = useRef<HTMLInputElement | null>(null);
  const choose = useRef<HTMLButtonElement | null>(null);
  const hint = useId();
  // The remove button goes away with the photo.
  const refocus = useRef(false);
  useEffect(() => {
    if (!refocus.current) return;
    refocus.current = false;
    choose.current?.focus();
  }, [c]);
  if (c.photo === undefined) return null; // a server that has no photos

  const goesOut = (c.cards ?? []).some((k) => k.id !== null && !k.isReadOnly && !k.isDeleting);
  const fromBook = c.photo !== null && c.photo.source !== "mailroom";
  const run = async (what: () => Promise<{ ok: true } | { ok: false; error: string }>, done: string): Promise<void> => {
    setBusy(true);
    setError(null);
    const out = await what();
    setBusy(false);
    if (!out.ok) return setError(out.error);
    setAsking(false);
    refocus.current = true;
    onMessage(done);
    refreshRowPhotos(true);
    onChanged();
  };
  const name = contactLabel(c) || t("contacts.noName");
  const pick = (picture: File): Promise<void> =>
    run(async () => {
      const jpeg = await asJpeg(picture);
      if (jpeg === null) return { ok: false, error: t("contacts.photo.unreadable") };
      const out = await api.setPhoto(c.id, jpeg);
      return out.ok ? out : { ok: false, error: contactErrorText(out.error) };
    }, t("contacts.photo.saved"));
  const remove = (): Promise<void> =>
    run(async () => {
      const out = await api.update(c.id, { photo: null });
      return out.ok ? out : { ok: false, error: contactErrorText(out.error) };
    }, t("contacts.photo.removed"));

  return (
    <div className="contact-photo-edit">
      {c.photo ? <Photo blobId={c.photo.blobId} size="page" /> : null}
      <div className="contact-photo-side">
        <div className="own-key-actions">
          <button type="button" ref={choose} className="button button-quiet" disabled={busy} aria-describedby={goesOut || fromBook ? hint : undefined} onClick={() => file.current?.click()}>
            {t(busy ? "contacts.photo.busy" : c.photo ? "contacts.photo.change" : "contacts.photo.add")}
          </button>
          {c.photo ? (
            <button type="button" className="button button-quiet" disabled={busy} onClick={() => (goesOut ? setAsking(true) : void remove())}>
              {t("contacts.photo.remove")}
            </button>
          ) : null}
        </div>
        <input
          ref={file}
          type="file"
          accept="image/*"
          hidden
          tabIndex={-1}
          aria-hidden="true"
          onChange={(ev) => {
            const f = ev.target.files?.[0];
            ev.target.value = ""; // so that the same file can be chosen again
            if (f) void pick(f);
          }}
        />
        {fromBook || goesOut ? (
          <p id={hint} className="field-hint">
            {fromBook ? t("contacts.photo.fromBook") + " " : ""}
            {goesOut ? t("contacts.photo.goesOut") : ""}
          </p>
        ) : null}
        {c.photoIsLink ? <p className="field-hint">{t("contacts.photo.link")}</p> : null}
        {error !== null && !asking ? (
          <p className="field-error" role="alert">
            {error}
          </p>
        ) : null}
      </div>
      {asking ? (
        <KeyConfirmDialog
          title={t("contacts.photo.remove.title", { name })}
          paragraphs={[t("contacts.photo.remove.body")]}
          confirmLabel={t("contacts.photo.remove")}
          busyLabel={t("contacts.photo.busy")}
          busy={busy}
          error={error}
          onConfirm={() => void remove()}
          onClose={() => {
            setAsking(false);
            setError(null);
          }}
        />
      ) : null}
    </div>
  );
}
