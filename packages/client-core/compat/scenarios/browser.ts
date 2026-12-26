// SPDX-License-Identifier: AGPL-3.0-only
// The parts of the suite that need Node: the browser half of sign-in, and a key made
// with WebCrypto. A run in another runtime replaces this file (../runtimes).
import { createHash, randomBytes } from "node:crypto";
import type { DpopSigner } from "@mailroom/client-core/host";
import { env } from "./env";

const b64url = (b: Buffer): string => b.toString("base64url");

export function pkcePair(): { verifier: string; challenge: string } {
  const verifier = b64url(randomBytes(32));
  return { verifier, challenge: b64url(createHash("sha256").update(verifier).digest()) };
}

/** A random value of the shape the refresh grant demands (16 to 128 URL-safe characters). */
export function newAttemptId(): string {
  return b64url(randomBytes(24));
}

/** The browser half of sign-in: authorize, consent, and the code from the
 * redirect, with the PKCE verifier that redeems it. */
export async function authorizeCode(deviceName: string): Promise<{ code: string; verifier: string }> {
  const { verifier, challenge } = pkcePair();
  const authorize = new URL("/oauth/authorize", env.origin);
  for (const [k, v] of Object.entries({
    response_type: "code",
    client_id: env.clientId,
    redirect_uri: env.redirectUri,
    code_challenge: challenge,
    code_challenge_method: "S256",
    state: "compat-state",
    resource: `${env.origin}/jmap`,
    device_name: deviceName,
    platform: "ios",
  })) {
    authorize.searchParams.set(k, v);
  }
  const page = await fetch(authorize, { redirect: "manual" });
  const html = await page.text();
  if (page.status !== 200) throw new Error(`authorize: HTTP ${page.status}: ${html.slice(0, 300)}`);
  const requestId = /name="request" value="([^"]+)"/.exec(html)?.[1];
  if (!requestId) throw new Error(`authorize: no consent request id in the page: ${html.slice(0, 300)}`);

  // The approve POST is what a browser sends: a form post from the server's own origin.
  const approve = await fetch(new URL("/oauth/consent", env.origin), {
    method: "POST",
    redirect: "manual",
    headers: {
      "Content-Type": "application/x-www-form-urlencoded",
      Origin: env.origin,
      "Sec-Fetch-Site": "same-origin",
    },
    body: new URLSearchParams({ request: requestId, action: "approve" }),
  });
  if (approve.status !== 303) throw new Error(`consent: HTTP ${approve.status}: ${(await approve.text()).slice(0, 300)}`);
  const loc = new URL(approve.headers.get("location") ?? "", env.redirectUri);
  const code = loc.searchParams.get("code");
  if (!code) throw new Error(`consent redirected to ${loc.toString()}, which has no code`);
  if (loc.searchParams.get("state") !== "compat-state") throw new Error("the redirect lost the state parameter");
  if (loc.searchParams.get("iss") !== env.origin) throw new Error(`the redirect names issuer ${loc.searchParams.get("iss")}`);
  return { code, verifier };
}

/** A WebCrypto ES256 key standing in for the platform's secure key. */
export async function webCryptoSigner(): Promise<DpopSigner> {
  const enc = (o: unknown) => Buffer.from(JSON.stringify(o)).toString("base64url");
  const pair = (await crypto.subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, false, ["sign", "verify"])) as CryptoKeyPair;
  const jwk = (await crypto.subtle.exportKey("jwk", pair.publicKey)) as { kty: string; crv: string; x: string; y: string };
  return {
    jwk: () => jwk,
    async sign(header: Record<string, unknown>, payload: Record<string, unknown>) {
      const input = enc(header) + "." + enc(payload);
      const sig = await crypto.subtle.sign({ name: "ECDSA", hash: "SHA-256" }, pair.privateKey, new TextEncoder().encode(input));
      return input + "." + Buffer.from(sig).toString("base64url");
    },
  };
}
