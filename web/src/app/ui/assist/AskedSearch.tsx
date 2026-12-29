// SPDX-License-Identifier: AGPL-3.0-only

// A SEARCH ASKED IN PLAIN WORDS (ADR-068, #359), above the results.
//
// The words were searched for already when this is offered, so when no answer comes those
// results stay. An answer is a search in Mailroom's own operators. It goes into
// the search box like any other and its parts are shown here, because the harm would be
// a search that is narrower than the person thinks: then mail they have seems not to exist.

import { useEffect, useRef, useSyncExternalStore } from "react";
import type { JSX } from "react";

import { hasTopLevelOr, segments, stripBidiControls } from "@mailroom/client-core/mail";
import type { View } from "@mailroom/client-core/sync";
import { useAIModel } from "../../aiHelp";
import { t } from "../../i18n";
import { useApp } from "../../state";
import { browserTimeZone } from "../settings/notifyPrefs";
import { AskRow, askOf } from "./AskRow";

type SearchView = Extract<View, { kind: "search" }>;

/** What was asked, and the search it became. In memory only. */
interface Asked {
  question: string;
  query: string;
  provider: string;
}
let asked: Asked | null = null;
const listeners = new Set<() => void>();
function setAsked(next: Asked | null): void {
  asked = next;
  for (const l of listeners) l();
}
const subscribe = (l: () => void): (() => void) => {
  listeners.add(l);
  return () => listeners.delete(l);
};

/** What Assist/search takes (docs/api/assist.md). */
const MOST_BYTES = 500;

/** Whether a search could be a question: several plain words, no operators. */
export function canBeAQuestion(query: string): boolean {
  const parts = segments(query);
  if (parts.some((p) => p.kind !== "word" || p.field !== "" || p.negated || p.quoted)) return false;
  // Languages written without spaces ask in one "word".
  return (parts.length > 2 || /[\u3040-\u30ff\u4e00-\u9fff\u0e00-\u0e7f]{5}/.test(query)) && new TextEncoder().encode(query).length <= MOST_BYTES;
}

export function AskedSearch({ view, setView }: { view: SearchView; setView: (v: View) => void }): JSX.Element | null {
  const { client } = useApp();
  const model = useAIModel();
  const now = useSyncExternalStore(subscribe, () => asked);
  if (now && now.query === view.query) return <Reading asked={now} setView={setView} />;
  if (!model || !canBeAQuestion(view.query)) return null;
  const question = view.query;
  const ask = askOf(client, "Assist/search", { text: question, timeZone: browserTimeZone() }, { label: t("ask.search"), title: t("ask.search.title") }, () => null);
  return (
    <div className="ask-search">
      <AskRow
      key={question}
      model={model}
      label={t("ask.group.search")}
      asks={[
        {
          ...ask,
          run: async (signal) => {
            const r = await client.aiAsk("Assist/search", { text: question, timeZone: browserTimeZone() }, signal);
            // Someone who went on typing is not taken back to an older question.
            if (signal.aborted || !r.ok) return r;
            const query = stripBidiControls(r.answer.query).trim();
            if (query === "") return { ok: false, why: "failed" };
            setAsked({ question, query, provider: r.answer.provider });
            setView({ kind: "search", query });
            return r;
          },
        },
      ]}
    />
    </div>
  );
}

/** How the question was read: every part, each of which can be taken out. */
function Reading({ asked: a, setView }: { asked: Asked; setView: (v: View) => void }): JSX.Element {
  const box = useRef<HTMLElement>(null);
  // The button that asked is gone, so focus moves here once. Not when it was elsewhere.
  useEffect(() => {
    if (document.activeElement === null || document.activeElement === document.body) box.current?.focus();
  }, [a.question]);
  // Taking one part out of "a OR b from:x" changes what the rest means.
  const parts = hasTopLevelOr(a.query) ? [a.query] : segments(a.query).map((s) => s.raw);
  const without = (i: number): void => {
    const query = parts.filter((_, n) => n !== i).join(" ");
    setAsked({ ...a, query });
    setView({ kind: "search", query });
    box.current?.focus();
  };
  return (
    <section className="ask-answer ask-search" aria-label={t("ask.search.title")} tabIndex={-1} ref={box}>
      <p className="ask-text">{t("ask.search.asked", { question: a.question })}</p>
      <ul className="ask-parts" aria-label={t("ask.search.parts")}>
        {parts.map((p, i) => (
          <li key={`${i} ${p}`} className="ask-part">
            <span className="ask-text">{p}</span>
            {parts.length > 1 ? (
              <button type="button" className="button button-quiet" aria-label={t("ask.search.without", { part: p })} onClick={() => without(i)}>
                <span aria-hidden="true">✕</span>
              </button>
            ) : null}
          </li>
        ))}
      </ul>
      <p className="ask-note">{t("ask.search.wrote", { name: a.provider })}</p>
      <button
        type="button"
        className="button button-quiet"
        onClick={() => {
          setAsked(null);
          setView({ kind: "search", query: a.question });
        }}
      >
        {t("ask.search.words")}
      </button>
    </section>
  );
}
