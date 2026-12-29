// SPDX-License-Identifier: AGPL-3.0-only

// Pure helpers for the Activity row (ADR-053): the words for an entry, the link
// it gets, and the filter arithmetic. No message content is ever involved: an
// entry names a message by id, and the link opens it where the viewer shows it.

import type { ActivityEntry, ActivityPage, ActivitySource } from "@mailroom/client-core/jmap";
import type { Route } from "../../../../core/routes";
import { keyDateLong } from "@mailroom/client-core/mail";
import { formatNumber } from "../../../format";
import { t, tCount } from "../../../i18n";
import { appOnDeviceWords, browserWords } from "../devices/words";

/** The filter groups, in display order. */
export const ACTIVITY_SOURCES: readonly ActivitySource[] = ["ai_tool", "decryption", "purge", "session", "bulk", "unsubscribe", "address_book", "ai_help"];

export function sourceLabel(s: ActivitySource): string {
  return t(`activity.source.${s}`);
}

/** What an entry says: a message-key and, where the sentence names something the
 * user (or a tool) typed, that name, to be rendered as isolated text. */
export interface EntryWords {
  /** The sentence with `{name}` where `name` goes. */
  template: string;
  name: string | null;
  tone: "plain" | "warn";
}

const REFUSAL_REASONS = new Set([
  "method",
  "session_only",
  "restriction",
  "arguments",
  "scope",
  "rate",
  "budget",
  "approval",
  "mass_delete",
  "mass_send",
  "pending_cap",
]);

const NAME = "{name}";

function withName(key: Parameters<typeof t>[0], params: Record<string, string | number> = {}): string {
  return t(key, { name: NAME, ...params });
}

/** The device an entry names, in the reader's language. A server before v2.2 sends
 * only `device`, in English, and that is shown as it is. */
function deviceWords(e: ActivityEntry): string {
  if (e.deviceKind === "browser") return browserWords(e.browser ?? null, e.system);
  // No app name: the device's record is gone.
  if (e.deviceKind === "app") return e.keyName ? appOnDeviceWords(e.keyName, e.deviceName ?? null) : t("activity.appDevice.unknown");
  return e.device ?? t(e.kind === "app_device" ? "activity.appDevice.unknown" : "activity.session.unknownDevice");
}

/** The sentence for one entry. Unknown outcomes fall back to a plain sentence
 * that still says which kind of thing it was, never to nothing. A key or rule
 * that no longer exists is named by a fixed phrase instead of its old name. */
export function entryWords(e: ActivityEntry): EntryWords {
  const key = e.keyName !== null && e.keyName !== "" ? e.keyName : t("activity.unnamedKey");
  switch (e.kind) {
    case "ai_tool": {
      const sentence = (k: Parameters<typeof t>[0], tone: "plain" | "warn" = "plain", params = {}): EntryWords => ({
        template: withName(k, params),
        name: key,
        tone,
      });
      switch (e.outcome) {
        case "denied": {
          const why =
            e.reason !== null && REFUSAL_REASONS.has(e.reason)
              ? t(`activity.reason.${e.reason}` as Parameters<typeof t>[0])
              : t("activity.reason.other");
          return sentence("activity.ai.denied", "warn", { why });
        }
        case "rate_limited":
          return sentence("activity.ai.rateLimited", "warn");
        case "over_budget":
          return sentence("activity.ai.overBudget", "warn");
        case "pending":
          return sentence("activity.ai.pending");
        case "approved":
          return sentence("activity.ai.approved");
        case "denied_by_user":
          return sentence("activity.ai.deniedByUser");
        case "expired":
          return sentence("activity.ai.expired");
        case "anomaly":
          return sentence("activity.ai.anomaly", "warn");
        default:
          return sentence("activity.ai.changed");
      }
    }
    case "ai_key": {
      const action = (e.method ?? "").replace(/^api_key\./, "");
      const known = ["create", "update", "revoke", "reactivate", "suspend", "pending.approve", "pending.deny", "family_revoke",
        "webhook_create", "webhook_update", "webhook_new_secret", "webhook_delete", "webhook_on", "webhook_off"];
      const k = (known.includes(action) ? `activity.key.${action}` : "activity.key.other") as Parameters<typeof t>[0];
      return { template: withName(k), name: key, tone: action === "suspend" || action === "webhook_off" ? "warn" : "plain" };
    }
    case "decryption": {
      const part = t(e.purpose === "attachment" ? "activity.decrypt.attachment" : "activity.decrypt.body");
      if (e.outcome === "failed") return { template: t("activity.decrypt.failed", { part }), name: null, tone: "warn" };
      const tail = (e.fingerprint ?? "").slice(-8);
      return { template: t("activity.decrypt.ok", { part, key: tail }), name: null, tone: "plain" };
    }
    case "purge":
      return { template: t("activity.purge"), name: null, tone: "plain" };
    case "sign_in":
      return { template: withName("activity.session.in"), name: deviceWords(e), tone: "plain" };
    case "sign_out": {
      const name = deviceWords(e);
      switch (e.outcome) {
        case "signed_out_elsewhere":
          return { template: withName("activity.session.outElsewhere"), name, tone: "plain" };
        case "refused":
          return { template: withName("activity.session.refused"), name, tone: "warn" };
        case "expired":
          return { template: withName("activity.session.expired"), name, tone: "plain" };
        default:
          return { template: withName("activity.session.out"), name, tone: "plain" };
      }
    }
    case "app_device": {
      // A first-party app (ADR-061 section 5); outcome is the event.
      const name = deviceWords(e);
      switch (e.outcome) {
        case "device.sign_in":
          return { template: withName("activity.appDevice.signIn"), name, tone: "plain" };
        case "device.sign_out":
          return { template: withName("activity.appDevice.signOut"), name, tone: "plain" };
        case "device.refresh_reuse":
          return { template: withName("activity.appDevice.reuse"), name, tone: "warn" };
        case "device.code_replay":
          return { template: withName("activity.appDevice.replay"), name, tone: "warn" };
        case "device.dpop_mismatch":
          return { template: withName("activity.appDevice.keyMismatch"), name, tone: "warn" };
        case "device.provider_refused":
          return { template: withName("activity.appDevice.refused"), name, tone: "warn" };
        default:
          return { template: withName("activity.appDevice.other"), name, tone: "plain" };
      }
    }
    case "placement": {
      const n = e.count ?? 0;
      const undo = e.outcome === "placement.backfill.undo";
      return { template: tCount(undo ? "activity.placement.undo" : "activity.placement.move", n), name: null, tone: "plain" };
    }
    case "learned_sender": {
      const name = !e.senderMissing && e.keyName ? e.keyName : t("activity.learnedSender.unnamed");
      switch (e.outcome) {
        case "learned_sender.trust":
          return { template: withName("activity.learnedSender.trust"), name, tone: "plain" };
        case "learned_sender.untrust":
          return { template: withName("activity.learnedSender.untrust"), name, tone: "plain" };
        default:
          return {
            template: withName(e.method === "domain" ? "activity.learnedSender.forget.domain" : "activity.learnedSender.forget"),
            name,
            tone: "plain",
          };
      }
    }
    case "unsubscribe": {
      // keyName is the sender and method the host the request went to.
      const name = e.keyName || t("activity.unsubscribe.unnamed");
      const host = e.method ?? "";
      switch (e.outcome) {
        case "accepted":
          return { template: withName("activity.unsubscribe.accepted", { host }), name, tone: "plain" };
        case "refused":
          return { template: withName("activity.unsubscribe.refused", { host }), name, tone: "warn" };
        case "unreachable":
          return { template: withName("activity.unsubscribe.unreachable", { host }), name, tone: "warn" };
        default:
          return { template: withName("activity.unsubscribe.pending", { host }), name, tone: "warn" };
      }
    }
    case "rule_apply": {
      const n = e.count ?? 0;
      const undo = e.outcome === "rule.apply_undo";
      return { template: tCount(undo ? "activity.rule.undo" : "activity.rule.apply", n, { name: NAME }), name: key, tone: "plain" };
    }
    case "ai_help": {
      // keyName is the language model. No tokens on a failure: it was never reached.
      const name = e.keyName ?? "";
      if (e.outcome === "failed" && e.tokens === 0) return { template: withName("activity.aiHelp.unreached"), name, tone: "warn" };
      const sent = tCount(e.purpose === "outside" ? "activity.aiHelp.outside" : "activity.aiHelp.local", e.count ?? 0, { name: NAME });
      const end =
        e.outcome === "ok"
          ? t("activity.aiHelp.used", { tokens: formatNumber(e.tokens ?? 0) })
          : t(e.outcome === "cancelled" ? "activity.aiHelp.cancelled" : "activity.aiHelp.noAnswer");
      return { template: `${sent} ${end}`, name, tone: e.outcome === "ok" || e.outcome === "cancelled" ? "plain" : "warn" };
    }
    case "lost_edit":
      return { template: withName("activity.lostEdit"), name: e.keyName || t("addressBooks.unnamed"), tone: "warn" };
    default:
      return { template: t("activity.unknown"), name: null, tone: "plain" };
  }
}

/** Where an entry's link goes, or null when the object is gone (or there was
 * none). A message opens in the mail view; a key opens its page; a rule opens
 * the rules list. */
export function entryLink(e: ActivityEntry): { route: Route; label: string } | null {
  const o = e.object;
  if (!o || !o.exists) return null;
  if (o.type === "Email") return { route: { page: "all", m: o.id }, label: t("activity.link.message") };
  if (o.type === "ApiKey") return { route: { page: "settings", section: "api-keys", apiKeyId: o.id }, label: t("activity.link.key") };
  if (o.type === "Rule") return { route: { page: "settings", section: "rules" }, label: t("activity.link.rule") };
  if (o.type === "Contact") return { route: { page: "contacts", id: o.id }, label: t("activity.link.contact") };
  return null;
}

/** The UTC range a pair of date inputs (yyyy-mm-dd, either may be empty) asks
 * for: since is the start of the first day, until the START of the day after the
 * last (the server's until is exclusive), so the last day is included whole. */
export function dateRange(from: string, to: string): { since?: string; until?: string } {
  const out: { since?: string; until?: string } = {};
  if (/^\d{4}-\d{2}-\d{2}$/.test(from)) out.since = `${from}T00:00:00Z`;
  if (/^\d{4}-\d{2}-\d{2}$/.test(to)) {
    const d = new Date(`${to}T00:00:00Z`);
    d.setUTCDate(d.getUTCDate() + 1);
    out.until = d.toISOString().replace(/\.\d{3}Z$/, "Z");
  }
  return out;
}

/** True when both bounds are set and cross, so the page says so instead of asking. */
export function rangeIsBackwards(from: string, to: string): boolean {
  return from !== "" && to !== "" && from > to;
}

/** The honest sentence about how far back the list can go, for the sources that
 * keep less than the others. Null when nothing needs saying. */
export function coverNote(page: Pick<ActivityPage, "covers">, selected: readonly ActivitySource[]): string | null {
  if (!selected.includes("session")) return null;
  const at = page.covers.session;
  if (!at) return null;
  return t("activity.cover.session", { date: keyDateLong(at) });
}
