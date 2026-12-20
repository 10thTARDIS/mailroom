# Mailroom — project instructions

## Open-source portability (from the spec header — binding for all contributions)

> **⚠ Open-source portability (add this to `claude.md` at project start):** This project may be open-sourced. All docs, examples, config samples, and code must stay free of anything identifying the operator or their self-hosted infrastructure — no personal domains, internal hostnames, VPS/homelab details, private repo/auth/service URLs, or personal email addresses. Use neutral placeholders (`example.com`, `mail.example.com`, `git.example.com`, `${OIDC_ISSUER}`, `you@example.com`). Naming external/third-party products generically (Gmail, Migadu, Ollama, Authentik, Caddy, etc.) is fine; naming anything the operator personally hosts is not. The project is private until at least a stable v1; the license decision is deliberately deferred until pre-publication (see §18).

**The licence is decided: AGPL-3.0-only** ([ADR-011](docs/adr/ADR-011-license.md)). `LICENSE` is in the tree and source
files carry `SPDX-License-Identifier: AGPL-3.0-only`. The quoted spec header's
"deferred" predates that decision.

**Enforced, not remembered.** `scripts/portability-check.sh` runs as a required
CI job. It has two layers: an **operator denylist** supplied from outside the
repository (the `MAILROOM_PORTABILITY_PATTERNS` repository secret — writing
those strings into the tree would itself be the leak), and an in-tree **URL host
allowlist** (`scripts/portability-hosts.allow`), so every external host this
repo names is a deliberate line rather than something that slipped past a list
of forbidden words. Reserved forms (`*.example`, `*.test`, `example.com` and
friends) and single-label compose service names pass structurally.

The rule has been broken before by someone who knew it: a private repo
reference landed in a CI workflow shortly after the tree had been audited for
exactly that. It was a bare `owner/repo#nnn` reference — no scheme, no host —
which is why the denylist layer is mandatory and the job is red without it. History is a separate problem with a separate answer (a fresh
public repo with no history at publication); no CI job can fix a hashed object.

**Checked before the push, not only after.** On a public forge a push is
published the moment it lands, so CI can report a leak but never prevent one.
`scripts/hooks/pre-push` is the gate in front of the forge: it checks the tree
of every pushed branch, every line any pushed commit adds, and every pushed
commit's message and author/committer identity against the same operator
denylist, read from a file outside the repository
(`$MAILROOM_PORTABILITY_PATTERNS_FILE`, default
`~/.config/mailroom/portability-patterns`). It refuses the push when that file
is missing. Enable it once per clone with
`git config core.hooksPath scripts/hooks`, and never push with `--no-verify`.

**Public places hold product facts only.** Issues, pull requests, review
comments, commit messages and release notes describe how Mailroom behaves —
never a particular deployment: no hostnames, addresses, mailbox contents or
measurements, provider accounts, or incident details from a real instance.
Those belong in the operator's own private notes. Test data is always
synthetic; a finding from a real mailbox reaches the repository only as a
general statement of what the code must handle.

## Wording

All text people read follows [`docs/wording.md`](docs/wording.md): app strings,
docs, code comments, commit and PR text, and release notes. It sets the rules
(lead with the point, one term per thing, plain words, American spelling) and
the **glossary**: use its terms, and add a new term there before using it.
`scripts/wording-check.cjs` checks what a script can.

## Authority

`docs/mailroom-spec.md` (v0.4) is authoritative; deviations require an ADR in
`docs/adr/`. Companion documents: `docs/mailroom-feature-matrix.md`,
`docs/mailroom-design-review.md` (context for why decisions were made), and
`docs/mailroom-data-model.md` + `db/schema.sql` (the DB layer's reference
design). If documents conflict, the spec wins — flag the conflict rather than
silently resolving it.

## Load-bearing invariant

**Every mutation of a JMAP-visible object (messages, mailboxes, labels,
threads, identities, contacts, submissions) appends a `change_log` row in the
same transaction as the mutation.** This single ordered stream drives JMAP
`/changes`, the search indexer, and client sync cursors (spec §13/§14,
data-model §3). It is enforced by the store layer plus tests — there is no
other legitimate write path.

## Database access

- PostgreSQL 18. All user tables carry `FORCE ROW LEVEL SECURITY` with
  deny-by-default policies; the app connects as `mailroom_app` (non-owner, no
  `BYPASSRLS`).
- `internal/store` is the **only** package that touches the database. Code
  obtains a handle exclusively through `Store.UserTx` (requires a user
  identity; sets `mailroom.user_id` transaction-locally) or `Store.SystemTx`
  (identity unset — user rows invisible; cross-user work only via narrow
  `SECURITY DEFINER` functions). **Fail closed: no identity, no rows.**
- RLS isolation is tested, not assumed: the negative-test suite
  (data-model §5) is a required CI job; a red isolation test blocks merge.

## Conventions

- **Go** (module `mailroom`), latest stable toolchain, CGO reserved for the
  search engine only (ADR-006). `gofmt` + `golangci-lint` clean;
  `govulncheck` clean. Wrap third-party protocol libraries behind our own
  interfaces (anti-corruption layers, spec §3).
- **IDs are ULIDs** (ADR-007), generated app-side. Timestamps are
  `timestamptz` UTC. JSONB is for payloads, never for queryable state.
- Every hot index leads with `user_id` (RLS appends that predicate to every
  plan).
- Migrations are forward-only, expand-and-contract, with online backfills
  (ADR-008); `db/schema.sql` is the reference DDL that CI applies to a clean
  PostgreSQL 18.
- Tests that need a database are build-tagged `integration` and run against
  the docker-compose Postgres (`scripts/integration-test.sh`); unit tests
  must pass with no database present.
- Work is tracked in GitHub issues and milestones; commits reference issues. CI runs on GitHub Actions (`.github/workflows/`).

## Measurement & verification discipline

This project's most expensive mistakes have not been broken code — they have been
**code that ran without erroring while doing nothing**, and **conclusions drawn from
measurements nobody audited**. These rules are earned, each from a named incident.

- **Build the report before the fix.** Whenever "it ran and changed nothing" is a
  plausible outcome, ship the read-only report first and make `--apply` opt-in.
  A backfill once looked obviously correct and would have changed only a handful of messages
  silently; a diagnostic run before the planned work showed the plan had a
  ceiling of under one message per rule and redirected the whole issue; a
  byte-level diff of real duplicates turned a header denylist into an allowlist.
  Report per-signal or per-case counts, never one total — a single number
  cannot distinguish "nothing to do" from "the thing I measured is always empty".
- **A measurement is a claim about the code that produced it.** Audit the pipeline
  before trusting its verdict. Every number the classification epic was judged on for
  a month came from an evaluation with four defects, one of which made sender
  memorisation a *fixed point of the training procedure* — so the conclusion
  "structural features don't generalise" had never actually been tested.
  Numbers from an unaudited pipeline are not findings.
- **Choose the metric that matches the harm.** Respectable ranking (AUC 0.62–0.72)
  coexisted with unusable precision (0.20–0.60) at the threshold that decides what a
  user actually sees. Ask what the feature risks, measure *that*, and gate on the
  bottom of its confidence interval rather than a point estimate.
- **Probe your own tests.** If a new suite passes on the first run, delete the
  mechanism it supposedly covers and confirm a test goes red. This caught a test whose
  subject was never exercised, and identified which test actually guarded a
  mail-destroying edge case when an older one only caught it by accident of its
  fixture. A test that cannot fail is documentation.
- **Negative-control every safety or security assertion.** Three assertions about a
  sandbox once passed against a page that could not have loaded at all. Prove
  the test can observe the failure it claims to exclude.
- **A bounded or empty result must report its bound.** A lower bound reads as a total;
  zero rows can be a design finding rather than an empty result.
- **The absence of an error proves nothing on its own.** A capability left undeclared
  failed one write path while the whole read path rendered perfectly; a cast to
  a property that did not exist compiled, read fine, and was `undefined` forever.
  Ask explicitly: *what would I observe if this were broken?*

## Releases & changelog

- **Every release is built on its own branch.** A release starts as
  `release/vX.Y`, cut from `main`; its pull requests target that branch and its
  betas are tagged there. It reaches `main` only when it is ready for the final
  release, as one pull request, and the final is tagged on `main`. Urgent fixes
  branch from `main` and are merged into the open release branch.
  `tag-provenance` enforces it: finals must be on `main`, prereleases on `main`
  or a `release/*` branch, and both need a green CI push run.

- **Versioning is semantic (spec §16).** While pre-1.0, each delivered feature
  **wave** bumps the MINOR version (`v0.6.0`, `v0.7.0`, …); patch bumps are for
  fixes within a wave; `v1.0.0` will mark the MVP milestone. Tags are annotated
  (`git tag -a vX.Y.Z -m "…"`) and pushed.
- **Every change lands in `CHANGELOG.md`** (Keep-a-Changelog style, semver).
  Accumulate entries under `[Unreleased]` as work merges; when you cut a tag,
  rename that section to the version with its date and start a fresh
  `[Unreleased]`. Do not put repository/host URLs in the changelog (portability).
- **Release notes are written for the person using Mailroom.** A release's
  changelog section, which is also its release body, must explain comprehensively and in plain English what the release adds
  and changes: a one-paragraph lead, then `###` sections with short bullets
  (what's new, grouped by feature; safety or behaviour changes; fixes; under the
  hood; upgrading steps when any apply). Say what the user can now do and what
  they will notice, not how the code does it; leave issue numbers out of the
  changelog (they belong in code, commits and ADRs). A final release after release candidates gathers
  everything its rcs added rather than pointing back at them. A paragraph-only
  summary is not enough. Write the notes before cutting the release PR, so the
  tag carries them.
- **When a feature — or a coherent, verified wave — lands:**
  1. Update `CHANGELOG.md`.
  2. Cut and push the annotated tag once the increment is green
     (build + both test lanes + the e2e/live suites it touches).
  3. Publish a **release** for the tag, marked **pre-release while pre-1.0**
     (`prerelease: true`), with the changelog entry as the body. The forge may
     auto-create a plain release when a tag is pushed — set/patch it to
     pre-release. `1.0.0` and later are full releases.
  4. Deploy that tag to a test instance and confirm it came up healthy, so the
     feature can actually be dogfooded.
- Deployment specifics (hosts, credentials, secrets) MUST NOT be committed to
  this repo — the portability rule above applies. Describe deployment here only
  in neutral terms.
- A reader should be able to tell, from the tag plus the changelog, exactly what
  a given deployed version contains.

## Project profile

Values the shared skills and agents read. Instance-specific values (hosts, deploy
paths, production) are not committed: they live in the gitignored
`CLAUDE.local.md` (portability rule above).

### Repo
- **forge:** GitHub `10thTARDIS/mailroom`. Not Forgejo: runs, jobs and logs come from the GitHub REST API with a token, not the Forgejo MCP. # session
- **default branch:** main # from .github/workflows/ci.yml on.push
- **protected main:** yes. PRs only, strict (up to date with base), admins included; `release/**` branches have the same required checks and PR rule through the "Release branches" ruleset. # from GitHub branch protection (main) and repository ruleset (release/**)
- **required checks:** build-test, web, portability, lint, govulncheck, schema-apply, migrate-check, isolation-tests, sync-harness, tantivy-backend, pgp-interop, clamav-live, sieve-live, docker-image, web-build, mailsync-harness, login-gate, hostile-content, inline-images, proxied-images, tabs-e2e, accessibility, restore-drill. Not required but run on every PR: client-core-compat, jmap-client, openapi-lint. # from GitHub branch protection and ruleset; .github/workflows/ci.yml

### Test recipes
- **where:** local. Go unit tests, lint and the web/client-core suites need no services; every `scripts/*.sh` lane below starts its own containers through the Docker API and needs a working Docker. # from docs/development.md "Running the tests"; scripts/integration-test.sh header
- **suites:**
  - `lint-gofmt`: formatting. # from ci.yml job build-test step gofmt
    ```sh
    test -z "$(gofmt -l .)"
    ```
  - `lint-vet`: vet with every build tag that hides tests. # from ci.yml job build-test
    ```sh
    go vet -tags integration,interop,sievelive,jmapclient ./...
    ```
  - `lint-golangci`: golangci-lint, pinned; build tags come from `.golangci.yml`. # from ci.yml job lint
    ```sh
    go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0
    "$(go env GOPATH)/bin/golangci-lint" run ./...
    ```
  - `lint-govulncheck`: known vulnerabilities in Go dependencies and the toolchain. # from ci.yml job govulncheck
    ```sh
    go install golang.org/x/vuln/cmd/govulncheck@latest
    "$(go env GOPATH)/bin/govulncheck" -tags=integration,interop,jmapclient ./...
    ```
  - `lint-portability`: operator denylist plus the URL host allowlist. Needs the denylist in `MAILROOM_PORTABILITY_PATTERNS` (CI) or the local patterns file. # from ci.yml job portability
    ```sh
    sh scripts/portability-check.sh --self-test && sh scripts/portability-check.sh --require-patterns
    ```
  - `go-unit`: Go unit tests, no database. # from ci.yml job build-test
    ```sh
    go build ./... && go test ./... <selector>
    ```
  - `web`: npm audit gate, web typecheck and build, client-core typecheck, unit tests and pack check, web unit tests. # from ci.yml job web
    ```sh
    npm ci
    node scripts/npm-audit-gate.cjs --self-test && node scripts/npm-audit-gate.cjs
    (cd packages/client-core/compat && node ../../../scripts/npm-audit-gate.cjs)
    (cd web && npm run build)
    (cd packages/client-core && npm run typecheck && npm test)
    sh scripts/client-core-pack-check.sh
    (cd web && npm test)
    ```
  - `isolation`: store and RLS negative tests against real PostgreSQL 18 (`integration` tag). Needs Docker. # from ci.yml job isolation-tests
    ```sh
    sh scripts/integration-test.sh
    ```
  - `schema`: `db/schema.sql` applies to a clean Postgres; migrations apply and match it. Needs Docker. # from ci.yml jobs schema-apply, migrate-check
    ```sh
    sh scripts/schema-apply.sh && sh scripts/migrate-check.sh
    ```
  - `client-core-compat`: the packed client-core against a running server, signing in as an app with DPoP. Needs Docker. # from ci.yml job client-core-compat
    ```sh
    sh scripts/client-core-compat.sh
    ```
  - `accessibility`: axe, the accessibility tree and keyboard paths for every surface in headless Chromium against the real image and a synthetic fixture. Needs Docker. (slow: ~20 min) # from ci.yml job accessibility
    ```sh
    (cd web && npm ci) && sh scripts/a11y-e2e.sh
    ```
  - `e2e`: the remaining service-backed lanes, one script each. Needs Docker. (slow) # from ci.yml jobs of the same names
    ```sh
    sh scripts/sync-test.sh && sh scripts/mailsync-test.sh && sh scripts/tantivy-test.sh \
      && sh scripts/pgp-interop-test.sh && sh scripts/clamav-test.sh && sh scripts/sieve-live-test.sh \
      && sh scripts/gate-e2e.sh && sh scripts/hostile-content-e2e.sh && sh scripts/inline-images-e2e.sh \
      && sh scripts/proxied-images-e2e.sh && sh scripts/tabs-e2e.sh && sh scripts/jmap-client-test.sh
    ```
  - `image`: the release image builds, and backup runs inside it. Needs Docker. # from ci.yml job docker-image
    ```sh
    docker build -t mailroom:ci . && MAILROOM_AGE_IMAGE=mailroom:ci sh scripts/backup.sh --self-test
    ```
  - `restore-drill`: back up, restore into a fresh stack, prove it is alive (fixture mode). Needs Docker. (slow) # from .github/workflows/restore-drill.yml
    ```sh
    sh scripts/restore-drill.sh --self-test
    ```
- **default suites:** lint-gofmt, lint-vet, lint-golangci, lint-govulncheck, lint-portability, go-unit, web, isolation # session: the fast, no-Docker set plus the RLS gate that blocks merges
- **cleanup:** each `scripts/*.sh` lane removes the containers, networks and volumes it created on exit; after an interrupted run, remove leftovers by the lane's prefix, which is unique per lane and per run (`mailroom-it-`, `mailroom-ccc-`, `mailroom-a11y-e2e-`, `mailroom-st-`, … plus a run suffix): `docker ps -a --filter name=mailroom-<lane>-`. # from scripts/*.sh NET/PG/SRV names
- **gotchas:**
  - The `accessibility` lane once counted buttons page-wide and failed on unchanged code when another account's card showed its own stuck change; if it fails on a count, check that the selector is scoped to the card under test. # session
  - A Dependabot PR's portability job uses the Dependabot secret store; red portability with "ZERO operator patterns" on a Dependabot PR means that secret is missing, not a leak. # session
  - Vitest resolves the workspace package through the server-side resolver; `@mailroom/client-core` resolution failures in web tests mean `ssr.resolve.conditions` lost the `source` condition. # session; web/vite.config.ts

### Preflight
- **extra checks:**
  - `CHANGELOG.md` has an entry under `[Unreleased]` for every user-visible change, in plain English, with no issue numbers and no repository or host URLs. # from CLAUDE.md "Releases & changelog"
  - Commits, PR text and code comments name no hosts, addresses, mailbox contents or measurements from a real instance (the denylist does not catch numbers; check by hand). # from CLAUDE.md "Public places hold product facts only"
  - Every new `.go` and `.ts` source file carries `SPDX-License-Identifier: AGPL-3.0-only`. # from CLAUDE.md licence paragraph
  - A change that adds or changes a JMAP-visible mutation appends its `change_log` row in the same transaction, with a test. # from CLAUDE.md "Load-bearing invariant"
  - A change to a stable capability is additive, bumps its revision and updates `docs/api/` (the reference test fails otherwise). # session; ADR-060
  - A new or changed migration is forward-only and `sh scripts/migrate-check.sh` passes. # from CLAUDE.md conventions; ci.yml job migrate-check
- **generated artifacts:**
  - `web/src/app/ui/editor/testdata/sanitizer-roundtrip.json`, `web/src/app/ui/compose/testdata/quote-roundtrip.json`: written by the web round-trip tests (`npx vitest run -u` in `web/` regenerates them); the Go sanitiser tests read them. # from web/src/app/ui/editor/roundTrip.test.tsx, quote.roundtrip.test.tsx
  - `web/src/app/ui/compose/testdata/quote-received.json`: `QUOTE_FIXTURE_UPDATE=1 go test ./internal/api -run TestQuoteReceivedFixture`. # from internal/api/sanitize_quote_received_test.go
  - `docs/api/` against the server: checked by `go test ./internal/api -run TestExtensionsReferenceMatchesServer`. # session
- **never:**
  - push with `--no-verify`, or without `core.hooksPath=scripts/hooks` (the pre-push denylist gate) # from CLAUDE.md
  - write operator-specific details (hosts, addresses, private repo references, instance measurements) anywhere in the tree or in public text # from CLAUDE.md
  - touch the database outside `internal/store`, or obtain a handle other than `Store.UserTx` / `Store.SystemTx` # from CLAUDE.md "Database access"
  - edit an applied migration; migrations are forward-only, expand-and-contract # from CLAUDE.md conventions
  - commit with a personal email address; use the no-reply identity # session
  - build the image from source on a host that runs the stack # session (fleet rule)

### Release
- **version files:** none. The version comes from the tag; the image's version stamp and the client-core package version are set from it at build/pack time (`packages/client-core/package.json` stays `X.0.0-dev` in the tree). # from .github/workflows/tag-provenance.yml; scripts/client-core-pack.sh
- **version check:** in the tag workflow: the image must report the tagged version, and `scripts/client-core-verify-version.sh` fails the run when the packed package differs from the tag. # from tag-provenance.yml job publish-image
- **changelog:** keep-a-changelog. The release body is `sh scripts/changelog-section.sh X.Y.Z`, which must be non-empty. # from tag-provenance.yml; CLAUDE.md
- **prerelease changelog:** own heading. A release-prep PR adds `## [X.Y.Z-rc.N] — YYYY-MM-DD` above the notes; the final release gathers everything its prereleases added. # session; CHANGELOG.md history
- **tag format:** vX.Y.Z (prerelease vX.Y.Z-beta.N or vX.Y.Z-rc.N), annotated # from tag-provenance.yml version step; CLAUDE.md
- **branch model:** each release is built on `release/vX.Y`; prereleases are tagged on the release branch (the merge commit of the release-prep PR, after its push CI is green); the final is one PR from `release/vX.Y` into `main`, tagged on `main`; an urgent fix ships from `main` as a patch and is merged into open release branches. # from docs/development.md "Releases"; session
- **what the tag triggers:** `.github/workflows/tag-provenance.yml`: proves the commit's push CI is green and that it is on `main` (final) or a `release/**` branch (prerelease), builds and pushes `ghcr.io/10thtardis/mailroom:X.Y.Z`, packs client-core, creates the GitHub release with the tarball and its `.sha512`. # from tag-provenance.yml
- **release object:** created by CI (prerelease flag set from the version suffix) # from tag-provenance.yml step "Create the GitHub release"
- **latest tag:** per fleet rule: `:latest` only on a final release, never a production pin # from tag-provenance.yml publish-image
- **prod deploy:** operator-private; see `CLAUDE.local.md`. Production deploys need the operator's yes. # session
- **verify:** the running server's `/readyz` answers `ok` and the session's `urn:mailroom:server` capability reports the tagged version; the schema is at the release's migration head. # session; docs/api

### Review
- **extra dimensions:**
  - change_log — every mutation of a JMAP-visible object appends its `change_log` row in the same transaction; no other write path.
  - isolation — RLS stays deny-by-default; `UserTx`/`SystemTx` fail closed; new tables carry `FORCE ROW LEVEL SECURITY` and an isolation test; hot indexes lead with `user_id`.
  - portability — no operator details in code, docs, comments, commit or PR text; reserved example domains only.
  - measurement — a change that could run and do nothing ships a read-only report first with per-case counts; a new test is shown to fail when its mechanism is removed; safety claims have negative controls.
  - API stability — stable capabilities only grow; additions bump the revision and are documented in `docs/api/`; the device policy names every new method.
  # all from CLAUDE.md sections "Load-bearing invariant", "Database access", portability, "Measurement & verification discipline"; ADR-060/061

### Security
- **auth dependencies:** `internal/auth` (OIDC login, `CSRFGuard`, bearer/API-key/device token checks, `DevAuth` only for dev), `internal/api/agent_keys.go` `sessionOnlyGuard`, `internal/api/agent_scopes.go` and `agent_gate.go` (API-key and agent scopes), `internal/api/device_policy.go` (what an app device may call), `internal/oauthserver` # from the tree
- **sanitisers:** `internal/api/sanitize.go` (HTML) and `sanitize_css.go` (CSS), the web editor's style gate `web/src/app/ui/editor/styleValues.ts`, and `internal/egress` (the only outbound HTTP client; refuses private and loopback addresses: `CheckAddress`, `CheckHost`) # from the tree
- **invariants:**
  - fail closed: no identity, no rows (RLS, `mailroom_app` without BYPASSRLS) # CLAUDE.md
  - every outbound request to a URL taken from mail or a user goes through `internal/egress` # session
  - privileged workflow jobs (release, registry login) never run dependency install scripts and keep no persisted checkout token # session; tag-provenance.yml
  - an app device has less authority than a browser session; a method missing from the device policy is refused # ADR-061
- **dependency audit:**
  ```sh
  govulncheck -tags=integration,interop,jmapclient ./...
  node scripts/npm-audit-gate.cjs
  (cd packages/client-core/compat && node ../../../scripts/npm-audit-gate.cjs)
  ```
  # from ci.yml jobs govulncheck, web

### UI
- **base URL:** none committed; the a11y lane serves the real image with a synthetic fixture (see serve). # from scripts/a11y-e2e.sh
- **auth for screenshots:** the a11y lane signs in with dev-auth against a synthetic fixture; `A11Y_SHOT_DIR=<dir> sh scripts/a11y-e2e.sh` saves screenshots, and `A11Y_SHOTS_ONLY=1` takes only those. # from scripts/a11y-e2e.sh header
- **themes:** light, dark (follows `prefers-color-scheme` unless the user picks one) # from web/src/app/prefs.ts
- **serve:** `sh scripts/a11y-e2e.sh` builds and serves the image with the fixture; for the web app alone, `cd web && npm run build && npm run preview` (no server data). # from scripts/a11y-e2e.sh; web/package.json
- **viewports:** 390x844 (phone, touch), 360x740, 1680x1100 # from scripts/a11y-check.cjs setViewport calls
- **playwright image:** not used. Screenshots and accessibility evidence come from the a11y lane, which drives Chromium with Puppeteer in its own container (`A11Y_SHOT_DIR`, `A11Y_SHOTS_ONLY`); render-check should run that lane rather than a Playwright image. # from scripts/a11y-e2e.sh; session
- **key pages:** the desk (list, line, selection bar), the reader, compose, Settings (Accounts, Security, Activity, keys), the app sign-in consent page # from scripts/a11y-check.cjs sections
