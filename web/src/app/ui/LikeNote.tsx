// SPDX-License-Identifier: AGPL-3.0-only

// What a "More like this" list is (#629). It stands where the order of a search is chosen:
// there is nothing to choose, because the closest message first is the answer.

import type { JSX } from "react";

import { likeOf, stripBidiControls } from "@mailroom/client-core/mail";
import { t } from "../i18n";
import { useMailState } from "../state";

export function LikeNote({ query }: { query: string }): JSX.Element | null {
  const { list, emails } = useMailState();
  const like = likeOf(query);
  if (like === null || list.comparedByMeaning === 0) return null;
  const subject = stripBidiControls(emails[like]?.subject ?? "").trim();
  return (
    <p className="search-meaning-note" role="status">
      {t(subject ? "search.likeNote" : "search.likeNote.noSubject", { subject, count: list.comparedByMeaning.toLocaleString() })}
    </p>
  );
}
