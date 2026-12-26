// SPDX-License-Identifier: AGPL-3.0-only

// host: The host interfaces an app implements (HttpTransport, AuthProvider, ServerOrigin, Random, BlobLike) with their browser defaults, the key-value storage interface and its in-memory default, finding a server from what a person typed (ADR-078), and the offline reading cache (ADR-059).
// Entry point `@mailroom/client-core/host` (ADR-060 section 2).

export * from "../host";
export * from "../deviceAuth";
export * from "../dpop";
export * from "../findServer";
export * from "../storage";
export * from "../offlineCache";
export * from "../offlineMirror";
