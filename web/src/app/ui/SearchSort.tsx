// SPDX-License-Identifier: AGPL-3.0-only

// NEWEST FIRST / BEST MATCH (#724) — the order of a search's results.
//
// Two toggle buttons in a named group rather than a <select>: there are exactly
// two orders, both visible at once is one click instead of two, and
// `aria-pressed` states which one is on in the accessibility tree. Choosing one
// is a navigation (the sort is part of the search's URL, core/routes.ts), so a
// reload or a shared link shows the same order, and Back undoes it.
//
// Best match is the server's order (Email/query `relevance`, internal/store
// EmailQuery.SortByRank) and pages like any other: "Load more" re-asks the same
// sequence for a longer window.
//
// BY MEANING (ADR-067) is a third way to look at the same search, where the server has
// it. It rewrites the query, `money I lent` to `about:"money I lent"`, and back, so the
// box always shows what is being searched and there is nothing else to keep. Its order
// is always the closest first (core views.ts), so it is one of three, not a switch
// beside the other two.

import type { JSX } from "react";

import { aboutOf, searchByMeaning, searchByWords } from "@mailroom/client-core/mail";
import type { View } from "@mailroom/client-core/sync";
import { t } from "../i18n";

type SearchView = Extract<View, { kind: "search" }>;

export function SearchSort({
  view,
  setView,
  offerMeaning = false,
}: {
  view: SearchView;
  setView: (v: View) => void;
  /** Whether the server searches by meaning. */
  offerMeaning?: boolean;
}): JSX.Element {
  const meaning = aboutOf(view.query) !== null;
  const relevance = view.sort === "relevance" && !meaning;
  const newest = !relevance && !meaning;
  const asMeaning = searchByMeaning(view.query);
  const pick = (want: boolean): void => {
    if (!meaning && want === relevance) return;
    const { sort: _drop, ...rest } = view;
    const words = meaning ? { ...rest, query: searchByWords(view.query) } : rest;
    setView(want ? { ...words, sort: "relevance" } : words);
  };
  const pickMeaning = (): void => {
    if (meaning || asMeaning === null) return;
    // Without `prefix`: the last word is not the start of one any more.
    setView({ kind: "search", query: asMeaning });
  };
  return (
    <>
    <div className="search-sort" role="group" aria-label={t("search.sort.label")}>
      <button type="button" className="search-sort-option" aria-pressed={newest} onClick={() => pick(false)}>
        {t("search.sort.newest")}
      </button>
      <button type="button" className="search-sort-option" aria-pressed={relevance} onClick={() => pick(true)}>
        {t("search.sort.relevance")}
      </button>
      {offerMeaning || meaning ? (
        <button
          type="button"
          className="search-sort-option"
          aria-pressed={meaning}
          // Not `disabled`, which a keyboard skips: then nobody hears why.
          aria-disabled={!meaning && asMeaning === null}
          title={!meaning && asMeaning === null ? t("search.sort.meaningNeedsWords") : t("search.sort.meaningHelp")}
          onClick={pickMeaning}
        >
          {t("search.sort.meaning")}
        </button>
      ) : null}
    </div>
    {meaning ? <p className="search-meaning-note">{t("search.meaningNote")}</p> : null}
    </>
  );
}
