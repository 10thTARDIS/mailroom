// SPDX-License-Identifier: AGPL-3.0-only
//
// Vitest setup file: counts the work React has queued and not yet run.
//
// React's scheduler takes `setImmediate` once, when it is first imported, and
// queues every redraw through it. A setup file runs before that import, so
// wrapping the function here is enough to know whether React is busy. `settle`
// (settle.ts) reads the count.

/** Node's functions, which the browser types this project compiles with lack. */
export interface TestGlobals {
  setImmediate: (callback: (...args: unknown[]) => void, ...args: unknown[]) => unknown;
  clearImmediate: (handle: unknown) => void;
  __pendingImmediates?: () => number;
}

const env = globalThis as unknown as TestGlobals;
const { setImmediate, clearImmediate } = env;
const pending = new Set<unknown>();

env.setImmediate = Object.assign((callback: (...args: unknown[]) => void, ...args: unknown[]): unknown => {
  const handle: unknown = setImmediate(() => {
    pending.delete(handle);
    callback(...args);
  });
  pending.add(handle);
  return handle;
}, setImmediate);
env.clearImmediate = (handle) => {
  pending.delete(handle);
  clearImmediate(handle);
};
env.__pendingImmediates = () => pending.size;
