// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// SEARCH IN PLAIN WORDS (#359): how the question was read is always on the page and can be
// changed, and when no answer comes the search for the words stands.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { useState } from "react";
import type { JSX } from "react";

import type { AIReply } from "@mailroom/client-core/jmap";
import type { View } from "@mailroom/client-core/sync";
import { settle } from "../../../testing/settle";
import { axeViolations } from "../settings/apikeys/axe.testdata";

const PROVIDER = { name: "Model here", host: "ollama:11434", model: "small", isExternal: false };
let asked: [string, Record<string, unknown>][];
let reply: AIReply<unknown>;
let on: boolean;
const app = vi.hoisted(() => ({ current: {} as Record<string, unknown> }));
vi.mock("../../state", () => ({ useApp: () => app.current, useMailState: () => ({ accountId: "u" }) }));

import { AskedSearch, canBeAQuestion } from "./AskedSearch";

let host: HTMLDivElement;
let root: Root;
let query: string;
let go: (v: View) => void;

function Harness({ initial }: { initial: string }): JSX.Element {
  const [view, setView] = useState<View>({ kind: "search", query: initial });
  go = setView;
  if (view.kind !== "search") return <p>elsewhere</p>;
  query = view.query;
  return <main><h1>Search</h1><AskedSearch view={view} setView={setView} /></main>;
}
async function open(initial: string): Promise<void> {
  flushSync(() => root.render(<Harness key={initial} initial={initial} />));
  await settle();
}
const button = (label: string): HTMLButtonElement | undefined =>
  [...host.querySelectorAll("button")].find((b) => (b.getAttribute("aria-label") ?? b.textContent) === label);
async function press(label: string): Promise<void> {
  flushSync(() => button(label)!.click());
  await settle();
}
const ASK = "Read this as a question";
const QUESTION = "unread mail from Ann since March";

beforeEach(() => {
  asked = [];
  on = true;
  app.current = {
    client: {
      aiProviders: () => [PROVIDER],
      aiHelp: async () => ({ provider: on ? { ...PROVIDER, agreedAt: "2026-11-02T10:00:00Z" } : null, askAgain: false, tokenLimit: 9, tokensUsed: 0 }),
      aiAsk: async (method: string, args: Record<string, unknown>) => {
        asked.push([method, args]);
        return reply;
      },
    },
    pushToast: () => 1,
  };
  reply = { ok: true, answer: { provider: "Model here", isExternal: false, isCut: false, query: "from:ann@example.com after:2026-03-01 is:unread" } };
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

describe("a search in plain words", () => {
  it("shows every part of what is searched for, and each can be taken out", async () => {
    await open(QUESTION);
    expect(asked).toEqual([]);
    await press(ASK);
    expect(asked).toEqual([["Assist/search", { text: QUESTION, timeZone: expect.any(String) }]]);
    expect(query).toBe("from:ann@example.com after:2026-03-01 is:unread");
    const parts = (): string[] => [...host.querySelectorAll(".ask-part > span")].map((s) => s.textContent!);
    expect(parts()).toEqual(["from:ann@example.com", "after:2026-03-01", "is:unread"]);
    expect(host.textContent).toContain(`You asked: ${QUESTION}`);
    expect(await axeViolations(host)).toEqual([]);
    await press("Search without after:2026-03-01");
    expect(query).toBe("from:ann@example.com is:unread");
    expect(parts()).toEqual(["from:ann@example.com", "is:unread"]);
    await press("Search for the words instead");
    expect(query).toBe(QUESTION);
    expect(button(ASK)).toBeDefined();
  });

  it("does not take a part out of a search with OR, which would change the rest", async () => {
    reply = { ok: true, answer: { provider: "Model here", isExternal: false, isCut: false, query: "boiler OR heating from:ann@example.com" } };
    await open(QUESTION);
    await press(ASK);
    expect([...host.querySelectorAll(".ask-part")].map((p) => p.textContent)).toEqual(["boiler OR heating from:ann@example.com"]);
  });

  it("goes once the person searches for something else", async () => {
    await open(QUESTION);
    await press(ASK);
    flushSync(() => go({ kind: "search", query: "from:bob@example.com" }));
    expect(host.querySelector(".ask, .ask-answer")).toBeNull();
  });

  it("leaves the search for the words as it is when no answer comes, and says so", async () => {
    for (const bad of [{ ok: false, why: "failed" } as const, { ok: true, answer: { provider: "x", isExternal: false, isCut: false, query: " " } } as const]) {
      reply = bad;
      await open(QUESTION);
      await press(ASK);
      expect(query).toBe(QUESTION);
      expect(host.querySelector("[role=status]")!.textContent).toContain("No answer came.");
      flushSync(() => root.render(null));
    }
  });

  it("is offered for a question only, and never while AI help is off", async () => {
    for (const q of ["boiler", "boiler invoice", "from:ann@example.com the boiler invoice", 'the "boiler invoice" from Ann', "invoices about -boiler please", "a OR b or c", "x ".repeat(400)])
      expect(canBeAQuestion(q), q).toBe(false);
    for (const q of [QUESTION, "先週の請求書を探して"]) expect(canBeAQuestion(q), q).toBe(true);
    on = false;
    await open(QUESTION);
    expect(host.querySelector(".ask")).toBeNull();
  });
});
