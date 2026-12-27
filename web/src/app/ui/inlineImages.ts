// SPDX-License-Identifier: AGPL-3.0-only

// Inline (cid:) images are resolved in client-core, for the web app and the phone app
// alike. Reading a Blob needs a browser, so that is here.

export {
  collectCidParts,
  fetchableInlineRefs,
  normalizeCid,
  referencedCids,
  rewriteCidImages,
  type InlinePart,
} from "@mailroom/client-core/mail";

/** Reads a fetched image part as a `data:` URL. */
export function blobToDataUrl(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result as string);
    reader.onerror = () => reject(reader.error ?? new Error("inline image read failed"));
    reader.readAsDataURL(blob);
  });
}
