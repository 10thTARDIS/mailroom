// SPDX-License-Identifier: AGPL-3.0-only
//
// The compatibility job's side services, in one small process (ADR-060 section 5):
//
//  - HTTPS on 443: the first-party test client's Client ID Metadata Document
//    (ADR-061), served on a private address the server is told to accept.
//  - SMTPS on 465: a sink that accepts any login and keeps every message it is
//    given, so the send scenario can read back what the server really sent.
//  - HTTP on 8025: GET /messages lists what the sink received; DELETE empties it.
//
// Everything here is synthetic and listens inside a throwaway docker network. The
// certificate (a self-signed one for the two names below) is made by the caller and
// handed to the server through SSL_CERT_FILE.
import fs from "node:fs";
import http from "node:http";
import https from "node:https";
import tls from "node:tls";

const dir = process.env.AUX_CERT_DIR ?? "/cert";
const tlsOpts = { key: fs.readFileSync(`${dir}/key.pem`), cert: fs.readFileSync(`${dir}/cert.pem`) };
const clientId = process.env.COMPAT_CLIENT_ID ?? "https://apps.example.test/client.json";
const redirect = process.env.COMPAT_REDIRECT_URI ?? "https://apps.example.test/cb";

https
  .createServer(tlsOpts, (req, res) => {
    if (req.url === "/client.json") {
      res.setHeader("Content-Type", "application/json");
      res.end(
        JSON.stringify({
          client_id: clientId,
          client_name: "Client Core Compat",
          application_type: "native",
          redirect_uris: [redirect],
          token_endpoint_auth_method: "none",
        }),
      );
      return;
    }
    // The rest of what a published app has on its host (docs/admin/app-publishing.md).
    if (new URL(req.url, clientId).pathname === new URL(redirect).pathname) {
      res.setHeader("Content-Type", "text/html; charset=utf-8");
      res.setHeader("Referrer-Policy", "no-referrer");
      res.end(
        "<!doctype html><title>Open this in the app</title><script>history.replaceState(null, '', location.pathname);</script><p>Open this in the app.</p>",
      );
      return;
    }
    if (req.url === "/.well-known/assetlinks.json") {
      res.setHeader("Content-Type", "application/json");
      res.end(
        JSON.stringify([
          {
            relation: ["delegate_permission/common.handle_all_urls"],
            target: {
              namespace: "android_app",
              package_name: "test.example.compat",
              sha256_cert_fingerprints: [Array(32).fill("AB").join(":")],
            },
          },
        ]),
      );
      return;
    }
    res.statusCode = 404;
    res.end();
  })
  .listen(443, () => console.log("cimd: listening on 443"));

/** @type {{from: string, to: string[], data: string}[]} */
const received = [];

tls
  .createServer(tlsOpts, (sock) => {
    sock.setEncoding("utf8");
    let buf = "";
    let from = "";
    let to = [];
    let inData = false;
    let loginStep = 0;
    let data = "";
    const say = (line) => sock.write(line + "\r\n");
    say("220 sink.example.test ESMTP ready");
    sock.on("data", (chunk) => {
      buf += chunk;
      for (;;) {
        if (inData) {
          const end = buf.indexOf("\r\n.\r\n");
          if (end === -1) return;
          data = buf.slice(0, end + 2);
          buf = buf.slice(end + 5);
          inData = false;
          // Undo SMTP dot-stuffing.
          received.push({ from, to, data: data.replace(/^\.\./gm, ".") });
          from = "";
          to = [];
          say("250 2.0.0 queued");
          continue;
        }
        const nl = buf.indexOf("\r\n");
        if (nl === -1) return;
        const line = buf.slice(0, nl);
        buf = buf.slice(nl + 2);
        const cmd = line.slice(0, 4).toUpperCase();
        if (cmd === "EHLO" || cmd === "HELO") {
          sock.write("250-sink.example.test\r\n250-AUTH PLAIN LOGIN\r\n250-8BITMIME\r\n250 SMTPUTF8\r\n");
        } else if (cmd === "AUTH") {
          const parts = line.split(" ");
          if (parts[1]?.toUpperCase() === "LOGIN" && parts.length < 3) {
            loginStep = 1;
            say("334 VXNlcm5hbWU6");
          } else say("235 2.7.0 ok");
        } else if (cmd === "MAIL") {
          from = /<([^>]*)>/.exec(line)?.[1] ?? "";
          say("250 2.1.0 ok");
        } else if (cmd === "RCPT") {
          to.push(/<([^>]*)>/.exec(line)?.[1] ?? "");
          say("250 2.1.5 ok");
        } else if (cmd === "DATA") {
          inData = true;
          say("354 go ahead");
        } else if (cmd === "RSET" || cmd === "NOOP") {
          say("250 ok");
        } else if (cmd === "QUIT") {
          say("221 bye");
          sock.end();
        } else if (/^[A-Za-z0-9+/=]+$/.test(line)) {
          // The continuation lines of AUTH LOGIN (base64 user, then password).
          if (loginStep === 1) {
            loginStep = 2;
            say("334 UGFzc3dvcmQ6");
          } else {
            loginStep = 0;
            say("235 2.7.0 ok");
          }
        } else {
          say("502 5.5.2 not implemented");
        }
      }
    });
    sock.on("error", () => {});
  })
  .listen(465, () => console.log("smtp sink: listening on 465"));

http
  .createServer((req, res) => {
    if (req.method === "DELETE") {
      received.length = 0;
      res.statusCode = 204;
      res.end();
      return;
    }
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify(received));
  })
  .listen(8025, () => console.log("sink api: listening on 8025"));
