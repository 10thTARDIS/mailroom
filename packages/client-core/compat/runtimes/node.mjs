// SPDX-License-Identifier: AGPL-3.0-only
// The control: the same bundle in Node.
import { readFileSync } from "node:fs";
const H = "http://127.0.0.1:8091";
globalThis.__RUNTIME_ENV = { origin: "http://127.0.0.1:8080", clientId: "https://apps.example.test/client.json", redirectUri: "https://apps.example.test/cb", sinkUrl: H, codeUrl: H };
(0, eval)(readFileSync(new URL("./out/scenarios.js", import.meta.url), "utf8"));
await globalThis.__runScenarios(console.log);
process.exit(0);
