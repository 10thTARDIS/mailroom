# License

Copyright (C) 2026 Ryan Brooks.

Mailroom is licensed under the **GNU Affero General Public License, version 3
only** — see [`LICENSE`](../LICENSE). Source files carry a one-line
`SPDX-License-Identifier: AGPL-3.0-only` rather than full header banners.

## Why the AGPL

The choice was deliberate ([ADR-011](adr/ADR-011-license.md)). Mailroom exists
because every capable AI-triage mail product is cloud SaaS that sends your mail
somewhere else; the AGPL is what keeps a hosted fork from quietly becoming that.

- **If you run a modified Mailroom as a network service for other people**,
  those users are entitled to your source.
- **If you self-host it for yourself, your family or your team**, the license
  asks nothing of you. That is the case this project is built for.

`packages/client-core`, which the phone apps are built on, carries an
[additional permission](../packages/client-core/LICENSE-APP-STORES), because the
App Store's terms do not fit the AGPL. The server and the web app are not
covered by it.

Contributions are accepted under the same license; see
[CONTRIBUTING.md](../CONTRIBUTING.md).
