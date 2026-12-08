// SPDX-License-Identifier: AGPL-3.0-only

// host: The key-value storage interface and its in-memory default, and the offline reading cache (ADR-059). The remaining host interfaces arrive in a later increment of ADR-060.
// Entry point `@mailroom/client-core/host` (ADR-060 section 2).

export * from "../storage";
export * from "../offlineCache";
export * from "../offlineMirror";
