// SPDX-License-Identifier: AGPL-3.0-only

// BUNDLES: WHO A MESSAGE BELONGS TO, AND THE ROWS A BUNDLE IS DRAWN AS (ADR-065).
//
// A bundle is an ordinary area shown as one row per MEMBER (a sender or a list)
// rather than one row per message. Membership is keyed exactly as the server
// keys it (internal/store/area_members.go): the message's LIST KEY when it has
// one, else its From address lower-cased. Grouping on the client therefore has
// to use the same key, or a row would say "3 unread" about mail the server
// files under a different member. `normalizeListKey` is `NormalizeListKey` in
// Go, character for character, and bundles.test.ts runs it over the cases the
// Go drift test runs over the SQL.
//
// EXACT ONLY WHEN EVERY PAGE IS LOADED. The grouping sees the messages the
// section has loaded, a page at a time. `bundleCoverage` says whether that is
// all of them, so a screen can say "the newest N of M" instead of printing a
// lower bound as if it were a total (CLAUDE.md: a bounded result must report
// its bound).

import type { AreaMember, Id } from "./jmap/types";
import { trimChars } from "./trimEnd";

/** The id inside the LAST `<...>` when there is one, else the raw value; trimmed;
 * lower-cased; `@` as `.`; `<`, `>`, `*`, spaces and outer dots trimmed. Empty
 * means no list. Mirrors NormalizeListKey (Go) and senderKeySQL(SenderByList). */
export function normalizeListKey(raw: string): string {
  let v = raw;
  const i = v.lastIndexOf("<");
  if (i >= 0) {
    const j = v.indexOf(">", i + 1);
    if (j >= 0) v = v.slice(i + 1, j);
  }
  // Not a regex: the value is a header of somebody else's message, as long as they like.
  v = trimChars(v, " ").toLowerCase().replaceAll("@", ".");
  return trimChars(v, ".<>* ");
}

/** The member a message would be, by the server's keying: its list when it has
 * one, else its From address. Null when it has neither (nothing to bundle). */
export function memberKeyOf(msg: { listId?: string | null; fromEmail?: string | null }): AreaMember | null {
  const list = msg.listId ? normalizeListKey(msg.listId) : "";
  if (list !== "") return { kind: "list", key: list };
  const addr = (msg.fromEmail ?? "").trim().toLowerCase();
  if (addr !== "") return { kind: "address", key: addr };
  return null;
}

/** A stable string for a member, usable as a map key and a React key. */
export function memberId(m: AreaMember): string {
  return `${m.kind}:${m.key}`;
}

/** The member of `members` a message belongs to, or null. A list member wins over
 * an address member, as it does at ingest ("the list wins"). */
export function matchMember(
  msg: { listId?: string | null; fromEmail?: string | null },
  members: readonly AreaMember[],
): AreaMember | null {
  const list = msg.listId ? normalizeListKey(msg.listId) : "";
  if (list !== "") {
    const hit = members.find((m) => m.kind === "list" && m.key === list);
    if (hit) return hit;
  }
  const addr = (msg.fromEmail ?? "").trim().toLowerCase();
  if (addr !== "") {
    const hit = members.find((m) => m.kind === "address" && m.key === addr);
    if (hit) return hit;
  }
  return null;
}

/** What grouping needs of one message. */
export interface BundleMessage {
  id: Id;
  listId?: string | null;
  fromEmail?: string | null;
  fromName?: string | null;
  isSeen: boolean;
  receivedAt: string;
  subject: string;
}

/** One row of a bundle: a member (or, for mail that is in the bundle without
 * being a member, the key it would have). */
export interface BundleGroup {
  /** `memberId` of `member`. */
  id: string;
  member: AreaMember;
  /** Whether `member` is in the bundle's member set. False for mail that landed
   * here some other way; such a row has no "stop bundling". */
  isMember: boolean;
  /** The newest message's sender name, else its address, for an address member;
   * the list key for a list member. */
  name: string;
  /** Every loaded message of this group, newest first. */
  ids: Id[];
  unreadIds: Id[];
  newestId: Id;
  newestSubject: string;
  newestAt: string;
}

/** Groups messages into one row per member, newest group first. A message with
 * no list and no From address is its own row keyed by its id. */
export function groupBundle(messages: readonly BundleMessage[], members: readonly AreaMember[]): BundleGroup[] {
  const sorted = [...messages].sort((a, b) =>
    a.receivedAt !== b.receivedAt ? (a.receivedAt < b.receivedAt ? 1 : -1) : a.id < b.id ? 1 : -1,
  );
  const groups = new Map<string, BundleGroup>();
  for (const m of sorted) {
    const hit = matchMember(m, members);
    const member = hit ?? memberKeyOf(m) ?? { kind: "address" as const, key: `unknown:${m.id}` };
    const gid = memberId(member);
    let g = groups.get(gid);
    if (!g) {
      const listName = member.kind === "list";
      g = {
        id: gid,
        member,
        isMember: hit !== null,
        name: listName ? member.key : (m.fromName ?? "").trim() || member.key,
        ids: [],
        unreadIds: [],
        newestId: m.id,
        newestSubject: m.subject,
        newestAt: m.receivedAt,
      };
      groups.set(gid, g);
    }
    g.ids.push(m.id);
    if (!m.isSeen) g.unreadIds.push(m.id);
  }
  return [...groups.values()];
}

/** How much of a bundle the loaded pages cover. `complete` is true only when every
 * message the server counted is in the grouping, which is the only time a row's
 * count is the server's count. */
export function bundleCoverage(
  groups: readonly BundleGroup[],
  serverTotal: number,
): { loaded: number; total: number; complete: boolean } {
  const loaded = groups.reduce((n, g) => n + g.ids.length, 0);
  return { loaded, total: serverTotal, complete: loaded >= serverTotal };
}
