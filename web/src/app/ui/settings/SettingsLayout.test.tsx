// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE SETTINGS PAGE'S FRAME (v1.105 beta 3, #30): a nav of grouped sections with
// aria-current on the open one, an h2 per section, focus on the heading when a
// section opens, and — at phone width — the section list as the first screen, a
// section opening with a back control, and back returning to the list.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import type { ReactNode } from "react";

import type { SettingsRowId } from "../../../core/routes";
import { SettingsLayout } from "./SettingsLayout";
import { SETTINGS_SECTION_DEFS, sectionById } from "./sections";
import type { SettingsSectionDef } from "./sections";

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

interface Props {
  phone: boolean;
  routeSection: SettingsRowId | null;
  shown: SettingsSectionDef | null;
  matched: readonly SettingsSectionDef[];
  query: string;
  setQuery: (q: string) => void;
  onOpen: (id: SettingsRowId) => void;
  onBack: () => void;
  onClose: () => void;
  body: ReactNode;
}
function render(p: Partial<Props> = {}): Props {
  const props: Props = {
    phone: false,
    routeSection: "keys",
    shown: sectionById("keys"),
    matched: SETTINGS_SECTION_DEFS,
    query: "",
    setQuery: vi.fn(),
    onOpen: vi.fn(),
    onBack: vi.fn(),
    onClose: vi.fn(),
    body: <p id="the-body">the open section</p>,
    ...p,
  };
  flushSync(() =>
    root.render(
      <SettingsLayout
        phone={props.phone}
        routeSection={props.routeSection}
        shown={props.shown}
        matched={props.matched}
        acct={null}
        query={props.query}
        setQuery={props.setQuery}
        onOpen={props.onOpen}
        onBack={props.onBack}
        onClose={props.onClose}
      >
        {props.body}
      </SettingsLayout>,
    ),
  );
  return props;
}
const q = <T extends Element = HTMLElement>(sel: string): T | null => host.querySelector<T>(sel);
const click = (el: Element | null): void => {
  flushSync(() => el?.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 })));
};

describe("the page on a desktop", () => {
  it("is a nav of five groups, the open section marked with aria-current, one h2 and one h1", () => {
    render();
    const nav = q("nav");
    expect(nav?.getAttribute("aria-label")).toBe("Settings sections");
    expect([...host.querySelectorAll(".settings-nav-group-name")].map((n) => n.textContent)).toEqual([
      "Sorting",
      "Accounts",
      "Privacy and security",
      "Data",
      "This device",
    ]);
    const current = [...host.querySelectorAll('a[aria-current="page"]')];
    expect(current.map((a) => a.textContent)).toEqual(["Keys"]);
    expect(host.querySelectorAll("h1")).toHaveLength(1);
    const h2 = host.querySelectorAll("h2");
    expect(h2).toHaveLength(1);
    expect(h2[0]?.textContent).toBe("Keys");
    expect(q("#the-body")).not.toBeNull();
  });

  it("links are real hrefs and a plain click opens the section instead of following them", () => {
    const p = render();
    const link = q<HTMLAnchorElement>("#settings-nav-areas");
    expect(link?.getAttribute("href")).toBe("#/settings/areas");
    click(link);
    expect(p.onOpen).toHaveBeenCalledWith("areas");
  });

  it("the search field narrows the nav to the sections that match and says so when none do", () => {
    render({ matched: [sectionById("keys") as SettingsSectionDef], query: "pgp" });
    expect([...host.querySelectorAll(".settings-nav-link")].map((a) => a.textContent)).toEqual(["Keys"]);
    render({ matched: [], query: "zzz" });
    expect(q("nav")).toBeNull();
    expect(q(".empty")?.textContent).toContain("zzz");
  });

  it("moves focus to the section heading when the route's section changes", () => {
    render({ routeSection: "areas", shown: sectionById("areas") });
    expect(document.activeElement?.id).toBe("settings-section-heading");
    const link = q("#settings-nav-line") as HTMLElement;
    link.focus();
    render({ routeSection: "line", shown: sectionById("line") });
    expect(document.activeElement?.id).toBe("settings-section-heading");
    expect(document.activeElement?.textContent).toBe("The line");
  });

  it("starts on the search field when the URL names no section", () => {
    render({ routeSection: null, shown: sectionById("areas") });
    expect(document.activeElement?.closest(".settings-search")).not.toBeNull();
  });
});

describe("the page on a phone (740 px and below)", () => {
  it("shows the section list first, with no heading and no back control", () => {
    render({ phone: true, routeSection: null, shown: null });
    expect(q("nav")).not.toBeNull();
    expect(q(".settings-search input")).not.toBeNull();
    expect(q("h2")).toBeNull();
    expect(q(".settings-back")).toBeNull();
    expect(q("#the-body")).toBeNull();
  });

  it("choosing a section opens it alone, with a back control; back returns to the list", () => {
    const p = render({ phone: true, routeSection: null, shown: null });
    click(q("#settings-nav-devices"));
    expect(p.onOpen).toHaveBeenCalledWith("devices");
    render({ phone: true, routeSection: "devices", shown: sectionById("devices"), onBack: p.onBack });
    expect(q("nav")).toBeNull();
    expect(q("h2")?.textContent).toBe("Signed-in devices");
    expect(q("#the-body")).not.toBeNull();
    expect(document.activeElement?.id).toBe("settings-section-heading");
    click(q(".settings-back"));
    expect(p.onBack).toHaveBeenCalledTimes(1);
    render({ phone: true, routeSection: null, shown: null });
    expect(q("nav")).not.toBeNull();
    // Focus lands on the link for the section just left.
    expect(document.activeElement?.id).toBe("settings-nav-devices");
  });
});

describe("the way out, and a frame that hides nothing (beta 4)", () => {
  it("leads with a Back to mail button, in words, and it leaves in one click", () => {
    const p = render();
    const first = q<HTMLButtonElement>(".settings-header button");
    expect(first?.textContent).toContain("Back to mail");
    expect(first?.getAttribute("aria-label")).toBeNull();
    // First in the header, before the title: the eye reaches it first.
    const header = q(".settings-header") as HTMLElement;
    expect(header.firstElementChild).toBe(first);
    click(first);
    expect(p.onClose).toHaveBeenCalledTimes(1);
  });

  it("has no corner ✕ any more", () => {
    render();
    expect([...host.querySelectorAll("button")].some((b) => (b.textContent ?? "").trim() === "✕")).toBe(false);
  });

  it("is the same on the phone: Back to mail is on the list screen and inside a section", () => {
    render({ phone: true, routeSection: null, shown: null });
    expect(q(".settings-header button")?.textContent).toContain("Back to mail");
    render({ phone: true, routeSection: "keys", shown: sectionById("keys") });
    expect(q(".settings-header button")?.textContent).toContain("Back to mail");
  });

  it("puts the open section's panels in the grid that fills the width", () => {
    render();
    const grid = q(".settings-panels") as HTMLElement;
    expect(grid).not.toBeNull();
    expect(grid.querySelector("#the-body")).not.toBeNull();
    expect(q(".settings-main")?.contains(grid)).toBe(true);
  });

  it("folds nothing: no details, no aria-expanded toggle, no control named More, Show, Advanced or Expand", () => {
    render();
    expect(host.querySelector("details, summary, [aria-expanded]")).toBeNull();
    const named = [...host.querySelectorAll("button, a")].map((b) => (b.textContent ?? "").trim());
    expect(named.filter((n) => /more|show|advanced|expand/i.test(n))).toEqual([]);
  });

  it("does not trap Tab: the page is beside the sidebar, so Tab leaves it like any other place", () => {
    render();
    const links = host.querySelectorAll<HTMLElement>("a, button, input");
    const last = links[links.length - 1] as HTMLElement;
    last.focus();
    const ev = new KeyboardEvent("keydown", { key: "Tab", bubbles: true, cancelable: true });
    last.dispatchEvent(ev);
    expect(ev.defaultPrevented).toBe(false);
  });
});
