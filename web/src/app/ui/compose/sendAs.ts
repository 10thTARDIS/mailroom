// SPDX-License-Identifier: AGPL-3.0-only

// WHEN GMAIL WILL SEND AS SOMEONE ELSE (ADR-047 §8, #3).
//
// Verified live: an SMTP message whose From is not one of the Gmail account's
// configured "Send mail as" addresses has its From REWRITTEN to the account's
// own address. The person chooses `alias@example.com` here, and the recipient
// sees `you@example.com` — a different sender than the one they thought they
// were being. Mailroom has no way to read Gmail's verified send-as list (it
// is not part of IMAP or SMTP, and reading it needs a Gmail API scope Mailroom
// does not hold), so it cannot tell a verified alias from an unverified one.
//
// THE SAFE DEFAULT, DECIDED: WARN FOR EVERY FROM THAT DIFFERS from the Gmail
// account's own address. A warning that is sometimes unnecessary (the alias IS
// set up in Gmail) costs one line and a way to dismiss it by understanding it;
// a silent rewrite costs the person their sender's identity. The line says how
// to tell which case this is.
//
// It applies only to a Gmail OAuth account (profile "gmail", auth "oauth2"),
// where the From really is rewritten by Gmail's SMTP; a Gmail address used
// through an app password goes the same way in practice but its account row
// carries no verified address to compare against, so nothing is claimed for it.

import type { Account } from "@mailroom/client-core/jmap";

export interface SendAsWarning {
  /** The address Gmail will actually send from. */
  account: string;
  /** The address the person chose. */
  alias: string;
}

/**
 * The warning to show before Send, or null when there is nothing to say.
 *
 * `fromAddress` is the address compose will send as (for a catch-all, what the
 * person has typed); `record` is the Account of the chosen identity, or null
 * until `Account/get` has answered, in which case nothing is claimed.
 */
export function gmailSendAsWarning(
  fromAddress: string,
  record: Pick<Account, "providerProfile" | "authKind" | "authAddress"> | null | undefined,
): SendAsWarning | null {
  if (!record || record.providerProfile !== "gmail" || record.authKind !== "oauth2") return null;
  const account = (record.authAddress ?? "").trim();
  const alias = fromAddress.trim();
  // Without the account's address there is no sentence to write, and a
  // half-typed catch-all address (`@domain`, or `name@`) is not an alias yet.
  const at = alias.indexOf("@");
  if (account === "" || at < 1 || at === alias.length - 1) return null;
  if (alias.toLowerCase() === account.toLowerCase()) return null;
  return { account, alias };
}
