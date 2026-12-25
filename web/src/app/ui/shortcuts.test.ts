// SPDX-License-Identifier: AGPL-3.0-only

import { afterEach, describe, expect, it } from "vitest";

import { KEYMAP, ROUTE_SCOPES, commandFor, conflicts, putInForce } from "./keymap";
import type { Scope } from "./keymap";
import { COMMANDS, DEFAULT_KEYS, DEFAULT_SHORTCUTS, applyShortcuts, effectiveKeymap, refusal, withKey } from "./shortcuts";
import type { CommandId } from "./shortcuts";

const using = (keys: Record<string, string | null>, singleKey = true) => putInForce(effectiveKeymap({ singleKey, keys }));
const press = (scope: Scope, key: string) => commandFor(scope, { key })?.command ?? null;
const LISTS = [...ROUTE_SCOPES, "digest"] as const;

afterEach(() => putInForce(KEYMAP));

describe("a changed key", () => {
  it("changes nothing when nothing was changed", () => {
    expect(effectiveKeymap(DEFAULT_SHORTCUTS)).toEqual(KEYMAP);
  });

  it("works in every list, and the old one stops", () => {
    using({ "mail.archive": "y" });
    for (const scope of LISTS) {
      expect(press(scope, "y"), scope).toBe("archive");
      expect(press(scope, "e"), scope).toBeNull();
    }
    expect(press("goto", "a")).toBe("archive"); // the place, not the verb
  });

  it("moves the letter for Open and leaves Enter", () => {
    using({ "mail.open": "v" });
    for (const scope of ["desk", "grid"] as const) {
      expect([press(scope, "v"), press(scope, "Enter"), press(scope, "o")], scope).toEqual(["open", "open", null]);
    }
  });

  it("can be no key at all", () => {
    using({ "mail.mute": null });
    expect(press("desk", "m")).toBeNull();
  });

  it("can swap two commands", () => {
    using({ "mail.archive": "s", "mail.star": "e" });
    expect([press("desk", "s"), press("desk", "e")]).toEqual(["archive", "star"]);
  });
});

describe("a key that is refused", () => {
  const why = (id: CommandId, ev: Parameters<typeof refusal>[2], prefs = DEFAULT_SHORTCUTS) => refusal(prefs, id, ev);

  it("says which command has it", () => {
    expect(why("mail.archive", { key: "s" })).toEqual({ reason: "taken", by: "mail.star" });
    expect(why("mail.archive", { key: "c" })).toEqual({ reason: "taken", by: "app.compose" });
    expect(why("app.compose", { key: "-" })).toEqual({ reason: "taken", by: "mail.dismiss" }); // one list only
    expect(why("mail.archive", { key: "E" })).toEqual({ reason: "taken", by: "mail.archiveRead" }); // the digest only
  });

  it("is free again once the other command has moved", () => {
    expect(why("mail.archive", { key: "s" }, withKey(DEFAULT_SHORTCUTS, "mail.star", "y"))).toBeNull();
    expect(why("mail.star", { key: "y" }, withKey(DEFAULT_SHORTCUTS, "mail.archive", "y"))).toEqual({
      reason: "taken",
      by: "mail.archive",
    });
  });

  it("names the kind of reserved key", () => {
    expect(why("mail.archive", { key: "w", ctrlKey: true })).toEqual({ reason: "modifier" });
    expect(why("mail.archive", { key: "w", metaKey: true })).toEqual({ reason: "modifier" });
    expect(why("mail.archive", { key: "h", altKey: true })).toEqual({ reason: "modifier" });
    for (const key of ["Enter", "Tab", "Escape", "F5", "ArrowUp", " ", "Dead"]) {
      expect(why("mail.archive", { key }), key).toEqual({ reason: "notCharacter" });
    }
    expect(why("mail.archive", { key: "3" })).toEqual({ reason: "digit" });
    expect(why("mail.archive", { key: "'" })).toEqual({ reason: "browser" });
  });

  it("is not refused when it is free, or already the command's own", () => {
    for (const key of ["y", "é", ";"]) expect(why("mail.archive", { key }), key).toBeNull();
    expect(why("mail.archive", { key: "e" })).toBeNull();
  });
});

describe("a saved setting this version can't use", () => {
  it("falls back to the default for each key that clashes, and keeps the rest", () => {
    using({ "mail.archive": "c", "mail.star": "y", "mail.pin": "y", "mail.mute": "z" });
    expect(press("desk", "e")).toBe("archive");
    expect(press("shell", "c")).toBe("compose");
    expect([press("desk", "s"), press("desk", "p"), press("desk", "z")]).toEqual(["star", "pin", "mute"]);
  });

  it("ignores reserved keys and commands it does not know", () => {
    using({ "mail.archive": "Enter", "mail.star": "4", "mail.teleport": "y", "goto.inbox": "y" });
    expect(effectiveKeymap({ singleKey: true, keys: { "mail.archive": "Enter", "mail.star": "4", "mail.teleport": "y" } })).toEqual(KEYMAP);
    expect(press("desk", "y")).toBeNull();
  });

  it("never leaves a command behind another, whatever was saved", () => {
    const ids = [...DEFAULT_KEYS.keys()];
    const letters = [..."abcdefgx'XEIU#-/?;"];
    let seed = 368;
    const next = (n: number) => (seed = (seed * 48271) % 2147483647) % n;
    let changed = 0;
    for (let round = 0; round < 300; round += 1) {
      const keys = Object.fromEntries(Array.from({ length: 6 }, () => [ids[next(ids.length)]!, letters[next(letters.length)]!]));
      const map = effectiveKeymap({ singleKey: true, keys });
      if (JSON.stringify(map) !== JSON.stringify(KEYMAP)) changed += 1;
      for (const route of LISTS) expect(conflicts([...map.anywhere, ...map.shell, ...map[route]]), JSON.stringify(keys)).toEqual([]);
    }
    expect(changed).toBeGreaterThan(100); // most rounds did apply something
  });
});

describe("single-character shortcuts switched off", () => {
  const printable = Array.from({ length: 94 }, (_, i) => String.fromCharCode(33 + i));

  it("leaves no letter, digit or symbol that does anything", () => {
    using({ "mail.archive": "y" }, false);
    for (const scope of ["shell", "grid", ...LISTS] as const) {
      expect(printable.filter((key) => press(scope, key) !== null), scope).toEqual([]);
    }
    using({}, true); // the control: the same sweep finds them when they are on
    expect(printable.filter((key) => press("desk", key) !== null)).toHaveLength(31);
  });

  it("keeps the keys that are not characters, and the chords", () => {
    using({}, false);
    expect(press("desk", "Enter")).toBe("open");
    expect(press("grid", " ")).toBe("select");
    expect(press("grid", "ArrowDown")).toBe("next");
    expect(commandFor("anywhere", { key: "k", ctrlKey: true })?.command).toBe("palette");
    expect(commandFor("composer", { key: "Enter", ctrlKey: true, shiftKey: false })?.command).toBe("send");
  });
});

describe("the synced setting", () => {
  it("applies when it arrives, and going back to the defaults undoes it", () => {
    applyShortcuts({ singleKey: true, keys: { "mail.archive": "y" } });
    expect([press("desk", "y"), press("desk", "e")]).toEqual(["archive", null]);
    applyShortcuts(undefined); // signed out, or a server without the setting
    expect([press("desk", "y"), press("desk", "e")]).toEqual([null, "archive"]);
  });
});

describe("the names on the Settings page", () => {
  it("cover every command whose key can change, once each, and no other", () => {
    const named = Object.values(COMMANDS).flatMap((g) => Object.keys(g));
    expect([...named].sort()).toEqual([...DEFAULT_KEYS.keys()].sort());
    const texts = Object.values(COMMANDS).flatMap((g) => Object.values(g));
    expect(new Set(texts).size).toBe(texts.length);
  });
});

describe("writing the setting", () => {
  it("stores only what differs from the defaults", () => {
    const changed = withKey(DEFAULT_SHORTCUTS, "mail.archive", "y");
    expect(changed.keys).toEqual({ "mail.archive": "y" });
    expect(withKey(changed, "mail.archive", "e").keys).toEqual({});
    expect(withKey(changed, "mail.archive", undefined).keys).toEqual({});
    expect(DEFAULT_SHORTCUTS.keys).toEqual({});
  });

  it("keeps commands it does not know", () => {
    expect(withKey({ singleKey: false, keys: { "mail.teleport": "y" } }, "mail.star", null)).toEqual({
      singleKey: false,
      keys: { "mail.teleport": "y", "mail.star": null },
    });
  });
});
