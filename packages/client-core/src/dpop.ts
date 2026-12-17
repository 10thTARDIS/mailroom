// SPDX-License-Identifier: AGPL-3.0-only

// DPOP PROOFS ON THE DEVICE (ADR-062 section 7, RFC 9449).
//
// A device bound to a key proves, on every request and at the token endpoint,
// that it holds that key: a short JWT signed by it, naming the request's method
// and URL, a fresh id, the time, and (for a resource request) the hash of the
// access token. The key lives in the platform's secure hardware and the package
// never sees it: the app passes a DpopSigner (host.ts) that signs with it.
//
// No attestation of any kind is asked for (ADR-062): any runtime that can hold an
// ES256 key can bind, an alternative operating system included.

import type { DpopPublicJwk, DpopSigner, Random } from "./host";

/** What a proof is for. */
export interface DpopProofRequest {
  /** The HTTP method, any case. */
  method: string;
  /** The absolute request URL. Its query and fragment are left out of the proof
   * (RFC 9449 section 4.2). */
  url: string;
  /** For a resource request: the access token the request carries (`ath`). */
  accessToken?: string;
  /** At the token endpoint: the server's current nonce, once it has given one. */
  nonce?: string;
  /** The clock in milliseconds (tests). */
  now?: number;
  /** Randomness for the proof id; the platform CSPRNG. */
  random?: Random;
}

/** The proof's `htu`: the URL without its query and fragment. */
export function proofTarget(url: string): string {
  const cut = url.search(/[?#]/);
  return cut < 0 ? url : url.slice(0, cut);
}

/** Bytes as unpadded base64url. */
export function base64url(bytes: Uint8Array): string {
  let bin = "";
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]!);
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

type Subtle = { digest(alg: string, data: Uint8Array): Promise<ArrayBuffer> };

/** SHA-256 of `data`: the signer's own when it has one (a runtime without WebCrypto),
 * otherwise WebCrypto's. */
async function sha256(signer: DpopSigner, data: Uint8Array): Promise<Uint8Array> {
  if (signer.sha256) return signer.sha256(data);
  const subtle = (globalThis as { crypto?: { subtle?: Subtle } }).crypto?.subtle;
  if (!subtle) throw new Error("DPoP needs SHA-256: give the signer a sha256 method on a runtime without WebCrypto");
  return new Uint8Array(await subtle.digest("SHA-256", data));
}

/** `ath`: the base64url SHA-256 of the access token. */
export async function accessTokenHash(signer: DpopSigner, accessToken: string): Promise<string> {
  return base64url(await sha256(signer, new TextEncoder().encode(accessToken)));
}

function proofID(random?: Random): string {
  if (random) return random.uuid().replace(/[^A-Za-z0-9_-]/g, "");
  const c = (globalThis as { crypto?: { randomUUID?: () => string } }).crypto;
  if (typeof c?.randomUUID === "function") return c.randomUUID().replace(/-/g, "");
  throw new Error("no source of randomness for the DPoP proof id");
}

/** A DPoP proof for one request, signed by `signer`: the value of the `DPoP` header. */
export async function createDpopProof(signer: DpopSigner, req: DpopProofRequest): Promise<string> {
  const payload: Record<string, unknown> = {
    jti: proofID(req.random),
    htm: req.method.toUpperCase(),
    htu: proofTarget(req.url),
    iat: Math.floor((req.now ?? Date.now()) / 1000),
  };
  if (req.accessToken !== undefined) payload.ath = await accessTokenHash(signer, req.accessToken);
  if (req.nonce !== undefined && req.nonce !== "") payload.nonce = req.nonce;
  return signer.sign({ typ: "dpop+jwt", alg: "ES256", jwk: publicJwk(signer.jwk()) }, payload);
}

/** Only the public members of the signer's key, whatever it returned: a JWK
 * exported with its private part (`d`) must never reach a header that is sent to
 * the server with every request. */
export function publicJwk(k: DpopPublicJwk): DpopPublicJwk {
  if (k.kty !== "EC" || k.crv !== "P-256" || typeof k.x !== "string" || typeof k.y !== "string") {
    throw new Error("the DPoP key must be an EC P-256 key");
  }
  return { kty: "EC", crv: "P-256", x: k.x, y: k.y };
}
