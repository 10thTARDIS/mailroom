// SPDX-License-Identifier: AGPL-3.0-only

// UNSUBSCRIBE DETECTION, SURFACED (#58, matrix §6).
//
// Most of the mail in a typical mailbox carries List-Unsubscribe,
// so this is not a corner case — it is a control that belongs on two thirds of what
// arrives, which is exactly why it must be honest about what it does.
//
// WHAT THIS DOES NOT DO. It never unsubscribes on its own. There are three routes:
//
//   * ONE-CLICK (RFC 8058, ADR-070), when the server says the message offers it: the
//     server sends one request to the sender. The question names the sender, the
//     host, and the signing domain when it is another one's, and what came of it is said here. The app never sees the address.
//   * The LINK is opened by the user's own browser in a new tab. Not fetched by the app,
//     not fetched by the server; `noopener noreferrer` so the opened page can neither
//     reach back into this window nor be told where it was opened from.
//   * The MAILTO is sent through the ordinary compose path from the user's own identity,
//     which is the same door every other outgoing message uses.
//
// IT ASKS FIRST, and the confirmation is not ceremony. Clicking unsubscribe confirms to
// the sender that the address is live and being read, which for a sender who did not have
// consent in the first place is worth more than the unsubscribe. A user is entitled to
// know that before they press it, in the same spirit as the remote-content banner
// (§2.3) saying what loading an image reveals.

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { JSX } from "react";

import type { UnsubscribeCheck } from "@mailroom/client-core/jmap";
import { keyDateLong, stripBidiControls } from "@mailroom/client-core/mail";
import type { EffectiveEmail } from "@mailroom/client-core/sync";
import { useApp, useMailState } from "../state";
import { t } from "../i18n";
import { Untrusted } from "./settings/apikeys/Untrusted";

/** An address the question can name: one word, with a plain domain, not too long. An
 * address can be a whole sentence in quotes, or a domain in look-alike letters. */
const PLAIN_ADDRESS = /^[^\s"<>@]{1,64}@[A-Za-z0-9.-]{1,100}$/;

/** The question. The sender's address is a stranger's text, so it is isolated. */
function Ask({ sender, host, signer }: { sender: string | undefined; host: string; signer: string | null }): JSX.Element {
  const named = sender !== undefined && PLAIN_ADDRESS.test(stripBidiControls(sender)) ? sender : null;
  const words = named ? t("unsubscribe.oneClick.ask", { host }) : t("unsubscribe.oneClick.askUnnamed", { host });
  const at = words.indexOf("{sender}");
  return (
    <>
      {named && at >= 0 ? (
        <>
          {words.slice(0, at)}
          <Untrusted text={named} />
          {words.slice(at + "{sender}".length)}
        </>
      ) : (
        words
      )}
      {signer ? ` ${t("unsubscribe.oneClick.signer", { signer })}` : null}
    </>
  );
}

/** One-click for one message: what the server offered, then what came of it. */
function OneClick({
  email,
  check,
  onAnswer,
}: {
  email: EffectiveEmail;
  check: UnsubscribeCheck & { host: string };
  onAnswer: () => void;
}): JSX.Element {
  const { client } = useApp();
  const [last, setLast] = useState(check.lastRequest);
  const [sending, setSending] = useState(false);
  const [result, setResult] = useState<string | null>(null);
  const said = useRef<HTMLParagraphElement>(null);
  const { host } = check;

  // The button goes away with the answer, so focus moves to what it says.
  useEffect(() => {
    if (result === null) return;
    said.current?.focus();
    onAnswer();
  }, [result, onAnswer]);

  const send = async (): Promise<void> => {
    setSending(true);
    const r = await client.unsubscribeSend(email.id, host, last?.id);
    setSending(false);
    if (r === null) {
      setResult(t("unsubscribe.oneClick.unknown"));
    } else if (r.sent && r.request) {
      const { outcome } = r.request;
      setResult(
        outcome === "accepted" || outcome === "refused" || outcome === "unreachable"
          ? t(`unsubscribe.oneClick.${outcome}`, { host })
          : t("unsubscribe.oneClick.unknown"),
      );
    } else if (r.reason === "alreadySent" && r.request) {
      // Sent from another tab or device since this was opened: say so and ask.
      setLast(r.request);
    } else {
      setResult(t(r.reason === "notVerified" ? "unsubscribe.oneClick.notVerified" : "unsubscribe.oneClick.notSent"));
    }
  };

  return (
    <div className="unsubscribe-oneclick">
      <p role="status" tabIndex={-1} ref={said}>
        {result ??
          (last
            ? t(`unsubscribe.oneClick.earlier.${last.outcome in EARLIER ? last.outcome : "pending"}`, {
                host,
                date: keyDateLong(last.at),
              })
            : <Ask sender={email.from?.[0]?.email} host={host} signer={check.signer} />)}
      </p>
      {result === null ? (
        <button type="button" className="button button-primary" disabled={sending} onClick={() => void send()}>
          {t(sending ? "unsubscribe.sending" : last ? "unsubscribe.oneClick.again" : "unsubscribe.oneClick.send")}
        </button>
      ) : null}
    </div>
  );
}

const EARLIER = { accepted: true, refused: true, unreachable: true, pending: true };

export function UnsubscribePanel({ email }: { email: EffectiveEmail }): JSX.Element | null {
  // A panel is reused for another message in places. What was asked and answered
  // about one must never show on the next.
  return <Panel key={email.id} email={email} />;
}

function Panel({ email }: { email: EffectiveEmail }): JSX.Element | null {
  const { actions, client, pushToast } = useApp();
  const state = useMailState();
  const [confirming, setConfirming] = useState(false);
  const [sending, setSending] = useState(false);

  const [check, setCheck] = useState<UnsubscribeCheck | null>(null);
  // Once a request was made there is nothing left to cancel.
  const [answered, setAnswered] = useState(false);
  const markAnswered = useCallback(() => setAnswered(true), []);

  // Asked once the person opens the panel. Until the answer, and without one, the
  // other two routes are there as before.
  useEffect(() => {
    if (!confirming) return;
    let live = true;
    void client.unsubscribeCheck(email.id).then((c) => {
      if (live) setCheck(c);
    });
    return () => {
      live = false;
    };
  }, [client, confirming, email.id]);
  const oneClick = check?.oneClick && check.host ? { ...check, host: check.host } : null;

  // WHICH ADDRESS THE UNSUBSCRIBE COMES FROM decides whether it works at all: a list
  // keyed on the alias it mails will not recognize a request from a different address
  // (spec §5's alias model). So it is the address this message was DELIVERED TO where
  // we know that, and a concrete identity otherwise.
  const from = useMemo(() => {
    if (email.deliveredTo) return email.deliveredTo;
    const concrete = Object.values(state.identities).find((i) => i.enabled && !i.isWildcard);
    return concrete?.email ?? "";
  }, [email.deliveredTo, state.identities]);

  const unsub = email.unsubscribe;
  // Absent, or present with neither route usable: no control. The server already
  // refused everything it could not vouch for, so there is nothing to fall back to
  // and nothing to apologize for — a message with no unsubscribe has none.
  if (!unsub || (unsub.url === "" && !unsub.email)) return null;

  const sendUnsubscribeMail = async (): Promise<void> => {
    if (!unsub.email || from === "") return;
    setSending(true);
    const ok = await actions.sendMessage({
      from: { name: null, email: from },
      to: [{ name: null, email: unsub.email.to }],
      // The subject is the sender's token, carried verbatim. Editing it would
      // produce a message that arrives and does nothing.
      subject: unsub.email.subject,
      text: unsub.email.body || t("unsubscribe.defaultBody"),
    });
    setSending(false);
    setConfirming(false);
    // A queued request is neither sent nor lost (#62), and this surface in
    // particular must not overstate: the user is deciding whether they are now
    // unsubscribed.
    if (ok) {
      pushToast({
        kind: "info",
        message: t(ok.queued ? "unsubscribe.queued" : "unsubscribe.sent"),
      });
    }
  };

  return (
    <div className="unsubscribe-panel">
      {!confirming ? (
        <button
          type="button"
          className="button button-quiet"
          aria-expanded={false}
          onClick={() => setConfirming(true)}
        >
          {t("unsubscribe.open")}
        </button>
      ) : (
        <div className="unsubscribe-confirm" role="group" aria-label={t("unsubscribe.open")}>
          {/* Said before the click, not after: an unsubscribe is a reply, and a
              reply tells the sender the address is real. */}
          <p className="field-hint">{t("unsubscribe.explain")}</p>

          {oneClick ? (
            <>
              <OneClick email={email} check={oneClick} onAnswer={markAnswered} />
              <p className="field-hint">{t("unsubscribe.other")}</p>
            </>
          ) : null}

          {unsub.url ? (
            <>
              {/* A real anchor, not a scripted window.open: the user can see where it
                  goes, middle-click it, or copy it — and the app never navigates on
                  their behalf. The host is shown separately because the URL itself is
                  usually an opaque token nobody can read. */}
              <a
                className="button button-quiet"
                href={unsub.url}
                target="_blank"
                rel="noopener noreferrer"
                onClick={() => setConfirming(false)}
              >
                {t("unsubscribe.openLink", { host: hostOf(unsub.url) })}
              </a>
            </>
          ) : null}

          {/* The mail route needs an address to send FROM. With no usable identity
              there is nothing to offer rather than a button that would fail — and the
              link route, if there is one, still works. */}
          {unsub.email && from !== "" ? (
            <button
              type="button"
              className="button button-quiet"
              disabled={sending}
              onClick={() => void sendUnsubscribeMail()}
            >
              {sending
                ? t("unsubscribe.sending")
                : t("unsubscribe.sendMail", { to: unsub.email.to })}
            </button>
          ) : null}

          <button type="button" className="button-quiet" onClick={() => setConfirming(false)}>
            {t(answered ? "action.close" : "action.cancel")}
          </button>
        </div>
      )}
    </div>
  );
}

/** The host of an already-validated https URL, for display.
 *
 * The server guaranteed a parseable https URL with a host and no userinfo, so this cannot
 * mislead — but it still cannot throw, because a display helper that throws would take
 * the whole reading pane down over a label. */
function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}
