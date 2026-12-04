// SPDX-License-Identifier: AGPL-3.0-only

// WHICH AREA THE ROWS UNDER IT ARE IN — on the All tab only (#375 increment 3,
// made non-interactive by #151).
//
//   Bills · 4
//   Needs sorting · 12 · place once → label + rule
//
// A LABEL, NOT A CONTROL. It used to be a button that folded its area to a
// heading; the tabs replaced that (an area's own tab is how you look at one
// area), and a control left on a label the tabs already cover would be a second
// way to hide mail from yourself. It stays an `<h2>` so a screen reader can
// still jump from area to area by heading.
//
// THE COUNT COMES FROM THE SUMMARY, not from the rows underneath it. The two
// are different numbers on purpose: the summary is what the server says the
// area holds, the rows are the window that has been fetched. Printing the row
// count instead would make "Bills · 4" true of the screen and false of the
// mailbox, and the desk's whole claim is that its numbers are the server's.
//
// NEEDS SORTING CARRIES A HINT, because it is the only section that asks for
// work rather than just showing mail: placing a message there once is what
// creates the label and the rule that place the next one, and a label that said
// only "Needs sorting · 12" would look like a twelfth area rather than the
// pile the other eleven were made out of.

import type { JSX } from "react";

import { t } from "../../i18n";

export function AreaLabel({
  name,
  count,
  needsSorting,
}: {
  /** The area's name, or the Needs-sorting label. */
  name: string;
  count: number;
  needsSorting: boolean;
}): JSX.Element {
  return (
    <h2 className={needsSorting ? "desk-heading is-unsorted" : "desk-heading"}>
      <span className="desk-heading-name">{name}</span>
      <span className="desk-heading-count">{count}</span>
      {needsSorting ? (
        <span className="desk-heading-hint">{t("desk.section.needsSortingHint")}</span>
      ) : null}
    </h2>
  );
}
