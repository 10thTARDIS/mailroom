// SPDX-License-Identifier: AGPL-3.0-only

// CARDS DELETED FROM AN ADDRESS BOOK (#341, ADR-066 section 4), on a phone or in
// Mailroom, each with "Put back". In Settings, because a card's contact may be gone
// or no longer saved, so that no page of its own shows it.
//
// Names and addresses come from a card, so each goes through cleanContactText.

import { useEffect, useId, useRef, useState } from "react";
import type { JSX } from "react";

import { cleanContactText } from "@mailroom/client-core/mail";
import type { AddressBook, DeletedCard, JmapClient } from "@mailroom/client-core/jmap";
import { formatDate } from "../../format";
import { t, tCount } from "../../i18n";

export type DeletedCardsApi = Pick<JmapClient, "deletedCards" | "putBackCard">;

const STEP = 10;
const MOST = 50;

export function DeletedCards({
  api,
  books,
  onMessage,
}: {
  api: DeletedCardsApi;
  books: AddressBook[];
  onMessage: (message: string, kind?: "error") => void;
}): JSX.Element | null {
  const [found, setFound] = useState<{ cards: DeletedCard[]; total: number } | null>(null);
  const [limit, setLimit] = useState(STEP);
  const [generation, setGeneration] = useState(0);
  const [busy, setBusy] = useState(false);
  const title = useId();
  const heading = useRef<HTMLHeadingElement | null>(null);
  useEffect(() => {
    let cancelled = false;
    void api.deletedCards(limit).then((r) => {
      if (cancelled) return;
      setBusy(false);
      // A failed read keeps what is on screen.
      if (r !== null) setFound(r);
    });
    return () => {
      cancelled = true;
    };
  }, [api, books, limit, generation]);
  if (found === null || found.total === 0) return null;
  const bookName = (c: DeletedCard): string => cleanContactText(books.find((b) => b.id === c.addressBookId)?.name ?? "") || t("addressBooks.unnamed");
  const putBack = async (c: DeletedCard): Promise<void> => {
    setBusy(true);
    const no = await api.putBackCard(c.cardId);
    if (no === null) onMessage(t("addressBooks.deleted.done", { book: bookName(c) }));
    else onMessage(t(no === "stateMismatch" ? "addressBooks.deleted.cant" : "addressBooks.failed.other"), "error");
    heading.current?.focus();
    setGeneration((g) => g + 1);
  };
  return (
    <section className="contact-section deleted-cards" aria-labelledby={title}>
      <h4 id={title} className="contact-section-heading" tabIndex={-1} ref={heading}>
        {tCount("addressBooks.deleted.title", found.total)}
      </h4>
      <p className="field-hint">{t("addressBooks.deleted.body")}</p>
      <ul className="address-book-questions">
        {found.cards.map((c) => {
          const addresses = c.addresses.map(cleanContactText).join(", ");
          const name = cleanContactText(c.name) || addresses || t("contacts.noName");
          return (
            <li key={c.cardId}>
              <div role="group" aria-label={name}>
                <p className="own-key-heading">{name}</p>
                {addresses !== "" && addresses !== name ? <p className="own-key-facts">{addresses}</p> : null}
                <p className="field-hint">
                  {t("addressBooks.deleted.from", { book: bookName(c), date: formatDate(new Date(c.deletedAt), { year: "numeric", month: "long", day: "numeric" }) })}
                </p>
                {c.isOnItsWay ? <p className="own-key-facts">{t("addressBooks.deleted.onItsWay")}</p> : null}
                {c.canPutBack ? (
                  <div className="own-key-actions">
                    <button type="button" className="button" disabled={busy} onClick={() => void putBack(c)}>
                      {t("addressBooks.deleted.putBack")}
                    </button>
                  </div>
                ) : null}
              </div>
            </li>
          );
        })}
      </ul>
      {found.total > found.cards.length && limit < MOST ? (
        <div className="sheet-actions">
          <button type="button" className="button" disabled={busy} onClick={() => setLimit((n) => n + STEP)}>
            {t("addressBooks.deleted.more")}
          </button>
        </div>
      ) : null}
    </section>
  );
}
