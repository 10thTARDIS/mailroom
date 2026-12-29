// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// The chip's key fact follows RecipientKey/lookup, not Contact.keys (#809).
// Contact.keys counts every held key, lapsed ones included, so a recipient whose
// only key expired used to read "key held" directly above an Encrypt line saying
// it could not encrypt. Each case below holds a key on the Contact (the old
// source) and varies only what the lookup says.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Contact, ContactGroup, RecipientKeyInfo } from "@mailroom/client-core/jmap";
import {
  LOOKUP_ALICE_SOON,
  LOOKUP_CAROL_EXPIRED,
  LOOKUP_NO_KEY,
} from "../../../../../packages/client-core/src/keyFixtures.testdata";
import { useState } from "react";
import { settle } from "../../../testing/settle";
import { RecipientChips } from "./RecipientChips";
import type { Chip } from "@mailroom/client-core/mail";
import { chipKeyFact, chipKeyFactFromLookup } from "@mailroom/client-core/mail";
import { sendLine } from "./sendLine";

const client = {
  contactAutocomplete: vi.fn(async (): Promise<Contact[]> => []),
  contactGroups: vi.fn(async (): Promise<ContactGroup[] | null> => null),
  contactGroupMembers: vi.fn(async (): Promise<Contact[] | null> => null),
};
vi.mock("../../state", () => ({ useApp: () => ({ client }) }));

const heldContact: Contact = {
  id: "c1",
  displayName: "Held",
  addresses: [{ address: "x@example.org", reachedMeAt: null }],
  keys: [{ fingerprint: "AAAA BBBB", kind: "pgp", source: "manual", fetchedAt: "2026-01-01T00:00:00Z" }],
};

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

/** The chip's visible text for a recipient whose Contact holds a key and whose
 * lookup answer is `info` (undefined = not loaded yet). */
function chipText(info: RecipientKeyInfo | undefined): string {
  flushSync(() =>
    root.render(
      <RecipientChips
        label="To"
        chips={[{ address: "x@example.org", name: null }]}
        onChips={() => {}}
        factFor={() => chipKeyFactFromLookup(chipKeyFact(heldContact), info)}
        onNeedFact={() => {}}
        keysAvailable={true}
      />,
    ),
  );
  return host.querySelector(".compose-chip")?.textContent ?? "";
}

describe("recipient chip follows the lookup (#809)", () => {
  it("says 'key held' for a usable key", () => {
    expect(chipText(LOOKUP_ALICE_SOON)).toContain("key held");
  });

  it("says 'key expired' for an expired key, in the neutral tone, never 'key held'", () => {
    const text = chipText(LOOKUP_CAROL_EXPIRED);
    expect(text).toContain("key expired");
    expect(text).not.toContain("key held");
    expect(host.querySelector(".compose-chip-lapsed")).not.toBeNull();
    expect(host.querySelector(".compose-chip-key")).toBeNull();
  });

  it("says 'key revoked' for a revoked key", () => {
    const text = chipText({ ...LOOKUP_CAROL_EXPIRED, reason: "revoked", expiredAt: null });
    expect(text).toContain("key revoked");
    expect(text).not.toContain("key held");
  });

  it("keeps saying 'no key' for noKey, and never 'key held'", () => {
    const text = chipText(LOOKUP_NO_KEY);
    expect(text).toContain("no key");
    expect(text).not.toContain("key held");
  });

  it("keeps the Contact-derived chip until the lookup has answered", () => {
    expect(chipText(undefined)).toContain("key held");
  });
});

describe("send line follows the same lookup (#809)", () => {
  // The send line is fed the chips' own fact, as Compose does.
  const line = (name: string, info: RecipientKeyInfo): ReturnType<typeof sendLine> =>
    sendLine(true, [{ name, fact: chipKeyFactFromLookup(chipKeyFact(heldContact), info) }], "me@example.com");

  it("counts a usable key under 'keys held for'", () => {
    expect(line("alice", LOOKUP_ALICE_SOON).parts.map((p) => p.key)).toContain("compose.send.keysHeldFor");
  });

  it("does not count an expired or revoked key under 'keys held for'", () => {
    for (const info of [LOOKUP_CAROL_EXPIRED, { ...LOOKUP_CAROL_EXPIRED, reason: "revoked" as const }]) {
      const keys = line("carol", info).parts.map((p) => p.key);
      expect(keys).not.toContain("compose.send.keysHeldFor");
      expect(keys).toContain("compose.send.noKeyFor");
    }
  });
});

describe("a group in To (#342)", () => {
  const group = (id: string, name: string, members: string[]): ContactGroup => ({ id, name, memberIds: Object.fromEntries(members.map((m) => [m, true as const])), onlyInMailroom: [], addressBooks: [] });
  const person = (name: string, ...addresses: string[]): Contact => ({ id: name, displayName: name, name, addresses: addresses.map((address) => ({ address, reachedMeAt: null })) });
  const needed: string[] = [];
  const added: Chip[][] = [];
  let chips: Chip[];
  function Field({ start, taken }: { start: Chip[]; taken: string[] }) {
    const [now, setNow] = useState(start);
    chips = now;
    return (
      <RecipientChips label="To" chips={now} onChips={setNow} taken={taken} onGroup={(c) => added.push(c)} factFor={() => "unknown"} onNeedFact={(a, known) => needed.push(`${a} ${known?.id}`)} keysAvailable={false} />
    );
  }
  const options = (): string[] => [...host.querySelectorAll("[role=option]")].map((o) => o.textContent ?? "");
  const note = (): string => host.querySelector("[role=status]")?.textContent ?? "";
  async function type(value: string, start: Chip[] = [], taken: string[] = []): Promise<void> {
    vi.useFakeTimers();
    needed.length = added.length = 0;
    flushSync(() => root.render(<Field start={start} taken={taken} />));
    const input = host.querySelector("input")!;
    flushSync(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await vi.advanceTimersByTimeAsync(200);
    vi.useRealTimers();
    await settle();
  }
  async function enter(): Promise<void> {
    flushSync(() => host.querySelector("input")!.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true })));
    await settle();
    await settle();
  }
  beforeEach(() => {
    client.contactGroups.mockResolvedValue([group("1", "My family", ["x"]), group("2", "Family", ["a", "b"]), group("3", "Family of none", [])]);
    client.contactAutocomplete.mockResolvedValue([person("Fam Ous", "fam@example.com")]);
  });

  it("is offered before people, the closest name first, and never one with nobody in it", async () => {
    await type("fam");
    expect(options()).toEqual(["FamilyGroup, 2 people", "My familyGroup, 1 person", "Fam Ousfam@example.com"]);
  });

  it("becomes its people at once: one address each, nobody twice, and who has none is named", async () => {
    client.contactGroupMembers.mockResolvedValue([
      person("Cy", "cy@example.com"),
      person("Bo", "bo@example.com", "bo@old.example"),
      person("Ann", "ann@example.com"),
      person("Di"),
      person("Ed", "ed@example.com"),
    ]);
    // Cy is in this field under the same address; Ed is in Cc.
    await type("fam", [{ address: "CY@example.com", name: null }], ["ed@example.com"]);
    await enter();
    expect(client.contactGroupMembers).toHaveBeenCalledWith("2");
    expect(chips.map((c) => c.address)).toEqual(["CY@example.com", "ann@example.com", "bo@example.com"]);
    expect(needed).toEqual(["ann@example.com Ann", "bo@example.com Bo"]);
    expect(added).toEqual([[{ address: "ann@example.com", name: "Ann" }, { address: "bo@example.com", name: "Bo" }]]);
    expect(note()).toBe("2 people from Family were added. Left out, with no email address: Di.");
    expect(host.querySelector("input")!.value).toBe("");
  });

  it("adds nobody when it can't be read", async () => {
    client.contactGroupMembers.mockResolvedValue(null);
    await type("fam");
    await enter();
    expect(chips).toEqual([]);
    expect(added).toEqual([]);
    expect(note()).toContain("nobody was added");
  });
});
