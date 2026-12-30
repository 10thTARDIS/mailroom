// SPDX-License-Identifier: AGPL-3.0-only

// A BUNDLE'S ROWS ON THE INBOX (ADR-065 section 1).
//
// An area shown as a bundle has one row per member (a sender or a list) in place
// of one row per message: who it is, how many are unread, the newest subject and
// when. Each member then has a second row with its three actions, every one a
// visible, labeled button: Mark all read, Archive all, Unsubscribe. Nothing hides
// behind a menu.
//
// TWO ROWS, NOT ONE. The virtualised list needs every item exactly one row tall
// (ui/desk/flatten.ts), and three labeled buttons do not fit beside a name and a
// subject at 360px. A kind that needs more room becomes two items.
//
// THE ACTION LABELS ARE THE ACCESSIBLE NAMES. Three rows of "Archive all" are
// three buttons a reader cannot tell apart, so each points `aria-describedby` at
// its member's name instead of changing its own name: the name stays equal to the
// visible label, and the description says whose it is.

import { useState } from "react";
import type { JSX } from "react";

import type { BundleGroup } from "@mailroom/client-core/mail";

import { formatDate } from "../../format";
import { t, tCount } from "../../i18n";
import type { BundlePartial } from "./flatten";
import { rowTime } from "./format";

/** The DOM id of a member's name, which its actions are described by. */
function nameId(group: BundleGroup): string {
  return `bundle-member-${group.id.replace(/[^A-Za-z0-9_-]+/g, "-")}`;
}

/** The member's row: a button that shows or hides that member's messages. */
export function BundleMemberRow({
  group,
  expanded,
  now,
  onToggle,
}: {
  group: BundleGroup;
  expanded: boolean;
  now: number;
  onToggle: () => void;
}): JSX.Element {
  const unread = group.unreadIds.length;
  return (
    <button
      type="button"
      className="bundle-member"
      aria-expanded={expanded}
      onClick={onToggle}
    >
      <span className="bundle-member-name" id={nameId(group)}>
        {group.name}
      </span>
      <span className="bundle-member-unread">
        {unread > 0 ? tCount("bundle.unread", unread) : t("bundle.allRead")}
      </span>
      <span className="bundle-member-subject">{group.newestSubject || t("list.noSubject")}</span>
      <span className="bundle-member-time">{rowTime(group.newestAt, now)}</span>
    </button>
  );
}

/** The member's three actions. Unsubscribe is the existing affordance: it opens
 * a dialog that explains and asks, and never acts on its own. */
export function BundleMemberActions({
  group,
  onMarkRead,
  onArchive,
  onUnsubscribe,
  onDigest,
}: {
  group: BundleGroup;
  onMarkRead: () => void;
  onArchive: () => void;
  onUnsubscribe: () => void;
  onDigest: () => void;
}): JSX.Element {
  const by = nameId(group);
  return (
    <div className="bundle-actions">
      <button
        type="button"
        className="button"
        aria-describedby={by}
        disabled={group.unreadIds.length === 0}
        onClick={onMarkRead}
      >
        {t("bundle.markAllRead")}
      </button>
      <button type="button" className="button" aria-describedby={by} onClick={onArchive}>
        {t("bundle.archiveAll")}
      </button>
      <button type="button" className="button" aria-describedby={by} onClick={onUnsubscribe}>
        {t("unsubscribe.open")}
      </button>
      <button
        type="button"
        className="button"
        aria-describedby={by}
        disabled={group.unreadIds.length === 0}
        onClick={onDigest}
      >
        {t("digest.open")}
      </button>
    </div>
  );
}

/** The bundle's own row: its name and how many messages are unread, with the one
 * button that reads all of them as a digest. The sentence describes the button
 * (as each member's name describes its actions), so the button's name stays its
 * visible label. */
export function BundleHeadRow({
  sectionKey,
  name,
  unread,
  onDigest,
}: {
  sectionKey: string;
  name: string;
  unread: number;
  onDigest: () => void;
}): JSX.Element {
  const id = `bundle-head-${sectionKey.replace(/[^A-Za-z0-9_-]+/g, "-")}`;
  return (
    <div className="bundle-head">
      <span className="bundle-head-name" id={id}>
        {t("digest.bundleRow", {
          name,
          unread: unread > 0 ? tCount("bundle.unread", unread) : t("bundle.allRead"),
        })}
      </span>
      <button type="button" className="button" aria-describedby={id} disabled={unread === 0} onClick={onDigest}>
        {t("digest.open")}
      </button>
    </div>
  );
}

/** What waits for the bundle's time (ADR-083), and the button that doesn't wait. */
export function BundleHeldRow({
  sectionKey,
  name,
  held,
  until,
  onShow,
}: {
  sectionKey: string;
  name: string;
  held: number;
  until: string | null;
  onShow: () => Promise<boolean>;
}): JSX.Element {
  const [busy, setBusy] = useState(false);
  const id = `bundle-held-${sectionKey.replace(/[^A-Za-z0-9_-]+/g, "-")}`;
  const at = until === null ? null : new Date(until);
  return (
    <div className="bundle-head bundle-held">
      <span className="bundle-held-text" id={id}>
        {/* On screen the tab or the heading above says which bundle. */}
        <span className="visually-hidden">{name}: </span>
        {at === null
          ? tCount("bundle.held", held)
          : tCount("bundle.heldUntil", held, {
              when: formatDate(at, { weekday: "long", hour: "numeric", minute: "2-digit" }),
            })}
      </span>
      <button
        type="button"
        className="button"
        aria-describedby={id}
        disabled={busy}
        onClick={() => {
          setBusy(true);
          void onShow().finally(() => setBusy(false));
        }}
      >
        {t("bundle.showNow")}
      </button>
    </div>
  );
}

/** Said once when a bundle's pages are not all loaded: the rows count what is
 * loaded, and the actions act on the same. */
export function BundlePartialNote({ loaded, total, atLimit }: BundlePartial): JSX.Element {
  return (
    <p className="bundle-partial">
      {t(atLimit ? "bundle.partialAtLimit" : "bundle.partial", { loaded, total })}
    </p>
  );
}
