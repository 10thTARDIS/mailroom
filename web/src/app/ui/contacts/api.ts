// SPDX-License-Identifier: AGPL-3.0-only

// What the Contacts page asks of the server (#816), as one small interface, so
// the page renders against a fake in its tests and against the JMAP client
// here — the shape Settings → Keys uses (settings/keys/api.ts). Every call
// resolves to an outcome whose refusal is in core/contacts.ts's closed set,
// never a raw error, and never throws.

import { useMemo } from "react";

import { contactMethodErrorOf, contactSetErrorOf, recentMailQuery } from "@mailroom/client-core/mail";
import type { ContactError, DetailInput } from "@mailroom/client-core/mail";
import type {
  BlockDestination,
  Contact,
  ContactMergeResult,
  ContactSeparateResult,
  Id,
} from "@mailroom/client-core/jmap";
import { useApp } from "../../state";
import type { ContactBooksApi } from "./ContactBooks";
import type { ContactGroupsApi } from "./ContactGroups";
import type { ContactFileApi } from "./ContactFile";
import type { LostEditsApi } from "./LostEdits";

export type ContactOutcome<T = undefined> = { ok: true; value: T } | { ok: false; error: ContactError };

export interface ContactPatch {
  isSaved?: boolean;
  isVip?: boolean;
  isBlocked?: boolean;
  blockDestination?: BlockDestination;
  userName?: string | null;
  notes?: string;
  /** The whole list; an entry with its id is kept, one without is new. */
  details?: DetailInput[];
  /** The blobId of an upload, or null for no photo. */
  photo?: string | null;
}

export interface ContactsPage {
  list: Contact[];
  total: number;
  position: number;
}

export interface RecentMail {
  /** Newest first, at most RECENT_MAIL. */
  ids: Id[];
  /** How many messages the search matched in all. */
  total: number;
  /** The search the list ran, for "See all mail with …". */
  query: string;
  /** Addresses the search syntax cannot carry, so the list does not cover. */
  skipped: string[];
}

/** How many recent messages the page shows. */
export const RECENT_MAIL = 10;

export interface ContactsApi extends LostEditsApi, ContactBooksApi, ContactGroupsApi, ContactFileApi {
  query(args: {
    filter: Record<string, unknown>;
    sort: { property: string; isAscending: boolean }[];
    position: number;
    limit: number;
  }): Promise<ContactOutcome<ContactsPage>>;
  /** Null: the server has no such contact (merged away, or never). */
  get(id: Id): Promise<ContactOutcome<Contact | null>>;
  /** Any contact with exactly this address, saved or not. Null: none. */
  byAddress(address: string): Promise<ContactOutcome<Contact | null>>;
  update(id: Id, patch: ContactPatch): Promise<ContactOutcome>;
  /** Uploads the picture and makes it the contact's photo. */
  setPhoto(id: Id, picture: Blob): Promise<ContactOutcome>;
  /** A contact the user writes: a name, an address, or both. */
  create(contact: { userName?: string; address?: string }): Promise<ContactOutcome<Contact>>;
  merge(into: Id, from: Id): Promise<ContactOutcome<ContactMergeResult>>;
  separate(id: Id, addressIds: Id[], mergedContactIds: Id[]): Promise<ContactOutcome<ContactSeparateResult>>;
  /** The last messages from or to any of the addresses, through the search
   * path every `from:`/`to:` search takes. The messages land in the mail
   * store, which is where the page reads their subject and date. */
  recentMail(addresses: Contact["addresses"]): Promise<ContactOutcome<RecentMail>>;
}

export function useContactsApi(): ContactsApi {
  const { client, sync } = useApp();
  return useMemo<ContactsApi>(() => {
    const api: ContactsApi = {
      addressBooks: () => client.addressBooks(),
      addToAddressBook: (book, contact, addresses) => client.addToAddressBook(book, contact, addresses),
      deleteCard: (card) => client.deleteCard(card),
      missingAddresses: (contact) => client.missingAddresses(contact),
      addCardAddresses: (card, addresses) => client.addCardAddresses(card, addresses),
      detachCard: (card) => client.detachCard(card),
      searchesGroups: () => client.searchesGroups(),
      contactGroups: (ids) => client.contactGroups(ids),
      createContactGroup: (name, members) => client.createContactGroup(name, members),
      updateContactGroup: (id, change) => client.updateContactGroup(id, change),
      deleteContactGroup: (id) => client.deleteContactGroup(id),
      addGroupToAddressBook: (book, group) => client.addGroupToAddressBook(book, group),
      contactFile: (what, blobId, start, onePerson) => client.contactFile(what, blobId, start, onePerson),
      uploadContactFile: async (file) => {
        try {
          return (await client.upload(file)).blobId;
        } catch {
          return null;
        }
      },
      lostEdits: (id, limit) => client.lostEdits(id, limit),
      applyLostEdit: (id) => client.applyLostEdit(id),
      dismissLostEdit: (id) => client.dismissLostEdit(id),
      query: async (args) => {
        try {
          const r = await client.contactsQuery(args);
          return { ok: true, value: { list: r.list, total: r.total, position: r.position } };
        } catch (err) {
          return { ok: false, error: contactMethodErrorOf(err) };
        }
      },
      get: async (id) => {
        try {
          return { ok: true, value: await client.contactGetOne(id) };
        } catch (err) {
          return { ok: false, error: contactMethodErrorOf(err) };
        }
      },
      byAddress: async (address) => {
        try {
          const r = await client.contactsQuery({ filter: { address: address.trim() }, limit: 1 });
          return { ok: true, value: r.list[0] ?? null };
        } catch (err) {
          return { ok: false, error: contactMethodErrorOf(err) };
        }
      },
      update: async (id, patch) => {
        try {
          const res = await client.contactSet({ accountId: client.accountId, update: { [id]: { ...patch } } });
          const refused = res.notUpdated?.[id];
          if (refused) return { ok: false, error: contactSetErrorOf(refused) };
          if (res.updated && id in res.updated) return { ok: true, value: undefined };
          return { ok: false, error: "failed" };
        } catch (err) {
          return { ok: false, error: contactMethodErrorOf(err) };
        }
      },
      setPhoto: async (id, picture) => {
        try {
          const { blobId } = await client.upload(picture);
          return await api.update(id, { photo: blobId });
        } catch {
          return { ok: false, error: "failed" };
        }
      },
      create: async ({ userName, address }) => {
        try {
          const contact = { ...(userName ? { userName } : {}), ...(address ? { addresses: [{ address }] } : {}) };
          const res = await client.contactSet({ accountId: client.accountId, create: { contact } });
          const made = res.created?.["contact"];
          if (made) return { ok: true, value: made };
          const refused = res.notCreated?.["contact"];
          // A server before contacts revision 2 refuses every create.
          if (refused?.type === "forbidden") return { ok: false, error: "unavailable" };
          return { ok: false, error: refused ? contactSetErrorOf(refused) : "failed" };
        } catch (err) {
          return { ok: false, error: contactMethodErrorOf(err) };
        }
      },
      merge: async (into, from) => {
        try {
          return { ok: true, value: await client.contactMerge(into, from) };
        } catch (err) {
          return { ok: false, error: contactMethodErrorOf(err) };
        }
      },
      separate: async (id, addressIds, mergedContactIds) => {
        try {
          return { ok: true, value: await client.contactSeparate(id, addressIds, mergedContactIds) };
        } catch (err) {
          return { ok: false, error: contactMethodErrorOf(err) };
        }
      },
      recentMail: async (addresses) => {
        const { query, skipped } = recentMailQuery(addresses);
        if (query === "") return { ok: true, value: { ids: [], total: 0, query, skipped } };
        try {
          const { ids, total } = await sync.allMatchingIds({ kind: "search", query }, RECENT_MAIL);
          const shown = ids.slice(0, RECENT_MAIL);
          await sync.loadEmails(shown);
          return { ok: true, value: { ids: shown, total, query, skipped } };
        } catch (err) {
          return { ok: false, error: contactMethodErrorOf(err) };
        }
      },
    };
    return api;
  }, [client, sync]);
}
