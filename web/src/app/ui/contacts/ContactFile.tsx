// SPDX-License-Identifier: AGPL-3.0-only

// CONTACTS FROM A FILE (#641, ADR-086). The file is read first, and nothing is added
// until the person has seen what it would do. What is not taken over is said, too.

import { useEffect, useId, useRef, useState } from "react";
import type { JSX } from "react";

import type { ContactFileAnswer, ContactFileReport, Id } from "@mailroom/client-core/jmap";
import { t, tCount } from "../../i18n";
import type { MessageKey } from "../../i18n";

export interface ContactFileApi {
  /** The upload's blobId, or null when it failed. */
  uploadContactFile(file: Blob): Promise<Id | null>;
  contactFile(what: "preview" | "import", blobId: Id, start: boolean, onePerson?: Record<number, Id[]>): Promise<ContactFileAnswer | null>;
}

/** How long to wait before asking again. */
export const ASK_AGAIN = 1000;

type Step =
  | { kind: "choose" }
  | { kind: "busy"; what: "preview" | "import" }
  | { kind: "failed"; what: "upload" | "preview" | "import"; reason: string }
  | { kind: "preview" | "done"; report: ContactFileReport };

const ERRORS: Record<string, MessageKey> = {
  upload: "contacts.file.error.upload",
  unreachable: "contacts.file.error.unreachable",
  notContacts: "contacts.file.error.notContacts",
  columns: "contacts.file.error.columns",
  tooLarge: "contacts.file.error.tooLarge",
  tooMany: "contacts.file.error.tooMany",
  busy: "contacts.file.error.busy",
  unavailable: "contacts.file.error.unavailable",
};
/** Another file is the way on from these. */
const FINAL = ["notContacts", "columns", "tooLarge", "tooMany", "unavailable"];

const counted = (rows: [string, number][]): string[] => rows.filter(([, n]) => n > 0).map(([key, n]) => tCount(key, n));
const named = (key: MessageKey, names: string[]): string[] => (names.length > 0 ? [t(key, { names: names.join(", ") })] : []);

function added(r: ContactFileReport): string[] {
  return [
    ...counted([
      ["contacts.file.new", r.newContacts],
      ["contacts.file.updated", r.updated],
      ["contacts.file.joined", r.joined],
      ["contacts.file.photos", r.photos],
    ]),
    ...named("contacts.file.groups", r.groups),
    ...counted([
      ["contacts.file.same", r.alreadyHere],
      ["contacts.file.keepsName", r.keepsName],
    ]),
  ];
}

function notAdded(r: ContactFileReport): string[] {
  return [
    ...counted([
      ["contacts.file.ask", r.ask],
      ["contacts.file.self", r.self],
      ["contacts.file.unreadable", r.unreadable],
      ["contacts.file.shared", r.sharedAddresses],
      ["contacts.file.bad", r.badAddresses],
      ["contacts.file.birthdays", r.unclearBirthdays],
      ["contacts.file.leftOut", r.leftOut],
    ]),
    ...named("contacts.file.columns", r.columnsNotUsed),
    ...named("contacts.file.inBook", r.groupsInBook),
  ];
}

function List({ of }: { of: string[] }): JSX.Element {
  return (
    <ul>
      {of.map((line) => (
        <li key={line}>{line}</li>
      ))}
    </ul>
  );
}

export function ContactFile({ api, onChanged }: { api: ContactFileApi; onChanged: () => void }): JSX.Element {
  const [step, setStep] = useState<Step>({ kind: "choose" });
  const [name, setName] = useState("");
  const [one, setOne] = useState<ReadonlySet<number>>(new Set());
  const blob = useRef<Id | null>(null);
  const file = useRef<File | null>(null);
  const gone = useRef(false);
  const heading = useRef<HTMLHeadingElement | null>(null);
  const id = useId();
  useEffect(() => {
    gone.current = false;
    return () => {
      gone.current = true;
    };
  }, []);
  // The buttons that had the focus go away with each step.
  useEffect(() => {
    if (step.kind === "preview" || step.kind === "done") heading.current?.focus();
  }, [step.kind]);

  /** Starts it, or with `start` false only asks how it went. */
  const run = async (what: "preview" | "import", start: boolean, onePerson: Record<number, Id[]> = {}): Promise<void> => {
    const of = blob.current;
    if (of === null) return;
    setStep({ kind: "busy", what });
    let r = await api.contactFile(what, of, start, onePerson);
    while (r?.status === "running" && !gone.current && blob.current === of) {
      await new Promise((done) => setTimeout(done, ASK_AGAIN));
      r = await api.contactFile(what, of, false);
    }
    if (what === "import") onChanged();
    if (gone.current || blob.current !== of) return;
    if (r?.report) setStep({ kind: what === "import" ? "done" : "preview", report: r.report });
    else setStep({ kind: "failed", what, reason: r === null ? "unreachable" : (r.reason ?? "failed") });
  };

  const read = async (f: File): Promise<void> => {
    file.current = f;
    blob.current = null;
    setName(f.name);
    setOne(new Set());
    setStep({ kind: "busy", what: "preview" });
    const sent = await api.uploadContactFile(f);
    // Another one was chosen in the meantime.
    if (gone.current || file.current !== f) return;
    blob.current = sent;
    if (sent === null) setStep({ kind: "failed", what: "upload", reason: "upload" });
    else await run("preview", true);
  };

  const add = (r: ContactFileReport): void => {
    const joins = r.questions.filter((q) => one.has(q.entry)).map((q) => [q.entry, q.contactIds]);
    void run("import", true, Object.fromEntries(joins) as Record<number, Id[]>);
  };

  const again = (failed: Extract<Step, { kind: "failed" }>): void => {
    if (failed.what === "upload") {
      if (file.current) void read(file.current);
    } else if (failed.what === "import" && failed.reason !== "unreachable") {
      // What was added is there now, so it is looked at again first.
      void run("preview", true);
    } else {
      void run(failed.what, failed.reason !== "unreachable");
    }
  };

  const restart = (): void => {
    file.current = blob.current = null;
    setStep({ kind: "choose" });
  };
  const another = (
    <button type="button" className="button button-quiet" onClick={restart}>
      {t("contacts.file.another")}
    </button>
  );

  if (step.kind === "choose")
    return (
      <div className="contacts-file">
        <label className="field-label" htmlFor={id}>
          {t("contacts.file.choose")}
        </label>
        <input
          id={id}
          type="file"
          accept=".vcf,.vcard,.csv,.tsv,.txt,text/vcard,text/x-vcard,text/csv"
          aria-describedby={`${id}-hint`}
          onChange={(ev) => {
            const f = ev.target.files?.[0];
            if (f) void read(f);
          }}
        />
        <p className="field-hint" id={`${id}-hint`}>
          {t("contacts.file.hint")}
        </p>
      </div>
    );
  if (step.kind === "busy")
    return (
      <p className="contacts-file field-hint" role="status">
        {step.what === "import" ? t("contacts.file.adding") : t("contacts.file.reading", { name })}
      </p>
    );
  if (step.kind === "failed")
    return (
      <div className="contacts-file">
        <p className="field-error" role="alert">
          {t(ERRORS[step.reason] ?? "contacts.file.error.failed")}
        </p>
        <div className="own-key-actions">
          {FINAL.includes(step.reason) ? null : (
            <button type="button" className="button" onClick={() => again(step)}>
              {t("contacts.file.retry")}
            </button>
          )}
          {another}
        </div>
      </div>
    );

  const { report } = step;
  const out = notAdded(report);
  const asks = step.kind === "preview" ? report.questions : [];
  const going = report.newContacts + report.updated + asks.filter((q) => one.has(q.entry)).length;
  return (
    <div className="contacts-file" role="group" aria-labelledby={`${id}-title`}>
      <h2 id={`${id}-title`} tabIndex={-1} ref={heading}>
        {t(step.kind === "done" ? "contacts.file.done" : "contacts.file.title", { name })}
      </h2>
      {report.newContacts + report.updated === 0 ? <p>{t("contacts.file.nothing")}</p> : null}
      <List of={added(report)} />
      {out.length > 0 ? (
        <>
          <h3>{t("contacts.file.out")}</h3>
          <List of={out} />
        </>
      ) : null}
      {asks.length > 0 ? (
        <fieldset aria-describedby={`${id}-asks`}>
          <legend>{t("contacts.file.questions")}</legend>
          <p className="field-hint" id={`${id}-asks`}>
            {t("contacts.file.questions.hint")}
          </p>
          {asks.map((q) => (
            <label key={q.entry} className="contacts-file-ask">
              <input
                type="checkbox"
                checked={one.has(q.entry)}
                onChange={(ev) => {
                  const next = new Set(one);
                  if (ev.target.checked) next.add(q.entry);
                  else next.delete(q.entry);
                  setOne(next);
                }}
              />
              <span>
                {q.name || t("contacts.noName")}
                <span className="contacts-row-address">{q.addresses.join(", ")}</span>
              </span>
            </label>
          ))}
          {report.ask > asks.length ? <p className="field-hint">{t("contacts.file.questions.more", { count: asks.length })}</p> : null}
        </fieldset>
      ) : null}
      {step.kind === "preview" ? <p className="field-hint">{t("contacts.file.after")}</p> : null}
      <div className="own-key-actions">
        {step.kind === "preview" && going > 0 ? (
          <button type="button" className="button button-primary" onClick={() => add(report)}>
            {tCount("contacts.file.add", going)}
          </button>
        ) : null}
        {another}
      </div>
    </div>
  );
}
