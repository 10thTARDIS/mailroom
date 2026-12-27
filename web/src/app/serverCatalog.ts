// SPDX-License-Identifier: AGPL-3.0-only

// THE SERVER'S COPY OF THE WORDS IT SAYS (#298). The server renders a few things
// itself: the sign-in, error and app-approval pages, and the emails Mailroom
// sends. Those words are written once, here in the web locale files, and this
// module derives the file the server embeds
// (internal/servertext/catalog.gen.json): only the keys the server uses, for
// English, every translation file, and the pseudo-locale.
//
// There is no second hand-kept catalog. `npm run gen:server-catalog` (in web/)
// rewrites the file; serverCatalog.test.ts fails CI when the checked-in file is
// not what this derives, so a changed English word cannot reach the web app
// and miss the server.
//
// A key is the server's when it starts with one of SERVER_KEY_PREFIXES or is in
// SERVER_KEYS. Add a server-made sentence under `server.` in en.ts and it is
// picked up. Server text has no plural forms: write the sentence so it does not
// need one.

import { pseudoCatalog } from "./pseudoLocale";

export const SERVER_KEY_PREFIXES = ["signin.", "server.", "apiKeys.scope."];

/** Keys the server shares with the web app that do not sit under a server prefix. */
export const SERVER_KEYS = ["apiKeys.create.askFirstFor", "apiKeys.create.askFirstHint"];

export function isServerKey(key: string): boolean {
  return SERVER_KEYS.includes(key) || SERVER_KEY_PREFIXES.some((p) => key.startsWith(p));
}

type Catalog = Record<string, string>;

/** The catalogs the server embeds, by locale tag: "en", "pseudo", and one per translation file. */
export function buildServerCatalog(english: Catalog, translations: Record<string, Catalog>): Record<string, Catalog> {
  const pick = (c: Catalog): Catalog => Object.fromEntries(Object.entries(c).filter(([k]) => isServerKey(k)));
  const en = pick(english);
  const out: Record<string, Catalog> = { en, pseudo: pseudoCatalog(en) };
  for (const [tag, catalog] of Object.entries(translations)) out[tag] = pick(catalog);
  return out;
}

/** The checked-in file's exact text: keys sorted, so a diff shows only real changes. */
export function serializeServerCatalog(catalogs: Record<string, Catalog>): string {
  const sorted = (c: Catalog) => Object.fromEntries(Object.entries(c).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)));
  const tags = Object.keys(catalogs).sort((a, b) => (a === "en" ? -1 : b === "en" ? 1 : a < b ? -1 : 1));
  return JSON.stringify(Object.fromEntries(tags.map((t) => [t, sorted(catalogs[t]!)])), null, 2) + "\n";
}
