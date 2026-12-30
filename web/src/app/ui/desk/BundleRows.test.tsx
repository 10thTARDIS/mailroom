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
import { BundleHeadRow, BundleHeldRow, BundleMemberActions, BundleMemberRow, BundlePartialNote } from "./BundleRows";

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
  const mount = (g: BundleGroup, fns = { read: vi.fn(), arch: vi.fn(), unsub: vi.fn(), digest: vi.fn() }) => {
    flushSync(() =>
      root.render(
        <>
          <span id="bundle-member-address-news-example-com">{g.name}</span>
          <BundleMemberActions group={g} onMarkRead={fns.read} onArchive={fns.arch} onUnsubscribe={fns.unsub} onDigest={fns.digest} />
        </>,
      ),
    );
    return fns;
  };
  const buttons = (): HTMLButtonElement[] => [...host.querySelectorAll("button")];

  it("shows four visible labeled buttons, with no menu, each named by its label", () => {
    mount(group);
    expect(buttons().map((b) => b.textContent)).toEqual(["Mark all read", "Archive all", "Unsubscribe", "Read as digest"]);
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
    expect(fns.digest).toHaveBeenCalledOnce();
  });

  it("disables Mark all read when nothing is unread (and keeps the others)", () => {
    mount({ ...group, unreadIds: [] });
    expect(buttons()[0]?.disabled).toBe(true);
    expect(buttons()[1]?.disabled).toBe(false);
    // Nothing unread: nothing for a digest to show.
    expect(buttons()[3]?.disabled).toBe(true);
  });
});

describe("BundleHeadRow", () => {
  it("says how many are unread and has one visible Read as digest button described by it", () => {
    const onDigest = vi.fn();
    flushSync(() => root.render(<BundleHeadRow sectionKey="review:A1" name="News" unread={3} onDigest={onDigest} />));
    const b = host.querySelector("button")!;
    expect(b.textContent).toBe("Read as digest");
    expect(b.getAttribute("aria-label")).toBeNull();
    expect(document.getElementById(b.getAttribute("aria-describedby")!)?.textContent).toBe("News: 3 unread");
    b.click();
    expect(onDigest).toHaveBeenCalledOnce();
  });

  it("disables the button when nothing is unread", () => {
    flushSync(() => root.render(<BundleHeadRow sectionKey="review:A1" name="News" unread={0} onDigest={() => {}} />));
    expect(host.querySelector("button")?.disabled).toBe(true);
    expect(host.textContent).toContain("News: All read");
  });
});

describe("BundlePartialNote", () => {
  it("reports its bound", () => {
    flushSync(() => root.render(<BundlePartialNote loaded={50} total={120} atLimit={false} />));
    expect(host.textContent).toContain("Showing 50 of 120 conversations");
    expect(host.textContent).toContain("Show more to include the rest");
  });

  it("does not offer Show more at the limit, where there is none", () => {
    flushSync(() => root.render(<BundlePartialNote loaded={500} total={620} atLimit />));
    expect(host.textContent).toContain("Showing 500 of 620 conversations");
    expect(host.textContent).not.toContain("Show more");
  });
});

describe("BundleHeldRow", () => {
  it("says how many wait and until when, and Show now asks once", async () => {
    let done: (v: boolean) => void = () => {};
    const onShow = vi.fn(() => new Promise<boolean>((r) => (done = r)));
    flushSync(() =>
      root.render(<BundleHeldRow sectionKey="s/B" name="Letters" held={12} until="2026-12-04T17:00:00Z" onShow={onShow} />),
    );
    expect(host.textContent).toContain("12 messages in Letters wait until Friday");
    const b = host.querySelector("button") as HTMLButtonElement;
    expect(b.textContent).toBe("Show now");
    expect(host.querySelector(`#${b.getAttribute("aria-describedby")}`)?.textContent).toContain("Letters");
    flushSync(() => b.click());
    expect(b.disabled).toBe(true);
    b.click();
    expect(onShow).toHaveBeenCalledOnce();
    done(true);
    await vi.waitFor(() => expect(b.disabled).toBe(false));
  });

  it("doesn't name a time it doesn't have", () => {
    flushSync(() => root.render(<BundleHeldRow sectionKey="s/B" name="Letters" held={1} until={null} onShow={async () => true} />));
    expect(host.textContent).toContain("1 message in Letters is waiting");
  });
});
