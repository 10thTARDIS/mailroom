// SPDX-License-Identifier: AGPL-3.0-only

// THE ADDRESS BOOKS A CONTACT IS IN, and "Add to address book…" (#341, ADR-066
// section 5). That button is the only way a contact gets into one from Mailroom,
// and it shows which email addresses go: some were learned from mail, and the
// reader may not want them on their phone.

import { useEffect, useId, useState } from "react";
import type { JSX } from "react";

import { cleanContactText, contactLabel } from "@mailroom/client-core/mail";
import type { AddressBook, Contact, JmapClient } from "@mailroom/client-core/jmap";
import { navigate } from "../../routing";
import { t, tCount } from "../../i18n";
import { ConfirmDialog } from "../desk/ConfirmDialog";

export type ContactBooksApi = Pick<JmapClient, "addressBooks" | "addToAddressBook" | "deleteCard" | "detachCard" | "missingAddresses" | "addCardAddresses">;

export const bookName = (b: AddressBook | undefined): string => cleanContactText(b?.name ?? "") || t("addressBooks.unnamed");

export function ContactBooks({
  api,
  contact: c,
  onMessage,
  onChanged,
}: {
  api: ContactBooksApi;
  contact: Contact;
  onMessage: (message: string) => void;
  onChanged: () => void;
}): JSX.Element | null {
  const headingId = useId();
  const [books, setBooks] = useState<AddressBook[]>([]);
  const [adding, setAdding] = useState(false);
  const [deleting, setDeleting] = useState<{ id: string; book: string } | null>(null);
  const [detaching, setDetaching] = useState<{ id: string; book: string } | null>(null);
  const [target, setTarget] = useState("");
  const [without, setWithout] = useState<readonly string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    let cancelled = false;
    void api.addressBooks().then((r) => {
      if (!cancelled && r !== null) setBooks(r.books);
    });
    return () => {
      cancelled = true;
    };
  }, [api]);

  const cards = c.cards ?? [];
  // Read again with each new version of the contact.
  const linked = cards.some((k) => k.id !== null && !k.isReadOnly && !k.isDeleting) && c.addresses.length > 0;
  const [missing, setMissing] = useState<Awaited<ReturnType<ContactBooksApi["missingAddresses"]>>>([]);
  const [completing, setCompleting] = useState<{ id: string; book: string; addresses: string[] } | null>(null);
  useEffect(() => {
    let cancelled = false;
    setMissing([]);
    if (linked)
      void api.missingAddresses(c.id).then((r) => {
        if (!cancelled) setMissing(r);
      });
    return () => {
      cancelled = true;
    };
  }, [api, c, linked]);
  const open = books.filter((b) => b.syncEnabled && !b.isReadOnly && !cards.some((k) => k.addressBookId === b.id));
  if (books.length === 0 || (cards.length === 0 && open.length === 0)) return null;
  const to = open.find((b) => b.id === target) ?? open[0];
  const addresses = c.addresses.map((a) => a.address).filter((a) => !without.includes(a));
  const empty = addresses.length === 0 && !c.name && !c.displayName;

  const add = async (): Promise<void> => {
    if (!to || empty) return;
    setBusy(true);
    setError(null);
    const no = await api.addToAddressBook(to.id, c.id, addresses);
    setBusy(false);
    if (no !== null) {
      setError(t(no === "stateMismatch" ? "contacts.books.cant" : "addressBooks.failed.other"));
      return;
    }
    setAdding(false);
    onMessage(t("contacts.books.adding", { book: bookName(to) }));
    onChanged();
  };

  const remove = async (): Promise<void> => {
    if (!deleting) return;
    setBusy(true);
    setError(null);
    const no = await api.deleteCard(deleting.id);
    setBusy(false);
    if (no !== null) {
      setError(t(no === "stateMismatch" ? "contacts.books.delete.cant" : "addressBooks.failed.other"));
      return;
    }
    setDeleting(null);
    onMessage(t("contacts.books.deleting.done", { book: deleting.book }));
    onChanged();
  };

  const name = contactLabel(c) || t("contacts.noName");
  const complete = async (): Promise<void> => {
    const chosen = completing?.addresses.filter((a) => !without.includes(a)) ?? [];
    if (!completing || chosen.length === 0) return;
    setBusy(true);
    setError(null);
    const no = await api.addCardAddresses(completing.id, chosen);
    setBusy(false);
    if (no !== null) {
      setError(t(no === "stateMismatch" ? "contacts.books.missing.cant" : "addressBooks.failed.other"));
      return;
    }
    setCompleting(null);
    onMessage(t("contacts.books.adding", { book: completing.book }));
    onChanged();
  };
  const detach = async (): Promise<void> => {
    if (!detaching) return;
    setBusy(true);
    setError(null);
    const r = await api.detachCard(detaching.id);
    setBusy(false);
    if ("error" in r) {
      setError(r.error === "stateMismatch" ? t("contacts.books.detach.cant", { name }) : t("addressBooks.failed.other"));
      return;
    }
    setDetaching(null);
    onMessage(t("contacts.books.detach.done"));
    onChanged();
    navigate({ page: "contacts", id: r.contactId });
  };

  return (
    <section className="contact-section" aria-labelledby={headingId}>
      <h2 id={headingId} className="contact-section-heading">
        {t("contacts.books")}
      </h2>
      {cards.length > 0 ? (
        <ul className="contact-addresses">
          {cards.map((k, i) => {
            const from = books.find((b) => b.id === k.addressBookId);
            const book = bookName(from);
            const cardId = k.id;
            return (
              <li key={k.id ?? `new-${i}`}>
                <span className="contact-address">{k.id === null ? t("contacts.books.onItsWay", { book }) : k.isDeleting ? t("contacts.books.deleting", { book }) : book}</span>
                {k.isReadOnly ? <span className="field-hint"> {t("contacts.books.readOnly")}</span> : null}
                {cardId !== null && !k.isDeleting && from?.syncEnabled && !from.isReadOnly ? (
                  <>
                    {" "}
                    <button
                      type="button"
                      className="link-button"
                      aria-label={t("contacts.books.deleteFrom", { book })}
                      onClick={() => {
                        setError(null);
                        setDeleting({ id: cardId, book });
                      }}
                    >
                      {t("contacts.books.delete")}
                    </button>
                  </>
                ) : null}
                {cardId !== null && !k.isDeleting && from?.syncEnabled ? (
                  <>
                    {" "}
                    <button
                      type="button"
                      className="link-button"
                      aria-label={t("contacts.books.detachFrom", { book })}
                      onClick={() => {
                        setError(null);
                        setDetaching({ id: cardId, book });
                      }}
                    >
                      {t("contacts.books.detach")}
                    </button>
                  </>
                ) : null}
                {missing
                  .filter((m) => m.cardId === cardId)
                  .map((m) => (
                    <p key={m.cardId} className="field-hint">
                      {tCount("contacts.books.missing", m.addresses.length, { book })}{" "}
                      <button
                        type="button"
                        className="link-button"
                        aria-label={t("contacts.books.missing.addTo", { book })}
                        onClick={() => {
                          setWithout([]);
                          setError(null);
                          setCompleting({ id: m.cardId, book, addresses: m.addresses });
                        }}
                      >
                        {t("contacts.books.missing.add")}
                      </button>
                    </p>
                  ))}
              </li>
            );
          })}
        </ul>
      ) : null}
      {open.length > 0 ? (
        <p>
          <button
            type="button"
            className="button button-quiet"
            onClick={() => {
              setWithout([]);
              setError(null);
              setAdding(true);
            }}
          >
            {t("contacts.books.add")}
          </button>
        </p>
      ) : null}
      {deleting ? (
        <ConfirmDialog
          title={t("contacts.books.delete.title", { name: contactLabel(c) || t("contacts.noName"), book: deleting.book })}
          body={t("contacts.books.delete.body")}
          confirmLabel={t("contacts.books.delete.confirm")}
          busy={busy}
          onConfirm={() => void remove()}
          onCancel={() => setDeleting(null)}
        >
          {error ? (
            <p className="field-error" role="alert">
              {error}
            </p>
          ) : null}
        </ConfirmDialog>
      ) : null}
      {completing ? (
        <ConfirmDialog
          title={t("contacts.books.missing.title", { book: completing.book })}
          body={t("contacts.books.missing.body", { name })}
          confirmLabel={t("contacts.books.add.confirm")}
          busy={busy || completing.addresses.every((a) => without.includes(a))}
          onConfirm={() => void complete()}
          onCancel={() => setCompleting(null)}
        >
          <AddressChoice addresses={completing.addresses} without={without} onChange={setWithout} />
          {error ? (
            <p className="field-error" role="alert">
              {error}
            </p>
          ) : null}
        </ConfirmDialog>
      ) : null}
      {detaching ? (
        <ConfirmDialog
          title={t("contacts.books.detach.title", { book: detaching.book })}
          body={t("contacts.books.detach.body", { name })}
          confirmLabel={t("contacts.books.detach.confirm")}
          busy={busy}
          onConfirm={() => void detach()}
          onCancel={() => setDetaching(null)}
        >
          {error ? (
            <p className="field-error" role="alert">
              {error}
            </p>
          ) : null}
        </ConfirmDialog>
      ) : null}
      {adding && to ? (
        <ConfirmDialog
          title={open.length > 1 ? t("contacts.books.add.titleAny", { name: contactLabel(c) || t("contacts.noName") }) : t("contacts.books.add.title", { name: contactLabel(c) || t("contacts.noName"), book: bookName(to) })}
          body={t("contacts.books.add.body")}
          confirmLabel={t("contacts.books.add.confirm")}
          busy={busy || empty}
          onConfirm={() => void add()}
          onCancel={() => setAdding(false)}
        >
          {open.length > 1 ? (
            <label className="field">
              <span className="field-label">{t("contacts.books.which")}</span>
              <select className="text-input" value={to.id} onChange={(e) => setTarget(e.target.value)}>
                {open.map((b) => (
                  <option key={b.id} value={b.id}>
                    {bookName(b)}
                  </option>
                ))}
              </select>
            </label>
          ) : null}
          {c.addresses.length > 0 ? (
            <AddressChoice addresses={c.addresses.map((a) => a.address)} without={without} onChange={setWithout} />
          ) : null}
          {empty ? <p className="field-hint">{t("contacts.books.empty")}</p> : null}
          {error ? (
            <p className="field-error" role="alert">
              {error}
            </p>
          ) : null}
        </ConfirmDialog>
      ) : null}
    </section>
  );
}

export function AddressChoice({ legend, addresses, without, onChange }: { legend?: string; addresses: string[]; without: readonly string[]; onChange: (without: readonly string[]) => void }): JSX.Element {
  return (
    <fieldset className="menu-group address-choice">
      <legend>{legend ?? t("contacts.books.addresses")}</legend>
      {addresses.map((address) => (
        <label key={address} className="checkbox">
          <input
            type="checkbox"
            checked={!without.includes(address)}
            onChange={(e) => onChange(e.target.checked ? without.filter((a) => a !== address) : [...without, address])}
          />
          <span>{cleanContactText(address)}</span>
        </label>
      ))}
    </fieldset>
  );
}
