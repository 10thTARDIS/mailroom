<h1 align="center">Mailroom</h1>

<p align="center">
  <strong>A self-hosted email app that sorts your mail the way you do, and never sends it anywhere else.</strong>
</p>

<p align="center">
  <a href="https://github.com/10thTARDIS/mailroom/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/10thTARDIS/mailroom/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <a href="https://github.com/10thTARDIS/mailroom/releases"><img alt="Release" src="https://img.shields.io/github/v/release/10thTARDIS/mailroom?include_prereleases&sort=semver"></a>
  <a href="LICENSE"><img alt="License: AGPL-3.0-only" src="https://img.shields.io/badge/license-AGPL--3.0--only-blue"></a>
  <img alt="Go" src="https://img.shields.io/github/go-mod/go-version/10thTARDIS/mailroom">
</p>

<p align="center">
  <img src="docs/images/desk-light.png#gh-light-mode-only" alt="The Inbox: a tab for each area, the Important mail, the line, then that area's drawer, with the Starred strip above" width="900">
  <img src="docs/images/desk-dark.png#gh-dark-mode-only" alt="The Inbox: a tab for each area, the Important mail, the line, then that area's drawer, with the Starred strip above" width="900">
</p>

Mailroom is an email app you run on your own server. It connects to the accounts you already have (Gmail, Outlook, Fastmail, Migadu or your own mail server) and gives you one fast, searchable Inbox, sorted into areas. It is for people who want their mail sorted well without handing it to another company.

Mailroom is **not a mail server**. Your mail stays with your provider; Mailroom keeps an in-sync copy on your server, sorts it there, and explains every decision it makes.

## Start here

| I want to… | Read |
|---|---|
| **Use Mailroom** | [The user guide](docs/guide/README.md): the Inbox, sorting, search, writing, encryption |
| **Run my own server** | [Install Mailroom](deploy/README.md), then the [operator guide](docs/admin/README.md) |
| **Connect an AI assistant** | [AI assistants](docs/guide/ai-assistants.md) (for users) or [MCP setup](docs/mcp.md) (technical) |
| **Tell another program about new mail** | [Webhooks](docs/webhooks.md) |
| **Build an app on Mailroom** | [The API reference](docs/api/README.md) |
| **Work on the code** | [Developing Mailroom](docs/development.md) and [CONTRIBUTING.md](CONTRIBUTING.md) |
| **Find anything else** | [All documentation](docs/README.md) |

## What it does

- **An Inbox sorted into areas.** Primary, Updates, Promotions and any areas you make. In each area, Important mail is above *the line*; the rest waits in that area's drawer.
- **Sorting that learns.** Move a message or a sender to an area once, and learned sorting files their next mail there. Rules show a preview before you save them.
- **Fast search.** Operators such as `from:`, `has:pdf` and `newer_than:7d`, results as you type, and saved searches.
- **Safe reading.**
  - Mail is cleaned of active content on the server.
  - Remote images wait for your permission, and tracking pixels are blocked.
  - Attachments are scanned for viruses.
  - Senders that fail authentication are flagged.
- **Writing.** Rich text, plain text or Markdown; aliases; Undo Send; Send later; templates and signatures.
- **Encryption.** PGP encrypt, decrypt, sign and verify. Keys are held in a separate process, and correspondents' keys are found for you.
- **Contacts, invitations and out-of-office replies**, built from your mail.
- **AI assistants on your terms.** A built-in MCP server with scoped keys and limits; nothing is sent or deleted without your approval.
- **Every screen.** Phone to desktop, installable, with push notifications, keyboard shortcuts, and light and dark themes. Every change is checked for accessibility.
- **Built to self-host.** Several accounts per person, sign-in through your own identity provider, strict isolation between users, encrypted storage and tested backups.

<p align="center">
  <img src="docs/images/sender-card-light.png" alt="The sender card: one row of short actions, then the sender's area and what learned sorting has learned" width="49%">
  <img src="docs/images/reading-dark.png" alt="Reading a message in the dark theme, with a warning that a sender claiming your own domain was not authenticated" width="49%">
</p>
<p align="center"><sub>Every placement explains itself (left); a message pretending to come from your own domain is flagged (right). Screenshots use synthetic test mail.</sub></p>

## How it fits together

```mermaid
flowchart LR
    subgraph clients["Your devices"]
        web["Web app<br/>(phone to desktop)"]
        jmap["Any JMAP app"]
        ai["AI assistants<br/>(MCP)"]
    end
    subgraph server["Your Mailroom server"]
        core["Sync · sorting · search<br/>cleaning · sending"]
        db[("PostgreSQL")]
        blobs[("Encrypted<br/>message store")]
        crypto["PGP keys<br/>(separate process)"]
        av["ClamAV"]
    end
    subgraph providers["Your mail providers"]
        imap["IMAP / SMTP"]
    end
    web & jmap & ai -->|JMAP| core
    core <--> db
    core <--> blobs
    core <--> crypto
    core <--> av
    core <-->|"sync and write back"| imap
```

## Roadmap

Every release is in the [changelog](CHANGELOG.md). The current release is **2.0**, which makes the API a stable, documented contract for apps.

| Release | Focus |
|---|---|
| [v2.1](https://github.com/10thTARDIS/mailroom/milestone/15) | Safer mail: Mark as junk, link and lookalike warnings, read receipts |
| [v2.2](https://github.com/10thTARDIS/mailroom/milestone/16) | Newsletter bundles, one-click unsubscribe, the first non-English language, and junk learning |
| [v2.3](https://github.com/10thTARDIS/mailroom/milestone/17) | Contacts: CardDAV sync, groups and photos |
| [v2.4](https://github.com/10thTARDIS/mailroom/milestone/18) | Semantic search and optional self-hosted AI features |
| [v2.5](https://github.com/10thTARDIS/mailroom/milestone/19) | Inbox sections from saved searches, custom shortcuts, actions on notifications |
| [v2.6](https://github.com/10thTARDIS/mailroom/milestone/20) | Sorting that learns from what mail says, not only who sent it |
| [v2.7](https://github.com/10thTARDIS/mailroom/milestone/21) | Webhooks |
| [v2.8](https://github.com/10thTARDIS/mailroom/milestone/22), [v2.9](https://github.com/10thTARDIS/mailroom/milestone/23) | [Native phone apps](https://github.com/10thTARDIS/mailroom/issues/5) |
| [3.x](https://github.com/10thTARDIS/mailroom/milestone/4) | [A desktop app](https://github.com/10thTARDIS/mailroom/issues/13), [shared mailboxes](https://github.com/10thTARDIS/mailroom/issues/14), [CalDAV](https://github.com/10thTARDIS/mailroom/issues/15), [hardware-key PGP](https://github.com/10thTARDIS/mailroom/issues/16) |

The [feature matrix](docs/mailroom-feature-matrix.md) lists every feature and its status.

## Help build it

- **Use it and report what breaks**, especially with mail providers we haven't tested.
- **Take an issue** from an upcoming milestone, or comment on one labeled [`needs-design`](https://github.com/10thTARDIS/mailroom/labels/needs-design).
- **Fix the docs** wherever they tripped you up.

Start with [CONTRIBUTING.md](CONTRIBUTING.md). Report security problems [privately](SECURITY.md), not in public issues.

## License

[AGPL-3.0-only](docs/license.md): free to self-host for yourself, your family or your team.

<sub>Copyright © 2026 Ryan Brooks. Licensed under the GNU Affero General Public License v3.0 only.</sub>
