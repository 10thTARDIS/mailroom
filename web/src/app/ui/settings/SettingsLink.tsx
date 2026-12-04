// SPDX-License-Identifier: AGPL-3.0-only

// A LINK INSIDE SETTINGS (web/STYLE.md, "Link or button"): navigation is a link, an
// action is a button. This is a real `<a href>`, so it can be opened in a new tab,
// copied, and read by a screen reader as going somewhere; a plain click navigates in
// place and carries the account scope along (ui/settings/nav.ts says why).

import type { ReactNode } from "react";
import type { JSX } from "react";

import { navigate, useRoute } from "../../routing";
import type { Route } from "../../../core/routes";
import { formatRoute, withAcct } from "../../../core/routes";

export function SettingsLink({
  to,
  children,
  className,
}: {
  to: Route;
  children: ReactNode;
  className?: string;
}): JSX.Element {
  const acct = useRoute().acct ?? null;
  const target = to.acct ? to : withAcct(to, acct);
  return (
    <a
      href={formatRoute(target)}
      className={className ? `link ${className}` : "link"}
      onClick={(ev) => {
        if (ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
        ev.preventDefault();
        navigate(target);
      }}
    >
      {children}
    </a>
  );
}
