// SPDX-License-Identifier: AGPL-3.0-only

// WHAT THE SERVER'S REFUSAL OF A BUNDLE WRITE MEANS, IN PLAIN WORDS.
//
// `Area/set` describes a refusal in the server's own words ("store: a bundle that
// holds members cannot become a list; ..."). The person reading it did not write
// that, so it is mapped to a sentence that says what happened and what to do next
// (docs/wording.md rule 7). An answer this does not recognize is shown with the
// server's description after it rather than swallowed, because a refusal nobody
// can read is still better than silence.

import { t } from "../i18n";

export function bundleRefusalText(refusal: string | null): string {
  if (refusal === null) return t("bundle.refused", { why: "" }).trim();
  if (refusal.includes("cannot become a list")) return t("bundle.refused.hasMembers");
  if (refusal.includes("already belongs to another bundle")) return t("bundle.refused.taken");
  if (refusal.includes("invalid bundle member") || refusal.includes("is not an address")) {
    return t("bundle.refused.invalid");
  }
  return t("bundle.refused", { why: refusal });
}
