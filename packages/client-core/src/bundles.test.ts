// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import { bundleCoverage, groupBundle, matchMember, memberKeyOf, normalizeListKey } from "./bundles";
import type { BundleMessage } from "./bundles";

// The cases internal/store/area_members_integration_test.go runs over the SQL
// (TestNormalizeListKeyMatchesSQL), with the answers NormalizeListKey gives. The
// client must key a message exactly as the server does, or a row's count is
// about different mail than the server files under that member.
const CASES: Array<[string, string]> = [
  ["<news.example.com>", "news.example.com"],
  ["Weekly News <News.Example.COM>", "news.example.com"],
  ["<announce@lists.example.org>", "announce.lists.example.org"],
  ["plain.example.com", "plain.example.com"],
  ["  <*.lists.example.com>  ", "lists.example.com"],
  ["Name <a.example.com> trailing", "a.example.com"],
  ["<a.example.com><b.example.com>", "b.example.com"],
  ["", ""],
  ["<>", ""],
  ["..dots..", "dots"],
  // No closing bracket after the last `<`: the raw value, as the SQL's regex.
  ["A <b> c <d", "a <b> c <d"],
];

describe("normalizeListKey", () => {
  it.each(CASES)("%j -> %j", (raw, want) => {
    expect(normalizeListKey(raw)).toBe(want);
  });
});

function msg(id: string, over: Partial<BundleMessage> = {}): BundleMessage {
  return {
    id,
    listId: null,
    fromEmail: "shop@example.com",
    fromName: "Shop",
    isSeen: false,
    receivedAt: "2026-12-01T10:00:00Z",
    subject: `Subject ${id}`,
    ...over,
  };
}

describe("memberKeyOf and matchMember", () => {
  it("keys on the list when there is one, else the lower-cased From", () => {
    expect(memberKeyOf({ listId: "<News.Example.com>", fromEmail: "A@Example.com" })).toEqual({
      kind: "list",
      key: "news.example.com",
    });
    expect(memberKeyOf({ listId: null, fromEmail: " A@Example.com " })).toEqual({
      kind: "address",
      key: "a@example.com",
    });
    expect(memberKeyOf({ listId: "<>", fromEmail: "a@example.com" })).toEqual({
      kind: "address",
      key: "a@example.com",
    });
    expect(memberKeyOf({})).toBeNull();
  });

  it("the list wins over the address, as at ingest", () => {
    const members = [
      { kind: "address" as const, key: "a@example.com" },
      { kind: "list" as const, key: "news.example.com" },
    ];
    expect(matchMember({ listId: "<news.example.com>", fromEmail: "a@example.com" }, members)).toEqual(members[1]);
    expect(matchMember({ listId: "<other.example.com>", fromEmail: "a@example.com" }, members)).toEqual(members[0]);
    expect(matchMember({ listId: null, fromEmail: "b@example.com" }, members)).toBeNull();
  });
});

describe("groupBundle", () => {
  const members = [{ kind: "address" as const, key: "shop@example.com" }];

  it("makes one row per member with the unread count and the newest subject", () => {
    const groups = groupBundle(
      [
        msg("a", { receivedAt: "2026-12-01T10:00:00Z", isSeen: true }),
        msg("b", { receivedAt: "2026-12-03T10:00:00Z" }),
        msg("c", { receivedAt: "2026-12-02T10:00:00Z" }),
        msg("d", { fromEmail: "Other@Example.com", fromName: "Other", receivedAt: "2026-12-04T10:00:00Z" }),
      ],
      members,
    );
    expect(groups.map((g) => g.member.key)).toEqual(["other@example.com", "shop@example.com"]);
    const shop = groups[1]!;
    expect(shop.isMember).toBe(true);
    expect(shop.ids).toEqual(["b", "c", "a"]);
    expect(shop.unreadIds).toEqual(["b", "c"]);
    expect(shop.newestId).toBe("b");
    expect(shop.newestSubject).toBe("Subject b");
    expect(shop.name).toBe("Shop");
    expect(groups[0]!.isMember).toBe(false);
  });

  it("puts list mail from different addresses in one row", () => {
    const list = [{ kind: "list" as const, key: "news.example.com" }];
    const groups = groupBundle(
      [
        msg("a", { listId: "<news.example.com>", fromEmail: "x@example.com" }),
        msg("b", { listId: "Weekly <NEWS.example.com>", fromEmail: "y@example.com" }),
      ],
      list,
    );
    expect(groups).toHaveLength(1);
    expect(groups[0]!.ids).toHaveLength(2);
    expect(groups[0]!.name).toBe("news.example.com");
  });

  it("keeps a message with no sender at all as its own row", () => {
    const groups = groupBundle([msg("a", { fromEmail: null }), msg("b", { fromEmail: null })], []);
    expect(groups).toHaveLength(2);
  });
});

describe("bundleCoverage: grouped counts equal the server's totals", () => {
  // A getDesk-shaped answer for one bundle: the surface section and the drawer
  // section, which a bundle shows as one list (no line inside a bundle).
  const surface = { total: 3, ids: ["a", "b", "c"] };
  const drawer = { total: 2, ids: ["d", "e"] };
  const all = ["a", "b", "c", "d", "e"].map((id, i) =>
    msg(id, { fromEmail: i % 2 === 0 ? "shop@example.com" : "news@example.com" }),
  );

  it("is exact when every page is loaded", () => {
    const groups = groupBundle(all, []);
    const cover = bundleCoverage(groups, surface.total + drawer.total);
    expect(cover.loaded).toBe(5);
    expect(cover.complete).toBe(true);
    expect(cover.loaded).toBe(cover.total);
  });

  it("says it is a lower bound when a page is missing (negative control)", () => {
    const groups = groupBundle(all.slice(0, 3), []);
    const cover = bundleCoverage(groups, surface.total + drawer.total);
    expect(cover.complete).toBe(false);
    expect(cover.loaded).toBeLessThan(cover.total);
  });
});
