// SPDX-License-Identifier: AGPL-3.0-only

// AI HELP WHILE WRITING (ADR-068, #358): a reply to start from, and corrections to what
// the person wrote. Both only change the draft, one press at a time. Nothing here can
// send, schedule or save.

import { useRef, useState } from "react";
import type { JSX } from "react";

import type { Id } from "@mailroom/client-core/jmap";
import { stripBidiControls } from "@mailroom/client-core/mail";
import { useAIModel } from "../../aiHelp";
import { t } from "../../i18n";
import { useApp } from "../../state";
import { AskRow, askOf } from "./AskRow";
import type { Ask } from "./AskRow";
import { afterMaking, corrections, ownText, withCorrection } from "./corrections";
import type { Correction } from "./corrections";

/** What Assist/improve takes (docs/api/assist.md). */
const MOST_BYTES = 20_000;

export interface Draft {
  body: string;
  rich: boolean;
  /** The person's signatures, in the same form. */
  signatures: readonly string[];
}

/** The changes, each with its own buttons. */
function Changes({
  sent,
  corrected,
  draft,
  onBody,
}: {
  sent: string;
  corrected: string;
  draft: Draft;
  onBody: (body: string) => void;
}): JSX.Element {
  const [left, setLeft] = useState<Correction[] | null>(() => corrections(sent, corrected));
  const [decided, setDecided] = useState(false);
  /** What the draft says as far as these changes know. */
  const [known, setKnown] = useState(sent);
  const list = useRef<HTMLUListElement>(null);
  const said = useRef<HTMLParagraphElement>(null);

  if (left === null) return <p>{t("ask.improve.another")}</p>;
  if (left.length === 0)
    return (
      <p ref={said} tabIndex={-1}>
        {t(decided ? "ask.improve.done" : "ask.improve.none")}
      </p>
    );
  // The places are places in the text that was sent.
  if (ownText(draft.body, draft.rich, draft.signatures) !== known) return <p>{t("ask.improve.stale")}</p>;

  const decide = (c: Correction, make: boolean, i: number): void => {
    if (make) {
      const body = withCorrection(draft.body, draft.rich, c);
      setKnown(ownText(body, draft.rich, draft.signatures));
      onBody(body);
    }
    setLeft(make ? afterMaking(left, c) : left.filter((x) => x !== c));
    setDecided(true);
    // The buttons go with the change, so focus moves on to the next one.
    requestAnimationFrame(() => {
      const items = list.current?.querySelectorAll<HTMLElement>("li");
      const next = items?.[Math.min(i, items.length - 1)]?.querySelector("button");
      (next ?? said.current)?.focus();
    });
  };
  return (
    <ul className="ask-points" ref={list}>
      {left.map((c, i) => (
        <li key={`${c.at} ${c.was} ${c.now}`}>
          <span className="ask-text ask-change">
            {c.before}
            {c.was ? <del>{c.was}</del> : null}
            {c.now ? <ins>{stripBidiControls(c.now)}</ins> : null}
            {c.after}
          </span>
          <span className="ask-row">
            <button type="button" className="button button-quiet" onClick={() => decide(c, true, i)}>
              {t("ask.improve.make")}
            </button>
            <button type="button" className="button button-quiet" onClick={() => decide(c, false, i)}>
              {t("ask.improve.leave")}
            </button>
          </span>
        </li>
      ))}
    </ul>
  );
}

export function ComposeAsks({
  replyTo,
  secret,
  draft,
  onReply,
  onBody,
}: {
  /** The message a reply can be drafted for. */
  replyTo: Id | null;
  /** The draft will be encrypted, or answers mail that was: nothing of it is sent. */
  secret: boolean;
  draft: Draft;
  onReply: (text: string) => void;
  onBody: (body: string) => void;
}): JSX.Element | null {
  const { client } = useApp();
  const model = useAIModel();
  const sent = useRef("");
  if (!model) return null;
  if (secret) return <p className="hint ask">{t("ask.improve.secret")}</p>;

  const asks: Ask[] = [];
  if (replyTo)
    asks.push(
      askOf(
        client,
        "Assist/draftReplies",
        { emailId: replyTo },
        { label: t("ask.reply"), title: t("ask.reply.title") },
        (a, close) => (
          <ul className="ask-points">
            {a.replies.map((r, i) => (
              <li key={i}>
                <span className="ask-text ask-translation">{stripBidiControls(r)}</span>
                <button
                  type="button"
                  className="button button-quiet"
                  onClick={() => {
                    onReply(stripBidiControls(r));
                    close();
                  }}
                >
                  {t("ask.reply.use")}
                </button>
              </li>
            ))}
          </ul>
        ),
      ),
    );
  const own = ownText(draft.body, draft.rich, draft.signatures);
  if (own.trim() !== "") {
    const improve = askOf(
      client,
      "Assist/improve",
      { text: own },
      { label: t("ask.improve"), title: t("ask.improve.title"), wrote: "ask.improve.wrote" },
      (a) => <Changes sent={sent.current} corrected={a.text} draft={draft} onBody={onBody} />,
    );
    asks.push({
      ...improve,
      run: async (signal) => {
        sent.current = own;
        if (new TextEncoder().encode(own).length > MOST_BYTES) return { ok: false, why: "tooLong" };
        return improve.run(signal);
      },
    });
  }
  if (asks.length === 0) return null;
  return <AskRow model={model} label={t("ask.group.draft")} asks={asks} />;
}
