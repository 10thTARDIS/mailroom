// SPDX-License-Identifier: AGPL-3.0-only

// What the reading pane says about an S/MIME message (#431). Kept out of the JSX
// and under test, the same split as signatureNotice and encryptionNotice.
//
// ⚠ THERE IS NO "VERIFIED" HERE, AND ITS ABSENCE IS THE DESIGN. Mailroom does
// not check S/MIME signatures and does not open S/MIME mail. The form is the
// sender's own label, so no state below carries a signer, a fingerprint, a trust
// level or a check mark. A new state that did would be a claim nothing checked.

import type { EmailBodyPart, SmimeInfo } from "./jmap/types";

export type SmimeNotice = {
  form: "signed" | "encrypted" | "opaqueSigned";
  /** The partId of the signature part (smime.p7s) to list as the signature
   * instead of as an ordinary attachment; null when there is none. */
  signaturePartId: string | null;
};

/** The notice for one message, or null when it shows no S/MIME form. A form this
 * client does not know says nothing rather than something it cannot back. */
export function smimeNotice(smime: SmimeInfo | null | undefined): SmimeNotice | null {
  if (!smime) return null;
  if (smime.form !== "signed" && smime.form !== "encrypted" && smime.form !== "opaqueSigned") return null;
  return {
    form: smime.form,
    signaturePartId: smime.form === "signed" && smime.signaturePartId ? smime.signaturePartId : null,
  };
}

/** The attachments without the S/MIME signature part, which the notice lists as
 * the signature. Everything else, including smime.p7m, stays as it is. */
export function withoutSmimeSignature<T extends Pick<EmailBodyPart, "partId">>(
  parts: T[],
  smime: SmimeInfo | null | undefined,
): T[] {
  const id = smimeNotice(smime)?.signaturePartId;
  if (!id) return parts;
  return parts.filter((p) => p.partId !== id);
}
