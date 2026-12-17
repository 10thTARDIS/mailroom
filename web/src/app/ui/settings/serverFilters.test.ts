// SPDX-License-Identifier: AGPL-3.0-only

// Server filters, the pure half (#29): the draft, the whole-list patch, list
// moves, the form's own checks and the status sentences.

import { describe, expect, it } from "vitest";

import type { ServerFilters } from "@mailroom/client-core/jmap";
import {
  draftsFrom,
  isDirty,
  moveItem,
  newFilter,
  problem,
  setMove,
  statusLine,
  toPatch,
} from "./serverFilters";

function obj(over: Partial<ServerFilters> = {}): ServerFilters {
  return {
    id: "A1", accountName: "Main", isSupported: true, filters: [], serverState: "off", serverDetail: "",
    checkedAt: null, legacyScriptKept: false, script: "", ...over,
  };
}

describe("moveItem", () => {
  it("moves one item and leaves the original alone", () => {
    const a = [1, 2, 3];
    expect(moveItem(a, 0, 1)).toEqual([2, 1, 3]);
    expect(a).toEqual([1, 2, 3]);
  });
  it("does nothing past either end", () => {
    const a = [1, 2];
    expect(moveItem(a, 0, -1)).toBe(a);
    expect(moveItem(a, 1, 2)).toBe(a);
  });
});

describe("setMove", () => {
  it("ticks Stop with a new Move, and leaves Stop when Move is untoggled", () => {
    const f = setMove(newFilter(), true);
    expect(f.move && f.stop).toBe(true);
    const g = setMove(f, false);
    expect(g.move).toBe(false);
    expect(g.stop).toBe(true);
  });
});

describe("toPatch", () => {
  it("sends isEnabled on every filter, mailboxId on move only, headerName only for header", () => {
    const f = newFilter();
    f.name = "News";
    f.conditions = [
      { key: "a", field: "header", headerName: "X-Foo", op: "is", value: "bar" },
      { key: "b", field: "from", headerName: "stale", op: "contains", value: "x@example.com" },
    ];
    const moved = setMove(f, true);
    moved.mailboxId = "M1";
    moved.markRead = true;
    const off = newFilter();
    off.isEnabled = false;
    off.flag = true;
    off.conditions[0]!.value = "y";
    const patch = toPatch([moved, off]);
    expect(patch).toHaveLength(2);
    expect(patch[0]).toEqual({
      id: "", name: "News", isEnabled: true, match: "all",
      conditions: [
        { field: "header", headerName: "X-Foo", op: "is", value: "bar" },
        { field: "from", headerName: "", op: "contains", value: "x@example.com" },
      ],
      actions: [{ type: "move", mailboxId: "M1" }, { type: "markRead" }, { type: "stop" }],
    });
    expect(patch[1]!.isEnabled).toBe(false);
    expect(patch[1]!.actions).toEqual([{ type: "flag" }]);
  });
  it("round-trips a stored list and reports it clean", () => {
    const o = obj({
      filters: [{
        id: "F1", name: "a", isEnabled: true, match: "any",
        conditions: [{ field: "subject", headerName: "", op: "endsWith", value: "x" }],
        actions: [{ type: "move", mailboxId: "M1" }, { type: "stop" }],
      }],
    });
    const d = draftsFrom(o);
    expect(toPatch(d)).toEqual(o.filters);
    expect(isDirty(d, o)).toBe(false);
    d[0]!.name = "b";
    expect(isDirty(d, o)).toBe(true);
  });
});

describe("problem", () => {
  const folders = new Set(["M1"]);
  it("names an unfinished filter", () => {
    const f = newFilter();
    expect(problem([f], folders)).toContain("Filter 1");
    f.conditions[0]!.value = "x";
    expect(problem([f], folders)).toContain("does nothing");
    f.move = true;
    expect(problem([f], folders)).toContain("no folder");
    f.mailboxId = "M1";
    expect(problem([f], folders)).toBeNull();
  });
  it("wants a header name for another header", () => {
    const f = newFilter();
    f.stop = true;
    f.conditions[0]!.value = "x";
    f.conditions[0]!.field = "header";
    expect(problem([f], folders)).toContain("header name");
  });
});

describe("statusLine", () => {
  it("says On your mail server when active", () => {
    expect(statusLine(obj({ serverState: "active" })).text).toContain("On your mail server");
  });
  it("keeps the server's sentence for a foreign script and says what to do", () => {
    const s = statusLine(obj({ serverState: "not_on_server", serverDetail: 'Another script, "webmail", is active.' }));
    expect(s.text).toContain('"webmail"');
    expect(s.text).toContain("turn off the other filters");
    expect(s.warn).toBe(true);
  });
  it("warns on displaced, missing, modified and error; not on off", () => {
    for (const st of ["displaced", "missing", "modified", "error"] as const) {
      expect(statusLine(obj({ serverState: st })).warn).toBe(true);
    }
    expect(statusLine(obj()).warn).toBe(false);
  });
  it("states why an account is unsupported", () => {
    expect(statusLine(obj({ isSupported: false, unsupportedReason: "no ManageSieve here" })).text).toContain("no ManageSieve here");
  });
});
