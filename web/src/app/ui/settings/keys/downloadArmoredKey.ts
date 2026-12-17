// SPDX-License-Identifier: AGPL-3.0-only

// A browser file download. It lives in the web app, not in the client-core
// package, because it needs `document`, `Blob` and `URL.createObjectURL`
// (ADR-060 section 1).

/**
 * Save the wrapped key as a file, and leave nothing behind: the object URL is
 * revoked straight after the click, and the caller drops the text. `doc` is
 * injectable for tests.
 */
export function downloadArmoredKey(armored: string, fileName: string, doc: Document = document): void {
  const blob = new Blob([armored], { type: "application/pgp-keys" });
  const url = URL.createObjectURL(blob);
  try {
    const a = doc.createElement("a");
    a.href = url;
    a.download = fileName;
    a.rel = "noopener";
    a.style.display = "none";
    doc.body.appendChild(a);
    a.click();
    a.remove();
  } finally {
    URL.revokeObjectURL(url);
  }
}
