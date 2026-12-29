// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// AI HELP WHILE READING (ADR-068, #355 #356 #357): the controls exist only while a model
// may be asked, an answer is only ever text, and nothing is done without a click.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import type { JSX } from "react";

import type { AIHelp, AIProvider, AIReply, AISummary } from "@mailroom/client-core/jmap";
import type { EffectiveEmail } from "@mailroom/client-core/sync";
import { settle } from "../../../testing/settle";
import { axeViolations } from "../settings/apikeys/axe.testdata";

const MODEL: AIProvider = { name: "Model here", host: "ollama:11434", model: "small", isExternal: false };
const ON: AIHelp = { provider: { ...MODEL, agreedAt: "2026-11-02T10:00:00Z" }, askAgain: false, tokenLimit: 9, tokensUsed: 0 };
const SAID = { provider: "Model here", isExternal: false, isCut: false };

const app = vi.hoisted(() => ({ current: {} as Record<string, unknown> }));
vi.mock("../../state", () => ({ useApp: () => app.current, useMailState: () => ({ accountId: "u" }) }));

import { MessageAsks, ThreadAsks } from "./readingAsks";

let host: HTMLDivElement;
let root: Root;
let asked: [string, Record<string, unknown>][];
let signals: AbortSignal[];
let done: string[];
let standing: AIHelp | null;
let providers: AIProvider[] | null;
let reply: (signal: AbortSignal) => Promise<AIReply<unknown>>;

const mail = (id: string, over: Partial<EffectiveEmail> = {}, text = "Please send the form back by Friday."): EffectiveEmail =>
  ({
    id,
    threadId: "t1",
    subject: "Form",
    from: [{ name: `Writer ${id}`, email: `${id}@example.com` }],
    receivedAt: "2026-03-01T10:00:00Z",
    textBody: [{ partId: "1", type: "text/plain" }],
    bodyValues: { "1": { value: text } },
    ...over,
  }) as unknown as EffectiveEmail;

const ok = (answer: object): (() => Promise<AIReply<unknown>>) => async () => ({ ok: true, answer: { ...SAID, ...answer } });
const summary = (over: Partial<AISummary>): (() => Promise<AIReply<unknown>>) =>
  ok({ points: [], dropped: 0, messagesRead: 2, leftOut: { encrypted: 0, junk: 0, unreadable: 0, tooLong: 0 }, ...over });

async function show(el: JSX.Element): Promise<void> {
  flushSync(() => root.render(<main><h1>Form</h1>{el}</main>));
  await settle();
}
const text = (): string => host.textContent ?? "";
const button = (label: string): HTMLButtonElement | undefined => [...host.querySelectorAll("button")].find((b) => b.textContent === label);
async function press(label: string): Promise<void> {
  flushSync(() => button(label)!.click());
  await settle();
}
const one = (m = mail("a")): JSX.Element => <MessageAsks m={m} alone onShow={(id) => done.push(`show ${id}`)} />;
const thread = (ids: string[]): JSX.Element => <ThreadAsks threadId="t1" messages={ids.map((i) => mail(i))} onShow={(id) => done.push(`show ${id}`)} />;

beforeEach(() => {
  asked = [];
  signals = [];
  done = [];
  standing = ON;
  providers = [MODEL];
  reply = summary({});
  app.current = {
    client: {
      aiProviders: () => providers,
      aiHelp: async () => standing,
      aiAsk: (method: string, args: Record<string, unknown>, signal: AbortSignal) => {
        asked.push([method, args]);
        signals.push(signal);
        return reply(signal);
      },
    },
    actions: { setSnoozed: async (ids: string[], at: string | null) => void done.push(`snooze ${ids.join()} ${at}`) },
    offerUndo: () => done.push("undo offered"),
    pushToast: (toast: { message: string }) => done.push(toast.message),
  };
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

describe("AI help while reading", () => {
  it("is not there without a language model, before the person agreed, or once it changed", async () => {
    for (const set of [() => (providers = null), () => (standing = { ...ON, provider: null }), () => (standing = { ...ON, askAgain: true }), () => (standing = null)]) {
      providers = [MODEL];
      standing = ON;
      set();
      app.current = { ...app.current, client: { ...(app.current.client as object) } };
      await show(<>{one()}{thread(["a", "b"])}</>);
      expect(host.querySelectorAll("button").length).toBe(0);
    }
    expect(asked).toEqual([]);
  });

  it("asks nothing until a button is pressed, then says who answered and where each point is from", async () => {
    await show(thread(["a", "b"]));
    expect(asked).toEqual([]);
    expect(text()).toContain("AI help: Model here");
    reply = summary({
      points: [{ text: "The form is due on Friday.", emailId: "b" }, { text: "Ann asked twice.", emailId: null }],
      dropped: 2,
      leftOut: { encrypted: 1, junk: 0, unreadable: 0, tooLong: 0 },
    });
    await press("Summarize conversation");
    expect(asked).toEqual([["Assist/summarize", { threadId: "t1", language: "en", timeZone: expect.any(String) }]]);
    for (const s of ["The form is due on Friday.", "Model here wrote this. It can be wrong", "date or number that is not in the mail: 2", "Encrypted messages not sent: 1"])
      expect(text()).toContain(s);
    expect(text()).not.toContain("in Junk");
    expect(await axeViolations(host)).toEqual([]);
    flushSync(() => host.querySelector<HTMLButtonElement>(".ask-points button")!.click());
    expect(done).toEqual(["show b"]);
    await press("Close");
    expect(text()).not.toContain("The form is due");
    expect(document.activeElement?.textContent).toBe("Summarize conversation");
  });

  it("drops a summary when a message arrives", async () => {
    await show(thread(["a", "b"]));
    reply = summary({ points: [{ text: "Nothing is decided.", emailId: null }] });
    await press("Summarize conversation");
    expect(text()).toContain("Nothing is decided.");
    await show(thread(["a", "b", "c"]));
    expect(text()).not.toContain("Nothing is decided.");
    expect(button("Summarize conversation")).toBeDefined();
  });

  it("shows markup in an answer as the letters it is made of", async () => {
    const bad = '<img src=x onerror="window.pwned=1"><script>window.pwned=1</script>';
    await show(one(mail("a", {}, "Das Schwimmbad bleibt am Montag geschlossen. Bitte nutzen Sie den Eingang am Parkplatz.")));
    reply = ok({ text: bad });
    await press("Translate to English");
    const block = host.querySelector(".ask-translation")!;
    expect(block.textContent).toBe(bad);
    expect(block.children.length).toBe(0);
    expect(block.getAttribute("lang")).toBe("en");
    expect(host.querySelector("img, script")).toBeNull();
    expect(await axeViolations(host)).toEqual([]);
  });

  it("offers a translation only of a language the person does not read", async () => {
    await show(one());
    expect(button("Find dates")).toBeDefined();
    expect(button("Translate to English")).toBeUndefined();
  });

  it("snoozes only on a click, and lets the person correct a day that can mean two", async () => {
    vi.useFakeTimers({ now: new Date("2026-03-02T09:00:00"), toFake: ["Date"] });
    await show(one());
    reply = ok({
      items: [
        { quote: "by Friday", date: "2026-03-06", hasTime: false, isUnsure: false },
        { quote: "next Friday", date: "2026-03-13", hasTime: false, isUnsure: true },
        { quote: "call at 14:00 on 1 March", date: "2026-03-01T14:00:00", hasTime: true, isUnsure: false },
        { quote: "send the form", date: null, hasTime: false, isUnsure: false },
      ],
    });
    await press("Find dates");
    expect(done).toEqual([]);
    const items = [...host.querySelectorAll("li")];
    expect(items.map((i) => i.querySelector("q")!.textContent)).toEqual(["by Friday", "next Friday", "call at 14:00 on 1 March", "send the form"]);
    expect(items.map((i) => i.querySelectorAll("button").length)).toEqual([1, 1, 0, 0]);
    expect(items[2]!.textContent).toContain("This time has passed.");
    expect(items[0]!.querySelector("input")).toBeNull();
    expect(items[1]!.textContent).toContain("can mean more than one day");
    expect(await axeViolations(host)).toEqual([]);
    const input = items[1]!.querySelector("input")!;
    expect(input.value).toBe("2026-03-13T08:00");
    flushSync(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "2026-03-06T08:00");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(done).toEqual([]);
    flushSync(() => items[1]!.querySelector("button")!.click());
    await settle();
    expect(done).toEqual([`snooze a ${new Date("2026-03-06T08:00").toISOString()}`, "undo offered"]);
    expect(host.querySelector("q")).toBeNull();
  });

  it("can be stopped, and stops by itself when the person moves on", async () => {
    await show(one());
    reply = (signal) => new Promise((_, no) => signal.addEventListener("abort", () => no(new Error("stopped"))));
    await press("Find dates");
    expect(host.querySelector("[role=status]")!.textContent).toContain("Asking Model here");
    expect(button("Summarize")!.disabled).toBe(true);
    await press("Stop");
    expect(signals[0]!.aborted).toBe(true);
    expect(host.querySelector("[role=status]")!.textContent).toBe("");

    await press("Find dates");
    await show(one(mail("b")));
    expect(signals[1]!.aborted).toBe(true);
    expect(button("Stop")).toBeUndefined();
  });

  it("says why there is no answer, and goes away when AI help was turned off elsewhere", async () => {
    await show(one());
    reply = async () => ({ ok: false, why: "overLimit" });
    await press("Summarize");
    expect(host.querySelector("[role=status]")!.textContent).toContain("limit for the last 24 hours");
    reply = async () => ({ ok: false, why: "off" });
    standing = { ...ON, provider: null };
    await press("Summarize");
    expect(done).toEqual(["AI help is off. Turn it on in Settings, under AI help."]);
    expect(host.querySelectorAll("button").length).toBe(0);
  });
});
