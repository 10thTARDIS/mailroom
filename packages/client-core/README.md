# @mailroom/client-core

The Mailroom client-core: the JMAP client, the sync engine, the normalized
store with its optimistic overlay, the durable action queue, and the product
rules that the web app and any native app share (how a spoofed sender is shown,
what a signature state means, how search is parsed, what the Inbox shows).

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
| `@mailroom/client-core/mail` | The DOM-free product rules (hostile text, sender authentication, keys, search, the Inbox, and so on) |

## Distribution

Nothing is published to a package registry. Every release (prereleases
included) carries the package as a release asset, built by `npm pack` at the
release's version (the tag without the `v`):

- `mailroom-client-core-X.Y.Z.tgz`, the package;
- `mailroom-client-core-X.Y.Z.tgz.sha512`, its SHA-512 integrity in the
  `sha512-<base64>` form npm lockfiles use.

An app pins the tarball URL, and its lockfile records the integrity. The
release fails, with nothing attached, if the packed `package.json` version
differs from the tag. `package.json` keeps `"private": true` so that an
accidental `npm publish` is refused; `npm pack` is unaffected.

The tarball holds compiled ES2022 JavaScript and `.d.ts` declarations (with
their doc comments) under `dist/`, the license with its additional permission and this README, and nothing else:
no `src/`, no `compat/`, no tests. It runs under plain Node ESM and
non-Vite toolchains such as React Native's Metro.

Inside the repository, `exports` carries a `source` condition ahead of the
compiled ones, pointing at `src/*.ts`. The web app (a workspace member) opts in
with `resolve.conditions` in `web/vite.config.ts` and `customConditions` in
`web/tsconfig.json`, so it builds and tests the TypeScript source directly with
no build step and no stale `dist/`. Consumers outside the workspace never set
that condition and get `dist/`.

## Working on it

The repository root is an npm workspace (this package and `web/`), with one
lockfile at the root.

```sh
npm ci                          # at the repository root
npm run typecheck -w @mailroom/client-core   # no-DOM compile, then the tests' compile
npm test -w @mailroom/client-core
npm run build -w @mailroom/client-core       # dist/ and LICENSE, as the tarball ships them
sh scripts/client-core-pack-check.sh         # pack, install into an empty project, import every entry point
```

## License

AGPL-3.0-only, as the rest of Mailroom (ADR-011), with an
[additional permission for app stores](LICENSE-APP-STORES).
