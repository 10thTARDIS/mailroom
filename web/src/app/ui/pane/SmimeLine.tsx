// SPDX-License-Identifier: AGPL-3.0-only

// What the reader says about an S/MIME message (#431). Silent for every other
// message. The words are the user's to rely on, so none of them claims a check:
// Mailroom does not check S/MIME signatures or open S/MIME mail. There is no
// check mark, no signer's name and no trust color here, on purpose. The form and
// the signature part come from core/smime.ts, under test.

import type { JSX } from "react";

import { smimeNotice } from "@mailroom/client-core/mail";
import type { EmailBodyPart, SmimeInfo } from "@mailroom/client-core/jmap";
import { stripBidiControls } from "@mailroom/client-core/mail";
import { t } from "../../i18n";
import { useApp } from "../../state";
import { BlobNotice, GuardedBlobLink, useBlobGuard } from "../blobGuard";

export function SmimeLine({
  email,
}: {
  email: { smime?: SmimeInfo | null; attachments?: EmailBodyPart[] };
}): JSX.Element | null {
  const { client } = useApp();
  const guard = useBlobGuard();
  const notice = smimeNotice(email.smime);
  if (!notice) return null;

  // The signature is listed here, as the signature, not among the attachments.
  const sig = notice.signaturePartId
    ? (email.attachments ?? []).find((p) => p.partId === notice.signaturePartId && p.blobId)
    : undefined;
  const sigName = sig ? stripBidiControls(sig.name ?? "") || "smime.p7s" : "";

  return (
    <div className="smime-line">
      <p role="status">{t(`thread.smime.${notice.form}`)}</p>
      {sig?.blobId ? (
        <p className="smime-signature">
          {t("thread.smime.signatureFile")}{" "}
          <GuardedBlobLink
            guard={guard}
            href={client.blobUrl(sig.blobId, sigName, sig.type)}
            download={sigName}
            risky={sig.riskyType}
          >
            {sigName}
          </GuardedBlobLink>
        </p>
      ) : null}
      <BlobNotice notice={guard.notice} guard={guard} />
    </div>
  );
}
