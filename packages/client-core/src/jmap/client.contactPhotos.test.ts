// SPDX-License-Identifier: AGPL-3.0-only

// Which address has a photo, read in pages (#343).

import { describe, expect, it, vi } from "vitest";

import { JmapClient } from "./client";
import type { Contact } from "./types";

const person = (n: number, photo: string | null | undefined): Contact =>
  ({ id: String(n), displayName: "", addresses: [{ address: `P${n}@Example.com` }, { address: `alt${n}@example.com` }], ...(photo === undefined ? {} : { photo: photo && { blobId: photo, source: "mailroom" } }) }) as Contact;

function clientOf(all: Contact[]): { client: JmapClient; asked: unknown[] } {
  const client = new JmapClient({ fetch: (async () => new Response()) as unknown as typeof fetch });
  const asked: unknown[] = [];
  vi.spyOn(client, "contactsQuery").mockImplementation(async (args) => {
    asked.push(args);
    const list = all.slice(args.position ?? 0, (args.position ?? 0) + (args.limit ?? 0));
    return { list, ids: list.map((c) => c.id), total: all.length, position: args.position ?? 0 };
  });
  return { client, asked };
}

describe("contactPhotos", () => {
  it("has every address of everyone, over all the pages", async () => {
    const { client, asked } = clientOf(Array.from({ length: 150 }, (_, n) => person(n, `photo-${n}`)));
    const m = await client.contactPhotos();
    expect(m.size).toBe(300);
    expect(m.get("p149@example.com")).toBe("photo-149");
    expect(asked).toEqual([
      { filter: { hasPhoto: true }, position: 0, limit: 100 },
      { filter: { hasPhoto: true }, position: 100, limit: 100 },
    ]);
  });

  it("stops after one page of a server that doesn't know the filter, and after 2,000", async () => {
    const old = clientOf(Array.from({ length: 500 }, (_, n) => person(n, undefined)));
    expect((await old.client.contactPhotos()).size).toBe(0);
    expect(old.asked).toHaveLength(1);
    const many = clientOf(Array.from({ length: 5000 }, (_, n) => person(n, "p")));
    await many.client.contactPhotos();
    expect(many.asked).toHaveLength(20);
    const none = clientOf([]);
    expect((await none.client.contactPhotos()).size).toBe(0);
  });
});
