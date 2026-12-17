// SPDX-License-Identifier: AGPL-3.0-only
// What the script tells the suite about the world it started. Every value is
// required: a missing one is a configuration error, never a silent default that
// points the suite somewhere it was not meant to go.
function need(name: string): string {
  const v = process.env[name];
  if (!v) throw new Error(`${name} is not set: run this suite through scripts/client-core-compat.sh`);
  return v;
}

/**
 * Which package is under test (set by scripts/client-core-compat.sh per run):
 * "current" is the tree's own packed package, "previous" a released one the same
 * suite must keep working against. A skip because the package lacks something is
 * allowed ONLY for "previous"; on "current" a missing export is a failure.
 */
function kindOf(): "current" | "previous" {
  const v = need("CLIENT_CORE_COMPAT_KIND");
  if (v !== "current" && v !== "previous") throw new Error(`CLIENT_CORE_COMPAT_KIND must be "current" or "previous", not ${JSON.stringify(v)}`);
  return v;
}

export const env = {
  kind: kindOf(),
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
