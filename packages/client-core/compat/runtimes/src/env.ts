// SPDX-License-Identifier: AGPL-3.0-only
// Takes the place of ../../scenarios/env.ts: the app that loads the bundle says where
// the server and the helper are, in globalThis.__RUNTIME_ENV.
interface RuntimeEnv {
  origin: string;
  clientId: string;
  redirectUri: string;
  sinkUrl: string;
  codeUrl: string;
}
const given = (globalThis as unknown as { __RUNTIME_ENV: RuntimeEnv }).__RUNTIME_ENV;
export const env = { kind: "current" as "current" | "previous", ...given, send: true, probe: "" };
