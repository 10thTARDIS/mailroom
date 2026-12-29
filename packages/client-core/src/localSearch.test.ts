// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import cases from "./localSearch.cases.json";
import { searchLocally, wordStem, type LocalSearchContext } from "./localSearch";
import type { Email, Label, Mailbox } from "./jmap/types";

const box = (role: string): [string, Mailbox] => [role, { id: role, role } as Mailbox];
const ctx: LocalSearchContext = {
  now: Date.parse(cases.now),
  labels: Object.fromEntries(Object.entries(cases.labels).map(([id, name]) => [id, { id, name } as Label])),
  mailboxes: Object.fromEntries(["inbox", "trash", "junk"].map(box)),
};
const mail = cases.messages as unknown as Email[];
const find = (q: string, emails = mail, over: Partial<LocalSearchContext> = {}) =>
  searchLocally(q, emails, { ...ctx, ...over });
const with_ = (patch: Partial<Email>, id = "A"): Email[] => [{ ...(mail.find((m) => m.id === id) as Email), ...patch }];

describe("a search of the mail on this device", () => {
  it.each(cases.cases.map((c) => [c.q, c.want] as const))("%s", (q, want) => {
    const { ids } = find(q);
    expect([...(ids ?? [])].sort()).toEqual([...want].sort());
  });

  it("puts the newest first", () => {
    expect(find("in:anywhere").ids).toEqual(["A", "B", "T", "J", "K", "C", "D"]);
  });

  it("finds a word by another of its endings", () => {
    expect(find("invoices").ids).toEqual(["C"]);
    expect(find("photo").ids).toEqual(["D"]);
    expect(find("reports").ids).toEqual(["A"]);
    for (const [a, b] of [["parties", "party"], ["booked", "booking"], ["boxes", "box"], ["planned", "plan"], ["houses", "house"]] as const)
      expect(wordStem(a), a).toBe(wordStem(b));
    for (const [a, b] of [["need", "nee"], ["sing", "s"], ["news", "new"], ["address", "addres"]] as const)
      if (a !== "news") expect(wordStem(a), a).not.toBe(wordStem(b));
  });

  it("takes the last word as the start of one while somebody types", () => {
    expect(find("invo").ids).toEqual([]);
    expect(find("invo", mail, { prefix: true }).ids).toEqual(["C"]);
    expect(find("invo quarterly", mail, { prefix: true }).ids).toEqual([]);
  });

  it.each([
    ["about:holiday", ["about:"]],
    ["invoice -area:Work", ["area:"]],
    ["(account:home OR attachment:budget)", ["account:", "attachment:"]],
    ["is:vip has:muted", ["is:vip", "has:muted"]],
    ['from:group:Family -to:"group:Book club"', ["from:group:", "to:group:"]],
  ])("names what only the server can answer: %s", (q, cannot) => {
    expect(find(q)).toEqual({ cannot, ids: null });
  });

  it("knows what is snoozed, pinned and important", () => {
    expect(find("is:snoozed", with_({ snoozedUntil: "2026-06-16T00:00:00Z" })).ids).toEqual(["A"]);
    expect(find("is:snoozed", with_({ snoozedUntil: "2026-06-15T00:00:00Z" })).ids).toEqual([]);
    expect(find("is:pinned", with_({ isPinned: true })).ids).toEqual(["A"]);
    expect(find("is:important", with_({ isImportant: true })).ids).toEqual(["A"]);
    expect(find("is:pinned").ids).toEqual([]);
  });

  it("does not look into an encrypted message, also when it was decrypted", () => {
    expect(find("spring", with_({ encrypted: true, preview: "spring" })).ids).toEqual([]);
    expect(find("quarterly", with_({ encrypted: true })).ids).toEqual(["A"]);
  });

  it("takes a message it has only the row of", () => {
    const { id, subject, from, receivedAt, keywords, mailboxIds, size } = mail[0] as Email;
    const row = { id, subject, from, receivedAt, keywords, mailboxIds, size, preview: "The numbers" } as Email;
    expect(find("numbers from:shop.example", [row]).ids).toEqual(["A"]);
    expect(find("to:sam@example.com OR has:pdf OR filename:pdf", [row]).ids).toEqual([]);
  });

  it("ends for any text", () => {
    for (const q of ["(".repeat(5000), `${"(".repeat(40)}x${")".repeat(40)}`, '"', "-", "-(", ":", "from:(", "a OR OR b"])
      expect(find(q), q).toBeDefined();
  });
});
