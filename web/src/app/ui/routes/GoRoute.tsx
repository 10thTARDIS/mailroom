// SPDX-License-Identifier: AGPL-3.0-only

// #/go/<emailId>/<partId>/<n> (ADR-063, #319): the container for the link
// warning page. A WHOLE PAGE, not an overlay and not inside the message frame,
// so it renders instead of the shell.
//
// It reads link n of body part <partId> out of the user's OWN message
// (Email/get linkFindings, under their session and the same rules as reading
// the message) and hands it to the page. Nothing in the address names a
// destination, and nothing here redirects.

import { useCallback, useEffect, useState } from "react";
import type { JSX } from "react";

import type { LinkEntry } from "@mailroom/client-core/jmap";
import { listRouteOf, withM } from "../../../core/routes";
import { navigate, useListRoute, useRoute } from "../../routing";
import { useApp, useAuthGuard, useMailState } from "../../state";
import { t } from "../../i18n";
import { LinkWarning } from "../LinkWarning";

type Loaded = { state: "loading" } | { state: "found"; entry: LinkEntry } | { state: "missing" } | { state: "error" };

export function GoRoute(): JSX.Element | null {
  const route = useRoute();
  const listRoute = useListRoute();
  const { client } = useApp();
  const mail = useMailState();
  useAuthGuard(mail.conn);
  const [loaded, setLoaded] = useState<Loaded>({ state: "loading" });

  const emailId = route.page === "go" ? route.emailId : "";
  const partId = route.page === "go" ? route.partId : "";
  const n = route.page === "go" ? route.n : null;
  const accountId = mail.accountId;

  useEffect(() => {
    if (!emailId || !partId || n === null) {
      setLoaded({ state: "missing" });
      return;
    }
    // Nothing is asked before the session is (a reload lands here first).
    if (!accountId) return;
    let cancelled = false;
    setLoaded({ state: "loading" });
    void (async () => {
      try {
        const res = await client.emailGet({ accountId, ids: [emailId], properties: ["id", "linkFindings"] });
        if (cancelled) return;
        const email = (res.list ?? []).find((e) => e.id === emailId);
        const entry = email?.linkFindings?.find((l) => l.partId === partId && l.index === n);
        setLoaded(entry ? { state: "found", entry } : { state: "missing" });
      } catch {
        if (!cancelled) setLoaded({ state: "error" });
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [client, accountId, emailId, partId, n]);

  const back = useCallback(() => {
    // The message in Mailroom: the list the user was on (the inbox, in a fresh
    // tab) with this message open. Without a message id, just the list.
    navigate(withM(listRouteOf(route, listRoute), emailId || null), { replace: true });
  }, [route, listRoute, emailId]);

  if (route.page !== "go") return null;
  if (loaded.state === "loading") {
    return (
      <main className="go-page" id="go-page">
        <p className="go-lead" role="status">
          {t("go.loading")}
        </p>
      </main>
    );
  }
  return (
    <LinkWarning
      entry={loaded.state === "found" ? loaded.entry : null}
      state={loaded.state}
      onBack={back}
    />
  );
}
