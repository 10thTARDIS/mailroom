// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// The read-receipt setting follows the user (#417): it is read from
// DeskPreferences and fails closed, and a choice an older version left in this
// browser moves to the server once, only when that cannot overwrite a choice made
// elsewhere.

import { beforeEach, describe, expect, it, vi } from "vitest";

import type { DeskPreferences } from "@mailroom/client-core/jmap";

import { legacyReceiptMigration, migrateLegacyReceiptChoice, receiptPolicyOf } from "./receiptPolicy";

const KEY = "mailroom.readReceipts";
const prefs = (readReceiptPolicy?: "never" | "ask"): DeskPreferences =>
  ({ id: "U1", ...(readReceiptPolicy ? { readReceiptPolicy } : {}) }) as DeskPreferences;

beforeEach(() => localStorage.clear());

describe("receiptPolicyOf", () => {
  it("is ask only for a server value of exactly ask; every failure reads as never", () => {
    expect(receiptPolicyOf(prefs("ask"))).toBe("ask");
    expect(receiptPolicyOf(prefs("never"))).toBe("never");
    expect(receiptPolicyOf(prefs())).toBe("never"); // an older server sends no field
    expect(receiptPolicyOf(null)).toBe("never"); // not loaded
    expect(receiptPolicyOf(undefined)).toBe("never"); // read failed
    expect(receiptPolicyOf({ id: "U1", readReceiptPolicy: "always" } as unknown as DeskPreferences)).toBe("never");
  });
});

describe("legacyReceiptMigration", () => {
  it("writes ask only for a local ask over a server still at never", () => {
    expect(legacyReceiptMigration("ask", "never")).toBe("ask");
    expect(legacyReceiptMigration("ask", "ask")).toBeNull(); // nothing to do
    expect(legacyReceiptMigration(null, "never")).toBeNull(); // local absent
    expect(legacyReceiptMigration("never", "never")).toBeNull();
    expect(legacyReceiptMigration("ask", undefined)).toBeNull(); // server cannot hold it
  });
});

describe("migrateLegacyReceiptChoice", () => {
  it("local ask + server default: sets ask once, then forgets the local value", async () => {
    localStorage.setItem(KEY, "ask");
    const write = vi.fn(async () => true);
    await migrateLegacyReceiptChoice(prefs("never"), write);
    expect(write).toHaveBeenCalledWith({ readReceiptPolicy: "ask" });
    expect(localStorage.getItem(KEY)).toBeNull();
    await migrateLegacyReceiptChoice(prefs("ask"), write); // a second load
    expect(write).toHaveBeenCalledTimes(1);
  });

  it("local ask + server ask: writes nothing, forgets the local value", async () => {
    localStorage.setItem(KEY, "ask");
    const write = vi.fn(async () => true);
    await migrateLegacyReceiptChoice(prefs("ask"), write);
    expect(write).not.toHaveBeenCalled();
    expect(localStorage.getItem(KEY)).toBeNull();
  });

  it("local absent: writes nothing", async () => {
    const write = vi.fn(async () => true);
    await migrateLegacyReceiptChoice(prefs("never"), write);
    expect(write).not.toHaveBeenCalled();
  });

  it("a failed write keeps the local value so the next load retries", async () => {
    localStorage.setItem(KEY, "ask");
    await migrateLegacyReceiptChoice(prefs("never"), async () => false);
    expect(localStorage.getItem(KEY)).toBe("ask");
  });

  it("preferences not loaded, or from a server without the field: nothing happens", async () => {
    localStorage.setItem(KEY, "ask");
    const write = vi.fn(async () => true);
    await migrateLegacyReceiptChoice(null, write);
    await migrateLegacyReceiptChoice(prefs(), write);
    expect(write).not.toHaveBeenCalled();
    expect(localStorage.getItem(KEY)).toBe("ask");
  });
});
