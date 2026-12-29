// SPDX-License-Identifier: AGPL-3.0-only

// SAVED SEARCHES ABOVE THE INBOX LIST (ADR-069): a heading with the name and the count,
// and the three newest conversations of each. On the All tab only.
//
// A block is a SEARCH, NOT A PLACE. Its mail is in its area as well, so the heading
// says what is searched for and opens the ordinary results page.
//
// ON A PHONE a block is its heading and count, and the arrow opens the messages for
// this visit only: open blocks would push the Inbox off the screen. Elsewhere the
// arrow folds the block, which every device remembers, and a folded one does not run.

import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { JSX } from "react";

import { senderIdentity, senderText, stripBidiControls } from "@mailroom/client-core/mail";
import type { Id, SavedSearch } from "@mailroom/client-core/jmap";
import { inboxSearches, positionsFor, searchBlockRows } from "@mailroom/client-core/sync";
import type { EffectiveEmail, SearchBlock } from "@mailroom/client-core/sync";
import { formatRoute, viewRoute } from "../../../core/routes";
import { t, tCount } from "../../i18n";
import { useApp, useMailState } from "../../state";
import { focusMessageListSoon } from "../focusTrap";
import { listCountExplain } from "../listCount";
import { rowTime } from "./format";

/** A type of our own, so that a dragged block is never taken for mail or for text. */
const BLOCK_MIME = "application/x-mailroom-inbox-search";

type Focus = { id: Id; control: "earlier" | "later" | "title" };

interface Props {
  /** The message in the reading pane, or null. */
  openId: Id | null;
  onOpen: (id: Id) => void;
  phone: boolean;
  now: number;
}

export function InboxBlocks(props: Props): JSX.Element | null {
  const { savedSearches } = useMailState();
  const blocks = useMemo(() => inboxSearches(savedSearches), [savedSearches]);
  return blocks.length > 0 ? <Blocks {...props} blocks={blocks} /> : null;
}

function Blocks({ blocks, openId, onOpen, phone, now }: Props & { blocks: SavedSearch[] }): JSX.Element {
  const { actions, sync, offerUndo } = useApp();
  const state = useMailState();
  /** Opened on this phone, for this visit. */
  const [opened, setOpened] = useState<ReadonlySet<Id>>(new Set());
  const [said, setSaid] = useState("");
  const [dragged, setDragged] = useState<Id | null>(null);
  const [over, setOver] = useState<Id | null>(null);
  const host = useRef<HTMLDivElement | null>(null);
  const onScreen = useOnScreen(host);

  const isOpen = (s: SavedSearch): boolean => (phone ? opened.has(s.id) : s.isInboxCollapsed !== true);
  // A phone shows the count of a closed block, so that one runs too, unless it was
  // folded on a larger screen.
  const runs = (s: SavedSearch): boolean => isOpen(s) || (phone && s.isInboxCollapsed !== true);

  const wanted = onScreen ? blocks.filter(runs).map((s) => ({ id: s.id, query: s.query })) : [];
  const wantedKey = JSON.stringify(wanted);
  // Not before the Inbox's own first load has been asked for: a block comes after it.
  const inboxReady = state.deskSummary !== null;
  useEffect(() => {
    sync.showSearchBlocks(inboxReady ? (JSON.parse(wantedKey) as Array<{ id: Id; query: string }>) : []);
  }, [sync, wantedKey, inboxReady]);
  useEffect(() => () => sync.showSearchBlocks([]), [sync]);

  // Moving a block moves its element, and the browser drops the focus of an element
  // that is moved. Focus goes back to the button that was pressed, or to the other one
  // when that is now at the end.
  const refocus = useRef<Focus | null>(null);
  useLayoutEffect(() => {
    const want = refocus.current;
    if (!want) return;
    refocus.current = null;
    const block = host.current?.querySelector(`[data-block="${CSS.escape(want.id)}"]`);
    const find = (c: Focus["control"]): HTMLElement | null =>
      block?.querySelector<HTMLElement>(`[data-control="${c}"]:not(:disabled)`) ?? null;
    (find(want.control) ?? find(want.control === "earlier" ? "later" : "earlier") ?? find("title"))?.focus();
  }, [blocks]);

  const fold = (s: SavedSearch): void => {
    if (!phone) {
      void actions.arrangeInboxSearches({ [s.id]: { isInboxCollapsed: s.isInboxCollapsed !== true } });
      return;
    }
    setOpened((prev) => {
      const next = new Set(prev);
      if (!next.delete(s.id)) next.add(s.id);
      return next;
    });
  };

  const move = (s: SavedSearch, to: number): void => {
    const positions = positionsFor(blocks, s.id, to);
    const changes = Object.fromEntries(Object.entries(positions).map(([id, inboxPosition]) => [id, { inboxPosition }]));
    if (Object.keys(changes).length === 0) return;
    setSaid(t("inboxBlock.moved", { name: s.name, n: to + 1, total: blocks.length }));
    void actions.arrangeInboxSearches(changes);
  };

  const remove = (s: SavedSearch, index: number): void => {
    const next = blocks[index + 1] ?? blocks[index - 1];
    if (next) refocus.current = { id: next.id, control: "title" };
    else focusMessageListSoon();
    void actions.arrangeInboxSearches({ [s.id]: { showInInbox: false } }).then((ok) => {
      if (!ok) return;
      offerUndo(t("inboxBlock.removed", { name: s.name }), () =>
        actions.arrangeInboxSearches({ [s.id]: { showInInbox: true, inboxPosition: s.inboxPosition ?? 0 } }),
      );
    });
  };

  return (
    <div className="inbox-blocks" ref={host}>
      <p className="visually-hidden" role="status">
        {said}
      </p>
      {blocks.map((s, index) => {
        const stored = state.searchBlocks[s.id];
        const block = stored?.query === s.query ? stored : undefined;
        const open = isOpen(s);
        const bodyId = `inbox-block-${s.id}`;
        const control = (which: "earlier" | "later", to: number): JSX.Element => (
          <button
            type="button"
            className="icon-button"
            data-control={which}
            disabled={to < 0 || to >= blocks.length}
            aria-label={t(which === "earlier" ? "inboxBlock.earlier" : "inboxBlock.later", { name: s.name })}
            title={t(which === "earlier" ? "inboxBlock.earlier" : "inboxBlock.later", { name: s.name })}
            onClick={() => {
              refocus.current = { id: s.id, control: which };
              move(s, to);
            }}
          >
            {which === "earlier" ? "↑" : "↓"}
          </button>
        );
        return (
          <section
            key={s.id}
            data-block={s.id}
            className={["inbox-block", over === s.id && dragged !== s.id ? "is-over" : "", dragged === s.id ? "is-dragged" : ""]
              .filter(Boolean)
              .join(" ")}
            aria-labelledby={`${bodyId}-title`}
            onDragOver={(ev) => {
              // Mail, a file or text dragged here is none of ours.
              if (dragged === null) return;
              ev.preventDefault();
              setOver(s.id);
            }}
            onDrop={(ev) => {
              const what = blocks.find((b) => b.id === dragged);
              setDragged(null);
              setOver(null);
              if (!what) return;
              ev.preventDefault();
              move(what, index);
            }}
          >
            <div
              className="inbox-block-head"
              draggable={!phone && blocks.length > 1}
              onDragStart={(ev) => {
                ev.dataTransfer.setData(BLOCK_MIME, s.id);
                ev.dataTransfer.effectAllowed = "move";
                setDragged(s.id);
              }}
              onDragEnd={() => {
                setDragged(null);
                setOver(null);
              }}
            >
              <button
                type="button"
                className="icon-button"
                aria-expanded={open}
                aria-controls={bodyId}
                aria-label={t("inboxBlock.fold", { name: s.name })}
                onClick={() => fold(s)}
              >
                {open ? "▾" : "▸"}
              </button>
              <h2 id={`${bodyId}-title`}>
                <a
                  data-control="title"
                  // The heading is what is dragged; a link would be dragged by itself.
                  draggable={false}
                  href={formatRoute(viewRoute({ kind: "search", query: s.query }))}
                  title={t("inboxBlock.open", { query: s.query })}
                >
                  {s.name}
                </a>
              </h2>
              {block && !block.error && !block.searchUnavailable && runs(s) ? <Count block={block} /> : null}
              {!phone || open ? (
                <span className="inbox-block-controls">
                  {control("earlier", index - 1)}
                  {control("later", index + 1)}
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={t("inboxBlock.remove", { name: s.name })}
                    title={t("inboxBlock.remove", { name: s.name })}
                    onClick={() => remove(s, index)}
                  >
                    ✕
                  </button>
                </span>
              ) : null}
            </div>
            <div id={bodyId} hidden={!open}>
              {open ? (
                <Body
                  block={block}
                  rows={block ? searchBlockRows(state, s.id) : []}
                  openId={openId}
                  onOpen={onOpen}
                  now={now}
                />
              ) : null}
            </div>
          </section>
        );
      })}
    </div>
  );
}

function Count({ block }: { block: SearchBlock }): JSX.Element {
  const capped = block.searchCapped !== null;
  return (
    <span className="inbox-block-count" title={listCountExplain(block.total, block.searchCapped)}>
      {capped
        ? t("inboxBlock.countAtLeast", { count: block.total })
        : tCount("inboxBlock.count", block.total)}
    </span>
  );
}

function Body({
  block,
  rows,
  openId,
  onOpen,
  now,
}: {
  block: SearchBlock | undefined;
  rows: EffectiveEmail[];
  openId: Id | null;
  onOpen: (id: Id) => void;
  now: number;
}): JSX.Element {
  if (!block) return <p className="inbox-block-note is-loading">{t("inboxBlock.loading")}</p>;
  // Why it could not be run, never an empty block: "nothing found" would be a claim
  // about the mail.
  if (block.noGroup)
    return <p className="inbox-block-note" role="alert">{t("search.noGroup", { name: stripBidiControls(block.noGroup) })}</p>;
  if (block.error) return <p className="inbox-block-note" role="alert">{t("inboxBlock.error", { reason: block.error })}</p>;
  if (block.searchUnavailable) return <p className="inbox-block-note">{t("search.unavailable")}</p>;
  if (rows.length === 0) return <p className="inbox-block-note">{t("inboxBlock.empty")}</p>;
  return (
    <ul>
      {rows.map((e) => (
        <li key={e.id}>
          <button
            type="button"
            className={["inbox-block-row", e.isSeen ? "" : "is-unread", e.id === openId ? "is-open" : ""].filter(Boolean).join(" ")}
            aria-current={e.id === openId ? "true" : undefined}
            onClick={() => onOpen(e.id)}
          >
            {/* The spaces draw nothing between grid cells; they part the words of the
                button's name, which is this text. */}
            {e.isSeen ? null : <span className="visually-hidden">{t("desk.row.unread")}</span>}{" "}
            <span className="inbox-block-from">{senderText(senderIdentity(e.from?.[0]), t("list.noSender"))}</span>{" "}
            <span className="inbox-block-subject">{stripBidiControls(e.subject) || t("list.noSubject")}</span>{" "}
            <span className="inbox-block-time">{rowTime(e.receivedAt, now)}</span>
          </button>
        </li>
      ))}
    </ul>
  );
}

/** Whether an element is in view. A block that is scrolled away does not run. */
function useOnScreen(ref: React.RefObject<HTMLElement | null>): boolean {
  const [seen, setSeen] = useState(true);
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver((entries) => setSeen(entries.at(-1)?.isIntersecting ?? true));
    observer.observe(el);
    return () => observer.disconnect();
  }, [ref]);
  return seen;
}
