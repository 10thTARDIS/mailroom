// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// A KEY'S WEBHOOKS (#373), rendered against a fake server that behaves like the real one:
// a new webhook is "new" until a test was accepted, and a secret is given once.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { ApiKey, Webhook, WebhookAttempt, WebhookSettings } from "@mailroom/client-core/jmap";
import { settle } from "../../../../testing/settle";
import type { ApiKeysApi, WebhooksApi } from "./api";
import { axeViolations } from "./axe.testdata";
import { KEY, NO_APPS, NO_WEBHOOKS, APP_VERIFIED } from "./fixtures.testdata";
import { KeyDetail } from "./KeyDetail";
import { changedSettings, formProblem, resultText, stateWords, webhookRefusalText } from "./webhookModel";

const HOOK: Webhook = {
  id: "W1",
  apiKeyId: KEY.id,
  name: "Automation",
  url: "https://hooks.example.com/in?key=hunter2",
  host: "hooks.example.com",
  events: ["mail.received"],
  includeDetails: false,
  state: "on",
  offReason: null,
  paused: false,
  lastAttempt: null,
  createdAt: "2026-10-20T08:00:00Z",
};
const attempt = (part: Partial<WebhookAttempt>): WebhookAttempt => ({
  deliveryId: "D1", at: "2026-10-23T02:00:00Z", event: "mail.received", messages: 3, accepted: true, reason: null, status: 200, ...part,
});

let host: HTMLDivElement;
let root: Root;
let hooks: Webhook[];
let log: Record<string, WebhookAttempt[]>;
let testAnswer: WebhookAttempt;
let refuse: { type: string; properties?: string[] } | null;
const calls = vi.fn();

const webhooks: WebhooksApi = {
  capability: () => ({ events: ["mail.received", "mail.changed", "mail.deleted"], maxPerKey: 5, maxPerUser: 10 }),
  list: async () => hooks,
  create: async (s) => {
    calls("create", s);
    if (refuse) return { ok: false, error: refuse };
    const webhook = { ...HOOK, ...s, id: "W9", state: "new" } as Webhook;
    hooks = [...hooks, webhook];
    return { ok: true, webhook, secret: "whsec_first" };
  },
  update: async (id, s) => {
    calls("update", id, s);
    if (refuse) return { ok: false, error: refuse };
    hooks = hooks.map((w) => (w.id === id ? { ...w, ...(s as Partial<Webhook>), state: s.enabled === false ? "off" : s.enabled ? "on" : s.url ? "new" : w.state } : w));
    return { ok: true, secret: s.newSecret ? "whsec_second" : null };
  },
  remove: async (id) => {
    calls("remove", id);
    hooks = hooks.filter((w) => w.id !== id);
    return { ok: true };
  },
  test: async (id) => {
    calls("test", id);
    if (refuse) return { ok: false, error: refuse };
    if (testAnswer.accepted) hooks = hooks.map((w) => (w.id === id && w.state === "new" ? { ...w, state: "on" } : w));
    return { ok: true, attempt: testAnswer, state: hooks.find((w) => w.id === id)!.state };
  },
  attempts: async (id) => log[id] ?? [],
};

const apiWith = (w: WebhooksApi): ApiKeysApi => ({
  ...NO_APPS,
  webhooks: w,
  capability: () => ({}),
  list: async () => [KEY],
  create: async () => ({ ok: false, error: { type: "x" } }),
  update: async () => ({ ok: true }),
  revoke: async () => ({ ok: true }),
  events: async () => ({ list: [], suppressedRefusals: [] }),
  pending: async () => [],
  decide: async () => ({ ok: false, error: { type: "notFound" } }),
  subjects: async () => new Map(),
});
const api = apiWith(webhooks);

async function render(key: ApiKey = KEY, a: ApiKeysApi = api): Promise<void> {
  flushSync(() =>
    root.render(
      <section aria-label="Settings">
        <h3>API keys and AI tools</h3>
        <KeyDetail keyItem={key} api={a} accountNames={new Map([["A1", "Work"]])} origin="https://mail.example.com" onChanged={() => {}} />
      </section>,
    ),
  );
  await settle();
}

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  hooks = [HOOK];
  log = {};
  testAnswer = attempt({ event: "webhook.test", messages: 0, status: 204 });
  refuse = null;
  calls.mockClear();
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

const text = () => document.body.textContent ?? "";
const dialog = () => document.querySelector<HTMLElement>("[role=dialog]");
const button = (label: string, within: ParentNode = dialog() ?? document.body) =>
  [...within.querySelectorAll("button")].find((b) => b.textContent === label);
async function press(label: string): Promise<void> {
  flushSync(() => button(label)!.click());
  await settle();
}
function type(label: string, value: string): void {
  const l = [...dialog()!.querySelectorAll("label")].find((x) => x.textContent === label)!;
  const input = document.getElementById(l.htmlFor) as HTMLInputElement;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
  flushSync(() => input.dispatchEvent(new Event("input", { bubbles: true })));
}
const box = (value: string) => dialog()!.querySelector<HTMLInputElement>(`input[value="${value}"]`)!;

describe("a key's webhooks", () => {
  it("says what each one is told and what became of its last requests, and never the whole address", async () => {
    log = { W1: [attempt({}), attempt({ deliveryId: "D0", accepted: false, reason: "timeout", status: null })] };
    hooks = [HOOK, { ...HOOK, id: "W2", apiKeyId: "another", name: "Not this key's" }];
    await render();
    const item = host.querySelector(".webhook")!.textContent ?? "";
    expect(item).toContain("Automation");
    expect(item).toContain("Sends to hooks.example.com");
    expect(item).toContain("A message arrives · message ids only");
    expect(item).toContain("A message arrives (3): Accepted (200).");
    expect(item).toContain("No answer in 10 seconds.");
    expect(new XMLSerializer().serializeToString(document.body)).not.toContain("hunter2");
    expect(text()).not.toContain("Not this key's");
    expect(await axeViolations()).toEqual([]);
  });

  it("adds one, shows its secret once, and starts it with a test", async () => {
    hooks = [];
    await render();
    await press("Add webhook");
    expect(box("mail.received").checked).toBe(true);
    expect(box("mail.changed").checked).toBe(false);
    expect(await axeViolations()).toEqual([]);
    await press("Add webhook");
    expect(text()).toContain("Enter a name");
    type("Name", " Automation ");
    await press("Add webhook");
    expect(text()).toContain("Enter an address");
    expect(calls).not.toHaveBeenCalled();
    type("Address", "https://hooks.example.com/in");
    flushSync(() => box("mail.deleted").click());
    await press("Add webhook");
    expect(calls).toHaveBeenLastCalledWith("create", {
      apiKeyId: KEY.id, name: "Automation", url: "https://hooks.example.com/in", events: ["mail.received", "mail.deleted"], includeDetails: false,
    } satisfies WebhookSettings);

    const shown = dialog()!.querySelector<HTMLInputElement>("input[readonly]")!;
    expect(shown.value).toBe("whsec_first");
    expect(document.activeElement).toBe(shown);
    shown.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    expect(dialog()).not.toBeNull();
    expect(await axeViolations()).toEqual([]);
    await press("Done, I've saved the secret");
    expect(new XMLSerializer().serializeToString(document.body)).not.toContain("whsec_first");

    expect(text()).toContain("Not started. Send a test to start it.");
    expect(button("Turn on")).toBeUndefined(); // only a test starts a new one
    await press("Send a test");
    expect(text()).toContain("\"Automation\" accepted the test and is now on.");
    expect(button("Turn off")).toBeDefined();
  });

  it("says why a test failed, and what to do", async () => {
    testAnswer = attempt({ event: "webhook.test", messages: 0, accepted: false, reason: "redirect", status: 301 });
    await render();
    await press("Send a test");
    expect(host.querySelector("[role=alert]")!.textContent).toBe(
      "The test to \"Automation\" failed. The receiver pointed to another address (301). Enter that address instead.",
    );
    refuse = { type: "forbidden" };
    await press("Send a test");
    expect(host.querySelector("[role=alert]")!.textContent).toBe("Too many tests. Wait a minute and send it again.");
  });

  it("changes only what was changed, and says when a test is needed again", async () => {
    await render();
    await press("Edit");
    await press("Save");
    expect(text()).toContain("Nothing has changed.");
    type("Address", "https://other.example.com/in");
    refuse = { type: "invalidProperties", properties: ["url"] };
    await press("Save");
    expect(dialog()!.querySelector("[role=alert]")!.textContent).toContain("Enter an address that starts with https");
    refuse = null;
    await press("Save");
    expect(calls).toHaveBeenLastCalledWith("update", "W1", { url: "https://other.example.com/in" });
    expect(dialog()).toBeNull();
    expect(text()).toContain("Saved. Send a test to start it at the new address.");
  });

  it("turns one off and on", async () => {
    await render();
    await press("Turn off");
    expect(calls).toHaveBeenLastCalledWith("update", "W1", { enabled: false });
    expect(text()).toContain("\"Automation\" is off.");
    await press("Turn on");
    expect(calls).toHaveBeenLastCalledWith("update", "W1", { enabled: true });
    expect(text()).toContain("What happened while it was off is not sent.");
  });

  it("makes a new secret and deletes, each after asking", async () => {
    await render();
    await press("New secret…");
    expect(calls).not.toHaveBeenCalled();
    expect(await axeViolations()).toEqual([]);
    await press("Make new secret");
    expect(dialog()!.querySelector<HTMLInputElement>("input[readonly]")!.value).toBe("whsec_second");
    expect(dialog()!.textContent).toContain("within 24 hours");
    await press("Done, I've saved the secret");
    await press("Delete…");
    await press("Cancel");
    expect(calls).not.toHaveBeenCalledWith("remove", "W1");
    await press("Delete…");
    await press("Delete webhook");
    expect(calls).toHaveBeenLastCalledWith("remove", "W1");
    expect(text()).toContain("Deleted \"Automation\".");
    expect(host.querySelector(".webhook")).toBeNull();
  });

  it("does not offer what the key cannot have", async () => {
    await render({ ...KEY, accountIds: ["A1"] });
    await press("Add webhook");
    expect(box("mail.deleted").disabled).toBe(true);
    await press("Cancel");
    await render({ ...KEY, scopes: ["contacts:read"] });
    expect(text()).toContain("This key cannot read mail, so it cannot have webhooks.");
    expect(button("Add webhook")).toBeUndefined();
  });

  it("is there only where there can be webhooks", async () => {
    await render(KEY, apiWith(NO_WEBHOOKS));
    expect(text()).not.toContain("Webhooks");
    await render(APP_VERIFIED);
    expect(text()).not.toContain("Webhooks");
    await render({ ...KEY, revokedAt: "2026-10-24T00:00:00Z" });
    expect(text()).not.toContain("Webhooks");
  });

  it("says that revoking the key deletes them", async () => {
    await render();
    await press("Revoke…");
    expect(dialog()!.textContent).toContain("Its webhooks are deleted.");
  });

  it("says when they cannot be read, instead of showing none", async () => {
    await render(KEY, apiWith({ ...webhooks, list: async () => null }));
    expect(text()).toContain("The webhooks couldn't be read.");
  });
});

describe("the words", () => {
  it("has one for each state, and warns where the person has to do something", () => {
    const words = (state: string, offReason: string | null, paused = false) => stateWords({ state, offReason, paused });
    expect(words("on", null)).toEqual({ text: "On", warn: false });
    expect(words("on", null, true).text).toBe("Paused while this key is suspended.");
    expect(words("off", "user")).toEqual({ text: "Off", warn: false });
    expect(words("off", "failures").warn).toBe(true);
    expect(words("off", "gone").text).toContain("gone");
  });

  it("has one for each reason, and an honest one for a reason it does not know", () => {
    const seen = ["status", "gone", "redirect", "notAllowed", "timeout", "certificate", "noConnection"].map((reason) =>
      resultText({ accepted: false, reason, status: 500 }),
    );
    expect(new Set(seen).size).toBe(7);
    expect(seen).not.toContain("It was not accepted.");
    expect(resultText({ accepted: false, reason: "new-in-3.0", status: null })).toBe("It was not accepted.");
  });

  it("words refusals itself", () => {
    expect(webhookRefusalText({ type: "forbidden" }, { maxPerKey: 2, maxPerUser: 3 })).toContain("A key can have 2, and you can have 3");
    expect(webhookRefusalText({ type: "alreadyExists" }, null)).toBe("You already have a webhook with this name.");
    expect(webhookRefusalText({ type: "invalidProperties", properties: ["apiKeyId"] }, null)).toBe("This key can no longer have webhooks.");
    expect(webhookRefusalText({ type: "invalidProperties", properties: ["enabled"] }, null)).toContain("invalidProperties");
  });

  it("finds what is missing or wrong in the form", () => {
    const f = { name: "a", url: "https://hooks.example.com/", events: ["mail.received"], includeDetails: false };
    expect(formProblem(f)).toBeNull();
    expect(formProblem({ ...f, url: "http://automation:5678/x" })).toBeNull(); // the server decides
    expect(formProblem({ ...f, name: "a".repeat(101) })).toBe("name");
    for (const url of ["", "hooks.example.com", "ftp://hooks.example.com/", "https://u:p@hooks.example.com/", "https://hooks.example.com/#x"]) {
      expect(formProblem({ ...f, url }), url).toBe("url");
    }
    expect(formProblem({ ...f, events: [] })).toBe("events");
    expect(changedSettings({ ...HOOK, events: ["mail.changed", "mail.received"], includeDetails: true }, { ...HOOK, events: ["mail.received", "mail.changed"] })).toEqual({ includeDetails: true });
  });
});
