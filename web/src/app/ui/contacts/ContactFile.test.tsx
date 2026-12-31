// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { ContactFileAnswer, ContactFileReport } from "@mailroom/client-core/jmap";
import { settle } from "../../../testing/settle";
import { axeViolations } from "../settings/apikeys/axe.testdata";
import { ASK_AGAIN, ContactFile } from "./ContactFile";
import type { ContactFileApi } from "./ContactFile";

const report = (more: Partial<ContactFileReport> = {}): ContactFileReport => ({
  entries: 0, newContacts: 0, updated: 0, alreadyHere: 0, ask: 0, questions: [], self: 0, unreadable: 0, joined: 0, keepsName: 0, photos: 0,
  groups: [], groupsInBook: [], ownAddresses: 0, sharedAddresses: 0, badAddresses: 0, leftOut: 0, columnsNotUsed: [], unclearBirthdays: 0, ...more,
});
const done = (more: Partial<ContactFileReport> = {}): ContactFileAnswer => ({ status: "done", reason: null, report: report(more) });
const failed = (reason: string): ContactFileAnswer => ({ status: "failed", reason, report: null });
const running: ContactFileAnswer = { status: "running", reason: null, report: null };

let host: HTMLElement;
let root: Root;
let calls: unknown[][];
let uploads: (string | null)[];
let answers: (ContactFileAnswer | null)[];
const changed = vi.fn();
const api: ContactFileApi = {
  uploadContactFile: async (f) => {
    calls.push(["upload", (f as File).name]);
    return uploads.length > 0 ? uploads.shift()! : "blob";
  },
  contactFile: async (what, blob, start, onePerson) => {
    calls.push([what, blob, start, ...(onePerson && Object.keys(onePerson).length > 0 ? [onePerson] : [])]);
    return answers.length > 0 ? answers.shift()! : null;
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
async function choose(name = "people.vcf"): Promise<void> {
  const input = host.querySelector<HTMLInputElement>('input[type="file"]')!;
  Object.defineProperty(input, "files", { configurable: true, value: [new File(["x"], name)] });
  flushSync(() => input.dispatchEvent(new Event("change", { bubbles: true })));
  await settled();
}

describe("contacts from a file", () => {
  beforeEach(() => {
    host = document.createElement("div");
    document.body.replaceChildren(host);
    root = createRoot(host);
    calls = [];
    uploads = [];
    answers = [];
    changed.mockClear();
    flushSync(() => root.render(<ContactFile api={api} onChanged={changed} />));
  });
  afterEach(() => flushSync(() => root.unmount()));

  it("adds nothing until the person has seen what it would do", async () => {
    answers = [done({ newContacts: 2, updated: 1, alreadyHere: 3, groups: ["Family", "Team"], columnsNotUsed: ["Custom 1"], unclearBirthdays: 1, self: 1 })];
    await choose();
    expect(calls).toEqual([["upload", "people.vcf"], ["preview", "blob", true]]);
    expect(changed).not.toHaveBeenCalled();
    for (const said of ["people.vcf", "2 new contacts", "1 contact you already have gets something new", "3 people are in your contacts already", "Family, Team", "Custom 1", "1 birthday", "1 entry with only your own addresses"])
      expect(text()).toContain(said);
    expect(document.activeElement?.tagName).toBe("H2");
    expect(await axeViolations(host)).toEqual([]);

    answers = [done({ newContacts: 2, updated: 1 })];
    await click("Add 3 people");
    expect(calls.at(-1)).toEqual(["import", "blob", true]);
    expect(changed).toHaveBeenCalledTimes(1);
    expect(text()).toContain("Added from people.vcf");
    // What is done can't be done again from here.
    expect(buttons()).toEqual(["Choose another file"]);
  });

  it("asks again until there is an answer, and starts only once", async () => {
    answers = [running, done({ newContacts: 1 })];
    await choose();
    expect(text()).toContain("Reading people.vcf");
    await new Promise((r) => setTimeout(r, ASK_AGAIN + 50));
    await settled();
    expect(calls.slice(1)).toEqual([["preview", "blob", true], ["preview", "blob", false]]);
    expect(buttons()).toContain("Add 1 person");
  });

  it("joins only the contacts the person says are one", async () => {
    const q = (entry: number, name: string) => ({ entry, name, addresses: [`${name}@example.com`], contactIds: [`${name}1`, `${name}2`] });
    answers = [done({ ask: 2, questions: [q(4, "ann"), q(9, "bob")] })];
    await choose();
    expect(text()).toContain("There is nothing new in this file.");
    expect(buttons()).toEqual(["Choose another file"]);
    const boxes = [...host.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')];
    expect(boxes.map((b) => b.checked)).toEqual([false, false]);
    expect(await axeViolations(host)).toEqual([]);
    flushSync(() => boxes[1]!.click());
    answers = [done({ updated: 1, joined: 1, ask: 1 })];
    await click("Add 1 person");
    expect(calls.at(-1)).toEqual(["import", "blob", true, { 9: ["bob1", "bob2"] }]);
    expect(text()).toContain("1 contact is joined with another");
  });

  it("says when there are more questions than it lists", async () => {
    answers = [done({ ask: 5, questions: [{ entry: 0, name: "", addresses: ["a@example.com"], contactIds: ["1", "2"] }] })];
    await choose();
    expect(text()).toContain("Only the first 1 are listed");
    expect(text()).toContain("No name");
  });

  it.each([
    ["notContacts", "There are no contacts in this file", false],
    ["columns", "doesn't know the column names", false],
    ["tooLarge", "50 MB", false],
    ["tooMany", "10,000", false],
    ["busy", "Try again in a minute", true],
    ["something new", "Something went wrong", true],
  ])("says why it failed: %s", async (reason, said, again) => {
    answers = [failed(reason)];
    await choose();
    expect(host.querySelector('[role="alert"]')?.textContent).toContain(said);
    expect(buttons().includes("Try again")).toBe(again);
    if (!again) return;
    answers = [done({ newContacts: 1 })];
    await click("Try again");
    expect(calls.at(-1)).toEqual(["preview", "blob", true]);
    expect(buttons()).toContain("Add 1 person");
  });

  it("does not start an import again when only the answer was lost", async () => {
    answers = [done({ newContacts: 1 })];
    await choose();
    answers = [null];
    await click("Add 1 person");
    expect(text()).toContain("did not answer");
    answers = [done({ newContacts: 1 })];
    await click("Try again");
    expect(calls.at(-1)).toEqual(["import", "blob", false]);
    expect(text()).toContain("Added from");
  });

  it("looks again after an import that failed", async () => {
    answers = [done({ newContacts: 5 })];
    await choose();
    answers = [failed("failed")];
    await click("Add 5 people");
    answers = [done({ newContacts: 2, alreadyHere: 3 })];
    await click("Try again");
    expect(calls.at(-1)).toEqual(["preview", "blob", true]);
    expect(buttons()).toContain("Add 2 people");
  });

  it("sends the file again when that failed, and takes another", async () => {
    uploads = [null, "second"];
    await choose();
    expect(text()).toContain("could not be sent");
    answers = [done()];
    await click("Try again");
    expect(calls.at(-1)).toEqual(["preview", "second", true]);
    await click("Choose another file");
    expect(host.querySelector('input[type="file"]')).not.toBeNull();
  });
});
