// SPDX-License-Identifier: AGPL-3.0-only

// ADDING THE CHOSEN CONTACTS TO AN ADDRESS BOOK (#341, ADR-066 section 5). As for
// one, it shows which email addresses go, for each contact, before anything does.
//
// They are queued one after the other. One that can't be added keeps none of the
// others back, and stays chosen.

import { useEffect, useRef, useState } from "react";
import type { JSX } from "react";

import { contactLabel } from "@mailroom/client-core/mail";
import type { AddressBook, Contact, Id } from "@mailroom/client-core/jmap";
import { t, tCount } from "../../i18n";
import { ConfirmDialog } from "../desk/ConfirmDialog";
import { AddressChoice, bookName } from "./ContactBooks";
import type { ContactBooksApi } from "./ContactBooks";

/** The address books a contact can be added to. */
export const takesContacts = (b: AddressBook): boolean => b.syncEnabled && !b.isReadOnly;

export function AddManyToBook({
  api,
  books,
  contacts,
  onDone,
  onCancel,
  onStopped,
}: {
  api: Pick<ContactBooksApi, "addToAddressBook">;
  /** Those that take contacts, at least one. */
  books: AddressBook[];
  contacts: Contact[];
  /** What to say, and the contacts that were not added. */
  onDone: (message: string, left: Id[]) => void;
  onCancel: () => void;
  /** Canceled after some were added. */
  onStopped: () => void;
}): JSX.Element {
  const [target, setTarget] = useState(books[0]!.id);
  const [without, setWithout] = useState<readonly string[]>([]);
  const [busy, setBusy] = useState(false);
  const stopped = useRef(false);
  useEffect(() => {
    stopped.current = false;
    return () => {
      stopped.current = true;
    };
  }, []);
  const to = books.find((b) => b.id === target) ?? books[0]!;
  const there = contacts.filter((c) => c.cards?.some((k) => k.addressBookId === to.id));
  const going = contacts.filter((c) => !there.includes(c));
  const chosen = (c: Contact): string[] => c.addresses.map((a) => a.address).filter((a) => !without.includes(a));
  const empty = (c: Contact): boolean => chosen(c).length === 0 && !c.name && !c.displayName;

  const add = async (): Promise<void> => {
    setBusy(true);
    const left: Id[] = [];
    for (const c of going) {
      if ((await api.addToAddressBook(to.id, c.id, chosen(c))) !== null) left.push(c.id);
      if (stopped.current) return onStopped(); // canceled: the rest stay out
    }
    const added = going.length - left.length;
    const said = [added > 0 ? tCount("contacts.many.done", added, { book: bookName(to) }) : "", left.length > 0 ? tCount("contacts.many.failed", left.length) : ""];
    onDone(said.filter((s) => s !== "").join(" "), left);
  };

  return (
    <ConfirmDialog
      title={going.length === 0 ? t("contacts.many.titleNone", { book: bookName(to) }) : tCount("contacts.many.title", going.length, { book: bookName(to) })}
      body={t("contacts.books.add.body")}
      confirmLabel={t(busy ? "contacts.many.busy" : "contacts.books.add.confirm")}
      busy={busy || going.length === 0 || going.some(empty)}
      onConfirm={() => void add()}
      onCancel={onCancel}
    >
      {books.length > 1 ? (
        <label className="field">
          <span className="field-label">{t("contacts.books.which")}</span>
          <select className="text-input" value={to.id} disabled={busy} onChange={(e) => setTarget(e.target.value)}>
            {books.map((b) => (
              <option key={b.id} value={b.id}>
                {bookName(b)}
              </option>
            ))}
          </select>
        </label>
      ) : null}
      {there.length > 0 ? <p className="field-hint">{tCount("contacts.many.there", there.length)}</p> : null}
      {going.some((c) => c.addresses.length > 0) ? <p className="field-hint">{t("contacts.many.addresses")}</p> : null}
      <div className="contacts-many">
        {going.map((c) =>
          c.addresses.length > 0 ? (
            <div key={c.id}>
              <AddressChoice legend={contactLabel(c) || t("contacts.noName")} addresses={c.addresses.map((a) => a.address)} without={without} onChange={setWithout} />
              {empty(c) ? <p className="field-hint">{t("contacts.books.empty")}</p> : null}
            </div>
          ) : (
            <p key={c.id}>{contactLabel(c) || t("contacts.noName")}</p>
          ),
        )}
      </div>
    </ConfirmDialog>
  );
}
