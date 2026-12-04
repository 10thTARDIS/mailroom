// SPDX-License-Identifier: AGPL-3.0-only

// Package serverfilter is the model, the validator and the Sieve renderer for
// Mailroom's server-side filters (#29, ADR-057).
//
// A filter is a structured value, never Sieve text: a match (all or any of up
// to ten conditions on From, To or Cc, Subject, List-Id or a named header) and
// the actions to take (move to a folder, mark as read, flag, stop). The
// renderer turns the validated list into a block of Sieve that internal/
// outofoffice puts after the out-of-office reply in the one script "mailroom".
//
// Two rules hold the package together:
//
//   - Nothing a user types is ever Sieve syntax. Values and folder names go
//     through sieve.Quote (or sieve.QuoteSuffixPattern for "ends with", where
//     the user's own "*" and "?" are made literal); the filter's name is stored
//     and shown but never rendered, not even into a comment; the validator
//     refuses control characters, so a quoted string never spans a line.
//   - There is no action that destroys or sends mail: no discard, reject,
//     ereject or redirect. The vocabulary of ActionKind is closed, and
//     Validate names those four when it is offered one (ADR-057 §3).
package serverfilter
