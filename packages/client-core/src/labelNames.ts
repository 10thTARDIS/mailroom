// SPDX-License-Identifier: AGPL-3.0-only

// WHAT A LABEL RENAME MAY BE, decided before anything is sent.
//
// Gmail treats two labels that differ only in capital letters as ONE label, so a
// rename to "work" while "Work" exists is a change the writeback would dead-letter
// ("differs only in capitalisation"). The server does not refuse it at the time of
// the edit, so the client does. PURE, so the rule is tested without a page.

import type { Id, Label } from "./jmap/types";

export type LabelNameProblem =
  | { kind: "empty" }
  | { kind: "unchanged" }
  | { kind: "taken"; other: string };

/** What is wrong with renaming `current` to `next`, or null when nothing is.
 * A name that differs from its own label only in capitals is allowed: that is the
 * one way to fix a capitalisation you do not like. */
export function labelNameProblem(
  next: string,
  current: Label,
  labels: readonly Label[],
): LabelNameProblem | null {
  const name = next.trim();
  if (name === "") return { kind: "empty" };
  if (name === current.name) return { kind: "unchanged" };
  const wanted = name.toLowerCase();
  const clash = labels.find((l) => l.id !== current.id && l.name.trim().toLowerCase() === wanted);
  if (clash) return { kind: "taken", other: clash.name };
  return null;
}

/** The area, if any, whose OWN label this is. Such a label cannot be deleted:
 * the area cannot exist without it (`app.areas.label_id` is ON DELETE RESTRICT). */
export function owningArea(labelId: Id, areas: readonly { id: Id; name: string; labelId: Id }[]): { id: Id; name: string } | null {
  const a = areas.find((x) => x.labelId === labelId);
  return a ? { id: a.id, name: a.name } : null;
}
