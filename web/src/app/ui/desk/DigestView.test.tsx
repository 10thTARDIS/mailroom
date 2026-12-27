// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE DIGEST, MOUNTED FOR REAL (ADR-065 section 5, #334), with the reading
// pane's own body component: structure, page cap, lazy loading, the read-marking
// choice, the keyboard, and the isolation of every message frame.
//
// WHAT JSDOM CAN AND CANNOT SHOW. It does not run srcdoc frames, so these tests
// read the MARKUP the component produced (the sandbox attribute, the policy in
// each document, which document each frame holds), and they click the real
// controls. That an opaque-origin frame cannot reach its sibling or the page is
// the browser's doing, and scripts/a11y-check.cjs asserts it there, in a real
// browser. The negative control for this file is DigestView.unsandboxed.test.tsx.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

import { DIGEST_IDS, IMG_A, IMG_B, frameProblems, markSeen, seedDigest, seedMany, store } from "./digestFixture";

const client = {
  fetchInlineImage: vi.fn(async () => new Blob([])),
  imageProxyEnabled: () => false,
  blobUrl: (blobId: string) => `/jmap/download/A/${blobId}`,
  fetchProxiedImage: vi.fn(async () => null),
};
const sync = { loadEmails: vi.fn(async () => undefined) };
const actions = new Proxy({}, { get: () => vi.fn(async () => true) });

vi.mock("../../state", () => ({
  useApp: () => ({ client, actions, sync, pushToast: vi.fn() }),
  useMailState: () => useSyncExternalStore(store.subscribe, store.getState),
}));
vi.mock("../shellContext", () => ({ useShell: () => ({ openViewer: vi.fn(), paneLayout: "right" }) }));

import { DigestView } from "./DigestView";
import { DIGEST_PAGE } from "./digest";
import type { BundlePartial } from "./flatten";

let host: HTMLElement;
let root: Root;
const onSetRead = vi.fn();
const onArchive = vi.fn();
const onClose = vi.fn();

async function mount(ids: string[], partial: BundlePartial | null = null): Promise<void> {
  await act(async () => {
    root.render(
      <DigestView title="Newsletters" ids={ids} partial={partial} onSetRead={onSetRead} onArchive={onArchive} onClose={onClose} />,
    );
  });
}

const articles = (): HTMLElement[] => [...document.querySelectorAll<HTMLElement>("article.digest-message")];
const buttons = (text: string): HTMLButtonElement[] =>
  [...document.querySelectorAll("button")].filter((b) => b.textContent === text);
const frames = (): HTMLIFrameElement[] => [...document.querySelectorAll("iframe")];

async function press(key: string, init: KeyboardEventInit = {}): Promise<void> {
  await act(async () => {
    window.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init }));
  });
}

beforeEach(() => {
  for (const f of [onSetRead, onArchive, onClose, sync.loadEmails]) f.mockClear();
  seedDigest();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("the digest's structure", () => {
  it("is a named dialog with the digest heading and one heading per message, newest first", async () => {
    await mount(DIGEST_IDS);
    const dialog = document.querySelector('[role="dialog"]')!;
    expect(dialog.getAttribute("aria-modal")).toBe("true");
    const title = document.getElementById(dialog.getAttribute("aria-labelledby")!)!;
    expect(title.tagName).toBe("H2");
    expect(title.textContent).toBe("Digest: Newsletters");
    expect(articles().map((a) => a.querySelector("h3")?.textContent)).toEqual(["Issue D1", "Issue D2", "Issue D3"]);
    for (const a of articles()) {
      expect(document.getElementById(a.getAttribute("aria-labelledby")!)?.tagName).toBe("H3");
    }
  });

  it("gives each message its header: sender, subject, date, and Archive and Mark as read by visible names", async () => {
    await mount(DIGEST_IDS);
    const first = articles()[0]!;
    expect(first.textContent).toContain("Sender D1");
    expect(first.querySelector("time")?.getAttribute("datetime")).toBe("2026-10-01T12:00:00.000Z");
    const names = [...first.querySelectorAll(".digest-actions button")].map((b) => b.textContent);
    expect(names).toEqual(["Mark as read", "Archive"]);
    for (const b of first.querySelectorAll(".digest-actions button")) {
      expect(b.getAttribute("aria-label")).toBeNull();
      expect(b.getAttribute("aria-describedby")).toBe(first.getAttribute("aria-labelledby"));
    }
  });

  it("offers Unsubscribe where the message offers it, and only there", async () => {
    await mount(DIGEST_IDS);
    const has = articles().map((a) => [...a.querySelectorAll("button")].some((b) => b.textContent === "Unsubscribe"));
    expect(has).toEqual([false, true, false]);
  });

  it("says when the Inbox has not loaded the whole bundle", async () => {
    await mount(DIGEST_IDS, { loaded: 3, total: 40, atLimit: false });
    const said = document.querySelector(".digest-partial")?.textContent;
    expect(said).toContain("3 messages the Inbox has loaded, out of 40");
    expect(said).toContain("choose Show more");
  });

  it("at the limit does not send the reader to a Show more that is not there", async () => {
    await mount(DIGEST_IDS, { loaded: 500, total: 620, atLimit: true });
    const said = document.querySelector(".digest-partial")?.textContent;
    expect(said).toContain("500 messages the Inbox has loaded, out of 620");
    expect(said).not.toContain("Show more");
  });

  it("says there is nothing to read when there is nothing, and focuses Close", async () => {
    await mount([]);
    expect(document.querySelector(".digest-empty")?.textContent).toBe("Nothing unread to read here.");
    expect(document.activeElement?.textContent).toBe("Close digest");
  });

  it("puts focus on the first message when it opens", async () => {
    await mount(DIGEST_IDS);
    expect(document.activeElement).toBe(articles()[0]);
  });
});

describe("a message is drawn as the reading pane draws it", () => {
  it("uses a sandboxed frame for HTML and plain text for a plain-text message", async () => {
    await mount(DIGEST_IDS);
    expect(frames()).toHaveLength(2);
    const third = articles()[2]!;
    expect(third.querySelector("iframe")).toBeNull();
    expect(third.querySelector("pre.message-text")?.textContent).toBe("plain issue\nsecond line");
  });
});

describe("every message frame is isolated (security)", () => {
  it("each frame has the reader's sandbox, its own strict policy and its own document, with a hostile body among them", async () => {
    await mount(DIGEST_IDS);
    // The hostile fixture really reached a frame: this is not a check over a clean page.
    const docs = frames().map((f) => f.getAttribute("srcdoc") ?? "");
    expect(docs[0]).toContain("parent.frames[1].document");
    expect(docs[0]).toContain("top.location");
    expect(frameProblems(document)).toEqual([]);
    for (const f of frames()) {
      const tokens = (f.getAttribute("sandbox") ?? "").split(/\s+/);
      expect(tokens).toContain("allow-scripts"); // only the height reporter's, which the policy pins by hash
      expect(tokens).not.toContain("allow-same-origin");
      expect(tokens).not.toContain("allow-top-navigation");
      expect(tokens).not.toContain("allow-forms");
    }
  });

  it("the checker reports an unsandboxed frame (it can fail)", async () => {
    await mount(DIGEST_IDS);
    frames()[1]!.removeAttribute("sandbox");
    frames()[0]!.setAttribute("sandbox", "allow-scripts allow-same-origin");
    const bad = frameProblems(document);
    expect(bad).toContain("frame 2 has no sandbox attribute");
    expect(bad).toContain("frame 1 sandbox allows allow-same-origin");
  });
});

describe("remote content is decided per message", () => {
  // A leading space: the parked attribute `data-mailroom-remote-src="…"` ends in the same text.
  const srcOf = (img: string): string => ` src="${img}"`;

  it("allowing one message's images loads those and no other message's", async () => {
    await mount(DIGEST_IDS);
    // Control: before any click neither frame loads its image.
    expect(frames().map((f) => f.getAttribute("srcdoc")!.includes(srcOf(IMG_A)) || f.getAttribute("srcdoc")!.includes(srcOf(IMG_B)))).toEqual([false, false]);
    expect(buttons("Show remote content")).toHaveLength(2);

    await act(async () => {
      buttons("Show remote content")[0]!.click();
    });
    const [first, second] = frames().map((f) => f.getAttribute("srcdoc")!);
    expect(first).toContain(srcOf(IMG_A));
    expect(first).toContain("img-src data: https:");
    expect(second).not.toContain(srcOf(IMG_B));
    expect(second).not.toContain("img-src data: https:");
    // The second message still asks; the first no longer does.
    expect(buttons("Show remote content")).toHaveLength(1);
    expect(articles()[1]!.textContent).toContain("Show remote content");
    expect(frameProblems(document)).toEqual([]);
  });
});

describe("loading: a page at a time, and a message when it is near", () => {
  it("draws one page, then Show more with the number left, and no button once all are drawn", async () => {
    const ids = seedMany(DIGEST_PAGE * 2 + 5);
    await mount(ids);
    expect(articles()).toHaveLength(DIGEST_PAGE);
    expect(buttons(`Show more (${ids.length - DIGEST_PAGE} left)`)).toHaveLength(1);
    await act(async () => buttons(`Show more (${ids.length - DIGEST_PAGE} left)`)[0]!.click());
    expect(articles()).toHaveLength(DIGEST_PAGE * 2);
    await act(async () => buttons("Show more (5 left)")[0]!.click());
    expect(articles()).toHaveLength(ids.length);
    expect(document.querySelector(".digest-more")).toBeNull();
  });

  it("fetches a body only for a message that is near the screen or current", async () => {
    const observers: Array<{ el: Element; fire: () => void }> = [];
    class FakeIO {
      private cb: IntersectionObserverCallback;
      constructor(cb: IntersectionObserverCallback) {
        this.cb = cb;
      }
      observe(el: Element): void {
        observers.push({ el, fire: () => this.cb([{ isIntersecting: true, target: el } as IntersectionObserverEntry], this as never) });
      }
      disconnect(): void {}
      unobserve(): void {}
    }
    vi.stubGlobal("IntersectionObserver", FakeIO);
    const ids = seedMany(4);
    await mount(ids);
    // Only the first message (current, focused on open) was asked for.
    expect(sync.loadEmails.mock.calls.map((c) => (c as unknown[])[0])).toEqual([["N1"]]);
    const third = articles()[2]!;
    await act(async () => observers.find((o) => o.el === third)!.fire());
    expect(sync.loadEmails.mock.calls.map((c) => (c as unknown[])[0])).toEqual([["N1"], ["N3"]]);
  });

  // The digest scrolls inside its own box, and a root margin does not reach past
  // a nested scroll container: watched against the page, the 600px did nothing.
  it("watches each message against the digest's own scroll box, so the margin loads ahead", async () => {
    const seen: Array<IntersectionObserverInit | undefined> = [];
    class FakeIO {
      constructor(_cb: IntersectionObserverCallback, init?: IntersectionObserverInit) {
        seen.push(init);
      }
      observe(): void {}
      disconnect(): void {}
      unobserve(): void {}
    }
    vi.stubGlobal("IntersectionObserver", FakeIO);
    await mount(seedMany(3));
    const scroller = document.querySelector(".digest-body");
    expect(scroller).not.toBeNull();
    expect(seen).toHaveLength(3);
    for (const init of seen) {
      expect(init?.root).toBe(scroller);
      expect(init?.rootMargin).toBe("600px 0px");
    }
  });

  it("watches a message whose data arrives after the digest opened", async () => {
    const watched: Element[] = [];
    class FakeIO {
      observe(el: Element): void {
        watched.push(el);
      }
      disconnect(): void {}
      unobserve(): void {}
    }
    vi.stubGlobal("IntersectionObserver", FakeIO);
    // One more than any test here seeds: the store outlives a test.
    const late = DIGEST_PAGE * 2 + 6;
    await mount(["D1", `N${late}`]);
    expect(articles()).toHaveLength(1);
    expect(watched).toEqual([articles()[0]]);
    await act(async () => {
      seedMany(late);
    });
    expect(articles()).toHaveLength(2);
    expect(watched).toContain(articles()[1]);
  });
});

describe("when a message counts as read: when the reader says so", () => {
  it("Mark as read calls the app's set-seen action for that message only", async () => {
    await mount(DIGEST_IDS);
    await act(async () => buttons("Mark as read")[1]!.click());
    expect(onSetRead).toHaveBeenCalledOnce();
    expect(onSetRead).toHaveBeenCalledWith("D2", true);
  });

  it("scrolling past a message does not mark it read (negative control)", async () => {
    const fire: Array<() => void> = [];
    class FakeIO {
      private cb: IntersectionObserverCallback;
      constructor(cb: IntersectionObserverCallback) {
        this.cb = cb;
      }
      observe(el: Element): void {
        fire.push(() => this.cb([{ isIntersecting: true, target: el } as IntersectionObserverEntry], this as never));
      }
      disconnect(): void {}
      unobserve(): void {}
    }
    vi.stubGlobal("IntersectionObserver", FakeIO);
    await mount(DIGEST_IDS);
    await act(async () => fire.forEach((f) => f()));
    await act(async () => {
      document.querySelector(".digest-body")?.dispatchEvent(new Event("scroll", { bubbles: true }));
    });
    expect(onSetRead).not.toHaveBeenCalled();
  });

  it("a message marked read shows it, and offers Mark as unread", async () => {
    await mount(DIGEST_IDS);
    expect(articles()[0]!.querySelector(".digest-state")?.textContent).toBe("Unread");
    await act(async () => markSeen("D1"));
    expect(articles()[0]!.querySelector(".digest-state")?.textContent).toBe("Read");
    expect(articles()[0]!.querySelector(".digest-actions button")?.textContent).toBe("Mark as unread");
    expect(document.querySelector(".digest-progress")?.textContent).toBe("1 of 3 read");
  });
});

describe("the keyboard", () => {
  const currentTitle = (): string | null => document.querySelector("[data-current=true] h3")?.textContent ?? null;

  it("j and k move between messages and stop at the ends", async () => {
    await mount(DIGEST_IDS);
    expect(currentTitle()).toBe("Issue D1");
    await press("k");
    expect(currentTitle()).toBe("Issue D1");
    await press("j");
    expect(currentTitle()).toBe("Issue D2");
    expect(document.activeElement).toBe(articles()[1]);
    await press("j");
    await press("j");
    expect(currentTitle()).toBe("Issue D3");
    await press("k");
    expect(currentTitle()).toBe("Issue D2");
  });

  it("e archives the current message, Shift+I and Shift+U mark it read and unread", async () => {
    await mount(DIGEST_IDS);
    await press("j");
    await press("e");
    expect(onArchive).toHaveBeenCalledWith(["D2"]);
    await press("I", { shiftKey: true });
    expect(onSetRead).toHaveBeenLastCalledWith("D2", true);
    await press("U", { shiftKey: true });
    expect(onSetRead).toHaveBeenLastCalledWith("D2", false);
  });

  it("Shift+E archives exactly the messages marked read, and nothing when none is", async () => {
    await mount(DIGEST_IDS);
    await press("E", { shiftKey: true });
    expect(onArchive).not.toHaveBeenCalled();
    expect(buttons("Archive all read")[0]!.disabled).toBe(true);
    await act(async () => {
      markSeen("D3");
      markSeen("D1");
    });
    expect(buttons("Archive all read")[0]!.disabled).toBe(false);
    await press("E", { shiftKey: true });
    expect(onArchive).toHaveBeenCalledOnce();
    expect(onArchive).toHaveBeenCalledWith(["D1", "D3"]);
  });

  it("keys do nothing while typing in a field, or with a modifier", async () => {
    await mount(DIGEST_IDS);
    const input = document.createElement("input");
    document.body.appendChild(input);
    await act(async () => {
      input.dispatchEvent(new KeyboardEvent("keydown", { key: "e", bubbles: true }));
    });
    await press("e", { ctrlKey: true });
    expect(onArchive).not.toHaveBeenCalled();
    input.remove();
  });

  it("Escape inside the digest closes it", async () => {
    await mount(DIGEST_IDS);
    await act(async () => {
      articles()[0]!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    expect(onClose).toHaveBeenCalledOnce();
  });

  it("Close digest closes it, and the last control in the digest is Back to Inbox, which closes it too", async () => {
    await mount(DIGEST_IDS);
    await act(async () => buttons("Close digest")[0]!.click());
    expect(onClose).toHaveBeenCalledOnce();
    // After the last message's frame there is still a tab stop inside the dialog,
    // so the focus trap wraps instead of letting Tab leave from within a frame.
    const stops = [...document.querySelectorAll<HTMLElement>('.digest button:not([disabled]), .digest [href]')];
    expect(stops[stops.length - 1]?.textContent).toBe("Back to Inbox");
    await act(async () => stops[stops.length - 1]!.click());
    expect(onClose).toHaveBeenCalledTimes(2);
  });
});
