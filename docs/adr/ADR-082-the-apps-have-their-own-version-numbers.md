# ADR-082: The apps have their own version numbers, and what 2.x and 3.x hold now

- **Status:** Accepted (2026-12-29, maintainer decision).
- **Issues:** #5 and #13 (the apps), #10, #15, #17, #19, #20.
- **Amends:** spec §12, §16 and §17, which put the phone apps in 2.x and the desktop app in 3.x.
- **Builds on:** ADR-060 (client-core and the stable API), ADR-074 (how the apps are published), ADR-077 (the app stack and its own repository).

## Context

The spec gave the phone apps a place in 2.x and the desktop app a place in 3.x. That ties them to the server's releases. An app is ready when it has been tried on real devices and a store has let it in, and neither depends on what the server ships. With one line of numbers, a finished server release would wait for a store review, or an app would skip numbers because the server had moved on.

## Decision

### 1. The apps have their own numbers and schedule

- The phone apps are 0.x while they are being tested and 1.0 when they are in the stores. The desktop app gets the same treatment.
- Each app release says which Mailroom version it needs. The app checks the server's capabilities, as any other client does, and doesn't compare version numbers.
- Each has its own milestone. The server's milestones hold server and web work only.

### 2. A major version of the server is for a change of that size

2.x takes whatever adds to Mailroom without changing how it already works. By that measure these move from 3.x to 2.x: disposable addresses (#17, v2.7), the calendar (#15, v2.8), and large attachments as links (#640) and import helpers (#641), both v2.9. (Since 2026-12-31 large attachments are no longer in v2.9: #640 stays open without a version.)

These stay in 3.x: shared mailboxes (#14), because sharing crosses the line that keeps each person's mail apart; S/MIME (#10), hardware keys and OPENPGPKEY records (#16), SCIM (#18) and JMAP as an upstream protocol (#20), because each is large for the number of people it helps. Real need brings any of them forward.

### 3. No separate trainer

The optional Python trainer (#19) was for the case where learning in Go reached a quality limit on a properly checked evaluation. Nothing has shown that, so it isn't planned.

## Consequences

- The spec, the feature matrix and the README follow this.
- The server must keep serving an app that is older or newer than itself. The stable API (ADR-060) already promises that within a major version.
- A 3.0 of the server that breaks the API has to say which app version works with it, before it ships.
