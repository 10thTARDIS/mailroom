// Mailroom service worker (Forgejo #42, ADR-016) — plain JS, NO imports.
//
// This file is served verbatim from web/public/ at same-origin "/sw.js", so its
// registration scope is the whole app ("/"). It is registered from an EXTERNAL
// app module (src/app/main.tsx via navigator.serviceWorker.register), NEVER from
// an inline <script>, so the site's `script-src 'self'` CSP and the
// no-inline-script invariant hold (ADR-016 adds `worker-src 'self'`).
//
// It does two jobs, both conservative:
//
//   1. Web Push display (RFC 8030 client half). The server sends an encrypted
//      JSON payload {title, body, url}; we render a notification and route a
//      click to the app. A notification about one message has two buttons (#366,
//      ADR-073): Archive moves the message with the browser's own sign-in, and
//      Reply opens the app. Subscription/keys are managed by src/app/push.ts.
//
//   2. Offline app-shell cache (Cache API). The build's HTML + hashed assets are
//      the only things cached: the navigation shell (index.html at "/") and the
//      immutable /assets/* bundles. API/auth traffic (/jmap, /auth,
//      /.well-known) is NEVER cached — it is always live, so a stale cache can
//      never mask auth state or serve a user another user's data.

/* global self, caches, clients, fetch, Response, URL */

// Bump this when the shell-caching logic changes; `activate` deletes any cache
// whose name is not the current one, so old shells are reclaimed on upgrade.
const CACHE_VERSION = "v1";
const CACHE_NAME = `mailroom-shell-${CACHE_VERSION}`;

// The navigation fallback: the app is a single-page app (hash-routed), so every
// in-app navigation resolves to the same server-rendered index.html at "/".
const SHELL_URL = "/";

// Path prefixes that must always go to the network, never the cache: the JMAP
// API, the auth/session endpoints, and the RFC 8620 well-known alias. Caching
// any of these would be a correctness AND a security bug.
const NEVER_CACHE_PREFIXES = ["/jmap", "/auth", "/.well-known"];

// --- Lifecycle --------------------------------------------------------------

self.addEventListener("install", (event) => {
  // Precache the shell so a cold, offline start still boots the app.
  event.waitUntil(
    caches
      .open(CACHE_NAME)
      .then((cache) => cache.add(SHELL_URL))
      .then(() => self.skipWaiting())
      .catch(() => {
        // A failed precache must not wedge the install: the fetch handler
        // degrades to network-only, which is the pre-SW behaviour.
      }),
  );
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((names) =>
        Promise.all(names.filter((n) => n !== CACHE_NAME).map((n) => caches.delete(n))),
      )
      .then(() => self.clients.claim()),
  );
});

// --- Fetch: offline app-shell cache -----------------------------------------

function isNeverCached(url) {
  return NEVER_CACHE_PREFIXES.some(
    (p) => url.pathname === p || url.pathname.startsWith(`${p}/`),
  );
}

self.addEventListener("fetch", (event) => {
  const { request } = event;

  // Only ever touch same-origin GETs; everything else is passed straight
  // through to the network (no respondWith = default browser handling).
  if (request.method !== "GET") return;
  const url = new URL(request.url);
  if (url.origin !== self.location.origin) return;
  if (isNeverCached(url)) return;

  // Navigations: network-first with the cached shell as the offline fallback.
  // Network-first keeps auth live (an unauthenticated navigation still gets the
  // server's real response/redirect); the cache only steps in when offline.
  if (request.mode === "navigate") {
    event.respondWith(
      fetch(request).catch(() =>
        caches
          .open(CACHE_NAME)
          .then((cache) => cache.match(SHELL_URL))
          .then(
            (cached) =>
              cached ??
              new Response("Offline", {
                status: 503,
                headers: { "Content-Type": "text/plain; charset=utf-8" },
              }),
          ),
      ),
    );
    return;
  }

  // Immutable hashed build assets (Vite emits /assets/<name>.<hash>.<ext>):
  // cache-first, since the hash in the name makes them safe to serve forever.
  if (url.pathname.startsWith("/assets/")) {
    event.respondWith(
      caches.open(CACHE_NAME).then(async (cache) => {
        const hit = await cache.match(request);
        if (hit) return hit;
        const res = await fetch(request);
        // Only cache a clean, same-origin 200 — never an opaque or error body.
        if (res.ok && res.type === "basic") cache.put(request, res.clone());
        return res;
      }),
    );
    return;
  }

  // Anything else (favicon, manifest, icons): network with a cache fallback so
  // it still resolves offline once seen, but we do not aggressively pre-cache.
  event.respondWith(
    fetch(request).catch(() =>
      caches.open(CACHE_NAME).then((cache) => cache.match(request)),
    ),
  );
});

// --- Web Push: display ------------------------------------------------------

const ICON = "/icons/icon-192.png";

// A message's id, as the server writes it (a ULID). Anything else in a payload's
// `ref` is ignored, so it can never become part of an address or a request.
const MESSAGE_ID = /^[0-9A-HJKMNP-TV-Z]{26}$/;

const text = (v) => (typeof v === "string" ? v : "");

self.addEventListener("push", (event) => {
  // The server sends an RFC 8291-encrypted JSON body {title, body, url}, and for a
  // notification about one message also {tag, ref, actions, said} (#365, ADR-073). Be
  // defensive: a malformed or bodyless push still shows something sane.
  let payload = {};
  if (event.data) {
    try {
      payload = event.data.json() ?? {};
    } catch {
      payload = { body: event.data.text() };
    }
  }

  const ref = MESSAGE_ID.test(text(payload.ref)) ? payload.ref : "";
  const said = payload.said ?? {};
  const actions = (ref && Array.isArray(payload.actions) ? payload.actions : [])
    .filter((a) => a && text(a.action) && text(a.title))
    .map((a) => ({ action: a.action, title: a.title }));

  event.waitUntil(
    self.registration.showNotification(text(payload.title) || "Mailroom", {
      body: text(payload.body),
      tag: text(payload.tag) || "mailroom",
      data: {
        url: text(payload.url) || "/",
        ref,
        said: { handled: text(said.handled), failed: text(said.failed) },
      },
      actions,
      icon: ICON,
      badge: ICON,
    }),
  );
});

// --- Web Push: a press ------------------------------------------------------

// Opens the app at url, in a tab that is already open when there is one.
async function openApp(url) {
  let target = new URL(url || "/", self.location.origin);
  // Same origin only: a push payload naming another origin (an absolute URL)
  // opens the app root instead, so a notification can never send a tap off
  // site (#856 review F2).
  if (target.origin !== self.location.origin) target = new URL("/", self.location.origin);
  // The app routes in the HASH (#/settings/api-keys); the server serves files,
  // not those paths, so a push that names a route as a PATH (the API-key alerts
  // send "/settings/api-keys", #49) would open a 404. Fold such a path into the
  // hash it means.
  if (!target.hash && target.pathname.startsWith("/settings/")) {
    target.hash = `#${target.pathname}`;
    target.pathname = "/";
  }

  // Matching by origin (not exact URL) means an already-open app just gets
  // focused and navigated, rather than spawning a duplicate tab.
  const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
  for (const client of windows) {
    if (new URL(client.url).origin !== target.origin || !("focus" in client)) continue;
    await client.focus();
    if ("navigate" in client && client.url !== target.href) await client.navigate(target.href);
    return;
  }
  if (self.clients.openWindow) await self.clients.openWindow(target.href);
}

// The session ended: the server refused the request for want of a sign-in.
class SignedOut extends Error {}

// One JMAP request with the browser's own sign-in, the same as the app's (ADR-073
// section 3). Returns the responses by call id. A method the server refused is absent.
async function jmap(calls) {
  const res = await fetch("/jmap", {
    method: "POST",
    credentials: "same-origin",
    // A redirect is a sign-in page in front of the server, never an answer.
    redirect: "manual",
    headers: { "Content-Type": "application/json", Accept: "application/json" },
    body: JSON.stringify({
      using: ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail", "urn:mailroom:desk"],
      methodCalls: calls,
    }),
  });
  if (res.type === "opaqueredirect" || res.status === 401 || res.status === 403) throw new SignedOut();
  if (!res.ok) throw new Error(`jmap: ${res.status}`);
  const out = {};
  for (const [name, result, id] of (await res.json()).methodResponses) {
    if (name !== "error") out[id] = result;
  }
  return out;
}

// Archives one message as the app's Archive does: a move to Archive, and marked read
// with it when the user has that on. It asks where the message is first, so that a
// second press, or a press on something moved since, changes nothing.
//
// Returns "done", "handled" (no longer in the Inbox), or "gone" (there is no such
// message for whoever is signed in now). Throws when it could not be done.
async function archive(id) {
  const now = await jmap([
    ["Email/get", { ids: [id], properties: ["id", "mailboxIds", "keywords"] }, "message"],
    ["Mailbox/get", { ids: null, properties: ["id", "role"] }, "boxes"],
    ["DeskPreferences/get", { ids: null }, "prefs"],
  ]);
  if (!now.message || !now.boxes) throw new Error("jmap: no answer");
  const message = now.message.list[0];
  if (!message) return "gone";
  const box = (role) => now.boxes.list.find((m) => m.role === role)?.id;
  const inbox = box("inbox");
  const archiveBox = box("archive");
  if (!inbox || !message.mailboxIds[inbox]) return "handled";
  if (!archiveBox) throw new Error("no Archive folder");

  const patch = { [`mailboxIds/${archiveBox}`]: true };
  // Absent reads as on, as in the app (actions.ts archiveMarksRead).
  const marksRead = now.prefs?.list?.[0]?.archiveMarksRead !== false;
  if (marksRead && !message.keywords?.$seen) patch["keywords/$seen"] = true;
  const { set } = await jmap([["Email/set", { update: { [id]: patch } }, "set"]]);
  if (!set?.updated || !(id in set.updated)) throw new Error("jmap: not archived");
  return "done";
}

async function archiveFromNotification(notification) {
  const { ref, url, said } = notification.data;
  // Says what happened in the place where the user pressed. No buttons: pressing
  // it opens the message.
  const say = (body) =>
    self.registration.showNotification(notification.title, {
      body,
      tag: notification.tag,
      data: { url },
      icon: ICON,
      badge: ICON,
    });
  try {
    if ((await archive(ref)) === "handled") await say(said.handled);
  } catch (err) {
    // Not queued for later: an archive that happens hours afterwards would surprise.
    if (err instanceof SignedOut) await openApp("/");
    else await say(said.failed);
  }
}

self.addEventListener("notificationclick", (event) => {
  const { notification, action } = event;
  notification.close();

  const data = notification.data ?? {};
  if (data.ref && action === "archive") {
    event.waitUntil(archiveFromNotification(notification));
    return;
  }
  // Reply sends nothing by itself: it opens the message with a reply to it. Any
  // action this worker does not know opens what the notification is about.
  const url = data.ref && action === "reply" ? `/#/inbox?m=${data.ref}&compose=reply:${data.ref}` : text(data.url);
  event.waitUntil(openApp(url));
});
