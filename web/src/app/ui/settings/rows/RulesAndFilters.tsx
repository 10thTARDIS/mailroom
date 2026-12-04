// SPDX-License-Identifier: AGPL-3.0-only

// RULES AND FILTERS: ONE SECTION, TWO PARTS, BOTH ON SCREEN (v1.105 beta 4, #30).
//
// "Mailroom rules" is the existing rules editor, unchanged. "Server filters" is
// the provider's own server-side filters (#29, ADR-057), one block per mail account.
//
// Beta 3 drew the two as TABS. A tab is a thing you have to know to click: the
// half you are not looking at is hidden, and nothing on the page says it exists
// beyond a label. They are two headed parts side by side now (stacked when the
// panel is narrow), so the whole of the section is readable at first glance.

import type { JSX } from "react";

import { RulesBody } from "../../RuleEditor";
import type { RuleDraft } from "../../RuleEditor";
import { t } from "../../../i18n";
import { ServerFiltersBody } from "./ServerFiltersRow";

export function RulesAndFilters({ initialDraft }: { initialDraft?: RuleDraft | undefined }): JSX.Element {
  return (
    <div className="rules-and-filters">
      <section className="rules-part rules-part-mailroom" aria-labelledby="rules-mailroom-heading">
        <h4 id="rules-mailroom-heading" className="sheet-section">
          {t("settings.rules.tab.rules")}
        </h4>
        <RulesBody {...(initialDraft ? { initialDraft } : {})} />
      </section>
      <section className="rules-part rules-part-server" aria-labelledby="rules-server-heading">
        <h4 id="rules-server-heading" className="sheet-section">
          {t("settings.rules.tab.server")}
        </h4>
        <ServerFiltersBody />
      </section>
    </div>
  );
}
