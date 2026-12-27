// SPDX-License-Identifier: AGPL-3.0-only

// A CONTACT'S DETAILS (#338): phones, postal addresses, links, birthday and the
// like, shown as a list and edited as one form.
//
//   * THE LIST IS SAVED WHOLE, so saving over a copy that is out of date would
//     delete what another device added. The form reads the contact again before
//     it saves, and when the list has changed it says so and keeps the draft.
//   * What the server would refuse is said beside the entry, before sending.
//   * Every string is shown through cleanContactText; a link is offered only
//     for http, https and a number that can be dialed.

import { useEffect, useId, useRef, useState } from "react";
import type { JSX } from "react";

import {
  DETAIL_KINDS,
  MAX_DETAILS,
  addressLines,
  birthdayFields,
  cleanContactText,
  detailDraftOf,
  detailInput,
  newDetailDraft,
  phoneHref,
  sameDetails,
  webAddress,
} from "@mailroom/client-core/mail";
import type { AddressPart, ContactError, DetailDraft, DetailInput, DetailProblem } from "@mailroom/client-core/mail";
import type { Contact, ContactDetail, ContactDetailKind } from "@mailroom/client-core/jmap";
import { formatDate, formatNumber } from "../../format";
import { t } from "../../i18n";
import type { MessageKey } from "../../i18n";
import type { ContactsApi } from "./api";
import { contactErrorText } from "./text";

export const KIND_TEXT: Record<ContactDetailKind, MessageKey> = {
  phone: "contacts.details.kind.phone",
  address: "contacts.details.kind.address",
  url: "contacts.details.kind.url",
  organization: "contacts.details.kind.organization",
  title: "contacts.details.kind.title",
  birthday: "contacts.details.kind.birthday",
  nickname: "contacts.details.kind.nickname",
  note: "contacts.details.kind.note",
};

const PROBLEM_TEXT: Record<DetailProblem, MessageKey> = {
  empty: "contacts.details.problem.empty",
  tooLong: "contacts.details.problem.tooLong",
  labelTooLong: "contacts.details.problem.labelTooLong",
  notADay: "contacts.details.problem.notADay",
  notALink: "contacts.details.problem.notALink",
};

const PART_FIELDS: readonly { part: AddressPart; text: MessageKey }[] = [
  { part: "street", text: "contacts.details.part.street" },
  { part: "extended", text: "contacts.details.part.extended" },
  { part: "poBox", text: "contacts.details.part.poBox" },
  { part: "locality", text: "contacts.details.part.locality" },
  { part: "region", text: "contacts.details.part.region" },
  { part: "postalCode", text: "contacts.details.part.postalCode" },
  { part: "country", text: "contacts.details.part.country" },
];

/** A month's or a birthday's words, from UTC so no time zone moves the day. */
export function dayText(value: string): string {
  const f = birthdayFields(value);
  if (!f) return cleanContactText(value);
  const d = new Date(0);
  d.setUTCFullYear(f.year === "" ? 2000 : Number(f.year), Number(f.month) - 1, Number(f.day));
  return formatDate(d, { day: "numeric", month: "long", ...(f.year === "" ? {} : { year: "numeric" }), timeZone: "UTC" });
}

function monthName(month: number): string {
  return formatDate(new Date(Date.UTC(2000, month - 1, 1)), { month: "long", timeZone: "UTC" });
}

function DetailValue({ d }: { d: ContactDetail }): JSX.Element {
  const text = cleanContactText(d.value);
  if (d.kind === "address" && d.address) {
    return (
      <span className="contact-detail-value contact-detail-lines">{addressLines(d.address).join("\n")}</span>
    );
  }
  if (d.kind === "birthday") return <span className="contact-detail-value">{dayText(d.value)}</span>;
  const href = d.kind === "phone" ? phoneHref(text) : d.kind === "url" ? webAddress(text) : null;
  if (href) {
    return (
      <a
        className="contact-detail-value"
        href={href}
        {...(d.kind === "url" ? { target: "_blank", rel: "noopener noreferrer" } : {})}
      >
        {text}
      </a>
    );
  }
  return <span className={d.kind === "note" ? "contact-detail-value contact-detail-lines" : "contact-detail-value"}>{text}</span>;
}

type Row = { key: number; draft: DetailDraft; problem: DetailProblem | null };

export function ContactDetails({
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
  const headingId = useId();
  const [rows, setRows] = useState<Row[] | null>(null);
  // The list the draft was made from: what a save compares the server's with.
  const [base, setBase] = useState<ContactDetail[]>([]);
  const [addKind, setAddKind] = useState<ContactDetailKind>("phone");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const nextKey = useRef(0);
  const focusRow = useRef<number | null>(null);
  const form = useRef<HTMLFormElement | null>(null);
  const opener = useRef<HTMLButtonElement | null>(null);
  const addButton = useRef<HTMLButtonElement | null>(null);
  const wasEditing = useRef(false);

  // Focus follows the work: a new entry's first field; the opener when the
  // form closes.
  useEffect(() => {
    if (focusRow.current !== null) {
      form.current?.querySelector<HTMLElement>(`[data-row="${focusRow.current}"] [data-first]`)?.focus();
      focusRow.current = null;
    }
    if (wasEditing.current && rows === null) opener.current?.focus();
    wasEditing.current = rows !== null;
  }, [rows]);

  // A server before 2.3 sends no details: nothing to show or to offer.
  const details = c.details;
  if (!details) return null;

  const rowOf = (draft: DetailDraft): Row => ({ key: nextKey.current++, draft, problem: null });
  const open = (): void => {
    const next = details.map((d) => rowOf(detailDraftOf(d)));
    if (next.length === 0) {
      next.push(rowOf(newDetailDraft("phone")));
    }
    focusRow.current = next[0]!.key;
    setBase(details);
    setError(null);
    setRows(next);
  };
  const edit = (key: number, change: Partial<DetailDraft>): void =>
    setRows((rs) => rs && rs.map((r) => (r.key === key ? { ...r, problem: null, draft: { ...r.draft, ...change } } : r)));
  const close = (): void => {
    setRows(null);
    setError(null);
  };

  const save = async (): Promise<void> => {
    if (!rows || busy) return;
    const list: DetailInput[] = [];
    let firstBad: number | null = null;
    const checked = rows.map((r) => {
      const out = detailInput(r.draft);
      if (out.ok) list.push(out.value);
      else firstBad ??= r.key;
      return { ...r, problem: out.ok ? null : out.problem };
    });
    if (firstBad !== null) {
      focusRow.current = firstBad;
      setRows(checked);
      return;
    }
    setBusy(true);
    setError(null);
    const fail = (e: ContactError): void => {
      setBusy(false);
      setError(contactErrorText(e));
    };
    const now = await api.get(c.id);
    if (!now.ok) return fail(now.error);
    if (!now.value) return fail("notFound");
    if (!sameDetails(now.value.details ?? [], base)) {
      setBusy(false);
      setError(t("contacts.details.changed"));
      return;
    }
    const out = await api.update(c.id, { details: list });
    if (!out.ok) return fail(out.error);
    setBusy(false);
    close();
    onMessage(t("contacts.details.saved"));
    onChanged();
  };

  return (
    <section className="contact-section" aria-labelledby={headingId}>
      <h2 id={headingId} className="contact-section-heading">
        {t("contacts.details")}
      </h2>
      {rows === null ? (
        <>
          {details.length === 0 ? (
            <p className="field-hint">{t("contacts.details.none")}</p>
          ) : (
            <dl className="contact-details">
              {details.map((d) => (
                <div key={d.id} className="contact-detail">
                  <dt>
                    {t(KIND_TEXT[d.kind] ?? "contacts.details.kind.other")}
                    {cleanContactText(d.label) !== "" ? (
                      <span className="contact-detail-label"> ({cleanContactText(d.label)})</span>
                    ) : null}
                  </dt>
                  <dd>
                    <DetailValue d={d} />
                  </dd>
                </div>
              ))}
            </dl>
          )}
          <p>
            <button type="button" ref={opener} className="button button-quiet contact-details-edit" onClick={open}>
              {details.length === 0 ? t("contacts.details.add.first") : t("contacts.details.edit")}
            </button>
          </p>
        </>
      ) : (
        <form
          ref={form}
          className="contact-details-form"
          noValidate
          onSubmit={(ev) => {
            ev.preventDefault();
            void save();
          }}
        >
          {rows.map((r, i) => (
            <DetailFields
              key={r.key}
              row={r}
              number={i + 1}
              onEdit={(change) => edit(r.key, change)}
              onRemove={() => {
                setRows(rows.filter((x) => x.key !== r.key));
                addButton.current?.focus();
              }}
            />
          ))}
          {rows.length === 0 ? <p className="field-hint">{t("contacts.details.emptied")}</p> : null}
          <div className="contact-details-add">
            <label className="field-label" htmlFor={`${headingId}-kind`}>
              {t("contacts.details.add.kind")}
            </label>
            <select
              id={`${headingId}-kind`}
              className="select"
              value={addKind}
              onChange={(ev) => setAddKind(ev.target.value as ContactDetailKind)}
            >
              {DETAIL_KINDS.map((k) => (
                <option key={k} value={k}>
                  {t(KIND_TEXT[k])}
                </option>
              ))}
            </select>
            <button
              type="button"
              ref={addButton}
              className="button"
              disabled={rows.length >= MAX_DETAILS}
              onClick={() => {
                const row = rowOf(newDetailDraft(addKind));
                focusRow.current = row.key;
                setRows([...rows, row]);
              }}
            >
              {t("contacts.details.add")}
            </button>
            {rows.length >= MAX_DETAILS ? (
              <p className="field-hint">{t("contacts.details.full", { max: formatNumber(MAX_DETAILS) })}</p>
            ) : null}
          </div>
          {error ? (
            <p className="field-error" role="alert">
              {error}
            </p>
          ) : null}
          <div className="sheet-actions">
            <button
              type="button"
              className="button"
              disabled={busy}
              onClick={() => {
                close();
                // What is shown next should be what the server has now.
                if (error) onChanged();
              }}
            >
              {t("action.cancel")}
            </button>
            <button type="submit" className="button button-primary" disabled={busy}>
              {t("contacts.details.save")}
            </button>
          </div>
        </form>
      )}
    </section>
  );
}

function DetailFields({
  row,
  number,
  onEdit,
  onRemove,
}: {
  row: Row;
  number: number;
  onEdit: (change: Partial<DetailDraft>) => void;
  onRemove: () => void;
}): JSX.Element {
  const id = useId();
  const d = row.draft;
  const kind = t(KIND_TEXT[d.kind]);
  const problemId = `${id}-problem`;
  const invalid = row.problem
    ? { "aria-invalid": true as const, "aria-describedby": problemId }
    : {};
  // A label's own problem belongs to the label field, the rest to the value.
  const onLabel = row.problem === "labelTooLong";
  const valueInvalid = onLabel ? {} : invalid;

  let value: JSX.Element;
  if (d.kind === "address") {
    value = (
      <div className="contact-detail-parts">
        {PART_FIELDS.map(({ part, text }, i) => (
          <div key={part} className="field">
            <label className="field-label" htmlFor={`${id}-${part}`}>
              {t(text)}
            </label>
            {part === "street" ? (
              <textarea
                id={`${id}-${part}`}
                className="textarea contact-detail-street"
                rows={2}
                autoComplete="off"
                data-first={i === 0 ? "" : undefined}
                value={d.address[part]}
                onChange={(ev) => onEdit({ address: { ...d.address, [part]: ev.target.value } })}
                {...valueInvalid}
              />
            ) : (
              <input
                id={`${id}-${part}`}
                className="text-input"
                autoComplete="off"
                value={d.address[part]}
                onChange={(ev) => onEdit({ address: { ...d.address, [part]: ev.target.value } })}
              />
            )}
          </div>
        ))}
      </div>
    );
  } else if (d.kind === "birthday") {
    const b = d.birthday;
    value = (
      <div className="contact-detail-birthday">
        <div className="field">
          <label className="field-label" htmlFor={`${id}-month`}>
            {t("contacts.details.birthday.month")}
          </label>
          <select
            id={`${id}-month`}
            className="select"
            data-first=""
            value={b.month}
            onChange={(ev) => onEdit({ birthday: { ...b, month: ev.target.value } })}
            {...valueInvalid}
          >
            <option value="">{t("contacts.details.birthday.choose")}</option>
            {Array.from({ length: 12 }, (_, i) => (
              <option key={i + 1} value={String(i + 1)}>
                {monthName(i + 1)}
              </option>
            ))}
          </select>
        </div>
        <div className="field">
          <label className="field-label" htmlFor={`${id}-day`}>
            {t("contacts.details.birthday.day")}
          </label>
          <input
            id={`${id}-day`}
            className="text-input"
            inputMode="numeric"
            maxLength={2}
            autoComplete="off"
            value={b.day}
            onChange={(ev) => onEdit({ birthday: { ...b, day: ev.target.value } })}
            {...valueInvalid}
          />
        </div>
        <div className="field">
          <label className="field-label" htmlFor={`${id}-year`}>
            {t("contacts.details.birthday.year")}
          </label>
          <input
            id={`${id}-year`}
            className="text-input"
            inputMode="numeric"
            maxLength={4}
            autoComplete="off"
            value={b.year}
            onChange={(ev) => onEdit({ birthday: { ...b, year: ev.target.value } })}
            {...valueInvalid}
          />
        </div>
      </div>
    );
  } else {
    const shared = {
      id: `${id}-value`,
      value: d.value,
      autoComplete: "off",
      "data-first": "",
      onChange: (ev: React.ChangeEvent<HTMLInputElement | HTMLTextAreaElement>) => onEdit({ value: ev.target.value }),
      ...valueInvalid,
    };
    value = (
      <div className="field">
        <label className="field-label" htmlFor={`${id}-value`}>
          {kind}
        </label>
        {d.kind === "note" ? (
          <textarea className="textarea" rows={3} {...shared} />
        ) : (
          <input
            className="text-input"
            type={d.kind === "phone" ? "tel" : "text"}
            inputMode={d.kind === "url" ? "url" : undefined}
            {...shared}
          />
        )}
      </div>
    );
  }

  return (
    <fieldset className="contact-detail-fields" data-row={row.key}>
      <legend>{t("contacts.details.entry", { kind, number: formatNumber(number) })}</legend>
      {value}
      <div className="field">
        <label className="field-label" htmlFor={`${id}-label`}>
          {t("contacts.details.label")}
        </label>
        <input
          id={`${id}-label`}
          className="text-input"
          autoComplete="off"
          value={d.label}
          onChange={(ev) => onEdit({ label: ev.target.value })}
          {...(onLabel ? invalid : {})}
        />
      </div>
      {row.problem ? (
        <p id={problemId} className="field-error" role="alert">
          {t(PROBLEM_TEXT[row.problem])}
        </p>
      ) : null}
      <button
        type="button"
        className="button button-quiet"
        aria-label={t("contacts.details.remove.named", { kind, number: formatNumber(number) })}
        onClick={onRemove}
      >
        {t("contacts.details.remove")}
      </button>
    </fieldset>
  );
}
