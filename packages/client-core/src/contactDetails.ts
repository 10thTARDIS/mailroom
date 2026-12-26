// SPDX-License-Identifier: AGPL-3.0-only

// CONTACT DETAILS (#338, ADR-066): a contact's phones, postal addresses, links
// and so on. The server owns the rules (internal/store/contact_details.go);
// these are the same ones, so a form can say what is wrong before it asks. The
// list is saved whole, so an entry read from the server goes back with its id.

import type { ContactDetail, ContactDetailKind, Id, PostalAddress } from "./jmap/types";
import { cleanContactText, notesLength, MAX_NOTES } from "./contacts";

/** Every kind, in the order a card shows them. */
export const DETAIL_KINDS: readonly ContactDetailKind[] = [
  "phone",
  "address",
  "url",
  "organization",
  "title",
  "birthday",
  "nickname",
  "note",
];

export const MAX_DETAILS = 100;
export const MAX_DETAIL_LABEL = 60;
export const MAX_DETAIL_VALUE = 1000;

/** An address's parts, in the order they are asked for and shown. */
export const ADDRESS_PARTS = ["poBox", "extended", "street", "locality", "region", "postalCode", "country"] as const;
export type AddressPart = (typeof ADDRESS_PARTS)[number];

const NO_ADDRESS: PostalAddress = {
  poBox: "",
  extended: "",
  street: "",
  locality: "",
  region: "",
  postalCode: "",
  country: "",
};

/** A birthday as three fields; the year can be left out. */
export interface BirthdayFields {
  year: string;
  /** "1" to "12", or "" while not chosen. */
  month: string;
  day: string;
}

/** One entry of the form. `id` is null for one the user added. */
export interface DetailDraft {
  id: Id | null;
  kind: ContactDetailKind;
  label: string;
  value: string;
  address: PostalAddress;
  birthday: BirthdayFields;
}

export function newDetailDraft(kind: ContactDetailKind): DetailDraft {
  return { id: null, kind, label: "", value: "", address: { ...NO_ADDRESS }, birthday: { year: "", month: "", day: "" } };
}

export function detailDraftOf(d: ContactDetail): DetailDraft {
  return {
    id: d.id,
    kind: d.kind,
    label: d.label,
    value: d.value,
    address: { ...NO_ADDRESS, ...(d.address ?? {}) },
    birthday: birthdayFields(d.value) ?? { year: "", month: "", day: "" },
  };
}

/** `YYYY-MM-DD` or `--MM-DD` as fields; null for anything else. */
export function birthdayFields(value: string): BirthdayFields | null {
  const m = /^(\d{4}|-)-(\d{2})-(\d{2})$/.exec(value);
  if (!m) return null;
  return { year: m[1] === "-" ? "" : m[1]!, month: String(Number(m[2])), day: String(Number(m[3])) };
}

/** The fields as the server stores them; null when they are not a day. With no
 * year, 29 February is a day. */
export function birthdayValue(f: BirthdayFields): string | null {
  const year = f.year.trim();
  const day = f.day.trim();
  if (!/^(\d{4})?$/.test(year) || !/^\d{1,2}$/.test(day) || !/^\d{1,2}$/.test(f.month)) return null;
  const y = year === "" ? 2000 : Number(year);
  const m = Number(f.month);
  const d = Number(day);
  const date = new Date(0);
  date.setUTCFullYear(y, m - 1, d);
  if (date.getUTCFullYear() !== y || date.getUTCMonth() !== m - 1 || date.getUTCDate() !== d) return null;
  return `${year === "" ? "-" : year}-${String(m).padStart(2, "0")}-${String(d).padStart(2, "0")}`;
}

export type DetailProblem = "empty" | "tooLong" | "labelTooLong" | "notADay" | "notALink";

/** A web address as it is saved: `https://` is added when no scheme was typed.
 * Null when it is not one, or its scheme is not http or https. */
export function webAddress(raw: string): string | null {
  const s = raw.trim();
  const full = /^[a-z][a-z0-9+.-]*:/i.test(s) && !/^[^/:]+:\d+(\/|$)/.test(s) ? s : `https://${s}`;
  // No URL parser here: the package runs where there is none. The server
  // parses it again and refuses what this lets through.
  return /^https?:\/\/[^\s/?#@:]+(:\d+)?([/?#]\S*)?$/i.test(full) ? full : null;
}

/** What Contact/set takes for one entry. */
export interface DetailInput {
  id?: Id;
  kind: ContactDetailKind;
  label: string;
  value: string;
  address?: PostalAddress;
}

/** One entry of the form as the server takes it, or what is wrong with it. */
export function detailInput(d: DetailDraft): { ok: true; value: DetailInput } | { ok: false; problem: DetailProblem } {
  const out: DetailInput = { ...(d.id === null ? {} : { id: d.id }), kind: d.kind, label: d.label.trim(), value: d.value.trim() };
  if ([...out.label].length > MAX_DETAIL_LABEL) return { ok: false, problem: "labelTooLong" };
  let limit = MAX_DETAIL_VALUE;
  switch (d.kind) {
    case "address": {
      const parts = ADDRESS_PARTS.map((k) => d.address[k].trim());
      out.address = Object.fromEntries(ADDRESS_PARTS.map((k, i) => [k, parts[i]])) as unknown as PostalAddress;
      out.value = parts.filter((p) => p !== "").join(", ");
      break;
    }
    case "birthday": {
      const f = d.birthday;
      if (f.year.trim() === "" && f.month === "" && f.day.trim() === "") return { ok: false, problem: "empty" };
      const v = birthdayValue(f);
      if (v === null) return { ok: false, problem: "notADay" };
      out.value = v;
      break;
    }
    case "note":
      limit = MAX_NOTES;
      break;
    case "url":
      if (out.value !== "") {
        const u = webAddress(out.value);
        if (u === null) return { ok: false, problem: "notALink" };
        out.value = u;
      }
      break;
  }
  if (cleanContactText(out.value) === "") return { ok: false, problem: "empty" };
  if (notesLength(out.value) > limit) return { ok: false, problem: "tooLong" };
  return { ok: true, value: out };
}

/** An address as lines, for showing it the way an envelope does. */
export function addressLines(a: PostalAddress): string[] {
  const town = [a.locality, a.region, a.postalCode].map(cleanContactText).filter((s) => s !== "").join(" ");
  return [a.poBox, a.extended, ...a.street.split("\n"), town, a.country].map(cleanContactText).filter((s) => s !== "");
}

/** The `tel:` link for a phone, or null when it holds no number to call. */
export function phoneHref(value: string): string | null {
  // An extension ("x12", "ext. 12") is not part of the number dialed.
  // The space before it stays: looking for that as well is slow on a long run of spaces.
  const main = value.split(/(?:x|ext\.?|#)\s*\d+\s*$/i)[0] ?? "";
  if (/[a-z]/i.test(main)) return null;
  const digits = main.replace(/\D/g, "");
  if (digits.length < 3) return null;
  return `tel:${main.trim().startsWith("+") ? "+" : ""}${digits}`;
}

/** Whether two reads of a contact's details are the same list. */
export function sameDetails(a: readonly ContactDetail[], b: readonly ContactDetail[]): boolean {
  const key = (ds: readonly ContactDetail[]): string =>
    JSON.stringify(ds.map((d) => [d.id, d.kind, d.label, d.value, d.address ? ADDRESS_PARTS.map((k) => d.address![k]) : null]));
  return key(a) === key(b);
}
