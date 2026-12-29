// SPDX-License-Identifier: AGPL-3.0-only
// What the runtime itself has, one line each: a scenario can fail for want of one of these.
import { describe, expect, it } from "vitest";
import { env } from "./env";
const g = globalThis as any;
describe("platform", () => {
  for (const n of ["fetch", "Headers", "AbortController", "TextEncoder", "TextDecoder", "URL", "URLSearchParams", "Blob", "ReadableStream", "EventSource", "structuredClone", "queueMicrotask", "indexedDB", "localStorage"])
    it("has " + n, () => { if (typeof g[n] === "undefined") throw new Error("missing"); });
  it("has crypto.getRandomValues", () => { const a = new Uint8Array(16); g.crypto.getRandomValues(a); expect(a.some((x: number) => x !== 0)).toBe(true); });
  it("has crypto.randomUUID", () => expect(g.crypto.randomUUID()).toMatch(/^[0-9a-f-]{36}$/));
  it("has crypto.subtle", async () => expect((await g.crypto.subtle.digest("SHA-256", new Uint8Array(1))).byteLength).toBe(32));
  it("has Intl plural rules, relative time and segmenter", () => { new Intl.PluralRules("pl").select(3); new Intl.RelativeTimeFormat("de").format(-1, "day"); new (Intl as any).Segmenter("ja", { granularity: "word" }); });
  it("compiles a Unicode property regular expression and lookbehind", () => { expect(new RegExp("(?<=a)\\p{L}+", "u").test("abc")).toBe(true); });
  it("normalizes Unicode", () => expect("e\u0301".normalize("NFC")).toBe("\u00e9"));
  it("parses and changes a URL", () => { const u = new URL("/a?x=1", "https://example.com"); u.searchParams.set("x", "2"); expect(u.toString()).toBe("https://example.com/a?x=2"); expect(u.pathname).toBe("/a"); });
  it("gives the body of an answer as a stream", async () => { const r = await fetch(env.codeUrl + "/ok"); if (!r.body || typeof r.body.getReader !== "function") throw new Error("response.body is " + String(r.body)); });
  it("refuses a redirect when asked to (redirect: error)", async () => {
    await fetch(env.codeUrl + "/reset");
    let followed = "";
    try { const r = await fetch(env.codeUrl + "/redirect", { redirect: "error", headers: { Authorization: "Bearer probe", DPoP: "probe" } }); followed = "answered " + r.status; } catch { /* right */ }
    const hit = await (await fetch(env.codeUrl + "/landed")).json() as { landed: Record<string, string> | null };
    if (hit.landed) throw new Error("followed; the other host received " + JSON.stringify(hit.landed));
    if (followed) throw new Error(followed + " without following");
  });
  it("cancels a request", async () => { const a = new AbortController(); const p = fetch(env.codeUrl + "/slow", { signal: a.signal }); setTimeout(() => a.abort(), 200); const t = Date.now(); let threw = false; try { await p; } catch { threw = true; } expect(threw).toBe(true); expect(Date.now() - t < 3000).toBe(true); });
});
