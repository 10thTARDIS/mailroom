# ADR-070: One-click unsubscribe (RFC 8058): the one request to an address from a message

- **Status:** Proposed. Waits for the maintainer (Q161). Nothing is built until it is accepted.
- **Issue:** #390 (parent #7)
- **Would amend:** `docs/hostile-content.md` §2.3, §2.10 and rule 10; feature matrix §6.

## Context

A message can offer three ways to unsubscribe: a link, a `mailto:`, and the one-click form of RFC 8058, a single `POST` to an https address with a fixed body. Mailroom offers the first two and refuses the third. `docs/hostile-content.md` says why: a request from the server to an address a stranger chose could be aimed at the operator's own network. It also says what would have to exist first: an ADR of its own, and an egress-restricted fetcher.

The fetcher now exists. `internal/egress` resolves a name once, refuses every address that is not public, and connects to the address it checked. The image proxy (ADR-026) already uses it for addresses out of a message, when the reader asks for remote images. So "the server never fetches for a message" is no longer the whole truth, and rule 10 needs a decision rather than an exception.

`mailroom-admin unsubscribe-report` counts, for one mailbox, how much mail offers the form with a valid signature that covers it. An operator can run it before deciding whether it matters to them. In ordinary mail the form is common, because large mailbox providers ask bulk senders for it.

## Decision

1. **A person presses the button and confirms.** The question names the sender and the host. One message at a time, never from a rule, an assistant, an API key or a scheduled job.
2. **Only when the sender provably wrote the address.** RFC 8058 section 4 asks for a DKIM signature that covers both `List-Unsubscribe` and `List-Unsubscribe-Post`. Mailroom checks it itself when the button is pressed, from the stored message, with `internal/dkimverify`. A header added on the way in is not covered. If a signature can't be checked, for example because an old key is gone from DNS, one-click is not used. The stored verdict of the receiving server is only good enough to decide whether to *offer* the button.
3. **A message with more than one of either header is refused,** as is one with more than one https address. Otherwise the signature could vouch for one and the request go to another.
4. **One request.** `POST`, https only, port 443, the body `List-Unsubscribe=One-Click`, no cookies, no credentials, no referrer, Mailroom's neutral User-Agent, ten seconds. Redirects are not followed (RFC 8058 section 3.1 forbids the sender to use them). The answer's status is read and its body is thrown away.
5. **No retry.** A 2xx is "accepted", any other answer is "refused by the sender", and no answer is "could not be reached". The link and the `mailto:` stay available in every case.
6. **It is recorded.** Activity lists each attempt with the sender, the host and the outcome, but not the address itself, which is often a key to the subscription. Pressing the button again within a day says it was already sent and asks.
7. **The browser learns nothing new.** The app gets "one-click is possible" and the host, not the address.

## What it tells the sender

That the address is in use, which any unsubscribe does and the dialog already says; and the server's network address in place of the browser's.

## Alternatives

- **Keep the refusal.** Nothing to build and the simplest promise. The reader goes on visiting pages that often ask them to sign in or to confirm.
- **Let the browser send it.** The sender's server would have to allow requests from other sites, which they don't. It would also carry the reader's cookies for that site.
- **Trust the stored verdict.** One DNS lookup less. A verdict says that *a* signature passed, not always which one, and the report has to approximate for the same reason.
- **Do it without a signature after a warning.** The reader can't judge a warning about a header they can't see.

## Consequences

- Rule 10 of `docs/hostile-content.md` would read: never fetch an address out of a message, except through `internal/egress`, on a person's explicit request, for remote images (ADR-026) and one-click unsubscribe (this ADR). Link previews and checking whether an unsubscribe worked stay forbidden.
- New API method, a revision of `urn:mailroom:unsubscribe`, and an Activity entry.
- Tests that must be able to fail: a signature that doesn't cover the headers, a second header added above the signed one, an address on a private network, a redirect, and a double press.
