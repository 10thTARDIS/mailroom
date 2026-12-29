// SPDX-License-Identifier: AGPL-3.0-only

// THE READING PANE'S ACTION ROW (#375 increment 5; Reply all added by #646; made a
// fixed set by #162).
//
//   ← · Archive · In-tray · Snooze · [Reply] · Reply all · Important · Not important · More ▾
//
// A FIXED SET, IN A FIXED ORDER, AT EVERY WIDTH. Archive, In-tray, Snooze, Reply and
// Reply all are always on the bar, and come FIRST in that order (the a11y lane pins
// it); verbs added later (the importance pair, #392) follow them. When the pane is too narrow for their words the
// buttons keep their place and lose their labels: each becomes an icon whose
// accessible name and tooltip are the word (`is-icons`). They used to move into
// More as the pane narrowed (`is-squeezed`), which meant the same message showed a
// different toolbar depending on the user's split — a control you cannot find where
// you left it is worse than one that is only an icon.
//
// MORE HOLDS THE SAME ITEMS EVERY TIME: Mute, then the rest the pane passes in
// (Delete, Pin, Label, Create rule, Print, and Dismiss for a message the
// classifier still has a question about). The PHONE's docked row (`compact`) is
// no exception: it carries the same five actions, always as icons, because five
// labeled buttons and More do not fit a phone (#798 measured 416 px). Reply all
// used to move to the top of More there; a small window is a phone to this code,
// so a desktop user lost Reply all from the bar just by narrowing the window.
//
// NO KEY LEGENDS ANYWHERE. The Keys sheet is the one place keys are listed.
//
// ONE PRIMARY BUTTON, AND IT IS REPLY.

import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { JSX } from "react";

import { t } from "../../i18n";
import { nextCompact } from "../overflow";
import type { CompactState } from "../overflow";
import { ToolbarIcon } from "./toolbarIcons";

/** One entry of the More menu. `key` is React's, and the identity a test would
 * name it by. */
export interface PaneMenuItem {
  key: string;
  label: string;
  onSelect: () => void;
  /** Rendered as aria-pressed for the toggles (pin, important), so a screen
   * reader hears the state rather than inferring it from a changing word. */
  pressed?: boolean;
}

export interface PaneToolbarProps {
  /** In-tray: the `$flagged` keyword (#444). "Remove from tray" when it is
   * already there — the button says what it will DO, not what is true. */
  inTray: boolean;
  muted: boolean;
  snoozed: boolean;
  /**
   * The phone's form (#375 increment 7): the row docks to the bottom at the
   * thumb and carries FOUR buttons — Archive · In-tray · Snooze · Reply — with
   * Reply all (#646, moved by #798) at the top of More, ahead of Mute. The same
   * four at every phone width.
   *
   * MOVED, NOT HIDDEN. A `display: none` button is still a control the user
   * cannot reach and a menu that is missing an entry it should have; making it
   * the first item of More is the same verb one tap further away, which is what
   * "the rest under More ▾" means. Which is also why this is a prop and not a
   * media query in the stylesheet: it changes what the menu CONTAINS.
   */
  compact?: boolean;
  onBack: () => void;
  onArchive: () => void;
  /**
   * Set ONLY for a message in Junk (#528, spec §6): the row's first verb becomes
   * "Not junk", in the slot Archive has for every other message.
   *
   * REPLACED, NOT ADDED. Archiving spam is not a rescue — it files the message
   * somewhere nobody looks and sends the provider no ham signal — so offering it
   * beside the one action §6 makes mandatory would be offering the wrong one
   * first. It is the same trade the message list's selection toolbar makes for
   * Trash, where Restore takes Archive's place. Delete is still under More.
   */
  onNotJunk?: (() => void) | undefined;
  /**
   * "Mark as junk" (#310): set for every message NOT already in Junk, beside
   * Archive. It is the reverse of Not junk and the two are never offered
   * together — a message in Junk gets Not junk, any other message gets this. An
   * ordinary move; it never sets the provider's spam keyword.
   */
  onMarkJunk?: (() => void) | undefined;
  onTray: () => void;
  onSnooze: () => void;
  onMute: () => void;
  onReply: () => void;
  /** Reply all (#646), beside Reply — see client-core recipients.ts for who it
   * addresses and why that differs from Reply. */
  onReplyAll: () => void;
  /** Whether the message is above the line now (#392): the matching verb is
   * shown pressed. */
  /** Which side of the line the message is on (importanceSide): null when it
   * has none, and then neither verb shows pressed. */
  important: boolean | null;
  /** Say which side of the line the message belongs on. Two verbs on the row,
   * "Mark as important" and "Not important", each always offered. */
  onImportant: (important: boolean) => void;
  /** Everything behind More ▾, in the order it is shown. */
  menu: PaneMenuItem[];
}

/**
 * The More menu: a real `role="menu"` with arrow keys, Home/End, Escape and a
 * click-outside, rather than a div that happens to contain buttons.
 *
 * ESCAPE IS STOPPED HERE, ON PURPOSE. The shell owns one window-level keydown
 * chain (ui/Shell.tsx), and its Escape peels a ROUTE — closing the open
 * message. A menu that closed itself and let the keystroke through would peel
 * two layers for one press, which is the exact bug routing.ts's
 * `consumeEscape` exists to prevent for sheets. This menu does not navigate, so
 * it stops the event instead.
 */
function MoreMenu({ items, onClose }: { items: PaneMenuItem[]; onClose: () => void }): JSX.Element {
  const ref = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    // The first item, so the menu is usable from the keyboard the instant it
    // opens — a menu you have to Tab into is a menu the keyboard user pays for.
    const first = ref.current?.querySelector<HTMLButtonElement>("[role=menuitem]");
    first?.focus();
  }, []);

  useEffect(() => {
    const onPointerDown = (ev: PointerEvent): void => {
      if (!ref.current?.contains(ev.target as Node)) onClose();
    };
    document.addEventListener("pointerdown", onPointerDown);
    return () => document.removeEventListener("pointerdown", onPointerDown);
  }, [onClose]);

  const move = useCallback((delta: number | "first" | "last") => {
    const el = ref.current;
    if (!el) return;
    const all = [...el.querySelectorAll<HTMLButtonElement>("[role=menuitem]")];
    if (all.length === 0) return;
    const here = all.indexOf(document.activeElement as HTMLButtonElement);
    const next =
      delta === "first"
        ? 0
        : delta === "last"
          ? all.length - 1
          : (here + delta + all.length) % all.length;
    all[next]?.focus();
  }, []);

  return (
    <div
      ref={ref}
      className="pane-menu"
      role="menu"
      aria-label={t("pane.more.label")}
      onKeyDown={(ev) => {
        switch (ev.key) {
          case "ArrowDown":
            ev.preventDefault();
            move(1);
            return;
          case "ArrowUp":
            ev.preventDefault();
            move(-1);
            return;
          case "Home":
            ev.preventDefault();
            move("first");
            return;
          case "End":
            ev.preventDefault();
            move("last");
            return;
          case "Escape":
            ev.preventDefault();
            // See the note above: the shell's Escape would ALSO close the open
            // message.
            ev.stopPropagation();
            onClose();
            return;
          default:
        }
      }}
    >
      {items.map((item) => (
        <button
          key={item.key}
          type="button"
          role="menuitem"
          tabIndex={-1}
          className="pane-menu-item"
          {...(item.pressed === undefined ? {} : { "aria-pressed": item.pressed })}
          onClick={() => {
            onClose();
            item.onSelect();
          }}
        >
          {item.label}
        </button>
      ))}
    </div>
  );
}

export function PaneToolbar({
  inTray,
  muted,
  snoozed,
  compact: compactProp = false,
  onBack,
  onArchive,
  onNotJunk,
  onMarkJunk,
  onTray,
  onSnooze,
  onMute,
  onReply,
  onReplyAll,
  important,
  onImportant,
  menu,
}: PaneToolbarProps): JSX.Element {
  const [menuOpen, setMenuOpen] = useState(false);
  const moreRef = useRef<HTMLButtonElement | null>(null);

  // THE ROW FITS ITS PANE, WHATEVER THE SPLIT (#803, #162). The five actions and
  // More need about 600 px with their words; the pane gives the row whatever the
  // user's split leaves. A fixed breakpoint cannot know that width, so the row
  // measures itself: when its content is wider than the row, the labels collapse to
  // icons (nothing moves), and the labels come back once the row is at least as wide
  // as the labeled form was measured to need (ui/overflow.ts nextCompact).
  const rowRef = useRef<HTMLDivElement | null>(null);
  const [icons, setIcons] = useState(false);
  const measured = useRef<CompactState>({ compact: false, fullNeeds: 0 });
  useLayoutEffect(() => {
    const row = rowRef.current;
    if (!row) return;
    const check = (): void => {
      const next = nextCompact(
        { compact: measured.current.compact, fullNeeds: measured.current.fullNeeds },
        row.clientWidth,
        row.scrollWidth,
      );
      measured.current = next;
      setIcons(next.compact);
    };
    check();
    if (typeof ResizeObserver !== "function") return;
    const ro = new ResizeObserver(check);
    ro.observe(row);
    return () => ro.disconnect();
  }, [icons, compactProp]);
  const compact = compactProp;
  // The phone's row is always icons (see the header); elsewhere, measurement decides.
  const iconsShown = compact || icons;

  const close = useCallback(() => {
    setMenuOpen(false);
    // Focus goes back where it came from: a menu that closes into nowhere
    // leaves a keyboard user at the top of the document.
    moreRef.current?.focus();
  }, []);

  // MORE'S CONTENTS DO NOT DEPEND ON WIDTH OR DEVICE. Mute leads.
  const muteItem: PaneMenuItem = {
    key: "mute",
    label: muted ? t("action.unmute") : t("action.mute"),
    onSelect: onMute,
    pressed: muted,
  };
  // Mark as junk (#310) is in More, after Mute, at every width: the phone's
  // docked row holds the fixed five, the importance pair and More, and one more
  // icon truncates More (the a11y lane's phone-width check). It stays visible on
  // the selection bars, in the command palette, and on Shift+J.
  const junkItem: PaneMenuItem[] = onMarkJunk ? [{ key: "markJunk", label: t("action.markJunk"), onSelect: onMarkJunk }] : [];
  const items: PaneMenuItem[] = [muteItem, ...junkItem, ...menu];

  /** One action: its word, or only its icon (with the word as name and tooltip). */
  const action = (opts: {
    label: string;
    icon: "archive" | "tray" | "snooze" | "reply" | "replyAll" | "notJunk" | "important" | "notImportant" | "markJunk";
    onClick: () => void;
    className?: string;
    pressed?: boolean;
  }): JSX.Element => (
    <button
      type="button"
      className={`button${opts.className ? ` ${opts.className}` : ""}${iconsShown ? " is-icon" : ""}`}
      {...(opts.pressed === undefined ? {} : { "aria-pressed": opts.pressed })}
      {...(iconsShown ? { "aria-label": opts.label, title: opts.label } : {})}
      onClick={opts.onClick}
    >
      {iconsShown ? <ToolbarIcon name={opts.icon} /> : opts.label}
    </button>
  );

  return (
    <div ref={rowRef} className={iconsShown ? "thread-toolbar is-icons" : "thread-toolbar"} role="toolbar" aria-label={t("pane.toolbar")}>
      {/* Hidden on the phone by the stylesheet, where the pane's TOP LINE
          carries the back affordance ("← Inbox · 3 of 6") and this row has
          docked to the other end of the screen. Two backs, one at each end,
          would be the same action twice. */}
      <button type="button" className="icon-button pane-back" aria-label={t("action.back")} onClick={onBack}>
        ←
      </button>
      {onNotJunk
        ? action({ label: t("action.notJunk"), icon: "notJunk", onClick: onNotJunk })
        : action({ label: t("action.archive"), icon: "archive", onClick: onArchive })}
      {action({
        label: inTray ? t("tray.remove") : t("desk.selection.tray"),
        icon: "tray",
        onClick: onTray,
        pressed: inTray,
      })}
      {action({
        label: t("action.snooze"),
        icon: "snooze",
        onClick: onSnooze,
        className: snoozed ? "is-on" : "",
        pressed: snoozed,
      })}
      {action({ label: t("action.reply"), icon: "reply", onClick: onReply, className: "button-primary" })}
      {action({ label: t("action.replyAll"), icon: "replyAll", onClick: onReplyAll })}
      {action({
        label: t("priority.markImportant"),
        icon: "important",
        onClick: () => onImportant(true),
        pressed: important === true,
      })}
      {action({
        label: t("priority.markNotImportant"),
        icon: "notImportant",
        onClick: () => onImportant(false),
        pressed: important === false,
      })}
      <span className="pane-more">
        <button
          ref={moreRef}
          type="button"
          className="button"
          aria-expanded={menuOpen}
          aria-haspopup="menu"
          onClick={() => setMenuOpen((v) => !v)}
        >
          {t("pane.more")} ▾
        </button>
        {menuOpen ? <MoreMenu items={items} onClose={close} /> : null}
      </span>
    </div>
  );
}
