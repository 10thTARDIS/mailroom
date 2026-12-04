// SPDX-License-Identifier: AGPL-3.0-only

// RULES AND FILTERS: ONE SECTION, TWO PARTS, BOTH ON SCREEN (v1.105 beta 4, #30).
//
// "Mailroom rules" is the existing rules editor, unchanged. "Server filters" is
// where the provider's own server-side filters (#29) will live; until they are
// built the part says so rather than being absent, so the section's shape does not
// change when they arrive and nobody is left wondering where they are.
//
// Beta 3 drew the two as TABS. A tab is a thing you have to know to click: the
// half you are not looking at is hidden, and nothing on the page says it exists
// beyond a label. They are two headed parts side by side now (stacked when the
// panel is narrow), so the whole of the section is readable at first glance.

import type { JSX } from "react";

import { RulesBody } from "../../RuleEditor";
import type { RuleDraft } from "../../RuleEditor";
import { t } from "../../../i18n";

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
        <p className="field-hint">{t("settings.rules.server.placeholder")}</p>
      </section>
    </div>
  );
}
