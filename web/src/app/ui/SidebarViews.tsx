// SPDX-License-Identifier: AGPL-3.0-only

// The sidebar's "Views" group: Unread, In-tray and Snoozed. They were reachable only
// from the command palette and `g` keys; this puts a door to each where people look,
// folded by default so the rail stays as short as it was. The group's open/closed
// state is remembered per device (prefs.ts loadViewsOpen). Each entry is an
// existing route or search — nothing here is a new view.

import { useState } from "react";
import type { JSX } from "react";

import type { Route } from "../../core/routes";
import { viewRoute } from "../../core/routes";
import { viewKey, withAccount } from "@mailroom/client-core/sync";
import type { View } from "@mailroom/client-core/sync";
import type { Id } from "@mailroom/client-core/jmap";
import { loadViewsOpen, saveViewsOpen } from "../prefs";
import { t } from "../i18n";

interface Props {
  /** The view the list is on, for `aria-current`. */
  active: string | null;
  /** The rail's account scope — the same one every other list entry carries. */
  scope: Id | null;
  onNavigate: (route: Route) => void;
  /** Whether the In-tray page is where the user is. */
  onTray: boolean;
}

export function SidebarViews({ active, scope, onNavigate, onTray }: Props): JSX.Element {
  const [open, setOpen] = useState<boolean>(() => loadViewsOpen());
  const toggle = (): void => {
    setOpen((v) => {
      saveViewsOpen(!v);
      return !v;
    });
  };
  const toView = (v: View): Route => viewRoute(withAccount(v, scope));
  const entries: { key: string; label: string; to: Route; current: boolean }[] = [
    {
      key: "unread",
      label: t("nav.unread"),
      to: toView({ kind: "unread" }),
      current: active === viewKey({ kind: "unread" }),
    },
    // The in-tray is its own page (`#/tray`), not a list view.
    { key: "tray", label: t("rail.tray"), to: { page: "tray" }, current: onTray },
    {
      key: "snoozed",
      label: t("nav.snoozed"),
      to: toView({ kind: "snoozed" }),
      current: active === viewKey({ kind: "snoozed" }),
    },
  ];
  return (
    <>
      <button
        type="button"
        className="nav-heading nav-disclosure"
        aria-expanded={open}
        aria-controls="sidebar-views"
        onClick={toggle}
      >
        <span className="nav-item-icon" aria-hidden="true">
          {open ? "▾" : "▸"}
        </span>
        {t("nav.views")}
      </button>
      {open ? (
        <ul className="nav-list" id="sidebar-views">
          {entries.map((e) => (
            <li key={e.key}>
              <button
                type="button"
                className="nav-item"
                aria-current={e.current ? "page" : undefined}
                onClick={() => onNavigate(e.to)}
              >
                <span className="nav-item-label">{e.label}</span>
              </button>
            </li>
          ))}
        </ul>
      ) : null}
    </>
  );
}
