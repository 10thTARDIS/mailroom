// SPDX-License-Identifier: AGPL-3.0-only

// THE SETTINGS PAGE'S SECTIONS (v1.105 beta 3, #30).
//
// Settings used to be one accordion of eighteen rows. It is now a PAGE: a column of
// sections grouped under five headings down the left, one section at a time on the
// right. A section is one or more of the old ROWS, and the route vocabulary did not
// change — `#/settings/<row id>` still names a row, and every row belongs to exactly
// one section, so every link anything has ever made still lands on the controls it
// named (core/routes.ts parseRoute already rewrote the three #373 ids to rows).
//
// WHY THE SECTION ID IS A ROW ID. A section is named by the first of its rows, so
// `#/settings/senders` is the Senders section and `#/settings/reading` is Reading and
// safety. A row that shares a section resolves to it through `sectionOfRow`, so
// nothing needs a second URL vocabulary, and a link to a row that moved lands on the
// section holding it rather than on nothing.
//
// PURE, AND KEPT OUT OF THE COMPONENT, because the failure it guards is silent: a row
// that no section lists is a URL that opens a page with the wrong thing on it, or
// with nothing. The tests enumerate SETTINGS_ROWS and require every one to resolve.

import type { SettingsRowId } from "../../../core/routes";
import type { MessageKey } from "../../i18n";
import { filterSettings } from "./search";
import type { SearchableRow } from "./search";

export type SettingsGroupId = "sorting" | "accounts" | "privacy" | "data" | "device";

export interface SettingsSectionDef {
  /** The id of the section's FIRST row; also its route segment. */
  id: SettingsRowId;
  /** The section's name — its `h2`, and its entry in the left column. */
  name: MessageKey;
  /** The rows it shows, in order. */
  rows: readonly SettingsRowId[];
}

export interface SettingsGroupDef {
  id: SettingsGroupId;
  name: MessageKey;
  sections: readonly SettingsSectionDef[];
}

export const SETTINGS_GROUPS: readonly SettingsGroupDef[] = [
  {
    id: "sorting",
    name: "settings.group.sorting",
    sections: [
      { id: "areas", name: "settings.areas", rows: ["areas"] },
      { id: "labels", name: "settings.labels", rows: ["labels"] },
      { id: "line", name: "settings.line", rows: ["line"] },
      { id: "learned", name: "settings.learned.title", rows: ["learned"] },
      { id: "rules", name: "settings.rulesAndFilters", rows: ["rules"] },
      { id: "saved-searches", name: "savedSearch.manage", rows: ["saved-searches"] },
      { id: "tray", name: "settings.tray", rows: ["tray"] },
    ],
  },
  {
    id: "accounts",
    name: "settings.group.accounts",
    sections: [
      { id: "accounts", name: "settings.accounts", rows: ["accounts"] },
      { id: "address-books", name: "settings.addressBooks", rows: ["address-books"] },
      { id: "calendars", name: "settings.calendars", rows: ["calendars"] },
      { id: "identities", name: "settings.identities", rows: ["identities"] },
      { id: "disposable-addresses", name: "settings.disposable", rows: ["disposable-addresses"] },
      { id: "out-of-office", name: "settings.outOfOffice", rows: ["out-of-office"] },
      { id: "notifications", name: "settings.notifications", rows: ["notifications"] },
    ],
  },
  {
    id: "privacy",
    name: "settings.group.privacy",
    sections: [
      { id: "senders", name: "settings.senders", rows: ["senders"] },
      // Its own section (#462): read receipts and remote images are about
      // reading any message, and a name the sidebar never shows is not findable.
      { id: "reading", name: "settings.reading", rows: ["reading"] },
      { id: "search", name: "settings.search", rows: ["search"] },
      { id: "keys", name: "settings.keys", rows: ["keys"] },
      { id: "api-keys", name: "settings.aiTools", rows: ["api-keys"] },
      // Only on a server with a language model (SettingsRoute leaves it out).
      { id: "ai-help", name: "settings.aiHelp", rows: ["ai-help"] },
      { id: "activity", name: "settings.activity", rows: ["activity"] },
      { id: "devices", name: "settings.devices", rows: ["devices"] },
    ],
  },
  {
    id: "data",
    name: "settings.group.data",
    sections: [
      { id: "cleanup", name: "settings.cleanup", rows: ["cleanup"] },
      { id: "data", name: "settings.exportDelete", rows: ["data"] },
    ],
  },
  {
    id: "device",
    name: "settings.group.device",
    sections: [
      { id: "appearance", name: "settings.appearance", rows: ["appearance"] },
      { id: "keyboard", name: "settings.shortcuts", rows: ["keyboard"] },
      { id: "offline", name: "settings.offline", rows: ["offline"] },
    ],
  },
];

/** Every section, in page order. */
export const SETTINGS_SECTION_DEFS: readonly SettingsSectionDef[] = SETTINGS_GROUPS.flatMap(
  (g) => g.sections,
);

/** The section a row is part of. Null only for an id no section lists — which the
 * tests treat as a failure, never as an answer. */
export function sectionOfRow(row: SettingsRowId): SettingsSectionDef | null {
  return SETTINGS_SECTION_DEFS.find((s) => s.rows.includes(row)) ?? null;
}

/** The section a section id names, or null. */
export function sectionById(id: SettingsRowId | null): SettingsSectionDef | null {
  return id === null ? null : sectionOfRow(id);
}

/**
 * The sections a query leaves standing: those with at least one row whose name,
 * state line or values match (ui/settings/search.ts decides what a match is).
 * An empty query matches every section — "nothing asked" is not "no matches".
 *
 * Takes the rows already built, so this module never has to know what a rule or an
 * area is; the caller hands over each row's own searchable text.
 */
export function sectionsMatching<T extends SearchableRow & { id: SettingsRowId }>(
  rows: readonly T[],
  query: string,
): SettingsSectionDef[] {
  const hit = new Set(filterSettings(rows, query).map((r) => r.id));
  return SETTINGS_SECTION_DEFS.filter((s) => s.rows.some((r) => hit.has(r)));
}
