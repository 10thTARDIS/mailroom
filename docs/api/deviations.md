# Deviations from the RFCs

Mailroom implements RFC 8620 core semantics and a subset of RFC 8621, with its
own features as capabilities (spec §13). These are the places where its JMAP
differs from the RFCs. Each is part of the compatibility promise until it is
fixed, and fixing one is announced in the changelog.

## Not implemented

- **WebSocket push** (RFC 8887). Push is the event source
  (`/jmap/eventsource`, RFC 8620 §7.3) and Web Push (`urn:mailroom:push`).
- **Quotas** (RFC 9425) and other JMAP extensions not listed in the session.

## Behaviour a client should know

- **The session's URLs are absolute.** RFC 8620 allows relative URLs; Mailroom
  always sends absolute ones, so a stock client can use them as they are.
- **Labels are a Mailroom capability.** Mailbox semantics follow RFC 8621;
  Mailroom's labels (`urn:mailroom:labels`) are separate objects that also
  appear as keywords on the mail server where an account mirrors them.
- **API keys cannot download blobs.** The session a key receives still carries
  `downloadUrl`, but `/jmap/download` refuses keys (ADR-042 §3). This is the one
  failure the third-party JMAP client conformance run is allowed
  (`internal/api/testdata/jmapclient-known-gaps.txt`).
- **Some methods are refused to API keys and to app devices.** Each method's
  section says when. The refusal is a method error, never a silent no-op.
- **Two `/set` methods do not check `ifInState`.** `Thread/set`
  (`urn:mailroom:organize`) accepts the argument and ignores it, and
  `ContactKey/set` (`urn:mailroom:pgp`) has no state to check. RFC 8620 §5.3
  says a mismatched `ifInState` must fail with `stateMismatch`; on these two
  methods it does not, so a client must not rely on it there.
- **`/changes` is exact.** Every write that changes an object a client can see
  advances that type's state, and `/changes` returns exactly the objects that
  changed. When the server can no longer compute a delta it answers
  `cannotCalculateChanges`, and the client re-reads.
