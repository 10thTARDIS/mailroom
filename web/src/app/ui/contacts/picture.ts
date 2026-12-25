// SPDX-License-Identifier: AGPL-3.0-only

// A chosen picture as a small JPEG, made in the browser (#343): so anything the
// browser shows can be chosen, and what the file says of the place it was taken
// never leaves the device.

/** Twice what the server keeps, so that it has something to scale down. */
export const PICTURE_SIDE = 1024;

/** The size that fits in a square of `most`, never larger than it was. */
export function fitted(width: number, height: number, most = PICTURE_SIDE): { width: number; height: number } {
  const by = Math.min(1, most / Math.max(width, height));
  return { width: Math.max(1, Math.round(width * by)), height: Math.max(1, Math.round(height * by)) };
}

/** Null when the browser can't show it. */
export async function asJpeg(file: Blob): Promise<Blob | null> {
  let bitmap: ImageBitmap;
  try {
    // Upright, as the camera meant it.
    bitmap = await createImageBitmap(file, { imageOrientation: "from-image" });
  } catch {
    return null;
  }
  try {
    const { width, height } = fitted(bitmap.width, bitmap.height);
    const canvas = document.createElement("canvas");
    canvas.width = width;
    canvas.height = height;
    const to = canvas.getContext("2d");
    if (to === null) return null;
    to.fillStyle = "#fff"; // JPEG has no transparency
    to.fillRect(0, 0, width, height);
    to.imageSmoothingQuality = "high";
    to.drawImage(bitmap, 0, 0, width, height);
    return await new Promise((done) => canvas.toBlob(done, "image/jpeg", 0.92));
  } finally {
    bitmap.close();
  }
}
