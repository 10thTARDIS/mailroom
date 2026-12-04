// SPDX-License-Identifier: AGPL-3.0-only

// MEASURED OVERFLOW, as pure functions (#162/#151: no toolbar wraps).
//
// A toolbar that wraps hides its controls on a second line nobody looks at, and one
// that moves controls between the bar and a menu depending on pane width (the old
// reading toolbar's `is-squeezed`) makes people re-learn where things are. Two small
// decisions cover everything the toolbars need, and they are kept free of the DOM so
// they can be tested exactly:
//
//   * fitCount  — how many of a row's controls fit before the rest must go into
//                 More (the composer's formatting bar, the desk's selection bar).
//   * nextCompact — whether a row whose controls must STAY on it should drop their
//                 labels (the reading toolbar's fixed set), with hysteresis so a
//                 row sitting at the threshold does not flap.

/** How many of `widths` (the controls, left to right) fit in `available` px, leaving
 * room for a More button of `moreWidth` when anything is left out — or always, when
 * `alwaysMore` (the bar's More holds permanent items, so it is always drawn).
 * `gap` is the space between neighbours. The controls that do not fit are the
 * RIGHTMOST ones, so the order the user learned is the order they keep. */
export function fitCount(
  widths: readonly number[],
  available: number,
  moreWidth: number,
  gap: number,
  alwaysMore = false,
): number {
  const n = widths.length;
  const total = widths.reduce((sum, w) => sum + w, 0) + gap * Math.max(0, n - 1);
  // Everything fits and no More is needed, or More is there anyway and still fits.
  if (!alwaysMore && total <= available) return n;
  let used = moreWidth;
  let count = 0;
  for (const w of widths) {
    const next = used + gap + w;
    if (next > available) break;
    used = next;
    count += 1;
  }
  return count;
}

export interface CompactState {
  compact: boolean;
  /** The width the labelled form was measured to need. Remembered because a compact
   * row cannot say how wide the labelled one would be. */
  fullNeeds: number;
}

/** The next state of a row whose controls cannot leave it. `clientWidth` is the row's
 * width, `scrollWidth` what its content needs at the moment. */
export function nextCompact(
  state: CompactState,
  clientWidth: number,
  scrollWidth: number,
): CompactState {
  if (!state.compact) {
    if (scrollWidth > clientWidth + 1) return { compact: true, fullNeeds: scrollWidth };
    return state;
  }
  if (clientWidth >= state.fullNeeds) return { compact: false, fullNeeds: state.fullNeeds };
  return state;
}
