// SPDX-License-Identifier: AGPL-3.0-only

// THE WEB-PLATFORM TYPES THE CLIENT-CORE NEEDS, AND NO MORE (ADR-060 section 1).
//
// The package compiles with `lib: ["ES2022"]` and no DOM, so a browser global
// that is not declared here is a type error: that is the point. Every name below
// is something the core genuinely uses and that every target runtime provides
// (a browser, Node 18+, React Native's engine). Each is declared as the smallest
// subset the core calls, not as the full DOM interface, so a host implementing
// it has the least to supply.
//
// This file is only part of the package's own compile (tsconfig `include`). The
// web app compiles the package source against the real DOM lib instead, and does
// not load this file, so there is one definition of each name in each program.
//
// The larger ones (fetch, the reading cache's backend) are reached through the
// named host interfaces an app implements (host.ts: HttpTransport, AuthProvider,
// ServerOrigin, Random; and KeyValueStorage, OfflineCacheBackend, MirrorEnv). The
// declarations here are the types those interfaces are written in terms of.

// --- Timers and scheduling ---------------------------------------------------
declare function setTimeout(handler: () => void, ms?: number): unknown;
declare function clearTimeout(handle: unknown): void;

// --- Text and bytes ----------------------------------------------------------
declare class TextEncoder {
  encode(input?: string): Uint8Array;
}
declare class TextDecoder {
  constructor(label?: string, options?: { fatal?: boolean });
  decode(input?: Uint8Array, options?: { stream?: boolean }): string;
}
declare function btoa(data: string): string;

interface BlobPropertyBag {
  type?: string;
}
declare class Blob {
  constructor(parts?: (ArrayBuffer | Uint8Array | string)[], options?: BlobPropertyBag);
  readonly size: number;
  readonly type: string;
}

// --- Diagnostics -------------------------------------------------------------
declare const console: { warn(...args: unknown[]): void };

// --- Cancellation ------------------------------------------------------------
interface AbortSignal {
  readonly aborted: boolean;
}
declare class AbortController {
  readonly signal: AbortSignal;
  abort(): void;
}

// --- Randomness --------------------------------------------------------------
interface Crypto {
  randomUUID?(): string;
  getRandomValues?<T extends Uint8Array>(array: T): T;
}
declare var crypto: Crypto | undefined;

// --- HTTP --------------------------------------------------------------------
interface Headers {
  get(name: string): string | null;
}
interface Response {
  readonly ok: boolean;
  readonly status: number;
  readonly type: string;
  /** Empty or absent in runtimes that do not say. */
  readonly url?: string;
  readonly redirected?: boolean;
  readonly headers: Headers;
  json(): Promise<unknown>;
  arrayBuffer(): Promise<ArrayBuffer>;
  /** The streamed body, for runtimes whose fetch can stream (fetchEventStream). */
  readonly body: {
    getReader(): {
      read(): Promise<{ done: boolean; value?: Uint8Array }>;
      cancel(): Promise<void>;
    };
  } | null;
}
interface RequestInit {
  method?: string;
  headers?: Record<string, string>;
  body?: string | Blob;
  credentials?: "include" | "same-origin" | "omit";
  redirect?: "follow" | "manual" | "error";
  signal?: AbortSignal;
}
declare function fetch(input: string, init?: RequestInit): Promise<Response>;

// --- Server-sent events (the web default push channel) -----------------------
interface MessageEvent<T = unknown> {
  readonly data: T;
}
declare class EventSource {
  constructor(url: string);
  onopen: (() => void) | null;
  onerror: (() => void) | null;
  addEventListener(type: string, listener: (ev: MessageEvent) => void): void;
  close(): void;
}

// --- IndexedDB (the offline reading cache, ADR-059) --------------------------
// The subset OfflineCache calls. An app either supplies an IndexedDB-compatible
// implementation of it, or passes null to turn the cache off.
type IDBTransactionMode = "readonly" | "readwrite";
interface IDBRequest<T = unknown> {
  readonly result: T;
  readonly error: { name: string; message: string } | null;
  onsuccess: (() => void) | null;
  onerror: (() => void) | null;
}
interface IDBOpenDBRequest extends IDBRequest<IDBDatabase> {
  onupgradeneeded: (() => void) | null;
  onblocked: (() => void) | null;
}
interface IDBObjectStore {
  put(value: unknown): IDBRequest;
  get(key: string): IDBRequest;
  getAll(): IDBRequest<unknown[]>;
  delete(key: string): IDBRequest;
  clear(): IDBRequest;
}
interface IDBTransaction {
  readonly error: { name: string; message: string } | null;
  oncomplete: (() => void) | null;
  onerror: (() => void) | null;
  onabort: (() => void) | null;
  objectStore(name: string): IDBObjectStore;
}
interface IDBDatabase {
  readonly objectStoreNames: { contains(name: string): boolean };
  createObjectStore(name: string, options?: { keyPath?: string }): IDBObjectStore;
  transaction(stores: string[], mode?: IDBTransactionMode): IDBTransaction;
  close(): void;
}
interface IDBFactory {
  open(name: string, version?: number): IDBOpenDBRequest;
  deleteDatabase(name: string): IDBOpenDBRequest;
}
