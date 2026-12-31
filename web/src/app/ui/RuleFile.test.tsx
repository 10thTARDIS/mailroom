// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { RuleFileAnswer, RuleFileRule } from "@mailroom/client-core/jmap";
import { settle } from "../../testing/settle";
import { axeViolations } from "./settings/apikeys/axe.testdata";
import { RuleFile } from "./RuleFile";
import type { RuleFileClient } from "./RuleFile";

const rule = (more: Partial<RuleFileRule>): RuleFileRule => ({
  state: "new", name: "Gmail: from a@example.com", filters: 1, criteria: [{ name: "from", value: "a@example.com" }],
  actions: [{ type: "addLabel", labelName: "Shops" }, { type: "skipInbox", labelName: null }], leftOut: [], reasons: [], ...more,
});
const unfit = (reason: string, detail: string | null = null, more: Partial<RuleFileRule> = {}): RuleFileRule =>
  rule({ state: "unfit", name: null, actions: [], reasons: [{ reason, detail }], ...more });
const done = (rules: RuleFileRule[], newLabels: string[] = []): RuleFileAnswer => ({ status: "done", reason: null, report: { filters: rules.length, rules, newLabels } });

let host: HTMLElement;
let root: Root;
let calls: unknown[][];
let answers: (RuleFileAnswer | null)[];
let uploadFails: boolean;
const changed = vi.fn();
const client: RuleFileClient = {
  upload: async (f) => {
    calls.push(["upload", (f as File).name]);
    if (uploadFails) throw new Error("no");
    return { blobId: "blob" };
  },
  ruleFile: async (what, blob) => {
    calls.push([what, blob]);
    return answers.shift() ?? null;
  },
};
const text = (): string => host.textContent ?? "";
const buttons = (): string[] => [...host.querySelectorAll("button")].map((b) => b.textContent ?? "");
async function settled(): Promise<void> {
  for (let i = 0; i < 4; i++) await settle();
}
async function click(name: string): Promise<void> {
  const b = [...host.querySelectorAll("button")].find((x) => x.textContent === name);
  if (!b) throw new Error(`no button ${name}: ${text()}`);
  flushSync(() => b.click());
  await settled();
}
async function choose(): Promise<void> {
  const input = host.querySelector<HTMLInputElement>('input[type="file"]')!;
  Object.defineProperty(input, "files", { configurable: true, value: [new File(["x"], "mailFilters.xml")] });
  flushSync(() => input.dispatchEvent(new Event("change", { bubbles: true })));
  await settled();
}

describe("filters from Gmail", () => {
  beforeEach(() => {
    host = document.createElement("div");
    document.body.replaceChildren(host);
    root = createRoot(host);
    calls = [];
    answers = [];
    uploadFails = false;
    changed.mockClear();
    flushSync(() => root.render(<RuleFile client={client} onChanged={changed} />));
  });
  afterEach(() => flushSync(() => root.unmount()));

  it("adds nothing until the person has seen what each filter becomes", async () => {
    const rules = [
      rule({ filters: 2, leftOut: ["shouldMarkAsRead", "forwardTo"] }), rule({ state: "same" }), rule({ state: "taken", name: "Gmail: subject sale" }),
      unfit("text", "invoice", { criteria: [{ name: "hasTheWord", value: "invoice" }] }),
    ];
    answers = [done(rules, ["Shops"])];
    await choose();
    expect(calls).toEqual([["upload", "mailFilters.xml"], ["preview", "blob"]]);
    expect(changed).not.toHaveBeenCalled();
    for (const said of ["1 new rule", "From: a@example.com", "Apply label: Shops", "Made of 2 filters", "the rule won’t: mark as read, forward it", "New labels: Shops", "You have 1 of these rules already",
      "Gmail: subject sale", "It stays as it is", "1 filter that can’t be a rule", "Has the words: invoice", "Rules don’t look in the text of a message (invoice)", "Your filters in Gmail stay on"])
      expect(text()).toContain(said);
    expect(document.activeElement?.tagName).toBe("H6");
    expect(await axeViolations(host)).toEqual([]);

    answers = [done(rules, ["Shops"])];
    await click("Add 1 rule");
    expect(calls.at(-1)).toEqual(["import", "blob"]);
    expect(changed).toHaveBeenCalledTimes(1);
    expect(text()).toContain("Added from mailFilters.xml");
    expect(buttons()).toEqual(["Choose another file"]);
  });

  it("gives the reason for each filter that can't be a rule", async () => {
    const codes = ["not", "text", "search", "attachment", "size", "me", "unclear", "tooLong", "empty", "unknown", "noAction"];
    answers = [done([...codes.map((c) => unfit(c, "thing")), unfit("noAction", null, { leftOut: ["shouldTrash"] }), unfit("a new one")])];
    await choose();
    expect(text()).toContain("There is nothing to add from this file.");
    expect(text()).toContain("13 filters that can’t be rules");
    expect(text()).toContain("A rule can’t do what it does: delete it.");
    // A reason newer than this client is shown as it is.
    expect(text()).toContain("a new one");
    const lines = [...host.querySelectorAll("li")].map((li) => li.lastElementChild!.textContent!);
    expect(new Set(lines).size).toBe(13);
    for (const [i, code] of codes.entries()) expect(lines[i]).not.toBe(code);
    expect(buttons()).toEqual(["Choose another file"]);
  });

  it("says when the file has no filters", async () => {
    answers = [done([])];
    await choose();
    expect(text()).toContain("There are no filters in this file.");
  });

  it.each([
    ["notFilters", "not a file of Gmail filters"],
    ["tooLarge", "5 MB"],
    ["tooMany", "too many filters"],
    ["unavailable", "can’t read files of filters"],
  ])("says why it failed: %s", async (reason, said) => {
    answers = [{ status: "failed", reason, report: null }];
    await choose();
    expect(host.querySelector('[role="alert"]')?.textContent).toContain(said);
    expect(buttons()).toEqual(["Choose another file"]);
    await click("Choose another file");
    expect(host.querySelector('input[type="file"]')).not.toBeNull();
  });

  it("looks again after an import that got no answer, with the file sent again", async () => {
    answers = [done([rule({})]), null];
    await choose();
    await click("Add 1 rule");
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("did not answer");
    expect(changed).toHaveBeenCalledTimes(1);
    calls = [];
    answers = [done([rule({ state: "same" })])];
    await click("Try again");
    expect(calls).toEqual([["upload", "mailFilters.xml"], ["preview", "blob"]]);
    expect(text()).toContain("You have 1 of these rules already");
  });

  it("says when the upload fails", async () => {
    uploadFails = true;
    await choose();
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("could not be sent");
    uploadFails = false;
    answers = [done([rule({})])];
    await click("Try again");
    expect(buttons()).toContain("Add 1 rule");
  });
});
