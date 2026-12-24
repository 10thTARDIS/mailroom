// SPDX-License-Identifier: AGPL-3.0-only

// THE DIGEST: A BUNDLE'S OR A MEMBER'S UNREAD MESSAGES, ONE AFTER ANOTHER, IN ONE
// SCROLL (ADR-065 section 5, #334).
//
// WHAT IT REUSES, AND WHY IT WRITES NO RENDERER. Every message body is drawn by
// `MessageBody` (ui/ThreadPane.tsx), the component the reading pane draws its own
// bodies with. That is the sandboxed, opaque-origin frame with the strict policy
// (ui/messageDocument.ts), the remote-content gate, and the "Show remote content"
// control, which keeps its state inside each message's own component: allowing
// one message's images changes nothing about its neighbors. Nothing here builds
// HTML, so there is nothing here for a hostile message to get past.
//
// NEWEST FIRST. The same order as every list in the app and as the bundle's own
// rows, so the digest reads the way the Inbox it came from does.
//
// WHEN A MESSAGE COUNTS AS READ: WHEN THE READER SAYS SO. Each message has a
// visible "Mark as read" button, and Shift+I does the same from the keyboard.
// Scrolling past is not reading: skimming to find the issue you want would mark
// every issue you skimmed, a screen reader has no "scrolled past" at all, and a
// message that is marked read without having been read cannot be taken back by
// anything the reader did. "Archive all read" then takes exactly the messages
// marked read here. Marking uses the app's own set-seen action, which writes the
// server's change rows.
//
// LOADING. Messages are drawn a page at a time (DIGEST_PAGE), then a "Show more"
// button. Inside a page a message's body is fetched when it is near the screen,
// or when the keyboard lands on it, so ten issues are not ten requests at once.
//
// A MODAL DIALOG, as the unsubscribe window is: the digest takes the whole screen,
// Tab stays inside it, and Escape (handled by the Inbox, which owns the
// shortcut chain) closes it and returns focus to the button that opened it.

import { useEffect, useRef, useState } from "react";
import type { JSX } from "react";

import { senderIdentity, stripBidiControls } from "@mailroom/client-core/mail";
import { effectiveEmail } from "@mailroom/client-core/sync";
import type { EffectiveEmail } from "@mailroom/client-core/sync";
import type { Id } from "@mailroom/client-core/jmap";

import { t } from "../../i18n";
import { formatDateTime } from "../../format";
import { useApp, useMailState } from "../../state";
import { trapTab } from "../focusTrap";
import { MessageBody } from "../ThreadPane";
import { UnsubscribePanel } from "../UnsubscribePanel";
import { DIGEST_PAGE, readIds, stepIndex } from "./digest";
import type { BundlePartial } from "./flatten";

export interface DigestViewProps {
  /** The bundle's or the member's name. */
  title: string;
  /** The messages, newest first, that are still in the Inbox. */
  ids: Id[];
  /** Set when the Inbox has not loaded all of a bundle: the digest says so. */
  partial: BundlePartial | null;
  /** Mark one message read or unread (the app's own set-seen action). */
  onSetRead: (id: Id, seen: boolean) => void;
  /** Archive these messages (the app's own archive action, with its Undo). */
  onArchive: (ids: Id[]) => void;
  onClose: () => void;
}

function typingIn(target: EventTarget | null): boolean {
  const node = target as HTMLElement | null;
  if (!node) return false;
  return node.tagName === "INPUT" || node.tagName === "TEXTAREA" || node.tagName === "SELECT" || node.isContentEditable;
}

export function DigestView({ title, ids, partial, onSetRead, onArchive, onClose }: DigestViewProps): JSX.Element {
  const state = useMailState();
  const [shown, setShown] = useState(DIGEST_PAGE);
  const [current, setCurrent] = useState(0);
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const closeRef = useRef<HTMLButtonElement | null>(null);
  const articles = useRef(new Map<Id, HTMLElement>());
  // Moving to a message by key focuses it, which scrolls it into view. Archiving
  // the current one leaves the next in its place, so the same rule re-focuses.
  const wantFocus = useRef(false);

  const visible = ids.slice(0, shown);
  const isSeen = (id: Id): boolean => effectiveEmail(state, id)?.isSeen ?? false;
  const readList = readIds(ids, isSeen);
  const index = Math.min(current, Math.max(visible.length - 1, 0));

  const focusAt = (i: number): void => {
    const id = visible[i];
    if (id === undefined) return;
    articles.current.get(id)?.focus();
  };

  // First focus: the first message (it is what the dialog is about), or Close
  // when there is nothing to read.
  useEffect(() => {
    if (ids.length > 0) focusAt(0);
    else closeRef.current?.focus();
    // Only on open.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // After a key moved the current message, or archived it, put focus on the
  // message now current.
  useEffect(() => {
    if (!wantFocus.current) return;
    wantFocus.current = false;
    focusAt(index);
  });

  const move = (step: 1 | -1): void => {
    const next = stepIndex(index, step, visible.length);
    if (next < 0) return;
    wantFocus.current = true;
    setCurrent(next);
  };

  const archiveRead = (): void => {
    if (readList.length === 0) return;
    wantFocus.current = true;
    onArchive(readList);
  };

  // The digest's own keys, from anywhere on the page: the Inbox's shortcut chain
  // stands down while a digest is open (DeskRoute `blocksVerbs`), so these are
  // the only plain keys that act.
  useEffect(() => {
    const onKey = (ev: KeyboardEvent): void => {
      if (ev.ctrlKey || ev.metaKey || ev.altKey || typingIn(ev.target)) return;
      // A key pressed on a control is that control's own, as in the Inbox.
      const onButton = (ev.target as HTMLElement | null)?.closest?.("button, a, summary") != null;
      const id = visible[index];
      switch (ev.key) {
        case "j":
          ev.preventDefault();
          move(1);
          return;
        case "k":
          ev.preventDefault();
          move(-1);
          return;
        case "e":
          if (id === undefined) return;
          ev.preventDefault();
          wantFocus.current = true;
          onArchive([id]);
          return;
        case "I":
          if (id === undefined || onButton) return;
          ev.preventDefault();
          onSetRead(id, true);
          return;
        case "U":
          if (id === undefined || onButton) return;
          ev.preventDefault();
          onSetRead(id, false);
          return;
        case "E":
          ev.preventDefault();
          archiveRead();
          return;
        default:
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  return (
    <div className="digest-backdrop modal-backdrop">
      <div
        className="digest"
        role="dialog"
        aria-modal="true"
        aria-labelledby="digest-title"
        ref={dialogRef}
        onKeyDown={(ev) => {
          if (ev.key === "Escape") {
            ev.stopPropagation();
            onClose();
            return;
          }
          trapTab(dialogRef.current, ev);
        }}
      >
        <header className="digest-header">
          <h2 id="digest-title" className="digest-title">
            {t("digest.title", { name: stripBidiControls(title) })}
          </h2>
          <p className="digest-progress" role="status">
            {t("digest.progress", { read: readList.length, total: ids.length })}
          </p>
          <div className="digest-header-actions">
            <button type="button" className="button" disabled={readList.length === 0} onClick={archiveRead}>
              {t("digest.archiveRead")}
            </button>
            <button type="button" className="button" ref={closeRef} onClick={onClose}>
              {t("digest.close")}
            </button>
          </div>
          <p className="digest-keys">{t("digest.keys")}</p>
          {partial ? <p className="bundle-partial digest-partial">{t(partial.atLimit ? "digest.partialAtLimit" : "digest.partial", { loaded: partial.loaded, total: partial.total })}</p> : null}
        </header>

        <div className="digest-body">
          {ids.length === 0 ? <p className="digest-empty">{t("digest.empty")}</p> : null}
          {visible.map((id, i) => (
            <DigestMessage
              key={id}
              id={id}
              current={i === index}
              register={(el) => {
                if (el) articles.current.set(id, el);
                else articles.current.delete(id);
              }}
              onFocus={() => setCurrent(i)}
              onSetRead={onSetRead}
              onArchive={(one) => {
                wantFocus.current = true;
                onArchive([one]);
              }}
            />
          ))}
          {ids.length > shown ? (
            <button
              type="button"
              className="button digest-more"
              onClick={() => setShown((n) => n + DIGEST_PAGE)}
            >
              {t("digest.more", { remaining: ids.length - shown })}
            </button>
          ) : null}
          {/* THE LAST TAB STOP, ON PURPOSE. The Tab trap (focusTrap.ts) wraps at
              the last control it can find, and a message frame is not one of
              them: with a message last, Tab would leave the dialog from inside its
              final frame. A button after everything keeps Tab inside, and is where
              a reader who has reached the end can leave. */}
          <button type="button" className="button digest-done" onClick={onClose}>
            {t("digest.done")}
          </button>
        </div>
      </div>
    </div>
  );
}

/** Whether the element is within `margin` px of being visible, once, and then
 * never again: a message near the screen is fetched, and stays fetched. Without
 * an IntersectionObserver (an old browser, a test) everything counts as near.
 *
 * THE ROOT IS THE DIGEST'S OWN SCROLL BOX, not the page. A root margin does not
 * reach past a nested scroll container, so against the page the margin did
 * nothing: a message was fetched only once it was visible, and one pushed out of
 * view by the message above it stayed blank until the reader scrolled to it.
 *
 * `present` is whether the element is drawn yet: a message whose data arrives
 * after the digest opens has nothing to watch until then. */
function useNear(ref: { current: HTMLElement | null }, margin: number, present: boolean): boolean {
  const [near, setNear] = useState(() => typeof IntersectionObserver === "undefined");
  useEffect(() => {
    const el = ref.current;
    if (near || !present || !el) return;
    const io = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          setNear(true);
          io.disconnect();
        }
      },
      { root: el.closest(".digest-body"), rootMargin: `${margin}px 0px` },
    );
    io.observe(el);
    return () => io.disconnect();
  }, [near, ref, margin, present]);
  return near;
}

function DigestMessage({
  id,
  current,
  register,
  onFocus,
  onSetRead,
  onArchive,
}: {
  id: Id;
  current: boolean;
  register: (el: HTMLElement | null) => void;
  onFocus: () => void;
  onSetRead: (id: Id, seen: boolean) => void;
  onArchive: (id: Id) => void;
}): JSX.Element | null {
  const { sync } = useApp();
  const state = useMailState();
  const box = useRef<HTMLElement | null>(null);
  const email: EffectiveEmail | null = effectiveEmail(state, id);
  const near = useNear(box, 600, email !== null);
  const wanted = near || current;

  useEffect(() => {
    if (!wanted) return;
    void sync.loadEmails([id], { body: true });
  }, [wanted, sync, id]);

  if (!email) return null;
  const from = senderIdentity(email.from?.[0]);
  const subject = stripBidiControls(email.subject) || t("list.noSubject");
  const headingId = `digest-msg-${id.replace(/[^A-Za-z0-9_-]+/g, "-")}`;
  return (
    <article
      className="message digest-message"
      aria-labelledby={headingId}
      tabIndex={-1}
      data-current={current ? "true" : undefined}
      ref={(el) => {
        box.current = el;
        register(el);
      }}
      onFocus={onFocus}
    >
      <header className="message-header digest-message-header">
        <h3 id={headingId} className="digest-subject">
          {subject}
        </h3>
        <p className="digest-from">
          <span className="message-from">{from.name || from.address || t("list.noSender")}</span>
          {from.name && from.address ? <span className="message-address">&lt;{from.address}&gt;</span> : null}
        </p>
        <p className="digest-when">
          <time dateTime={email.receivedAt}>{formatDateTime(new Date(email.receivedAt))}</time>
          <span className="digest-state">{email.isSeen ? t("digest.state.read") : t("digest.state.unread")}</span>
        </p>
      </header>
      <div className="digest-actions">
        <button
          type="button"
          className="button"
          aria-describedby={headingId}
          onClick={() => onSetRead(id, !email.isSeen)}
        >
          {email.isSeen ? t("action.markUnread") : t("action.markRead")}
        </button>
        <button type="button" className="button" aria-describedby={headingId} onClick={() => onArchive(id)}>
          {t("action.archive")}
        </button>
      </div>
      {wanted ? <UnsubscribePanel email={email} /> : null}
      <MessageBody m={email} />
    </article>
  );
}
