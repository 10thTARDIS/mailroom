// SPDX-License-Identifier: AGPL-3.0-only

// RUNS AT THE END (AND AT BOTH ENDS), IN LINEAR TIME.
//
// `s.replace(/\/+$/, "")` and `s.replace(/\s+$/, "")` read as linear but are not:
// on a long run of the character that does NOT reach the end ("////…/x"), the
// engine retries the run from every starting position and the work is quadratic.
// Inside the web app that was harmless; client-core is a library an app calls
// with its own input (a server origin typed by the user, a rule name), so the
// trailing trims here walk back from the end once instead.

/** `s` without its trailing "/" characters. */
export function trimTrailingSlashes(s: string): string {
  let end = s.length;
  while (end > 0 && s.charCodeAt(end - 1) === 47 /* "/" */) end--;
  return end === s.length ? s : s.slice(0, end);
}

/** `s` without trailing whitespace, by the same definition `\s` uses (it is
 * `String.prototype.trimEnd`, which is linear). */
export function trimTrailingSpace(s: string): string {
  return s.trimEnd();
}

/** `s` without any of the characters of `chars` at either end. */
export function trimChars(s: string, chars: string): string {
  let start = 0;
  let end = s.length;
  while (start < end && chars.includes(s.charAt(start))) start++;
  while (end > start && chars.includes(s.charAt(end - 1))) end--;
  return s.slice(start, end);
}
