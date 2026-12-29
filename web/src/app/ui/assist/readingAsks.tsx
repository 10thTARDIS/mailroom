// SPDX-License-Identifier: AGPL-3.0-only

// WHAT CAN BE ASKED ABOUT MAIL BEING READ (ADR-068): a summary of the conversation, and
// for one message the dates in it and a translation. The original stays on the page
// under every answer.

import { useMemo, useState } from "react";
import type { JSX } from "react";

import type { AIFoundDate, AISummary, Email, Id } from "@mailroom/client-core/jmap";
import { customSnoozeTime, formatWake, isForeign, senderIdentity, stripBidiControls, translationTarget } from "@mailroom/client-core/mail";
import type { EffectiveEmail } from "@mailroom/client-core/sync";
import { useAIModel } from "../../aiHelp";
import { formatDate, formatNumber } from "../../format";
import { activeLocale, browserLanguages, PSEUDO_LOCALE, t } from "../../i18n";
import { useApp } from "../../state";
import { wordsOf } from "../bodyChoice";
import { rowTime } from "../desk/format";
import { browserTimeZone } from "../settings/notifyPrefs";
import { snoozedText } from "../undoText";
import { AskRow, askOf } from "./AskRow";
import type { Ask } from "./AskRow";

/** The languages a person reads, their own choice first. */
export function languagesRead(): string[] {
  const own = activeLocale();
  return [own === PSEUDO_LOCALE ? "en" : own, ...browserLanguages()];
}

function languageName(tag: string): string {
  const own = languagesRead()[0]!;
  return new Intl.DisplayNames([own], { type: "language" }).of(tag) ?? tag;
}

const LEFT_OUT = ["encrypted", "junk", "unreadable", "tooLong"] as const;

function Summary({ answer, messages, onShow }: { answer: AISummary; messages: readonly EffectiveEmail[]; onShow: (id: Id) => void }): JSX.Element {
  const now = Date.now();
  return (
    <>
      <ul className="ask-points">
        {answer.points.map((p, i) => {
          const from = messages.find((m) => m.id === p.emailId);
          const who = from ? senderIdentity(from.from?.[0]) : null;
          return (
            <li key={i}>
              <span className="ask-text">{stripBidiControls(p.text)}</span>{" "}
              {from && who && messages.length > 1 ? (
                <button type="button" className="link-button" onClick={() => onShow(from.id)}>
                  {t("ask.summary.from", { who: who.name || who.address || t("list.noSender"), when: rowTime(from.receivedAt, now) })}
                </button>
              ) : null}
            </li>
          );
        })}
      </ul>
      {answer.points.length === 0 ? <p>{t("ask.summary.none")}</p> : null}
      {answer.dropped > 0 ? <p className="ask-note">{t("ask.summary.dropped", { n: formatNumber(answer.dropped) })}</p> : null}
      {LEFT_OUT.filter((k) => answer.leftOut[k] > 0).map((k) => (
        <p key={k} className="ask-note">
          {t(`ask.leftOut.${k}`, { n: formatNumber(answer.leftOut[k]) })}
        </p>
      ))}
    </>
  );
}

function summaryAsk(client: ReturnType<typeof useApp>["client"], threadId: Id, messages: readonly EffectiveEmail[], onShow: (id: Id) => void): Ask {
  return askOf(
    client,
    "Assist/summarize",
    { threadId, language: translationTarget(languagesRead()), timeZone: browserTimeZone() },
    { label: t(messages.length > 1 ? "ask.summary.conversation" : "ask.summary"), title: t("ask.summary.title") },
    (a) => <Summary answer={a} messages={messages} onShow={onShow} />,
  );
}

/** The conversation's own row, for more than one message. */
export function ThreadAsks({ threadId, messages, onShow }: { threadId: Id; messages: readonly EffectiveEmail[]; onShow: (id: Id) => void }): JSX.Element | null {
  const { client } = useApp();
  const model = useAIModel();
  if (!model || messages.length < 2) return null;
  // A new message makes a summary old, so it is dropped with the row.
  return (
    <AskRow
      key={`${threadId} ${messages.map((m) => m.id).join(" ")}`}
      model={model}
      label={t("ask.group.conversation")}
      asks={[summaryAsk(client, threadId, messages, onShow)]}
    />
  );
}

/** The hour a message comes back at when its words name only a day (snooze.ts). */
const MORNING = "T08:00";

function FoundDate({ item, emailId, onDone }: { item: AIFoundDate; emailId: Id; onDone: () => void }): JSX.Element {
  const { actions, offerUndo } = useApp();
  const named = item.date === null ? "" : item.hasTime ? item.date.slice(0, 16) : `${item.date}${MORNING}`;
  const [at, setAt] = useState(named);
  const wake = customSnoozeTime(at);
  const day = item.date === null ? null : new Date(named);
  const snooze = (): void => {
    if (!wake) return;
    void actions.setSnoozed([emailId], wake);
    offerUndo(snoozedText(1), async () => {
      await actions.setSnoozed([emailId], null);
      return true;
    });
    onDone();
  };
  return (
    <li>
      <q className="ask-text">{stripBidiControls(item.quote)}</q>
      {day ? (
        <p>
          {formatDate(day, {
            weekday: "long",
            day: "numeric",
            month: "long",
            year: "numeric",
            ...(item.hasTime ? { hour: "numeric", minute: "2-digit" } : {}),
          })}
        </p>
      ) : null}
      {day && item.isUnsure ? (
        <label className="ask-day">
          {t("ask.dates.unsure")}
          <input type="datetime-local" className="text-input" value={at} onChange={(ev) => setAt(ev.target.value)} />
        </label>
      ) : null}
      {day ? (
        wake ? (
          <button type="button" className="button" onClick={snooze}>
            {t("ask.dates.snooze", { when: formatWake(wake) })}
          </button>
        ) : (
          <p className="ask-note">{t("ask.dates.past")}</p>
        )
      ) : null}
    </li>
  );
}

/** One message's row. */
export function MessageAsks({
  m,
  alone,
  onShow,
}: {
  m: EffectiveEmail;
  /** The only message of its conversation: then its summary is asked for here. */
  alone: boolean;
  onShow: (id: Id) => void;
}): JSX.Element | null {
  const { client } = useApp();
  const model = useAIModel();
  const reads = languagesRead().join(" ");
  const asked = model !== null;
  const foreign = useMemo(
    () => asked && isForeign(wordsOf(m as Email), reads.split(" ")),
    // The words are in bodyValues, which is replaced when they arrive.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [asked, m.id, (m as Email).bodyValues, reads],
  );
  if (!model) return null;
  const to = translationTarget(reads.split(" "));
  const asks: Ask[] = [];
  if (alone && m.threadId) asks.push(summaryAsk(client, m.threadId, [m], onShow));
  asks.push(
    askOf(
      client,
      "Assist/findDates",
      { emailId: m.id, timeZone: browserTimeZone() },
      { label: t("ask.dates"), title: t("ask.dates.title") },
      (a, close) =>
        a.items.length === 0 ? (
          <p>{t("ask.dates.none")}</p>
        ) : (
          <ul className="ask-points">
            {a.items.map((item, i) => (
              <FoundDate key={i} item={item} emailId={m.id} onDone={close} />
            ))}
          </ul>
        ),
    ),
  );
  if (foreign)
    asks.push(
      askOf(
        client,
        "Assist/translate",
        { emailId: m.id, language: to },
        { label: t("ask.translate", { language: languageName(to) }), title: t("ask.translate.title", { language: languageName(to) }) },
        (a) => (
          <div className="ask-text ask-translation" lang={to} dir="auto">
            {stripBidiControls(a.text)}
          </div>
        ),
      ),
    );
  return <AskRow key={m.id} model={model} label={t("ask.group.message")} asks={asks} />;
}
