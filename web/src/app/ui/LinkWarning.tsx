// SPDX-License-Identifier: AGPL-3.0-only

// THE LINK WARNING PAGE (ADR-063 section 7, #319): where a link the server
// judged worth a warning lands, instead of the destination.
//
// WHAT THIS PAGE IS NOT. It is not a dialog over the message and not script in
// the sandboxed frame (the frame's one script stays the height reporter). It
// never redirects, has no countdown, and takes no address from its own URL:
// the container (routes/GoRoute.tsx) reads the destination out of the user's
// own message, so this page can only ever show a link that message holds.
//
// THE TWO CONTROLS. "Back to the message" is the default (focused on load,
// and Escape does it); "Open <domain> anyway" is an ordinary anchor to the real
// address with rel="noopener noreferrer" and no referrer, so following it is
// the user's own, deliberate click.

import { useEffect, useRef, useState } from "react";
import type { JSX } from "react";

import type { LinkEntry } from "@mailroom/client-core/jmap";
import { stripBidiControls } from "@mailroom/client-core/mail";
import { t } from "../i18n";
import type { MessageKey } from "../i18n";

/** Second-level labels under a two-letter country code that make a three-label
 * registrable domain (`example.co.uk`). The server knows the real public suffix
 * list; this is only for the emphasis, and a miss emphasises one label too few
 * or too many of the same host, never a different host. */
const SECOND_LEVEL = new Set(["co", "com", "org", "net", "gov", "edu", "ac", "or", "ne", "go", "gob", "nom"]);

/** The part of a host to emphasise: its registrable domain, approximately. An
 * IP address or a single label is returned whole. */
export function emphasisedDomain(host: string): { prefix: string; domain: string } {
  const h = host.replace(/\.$/, "");
  if (/^[\d.]+$/.test(h) || h.includes(":") || !h.includes(".")) return { prefix: "", domain: h };
  const labels = h.split(".");
  const last = labels[labels.length - 1] ?? "";
  const second = labels[labels.length - 2] ?? "";
  const take = labels.length >= 3 && last.length === 2 && SECOND_LEVEL.has(second) ? 3 : 2;
  const domain = labels.slice(-take).join(".");
  const prefix = labels.slice(0, -take).join(".");
  return { prefix: prefix ? `${prefix}.` : "", domain };
}

/** The host as it travels on the wire (`xn--` labels), from the real address, or
 * null when it cannot be read. */
function wireHost(href: string): string | null {
  try {
    return new URL(href).hostname;
  } catch {
    return null;
  }
}

/** Only http and https are ever offered. The server keeps no other scheme, and
 * the check is repeated here because this control is the one that navigates. */
function isWebAddress(href: string): boolean {
  try {
    const p = new URL(href).protocol;
    return p === "https:" || p === "http:";
  } catch {
    return false;
  }
}

const REASONS: Record<string, MessageKey> = {
  userinfo: "go.reason.userinfo",
  lookalikeKnown: "go.reason.lookalikeKnown",
  textMismatch: "go.reason.textMismatch",
  confusableHost: "go.reason.confusableHost",
  punycode: "go.reason.punycode",
  ipLiteral: "go.reason.ipLiteral",
  insecure: "go.reason.insecure",
};

/** The reasons to list: every finding, the ones that stopped the link first, once
 * each. A signal this client does not know gets a generic line rather than none. */
export function reasonKeys(entry: LinkEntry): MessageKey[] {
  const ordered = [...entry.findings].sort(
    (a, b) => Number(b.strength === "warn") - Number(a.strength === "warn"),
  );
  const out: MessageKey[] = [];
  for (const f of ordered) {
    const key = REASONS[f.signal] ?? "go.reason.unknown";
    if (!out.includes(key)) out.push(key);
  }
  return out;
}

export function LinkWarning({
  entry,
  state,
  onBack,
}: {
  /** The link, or null when it could not be found. */
  entry: LinkEntry | null;
  /** `error`: the message could not be read right now, which is not "not found". */
  state: "found" | "missing" | "error";
  onBack: () => void;
}): JSX.Element {
  const backRef = useRef<HTMLButtonElement | null>(null);
  const [copied, setCopied] = useState(false);

  // The default action is the safe one: focus lands on Back, so Enter or Space
  // on arrival leaves, and the destination takes a deliberate Tab and press.
  useEffect(() => {
    backRef.current?.focus();
  }, [state]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent): void => {
      if (e.key === "Escape" && !e.defaultPrevented) {
        e.preventDefault();
        onBack();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onBack]);

  if (state !== "found" || !entry || !isWebAddress(entry.href)) {
    return (
      <main className="go-page" id="go-page">
        <h1 className="go-heading">
          {state === "error" ? t("go.error.heading") : t("go.missing.heading")}
        </h1>
        <p className="go-lead">{state === "error" ? t("go.error.body") : t("go.missing.body")}</p>
        <div className="go-actions">
          <button ref={backRef} type="button" className="button button-primary" onClick={onBack}>
            {t("go.back")}
          </button>
        </div>
      </main>
    );
  }

  const shown = stripBidiControls(entry.host);
  const wire = wireHost(entry.href);
  const wireDiffers = wire !== null && wire.toLowerCase() !== shown.toLowerCase();
  const { prefix, domain } = emphasisedDomain(shown);
  const address = stripBidiControls(entry.href);
  const reasons = reasonKeys(entry);

  const copy = (): void => {
    void navigator.clipboard?.writeText(entry.href).then(
      () => setCopied(true),
      () => setCopied(false),
    );
  };

  return (
    <main className="go-page" id="go-page" aria-labelledby="go-heading">
      <h1 className="go-heading" id="go-heading">
        {t("go.heading")}
      </h1>
      <p className="go-lead">{t("go.lead")}</p>

      <p className="go-destination" dir="ltr">
        <span className="go-destination-label">{t("go.opensLabel")}</span>{" "}
        <span className="go-host">
          {prefix}
          <strong className="go-domain">{domain}</strong>
        </span>
      </p>
      {wireDiffers ? (
        <p className="go-wire" dir="ltr">
          {t("go.wireForm", { host: wire })}
        </p>
      ) : null}

      <h2 className="go-subheading" id="go-address-heading">
        {t("go.addressHeading")}
      </h2>
      <p className="go-url" dir="ltr" aria-labelledby="go-address-heading">
        <code>{address}</code>
      </p>

      <h2 className="go-subheading" id="go-why-heading">
        {t("go.whyHeading")}
      </h2>
      <ul className="go-reasons" aria-labelledby="go-why-heading">
        {reasons.map((k) => (
          <li key={k}>{t(k)}</li>
        ))}
      </ul>

      <div className="go-actions">
        <button ref={backRef} type="button" className="button button-primary" onClick={onBack}>
          {t("go.back")}
        </button>
        <a
          className="button button-quiet"
          href={entry.href}
          rel="noopener noreferrer"
          referrerPolicy="no-referrer"
        >
          {t("go.openAnyway", { domain })}
        </a>
        <button type="button" className="button button-quiet" onClick={copy}>
          {t("go.copy")}
        </button>
      </div>
      <p className="go-copied" role="status">
        {copied ? t("go.copied") : ""}
      </p>
    </main>
  );
}
