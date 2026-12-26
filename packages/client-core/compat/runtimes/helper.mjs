// SPDX-License-Identifier: AGPL-3.0-only
// The harness's own service: the browser half of sign-in, and probes a runtime is asked to handle.
import { createServer } from "node:http"; import { createHash, randomBytes } from "node:crypto";
const O = process.env.COMPAT_ORIGIN, ID = process.env.COMPAT_CLIENT_ID, RU = process.env.COMPAT_REDIRECT_URI, SINK = process.env.COMPAT_SINK_URL;
let landed = null;
async function code(name) {
  const verifier = randomBytes(32).toString("base64url");
  const u = new URL("/oauth/authorize", O);
  for (const [k, v] of Object.entries({ response_type: "code", client_id: ID, redirect_uri: RU, code_challenge: createHash("sha256").update(verifier).digest("base64url"), code_challenge_method: "S256", state: "s", resource: O + "/jmap", device_name: name, platform: "android" })) u.searchParams.set(k, v);
  const html = await (await fetch(u, { redirect: "manual" })).text();
  const id = /name="request" value="([^"]+)"/.exec(html)?.[1]; if (!id) throw new Error("no consent page: " + html.slice(0, 200));
  const a = await fetch(new URL("/oauth/consent", O), { method: "POST", redirect: "manual", headers: { "Content-Type": "application/x-www-form-urlencoded", Origin: O, "Sec-Fetch-Site": "same-origin" }, body: new URLSearchParams({ request: id, action: "approve" }) });
  return { code: new URL(a.headers.get("location")).searchParams.get("code"), verifier };
}
const cors = { "Access-Control-Allow-Origin": "*", "Access-Control-Allow-Headers": "*, Authorization, DPoP", "Access-Control-Allow-Methods": "*" };
const h = async (q, r) => {
  const u = new URL(q.url, "http://x"); const send = (s, b, x = {}) => { r.writeHead(s, { "Content-Type": "application/json", ...cors, ...x }); r.end(b); };
  try {
    if (q.method === "OPTIONS") return send(204, "");
    if (u.pathname === "/code") return send(200, JSON.stringify(await code(u.searchParams.get("name"))));
    if (u.pathname === "/ok") return send(200, "{}");
    if (u.pathname === "/slow") return void setTimeout(() => send(200, "{}"), 8000);
    if (u.pathname === "/reset") { landed = null; return send(200, "{}"); }
    if (u.pathname === "/landed") return send(200, JSON.stringify({ landed }));
    if (u.pathname === "/redirect") return send(307, "", { Location: "http://localhost:8092/other" });
    if (u.pathname === "/other") { landed = { authorization: q.headers.authorization ?? null, dpop: q.headers.dpop ?? null }; return send(200, "{}"); }
    if (u.pathname === "/messages") { const x = await fetch(SINK + "/messages", { method: q.method }); return send(x.status, await x.text()); }
    if (u.pathname === "/log") { let b = ""; for await (const c of q) b += c; console.log(b); return send(200, "{}"); }
    send(404, "{}");
  } catch (e) { send(500, JSON.stringify(String(e))); }
};
createServer(h).listen(8091, "0.0.0.0"); createServer(h).listen(8092, "0.0.0.0"); console.log("helper up");
