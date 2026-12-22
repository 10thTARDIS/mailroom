// SPDX-License-Identifier: AGPL-3.0-only

// An importance correction (Not important / Mark as important) is the user's
// placement until the server CONFIRMS it with the same lineSide. Before 2.1.0 it
// retired as soon as isImportant (the score at a fixed 0.6) agreed with it, so a
// message scored between the user's line and 0.6 lost its "Not important" the
// moment the next poll arrived, and the verbs read it as still Important. Found
// in the 2.1.0-rc.1 retest.

import { describe, expect, it } from "vitest";

import type { Email } from "./jmap/types";
import { MailStore, effectiveEmail } from "./store";

function email(id: string, extra: Partial<Email> = {}): Email {
  return {
    id,
    blobId: "b",
    threadId: "t",
    mailboxIds: { inbox: true },
    keywords: {},
    size: 1,
    receivedAt: "2026-10-01T00:00:00Z",
    subject: id,
    preview: "",
    hasAttachment: false,
    ...extra,
  } as unknown as Email;
}

describe("importance overlay", () => {
  it("reads an in-flight correction as the user's placement (lineSide)", () => {
    const store = new MailStore(null);
    store.putEmails([email("m1", { priorityScore: 0.5, isImportant: false, lineSide: null })]);
    store.applyImportance(["m1"], false);
    expect(effectiveEmail(store.getState(), "m1")?.lineSide).toBe("drawer");
  });

  it("is NOT retired by isImportant agreeing while the server has not placed it", () => {
    const store = new MailStore(null);
    store.putEmails([email("m1", { priorityScore: 0.5, isImportant: false, lineSide: null })]);
    store.applyImportance(["m1"], false);
    // A poll returns the same message, still unplaced: isImportant is false (0.5 < 0.6),
    // which agrees with the override, but the user's line may sit below 0.5.
    store.putEmails([email("m1", { priorityScore: 0.5, isImportant: false, lineSide: null })]);
    expect(store.getState().overlay["m1"]?.important).toBe(false);
    expect(effectiveEmail(store.getState(), "m1")?.lineSide).toBe("drawer");
  });

  it("is retired once the server reports the same lineSide", () => {
    const store = new MailStore(null);
    store.putEmails([email("m1", { priorityScore: 0.5, isImportant: false, lineSide: null })]);
    store.applyImportance(["m1"], false);
    store.putEmails([email("m1", { priorityScore: 0.5, isImportant: false, lineSide: "drawer" })]);
    expect(store.getState().overlay["m1"]?.important).toBeUndefined();
    expect(effectiveEmail(store.getState(), "m1")?.lineSide).toBe("drawer");
  });

  it("falls back to isImportant only for a server that sends no lineSide", () => {
    const store = new MailStore(null);
    store.putEmails([email("m1", { priorityScore: 0.9, isImportant: true })]);
    store.applyImportance(["m1"], false);
    store.putEmails([email("m1", { priorityScore: 0.2, isImportant: false })]);
    expect(store.getState().overlay["m1"]?.important).toBeUndefined();
  });
});
