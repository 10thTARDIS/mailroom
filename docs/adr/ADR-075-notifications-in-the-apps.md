# ADR-075: Notifications in the apps: Web Push on Android, a relay for the iPhone

- **Status:** Accepted on 2026-12-26. The proposal was to wait with the relay. The maintainer chose to plan and build it now (Q170).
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
- Tried with a real ntfy server (2.39): it accepts Mailroom's requests, VAPID header included, and hands on the encrypted bytes unchanged. The distributor's server needs an `https` address on the internet: one on a private network is refused, as for every endpoint.
- The server gets an https endpoint and two keys, exactly as from a browser, and sends with the same code and the same VAPID key. No relay, no new credential and no setting for the operator.
- The rules for a browser's endpoint hold: https only, public addresses only, through `internal/egress`.
- **Checking from time to time (#308):** the app registers the phone as one that fetches. The server decides and words each notification as for every other device, and keeps it until the phone asks (`AppDevice/collect`): at most 20 of each kind, so that a lot of mail cannot push out a security alert, for at most three days. The phone says what it has shown, so an answer that got lost loses nothing. One about a message that was read meanwhile is dropped. The app asks when Android lets it, about every 15 minutes at best.
- **To prove first (#294):** a message from Mailroom's sender arrives through ntfy, and through Google's service, on a phone with and without Google.

### 2. iPhone: a relay the publisher runs (Q170)

- **Each message is encrypted for the phone** (RFC 8291) before the relay sees it. An extension of the app decrypts it on the phone.
- **To the server the relay is an ordinary Web Push service.** The phone gives its server an https endpoint at the relay and two keys, as a browser does. The server sends with the code and the VAPID key it has. It needs no setting and no account at the relay.
- **The endpoint is a random name the relay made**, never Apple's own token. A server can write only to phones that gave it one. The relay accepts messages for an endpoint only from the VAPID key it was made for.
- **What the relay stores:** the endpoint, Apple's token, the VAPID key and the day of the last message. An endpoint goes when the phone signs out, when Apple says that the app is gone, or after 90 days without use.
- **What it can learn:** the address of each server that sends, and when each phone is notified. It keeps no log of messages. The app says this before notifications are turned on.
- **Limits:** the size of a message, a number for each endpoint and hour, and a number of new endpoints for each address.
- **Who may make an endpoint:** any copy of the app. Apple's App Attest can prove that a request comes from the real app. The relay asks for it when abuse makes it necessary, not from the first day.
- It is a small program of its own in this repository, `mailroom-relay`, under the same licence. A self-hoster who builds their own app runs their own relay. The app takes the relay's address when it is built.
- When the relay is down, notifications are missing and nothing else is: the app gets its mail from the server.

### 3. The same on every channel

- **A registration belongs to a device** (ADR-061). It is made by a method only a device can call, listed with the device, and deleted when the device signs out or is revoked. The method is `AppDevice/setPush`. It stores a row in the table browsers already use, bound to the device's session, so sign-out needs nothing new. A device has one registration. One whose sign-in has lapsed gets nothing.
- **Which mail notifies**, and what else does, is decided once, in `internal/notify`: modes, quiet hours, VIPs, muted conversations and bundles. A channel only delivers.
- **What it says** follows ADR-073: a count, or sender and subject where the user turned that on for this device. It is encrypted on every channel, so a distributor that somebody else runs sees neither.
- **Security alerts** arrive during quiet hours, as in the browser (ADR-042 section 6).
- **Archive and Reply** use the device's own token, for the two calls ADR-073 names. While the phone is locked, Archive works and Reply asks to unlock.

## Rejected

| Alternative | Why |
|---|---|
| A relay for both systems | Android does not need one, and it would see when each user gets mail |
| Firebase with the publisher's key | Needs a relay |
| Every operator builds their own app | Possible (ADR-074 section 4), but too much to ask of everyone |
| Only checking from time to time | The phone decides when, often hours later. It stays as the last resort |

## Consequences

- #295 shrinks to the iPhone part. The relay can be built and tested against a stand-in for Apple's service. Only the last step needs the publisher's key.
- #9's buttons are the same on the web and on Android.

## Sources

[UnifiedPush for developers](https://unifiedpush.org/developers/intro/) · [UnifiedPush Android specification](https://unifiedpush.org/developers/spec/android/) · [UnifiedPush: Web Push and Google's service](https://unifiedpush.org/news/20250131_push_for_decentralized/)
