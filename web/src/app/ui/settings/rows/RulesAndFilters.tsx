// SPDX-License-Identifier: AGPL-3.0-only

// RULES AND FILTERS: ONE SECTION, TWO TABS (v1.105 beta 3, #30).
//
// "Mailroom rules" is the existing rules editor, unchanged. "Server filters" is
// where the provider's own server-side filters (#29) will live; until beta 4 builds
// it, the tab says so rather than being absent, so the section's shape does not
// change when they arrive and nobody is left wondering where they are.
//
// A TABLIST, NOT A DISCLOSURE: the two are alternatives of one thing, only one is
// ever on screen, and the keyboard owes the pattern its arrows (Left/Right between
// tabs, Home/End to the ends). The tab in use is local state — it is a view of the
// section, not somewhere to link to, and a URL that named it would change when
// someone merely looked at the other half.

import { useRef, useState } from "react";
import type { JSX } from "react";

import { RulesBody } from "../../RuleEditor";
import type { RuleDraft } from "../../RuleEditor";
import { t } from "../../../i18n";
import type { MessageKey } from "../../../i18n";

type Tab = "rules" | "server";
const TABS: readonly { id: Tab; label: MessageKey }[] = [
  { id: "rules", label: "settings.rules.tab.rules" },
  { id: "server", label: "settings.rules.tab.server" },
];

export function RulesAndFilters({ initialDraft }: { initialDraft?: RuleDraft | undefined }): JSX.Element {
  const [tab, setTab] = useState<Tab>("rules");
  const refs = useRef<Record<Tab, HTMLButtonElement | null>>({ rules: null, server: null });

  const move = (to: Tab): void => {
    setTab(to);
    refs.current[to]?.focus();
  };

  return (
    <>
      <div className="settings-tabs" role="tablist" aria-label={t("settings.rules.tabs.label")}>
        {TABS.map((x) => (
          <button
            key={x.id}
            type="button"
            role="tab"
            id={`rules-tab-${x.id}`}
            className="settings-tab"
            aria-selected={tab === x.id}
            aria-controls={`rules-panel-${x.id}`}
            // The roving tabindex a tablist owes: one stop for the list, arrows
            // inside it.
            tabIndex={tab === x.id ? 0 : -1}
            ref={(el) => {
              refs.current[x.id] = el;
            }}
            onClick={() => setTab(x.id)}
            onKeyDown={(ev) => {
              const at = TABS.findIndex((y) => y.id === tab);
              const last = TABS.length - 1;
              const to =
                ev.key === "ArrowRight" ? at + 1 > last ? 0 : at + 1
                : ev.key === "ArrowLeft" ? at - 1 < 0 ? last : at - 1
                : ev.key === "Home" ? 0
                : ev.key === "End" ? last
                : null;
              if (to === null) return;
              ev.preventDefault();
              move((TABS[to] as { id: Tab }).id);
            }}
          >
            {t(x.label)}
          </button>
        ))}
      </div>
      {tab === "rules" ? (
        <div role="tabpanel" id="rules-panel-rules" aria-labelledby="rules-tab-rules">
          <RulesBody {...(initialDraft ? { initialDraft } : {})} />
        </div>
      ) : (
        <div role="tabpanel" id="rules-panel-server" aria-labelledby="rules-tab-server">
          <p className="field-hint">{t("settings.rules.server.placeholder")}</p>
        </div>
      )}
    </>
  );
}
