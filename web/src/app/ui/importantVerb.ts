// SPDX-License-Identifier: AGPL-3.0-only

// WHICH ROWS AN IMPORTANCE VERB CHANGES (#921, #392).
//
// A bulk gesture must never touch a row that is already where it points: a
// mixed selection marked "Not important" changes only the important rows, and
// the Undo sends back only those. (#921's first-row toggle un-marked a mixed
// selection; #392 replaced the toggle with two explicit verbs.)

/** What an importance gesture does (#392): the rows that actually CHANGE when
 * the gesture points at `important` — the only ones sent, and the only ones its
 * Undo sends back the other way. Rows already where the gesture points are left
 * out, so Undo can never flip a row the user did not change. `flags[i]` is
 * whether `ids[i]` is important now.
 *
 * TWO VERBS, NOT A TOGGLE (#392). #921 made the direction a function of the
 * selection ("mark important unless every row already is"), which left "Not
 * important" reachable only after every row was important. The user now says
 * the direction outright, and this answers only which rows move. */
export function importantChange<T>(
  ids: readonly T[],
  flags: readonly boolean[],
  important: boolean,
): { important: boolean; changed: T[] } {
  return { important, changed: ids.filter((_, i) => (flags[i] ?? false) !== important) };
}

/** Whether EVERY row is already on the `important` side: the verb's button is
 * then shown pressed. An empty list is on neither side. */
export function allOnSide(flags: readonly boolean[], important: boolean): boolean {
  return flags.length > 0 && flags.every((f) => f === important);
}

/** Which side of the line a message is on for these verbs (#392): the user's own
 * placement when it is known (`lineSide` is fetched for the open message), and
 * otherwise the model's verdict. Without this a low-scored message the user had
 * pinned above the line read as "not important": its Not important button
 * showed pressed, and pressing it did nothing although the message sat above
 * the line. List rows do not carry `lineSide` (it is body-only), so for them
 * this is the score, as before. */
export function effectiveImportant(e: { isImportant?: boolean | null; lineSide?: "surface" | "drawer" | null } | null | undefined): boolean {
  if (!e) return false;
  if (e.lineSide === "surface") return true;
  if (e.lineSide === "drawer") return false;
  return e.isImportant ?? false;
}
