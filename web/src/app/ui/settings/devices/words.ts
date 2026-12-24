// SPDX-License-Identifier: AGPL-3.0-only

// How Activity and Signed-in devices name a device, in the reader's language,
// from the facts the server sends (#450).

import { t } from "../../../i18n";

/** "Firefox on Linux". The names are products and stay as they are; null is a
 * browser the server did not recognize. */
export function browserWords(browser: string | null, system: string | null | undefined): string {
  if (!browser) return t("devices.unknownBrowser");
  return system ? t("devices.browserOn", { browser, system }) : browser;
}

/** "Mailroom for iPhone on Kitchen iPad"; null is a device the app gave no name. */
export function appOnDeviceWords(app: string, device: string | null): string {
  return t("devices.appLabel", { app, device: device ?? t("devices.unnamed") });
}

const PLATFORMS = new Set(["ios", "android", "macos", "windows", "linux"]);

/** A platform code as its maker writes it, or null when there is nothing to name
 * ("other"). A code this app does not know is shown as sent. */
export function platformWords(code: string | undefined): string | null {
  if (!code || code === "other") return null;
  return PLATFORMS.has(code) ? t(`server.app.platform.${code}` as Parameters<typeof t>[0]) : code;
}
