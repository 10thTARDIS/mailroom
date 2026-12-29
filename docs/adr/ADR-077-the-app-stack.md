# ADR-077: The app stack

- **Status:** Accepted on 2026-12-26, as proposed (Q173, Q174). Changed the same day for the stores (ADR-074, Q169).
- **Issue:** #302 (parent #5). Carried out by #303 and later.
- **Builds on:** ADR-060 (client-core), ADR-061 and ADR-062 (app sign-in and device keys), ADR-074 (how the apps are published), ADR-075 (notifications in the apps).

## Context

The spec leans towards one app for both systems that uses client-core again, with React Native or Capacitor. client-core was written to have no browser in it, but nobody had run it anywhere except in Node and in browsers.

## What was measured

On 2026-12-26 the 22 compatibility scenarios of ADR-060 (sign-in with a device key, sync, changing mail, the offline queue, sending, events, attachments) ran unchanged against a real server in each runtime. A soft key took the place of the phone's secure hardware, and a helper did the part of sign-in that happens in the system browser.

- **React Native** 0.89.1 with its own engine, Hermes, as a release build on Android 16.
- **Capacitor** 9.2.1 in the web view of the same Android system (Chromium 133).
- **WebKit** 27.2 on Linux, as the nearest thing to an iPhone's web view that runs without a Mac.
- Node 24 and Chromium 161 as controls.

| Scenarios | React Native as it comes | + a random source | + streaming | Capacitor, web requests | Capacitor, its HTTP bridge | Capacitor or WebKit, if the server allowed the app's origin |
|---|---|---|---|---|---|---|
| Sign-in, device key, refresh (5) | **0** | 5 | 5 | **0** | 5 | 5 |
| Connect and session (3) | **0** | 3 | 3 | **0** | 3 | 3 |
| Sync, views, threads (4) | **0** | **3** | 4 | **0** | 4 | 4 |
| Changing mail (3) | **0** | 3 | 3 | **0** | 3 | 3 |
| Offline queue, sending, changes from elsewhere, recovery (4) | **0** | 4 | 4 | **0** | 4 | 4 |
| Event stream (1) | **0** | **0** | 1 | **0** | **0** | 1 |
| Attachments (2) | **0** | **1** | **1** | **0** | 2 | 2 |
| **All 22** | **0** | **19** | **21** | **0** | **21** | **22** |

Why, for each number below 22:

- **React Native has no `crypto`.** Sign-in stops at the first proof, and everything after it needs a signed-in device. Apps usually add `getRandomValues` with a small native module. client-core only knew `randomUUID`. It now accepts both.
- **React Native's `fetch` gives no readable body**, so the event stream cannot work. With 25 lines over `XMLHttpRequest` it does.
- **React Native cannot make a `Blob` from bytes.** An app uploads a file the person picked, which works another way. The scenario was not changed to hide this.
- **A web view may not call another origin**, and the app is always another origin. The server would have to allow it.
- **Capacitor's bridge** avoids that, but hands an answer over only when it is complete, so an event stream never says anything.

### A redirect is followed although client-core forbids it

client-core asks for `redirect: "error"` on every request that carries a token. React Native's `fetch` and Capacitor's bridge **ignore this and follow**. In the test the `Authorization` header was dropped on the way to the other host, and the device proof was not. A refresh request carries its token in the body, and a 307 or 308 repeats the body.

The Mailroom server never redirects such a request. A broken or hostile proxy in front of it could.

- client-core now refuses an answer that came from another server, so nobody else's tokens are taken and nobody else can sign the device out. It cannot take back what was sent.
- **An app must bring its own transport that does not follow redirects**, in native code. The interface says so, and #303 tests it.

## Decision

### 1. React Native (Q173)

- client-core runs in it once three things are added: a random source, a transport of our own, and an upload from a file. The transport is needed for the redirects in any case and brings the streaming with it.
- Lists, gestures, text size and screen readers are the system's own.
- What Capacitor would save is the screens we have. They were made for a browser and have a phone layout, but the web app can be installed today and already is that app. A second one in a frame would add little.
- Capacitor has the harder place for a token: its page also shows mail, and a fault in the page would be next to the key.
- React Native itself is free software, and an app can be built without proprietary parts.

### 2. What the app brings

| Need | How |
|---|---|
| Requests | A native transport: no redirects, answers readable as they arrive, only the configured server |
| Random numbers | The system's, through a small native module |
| Device key | The phone's secure hardware (ADR-062) |
| Mail on the device | A database on the device behind the existing cache interface. React Native has no IndexedDB. #304 decides which |
| Plurals and relative times | At least one of `Intl.PluralRules`, `RelativeTimeFormat` and `Segmenter` is missing in Hermes. Those the catalog uses have to be added |
| Message bodies | A web view with no script, no network and no access to the app, for each message |

### 3. The oldest systems

- **Android 8.0** (API 26). React Native itself runs from 7.0. Notification channels, which ADR-075 needs, exist from 8.0.
- **iOS 17.4**, for sign-in that returns on a verified https address (ADR-061). That is the floor of the iPhone app (ADR-074).

### 4. Where it lives (Q174)

- A repository of its own, `mailroom-app`, with its own issues and releases, under AGPL-3.0-only. It takes client-core from this repository's releases, as any app would, so the compatibility promise of ADR-060 is tested by its first user.
- Issues #303 to #309 move there once it exists. Decisions about the server and client-core stay here.

## Rejected

| Alternative | Why |
|---|---|
| Capacitor | Section 1 |
| Two native apps | The rules of client-core, 1,100 tests' worth, written and kept in step two more times |
| Letting the server accept the app's origin (CORS) | Needed only for a web view. Such an app has the origin `https://localhost`, which is not its own: any other app or page there would be let in too |
| The app in this repository | Every change to a screen would wait for the server's tests, and an app release would be tied to a server release |

## Consequences

- The measurement is in `packages/client-core/compat/runtimes`, with how to run it. #303 runs the same bundle in the real app, on a phone too.
- **Not measured:** an iPhone. WebKit on Linux is not an iPhone's web view, and React Native on iOS uses another network layer. The iPhone app starts with running the same bundle on one, in the simulator of a hosted Mac first.
- Speed was not measured. #305 has to look at a long list and a large mailbox on an inexpensive phone.
