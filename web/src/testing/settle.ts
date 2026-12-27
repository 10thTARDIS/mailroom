// SPDX-License-Identifier: AGPL-3.0-only

import type { TestGlobals } from "./reactWork";

const LIMIT_MS = 5000;
const QUIET_TURNS = 3;

/**
 * Waits until React has nothing left to draw.
 *
 * Use this in place of a single `setTimeout(0)`. React queues a redraw for a
 * later turn of the event loop, and the redraw of what an effect changed for a
 * turn after that. On a busy machine the timer runs first, and the test looks at
 * the old page. This waits until the queue has stayed empty for a few turns,
 * however long that takes, so it is also the right wait before asserting that
 * something did NOT appear, where polling would pass at once.
 *
 * It does not wait for timers or for a promise that settles later than the next
 * few turns. For those, use `vi.waitFor` on the result itself.
 */
export async function settle(): Promise<void> {
  const pending = (globalThis as unknown as TestGlobals).__pendingImmediates;
  if (!pending) throw new Error("settle: src/testing/reactWork.ts is not in vitest's setupFiles");
  const started = performance.now();
  for (let quiet = 0; quiet < QUIET_TURNS; ) {
    await new Promise((resolve) => setTimeout(resolve, 0));
    quiet = pending() === 0 ? quiet + 1 : 0;
    if (performance.now() - started > LIMIT_MS && quiet === 0) {
      throw new Error(`settle: React was still drawing after ${LIMIT_MS / 1000} s`);
    }
  }
}
