# ADR-084: Disposable addresses, through any provider that offers them

- **Status:** Accepted (2026-12-30, maintainer decision to build it, and to keep it generic).
- **Issue:** #17
- **Builds on:** ADR-019 (what a person may send as), ADR-026 (outgoing requests), ADR-066 (sealed passwords for a connected service).

## Context

A disposable address is one you give to a single shop or site and turn off when it is misused. How to get one depends on the mail provider, and people use many. Some providers have an API for it, some people use a forwarding service beside their provider, and some own a domain that takes in mail for every address.

## Decision

### 1. One interface, a small part for each service

Every service does the same five things: check the sign-in, make an address, turn it on or off, delete it, and say how to write from it. `internal/disposable` has one file for each. Nothing outside it knows which service an address comes from.

| Kind | For | Turned off means |
|---|---|---|
| **Your own domain** | Anyone whose provider takes in mail for every address of a domain. No sign-in needed | New mail to it goes to Trash in Mailroom |
| **SimpleLogin** | Proton Mail and everyone else; hosted or self-hosted | The service refuses it |
| **addy.io** | Any provider; hosted or self-hosted | The service refuses it |
| **Fastmail** | Fastmail's Masked Email | Fastmail puts it in Trash |
| **Migadu** | A domain at Migadu | The alias is removed, and made again when it is turned on |

Proton Mail itself has no public API for this. SimpleLogin belongs to Proton and does.

### 2. Mailroom manages only what it made

Addresses that were there before aren't listed. Migadu's aliases can be somebody's real address, and a list with a **Delete** button beside it would invite an accident.

### 3. Writing from one

- **The address itself**, where the mail server lets the account send as it: your own domain, Fastmail and Migadu.
- **Through the service**, for SimpleLogin and addy.io. The person says who they want to write to, and the service's relay address goes into **To**. Answers to mail that came in need nothing: the service has put that address there.

### 4. An outside service never grants the right to send

An address becomes one a person can send as only if an identity they already have covers it (ADR-019), or a service with a **fixed host** (Fastmail, Migadu) says so after signing in, and then only for the mail account it was connected to, and only when that account sends through the same provider's SMTP server. The one who says yes is then also the one who refuses mail that isn't allowed, so a domain that somebody added at the provider without owning it gains nothing. When the account changes to another SMTP server, the addresses stay and only receive. A service at an address the person typed is never believed: on a shared server, anybody could run one that claims somebody else's address.

A right that ends this way, or because the address or the service is deleted, ends for good. An identity that mail was sent from can't be deleted, so it is marked as revoked, and the database refuses to turn it on again. Addresses that followed from it (`x+shop@` from `x@`) are revoked with it. A message still waiting to be sent is checked again when its time comes, and fails if its address is no longer one to send from. That check holds for every address, not only disposable ones.

### 5. Signing in

The API key is sealed like an address book's password, is never shown again, logged or exported, and goes only to the host it was given for. Redirects are not followed. What a service answers is never repeated to the person word for word.

Migadu's API key can change everything in its account. Mailroom says so when it is entered.

## Consequences

- What each service does with the addresses is tested against stand-ins made from its documentation. Until somebody has used a real account, the guide says so.
- A new service is one file and one line in the list.
