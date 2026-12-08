// SPDX-License-Identifier: AGPL-3.0-only

// The package root, `@mailroom/client-core`: the four entry points together
// (ADR-060 section 2). Nothing here is DOM-dependent; the package compiles
// without the DOM lib.

export * from "./entries/jmap";
export * from "./entries/sync";
export * from "./entries/host";
export * from "./entries/mail";

// `RemoteAllow` is declared twice: the wire object in `jmap/types` and the
// client's own copy in `remoteAllows` (re-exported through `mail`). At the root
// the name means the wire object; `@mailroom/client-core/mail` has the other.
export type { RemoteAllow } from "./entries/jmap";
