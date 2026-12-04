// SPDX-License-Identifier: AGPL-3.0-only

// SETTINGS IS A PLACE BESIDE THE SIDEBAR, NOT A CARD OVER IT (v1.105 beta 4).
//
// The shell cannot be mounted here (it needs a session, a store and a dozen
// providers), and what went wrong in beta 2 and 3 was wiring, not logic: the page was
// handed to Shell's `overlays`, which draws over the whole window, so the sidebar
// disappeared and the way out was a corner ✕. These assertions read the wiring and the
// stylesheet, so putting the page back in `overlays`, or back to `position: fixed`,
// fails a test instead of costing another round with the operator. The browser lane
// (scripts/a11y-check.cjs, settingsIntegratedSurfaces) proves the same thing in the DOM.

import { describe, expect, it } from "vitest";

import appSource from "../App.tsx?raw";
import shellSource from "../Shell.tsx?raw";
import routeSource from "../routes/SettingsRoute.tsx?raw";
import css from "../../settings.css?raw";

const code = (src: string): string => src.replace(/\/\*[\s\S]*?\*\//g, "").replace(/^[^\n]*\/\/.*$/gm, "");

describe("Settings is rendered in the content area, beside the sidebar", () => {
  it("App renders the page as the Shell's child and only the keyboard sheet as an overlay", () => {
    const app = code(appSource);
    expect(app).toMatch(/overlays=\{<SettingsSheets \/>\}/);
    expect(app).not.toMatch(/overlays=\{<SettingsRoute/);
    // ... in the same chain that picks the other places for the main area.
    expect(app).toMatch(/settings \? \(\s*<SettingsRoute \/>/);
  });

  it("the page is a <main id=messages> inside .content, which is what the sidebar sits beside", () => {
    expect(code(routeSource)).toMatch(/<main className="content settings-content" id="messages"/);
  });

  it("the stylesheet does not cover the window with it", () => {
    const rule = /\.settings-page\s*\{([^}]*)\}/.exec(css)?.[1] ?? "";
    expect(rule).not.toBe("");
    expect(rule).not.toMatch(/position:\s*fixed/);
    expect(rule).not.toMatch(/inset:\s*0/);
  });

  it("the shell hands Escape the layout, and the phone bar marks no place on Settings", () => {
    const shell = code(shellSource);
    expect(shell).toMatch(/escapeNow\(route, listRoute, \{ phone: settingsPhone \}\)/);
    expect(shell).toMatch(/route=\{route\.page === "settings" \? route : listRoute\}/);
  });
});
