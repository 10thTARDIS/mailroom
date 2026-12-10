# Compatibility rules

From 2.0.0, Mailroom's API carries a compatibility promise (ADR-060 §3). This
page is that promise.

## What is covered

- JMAP core and mail as Mailroom implements them, with the
  [deviations](deviations.md) listed (they are part of the contract until fixed).
- Every `urn:mailroom:*` capability marked `stable`: its capability object,
  methods, arguments, results, errors and object properties.
- The HTTP routes under `/jmap` and `/.well-known/jmap`, their
  [authentication](authentication.md) and status codes.
- The client package's entry points and every symbol marked `@public`.

Not covered: the web app's interface, anything marked `experimental` or
`@internal`, admin command-line tools, and the database.

## Three version layers

- **A breaking change gets a new URN.** `urn:mailroom:desk:v2` is a new
  capability; the unsuffixed URN is version 1. A server can advertise both
  during a deprecation window, and each client declares in `using` which one it
  speaks.
- **An additive change raises the capability's `revision`.** It starts at 1 for
  every capability at 2.0.0. Each page's revision history says what each
  revision added. A client that needs an addition checks `revision >= n`.
- **The client package follows the release's version**, in lockstep with the
  server.

## Stability

- `stable`: changes only additively. A change that would break a client is a new
  URN.
- `experimental`: may change incompatibly in a MINOR release, with a changelog
  entry. A capability graduates to stable in a MINOR release, never back.

## Additive changes (MINOR release, revision + 1)

- a new capability, method, optional argument, result property or object
  property;
- a new value in a vocabulary (clients must tolerate unknown values unless a page
  says otherwise);
- a new set error type on a method that already treats unknown error types as a
  generic failure;
- a looser limit (a larger maximum, a newly accepted format);
- for the package: a new export, a new optional parameter, a new optional
  interface member with a default.

## Breaking changes (new URN; the old one is removed only in a MAJOR release)

- removing or renaming a method, argument, property or capability;
- changing a property's type, meaning, default or nullability;
- making an optional argument required;
- a stricter limit or validation that refuses requests that used to succeed;
- changing what an existing error means, or which state string a write advances;
- anything that makes `/changes` deltas differ for the same history;
- for the package: removing or changing the type of a `@public` symbol, or adding
  a required member to a host interface.

**Security fixes are the exception:** a change that closes a vulnerability may
refuse requests that used to succeed, in any release, with the changelog saying
so.

## Deprecation

Something to be removed is first marked in its capability object:

```json
"deprecated": { "successor": "urn:mailroom:desk:v2", "notBefore": "2027-09-01" }
```

and in this reference and the changelog. It keeps working, unchanged, until at
least `notBefore` (at least six months, and at least one MINOR release in which
the successor and the deprecated form are both advertised), and is removed only
in a MAJOR release after that date.
