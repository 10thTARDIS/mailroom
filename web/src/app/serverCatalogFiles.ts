// SPDX-License-Identifier: AGPL-3.0-only

// The server catalog built from the locale files on disk. Shared by the
// generator script (scripts/gen-server-catalog.mjs) and the test that checks the
// checked-in file, so the two cannot disagree about what "current" means.

import { en } from "./locales/en";
import { buildServerCatalog, serializeServerCatalog } from "./serverCatalog";

const files = import.meta.glob<{ default: Record<string, string> }>(["./locales/*.ts", "!./locales/en.ts"], { eager: true });

export function currentServerCatalogText(): string {
  const translations: Record<string, Record<string, string>> = {};
  for (const [path, mod] of Object.entries(files)) translations[/\/([^/]+)\.ts$/.exec(path)![1]!] = mod.default;
  return serializeServerCatalog(buildServerCatalog(en as Record<string, string>, translations));
}
