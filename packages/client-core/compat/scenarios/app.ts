// SPDX-License-Identifier: AGPL-3.0-only
// An "app" assembled from the package's published entry points only, the way a
// native shell assembles it: Node's fetch behind an HttpTransport, a bearer
// AuthProvider, MemoryStorage for the store and the action queue, and the
// package's own fetchEventStream as the push factory.
import { JmapClient } from "@mailroom/client-core/jmap";
import { MemoryStorage, type HttpTransport } from "@mailroom/client-core/host";
import { MailActions, MailStore, StorageActionQueue, SyncEngine, fetchEventStream } from "@mailroom/client-core/sync";
import { env } from "./env";
import type { BearerDevice } from "./signin";

export interface SentRequest {
  method: string;
  url: string;
  /** The Authorization header the request carried, or null. */
  authorization: string | null;
  /** Whether the request asked for credentials (cookie mode does). */
  credentials: string | null;
}

/** Node's fetch, with an outage switch and a record of what went out. */
export class SimTransport implements HttpTransport {
  down = false;
  readonly sent: SentRequest[] = [];
  async fetch(url: string, init: RequestInit = {}): Promise<Response> {
    const headers = new Headers(init.headers as HeadersInit | undefined);
    this.sent.push({
      method: init.method ?? "GET",
      url,
      authorization: headers.get("authorization"),
      credentials: init.credentials ?? null,
    });
    if (this.down) throw new TypeError("fetch failed (simulated outage)");
    return globalThis.fetch(url, init);
  }
}

export interface App {
  transport: SimTransport;
  auth: BearerDevice;
  client: JmapClient;
  store: MailStore;
  queue: StorageActionQueue;
  sync: SyncEngine;
  actions: MailActions;
  errors: string[];
}

export function makeApp(auth: BearerDevice, opts: { push?: boolean; pollMs?: number } = {}): App {
  const transport = new SimTransport();
  const client = new JmapClient({ transport, auth, origin: env.origin });
  const store = new MailStore(new MemoryStorage());
  const queue = new StorageActionQueue(new MemoryStorage());
  const push = opts.push === false ? null : fetchEventStream(transport, auth, { origin: env.origin, retryMs: 500 });
  const sync = new SyncEngine(client, store, { push, pollMs: opts.pollMs ?? 10 * 60_000 });
  const errors: string[] = [];
  const actions = new MailActions(client, store, queue, sync, { onError: (m) => errors.push(m), onInfo: () => {} });
  return { transport, auth, client, store, queue, sync, actions, errors };
}

/** Polls `fn` until it returns a truthy value, or fails with `what` after `ms`. */
export async function waitFor<T>(what: string, fn: () => T | Promise<T>, ms = 20_000): Promise<NonNullable<T>> {
  const end = Date.now() + ms;
  let last: unknown;
  for (;;) {
    try {
      const v = await fn();
      if (v) return v as NonNullable<T>;
    } catch (e) {
      last = e;
    }
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}${last ? `: ${String(last)}` : ""}`);
    await new Promise((r) => setTimeout(r, 100));
  }
}
