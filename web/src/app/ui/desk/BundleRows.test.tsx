// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// A bundle's member row and its three actions (ADR-065 section 1): the name, the
// unread count, the newest subject; Mark all read, Archive all and Unsubscribe as
// visible buttons whose accessible name is their visible label.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { BundleGroup } from "@mailroom/client-core/mail";
import { BundleMemberActions, BundleMemberRow, BundlePartialNote } from "./BundleRows";

const group: BundleGroup = {
  id: "address:news@example.com",
  member: { kind: "address", key: "news@example.com" },
  isMember: true,
  name: "Example News",
  ids: ["a", "b", "c"],
  unreadIds: ["a", "b"],
  newestId: "a",
  newestSubject: "This week",
  newestAt: "2026-12-01T10:00:00Z",
};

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

describe("BundleMemberRow", () => {
  it("shows who, how many are unread and the newest subject, and toggles", () => {
    const onToggle = vi.fn();
    flushSync(() =>
      root.render(<BundleMemberRow group={group} expanded={false} now={Date.parse("2026-12-02T10:00:00Z")} onToggle={onToggle} />),
    );
    const b = host.querySelector("button") as HTMLButtonElement;
    expect(b.textContent).toContain("Example News");
    expect(b.textContent).toContain("2 unread");
    expect(b.textContent).toContain("This week");
    expect(b.getAttribute("aria-expanded")).toBe("false");
    b.click();
    expect(onToggle).toHaveBeenCalledOnce();
  });

  it("says All read when nothing is unread", () => {
    flushSync(() =>
      root.render(
        <BundleMemberRow group={{ ...group, unreadIds: [] }} expanded now={0} onToggle={() => {}} />,
      ),
    );
    expect(host.textContent).toContain("All read");
    expect(host.querySelector("button")?.getAttribute("aria-expanded")).toBe("true");
  });
});

describe("BundleMemberActions", () => {
  const mount = (g: BundleGroup, fns = { read: vi.fn(), arch: vi.fn(), unsub: vi.fn() }) => {
    flushSync(() =>
      root.render(
        <>
          <span id="bundle-member-address-news-example-com">{g.name}</span>
          <BundleMemberActions group={g} onMarkRead={fns.read} onArchive={fns.arch} onUnsubscribe={fns.unsub} />
        </>,
      ),
    );
    return fns;
  };
  const buttons = (): HTMLButtonElement[] => [...host.querySelectorAll("button")];

  it("shows three visible labeled buttons, with no menu, each named by its label", () => {
    mount(group);
    expect(buttons().map((b) => b.textContent)).toEqual(["Mark all read", "Archive all", "Unsubscribe"]);
    for (const b of buttons()) {
      expect(b.getAttribute("aria-label")).toBeNull();
      expect(b.getAttribute("aria-haspopup")).toBeNull();
      expect(b.getAttribute("aria-describedby")).toBe("bundle-member-address-news-example-com");
    }
  });

  it("calls the matching handler for each", () => {
    const fns = mount(group);
    buttons().forEach((b) => b.click());
    expect(fns.read).toHaveBeenCalledOnce();
    expect(fns.arch).toHaveBeenCalledOnce();
    expect(fns.unsub).toHaveBeenCalledOnce();
  });

  it("disables Mark all read when nothing is unread (and keeps the others)", () => {
    mount({ ...group, unreadIds: [] });
    expect(buttons()[0]?.disabled).toBe(true);
    expect(buttons()[1]?.disabled).toBe(false);
  });
});

describe("BundlePartialNote", () => {
  it("reports its bound", () => {
    flushSync(() => root.render(<BundlePartialNote loaded={50} total={120} />));
    expect(host.textContent).toContain("Showing 50 of 120 conversations");
  });
});
