// SPDX-License-Identifier: AGPL-3.0-only

// What the package asks of the runtime for itself. Not part of the published interface.

import { onOrigin } from "./host";
import type { Random, ServerOrigin } from "./host";

/** 128 random bits or more as URL-safe characters: from the host's `Random`, else from
 * the platform. Null when there is no secure source at all, and never a weak value.
 * `getRandomValues` alone is what React Native apps usually add. */
export function randomId(random?: Random): string | null {
  if (random) return random.uuid().replace(/[^A-Za-z0-9_-]/g, "");
  const c = (globalThis as { crypto?: { randomUUID?: () => string; getRandomValues?: (a: Uint8Array) => Uint8Array } }).crypto;
  if (typeof c?.randomUUID === "function") return c.randomUUID().replace(/-/g, "");
  if (typeof c?.getRandomValues !== "function") return null;
  let hex = "";
  for (const b of c.getRandomValues(new Uint8Array(16))) hex += b.toString(16).padStart(2, "0");
  return hex;
}

/** Throws when a transport followed a redirect it was told to refuse and the answer
 * came from another server. What was sent cannot be taken back, but the other server's
 * answer is not taken for the configured one's. */
export function refuseRedirected(res: Response, origin: ServerOrigin): Response {
  if (res.redirected || (res.url && !onOrigin(res.url, origin))) {
    throw new Error("refused: the answer came through a redirect, which this transport should not have followed");
  }
  return res;
}
