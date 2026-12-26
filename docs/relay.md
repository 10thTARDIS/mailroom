# The notification relay

`mailroom-relay` passes notifications from Mailroom servers to iPhones ([ADR-075](adr/ADR-075-notifications-in-the-apps.md)).

**You don't need it to run a Mailroom server.** It is for whoever publishes the app: Apple lets only the holder of the app's key send notifications to it. People who use the published app use the publisher's relay. If you build the app yourself, under your own Apple account, you run your own relay.

## What it sees

| It has | It never has |
|---|---|
| The address of each server that sends, while it sends | What a message says, who wrote it, its subject |
| For each phone and server: an endpoint, Apple's token, the server's public key, the day of the last message | Names, email addresses, a list of messages, times |

Each message is encrypted for the phone before it leaves the server. The relay has no key to it, and refuses a message that is not encrypted. Its log has no endpoint, no token and no address in it.

## Set it up

1. In Apple's developer account, make a key for Apple Push Notifications (**Certificates, Identifiers & Profiles**, then **Keys**). You get a `.p8` file once. Note the key's id and your team id.
2. Build the image: `docker build --target relay -t mailroom-relay .`
3. Run it behind a web server that has a certificate:

```yaml
services:
  relay:
    image: mailroom-relay
    restart: unless-stopped
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    environment:
      MAILROOM_RELAY_ORIGIN: https://push.example.com
      MAILROOM_RELAY_APPLE_KEY_FILE: /run/secrets/apple_key
      MAILROOM_RELAY_APPLE_KEY_ID: ABCDE12345
      MAILROOM_RELAY_APPLE_TEAM_ID: FGHIJ67890
      MAILROOM_RELAY_APPLE_TOPIC: com.example.mail
      MAILROOM_RELAY_TRUSTED_PROXIES: 172.16.0.0/12
    secrets: [apple_key]
    volumes: ["relay:/var/lib/mailroom-relay"]
    ports: ["127.0.0.1:8090:8090"]
secrets:
  apple_key:
    file: ./apple_key.p8
volumes:
  relay:
```

The key file must be readable by user 65532, which the relay runs as.

4. Ask `https://push.example.com/healthz`. `"apple": "ready"` means that the settings were read. Apple itself is asked with the first message: `"refused"` then means that the key, one of the ids or the topic is wrong, and the log says which answer Apple gave.

**Turn off the web server's access log for this address**, or leave the path out of it. The path holds the endpoint, and the time of each request is a log of when someone gets mail.

## Settings

| Variable | Default | What it is |
|---|---|---|
| `MAILROOM_RELAY_ORIGIN` | none, needed | The public https address, without a path. Endpoints start with it, so changing it ends all of them. |
| `MAILROOM_RELAY_APPLE_KEY_FILE`, `_KEY_ID`, `_TEAM_ID`, `_TOPIC` | none | Apple's key and what it is for. The topic is the app's bundle id. Without all four the relay runs, says `"not set up"`, and sends nothing. |
| `MAILROOM_RELAY_LISTEN` | `:8090` | Where it listens. |
| `MAILROOM_RELAY_DATA` | `/var/lib/mailroom-relay/endpoints.jsonl` | The file with the endpoints. |
| `MAILROOM_RELAY_TRUSTED_PROXIES` | none | Addresses or ranges of your web server. Set it, or all phones count as one address and the limit below stops new ones. |
| `MAILROOM_RELAY_MESSAGES_PER_HOUR` | 120 | For each endpoint. |
| `MAILROOM_RELAY_NEW_ENDPOINTS_PER_HOUR` | 30 | For each address. For IPv6 it is for each network of 64 bits, four times as many for 56 bits, and sixteen times as many for 48. |
| `MAILROOM_RELAY_ALL_NEW_ENDPOINTS_PER_HOUR` | 5000 | For everyone together. |

## Keep the data

Back up the data file. When it is lost, servers are told that every endpoint is gone and forget them, and each phone gets no notifications until its app is opened again. Mail is not affected: the app gets it from the server.

An endpoint is removed when the phone signs out, when Apple says that the app is no longer there, and after 90 days without a message. Only one relay can use a data file.

## The interface

| Request | Who | What |
|---|---|---|
| `POST /v1/endpoints` with `{"token", "sandbox", "vapidKey"}` | the app | Makes an endpoint, after Apple confirmed that there is such a phone: `201 {"endpoint": "https://push.example.com/p/…"}`. `token` is Apple's device token in hexadecimal digits, `vapidKey` the server's `vapidPublicKey`, `sandbox` is true for an app built for Apple's test system. |
| `POST /p/…` | the server | Web Push (RFC 8030): `aes128gcm`, a VAPID authorization from the key the endpoint was made for, and `TTL`. At most 2,900 bytes. `201` when Apple took it, `404` or `410` when the endpoint is gone. |
| `DELETE /p/…` | the app | Ends the endpoint. |
| `GET /healthz` | you | `{"status": "ok", "apple": "ready"}`, or `"not set up"` or `"refused"`. |

The app gets `{"aps": {…, "mutable-content": 1}, "m": "…"}`. Its notification extension decodes `m` (base64url), decrypts it (RFC 8291), and shows what is in it.
