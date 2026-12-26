# The scenarios in other runtimes

The compatibility scenarios of client-core, as one file that an app can load. [ADR-077](../../../../docs/adr/ADR-077-the-app-stack.md) has the results of 2026-12-26 and what they decided. This is run by hand, before a runtime is chosen or replaced. CI runs the same scenarios in Node only.

1. Build it: `npm install --no-save esbuild @noble/curves@1 @noble/hashes@1`, then `node build.mjs`.
2. Start a seeded server and leave it up: `COMPAT_SERVE=1 sh scripts/client-core-compat.sh`. It prints the names of its containers.
3. Run `helper.mjs` in the server container's network, with the variables the script prints. It does the browser's part of sign-in, and it is the other server in the redirect test.
4. Run the control: `node node.mjs` in the same network. All 22 scenarios pass. Of the platform checks only `EventSource`, `indexedDB` and `localStorage` are missing.
5. Run it in the runtime:
   - **React Native:** a new app from the community template, with `react-native.index.js` as its `index.js` and `out/scenarios.js` next to it. Allow plain http for the test. The top of the file stands in for what an app adds. Take a part out to see what fails without it.
   - **A web view:** a page that sets `__RUNTIME_ENV`, loads `out/scenarios.js` and calls `__runScenarios(console.log)`.
   - In an Android emulator, `adb reverse` makes ports 8080, 8091 and 8092 reachable under `127.0.0.1`. The server's address has to be `http://127.0.0.1:8080`, because device proofs name it.
6. Read the lines that start with `RUNTIME`.

The scenarios change the mail, so every run needs a freshly seeded server.
