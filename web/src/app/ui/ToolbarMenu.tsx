// SPDX-License-Identifier: AGPL-3.0-only

// THE TOOLBARS' MENUS (#162/#151): the composer's "Text style" and "More", the desk selection bar's "More". One component for
// both, so the keyboard model is learned once.
//
// A real `role="menu"`: ArrowUp/Down, Home/End, Escape and click-outside, the same as
// the reading pane's More menu (pane/PaneToolbar.tsx). Toggles are
// `menuitemcheckbox` with `aria-checked`, choices among alternatives (a font, a size)
// are `menuitemradio`; `aria-pressed` is not a menu item's attribute. Escape is
// stopped here for the reason the pane's menu gives: the composer's own Escape
// would otherwise also act on the message.
//
// The menu is a `.pane-menu`, so ui/popoverFit.ts keeps it on the screen on a phone.

import { useEffect, useRef } from "react";
import type { JSX } from "react";

export type MenuEntry =
  | {
      kind: "item";
      id: string;
      label: string;
      role: "menuitem" | "menuitemcheckbox" | "menuitemradio";
      checked?: boolean;
      /** Not available now. aria-disabled, so it stays reachable by arrow key. */
      disabled?: boolean;
      /** The group a radio belongs to, and its value, for tests and styling. */
      group?: string;
      value?: string;
      title?: string;
      run: () => void;
    }
  | { kind: "heading"; id: string; label: string }
  | { kind: "separator"; id: string };

export function ToolbarMenu({
  label,
  entries,
  onClose,
}: {
  label: string;
  entries: MenuEntry[];
  /** `returnFocus`: false when the menu closed because an action ran (the action
   * puts focus back in the editor); true for Escape and click-outside. */
  onClose: (returnFocus: boolean) => void;
}): JSX.Element {
  const ref = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    // The first item, so the menu works from the keyboard the instant it opens.
    ref.current?.querySelector<HTMLElement>('[role^="menuitem"]')?.focus();
  }, []);

  useEffect(() => {
    const onPointerDown = (ev: PointerEvent): void => {
      const target = ev.target as Node;
      if (ref.current?.contains(target)) return;
      // A press on the button that opened the menu is that button's own toggle.
      if ((target as Element).closest?.("[data-menu-owner]")) return;
      onClose(false);
    };
    document.addEventListener("pointerdown", onPointerDown);
    return () => document.removeEventListener("pointerdown", onPointerDown);
  }, [onClose]);

  const move = (delta: number | "first" | "last"): void => {
    const all = [...(ref.current?.querySelectorAll<HTMLElement>('[role^="menuitem"]') ?? [])];
    if (all.length === 0) return;
    const here = all.indexOf(document.activeElement as HTMLElement);
    const next =
      delta === "first"
        ? 0
        : delta === "last"
          ? all.length - 1
          : (here + delta + all.length) % all.length;
    all[next]?.focus();
  };

  return (
    <div
      ref={ref}
      className="pane-menu editor-menu"
      role="menu"
      aria-label={label}
      onKeyDown={(ev) => {
        switch (ev.key) {
          case "ArrowDown":
            ev.preventDefault();
            ev.stopPropagation();
            move(1);
            return;
          case "ArrowUp":
            ev.preventDefault();
            ev.stopPropagation();
            move(-1);
            return;
          case "Home":
            ev.preventDefault();
            ev.stopPropagation();
            move("first");
            return;
          case "End":
            ev.preventDefault();
            ev.stopPropagation();
            move("last");
            return;
          case "Escape":
            ev.preventDefault();
            ev.stopPropagation();
            onClose(true);
            return;
          case "Tab":
            // Tab leaves the menu rather than walking its items (they are all
            // tabindex -1); the toolbar's roving stop is the way back.
            onClose(true);
            return;
          default:
        }
      }}
    >
      {entries.map((e) => {
        if (e.kind === "separator") return <div key={e.id} role="separator" className="editor-menu-sep" />;
        if (e.kind === "heading") {
          return (
            <div key={e.id} role="presentation" className="editor-menu-heading">
              {e.label}
            </div>
          );
        }
        return (
          <button
            key={e.id}
            type="button"
            role={e.role}
            tabIndex={-1}
            className="pane-menu-item editor-menu-item"
            aria-label={e.label}
            title={e.title}
            data-item={e.id}
            data-group={e.group}
            data-value={e.value}
            {...(e.role === "menuitem" ? {} : { "aria-checked": e.checked === true })}
            aria-disabled={e.disabled ? true : undefined}
            // A mouse press must not take focus from the editor: it would drop
            // the selection the action is about.
            onMouseDown={(ev) => ev.preventDefault()}
            onClick={() => {
              if (e.disabled) return;
              onClose(false);
              e.run();
            }}
          >
            {/* The tick column is always there, so plain items and toggles line up. */}
            <span className="editor-menu-mark" aria-hidden="true">
              {e.role !== "menuitem" && e.checked ? "✓" : ""}
            </span>
            {e.label}
          </button>
        );
      })}
    </div>
  );
}
