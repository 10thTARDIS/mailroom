# ADR-070: One-click unsubscribe (RFC 8058): the one request to an address from a message

- **Status:** Accepted (Q161, 2026-12-25). Shipped in 2.2.
- **Issue:** #390 (parent #7)
- **Amends:** `docs/hostile-content.md` §2.3, §2.10 and rule 10; feature matrix §6.

## Context

A message can offer three ways to unsubscribe: a link, a `mailto:`, and the one-click form of RFC 8058, a single `POST` to an https address with a fixed body. Mailroom offers the first two and refuses the third. `docs/hostile-content.md` says why: a request from the server to an address a stranger chose could be aimed at the operator's own network. It also says what would have to exist first: an ADR of its own, and an egress-restricted fetcher.

The fetcher now exists. `internal/egress` resolves a name once, refuses every address that is not public, and connects to the address it checked. The image proxy (ADR-026) already uses it for addresses out of a message, when the reader asks for remote images. So "the server never fetches for a message" is no longer the whole truth, and rule 10 needs a decision rather than an exception.

`mailroom-admin unsubscribe-report` counts, for one mailbox, how much mail offers the form with a valid signature that covers it. An operator can run it before deciding whether it matters to them. In ordinary mail the form is common, because large mailbox providers ask bulk senders for it.

## Decision

1. **A person presses the button and confirms.** The question names the sender and the host. One message at a time, never from a rule, an assistant, an API key or a scheduled job.
2. **Only when the sender provably wrote the address.** RFC 8058 section 4 asks for a DKIM signature that covers both `List-Unsubscribe` and `List-Unsubscribe-Post`. Mailroom checks it itself when the button is pressed, from the stored message, with `internal/dkimverify`. A header added on the way in is not covered. If a signature can't be checked, for example because an old key is gone from DNS, one-click is not used. The stored verdict of the receiving server is only good enough to decide whether to *offer* the button.
3. **A message with more than one of either header is refused,** as is one with more than one https address. Otherwise the signature could vouch for one and the request go to another. Encoded words (RFC 2047) are read first: they are not allowed in these headers, but many mailing services write them, and the signature covers them as they came.
4. **One request.** `POST`, https only, port 443, the body `List-Unsubscribe=One-Click`, no cookies, no credentials, no referrer, Mailroom's neutral User-Agent, ten seconds. Redirects are not followed (RFC 8058 section 3.1 forbids the sender to use them). The answer's status is read and its body is thrown away.
5. **No retry.** A 2xx is "accepted", any other answer is "refused by the sender", and no answer is "could not be reached". The link and the `mailto:` stay available in every case.
6. **It is recorded.** Activity lists each attempt with the sender, the host and the outcome, but not the address itself, which is often a key to the subscription. Pressing the button again within a day, on this or another message from the same sender to the same host, says it was already sent and asks.
7. **The browser learns nothing new.** The app gets "one-click is possible" and the host, not the address.

## What it tells the sender

That the address is in use, which any unsubscribe does and the dialog already says; and the server's network address in place of the browser's.

## Alternatives

- **Keep the refusal.** Nothing to build and the simplest promise. The reader goes on visiting pages that often ask them to sign in or to confirm.
- **Let the browser send it.** The sender's server would have to allow requests from other sites, which they don't. It would also carry the reader's cookies for that site.
- **Trust the stored verdict.** One DNS lookup less. A verdict says that *a* signature passed, not always which one, and the report has to approximate for the same reason.
- **Do it without a signature after a warning.** The reader can't judge a warning about a header they can't see.

## Consequences

- Rule 10 of `docs/hostile-content.md` reads: never fetch an address out of a message, except through `internal/egress`, on a person's explicit request, for remote images (ADR-026) and one-click unsubscribe (this ADR). Link previews and checking whether an unsubscribe worked stay forbidden.
- Two API methods, in revision 2 of `urn:mailroom:unsubscribe`: `Unsubscribe/check` says whether one-click can be offered, without the network, and `Unsubscribe/send` sends it. A new source in Activity.
- One table, `app.unsubscribe_requests`. The row is written as `pending` before the request, so two presses at once can't send two, and it holds the sender and the host because the audit log outlives an account and an address must not.
- A signature by any domain counts, as in RFC 8058: many senders have a mailing service sign for them. That is why the question names the host as well as the sender, and the signing domain too when it is not the sender's own. If the sender's own domain signed the two headers, only that signature counts: someone who changes the message on the way and signs it again can't stand in for it.
- Tests that must be able to fail: a signature that doesn't cover the headers, a second header added above the signed one, a passing signature that covers neither header next to a made-up one that claims both, a changed address signed again by someone else, a server that asks for the request again, an address on a private network, a redirect, and a double press.
