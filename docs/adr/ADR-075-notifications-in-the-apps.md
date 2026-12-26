# ADR-075: Notifications in the apps: Web Push on Android, a relay only for an iPhone app

- **Status:** Proposed. Section 2 waits for the maintainer's answer (Q170).
- **Issue:** #292 (parent #95). Carried out by #293–#296.
- **Builds on:** ADR-016 (Web Push), ADR-061 (devices), ADR-073 (what a notification says), ADR-074 (publishing).

## Context

#95 expected that every app needs credentials of the app's publisher at Apple and Google, and so a relay that all servers send through. For Android that is no longer so:

- **UnifiedPush** is an open standard for Android. An app on the phone (the distributor, such as ntfy) receives the messages. Its messages must be encrypted as RFC 8291 says, and the server is told to use an ordinary Web Push library. That is what Mailroom already sends to browsers.
- **Google's own service accepts Web Push** with the sending server's VAPID key. The UnifiedPush project has a library that registers for it on the phone without Firebase. No publisher's credential is involved.

Apple has no such way. Only the holder of the app's key can send to an iPhone app.

## Decision

### 1. Android: the Web Push that exists

- The app registers through UnifiedPush. With a distributor on the phone, it uses the one the user chose. Without one, and with Google's services, it uses Google's. Without either, the app says that it can only check for mail from time to time, and does that.
- The server gets an https endpoint and two keys, exactly as from a browser, and sends with the same code and the same VAPID key. No relay, no new credential and no setting for the operator.
- The rules for a browser's endpoint hold: https only, public addresses only, through `internal/egress`.
- **To prove first (#294):** a message from Mailroom's sender arrives through ntfy, and through Google's service, on a phone with and without Google. Also that the library for Google's service contains nothing F-Droid refuses. If it does, the F-Droid build leaves it out.

### 2. iPhone: no relay now (Q170, proposed)

- There is no iPhone app until there is someone to publish it (ADR-074). The installed web app gets notifications today, without a relay.
- When an iPhone app is built, it needs a relay that the publisher runs. What is settled now:
  - Each message is encrypted for the phone (RFC 8291) before the relay sees it. The app decrypts it on the phone.
  - The relay learns the phone's token, the address of the server that sends, and the times. It keeps the token only as long as the phone is registered, and no log of messages.
  - A phone gives its server a token made by the relay, never Apple's own, so that a server can write only to phones that asked for it. The number for each phone and day is limited.
  - The relay is free software in the same repository, so that a self-hoster who builds their own app can run their own.

### 3. The same on every channel

- **A registration belongs to a device** (ADR-061). It is made by a method only a device can call, listed with the device, and deleted when the device signs out or is revoked.
- **Which mail notifies** is decided once, in `internal/notify`: modes, quiet hours, VIPs, muted conversations and bundles. A channel only delivers.
- **What it says** follows ADR-073: a count, or sender and subject where the user turned that on for this device. It is encrypted on every channel, so a distributor that somebody else runs sees neither.
- **Security alerts** arrive during quiet hours, as in the browser (ADR-042 section 6).
- **Archive and Reply** use the device's own token, for the two calls ADR-073 names. While the phone is locked, Archive works and Reply asks to unlock.

## Rejected

| Alternative | Why |
|---|---|
| A relay for both systems | Android does not need one, and it would see when each user gets mail |
| Firebase with the publisher's key | Needs a relay, and F-Droid refuses the library |
| Every operator builds their own app | Possible (ADR-074 section 4), but too much to ask of everyone |
| Only checking from time to time | The phone decides when, often hours later. It stays as the last resort |

## Consequences

- #294 comes before #295, and #295 shrinks to the iPhone part and waits.
- #9's buttons are the same on the web and on Android.

## Sources

[UnifiedPush for developers](https://unifiedpush.org/developers/intro/) · [UnifiedPush Android specification](https://unifiedpush.org/developers/spec/android/) · [UnifiedPush: Web Push and Google's service](https://unifiedpush.org/news/20250131_push_for_decentralized/)
