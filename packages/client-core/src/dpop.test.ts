// SPDX-License-Identifier: AGPL-3.0-only

// DPOP ON THE DEVICE (ADR-062 section 7): the proof's shape and signature, checked
// with a real ES256 key through WebCrypto; createDeviceAuth with a signer (bound at
// sign-in, a proof per request, the token endpoint's nonce retried once); and
// authorizedFetch telling the provider which request it is signing for.

import { describe, expect, it, vi } from "vitest";

import { createDeviceAuth, DeviceRefreshUnavailable, DeviceSignInRefused, type DeviceTokens } from "./deviceAuth";
import { accessTokenHash, base64url, createDpopProof, proofTarget } from "./dpop";
import { authorizedFetch, type AuthProvider, type AuthRequest, type DpopPublicJwk, type DpopSigner, type HttpTransport } from "./host";

const ORIGIN = "https://mail.example.com";
const NOW = 1_800_000_000_000;
const CLIENT = "https://apps.example.com/ios.json";

const enc = (o: unknown) => base64url(new TextEncoder().encode(JSON.stringify(o)));
const dec = (s: string): Record<string, unknown> => {
  const b = atob(s.replace(/-/g, "+").replace(/_/g, "/"));
  return JSON.parse(new TextDecoder().decode(Uint8Array.from(b, (c) => c.charCodeAt(0)))) as Record<string, unknown>;
};
const unb64 = (s: string) => Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));

/** A signer over a WebCrypto P-256 key, the way a web or test host would write
 * one. `leaky` returns the JWK WITH its private part, as a careless host might. */
async function webCryptoSigner(leaky = false): Promise<DpopSigner & { publicKey: CryptoKey }> {
  const pair = (await crypto.subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, true, ["sign", "verify"])) as CryptoKeyPair;
  const full = (await crypto.subtle.exportKey("jwk", leaky ? pair.privateKey : pair.publicKey)) as DpopPublicJwk;
  return {
    publicKey: pair.publicKey,
    jwk: () => full,
    async sign(header, payload) {
      const input = enc(header) + "." + enc(payload);
      const sig = await crypto.subtle.sign({ name: "ECDSA", hash: "SHA-256" }, pair.privateKey, new TextEncoder().encode(input));
      return input + "." + base64url(new Uint8Array(sig));
    },
  };
}

async function verified(proof: string, key: CryptoKey): Promise<boolean> {
  const [h, p, s] = proof.split(".");
  return crypto.subtle.verify({ name: "ECDSA", hash: "SHA-256" }, key, unb64(s!), new TextEncoder().encode(h + "." + p));
}

const parts = (proof: string) => {
  const [h, p] = proof.split(".");
  return { header: dec(h!), payload: dec(p!) };
};

let n = 0;
const random = { uuid: () => `id-${++n}-0123456789abcdef` };

describe("createDpopProof", () => {
  it("signs a proof the key verifies, naming the request without its query, the time and a fresh id", async () => {
    const signer = await webCryptoSigner();
    const proof = await createDpopProof(signer, { method: "post", url: `${ORIGIN}/jmap?using=x#frag`, now: NOW + 999, random });
    expect(await verified(proof, signer.publicKey)).toBe(true);
    const { header, payload } = parts(proof);
    expect(header).toMatchObject({ typ: "dpop+jwt", alg: "ES256" });
    expect(payload).toMatchObject({ htm: "POST", htu: `${ORIGIN}/jmap`, iat: NOW / 1000 });
    expect(payload.ath).toBeUndefined();
    expect(payload.nonce).toBeUndefined();
    const again = parts(await createDpopProof(signer, { method: "POST", url: `${ORIGIN}/jmap`, now: NOW, random }));
    expect(again.payload.jti).not.toBe(payload.jti);
  });

  it("carries the access token's hash and the nonce when given", async () => {
    const signer = await webCryptoSigner();
    const { payload } = parts(await createDpopProof(signer, { method: "GET", url: `${ORIGIN}/x`, accessToken: "mrd_tok", nonce: "n-1", now: NOW, random }));
    // RFC 9449 section 4.2: base64url(SHA-256(ASCII(token))), unpadded.
    const want = base64url(new Uint8Array(await crypto.subtle.digest("SHA-256", new TextEncoder().encode("mrd_tok"))));
    expect(payload.ath).toBe(want);
    expect(want).not.toMatch(/[=+/]/);
    expect(payload.nonce).toBe("n-1");
  });

  it("never puts the private key in the header, whatever the signer returns", async () => {
    const signer = await webCryptoSigner(true);
    expect((signer.jwk() as unknown as { d?: string }).d).toBeTruthy(); // the probe: the signer does leak it
    const { header } = parts(await createDpopProof(signer, { method: "GET", url: `${ORIGIN}/x`, now: NOW, random }));
    expect(Object.keys(header.jwk as object).sort()).toEqual(["crv", "kty", "x", "y"]);
  });

  it("refuses a key that is not EC P-256", async () => {
    const signer = await webCryptoSigner();
    const rsa = { ...signer, jwk: () => ({ kty: "RSA", crv: "", x: "", y: "" }) };
    await expect(createDpopProof(rsa, { method: "GET", url: `${ORIGIN}/x`, now: NOW, random })).rejects.toThrow(/P-256/);
  });

  it("uses the signer's own SHA-256 where it has one", async () => {
    const signer = await webCryptoSigner();
    const sha256 = vi.fn(async () => new Uint8Array([1, 2, 3]));
    expect(await accessTokenHash({ ...signer, sha256 }, "t")).toBe(base64url(new Uint8Array([1, 2, 3])));
    expect(sha256).toHaveBeenCalledOnce();
  });

  it("cuts the target at the first ? or #", () => {
    expect(proofTarget(`${ORIGIN}/a?b#c`)).toBe(`${ORIGIN}/a`);
    expect(proofTarget(`${ORIGIN}/a#b?c`)).toBe(`${ORIGIN}/a`);
    expect(proofTarget(`${ORIGIN}/a`)).toBe(`${ORIGIN}/a`);
  });
});

// ---- createDeviceAuth with a signer -------------------------------------------

type Sent = { url: string; body: string; headers: Record<string, string> };
const json = (body: unknown, status = 200, headers: Record<string, string> = {}) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });
const boundPair = (i: number, h: Record<string, string> = {}) =>
  json({ access_token: `mrd_${i}`, token_type: "DPoP", expires_in: 3600, refresh_token: `mrdr_${i}` }, 200, h);
const useNonce = (nonce?: string) =>
  json({ error: "use_dpop_nonce", error_description: "retry with the nonce" }, 400, nonce ? { "DPoP-Nonce": nonce } : {});

function transport(answers: Array<() => Response>, sent: Sent[]): HttpTransport {
  return {
    fetch: async (url, init) => {
      sent.push({ url, body: String(init?.body ?? ""), headers: { ...(init?.headers as Record<string, string>) } });
      const next = answers.shift();
      if (!next) throw new Error("unexpected request " + url);
      return next();
    },
  };
}
function memoryStore(initial: DeviceTokens | null) {
  let t = initial;
  return { load: () => t, save: (x: DeviceTokens) => (t = x), clear: () => (t = null), peek: () => t };
}

describe("createDeviceAuth with a signer", () => {
  it("binds at sign-in: a proof on the code grant, the nonce retry, and a DPoP pair stored", async () => {
    const signer = await webCryptoSigner();
    const sent: Sent[] = [];
    const store = memoryStore(null);
    const auth = createDeviceAuth({
      transport: transport([() => useNonce("nonce-1"), () => boundPair(1, { "DPoP-Nonce": "nonce-2" })], sent),
      origin: ORIGIN, clientId: CLIENT, store, onSignedOut: vi.fn(), signer, random, now: () => NOW,
    });
    await auth.redeemCode({ code: "c0de", codeVerifier: "v".repeat(43), redirectUri: "app.example:/cb" });
    expect(sent).toHaveLength(2);
    const body = new URLSearchParams(sent[1]!.body);
    expect(body.get("grant_type")).toBe("authorization_code");
    expect(body.get("code")).toBe("c0de");
    expect(body.get("redirect_uri")).toBe("app.example:/cb");
    const first = parts(sent[0]!.headers.DPoP!);
    const second = parts(sent[1]!.headers.DPoP!);
    expect(first.payload.nonce).toBeUndefined();
    expect(second.payload.nonce).toBe("nonce-1");
    expect(second.payload.jti).not.toBe(first.payload.jti); // a proof id is single-use
    expect(second.payload).toMatchObject({ htm: "POST", htu: `${ORIGIN}/oauth/token` });
    expect(second.payload.ath).toBeUndefined();
    expect(await verified(sent[1]!.headers.DPoP!, signer.publicKey)).toBe(true);
    expect(store.peek()).toMatchObject({ accessToken: "mrd_1", tokenType: "DPoP" });
    // No Authorization header at the token endpoint: the code or refresh token is the credential.
    expect(sent[1]!.headers.Authorization).toBeUndefined();
  });

  it("sends a bound token as DPoP with a proof for that very request", async () => {
    const signer = await webCryptoSigner();
    const store = memoryStore({ accessToken: "mrd_9", accessExpiresAt: NOW + 3_600_000, refreshToken: "mrdr_9", tokenType: "DPoP" });
    const auth = createDeviceAuth({ transport: transport([], []), origin: ORIGIN, clientId: CLIENT, store, onSignedOut: vi.fn(), signer, random, now: () => NOW });
    const h = await auth.headers({ method: "POST", url: `${ORIGIN}/jmap/?x=1` });
    expect(h.Authorization).toBe("DPoP mrd_9");
    const { payload } = parts(h.DPoP!);
    expect(payload).toMatchObject({ htm: "POST", htu: `${ORIGIN}/jmap/`, ath: await accessTokenHash(signer, "mrd_9") });
    expect(payload.nonce).toBeUndefined(); // resource requests need no nonce (ADR-062 section 4)
    expect(await verified(h.DPoP!, signer.publicKey)).toBe(true);
  });

  it("gives a bound token to no one who cannot say which request it is for", async () => {
    const signer = await webCryptoSigner();
    const store = memoryStore({ accessToken: "mrd_9", accessExpiresAt: NOW + 3_600_000, refreshToken: "mrdr_9", tokenType: "DPoP" });
    const auth = createDeviceAuth({ transport: transport([], []), origin: ORIGIN, clientId: CLIENT, store, onSignedOut: vi.fn(), signer, random, now: () => NOW });
    await expect(auth.headers()).rejects.toThrow(/request/);
  });

  it("keeps an unbound pair a plain bearer token, signer or not", async () => {
    const signer = await webCryptoSigner();
    const store = memoryStore({ accessToken: "mrd_u", accessExpiresAt: NOW + 3_600_000, refreshToken: "mrdr_u" });
    const auth = createDeviceAuth({ transport: transport([], []), origin: ORIGIN, clientId: CLIENT, store, onSignedOut: vi.fn(), signer, random, now: () => NOW });
    expect(await auth.headers({ method: "GET", url: `${ORIGIN}/jmap/` })).toEqual({ Authorization: "Bearer mrd_u" });
  });

  it("refreshes with a proof carrying the remembered nonce, and a use_dpop_nonce is retried once, never a sign-out", async () => {
    const signer = await webCryptoSigner();
    const sent: Sent[] = [];
    const onSignedOut = vi.fn();
    const store = memoryStore(null);
    const auth = createDeviceAuth({
      transport: transport(
        [
          () => boundPair(1, { "DPoP-Nonce": "nonce-A" }), // sign-in, which hands a nonce over
          () => useNonce("nonce-B"), // the nonce has rotated since
          () => boundPair(2),
          () => useNonce(), // asked for a nonce, but none given: not retried
        ],
        sent,
      ),
      origin: ORIGIN, clientId: CLIENT, store, onSignedOut, signer, random, now: () => NOW,
    });
    await auth.redeemCode({ code: "c", codeVerifier: "v".repeat(43), redirectUri: "app.example:/cb" });
    expect(await auth.onUnauthorized()).toBe("retry");
    expect(parts(sent[1]!.headers.DPoP!).payload.nonce).toBe("nonce-A");
    expect(parts(sent[2]!.headers.DPoP!).payload.nonce).toBe("nonce-B");
    expect(new URLSearchParams(sent[1]!.body).get("attempt_id")).toBe(new URLSearchParams(sent[2]!.body).get("attempt_id"));
    expect(store.peek()?.refreshToken).toBe("mrdr_2");
    await expect(auth.onUnauthorized()).rejects.toBeInstanceOf(DeviceRefreshUnavailable);
    expect(sent).toHaveLength(4);
    expect(onSignedOut).not.toHaveBeenCalled();
    expect(store.peek()).not.toBeNull();
  });

  it("refuses to adopt a bound pair without a signer", () => {
    const auth = createDeviceAuth({ transport: transport([], []), origin: ORIGIN, clientId: CLIENT, store: memoryStore(null), onSignedOut: vi.fn(), random, now: () => NOW });
    expect(() => auth.adopt({ access_token: "a", token_type: "DPoP", expires_in: 3600, refresh_token: "r" })).toThrow(DeviceRefreshUnavailable);
  });

  it("reports a refused code as DeviceSignInRefused with the server's code", async () => {
    const auth = createDeviceAuth({
      transport: transport([() => json({ error: "invalid_grant" }, 400)], []),
      origin: ORIGIN, clientId: CLIENT, store: memoryStore(null), onSignedOut: vi.fn(), random, now: () => NOW,
    });
    const err = await auth.redeemCode({ code: "c", codeVerifier: "v".repeat(43), redirectUri: "app.example:/cb" }).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(DeviceSignInRefused);
    expect((err as DeviceSignInRefused).code).toBe("invalid_grant");
  });
});

describe("authorizedFetch tells the provider which request it signs", () => {
  it("passes the method, upper case, and the absolute URL", async () => {
    const seen: (AuthRequest | undefined)[] = [];
    const auth: AuthProvider = { mode: "bearer", headers: async (r) => (seen.push(r), {}), onUnauthorized: async () => "signedOut" };
    const t: HttpTransport = { fetch: async () => new Response("{}") };
    await authorizedFetch(t, auth, `${ORIGIN}/jmap/`, { method: "post" }, ORIGIN);
    await authorizedFetch(t, auth, `${ORIGIN}/download/x`, {}, ORIGIN);
    expect(seen).toEqual([
      { method: "POST", url: `${ORIGIN}/jmap/` },
      { method: "GET", url: `${ORIGIN}/download/x` },
    ]);
  });
});
