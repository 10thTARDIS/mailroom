// SPDX-License-Identifier: AGPL-3.0-only

// ASKING A LANGUAGE MODEL, AND WHAT IT SAID (ADR-068).
//
// A row of buttons, one question at a time, and the answer under them. An answer is a
// stranger's text: anyone who can send mail can influence it. So it is drawn as plain
// text, it names the model that wrote it, and nothing in it does anything by itself.
//
// The answer lives here and nowhere else. The caller gives the row a `key` that changes
// with the mail it is about, so an answer about one thing is never seen beside another.

import { useEffect, useRef, useState } from "react";
import type { JSX, ReactNode } from "react";

import type { AIAnswer, AIProvider, AIQuestions, AIRefusal, AIReply } from "@mailroom/client-core/jmap";
import { refreshAIHelp } from "../../aiHelp";
import { t } from "../../i18n";
import type { MessageKey } from "../../i18n";
import { useApp } from "../../state";

/** One question: its button, and what to draw of the answer. */
export interface Ask {
  key: string;
  label: string;
  title: string;
  /** What stands under the answer, when there is no message to check it against. */
  wrote?: MessageKey;
  run: (signal: AbortSignal) => Promise<AIReply<AIAnswer>>;
  show: (answer: AIAnswer, close: () => void) => ReactNode;
}

interface Asker {
  aiAsk<M extends keyof AIQuestions>(method: M, args: AIQuestions[M][0], signal?: AbortSignal): Promise<AIReply<AIQuestions[M][1]>>;
}

export function askOf<M extends keyof AIQuestions>(
  client: Asker,
  method: M,
  args: AIQuestions[M][0],
  words: { label: string; title: string; wrote?: MessageKey },
  show: (answer: AIQuestions[M][1], close: () => void) => ReactNode,
): Ask {
  return {
    key: method,
    ...words,
    run: (signal) => client.aiAsk(method, args, signal),
    show: (answer, close) => show(answer as AIQuestions[M][1], close),
  };
}

export const REFUSED: Record<AIRefusal, MessageKey> = {
  off: "ask.refused.off",
  askAgain: "ask.refused.askAgain",
  busy: "ask.refused.busy",
  nothingToRead: "ask.refused.nothingToRead",
  overLimit: "ask.refused.overLimit",
  tooLong: "ask.refused.tooLong",
  failed: "ask.refused.failed",
};

type State =
  | { kind: "idle" }
  | { kind: "asking"; ask: Ask }
  | { kind: "answered"; ask: Ask; answer: AIAnswer }
  | { kind: "refused"; why: AIRefusal };

export function AskRow({ model, asks, label }: { model: AIProvider; asks: readonly Ask[]; label: string }): JSX.Element {
  const { client, pushToast } = useApp();
  const [state, setState] = useState<State>({ kind: "idle" });
  const running = useRef<AbortController | null>(null);
  const buttons = useRef(new Map<string, HTMLButtonElement>());
  useEffect(() => () => running.current?.abort(), []);

  const start = async (ask: Ask): Promise<void> => {
    const mine = new AbortController();
    running.current = mine;
    setState({ kind: "asking", ask });
    let reply: AIReply<AIAnswer>;
    try {
      reply = await ask.run(mine.signal);
    } catch {
      return; // Stopped: whoever stopped it has said so already.
    }
    if (mine.signal.aborted) return;
    running.current = null;
    if (reply.ok) {
      setState({ kind: "answered", ask, answer: reply.answer });
      return;
    }
    setState({ kind: "refused", why: reply.why });
    if (reply.why === "off" || reply.why === "askAgain") {
      // The whole row is about to go, so this is said where it stays.
      pushToast({ kind: "error", message: t(REFUSED[reply.why]) });
      void refreshAIHelp(client);
    }
  };
  const stop = (): void => {
    running.current?.abort();
    running.current = null;
    setState({ kind: "idle" });
  };
  const close = (ask: Ask): void => {
    setState({ kind: "idle" });
    buttons.current.get(ask.key)?.focus();
  };

  const asking = state.kind === "asking" ? state.ask : null;
  const status =
    state.kind === "asking"
      ? t("ask.asking", { name: model.name })
      : state.kind === "refused"
        ? t(REFUSED[state.why])
        : state.kind === "answered"
          ? t("ask.answered")
          : "";
  return (
    <div className="ask" role="group" aria-label={label}>
      <div className="ask-row">
        <span className="ask-model">{t("ask.model", { name: model.name })}</span>
        {asks.map((a) => (
          // The button that asks is the one that stops, so focus is never lost to it.
          <button
            key={a.key}
            ref={(el) => {
              if (el) buttons.current.set(a.key, el);
              else buttons.current.delete(a.key);
            }}
            type="button"
            className="button button-quiet"
            disabled={asking !== null && asking.key !== a.key}
            onClick={() => (asking ? stop() : void start(a))}
          >
            {asking?.key === a.key ? t("ask.stop") : a.label}
          </button>
        ))}
      </div>
      <p role="status" className={state.kind === "answered" ? "visually-hidden" : "ask-status"}>
        {status}
      </p>
      {state.kind === "answered" ? (
        <section className="ask-answer" aria-label={state.ask.title}>
          <div className="ask-answer-head">
            <h2>{state.ask.title}</h2>
            <button type="button" className="button button-quiet" onClick={() => close(state.ask)}>
              {t("action.close")}
            </button>
          </div>
          {/* As the caller draws it now: a draft goes on changing under its answer. */}
          {(asks.find((a) => a.key === state.ask.key) ?? state.ask).show(state.answer, () => close(state.ask))}
          {state.answer.isCut ? <p className="ask-note">{t("ask.cut")}</p> : null}
          <p className="ask-note">{t(state.ask.wrote ?? "ask.wrote", { name: state.answer.provider })}</p>
        </section>
      ) : null}
    </div>
  );
}
