// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// SETTINGS → AI HELP (ADR-068): what a person reads before they agree, that an outside
// company is asked about by name, and that nothing says "on" unless the server does.

import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import type { JSX } from "react";

import type { ActivityEntry, AIHelp, AIProvider } from "@mailroom/client-core/jmap";
import { settle } from "../../../../testing/settle";
import { entryWords } from "../activity/model";
import { axeViolations } from "../apikeys/axe.testdata";
import { AIHelpBody, aiHelpFacts, useAIHelp } from "./AIHelpRow";
import type { AIHelpApi } from "./AIHelpRow";

const HERE: AIProvider = { name: "Model here", host: "ollama:11434", model: "small", isExternal: false };
const THERE: AIProvider = { name: "Example AI", host: "api.example.com", model: "large", isExternal: true };
const OFF: AIHelp = { provider: null, askAgain: false, tokenLimit: 100000, tokensUsed: 5120 };
const on = (p: AIProvider): AIHelp => ({ ...OFF, provider: { ...p, agreedAt: "2026-11-02T10:00:00Z" } });

let host: HTMLDivElement;
let root: Root;
let calls: string[];

function api(start: AIHelp | null, over: Partial<AIHelpApi> = {}): AIHelpApi {
  return {
    aiProviders: () => [HERE, THERE],
    aiHelp: async () => start,
    aiHelpOn: async (p) => {
      calls.push(`on ${p.name} ${p.host} ${p.model}`);
      return on(p);
    },
    aiHelpOff: async () => {
      calls.push("off");
      return OFF;
    },
    ...over,
  };
}

function Harness({ client }: { client: AIHelpApi }): JSX.Element {
  const { reading, change } = useAIHelp(client, true);
  return (
    <section aria-label="Settings">
      <h2>AI help</h2>
      <p id="facts">{aiHelpFacts(reading).map((f) => f.text)}</p>
      <AIHelpBody providers={client.aiProviders() ?? []} reading={reading} change={change} client={client} />
    </section>
  );
}

async function mount(client: AIHelpApi): Promise<void> {
  flushSync(() => root.render(<Harness client={client} />));
  await settle();
}
const text = (): string => document.body.textContent ?? "";
const facts = (): string => document.getElementById("facts")!.textContent ?? "";
const button = (label: string): HTMLButtonElement | undefined =>
  [...document.body.querySelectorAll("button")].find((b) => b.textContent === label);
async function press(label: string): Promise<void> {
  flushSync(() => button(label)!.click());
  await settle();
}

beforeEach(() => {
  calls = [];
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

describe("AI help", () => {
  it("is off at first, and says what is sent and where each model is", async () => {
    await mount(api(OFF));
    expect(facts()).toBe("off");
    for (const s of [
      "No mail is sent to a language model.",
      "The whole text of the message",
      "Mail that arrived encrypted, even when it is open.",
      "On your server's network: ollama:11434",
      "At an outside company: api.example.com",
      "5,120 of 100,000 tokens",
    ])
      expect(text()).toContain(s);
    expect(button("Turn off AI help")).toBeUndefined();
    expect(calls).toEqual([]);
    expect(await axeViolations(document.body)).toEqual([]);
  });

  it("asks about an outside company by name first, and Cancel turns nothing on", async () => {
    await mount(api(OFF));
    await press("Turn on with Example AI");
    const dialog = document.querySelector("[role=dialog]")!;
    expect(dialog.textContent).toContain("Send mail to api.example.com?");
    expect(dialog.textContent).toContain("it can't be called back");
    expect(document.activeElement?.textContent).toBe("Cancel");
    expect(calls).toEqual([]);
    expect(await axeViolations(document.body)).toEqual([]);
    await press("Cancel");
    expect(calls).toEqual([]);
    expect(facts()).toBe("off");

    await press("Turn on with Example AI");
    await press("Agree and turn on");
    expect(calls).toEqual(["on Example AI api.example.com large"]);
    expect(facts()).toBe("on");
    expect(text()).toContain("AI help is on with Example AI.");
    expect(text()).toContain("In use");
  });

  it("turns on a model on the server's network without that question, and off again", async () => {
    await mount(api(OFF));
    await press("Turn on with Model here");
    expect(document.querySelector("[role=dialog]")).toBeNull();
    expect(calls).toEqual(["on Model here ollama:11434 small"]);
    await press("Turn off AI help");
    expect(calls.at(-1)).toBe("off");
    expect(facts()).toBe("off");
  });

  it("says that it stopped when the model changed, and lets the person agree again", async () => {
    await mount(api({ ...on({ ...THERE, model: "old" }), askAgain: true }));
    expect(facts()).toBe("stopped until you agree again");
    expect(text()).toContain("Example AI changed after you agreed");
    expect(text()).not.toContain("In use");
    await press("Turn on with Example AI");
    await press("Agree and turn on");
    expect(facts()).toBe("on");
  });

  it("never says on when the server didn't", async () => {
    await mount(api(OFF, { aiHelpOn: async () => null }));
    await press("Turn on with Model here");
    expect(facts()).toBe("off");
    expect(document.querySelector("[role=alert]")!.textContent).toContain("Couldn't change AI help.");
  });

  it("offers no change while the state is unknown", async () => {
    await mount(api(null));
    expect(text()).toContain("Couldn't read the state of AI help.");
    expect(facts()).toBe("");
    expect(button("Turn on with Model here")!.disabled).toBe(true);
  });
});

describe("AI help in Activity", () => {
  const words = (over: Partial<ActivityEntry>): string => {
    const w = entryWords({
      id: "ai_help:1", kind: "ai_help", source: "ai_help", at: "2026-11-02T10:00:00Z", outcome: "ok", keyName: "Example AI", method: "summary",
      reason: null, purpose: "outside", fingerprint: null, device: null, count: 3, tokens: 5120, object: null, ...over,
    });
    return w.template.replace("{name}", w.name ?? "");
  };
  it("says where the text went", () => {
    expect(words({})).toBe("Text from 3 messages went to Example AI, at an outside company. It used 5,120 tokens.");
    expect(words({ purpose: "local", count: 1 })).toBe("Text from 1 message went to Example AI, on your server's network. It used 5,120 tokens.");
    expect(words({ outcome: "cancelled" })).toContain("The question was stopped.");
    expect(words({ outcome: "pending" })).toContain("There is no answer on record.");
  });
  it("says that nothing was sent only when it never got there", () => {
    expect(words({ outcome: "failed", tokens: 0 })).toBe("Example AI could not be reached. No text was sent.");
    expect(words({ outcome: "failed" })).toContain("went to Example AI");
  });
});
