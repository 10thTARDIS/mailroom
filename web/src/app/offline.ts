// SPDX-License-Identifier: AGPL-3.0-only

// The browser's half of offline reading (ADR-059): where the cache lives, and
// the environment its prefetching asks about. core/ stays DOM-free; everything
// that touches `indexedDB`, `navigator` or `document` is here.
//
// ONE MIRROR FOR THE APP. State, sign-out and Settings all need the same one:
// a second instance would have its own idea of whether it is enabled.

import { OfflineCache } from "@mailroom/client-core/host";
import { OFFLINE_WIPE_KEY, OfflineMirror, beginWipe } from "@mailroom/client-core/host";
import type { MirrorEnv } from "@mailroom/client-core/host";
import type { MailStore } from "@mailroom/client-core/sync";

let hiddenSince: number | null = null;

function watchVisibility(): void {
  if (typeof document === "undefined") return;
  const update = (): void => {
    hiddenSince = document.visibilityState === "hidden" ? (hiddenSince ?? Date.now()) : null;
  };
  update();
  document.addEventListener("visibilitychange", update);
}

/** `navigator.connection.saveData`, where the browser has it. */
export function saveDataRequested(): boolean {
  const c = (navigator as { connection?: { saveData?: boolean } }).connection;
  return c?.saveData === true;
}

export const browserEnv: Partial<MirrorEnv> = {
  online: () => (typeof navigator === "undefined" ? true : navigator.onLine !== false),
  saveData: () => (typeof navigator === "undefined" ? false : saveDataRequested()),
  hiddenForMs: () => (hiddenSince === null ? 0 : Date.now() - hiddenSince),
};

function indexedDbOrNull(): IDBFactory | null {
  try {
    // Touching `indexedDB` can itself throw (some private windows).
    return typeof indexedDB === "undefined" ? null : indexedDB;
  } catch {
    return null;
  }
}

let mirror: OfflineMirror | null = null;
let mirrorStore: MailStore | null = null;

/** The app's mirror, created on first use for `store`. */
export function offlineMirror(store: MailStore, idb?: IDBFactory | null): OfflineMirror {
  // A second store (React StrictMode runs a memo twice in development) gets a
  // mirror of its own and the first is disposed, never two writers.
  if (mirror && mirrorStore !== store) {
    mirror.dispose();
    mirror = null;
  }
  if (!mirror) {
    watchVisibility();
    mirrorStore = store;
    mirror = new OfflineMirror({
      cache: new OfflineCache(idb === undefined ? indexedDbOrNull() : idb),
      store,
      storage: window.localStorage,
      env: browserEnv,
    });
  }
  return mirror;
}

/** The mirror if the app has made one. Sign-out and Settings use this. */
export function currentOfflineMirror(): OfflineMirror | null {
  return mirror;
}

function sleep(ms: number): Promise<"timeout"> {
  return new Promise((r) => setTimeout(() => r("timeout"), ms));
}

/**
 * Empties the cache for sign-out, and never lets a slow or broken database keep
 * mail past the session. Always resolves, within roughly `timeoutMs` + 500 ms.
 *
 * Every path, in this order:
 *   1. the pending-wipe marker is written and OFFLINE_USER_KEY removed
 *      (synchronous, storage only), so even if everything below hangs the NEXT
 *      start finishes the wipe before it restores or renders anything;
 *   2. the clear runs (outside any queue of cache work);
 *   3. if it has not finished in `timeoutMs`, the database is DELETED outright.
 */
export async function clearOfflineCacheNow(timeoutMs = 1500, idb?: IDBFactory | null): Promise<void> {
  const m = mirror;
  if (m) {
    const first = await Promise.race([m.clearAll().then(() => "done" as const), sleep(timeoutMs)]);
    if (first === "timeout") await Promise.race([m.forceDelete(), sleep(500)]);
    return;
  }
  // The app never started a mirror (the sign-out page was reached directly):
  // clear anyway, so sign-out never leaves mail behind.
  try {
    beginWipe(window.localStorage);
    const cache = new OfflineCache(idb === undefined ? indexedDbOrNull() : idb);
    const finish = (ok: boolean): void => {
      if (ok) window.localStorage.removeItem(OFFLINE_WIPE_KEY);
    };
    const first = await Promise.race([cache.clearAll().then((ok) => (finish(ok), "done" as const)), sleep(timeoutMs)]);
    if (first === "timeout") await Promise.race([cache.deleteDatabase().then(finish), sleep(500)]);
  } catch {
    /* nothing to clear */
  }
}
