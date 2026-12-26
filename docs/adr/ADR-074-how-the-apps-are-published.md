# ADR-074: How the apps are published, signed and built

- **Status:** Accepted on 2026-12-26. The proposal was Android first, on F-Droid. The maintainer chose the app stores, under their own name (Q169).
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

So a store shows the name of the person who publishes there. A project name is not accepted instead: Apple refuses trade names in so many words.

## Decision

### 1. Google Play and the App Store (Q169)

- Both apps are published in the stores by the maintainer as a person. The stores show their name. **This repository and the app's do not**: they say "the publisher".
- **Android is built first**, because the measurement of ADR-077 ran there and no Mac is needed. The iPhone app follows from the same code, and does not wait for the Android app's 1.0.
- The way to 1.0: internal testing on Google Play and TestFlight, then the closed test Google asks of a new account (12 people for 14 days), then both stores.
- F-Droid is not a goal. Nothing is added that would rule it out without a reason: no Firebase, no advertising, no statistics.
- The installed web app stays, for people who want neither store.

### 2. Signing

- **Google Play** signs what people install, with a key Google makes and holds. The maintainer holds an upload key. If it leaks or is lost, Google replaces it.
- **Apple** signs with a certificate of the maintainer's account.
- Neither key is a plain secret in CI. CI builds and tests every change. A release is signed on the maintainer's machine, or in a protected environment that runs only for a tag and only after the maintainer approves it. Which of the two is decided when the first release is built.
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

Notifications need no step of their own on Android. On an iPhone they need the self-hoster's own Apple key and relay (ADR-075).

### 5. The licence and the App Store

The App Store's terms add limits that the AGPL does not allow. A sole copyright holder can publish there anyway. Once others have contributed under the AGPL alone, that needs the permission of each. Signal solved this with an additional permission in its licence.

The App Store is now a goal, so such a permission has to be in the licence of client-core and the app, and in CONTRIBUTING.md, **before the first outside contribution to them**. Its text is a question of its own (Q177). This is a reading of the licences, not legal advice.

### 6. What the stores would ask of the product

| Requirement | Mailroom's answer | Needs code |
|---|---|---|
| Deleting the account in the app (Apple 5.1.1(v)) | Applies to apps in which an account can be made. Mailroom's accounts are made on the server, not in the app. The app says so and names the person who runs the server | A line in Settings |
| A demo account and a running server for review (Apple 2.1) | A public demo server with invented mail that is reset every day | Yes, a demo mode, and somebody to run it |
| Another sign-in beside a social one (Apple 4.8) | Not needed. The rule leaves out an app that is a client for a service where people sign in to their mail directly | No |
| Encryption export questions (Apple) | Asked for every version. The app uses TLS and shows mail the server has decrypted; it does no OpenPGP itself. Whether that needs a document for the United States or France **has to be answered in App Store Connect** when the app is set up | A line in the app's settings file |
| Privacy labels | The app sends nothing to the publisher, except that the relay for the iPhone learns a phone's token and when it is notified (ADR-075). Both stores are told so | No |
| Trader status in the EU | Someone who publishes a free app outside their profession is probably not a trader. Apple asks everyone, and shows an address and phone number only for a trader. The publisher decides | No |

Still open in #290: the answers to Apple's encryption questions.

## Rejected

| Alternative | Why |
|---|---|
| F-Droid and downloads first | The proposal here. It avoids a name in public, but most people look in the store of their phone, and an iPhone app has no other way |
| An organization as the publisher | A legal entity that does not exist |
| The signing key as a CI secret | Whoever can change a workflow could sign an app that reads people's mail |

## Sources

[Apple: enrollment](https://developer.apple.com/programs/enroll/) · [Apple: review guidelines](https://developer.apple.com/app-store/review/guidelines/) · [Apple: account deletion](https://developer.apple.com/support/offering-account-deletion-in-your-app) · [Google Play: what is shown](https://support.google.com/googleplay/android-developer/answer/13628312) · [Google Play: testing](https://support.google.com/googleplay/android-developer/answer/14151465) · [Android developer verification](https://developer.android.com/developer-verification) · [F-Droid: inclusion](https://f-droid.org/docs/Inclusion_Policy/) · [F-Droid: reproducible builds](https://f-droid.org/docs/Reproducible_Builds/) · [Signal's licence change](https://signal.org/blog/license-update/)
