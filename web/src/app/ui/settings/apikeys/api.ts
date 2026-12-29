// SPDX-License-Identifier: AGPL-3.0-only

// What Settings → API keys asks of the server (#49), as one small interface,
// so the screens render against a fake in their tests and against the JMAP
// client here (the same shape as settings/keys/api.ts). Nothing here throws.
//
// ⚠ THE TOKEN passes through `create` exactly once, into the dialog that shows
// it. Nothing on this interface stores it, and `onCreated`-style callbacks
// elsewhere receive the key WITHOUT it (CreateKeyDialog.tsx).

import { useMemo } from "react";

import type {
  ApiKey,
  ApiKeyEvent,
  ApiKeySettings,
  ApiKeysCapability,
  Id,
  MethodErrorArgs,
  OAuthClient,
  PendingAction,
  SetError,
  SuppressedRefusal,
  Webhook,
  WebhookAttempt,
  WebhookSettings,
  WebhooksCapability,
} from "@mailroom/client-core/jmap";
import { useApp } from "../../../state";

export type Decision =
  | { ok: true; state: string; error: MethodErrorArgs | null }
  | { ok: false; error: SetError };

/** A key's webhooks (#373). */
export interface WebhooksApi {
  capability(): WebhooksCapability | null;
  list(): Promise<Webhook[] | null>;
  /** The signing secret is in the answer exactly once. */
  create(s: WebhookSettings): Promise<{ ok: true; webhook: Webhook; secret: string } | { ok: false; error: SetError }>;
  update(id: Id, s: WebhookSettings): Promise<{ ok: true; secret: string | null } | { ok: false; error: SetError }>;
  remove(id: Id): Promise<{ ok: true } | { ok: false; error: SetError }>;
  test(id: Id): Promise<{ ok: true; attempt: WebhookAttempt; state: string } | { ok: false; error: SetError }>;
  attempts(id: Id): Promise<WebhookAttempt[] | null>;
}

export interface ApiKeysApi {
  /** One object for the life of this one. Its capability() is null without webhooks. */
  webhooks: WebhooksApi;
  /** null: this server has no API keys (the capability is absent). */
  capability(): ApiKeysCapability | null;
  list(): Promise<ApiKey[] | null>;
  create(settings: ApiKeySettings): Promise<{ ok: true; key: ApiKey; token: string } | { ok: false; error: SetError }>;
  update(id: Id, patch: ApiKeySettings): Promise<{ ok: true } | { ok: false; error: SetError }>;
  revoke(id: Id): Promise<{ ok: true } | { ok: false; error: SetError }>;
  /** The apps registered by hand (null: could not ask). */
  clients(): Promise<OAuthClient[] | null>;
  createClient(name: string, redirectUris: readonly string[]): Promise<{ ok: true; client: OAuthClient } | { ok: false; error: SetError }>;
  deleteClient(id: string): Promise<{ ok: true } | { ok: false; error: SetError }>;
  /** Ends one connection (token family) of an app; the app stays. */
  endConnection(familyId: Id): Promise<{ ok: true } | { ok: false; error: SetError }>;
  events(keyId: Id): Promise<{ list: ApiKeyEvent[]; suppressedRefusals: SuppressedRefusal[] } | null>;
  pending(): Promise<PendingAction[] | null>;
  decide(id: Id, state: "approved" | "denied"): Promise<Decision>;
  /** Subjects of messages a held delete would move, by id, read IN THE
   * REQUEST'S OWN ACCOUNT (null: could not ask). */
  subjects(ids: readonly Id[], accountId: Id): Promise<Map<Id, string> | null>;
}

/** The most message subjects one held delete's card asks for. */
export const MAX_DELETE_SUBJECTS = 50;

export function useApiKeysApi(): ApiKeysApi {
  const { client } = useApp();
  return useMemo<ApiKeysApi>(
    () => ({
      webhooks: {
        capability: () => client.webhooksCapability(),
        list: () => client.webhooksGet(),
        create: (s) => client.webhookCreate(s),
        update: (id, s) => client.webhookUpdate(id, s),
        remove: (id) => client.webhookDelete(id),
        test: (id) => client.webhookTest(id),
        attempts: (id) => client.webhookAttempts(id),
      },
      capability: () => client.apiKeysCapability(),
      list: () => client.apiKeysGet(),
      create: (settings) => client.apiKeyCreate(settings),
      update: (id, patch) => client.apiKeyUpdate(id, patch),
      revoke: (id) => client.apiKeyRevoke(id),
      clients: () => client.oauthClientsGet(),
      createClient: (name, uris) => client.oauthClientCreate(name, uris),
      deleteClient: (id) => client.oauthClientDelete(id),
      endConnection: (familyId) => client.oauthFamilyEnd(familyId),
      events: (keyId) => client.apiKeyEvents(keyId),
      pending: () => client.pendingActionsGet(),
      decide: (id, state) => client.pendingActionDecide(id, state),
      subjects: async (ids, accountId) => {
        if (ids.length === 0) return new Map();
        try {
          const r = await client.emailGet({
            accountId,
            ids: ids.slice(0, MAX_DELETE_SUBJECTS) as Id[],
            properties: ["id", "subject"],
          });
          const out = new Map<Id, string>();
          for (const e of r.list) out.set(e.id, e.subject ?? "");
          return out;
        } catch {
          return null;
        }
      },
    }),
    [client],
  );
}
