// SPDX-License-Identifier: AGPL-3.0-only

// THE COMING DAYS BESIDE THE INBOX (#15, ADR-085). Only where there is room for it: on a
// wide screen while no message is open. It asks for nothing when it isn't shown, and it
// isn't there at all until a calendar syncs.
//
// Whether it is wanted is kept on this device, since a second screen has the room and a
// laptop may not.

import { useMemo, useRef, useState } from "react";
import type { JSX } from "react";

import { addDays, dayOf, place, shownEvents } from "@mailroom/client-core/mail";
import type { Placed } from "@mailroom/client-core/mail";
import { formatRoute } from "../../../core/routes";
import { t } from "../../i18n";
import { useApp, useMailState } from "../../state";
import { useCalendars } from "../settings/rows/CalendarsRow";
import { useMediaQuery } from "../useMediaQuery";
import { EventDetails } from "./EventDetails";
import { calendarColors } from "./parts";
import { useCalendarEvents, useMinute } from "./useCalendarEvents";
import { AgendaView } from "./views";

const KEY = "mailroom.calendarBesideInbox";
const DAYS = 7;
export const BESIDE_QUERY = "(min-width: 1280px)";

export function besideInbox(): boolean {
  try {
    return localStorage.getItem(KEY) !== "off";
  } catch {
    return true;
  }
}

export function setBesideInbox(on: boolean): void {
  try {
    localStorage.setItem(KEY, on ? "on" : "off");
  } catch {
    // Private windows can refuse. It is then as it was next time.
  }
}

export function BesideInbox({ covered }: { covered: boolean }): JSX.Element | null {
  const wide = useMediaQuery(BESIDE_QUERY);
  const [wanted, setWanted] = useState(besideInbox);
  return wide && wanted && !covered ? (
    <Panel
      onHide={() => {
        setBesideInbox(false);
        setWanted(false);
      }}
    />
  ) : null;
}

function Panel({ onHide }: { onHide: () => void }): JSX.Element | null {
  const { client } = useApp();
  const state = useMailState();
  const today = dayOf(useMinute());
  const { reading } = useCalendars(client, Boolean(state.accountId), state.calendarsMoved);
  const synced = useMemo(() => (reading.kind === "loaded" ? reading.calendars.filter((c) => c.syncEnabled) : []), [reading]);
  const days = useMemo(() => Array.from({ length: DAYS }, (_, i) => addDays(today, i)), [today]);
  const { window: got, failed, retry } = useCalendarEvents(client, synced.length > 0, days, state.calendarsMoved);
  const placed = useMemo(() => place(shownEvents(got?.list ?? [], synced), days), [got, synced, days]);
  const colors = useMemo(() => calendarColors(synced), [synced]);
  const [open, setOpen] = useState<{ id: string; day: string } | null>(null);
  const opener = useRef<HTMLElement | null>(null);
  if (synced.length === 0) return null;
  const details = open === null ? undefined : placed.get(open.day)?.find((p) => p.event.id === open.id);
  const partial = synced.some((c) => c.isShown && (c.state === "error" || got?.incompleteCalendarIds.includes(c.id)));
  const onOpen = (p: Placed): void => {
    opener.current = document.activeElement as HTMLElement | null;
    setOpen({ id: p.event.id, day: p.day });
  };
  return (
    <aside className="cal-beside" aria-label={t("calendar.title")}>
      <div className="cal-beside-head">
        <a href={formatRoute({ page: "calendar" })}>{t("calendar.title")}</a>
        <button type="button" className="button button-quiet" aria-label={t("calendar.beside.hideLabel")} onClick={onHide}>
          {t("calendar.beside.hide")}
        </button>
      </div>
      {details ? (
        <EventDetails
          placed={details}
          calendars={synced}
          onChanged={(on) => {
            retry();
            if (on !== undefined) setOpen({ id: details.event.id, day: on });
          }}
          onClose={() => {
            setOpen(null);
            opener.current?.focus();
          }}
        />
      ) : null}
      {partial ? (
        <p className="field-hint">
          <a href={formatRoute({ page: "calendar" })}>{t("calendar.beside.partial")}</a>
        </p>
      ) : null}
      {got === null ? (
        <p className="field-hint" role={failed ? "alert" : "status"}>
          {t(failed ? "calendar.unread" : "calendar.loading")}
        </p>
      ) : (
        <AgendaView days={placed} today={today} day={today} hrefOf={() => ""} colors={colors} selected={details?.event.id ?? null} onOpen={onOpen} />
      )}
    </aside>
  );
}
