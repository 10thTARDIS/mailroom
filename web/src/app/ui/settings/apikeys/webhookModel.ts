// SPDX-License-Identifier: AGPL-3.0-only

// The words and checks behind a key's webhooks (#373, ADR-076). Pure functions, no DOM.
//
// The server's own refusals are written for developers and stay English
// (docs/server-text.md), so a refusal is worded here from its type and property.

import type { ApiKey, Webhook, WebhookAttempt, WebhookSettings, WebhooksCapability } from "@mailroom/client-core/jmap";
import { t } from "../../../i18n";
import type { MessageKey } from "../../../i18n";

/** The events, when the capability does not list them. */
const FALLBACK_EVENTS: readonly string[] = ["mail.received", "mail.changed", "mail.deleted"];

export function offeredEvents(cap: WebhooksCapability | null): string[] {
  return cap?.events && cap.events.length > 0 ? [...cap.events] : [...FALLBACK_EVENTS];
}

/** A key limited to some accounts is not told about deleted messages: nothing is left
 * that says which account they were in. */
export function eventAllowed(event: string, key: Pick<ApiKey, "accountIds">): boolean {
  return event !== "mail.deleted" || key.accountIds === null;
}

function known(prefix: string, value: string, other: MessageKey, params: Record<string, string> = {}): string {
  const key = `${prefix}.${value}` as MessageKey;
  const text = t(key, params);
  return text === key ? t(other, { value, ...params }) : text;
}

/** An event in words; the raw name for one this client does not know. */
export function eventLabel(event: string): string {
  return known("webhooks.event", event, "webhooks.event.other");
}

export interface StateWords {
  text: string;
  warn: boolean;
}

export function stateWords(w: Pick<Webhook, "state" | "offReason" | "paused">): StateWords {
  if (w.state === "new") return { text: t("webhooks.state.new"), warn: true };
  if (w.state === "off") {
    if (w.offReason === "failures") return { text: t("webhooks.state.failures"), warn: true };
    if (w.offReason === "gone") return { text: t("webhooks.state.gone"), warn: true };
    return { text: t("webhooks.state.off"), warn: false };
  }
  return w.paused ? { text: t("webhooks.state.paused"), warn: true } : { text: t("webhooks.state.on"), warn: false };
}

/** What became of a request: "Accepted (204)", or why not. */
export function resultText(a: Pick<WebhookAttempt, "accepted" | "reason" | "status">): string {
  const status = a.status === null ? "" : String(a.status);
  if (a.accepted) return t("webhooks.result.accepted", { status });
  return known("webhooks.result", a.reason ?? "", "webhooks.result.other", { status });
}

export interface WebhookForm {
  name: string;
  url: string;
  events: readonly string[];
  includeDetails: boolean;
}

export type FormProblem = "name" | "url" | "events";

/** The first thing that is missing or wrong, or null. The server decides about the address
 * itself: only it knows which hosts it connects to. */
export function formProblem(f: WebhookForm): FormProblem | null {
  const name = f.name.trim();
  if (name === "" || [...name].length > 100) return "name";
  let u: URL;
  try {
    u = new URL(f.url.trim());
  } catch {
    return "url";
  }
  if ((u.protocol !== "https:" && u.protocol !== "http:") || u.username !== "" || u.password !== "" || f.url.includes("#")) return "url";
  return f.events.length === 0 ? "events" : null;
}

/** What an edit changes. An empty object: nothing. */
export function changedSettings(f: WebhookForm, was: Webhook): WebhookSettings {
  const out: WebhookSettings = {};
  if (f.name.trim() !== was.name) out.name = f.name.trim();
  if (f.url.trim() !== was.url) out.url = f.url.trim();
  if ([...f.events].sort().join() !== [...was.events].sort().join()) out.events = [...f.events];
  if (f.includeDetails !== was.includeDetails) out.includeDetails = f.includeDetails;
  return out;
}

export function webhookRefusalText(
  error: { type: string; properties?: readonly string[] | null },
  cap: WebhooksCapability | null,
): string {
  switch (error.type) {
    case "transport":
      return t("apiKeys.error.transport");
    case "alreadyExists":
      return t("webhooks.error.nameTaken");
    case "notFound":
      return t("webhooks.error.missing");
    case "forbidden":
      return t("webhooks.error.tooMany", { key: cap?.maxPerKey ?? 5, user: cap?.maxPerUser ?? 10 });
    case "invalidProperties": {
      const p = error.properties?.[0];
      if (p === "url" || p === "name" || p === "events") return t(`webhooks.problem.${p}`);
      if (p === "apiKeyId") return t("webhooks.error.key");
      break;
    }
  }
  return t("apiKeys.error.generic", { type: error.type });
}
