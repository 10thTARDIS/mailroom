// SPDX-License-Identifier: AGPL-3.0-only

// THE APP: a route, and the shell it is rendered in (#373).
//
// This file was 1,179 lines — the header, the rail, the list, the reading pane,
// every modal and every sheet as a local boolean, plus the keyboard chain that
// had to know about all of them. It is now the routing table and nothing else:
//
//   ui/Shell.tsx            the chrome that is always there, and the one key map
//   ui/routes/DeskRoute     the desk — what #/inbox is (#375)
//   ui/routes/ListRoute     the message list and the reading pane
//   ui/routes/SettingsRoute #/settings and its sections
//   ui/routes/OutboxRoute   #/outbox — what has not gone yet (#448)
//   ui/routes/ComposeRoute  ?compose=new | reply | forward | draft (#448)
//   ui/setup/SetupRoute     #/setup — day-one, the four steps (#446)
//
// The two effects below are the corrections a route can need before it renders:
// the one legacy hash that has to be rewritten, and the per-device scope this
// browser was last using.

import { useEffect, useSyncExternalStore } from "react";
import type { JSX } from "react";

import { legacyRedirect } from "../../core/routes";
import { applyLanguageSetting, localeVersion, subscribeLocale } from "../i18n";
import { useMailState } from "../state";
import { applyRemembered, loadScope, navigate, saveScope, useListRoute, useRoute } from "../routing";
import { Shell } from "./Shell";
import { applyShortcuts } from "./shortcuts";
import { DeskRoute } from "./routes/DeskRoute";
import { ListRoute } from "./routes/ListRoute";
import { OutboxRoute } from "./routes/OutboxRoute";
import { TrayRoute } from "./routes/TrayRoute";
import { SettingsRoute, SettingsSheets } from "./routes/SettingsRoute";
import { ComposeRoute } from "./routes/ComposeRoute";
import { CalendarRoute } from "./routes/CalendarRoute";
import { ContactsRoute } from "./routes/ContactsRoute";
import { GoRoute } from "./routes/GoRoute";
import { SetupRoute } from "./setup/SetupRoute";

export function App(): JSX.Element {
  const route = useRoute();
  const listRoute = useListRoute();

  // THE USER'S LANGUAGE (#298) is a synced setting, DeskPreferences.language, so it
  // can only be applied once the preferences have loaded; until then the browser
  // decided. A change redraws the app: components read t() as they render and do
  // not subscribe to the language, so the shell below is keyed on it. It happens at
  // sign-in when the saved language differs from the browser's and when the person
  // picks another, so losing a transient UI state then is the same as a reload.
  const prefs = useMailState().deskPreferences;
  const prefsLoaded = prefs != null;
  const language = prefs?.language ?? null;
  useEffect(() => {
    if (prefsLoaded) void applyLanguageSetting(language);
  }, [prefsLoaded, language]);
  // The user's own keys (#368). Until the preferences load, and with a server that
  // does not send them, the defaults hold.
  const shortcuts = prefs?.shortcuts;
  useEffect(() => applyShortcuts(shortcuts), [shortcuts]);
  const languageKey = useSyncExternalStore(subscribeLocale, localeVersion);

  // `#/m/<id>` named a message with no list around it. It becomes the list this
  // tab was last on, with that message open — replacing the entry rather than
  // pushing, so the back button does not walk back into a hash that would only
  // redirect again.
  useEffect(() => {
    const target = legacyRedirect(window.location.hash, listRoute);
    if (target) navigate(target, { replace: true });
  }, [route, listRoute]);

  // The scope and inbox tab this device was last using, applied only when the
  // URL does not say (routing.ts). A route that names its own scope always wins:
  // a pasted link has to mean what it says.
  useEffect(() => {
    const target = applyRemembered(route, loadScope());
    if (target) {
      navigate(target, { replace: true });
      return;
    }
    saveScope(route);
  }, [route]);

  // THE INBOX IS THE DESK NOW (#375). `#/inbox`, `#/inbox/review` and
  // `#/inbox/rest` are the desk's three URLs and `#/tray` is the desk's other
  // surface — the whole in-tray, grouped by how long each thing has waited.
  // `#/inbox/sort` — the needs-a-category queue — is a different surface with a
  // different question, and every other route (search, a label, a folder, all
  // mail) is still the message list. One condition, in one place, so there is
  // never a route that renders two of them or none.
  const desk = route.page === "inbox" && !route.sort;

  // THE OUTBOX IS NOT A MESSAGE LIST (#448). It is a view with a URL and no
  // `Email/query` behind it — its rows are EmailSubmission objects — so it has to
  // be branched here rather than left to ListRoute, which would render an empty
  // message list for it (core/views.ts gives the outbox view no filters).
  const outbox = route.page === "view" && route.view.kind === "outbox";

  // DAY-ONE SETUP IS THE MAIN AREA AND NOT AN OVERLAY (#446). It is branched
  // here, beside the desk, for the reason the outbox is: it has a URL and no
  // Email/query behind it, so leaving it to ListRoute would draw an empty message
  // list under the wizard. It takes the whole content area — no list, no reading
  // pane — while the RAIL stays, because the wizard is a place in the app rather
  // than a modal in front of it: "Skip setup, open the desk" has to be one click
  // away and the rail is where every other exit lives.
  const setup = route.page === "setup";

  // SETTINGS IS A PLACE, NOT AN OVERLAY (v1.105 beta 4). It takes the main area
  // beside the sidebar, the way the setup wizard above does, so the rail stays
  // visible and one click on any of it leaves. The keyboard sheet (`#/settings/
  // shortcuts`) is the exception: it is a sheet over whatever list is underneath.
  const settings = route.page === "settings" && route.section !== "shortcuts";

  // THE LINK WARNING PAGE IS A DOCUMENT OF ITS OWN (ADR-063): no rail, no list, no
  // reading pane around it, so nothing else on screen competes with the one
  // decision it asks for.
  if (route.page === "go") return <GoRoute />;

  return (
    <Shell
      key={languageKey}
      overlays={<SettingsSheets />}
      // Not an overlay: the composer takes the reading-pane column, which means it
      // is a child of the workspace grid (ui/Shell.tsx says why the two are
      // different props).
      composer={<ComposeRoute />}
    >
      {setup ? (
        <SetupRoute />
      ) : settings ? (
        <SettingsRoute />
      ) : route.page === "contacts" ? (
        // CONTACTS (#816): a main-area route with no Email/query behind it,
        // branched here for the reason the outbox is.
        <ContactsRoute />
      ) : route.page === "calendar" ? (
        <CalendarRoute />
      ) : desk ? (
        <DeskRoute />
      ) : route.page === "tray" ? (
        <TrayRoute />
      ) : outbox ? (
        <OutboxRoute />
      ) : (
        <ListRoute />
      )}
    </Shell>
  );
}
