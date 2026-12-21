// SPDX-License-Identifier: AGPL-3.0-only

// THE INCOMING READ-RECEIPT SETTING, SYNCED (#417). "Never" or "Ask me each time"
// is DeskPreferences.readReceiptPolicy, so a choice made on one device holds on
// every device and app. It used to live in this browser's storage.
//
// FAIL CLOSED. Anything but a server value of exactly "ask" is "never": the
// preferences not loaded yet, a server too old to send the field, a failed read,
// an unknown value. A receipt is a tracking signal, so "I could not tell" must
// never behave like "ask".

import type { DeskPreferences } from "@mailroom/client-core/jmap";

import { clearLegacyReceiptChoice, readLegacyReceiptChoice } from "./prefs";
import type { ReceiptPolicy } from "./prefs";

/** The effective policy for the loaded preferences (null or undefined while they
 *  have not loaded or could not be read). */
export function receiptPolicyOf(prefs: DeskPreferences | null | undefined): ReceiptPolicy {
  return prefs?.readReceiptPolicy === "ask" ? "ask" : "never";
}

/** The one-time migration rule: what to write to the server, or null for nothing.
 *  Only a local "ask" over a server still at the default "never" is written. It
 *  never overwrites a choice made elsewhere (server already "ask"), and a local
 *  "never" or no local value changes nothing. A server that sends no value is
 *  not known to be at the default, so nothing is written. */
export function legacyReceiptMigration(local: string | null, server: string | undefined): "ask" | null {
  return local === "ask" && server === "never" ? "ask" : null;
}

/** Run the migration against loaded preferences. Safe to call on every load: once
 *  the browser-local value is cleared there is nothing left to do. The local value
 *  is cleared only after the server has the setting (a write that succeeded, or
 *  nothing to write), so a failed write is retried on the next load rather than
 *  lost. A server that does not send the field leaves the local value alone, since
 *  it cannot hold the choice. */
export async function migrateLegacyReceiptChoice(
  prefs: DeskPreferences | null | undefined,
  write: (patch: { readReceiptPolicy: "ask" }) => Promise<boolean>,
): Promise<void> {
  if (!prefs || prefs.readReceiptPolicy === undefined) return;
  const local = readLegacyReceiptChoice();
  if (local === null) return;
  const toWrite = legacyReceiptMigration(local, prefs.readReceiptPolicy);
  if (toWrite !== null && !(await write({ readReceiptPolicy: toWrite }))) return;
  clearLegacyReceiptChoice();
}
