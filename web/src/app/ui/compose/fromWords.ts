// SPDX-License-Identifier: AGPL-3.0-only

// The words for why an address is the sending address. The reasons themselves are
// client-core's (sendingAddress.ts).

import type { FromReason } from "@mailroom/client-core/mail";
import type { MessageKey } from "../../i18n";

export const FROM_REASON_KEY: Readonly<Record<FromReason, MessageKey>> = {
  replyingHere: "compose.from.reason.replyingHere",
  primary: "compose.from.reason.primary",
  catchAll: "compose.from.reason.catchAll",
  disabled: "compose.from.reason.disabled",
};

/** The long form, for the sentence under the From line (not the row's word). */
export const FROM_SENTENCE_KEY: Readonly<Record<FromReason, MessageKey>> = {
  replyingHere: "compose.from.becauseReplying",
  primary: "compose.from.primary",
  catchAll: "compose.from.catchAll",
  disabled: "compose.from.disabled",
};
