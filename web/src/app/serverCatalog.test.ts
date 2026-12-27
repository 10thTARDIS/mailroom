// SPDX-License-Identifier: AGPL-3.0-only

// THE SERVER'S COPY OF THE WORDS (#298). The Go server embeds
// internal/servertext/catalog.gen.json, generated from these locale files. This is
// the CI check that the checked-in file is what the generator produces now, so no
// second hand-kept copy can exist: change an English sentence without regenerating
// and this fails, naming the command.

import { describe, expect, it } from "vitest";

import checkedIn from "../../../internal/servertext/catalog.gen.json?raw";

import { paramsOf } from "./localeCheck";
import { en } from "./locales/en";
import { buildServerCatalog, isServerKey, serializeServerCatalog } from "./serverCatalog";
import { currentServerCatalogText } from "./serverCatalogFiles";

const source = en as Record<string, string>;

describe("the server catalog (CI)", () => {
  it("the checked-in file is current: run `npm run gen:server-catalog` in web/ when this fails", () => {
    expect(checkedIn === currentServerCatalogText()).toBe(true);
  });

  it("NEGATIVE CONTROL: changing one English server sentence makes the file stale", () => {
    const changed = { ...source, "signin.heading": "Log in" };
    expect(serializeServerCatalog(buildServerCatalog(changed, {}))).not.toBe(checkedIn);
    // A sentence the server does not use does not matter to it.
    const other = { ...source, "app.loading": "Fetching your mail…" };
    expect(serializeServerCatalog(buildServerCatalog(other, {}))).toBe(checkedIn);
  });

  it("holds English, the pseudo-locale and every server key, and nothing else", () => {
    const file = JSON.parse(checkedIn) as Record<string, Record<string, string>>;
    const keys = Object.keys(source).filter(isServerKey).sort();
    expect(keys.length).toBeGreaterThan(100);
    expect(Object.keys(file.en!).sort()).toEqual(keys);
    expect(Object.keys(file.pseudo!).sort()).toEqual(keys);
    for (const k of keys) expect(paramsOf(file.pseudo![k]!)).toEqual(paramsOf(source[k]!));
    for (const [tag, catalog] of Object.entries(file)) {
      for (const k of Object.keys(catalog)) expect({ tag, k, server: isServerKey(k) }).toEqual({ tag, k, server: true });
    }
  });

  it("a translation file contributes only the server keys it has, one language per entry", () => {
    const built = buildServerCatalog(source, { de: { "signin.heading": "Anmelden", "app.loading": "Lädt…" } });
    expect(built.de).toEqual({ "signin.heading": "Anmelden" });
    expect(Object.keys(built)).toEqual(["en", "pseudo", "de"]);
  });

  it("server text has no plural forms: the server has no plural rules", () => {
    const plural = Object.keys(source).filter((k) => isServerKey(k) && /\.(zero|one|two|few|many|other)$/.test(k));
    expect(plural).toEqual([]);
  });
});
