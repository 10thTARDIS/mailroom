# @mailroom/client-core

The Mailroom client-core: the JMAP client, the sync engine, the normalised
store with its optimistic overlay, the durable action queue, and the product
rules that the web app and any native app share (how a spoofed sender is shown,
what a signature state means, how search is parsed, what the desk shows).

It has **no DOM dependency**. The package compiles with `lib: ["ES2022"]` and no
`DOM` (`tsconfig.json`), so a browser global is a type error. The few
web-platform types it needs (`fetch`, a byte blob, timers, the offline cache's
IndexedDB subset) are declared once, as minimal interfaces, in `src/platform.d.ts`.

Its API is governed by [ADR-060](../../docs/adr/ADR-060-client-core-package-and-stable-api.md):
what is public, what is experimental, and how the package is versioned (in
lockstep with the server release).

## Entry points

`package.json` `exports` names these; a deep import of anything else does not
resolve.

| Import | What it holds |
|---|---|
| `@mailroom/client-core` | The four below together |
| `@mailroom/client-core/jmap` | Wire types, the JMAP transport, blob and download helpers |
| `@mailroom/client-core/sync` | Session and `/changes` cursors, the sync engine, the store, the action queue, every mutation, Undo, the send queue, the view model |
| `@mailroom/client-core/host` | The key-value storage interface and its in-memory default, and the offline reading cache |
| `@mailroom/client-core/mail` | The DOM-free product rules (hostile text, sender authentication, keys, search, the desk, and so on) |

## Working on it

The repository root is an npm workspace (this package and `web/`), with one
lockfile at the root.

```sh
npm ci                          # at the repository root
npm run typecheck -w @mailroom/client-core   # no-DOM compile, then the tests' compile
npm test -w @mailroom/client-core
```

## Licence

AGPL-3.0-only, as the rest of Mailroom (ADR-011).
