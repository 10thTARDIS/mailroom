// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// The unsubscribe panel with one-click (ADR-070), rendered against a fake client:
// what the question names, that nothing is sent before it is answered, what each
// outcome says, and that one message's answer never shows on another.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { UnsubscribeCheck, UnsubscribeSendResult } from "@mailroom/client-core/jmap";
import type { EffectiveEmail } from "@mailroom/client-core/sync";
import { settle } from "../../testing/settle";
import { axeViolations } from "./settings/apikeys/axe.testdata";

const client = {
  unsubscribeCheck: vi.fn<(id: string) => Promise<UnsubscribeCheck | null>>(),
  unsubscribeSend: vi.fn<(id: string, host: string, last?: string) => Promise<UnsubscribeSendResult | null>>(),
};
const app = { actions: { sendMessage: vi.fn() }, client, pushToast: vi.fn() };
const mail = { identities: {} };
vi.mock("../state", () => ({ useApp: () => app, useMailState: () => mail }));

const { UnsubscribePanel } = await import("./UnsubscribePanel");

const HOST = "u.example.net";
const OFFER: UnsubscribeCheck = { oneClick: true, host: HOST, signer: null, reason: null, lastRequest: null };
const NO: UnsubscribeCheck = { oneClick: false, host: null, signer: null, reason: "notSigned", lastRequest: null };

const email = (id: string, from = "news@example.net"): EffectiveEmail =>
  ({ id, from: [{ name: "Bank", email: from }], unsubscribe: { url: `https://${HOST}/u/token`, email: null } }) as unknown as EffectiveEmail;

let root: Root;
let box: HTMLDivElement;
const show = (e: EffectiveEmail) => flushSync(() => root.render(<UnsubscribePanel email={e} />));
const button = (name: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === name);
const press = async (name: string) => {
  const b = button(name);
  if (!b) throw new Error(`no button ${name}: ${box.textContent}`);
  flushSync(() => b.click());
  await settle();
};
const status = () => box.querySelector("[role=status]")?.textContent ?? "";
const outcome = (o: string): UnsubscribeSendResult =>
  ({ sent: true, reason: null, request: { id: "r1", at: "2026-12-25T10:00:00Z", outcome: o } }) as UnsubscribeSendResult;

beforeEach(() => {
  client.unsubscribeCheck.mockReset().mockResolvedValue(OFFER);
  client.unsubscribeSend.mockReset().mockResolvedValue(outcome("accepted"));
  box = document.body.appendChild(document.createElement("div"));
  root = createRoot(box);
});
afterEach(() => {
  flushSync(() => root.unmount());
  box.remove();
});

describe("one-click unsubscribe", () => {
  it("asks first, naming the address and the host, and sends one request", async () => {
    show(email("m1"));
    expect(client.unsubscribeCheck).not.toHaveBeenCalled();
    await press("Unsubscribe");
    expect(client.unsubscribeSend).not.toHaveBeenCalled();
    expect(status()).toBe("Ask news@example.net to stop emailing you? Mailroom sends one request to u.example.net.");
    // The other route stays.
    expect(box.querySelector("a")?.getAttribute("href")).toBe(`https://${HOST}/u/token`);
    expect(await axeViolations(box)).toEqual([]);
    expect(button("Cancel")).toBeDefined();
    await press("Unsubscribe");
    expect(client.unsubscribeSend.mock.calls).toEqual([["m1", HOST, undefined]]);
    expect(status()).toContain("accepted the request");
    expect(button("Unsubscribe")).toBeUndefined();
    expect(button("Cancel")).toBeUndefined();
    expect(button("Close")).toBeDefined();
    expect(document.activeElement).toBe(box.querySelector("[role=status]"));
  });

  it("isolates the sender's address, and doesn't name one that could rewrite the question", async () => {
    show(email("m0", "news\u202e@moc.elgoog.su"));
    await press("Unsubscribe");
    expect(box.querySelector("[role=status] bdi")?.textContent).toBe("news@moc.elgoog.su");
    const unnamed = "Ask this sender to stop emailing you? Mailroom sends one request to u.example.net.";
    for (const [i, from] of [
      "Acme News to stop emailing you? Mailroom sends one request to acme.example. --@evil.example",
      "news@ex\u0430mple.net",
      `${"a".repeat(200)}@example.net`,
    ].entries()) {
      show(email(`u${i}`, from));
      await press("Unsubscribe");
      expect(status()).toBe(unnamed);
    }
  });

  it("names who vouches for the address when it isn't the sender", async () => {
    client.unsubscribeCheck.mockResolvedValue({ ...OFFER, signer: "mailer.example" });
    show(email("m1"));
    await press("Unsubscribe");
    expect(status()).toContain("mailer.example vouches for that address, not the sender's own domain.");
  });

  it("shows only the other routes when the message doesn't offer it, or the server can't say", async () => {
    for (const c of [NO, null]) {
      client.unsubscribeCheck.mockResolvedValue(c);
      show(email(`m-${c === null}`));
      await press("Unsubscribe");
      expect(box.querySelector("[role=status]")).toBeNull();
      expect(button("Unsubscribe")).toBeUndefined();
      expect(box.querySelector("a")).not.toBeNull();
    }
  });

  it("says what came of it", async () => {
    const cases: [UnsubscribeSendResult | null, string][] = [
      [outcome("refused"), "refused the request, so you might still be subscribed"],
      [outcome("unreachable"), "didn't answer, so you might still be subscribed"],
      [outcome("something-new"), "might have been sent"],
      [null, "might have been sent"],
      [{ sent: false, reason: "notVerified", request: null }, "Nothing was sent. Mailroom couldn't confirm"],
      [{ sent: false, reason: "unavailable", request: null }, "Nothing was sent. One-click"],
    ];
    for (const [i, [r, want]] of cases.entries()) {
      client.unsubscribeSend.mockResolvedValue(r);
      show(email(`m${i}`));
      await press("Unsubscribe");
      await press("Unsubscribe");
      expect(status()).toContain(want);
    }
  });

  it("says it was already sent, and sends again only naming that request", async () => {
    client.unsubscribeCheck.mockResolvedValue({ ...OFFER, lastRequest: { id: "r0", at: "2026-12-25T08:00:00Z", outcome: "refused" } });
    show(email("m1"));
    await press("Unsubscribe");
    expect(status()).toMatch(/^You asked on .+, and u\.example\.net refused/);
    await press("Ask again");
    expect(client.unsubscribeSend.mock.calls).toEqual([["m1", HOST, "r0"]]);
  });

  it("asks again when another tab sent it meanwhile", async () => {
    client.unsubscribeSend.mockResolvedValueOnce({ sent: false, reason: "alreadySent", request: { id: "r9", at: "2026-12-25T09:00:00Z", outcome: "accepted" } });
    show(email("m1"));
    await press("Unsubscribe");
    await press("Unsubscribe");
    expect(status()).toMatch(/^You asked on .+ accepted/);
    await press("Ask again");
    expect(client.unsubscribeSend.mock.calls[1]).toEqual(["m1", HOST, "r9"]);
  });

  it("starts over for another message", async () => {
    show(email("m1"));
    await press("Unsubscribe");
    await press("Unsubscribe");
    expect(status()).toContain("accepted");
    show(email("m2", "other@example.org"));
    expect(box.querySelector("[role=status]")).toBeNull();
    await press("Unsubscribe");
    expect(client.unsubscribeCheck).toHaveBeenLastCalledWith("m2");
    expect(status()).toContain("other@example.org");
  });
});
