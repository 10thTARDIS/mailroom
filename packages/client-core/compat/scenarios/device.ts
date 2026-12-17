// SPDX-License-Identifier: AGPL-3.0-only
// The device every scenario signs in as, and the one rule about which sign-in it
// runs (ADR-061 section 4, ADR-062 section 7):
//
//   CLIENT_CORE_COMPAT_KIND=current   the package under test is this tree's own.
//       The device comes from the package's createDeviceAuth + redeemCode with a
//       WebCrypto DPoP signer: the sign-in code an app ships, bound to a key. A
//       missing export is a FAILURE here, never a skip.
//   CLIENT_CORE_COMPAT_KIND=previous  a released package, which may predate
//       createDeviceAuth. The hand-written BearerDevice (signin.ts) signs in, and
//       a block that needs a missing export is skipped, by name, and said so.
import * as host from "@mailroom/client-core/host";
import type { AuthProvider, AuthRequest, DpopSigner } from "@mailroom/client-core/host";
import { env } from "./env";
import { authorizeCode, BearerDevice, refreshGrant, signIn, type RefreshOutcome } from "./signin";

/** The exports the current package must have for the suite to mean anything. */
export const REQUIRED_EXPORTS = ["createDeviceAuth", "createDpopProof", "fetchTransport", "authorizedFetch", "MemoryStorage"] as const;

export function missingExports(): string[] {
  const have = host as unknown as Record<string, unknown>;
  return REQUIRED_EXPORTS.filter((n) => typeof have[n] !== "function");
}

/**
 * The one gate for "this package lacks a thing the block needs". On the current
 * package it THROWS (so the test is red); on a previous one it reports the skip by
 * name on stderr and returns true so the caller can skip.
 */
export function skipOnPrevious(what: string, missing: boolean): boolean {
  if (!missing) return false;
  if (env.kind === "current") {
    throw new Error(`the current package no longer exports what "${what}" needs: that is a failure, not a skip`);
  }
  console.warn(`SKIPPED (previous release lacks the export): ${what}`);
  return true;
}

/** What a scenario sees of a signed-in device, whichever sign-in made it. */
export interface Device extends AuthProvider {
  readonly kind: "package" | "handwritten";
  /** The Authorization scheme its requests carry. */
  readonly scheme: "Bearer" | "DPoP";
  readonly access: string | null;
  readonly refresh: string | null;
  /** Replaces the stored access token (the suite uses it to make one go stale). */
  setAccess(token: string): void;
  /** The refresh requests this device has sent, with their attempt ids. */
  readonly refreshes: { attemptId: string; outcome: string }[];
  /** One raw refresh request, as the device itself would make it (a proof included). */
  rawRefresh(refreshToken: string, attemptId: string | null): Promise<RefreshOutcome & { status: number | null }>;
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

type Stored = { accessToken: string; accessExpiresAt: number; refreshToken: string; tokenType?: "Bearer" | "DPoP" } | null;
type DeviceAuthLike = AuthProvider & { redeemCode(g: { code: string; codeVerifier: string; redirectUri: string }): Promise<void> };
type CreateDeviceAuth = (opts: Record<string, unknown>) => DeviceAuthLike;

/** A device made by the package's own createDeviceAuth, bound to a DPoP key. */
class PackageDevice implements Device {
  readonly kind = "package" as const;
  readonly scheme = "DPoP" as const;
  readonly mode = "bearer" as const;
  readonly refreshes: { attemptId: string; outcome: string }[] = [];
  private stored: Stored = null;
  private auth!: DeviceAuthLike;

  private constructor(private readonly signer: DpopSigner) {}

  static async signIn(deviceName: string): Promise<PackageDevice> {
    const create = (host as unknown as { createDeviceAuth?: CreateDeviceAuth }).createDeviceAuth;
    if (typeof create !== "function") throw new Error("createDeviceAuth is not exported by the package under test");
    const d = new PackageDevice(await webCryptoSigner());
    const inner = host.fetchTransport();
    // Record the refresh requests the package makes (their attempt ids), without
    // changing what is sent.
    const transport: host.HttpTransport = {
      fetch: async (url, init) => {
        const res = await inner.fetch(url, init);
        if (init?.method === "POST" && new URL(url).pathname === "/oauth/token" && typeof init.body === "string") {
          const form = new URLSearchParams(init.body);
          if (form.get("grant_type") === "refresh_token") {
            d.refreshes.push({ attemptId: form.get("attempt_id") ?? "", outcome: res.ok ? "ok" : `http ${res.status}` });
          }
        }
        return res;
      },
    };
    d.auth = create({
      transport,
      origin: env.origin,
      clientId: env.clientId,
      store: { load: () => d.stored, save: (t: Stored) => void (d.stored = t), clear: () => void (d.stored = null) },
      signer: d.signer,
      onSignedOut: () => undefined,
    });
    const { code, verifier } = await authorizeCode(deviceName);
    await d.auth.redeemCode({ code, codeVerifier: verifier, redirectUri: env.redirectUri });
    if (d.stored?.tokenType !== "DPoP") throw new Error(`the device was not bound to its key at sign-in (token type ${d.stored?.tokenType})`);
    return d;
  }

  get access(): string | null {
    return this.stored?.accessToken ?? null;
  }
  get refresh(): string | null {
    return this.stored?.refreshToken ?? null;
  }
  setAccess(token: string): void {
    if (this.stored) this.stored = { ...this.stored, accessToken: token };
  }
  headers(request?: AuthRequest): Promise<Record<string, string>> {
    return this.auth.headers(request);
  }
  onUnauthorized(): Promise<"retry" | "signedOut"> {
    return this.auth.onUnauthorized();
  }
  rawRefresh(refreshToken: string, attemptId: string | null): ReturnType<Device["rawRefresh"]> {
    const url = new URL("/oauth/token", env.origin).toString();
    return refreshGrant(refreshToken, attemptId, (nonce) =>
      host.createDpopProof(this.signer, { method: "POST", url, nonce }),
    );
  }
}

/**
 * Signs a device in. Current package: createDeviceAuth + redeemCode + DPoP (and a
 * missing export fails). Previous release: the hand-written flow.
 */
export async function newDevice(deviceName: string): Promise<Device> {
  if (env.kind === "current") {
    const gone = missingExports();
    if (gone.length > 0) throw new Error(`the current package does not export ${gone.join(", ")}`);
    return PackageDevice.signIn(deviceName);
  }
  return new BearerDevice(await signIn(deviceName));
}
