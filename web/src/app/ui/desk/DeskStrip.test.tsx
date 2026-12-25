// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// The in-tray and follow-up strip (#151): one slim line of real links to the
// in-tray page, and nothing in it expands.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { DeskStrip } from "./DeskStrip";

let root: Root;
let host: HTMLElement;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

function mount(over: Partial<React.ComponentProps<typeof DeskStrip>> = {}) {
  const onOpenTray = vi.fn();
  flushSync(() =>
    root.render(
      <DeskStrip
        trayHref="#/tray"
        onOpenTray={onOpenTray}
        count={2}
        total={2}
        oldestWaitMs={20 * 60 * 1000}
        overWeek={0}
        followUpCount={1}
        {...over}
      />,
    ),
  );
  return { onOpenTray };
}

describe("DeskStrip", () => {
  it("states the in-tray and the follow-ups in one line, with the way in", () => {
    mount();
    const text = host.querySelector("nav")?.textContent ?? "";
    expect(text).toContain("Starred · 2 · oldest waiting under an hour");
    expect(text).toContain("Open Starred");
    expect(text).toContain("Follow up · 1");
  });

  it("is links to the in-tray page, and nothing else — no button, no disclosure", () => {
    const { onOpenTray } = mount();
    const links = [...host.querySelectorAll("a")];
    expect(links).toHaveLength(2);
    for (const a of links) expect(a.getAttribute("href")).toBe("#/tray");
    expect(host.querySelectorAll("button")).toHaveLength(0);
    expect(host.querySelector("[aria-expanded]")).toBeNull();
    flushSync(() => links[1]?.click());
    expect(onOpenTray).toHaveBeenCalledTimes(1);
  });

  it("never expands: clicking it changes nothing in place", () => {
    mount();
    const before = host.innerText ?? host.textContent;
    flushSync(() => host.querySelector("a")?.click());
    expect(host.textContent).toBe(before);
    expect(host.querySelectorAll("li, [role=row]")).toHaveLength(0);
  });

  it("leaves a modified click to the browser", () => {
    const { onOpenTray } = mount();
    flushSync(() => {
      host.querySelector("a")?.dispatchEvent(
        new MouseEvent("click", { bubbles: true, cancelable: true, button: 0, ctrlKey: true }),
      );
    });
    expect(onOpenTray).not.toHaveBeenCalled();
  });

  it("draws no follow-up link when nothing is due", () => {
    mount({ followUpCount: 0 });
    expect(host.querySelectorAll("a")).toHaveLength(1);
    expect(host.textContent).not.toContain("Follow up");
  });

  it("says an empty tray in the same line", () => {
    mount({ count: 0, total: 0, oldestWaitMs: null, followUpCount: 0 });
    expect(host.textContent).toContain("Starred · 0");
    expect(host.textContent).not.toContain("oldest");
  });

  it("says when it is a snapshot", () => {
    mount({ asOfSeconds: 90 });
    expect(host.textContent).toContain("as of");
  });
});
