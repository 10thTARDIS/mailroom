// SPDX-License-Identifier: AGPL-3.0-only

// FILTERS FROM GMAIL (#641, ADR-087). The file is read first, and no rule is added until
// the person has seen what each filter becomes. A filter that can't be a rule is listed
// with the reason, because it goes on working only in Gmail.

import { useEffect, useId, useRef, useState } from "react";
import type { JSX } from "react";

import type { Id, RuleFileAnswer, RuleFileReport, RuleFileRule } from "@mailroom/client-core/jmap";
import { stripBidiControls } from "@mailroom/client-core/mail";
import { t, tCount } from "../i18n";
import type { MessageKey } from "../i18n";

export interface RuleFileClient {
  upload(file: Blob): Promise<{ blobId: Id }>;
  ruleFile(what: "preview" | "import", blobId: Id): Promise<RuleFileAnswer | null>;
}

type Step =
  | { kind: "choose" }
  | { kind: "busy"; what: "preview" | "import" }
  | { kind: "failed"; reason: string }
  | { kind: "preview" | "done"; report: RuleFileReport };

/** Another file is the way on from these. */
const FINAL = ["notFilters", "tooLarge", "tooMany", "unavailable"];

/** The text for a word of the server's, or the word itself for one that is new to us. */
function word(prefix: string, name: string, params: Record<string, string> = {}): string {
  const key = `${prefix}.${name}`;
  const said = t(key as MessageKey, params);
  return said === key ? name : said;
}

const criteria = (r: RuleFileRule): string =>
  r.criteria.map((c) => word("rules.file.ask", c.name, { value: stripBidiControls(c.value) })).join(" · ");
const leftOut = (r: RuleFileRule): string => r.leftOut.map((name) => word("rules.file.act", name)).join(", ");
const does = (r: RuleFileRule): string =>
  r.actions.map((a) => (a.labelName === null ? word("rules.action", a.type) : `${word("rules.action", a.type)}: ${stripBidiControls(a.labelName)}`)).join(" · ");

function why(r: RuleFileRule): string[] {
  return r.reasons.map(({ reason, detail }) =>
    reason === "noAction" && r.leftOut.length > 0
      ? t("rules.file.why.noAction.named", { names: leftOut(r) })
      : word("rules.file.why", reason, { detail: stripBidiControls(detail ?? "") }));
}

/** Always on the page: nothing in Settings is behind an opener. */
export function RuleFile(props: { client: RuleFileClient; onChanged: () => void }): JSX.Element {
  return (
    <div className="rule-file">
      <h5>{t("rules.file.heading")}</h5>
      <Steps {...props} />
    </div>
  );
}

function Steps({ client, onChanged }: { client: RuleFileClient; onChanged: () => void }): JSX.Element {
  const [step, setStep] = useState<Step>({ kind: "choose" });
  const file = useRef<File | null>(null);
  const blob = useRef<Id | null>(null);
  const heading = useRef<HTMLHeadingElement | null>(null);
  const id = useId();
  // The buttons that had the focus go away with each step.
  useEffect(() => {
    if (step.kind === "preview" || step.kind === "done") heading.current?.focus();
  }, [step.kind]);
  // What comes back after the panel is closed is for nobody.
  useEffect(() => () => void (file.current = null), []);

  const run = async (what: "preview" | "import", of: File): Promise<void> => {
    if (blob.current === null) return;
    setStep({ kind: "busy", what });
    const r = await client.ruleFile(what, blob.current);
    if (what === "import") onChanged();
    if (file.current !== of) return;
    if (r?.report) setStep({ kind: what === "import" ? "done" : "preview", report: r.report });
    else setStep({ kind: "failed", reason: r?.reason ?? "unreachable" });
  };

  /** Also the way to try again: an import that got no answer may have been done, and its
   * upload is gone then. A new look says what is there. */
  const read = async (f: File): Promise<void> => {
    file.current = f;
    setStep({ kind: "busy", what: "preview" });
    let sent: Id | null = null;
    try {
      sent = (await client.upload(f)).blobId;
    } catch {
      // Said below.
    }
    if (file.current !== f) return;
    blob.current = sent;
    if (sent === null) setStep({ kind: "failed", reason: "upload" });
    else await run("preview", f);
  };

  const name = file.current?.name ?? "";
  const another = (
    <button
      type="button"
      className="button button-quiet"
      onClick={() => {
        file.current = blob.current = null;
        setStep({ kind: "choose" });
      }}
    >
      {t("rules.file.another")}
    </button>
  );

  if (step.kind === "choose")
    return (
      <div className="rule-file-step">
        <label className="field-label" htmlFor={id}>
          {t("rules.file.choose")}
        </label>
        <input
          id={id}
          type="file"
          accept=".xml,text/xml,application/xml"
          aria-describedby={`${id}-hint`}
          onChange={(ev) => {
            const f = ev.target.files?.[0];
            if (f) void read(f);
          }}
        />
        <p className="field-hint" id={`${id}-hint`}>
          {t("rules.file.hint")}
        </p>
      </div>
    );
  if (step.kind === "busy")
    return (
      <p className="field-hint" role="status">
        {step.what === "import" ? t("rules.file.adding") : t("rules.file.reading", { name })}
      </p>
    );
  if (step.kind === "failed")
    return (
      <div className="rule-file-step">
        <p className="field-error" role="alert">
          {word("rules.file.error", step.reason)}
        </p>
        <div className="own-key-actions">
          {FINAL.includes(step.reason) ? null : (
            <button type="button" className="button" onClick={() => file.current && void read(file.current)}>
              {t("rules.file.retry")}
            </button>
          )}
          {another}
        </div>
      </div>
    );

  const { report } = step;
  const all = (state: RuleFileRule["state"]): RuleFileRule[] => report.rules.filter((r) => r.state === state);
  const [fresh, same, taken, unfit] = [all("new"), all("same"), all("taken"), all("unfit")];
  return (
    <div className="rule-file-step" role="group" aria-labelledby={`${id}-title`}>
      <h6 id={`${id}-title`} tabIndex={-1} ref={heading}>
        {t(step.kind === "done" ? "rules.file.done" : "rules.file.title", { name })}
      </h6>
      {fresh.length === 0 ? <p>{t(report.filters === 0 ? "rules.file.empty" : "rules.file.nothing")}</p> : null}
      {fresh.length > 0 ? (
        <>
          <p className="rule-file-group">{tCount("rules.file.new", fresh.length)}</p>
          <ul>
            {fresh.map((r, i) => (
              <li key={i}>
                <span className="rule-name">{criteria(r)}</span>
                <span>{does(r)}</span>
                {r.filters > 1 ? <span className="field-hint">{t("rules.file.joined", { count: r.filters })}</span> : null}
                {r.leftOut.length > 0 ? <span className="field-hint">{t("rules.file.leftOut", { names: leftOut(r) })}</span> : null}
              </li>
            ))}
          </ul>
          {report.newLabels.length > 0 ? <p>{t("rules.file.labels", { names: report.newLabels.map(stripBidiControls).join(", ") })}</p> : null}
        </>
      ) : null}
      {same.length > 0 ? <p>{tCount("rules.file.same", same.length)}</p> : null}
      {taken.length > 0 ? (
        <>
          <p className="rule-file-group">{t("rules.file.taken")}</p>
          <p className="field-hint">{t("rules.file.taken.hint")}</p>
          <ul>
            {taken.map((r, i) => (
              <li key={i}>{stripBidiControls(r.name ?? "")}</li>
            ))}
          </ul>
        </>
      ) : null}
      {unfit.length > 0 ? (
        <>
          <p className="rule-file-group">{tCount("rules.file.unfit", unfit.length)}</p>
          <p className="field-hint">{t("rules.file.unfit.hint")}</p>
          <ul>
            {unfit.map((r, i) => (
              <li key={i}>
                <span className="rule-name">{criteria(r)}</span>
                {why(r).map((line) => (
                  <span key={line}>{line}</span>
                ))}
              </li>
            ))}
          </ul>
        </>
      ) : null}
      {fresh.length > 0 ? <p className="field-hint">{t("rules.file.after")}</p> : null}
      <div className="own-key-actions">
        {step.kind === "preview" && fresh.length > 0 ? (
          <button type="button" className="button button-primary" onClick={() => file.current && void run("import", file.current)}>
            {tCount("rules.file.add", fresh.length)}
          </button>
        ) : null}
        {another}
      </div>
    </div>
  );
}
