// SPDX-License-Identifier: AGPL-3.0-only

// Proxied remote images are fetched and put into a message in client-core, for the web app
// and the phone app alike. The document of the web app's frame is made here.

import { inlineProxiedImages } from "@mailroom/client-core/mail";
import { messageDocument } from "./messageDocument";

export {
  failedImageCount,
  fetchAllowedImages,
  inlineProxiedImages,
  isProxyPath,
  loadProxiedImages,
  PROXIED_IMAGE_MAX_BYTES,
  PROXIED_IMAGES_BUDGET_BYTES,
  proxiedImageCount,
  proxiedImageRefs,
  type FetchedImage,
} from "@mailroom/client-core/mail";

/** The document handed to the message frame.
 *
 * ⚠ WITH THE PROXY ON IT IS ALWAYS BUILT WITH REMOTE CONTENT OFF, even for an
 * allowed message. Every image is a `data:` URL by then, so the frame needs —
 * and gets — the blocked policy (`img-src data:`), and nothing is restored for
 * it to fetch. `resolved` is null until the images have arrived; until then the
 * body is shown as it was, images still parked, rather than nothing.
 *
 * With the proxy off nothing changes: the parked URLs are the sender's own and
 * the browser fetches them, which is what "allow" has always meant there. */
export function messageFrameDocument(
  html: string,
  opts: {
    proxied: boolean;
    allowRemote: boolean;
    resolved: ReadonlyMap<string, string> | null;
    origin: string;
  },
): string {
  if (!opts.proxied) return messageDocument(html, opts.allowRemote, opts.origin);
  const body =
    opts.allowRemote && opts.resolved !== null ? inlineProxiedImages(html, opts.resolved) : html;
  return messageDocument(body, false, opts.origin);
}
