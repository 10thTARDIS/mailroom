# ADR-078: How an app finds its server

- **Status:** Proposed. Section 1 waits for the maintainer's answer (Q175).
- **Issue:** #287 (parent #97).
- **Builds on:** ADR-050 (authorization server metadata), ADR-061 (app sign-in), RFC 8620 section 2.2 (finding a JMAP server), RFC 8414.

## Context

Everyone's Mailroom is at another address, so the app has to ask. What the person types leads to a page where they enter their password, which makes this the best place to trick them.

#287 suggested a new document at `/.well-known/mailroom`. RFC 8615 says that such a name must be registered, and the two things the app needs already have standard places:

- `/.well-known/jmap` leads from a mail domain to its JMAP server. Mailroom serves it.
- `/.well-known/oauth-authorization-server` names the server's `issuer` and where to sign in. Mailroom serves it to everyone.

## Decision

### 1. The person types a server address or an email address (Q175, proposed)

- `mail.example.com` is used as it is, always with https.
- For `ann@example.com` the app asks `https://example.com/.well-known/jmap`. A redirect there names the server. The app reads where it points and does not follow it. When `example.com` answers itself, it is the server.
- Only the domain is contacted. The part before the @ is sent to nobody. The app may fill it in on the sign-in page later.
- When a domain names no server, which is what the large mail providers do, the app says so and asks for the server's address. It guesses no names such as `mail.` or `webmail.`: whoever holds that name would get the sign-in.
- For the redirect an administrator needs one line on the website of the mail domain. The administrator's guide will show it.

### 2. What is checked before the browser opens

1. https with a certificate the phone trusts. There is no "continue anyway".
2. The metadata's `issuer` is exactly the address it was fetched from. Every address in it is on that origin.
3. The metadata says that this is a Mailroom server that signs in apps. The server adds one member for that, `mailroom_app_sign_in: true`, only while app sign-in is on. RFC 8414 allows members of one's own.
4. The app shows the server's host by itself, in full, with **Continue** and **Change**. When it is not in the domain that was typed, the page says so: "example.com says its mail is at mail.example.net".
5. A host with letters outside a to z is shown in both its forms.

After sign-in the app checks that the answer names the same `issuer`, as ADR-061 already asks. It keeps that server for this account. A server that moves is a new sign-in: nothing the old address says makes the app send its token elsewhere.

### 3. What the server does not say

#287 also wanted the capability revisions there. They stay in the session, which needs a sign-in. In public they would tell everyone which release a server runs, and the app needs them only afterwards.

## Threats

| Threat | What stops it |
|---|---|
| A look-alike of the person's server | Nothing the app checks can prove which server someone meant. It shows the host in full and opens the system's browser, where a password manager or passkey stays silent on a wrong host |
| Someone changes the mail domain's website | They can point new sign-ins at their own server. The person sees another domain named. Devices already signed in are not affected |
| Forged DNS answers | The certificate. DNS `SRV` records are not used, because RFC 8620 section 8.3 warns that they can be forged |
| A server that names another one's sign-in page | Check 2 |
| A redirect to plain http, or to an address with a user name in it | Refused |

## Rejected

| Alternative | Why |
|---|---|
| Our own well-known document | It would have to be registered, and it repeats what two standard ones say |
| Only the server's address | Simplest and safest, and it stays possible. But people know their email address and often not the server |
| A list of known servers kept by the project | The project would learn who runs one |
| A QR code in Settings | A good addition later, for someone already signed in on a computer. It leads to the same checks |

## Consequences

- To build: the member in the metadata, a function in client-core that goes from what was typed to a checked server, with tests for each refusal, a page in `docs/api/`, and a section in the administrator's guide.
- A server whose certificate comes from a private authority does not work with the app unless the phone's system trusts that authority. Android apps ignore the ones a person adds unless they ask for them. The app will not, until someone needs it.
- The app's transport has to show a redirect without following it (ADR-077).
