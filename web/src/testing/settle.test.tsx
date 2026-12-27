// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

import { useEffect, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import type { TestGlobals } from "./reactWork";
import { settle } from "./settle";

/** Stands in for a busy machine: nothing else runs for this long. */
function block(ms: number): void {
  const until = performance.now() + ms;
  while (performance.now() < until);
}

let update: (n: number) => void;
function Page() {
  const [n, setN] = useState(0);
  const [after, setAfter] = useState(0);
  update = setN;
  useEffect(() => setAfter(n), [n]);
  return (
    <p>
      {n} {after}
    </p>
  );
}

let host: HTMLElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  root = createRoot(host);
  root.render(<Page />);
});
afterEach(() => root.unmount());

/** Updates the page at the moment a timer is sure to run before React does. */
async function updateWhileBusy(n: number, wait: () => Promise<unknown>): Promise<void> {
  await settle();
  expect(host.textContent).toBe("0 0");
  await new Promise((resolve) => (globalThis as unknown as TestGlobals).setImmediate(resolve));
  update(n);
  const waited = wait();
  block(5);
  await waited;
}

it("waits for the redraw, and for what its effect draws, when the machine is busy", async () => {
  await updateWhileBusy(1, settle);
  expect(host.textContent).toBe("1 1");
});

it("control: one setTimeout(0) sees the old page", async () => {
  await updateWhileBusy(1, () => new Promise((resolve) => setTimeout(resolve, 0)));
  expect(host.textContent).toBe("0 0");
});

it("no test waits for a single setTimeout(0)", () => {
  const files = import.meta.glob("../**/*.test.{ts,tsx}", {
    query: "?raw",
    import: "default",
    eager: true,
  }) as Record<string, string>;
  expect(Object.keys(files).length).toBeGreaterThan(200);
  const oneTick = /setTimeout\((\w+), 0\)/;
  const found = Object.keys(files).filter((name) => name !== "./settle.test.tsx" && oneTick.test(files[name] ?? ""));
  expect(found, "use settle() from src/testing/settle.ts").toEqual([]);
});
