<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# Mailroom documentation

Find the page you need by what you want to do.

## Using Mailroom

The [user guide](guide/README.md) covers everything in the app and assumes no technical knowledge.

- [Getting started](guide/getting-started.md): signing in and finding your way around.
- [The Inbox and areas](guide/desk-and-areas.md) · [Sorting](guide/sorting.md) · [Search](guide/search.md)
- [Reading safely](guide/reading.md) · [Writing](guide/writing.md) · [Encryption](guide/encryption.md)
- [Contacts and calendar](guide/contacts-and-calendar.md) · [Settings](guide/settings.md)
- [AI assistants](guide/ai-assistants.md) · [Keyboard shortcuts](guide/keyboard-shortcuts.md) · [FAQ](guide/faq.md)

## Running a Mailroom server

1. [Install Mailroom](../deploy/README.md) with Docker Compose.
2. Use the [operator guide](admin/README.md) for everything after that: [configuration](admin/configuration.md), [accounts](admin/accounts.md), [sign-in](admin/authentication.md), [upgrading](admin/upgrading.md), [admin commands](admin/admin-cli.md), [PGP keys](admin/pgp-keys.md), [monitoring](admin/monitoring.md) and [troubleshooting](admin/troubleshooting.md).
3. Connect [Gmail and Outlook](oauth-providers.md) and [AI tools over MCP](mcp.md), or have Mailroom tell another program about new mail with [webhooks](webhooks.md).
4. Keep it safe: [backups and restore](backup-restore-runbook.md), [key escrow](key-escrow.md) and [security](admin/security.md).
5. Moving real mail in for the first time: [connecting your first real account](production-cutover-runbook.md).

## Building on Mailroom

- [The API reference](api/README.md): every Mailroom capability and method, with schemas, examples and the compatibility rules apps can rely on.
- [The OpenAPI description](openapi.yaml): the HTTP endpoints outside JMAP.

## Working on the code

- [Developing Mailroom](development.md): layout, tests and house rules.
- [The notification relay](relay.md): only for whoever publishes an iPhone app.
- [Publish an app](admin/app-publishing.md): only for whoever publishes a build of the phone app.
- [Wording](wording.md): how Mailroom writes, and the glossary of terms.
- [Translating](translating.md): how to add a language to the app, and what a reviewer checks.
- [Contributing](../CONTRIBUTING.md) and the [security policy](../SECURITY.md).
- [The web app](../web/README.md) and its [accessibility decisions](../web/ACCESSIBILITY.md).
- [Migrations](migrations.md): how schema changes ship.
- [License](license.md): AGPL-3.0-only, and why.

## Reference

| Document | What it is |
|---|---|
| [Specification](mailroom-spec.md) | What Mailroom is meant to be. Authoritative; a change needs an ADR. |
| [Feature matrix](mailroom-feature-matrix.md) | Every feature, its status and where it is tracked. |
| [Decision records (ADRs)](adr/README.md) | Why each design decision was made. |
| [Data model](mailroom-data-model.md) | The database design, with [`db/schema.sql`](../db/schema.sql). |
| [Hostile content](hostile-content.md) | The threat model for reading mail. |
| [MIME policy](mime-policy.md) | How messages are parsed, and what is refused. |
| [What providers learn from Junk](provider-junk-feedback.md) | What a move into or out of Junk teaches each mail provider. |
| [Design review](mailroom-design-review.md), [client design exploration](client-design-exploration.md), [search spike](search-spike.md), [measuring search](search-relevance.md), [measuring AI help](ai-help-evaluation.md) | Background: how the design was reached, and how the quality of search and of AI help is measured. |
