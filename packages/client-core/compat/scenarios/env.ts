// SPDX-License-Identifier: AGPL-3.0-only
// What the script tells the suite about the world it started. Every value is
// required: a missing one is a configuration error, never a silent default that
// points the suite somewhere it was not meant to go.
function need(name: string): string {
  const v = process.env[name];
  if (!v) throw new Error(`${name} is not set: run this suite through scripts/client-core-compat.sh`);
  return v;
}

export const env = {
  /** The server's public origin (also the OAuth issuer). */
  origin: need("COMPAT_ORIGIN"),
  clientId: need("COMPAT_CLIENT_ID"),
  redirectUri: need("COMPAT_REDIRECT_URI"),
  /** The SMTP sink's HTTP side, which lists what it received. */
  sinkUrl: need("COMPAT_SINK_URL"),
  /** "1" when the server can send in this setup; anything else skips the send scenario loudly. */
  send: process.env.COMPAT_SEND !== "0",
  /** Probe switch: the suite is expected to FAIL (see the script's --probe). */
  probe: process.env.COMPAT_PROBE ?? "",
};
