// SPDX-License-Identifier: AGPL-3.0-only

// WHERE THE PERSON STANDS WITH AI HELP (ADR-068), once for the whole app. Every control
// that asks a language model is there only while this says a model may be asked, so
// turning it off in Settings takes them all away at once.

import { useCallback, useEffect, useSyncExternalStore } from "react";

import type { AIHelp, AIProvider } from "@mailroom/client-core/jmap";
import { useApp, useMailState } from "./state";

/** What this needs of the client. */
export interface AIHelpSource {
  aiProviders(): AIProvider[] | null;
  aiHelp(): Promise<AIHelp | null>;
}

export type AIHelpReading = { kind: "asking" } | { kind: "failed" } | { kind: "loaded"; help: AIHelp };

interface Standing {
  reading: AIHelpReading;
  asked: number;
  listeners: Set<() => void>;
}
const standings = new WeakMap<AIHelpSource, Standing>();

function standingOf(source: AIHelpSource): Standing {
  let s = standings.get(source);
  if (!s) standings.set(source, (s = { reading: { kind: "asking" }, asked: 0, listeners: new Set() }));
  return s;
}

function publish(s: Standing, reading: AIHelpReading): void {
  s.reading = reading;
  for (const l of s.listeners) l();
}

/** Asks the server again. An answer that something newer overtook is dropped. */
export async function refreshAIHelp(source: AIHelpSource): Promise<void> {
  const s = standingOf(source);
  const mine = ++s.asked;
  const help = await source.aiHelp();
  if (mine === s.asked) publish(s, help === null ? { kind: "failed" } : { kind: "loaded", help });
}

function useReading(source: AIHelpSource): AIHelpReading {
  const s = standingOf(source);
  return useSyncExternalStore(
    useCallback(
      (l) => {
        s.listeners.add(l);
        return () => s.listeners.delete(l);
      },
      [s],
    ),
    () => s.reading,
  );
}

/** For the settings page, which reads it afresh each time it opens. */
export function useAIHelp(
  source: AIHelpSource,
  sessionReady: boolean,
): { reading: AIHelpReading; change: (h: AIHelp) => void } {
  const reading = useReading(source);
  useEffect(() => {
    if (sessionReady && source.aiProviders() !== null) void refreshAIHelp(source);
  }, [source, sessionReady]);
  const change = useCallback(
    (help: AIHelp) => {
      const s = standingOf(source);
      s.asked++;
      publish(s, { kind: "loaded", help });
    },
    [source],
  );
  return { reading, change };
}

/** The language model that may be asked now, or null: then nothing about it is shown. */
export function useAIModel(): AIProvider | null {
  const { client } = useApp();
  const ready = Boolean(useMailState().accountId);
  const reading = useReading(client);
  const exists = ready && client.aiProviders() !== null;
  useEffect(() => {
    if (exists && standingOf(client).asked === 0) void refreshAIHelp(client);
  }, [client, exists]);
  if (!exists || reading.kind !== "loaded" || reading.help.askAgain) return null;
  return reading.help.provider;
}
