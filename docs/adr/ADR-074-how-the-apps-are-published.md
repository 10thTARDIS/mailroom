# ADR-074: How the apps are published, signed and built

- **Status:** Proposed. Section 1 waits for the maintainer's answer (Q169).
- **Issues:** #286, #289, #290 (parent #97).
- **Builds on:** ADR-011 (AGPL-3.0-only), ADR-060 (client-core), ADR-061 (app sign-in, client documents).

## Context

The rules below were read on 2026-12-26 on the vendors' own pages. They change often: read them again before the first submission.

| | What it asks | What it shows in public |
|---|---|---|
| **F-Droid** | Free software only, built from source by F-Droid. No Firebase or Google Play Services library, or a build flavor without them | Nothing about a person |
| **A download from the project's release page** | Nothing today. In 2027 Google extends its developer verification to certified Android phones everywhere. An app whose developer is not verified then needs a one-time setup on the phone, or `adb`. Google's pages do not agree on how far this reaches for direct downloads | Nothing we could confirm |
| **Google Play, personal account** | An identity check. For a new account, a closed test with 12 people for 14 days | **Legal name**, country, email address |
| **Google Play, organization** | A legal entity with a D-U-N-S number | Legal name, D-U-N-S number, address, email address and phone number |
| **App Store, individual** | 99 USD a year | **Legal name**, as the seller |
| **App Store, organization** | 99 USD a year, a legal entity with a D-U-N-S number, its own domain and website | The entity's name |

So neither store can be used by a person who does not want their name in public. A project name is not accepted instead: Apple refuses trade names in so many words.

## Decision

### 1. Android first, outside the stores (Q169, proposed)

- The beta and 1.0 of the Android app are published on **F-Droid** and as an **APK on the project's release page**.
- **Google Play and the App Store wait** until there is a legal entity to publish for the project, or the maintainer chooses to use their own name.
- Until then an iPhone keeps the installed web app, which has offline reading and notifications.
- Consequences for the stack (#302): no proprietary library in any build. One build serves both channels.

### 2. Signing

- One Android signing key, for the life of the app. A lost key means that nobody can update: they would have to uninstall. A leaked one means that someone else can.
- The key is **not in CI**. CI builds the unsigned APK. The maintainer signs it on their own machine, and the key has two offline backups.
- The F-Droid build carries the same signature. F-Droid can publish an app with the developer's own signature when its build matches byte for byte. A user can then move between the two channels without losing data.
- That needs a **reproducible build**. CI builds each release twice, on different paths and at different times, and compares. A build that differs is not released.
- Each build records the commit and the integrity hash of the client-core tarball it contains, and shows both on its About page.

### 3. The app's identity

ADR-061 needs a client document and an association file on an https host that the publisher controls. They go on a static site that carries the project's name only. Its address becomes the default of `MAILROOM_APP_CLIENTS`.

### 4. A self-hoster's own build

1. Get the source of the release and check its tag.
2. Choose an application id under a domain you control.
3. Make your own signing key, and back it up.
4. Build with the command in the app's guide. It takes the application id and your host as parameters.
5. Sign the APK.
6. Put the client document, the association file with your key's fingerprint, and the redirect page (ADR-061 section 2) on your host.
7. Add the document's address to `MAILROOM_APP_CLIENTS` and restart Mailroom.
8. Install the app and sign in.

Notifications need no step of their own on Android (ADR-075).

### 5. The licence and the App Store

The App Store's terms add limits that the AGPL does not allow. A sole copyright holder can publish there anyway. Once others have contributed under the AGPL alone, that needs the permission of each. Signal solved this with an additional permission in its licence.

If the App Store stays a goal, such a permission has to be in the licence of client-core and the app, and in CONTRIBUTING.md, **before the first outside contribution to them**. This is a reading of the licences, not legal advice.

### 6. What the stores would ask of the product

| Requirement | Mailroom's answer | Needs code |
|---|---|---|
| Deleting the account in the app (Apple 5.1.1(v)) | Applies to apps in which an account can be made. Mailroom's accounts are made on the server, not in the app. The app says so and names the person who runs the server | A line in Settings |
| A demo account and a running server for review (Apple 2.1) | A public demo server with invented mail that is reset every day | Yes, a demo mode, and somebody to run it |
| Another sign-in beside a social one (Apple 4.8) | The app has no sign-in of its own: the server decides. To confirm with the full text | No |
| Encryption export questions | TLS and OpenPGP. **Not answered:** the page could not be read | To confirm |
| Privacy labels | The app sends nothing to the publisher. An iPhone app's push relay would be the exception (ADR-075) | No |

This closes nothing in #290: the two rows to confirm stay open until a store is chosen.

## Rejected

| Alternative | Why |
|---|---|
| Stores first | They need the maintainer's legal name in public, or a legal entity that does not exist |
| The signing key as a CI secret | Whoever can change a workflow could sign an app that reads people's mail |
| A separate key for each channel | Changing channels would mean uninstalling |

## Sources

[Apple: enrollment](https://developer.apple.com/programs/enroll/) · [Apple: review guidelines](https://developer.apple.com/app-store/review/guidelines/) · [Apple: account deletion](https://developer.apple.com/support/offering-account-deletion-in-your-app) · [Google Play: what is shown](https://support.google.com/googleplay/android-developer/answer/13628312) · [Google Play: testing](https://support.google.com/googleplay/android-developer/answer/14151465) · [Android developer verification](https://developer.android.com/developer-verification) · [F-Droid: inclusion](https://f-droid.org/docs/Inclusion_Policy/) · [F-Droid: reproducible builds](https://f-droid.org/docs/Reproducible_Builds/) · [Signal's licence change](https://signal.org/blog/license-update/)
