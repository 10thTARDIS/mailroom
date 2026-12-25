// SPDX-License-Identifier: AGPL-3.0-only
//
// A MESSAGE OPENED BY ID THAT NO LIST HAS LOADED. A list opens the pane for `?m=<id>`
// only when the message is already in the mail state. A message that list never
// loaded (an archived message under the Inbox, a pasted link, a reload, and above
// all "Back to the message" from the link warning page, which always opens in a new
// tab) left the list with nothing open. This fetches that one message once, so the
// list's own open effect then runs exactly as it would for a clicked row (#418).

import { useEffect, useRef } from "react";
import type { Id } from "@mailroom/client-core/jmap";
import type { SyncEngine } from "@mailroom/client-core/sync";

/** Whether to fetch the open message: there is one, the state lacks it, and this
 * id was not already asked for (a missing or deleted id is asked once, not on
 * every render). */
export function shouldFetchOpen(openId: Id | null, present: boolean, alreadyAsked: Id | null): boolean {
  return openId !== null && !present && alreadyAsked !== openId;
}

export function useFetchMissingOpen(
  openId: Id | null,
  present: boolean,
  sync: Pick<SyncEngine, "loadEmails">,
): void {
  const asked = useRef<Id | null>(null);
  useEffect(() => {
    if (!shouldFetchOpen(openId, present, asked.current)) return;
    asked.current = openId;
    // A failure leaves the list as it was: nothing open, the same as before.
    void sync.loadEmails([openId as Id]).catch(() => undefined);
  }, [openId, present, sync]);
}
