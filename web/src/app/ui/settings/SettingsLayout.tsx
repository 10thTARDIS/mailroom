// SPDX-License-Identifier: AGPL-3.0-only

// THE SETTINGS PAGE'S FRAME (v1.105 beta 4, #30): a place in the app, drawn in the
// content area BESIDE the app's own sidebar like the inbox or the in-tray, not a
// card floating over it. A header with a clearly labelled way out ("Back to mail"),
// the "Find a setting" field above a column of sections grouped under five
// headings, and ONE section beside it, laid out as panels in a responsive grid
// that takes the rest of the width. Presentation and focus only — it knows nothing
// about what a section holds; the route hands it the open section's panels as
// children. Kept apart from ui/routes/SettingsRoute.tsx because that file reads a
// dozen stores and servers and cannot be mounted in a test, while everything this
// file decides — the narrow layout's list-then-section flow, `aria-current`, where
// focus lands — is exactly what needs one.
//
// NARROW (899 px and below, ui/settings/phone.ts) IS A DIFFERENT TREE, not the same
// one restyled: the list of sections is the first screen, choosing one opens it with
// a back control, and the search field belongs to the list screen only. The app's
// own header, ☰ rail and bottom bar stay around it, so leaving is one tap.
//
// NOT A DIALOG AND NOT A FOCUS TRAP. Beta 3 covered the window and trapped Tab so
// focus could not walk out into a desk nobody could see. Now the sidebar and the
// top bar are real, visible and usable beside it, so Tab goes where the eye does.
// The route renders this inside the page's `<main id="messages">`; this is its one
// `h1`, an `h2` per section and a `nav` of the sections.

import { useEffect, useRef } from "react";
import type { ReactNode } from "react";
import type { JSX } from "react";

import { t } from "../../i18n";
import type { Route, SettingsRowId } from "../../../core/routes";
import { formatRoute } from "../../../core/routes";
import { closeFocusTarget, focusablesIn } from "../focusTrap";
import { DESK_GRID_ID } from "../desk/DeskTabs";
import { SETTINGS_GROUPS, sectionOfRow } from "./sections";
import type { SettingsSectionDef } from "./sections";

export function SettingsLayout({
  phone,
  routeSection,
  shown,
  matched,
  acct,
  query,
  setQuery,
  onOpen,
  onBack,
  onClose,
  children,
}: {
  phone: boolean;
  /** The row id the ROUTE names, or null. Focus follows changes of this. */
  routeSection: SettingsRowId | null;
  /** The section on screen, or null (the phone's list screen). */
  shown: SettingsSectionDef | null;
  /** The sections the query leaves standing (all of them for an empty query). */
  matched: readonly SettingsSectionDef[];
  acct: string | null;
  query: string;
  setQuery: (q: string) => void;
  onOpen: (id: SettingsRowId) => void;
  onBack: () => void;
  onClose: () => void;
  /** The open section's panels. */
  children?: ReactNode;
}): JSX.Element {
  const rootRef = useRef<HTMLDivElement | null>(null);
  const acctPart: Pick<Extract<Route, { page: "settings" }>, "acct"> | Record<string, never> = acct
    ? { acct }
    : {};

  /**
   * FOCUS (#447, and #30's "focus moves to the section heading when it opens").
   *
   * On arrival: the section's heading when the URL named one, otherwise the search
   * field — the one control every plain visit to this page starts at. Afterwards,
   * every change of the ROUTE's section moves focus to the new heading, so a
   * keyboard or screen-reader user who chose a section is put at its start rather
   * than left on a nav link that is now above them. Going back to the list on a
   * phone puts focus on the link for the section just left.
   *
   * ⚠ NOT WHILE THE READER IS TYPING IN THE SEARCH FIELD. A search jump writes the
   * route too; pulling focus off the field mid-word would eat the rest of the word.
   */
  const openerRef = useRef<HTMLElement | null>(null);
  const lastSection = useRef<SettingsRowId | null | undefined>(undefined);
  useEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    const prev = lastSection.current;
    lastSection.current = routeSection;
    const typing =
      document.activeElement instanceof HTMLElement &&
      document.activeElement.closest(".settings-search") !== null &&
      query !== "";
    if (prev === undefined) {
      openerRef.current = document.activeElement as HTMLElement | null;
      const target =
        routeSection !== null
          ? root.querySelector<HTMLElement>("#settings-section-heading")
          : root.querySelector<HTMLElement>(".settings-search input");
      (target ?? focusablesIn(root)[0])?.focus();
      return;
    }
    if (prev === routeSection || typing) return;
    if (routeSection === null) {
      const left = sectionOfRow(prev as SettingsRowId);
      (left ? root.querySelector<HTMLElement>(`#settings-nav-${left.id}`) : null)?.focus();
      return;
    }
    root.querySelector<HTMLElement>("#settings-section-heading")?.focus();
    // `query` is read, not a trigger: typing must not re-run this.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [routeSection]);

  // Close hands focus back to whatever opened this page if it is still in the
  // document, or to the desk's grid if not — never `<body>`, which is where a
  // screen reader loses its place entirely (#447).
  useEffect(
    () => () => {
      const opener = openerRef.current;
      if (closeFocusTarget(opener) === "opener") {
        opener?.focus();
        return;
      }
      document.querySelector<HTMLElement>(`#${DESK_GRID_ID}`)?.focus();
    },
    [],
  );

  const showList = !phone || shown === null;
  const showPane = !phone || shown !== null;

  return (
    <div
      className="settings-page"
      role="region"
      aria-label={t("settings.title")}
      ref={rootRef}
    >
      <header className="settings-header">
        {/* THE WAY OUT, in words, first on the page. Beta 2's was a ✕ in a corner of
            a card, and finding it took several seconds. The sidebar beside this page
            leaves it too; this is the one that says so. */}
        <button type="button" className="button settings-exit" onClick={onClose}>
          <span aria-hidden="true">‹ </span>
          {t("settings.backToMail")}
        </button>
        <h1>{t("settings.title")}</h1>
      </header>

      <div className={`settings-layout${phone ? " is-phone" : ""}`}>
        {showList ? (
          <div className="settings-side">
            <div className="settings-search">
              <label className="field">
                {/* The label is visible, not a placeholder: a placeholder disappears
                    the moment anyone types, taking the only explanation of what the
                    field searches with it. */}
                <span className="field-label">{t("settings.search.label")}</span>
                <input
                  type="search"
                  className="text-input"
                  value={query}
                  placeholder={t("settings.search.placeholder")}
                  onChange={(e) => setQuery(e.target.value)}
                  // ESCAPE PEELS THE NARROWED SEARCH FIRST, and the propagation stop
                  // is what makes that one layer rather than two. A `type="search"`
                  // input clears itself on Escape, AND the shell's window listener
                  // would peel the settings route on the same keystroke — one press,
                  // two layers, which is exactly what app/routing.ts's consumeEscape
                  // exists to prevent for sheets. React's stopPropagation stops the
                  // NATIVE event at its root container, so the window listener never
                  // sees it.
                  onKeyDown={(e) => {
                    if (e.key !== "Escape" || query === "") return;
                    e.preventDefault();
                    e.stopPropagation();
                    setQuery("");
                  }}
                />
              </label>
            </div>

            {matched.length === 0 ? (
              <p className="empty">{t("settings.search.none", { query })}</p>
            ) : (
              <nav className="settings-nav" aria-label={t("settings.nav.label")}>
                {SETTINGS_GROUPS.map((group) => {
                  const inGroup = group.sections.filter((s) => matched.some((m) => m.id === s.id));
                  if (inGroup.length === 0) return null;
                  return (
                    <div className="settings-nav-group" key={group.id}>
                      <p className="settings-nav-group-name" id={`settings-group-${group.id}`}>
                        {t(group.name)}
                      </p>
                      <ul aria-labelledby={`settings-group-${group.id}`}>
                        {inGroup.map((s) => (
                          <li key={s.id}>
                            <a
                              id={`settings-nav-${s.id}`}
                              className="settings-nav-link"
                              href={formatRoute({ page: "settings", section: s.id, ...acctPart })}
                              {...(shown?.id === s.id ? { "aria-current": "page" as const } : {})}
                              onClick={(ev) => {
                                if (ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
                                ev.preventDefault();
                                onOpen(s.id);
                              }}
                            >
                              {t(s.name)}
                            </a>
                          </li>
                        ))}
                      </ul>
                    </div>
                  );
                })}
              </nav>
            )}
          </div>
        ) : null}

        {showPane && shown !== null ? (
          <div className="settings-main">
            {phone ? (
              <button type="button" className="link-button settings-back" onClick={onBack}>
                ‹ {t("settings.back")}
              </button>
            ) : null}
            <section aria-labelledby="settings-section-heading">
              <h2 id="settings-section-heading" className="settings-section-heading" tabIndex={-1}>
                {t(shown.name)}
              </h2>
              {/* THE PANELS: a responsive grid, so a wide window gets several columns
                  of cards instead of one long column and a narrow one gets one
                  (app/settings.css). */}
              <div className="settings-panels">{children}</div>
            </section>
          </div>
        ) : null}
      </div>
    </div>
  );
}
