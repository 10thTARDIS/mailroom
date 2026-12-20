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
- **Read receipts (RFC 9007) are manual only.** `MDN/send` sends a receipt only
  because a person asked: a disposition naming `automatic-action` or
  `mdn-sent-automatically` is refused with `invalidProperties`,
  `includeOriginalMessage: true` is refused, an Email already carrying
  `$mdnsent` answers `mdnAlreadySent`, and junk, trashed and own messages are
  refused. The method is not available to API keys. A receipt is a tracking
  signal, like a remote image.
- **Some methods are refused to API keys and to app devices.** Each method's
  section says when. The refusal is a method error, never a silent no-op.
- **`/changes` is exact.** Every write that changes an object a client can see
  advances that type's state, and `/changes` returns exactly the objects that
  changed. When the server can no longer compute a delta it answers
  `cannotCalculateChanges`, and the client re-reads.
