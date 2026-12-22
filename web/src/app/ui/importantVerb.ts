// SPDX-License-Identifier: AGPL-3.0-only

// WHICH ROWS AN IMPORTANCE VERB CHANGES (#921, #392).
//
// A bulk gesture must never touch a row that is already where it points: a
// mixed selection marked "Not important" changes only the important rows, and
// the Undo sends back only those. (#921's first-row toggle un-marked a mixed
// selection; #392 replaced the toggle with two explicit verbs.)

/** Which side of the line a message is on, exactly as the Inbox draws it:
 * `true` above (Important), `false` below (Not important), `null` unknown.
 *
 * The user's own placement (`lineSide`) wins; otherwise the score against the
 * USER'S line threshold (DeskPreferences.lineThreshold), the same comparison the
 * server's lineSideSQL makes. An unscored message has no side.
 *
 * ⚠ WHY NOT `isImportant`. That flag is the score at a FIXED 0.6 cutoff
 * (internal/api ImportantThreshold), while the Inbox's line is the user's own
 * threshold. A message scored between the two sat above the line yet read as
 * "not important", so Not important skipped it and sent nothing; an unscored
 * message read the same way. Found in the 2.1.0-rc.1 retest. `isImportant` is
 * used only when no threshold is known. */
export function importanceSide(
  e: { isImportant?: boolean | null; priorityScore?: number | null; lineSide?: "surface" | "drawer" | null } | null | undefined,
  threshold: number | null | undefined,
): boolean | null {
  if (!e) return null;
  if (e.lineSide === "surface") return true;
  if (e.lineSide === "drawer") return false;
  if (typeof e.priorityScore === "number") {
    if (typeof threshold === "number") return e.priorityScore >= threshold;
    return e.isImportant ?? null;
  }
  return null;
}

/** What an importance gesture does (#392): the rows that actually CHANGE when
 * the gesture points at `important` — the only ones sent, and the only ones its
 * Undo sends back the other way. A row already on that side is left out, so Undo
 * never flips a row the user did not change; a row with NO side (unscored) is
 * included either way, because the server records the user's placement for it.
 * `sides[i]` is importanceSide of `ids[i]`.
 *
 * TWO VERBS, NOT A TOGGLE (#392). #921 made the direction a function of the
 * selection ("mark important unless every row already is"), which left "Not
 * important" reachable only after every row was important. The user now says
 * the direction outright, and this answers only which rows move. */
export function importantChange<T>(
  ids: readonly T[],
  sides: readonly (boolean | null)[],
  important: boolean,
): { important: boolean; changed: T[] } {
  return { important, changed: ids.filter((_, i) => (sides[i] ?? null) !== important) };
}

/** Whether EVERY row is already on the `important` side: the verb's button is
 * then shown pressed. An empty list, or any row with no side, is not. */
export function allOnSide(sides: readonly (boolean | null)[], important: boolean): boolean {
  return sides.length > 0 && sides.every((f) => f === important);
}
