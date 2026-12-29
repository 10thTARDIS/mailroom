// SPDX-License-Identifier: AGPL-3.0-only

// CONTACT GROUPS (#342, ADR-071) on the Contacts page: choosing one, making one,
// what can be done with the one that is open, putting people in one, and those a
// contact is in.
//
// A group made here is in Mailroom only until "Add to address book…". One that is
// in an address book changes there too, which is why deleting it names the address
// book. Names come from address books, so each goes through groupName.

import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { JSX } from "react";

import { groupMailQuery, groupName, groupSize } from "@mailroom/client-core/mail";
import type { AddressBook, Contact, ContactGroup, Id, JmapClient, SetError } from "@mailroom/client-core/jmap";
import { formatRoute, viewRoute } from "../../../core/routes";
import { t, tCount } from "../../i18n";
import type { MessageKey } from "../../i18n";
import { navigate } from "../../routing";
import { ConfirmDialog } from "../desk/ConfirmDialog";
import { bookName } from "./ContactBooks";

export type ContactGroupsApi = Pick<
  JmapClient,
  "searchesGroups" | "contactGroups" | "createContactGroup" | "updateContactGroup" | "deleteContactGroup" | "addGroupToAddressBook"
>;

/** The server's limit on a name. */
const MAX_GROUP_NAME = 200;

const ERROR_TEXT: Record<string, MessageKey> = {
  alreadyExists: "contacts.groups.error.taken",
  forbidden: "contacts.groups.error.readOnly",
  overQuota: "contacts.groups.error.full",
  notFound: "contacts.groups.error.gone",
  invalidProperties: "contacts.groups.error.name",
};
const errorText = (e: SetError): string => t(ERROR_TEXT[e.type] ?? "contacts.error.failed");

/** The groups, read again with each `version`; null until they are, and when the
 * server has none to give. */
export function useContactGroups(api: ContactGroupsApi, version: unknown): { groups: ContactGroup[] | null; reload: () => void } {
  const [groups, setGroups] = useState<ContactGroup[] | null>(null);
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let cancelled = false;
    void api.contactGroups().then((r) => {
      // A failed read keeps what is on screen.
      if (!cancelled && r !== null) setGroups(r);
    });
    return () => {
      cancelled = true;
    };
  }, [api, version, tick]);
  return { groups, reload: useCallback(() => setTick((n) => n + 1), []) };
}

/** A name to type, and Save and Cancel. `save` says why not, or null. */
function NameForm({ label, value, submit, save, onCancel }: { label: string; value: string; submit: string; save: (name: string) => Promise<string | null>; onCancel: () => void }): JSX.Element {
  const id = useId();
  const [name, setName] = useState(value);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const input = useRef<HTMLInputElement | null>(null);
  useEffect(() => input.current?.focus(), []);
  return (
    <form
      className="contacts-add-form"
      onKeyDown={(ev) => {
        if (ev.key !== "Escape") return;
        ev.stopPropagation(); // the form, not the page
        onCancel();
      }}
      onSubmit={(ev) => {
        ev.preventDefault();
        if (busy || name.trim() === "") return;
        setBusy(true);
        setError(null);
        void save(name.trim()).then((no) => {
          setBusy(false);
          setError(no);
        });
      }}
    >
      <label className="field-label" htmlFor={id}>
        {label}
      </label>
      <input id={id} ref={input} className="text-input" autoComplete="off" maxLength={MAX_GROUP_NAME} value={name} onChange={(ev) => setName(ev.target.value)} />
      {error ? (
        <p className="field-error" role="alert">
          {error}
        </p>
      ) : null}
      <div className="own-key-actions">
        <button type="submit" className="button button-primary" disabled={busy || name.trim() === ""}>
          {submit}
        </button>
        <button type="button" className="button" onClick={onCancel}>
          {t("action.cancel")}
        </button>
      </div>
    </form>
  );
}

/** Which group the list shows, and "New group…". */
export function GroupPicker({
  api,
  groups,
  open,
  onOpen,
  onMade,
}: {
  api: ContactGroupsApi;
  groups: ContactGroup[];
  open: Id | undefined;
  onOpen: (id: Id | undefined) => void;
  onMade: (id: Id, name: string) => void;
}): JSX.Element {
  const [making, setMaking] = useState(false);
  const button = useRef<HTMLButtonElement | null>(null);
  const stop = (): void => {
    setMaking(false);
    setTimeout(() => button.current?.focus());
  };
  return (
    <>
      <div className="contacts-group-pick">
        {groups.length > 0 ? (
          <label className="contacts-sort">
            <span className="field-label">{t("contacts.groups.pick")}</span>
            <select className="select contacts-group-select" value={open ?? ""} onChange={(ev) => onOpen(ev.target.value === "" ? undefined : ev.target.value)}>
              <option value="">{t("contacts.groups.none")}</option>
              {groups.map((g) => (
                <option key={g.id} value={g.id}>
                  {t("contacts.groups.option", { name: groupName(g), count: groupSize(g) })}
                </option>
              ))}
            </select>
          </label>
        ) : null}
        {making ? null : (
          <button type="button" ref={button} className="button button-quiet" onClick={() => setMaking(true)}>
            {t("contacts.groups.new")}
          </button>
        )}
      </div>
      {making ? (
        <NameForm
          label={t("contacts.groups.name")}
          value=""
          submit={t("contacts.groups.make")}
          onCancel={stop}
          save={async (name) => {
            const r = await api.createContactGroup(name);
            if (!("id" in r)) return errorText(r);
            stop();
            onMade(r.id, name);
            return null;
          }}
        />
      ) : null}
    </>
  );
}

/** The open group: where it is kept, and Rename, Add to address book and Delete. */
export function GroupBar({
  api,
  group,
  books,
  onChanged,
  onDeleted,
  onMessage,
}: {
  api: ContactGroupsApi;
  group: ContactGroup;
  /** All of them, also those that take nothing. */
  books: AddressBook[];
  onChanged: () => void;
  onDeleted: () => void;
  onMessage: (message: string) => void;
}): JSX.Element {
  const [doing, setDoing] = useState<"rename" | "delete" | "add" | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [target, setTarget] = useState("");
  const heading = useRef<HTMLHeadingElement | null>(null);
  const name = groupName(group);
  const size = groupSize(group);
  const nameOf = (id: Id): string => bookName(books.find((b) => b.id === id));
  const places = group.addressBooks;
  const mail = viewRoute({ kind: "search", query: groupMailQuery(group.name) });
  const open = books.filter((b) => b.syncEnabled && !b.isReadOnly && !places.some((p) => p.addressBookId === b.id));
  const to = open.find((b) => b.id === target) ?? open[0];
  const ask = (what: "rename" | "delete" | "add"): void => {
    setError(null);
    setDoing(what);
  };
  const close = (): void => {
    setDoing(null);
    setTimeout(() => heading.current?.focus());
  };

  const remove = async (): Promise<void> => {
    setBusy(true);
    setError(null);
    const no = await api.deleteContactGroup(group.id);
    setBusy(false);
    // Deleted elsewhere in the meantime is deleted.
    if (no !== null && no.type !== "notFound") return setError(errorText(no));
    onMessage(t("contacts.groups.deleted", { name }));
    onDeleted();
  };
  const add = async (): Promise<void> => {
    if (!to) return;
    setBusy(true);
    setError(null);
    const no = await api.addGroupToAddressBook(to.id, group.id);
    setBusy(false);
    if (no !== null) return setError(t(no === "stateMismatch" ? "contacts.groups.add.cant" : no === "notFound" ? "contacts.groups.error.gone" : "contacts.error.failed"));
    close();
    onMessage(t("contacts.books.adding", { book: bookName(to) }));
    onChanged();
  };
  const problem = error ? (
    <p className="field-error" role="alert">
      {error}
    </p>
  ) : null;

  return (
    <section className="contacts-group" aria-label={t("contacts.groups.label", { name })}>
      <h2 className="contacts-group-name" tabIndex={-1} ref={heading}>
        {name}
      </h2>
      {places.length === 0 ? <p className="field-hint">{t("contacts.groups.here")}</p> : null}
      {places.map((p, i) => {
        const book = nameOf(p.addressBookId);
        return (
          <p key={i} className="field-hint">
            {t(p.isPending ? "contacts.books.onItsWay" : p.isReadOnly ? "contacts.groups.in.readOnly" : "contacts.groups.in", { book })}
            {p.unknownMembers > 0 ? ` ${tCount("contacts.groups.unknown", p.unknownMembers)}` : null}
          </p>
        );
      })}
      {places.length > 0 && !places.some((p) => p.isPending) && group.onlyInMailroom.length > 0 ? (
        <p className="field-hint">{tCount("contacts.groups.onlyHere", group.onlyInMailroom.length)}</p>
      ) : null}
      {size > 0 && api.searchesGroups() ? (
        <p>
          <a
            href={formatRoute(mail)}
            onClick={(ev) => {
              if (ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
              ev.preventDefault();
              navigate(mail);
            }}
          >
            {t("contacts.groups.mail")}
          </a>
        </p>
      ) : null}
      {doing === "rename" ? (
        <NameForm
          label={t("contacts.groups.name")}
          value={name}
          submit={t("contacts.groups.rename.save")}
          onCancel={close}
          save={async (next) => {
            const no = await api.updateContactGroup(group.id, { name: next });
            if (no !== null) return errorText(no);
            close();
            onMessage(t("contacts.groups.renamed", { name: next }));
            onChanged();
            return null;
          }}
        />
      ) : (
        <div className="own-key-actions">
          <button type="button" className="button button-quiet" onClick={() => ask("rename")}>
            {t("contacts.groups.rename")}
          </button>
          {open.length > 0 ? (
            <button type="button" className="button button-quiet" onClick={() => ask("add")}>
              {t("contacts.books.add")}
            </button>
          ) : null}
          <button type="button" className="button button-quiet" onClick={() => ask("delete")}>
            {t("contacts.groups.delete")}
          </button>
        </div>
      )}
      {doing === "delete" ? (
        <ConfirmDialog
          title={t("contacts.groups.delete.title", { name })}
          body={size === 0 ? t("contacts.groups.delete.empty") : tCount("contacts.groups.delete.body", size)}
          confirmLabel={t("contacts.groups.delete.confirm")}
          busy={busy}
          onConfirm={() => void remove()}
          onCancel={close}
        >
          {[...new Set(places.map((p) => p.addressBookId))].map((id) => (
            <p key={id}>{t("contacts.groups.delete.there", { book: nameOf(id) })}</p>
          ))}
          {problem}
        </ConfirmDialog>
      ) : null}
      {doing === "add" && to ? (
        <ConfirmDialog
          title={open.length > 1 ? t("contacts.books.add.titleAny", { name }) : t("contacts.books.add.title", { name, book: bookName(to) })}
          body={t("contacts.groups.add.body")}
          confirmLabel={t("contacts.books.add.confirm")}
          busy={busy}
          onConfirm={() => void add()}
          onCancel={close}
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
          {problem}
        </ConfirmDialog>
      ) : null}
    </section>
  );
}

/** Puts these contacts in a group the user chooses, or in a new one. */
export function AddToGroup({
  api,
  groups,
  contacts,
  onDone,
  onCancel,
}: {
  api: ContactGroupsApi;
  groups: ContactGroup[];
  contacts: Id[];
  onDone: (message: string) => void;
  onCancel: () => void;
}): JSX.Element {
  const open = groups.filter((g) => contacts.some((c) => !g.memberIds[c]));
  const [target, setTarget] = useState(open[0]?.id ?? "");
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const to = open.find((g) => g.id === target);
  const add = async (): Promise<void> => {
    setBusy(true);
    setError(null);
    const r = to ? await api.updateContactGroup(to.id, { add: contacts.filter((c) => !to.memberIds[c]) }) : await api.createContactGroup(name.trim(), contacts);
    setBusy(false);
    if (r !== null && !("id" in r)) return setError(errorText(r));
    onDone(tCount("contacts.groups.put.done", contacts.length, { name: to ? groupName(to) : name.trim() }));
  };
  return (
    <ConfirmDialog
      title={tCount("contacts.groups.put.title", contacts.length)}
      body={t("contacts.groups.put.body")}
      confirmLabel={t("contacts.books.add.confirm")}
      busy={busy || (!to && name.trim() === "")}
      onConfirm={() => void add()}
      onCancel={onCancel}
    >
      {open.length > 0 ? (
        <label className="field">
          <span className="field-label">{t("contacts.groups.pick")}</span>
          <select className="text-input" value={to?.id ?? ""} disabled={busy} onChange={(e) => setTarget(e.target.value)}>
            {open.map((g) => (
              <option key={g.id} value={g.id}>
                {groupName(g)}
              </option>
            ))}
            <option value="">{t("contacts.groups.put.new")}</option>
          </select>
        </label>
      ) : null}
      {to ? null : (
        <label className="field">
          <span className="field-label">{t("contacts.groups.name")}</span>
          <input className="text-input" autoComplete="off" maxLength={MAX_GROUP_NAME} value={name} disabled={busy} onChange={(e) => setName(e.target.value)} />
        </label>
      )}
      {error ? (
        <p className="field-error" role="alert">
          {error}
        </p>
      ) : null}
    </ConfirmDialog>
  );
}

/** The groups one contact is in, on its page. */
export function GroupsOfContact({
  api,
  contact,
  onOpen,
  hrefOf,
  onMessage,
  onChanged,
}: {
  api: ContactGroupsApi;
  contact: Contact;
  onOpen: (group: Id) => void;
  hrefOf: (group: Id) => string;
  onMessage: (message: string) => void;
  onChanged: () => void;
}): JSX.Element | null {
  const headingId = useId();
  const { groups, reload } = useContactGroups(api, contact);
  const [adding, setAdding] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const heading = useRef<HTMLHeadingElement | null>(null);
  if (groups === null) return null;
  const mine = groups.filter((g) => g.memberIds[contact.id]);
  const leave = async (g: ContactGroup): Promise<void> => {
    setBusy(true);
    setError(null);
    const no = await api.updateContactGroup(g.id, { remove: [contact.id] });
    setBusy(false);
    if (no !== null) return setError(errorText(no));
    heading.current?.focus(); // the button is gone
    onMessage(tCount("contacts.groups.take.done", 1, { name: groupName(g) }));
    reload();
    onChanged();
  };
  return (
    <section className="contact-section" aria-labelledby={headingId}>
      <h2 id={headingId} className="contact-section-heading" tabIndex={-1} ref={heading}>
        {t("contacts.groups")}
      </h2>
      {mine.length > 0 ? (
        <ul className="contact-addresses">
          {mine.map((g) => (
            <li key={g.id}>
              <a
                href={hrefOf(g.id)}
                onClick={(ev) => {
                  if (ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
                  ev.preventDefault();
                  onOpen(g.id);
                }}
              >
                {groupName(g)}
              </a>{" "}
              <button type="button" className="link-button" disabled={busy} aria-label={t("contacts.groups.leaveFrom", { name: groupName(g) })} onClick={() => void leave(g)}>
                {t("contacts.groups.leave")}
              </button>
            </li>
          ))}
        </ul>
      ) : null}
      {error ? (
        <p className="field-error" role="alert">
          {error}
        </p>
      ) : null}
      <p>
        <button type="button" className="button button-quiet" onClick={() => setAdding(true)}>
          {t("contacts.groups.put")}
        </button>
      </p>
      {adding ? (
        <AddToGroup
          api={api}
          groups={groups}
          contacts={[contact.id]}
          onCancel={() => setAdding(false)}
          onDone={(message) => {
            setAdding(false);
            heading.current?.focus();
            onMessage(message);
            reload();
            onChanged();
          }}
        />
      ) : null}
    </section>
  );
}
