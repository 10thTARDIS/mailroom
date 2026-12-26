// SPDX-License-Identifier: AGPL-3.0-only
// Takes the place of ../../scenarios/browser.ts in a runtime that is not Node. helper.mjs
// does the part of sign-in that happens in the system browser.
import { p256 } from "@noble/curves/p256";
import { sha256 as sha } from "@noble/hashes/sha256";
import type { DpopSigner } from "@mailroom/client-core/host";
import { env } from "./env";

const A = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
function b64url(b: Uint8Array): string {
  let o = "";
  for (let i = 0; i < b.length; i += 3) {
    const n = (b[i]! << 16) | ((b[i + 1] ?? 0) << 8) | (b[i + 2] ?? 0);
    o += A[(n >> 18) & 63]! + A[(n >> 12) & 63]! + (i + 1 < b.length ? A[(n >> 6) & 63]! : "") + (i + 2 < b.length ? A[n & 63]! : "");
  }
  return o;
}
const sha256 = (d: Uint8Array): Uint8Array => sha(d);
// Not secret: a test key, made from Math.random so that no runtime needs a CSPRNG for the harness itself.
const randomBytes = (n: number): Uint8Array => Uint8Array.from({ length: n }, () => Math.floor(Math.random() * 256));
/** A key in memory, where an app uses the secure hardware of the phone. */
export async function webCryptoSigner(): Promise<DpopSigner> {
  const key = randomBytes(32); key[0] = 1;
  const pub = p256.getPublicKey(key, false);
  const jwk = { kty: "EC", crv: "P-256", x: b64url(pub.slice(1, 33)), y: b64url(pub.slice(33)) };
  const enc = (o: unknown) => b64url(new TextEncoder().encode(JSON.stringify(o)));
  return {
    jwk: () => jwk,
    async sign(h, p) { const i = enc(h) + "." + enc(p); return i + "." + b64url(p256.sign(sha(new TextEncoder().encode(i)), key).toCompactRawBytes()); },
    async sha256(d) { return sha256(d); },
  };
}

export const newAttemptId = (): string => b64url(randomBytes(24));

export async function authorizeCode(deviceName: string): Promise<{ code: string; verifier: string }> {
  const r = await fetch(`${env.codeUrl}/code?name=${encodeURIComponent(deviceName)}`);
  if (!r.ok) throw new Error(`the sign-in helper answered ${r.status}`);
  return (await r.json()) as { code: string; verifier: string };
}
