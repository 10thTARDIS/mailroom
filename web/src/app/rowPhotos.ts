// SPDX-License-Identifier: AGPL-3.0-only

// CONTACT PHOTOS IN THE MESSAGE LIST (#343, ADR-072 section 6). Off until the user
// turns it on, and off means nothing is asked of the server. When on, one read says
// which addresses have a photo, so a row costs nothing to look up.
//
// Kept in memory only: a photo of who writes to you is not left on the device.

import { useSyncExternalStore } from "react";

/** How long an answer is good for. Coming back to the tab asks again after it. */
export const ROW_PHOTOS_FRESH_MS = 10 * 60_000;

let on = false;
let photos: ReadonlyMap<string, string> = new Map();
let source: (() => Promise<Map<string, string>>) | null = null;
let readAt: number | null = null;
let asked = 0;
const listeners = new Set<() => void>();

function publish(next: ReadonlyMap<string, string>): void {
  photos = next;
  for (const l of listeners) l();
}

/** Reads again when it is on and the answer is old, or with `now` in any case. */
export function refreshRowPhotos(now = false): void {
  if (!on || source === null) return;
  if (!now && readAt !== null && Date.now() - readAt < ROW_PHOTOS_FRESH_MS) return;
  const mine = ++asked;
  readAt = Date.now();
  source().then(
    (m) => {
      if (mine === asked && on) publish(m);
    },
    () => {
      // What is on screen stays, and the next look asks again.
      if (mine === asked) readAt = null;
    },
  );
}

export function setRowPhotos(next: boolean): void {
  if (next === on) return;
  on = next;
  readAt = null;
  asked++;
  if (on) refreshRowPhotos();
  else if (photos.size > 0) publish(new Map());
}

/** Who to ask: the signed-in client, or null on the way out. */
export function connectRowPhotos(from: (() => Promise<Map<string, string>>) | null): void {
  source = from;
  readAt = null;
  asked++;
  if (from === null) publish(new Map());
  else refreshRowPhotos();
}

function subscribe(l: () => void): () => void {
  listeners.add(l);
  return () => listeners.delete(l);
}

/** The blobId of the photo of whoever has this address, or null. */
export function useRowPhoto(address: string | null | undefined): string | null {
  return useSyncExternalStore(subscribe, () => (address ? (photos.get(address.trim().toLowerCase()) ?? null) : null));
}
