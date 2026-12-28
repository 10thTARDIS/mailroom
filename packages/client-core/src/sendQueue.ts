// SPDX-License-Identifier: AGPL-3.0-only

// A SEND THAT COULD NOT REACH THE SERVER, held for replay (#62 — offline compose).
//
// Everything else in the offline queue is an INTENT DELTA on an object the server
// already has: `Email/set` with `{"keywords/$seen": true}` twice is the same as once,
// so the runner can replay it freely and the only question is whether it ever lands.
// A send is not that. It CREATES two objects and hands bytes to an MTA, and the
// failure that makes a retry necessary is precisely the one that cannot be
// distinguished from success:
//
//     client ──── EmailSubmission/set ───▶ server: submission created, send scheduled
//            ◀╌╌╌╌╌╌ response lost ╌╌╌╌╌╌
//
// The laptop closed, the proxy timed out, the tunnel dropped. The client saw a
// transport error and knows nothing about what the server did. It must retry — and a
// naive retry sends the message a second time.
//
// So a queued send carries an IDEMPOTENCY KEY, generated once when the user hits
// Send and reused by every replay of that one action. The server records it on the
// submission under a per-user unique index and answers a repeat with the SUBMISSION
// IT ALREADY MADE (internal/store/submissions.go CreateSubmission), so the retry
// above resolves to "already done" instead of a second message.
//
// TWO PHASES, and the boundary is durable. RFC 8620 resolves result references only
// for top-level arguments, so the submission's `emailId` cannot back-reference the
// `Email/set` that created the draft (internal/api/request.go resolveReferences) —
// the draft id has to come back to the client first. `draftId` below is where it is
// written, INTO THE QUEUED ACTION, before the submission is attempted. A replay that
// finds it set skips phase 1 rather than creating a second draft.
//
// The process can also die after the draft is created but before `draftId` is
// persisted. A phone ends apps all the time, so the draft carries the same key
// (#306, `keyedDraft` below): the replay gets the draft that is there. A server
// older than 2.5 ignores the key and makes a second DRAFT, which can be seen and
// deleted. It never sends twice.
//
// Attachments are referenced, not held here: an uploaded one by its `blobId`, which is
// a real server-side row that nothing reclaims while it is unreferenced
// (internal/purge reclaims only the blobs of purged messages), and one that still has
// to be uploaded by the host's own name for it (`files` below, #306). The queue never
// holds message bytes, only the small JSON envelope below.

import type { BlobId, Id, PatchObject } from "./jmap/types";
import type { Random } from "./host";

/** A file of a queued message that the host keeps and the server does not have yet. */
export interface QueuedFile {
  /** The host's own name for the bytes. */
  key: string;
  name: string;
  type: string;
}

/**
 * The files a host keeps for messages that wait (#306). Without it only files that
 * were uploaded before can be sent.
 */
export interface OutgoingFiles {
  /** Uploads the bytes to `accountId`, the account the message is from, and to no
   * other. Null when the host does not have them any more. Throws
   * `JmapTransportError` when the server could not be reached, and
   * `FileRefusedError` when it said no. */
  upload(file: QueuedFile, accountId: Id): Promise<{ blobId: BlobId } | null>;
}

/** The server will not take this file, however often it is asked. */
export class FileRefusedError extends Error {
  override name = "FileRefusedError";
}

/**
 * A send waiting to be replayed. Stored as the `payload` of a queued action whose
 * entity is `EmailSubmission`.
 */
export interface QueuedSend {
  /** The `Email/set` create arguments for the draft, replayed verbatim. */
  draft: Record<string, unknown>;
  /**
   * The server-assigned draft id, once phase 1 has landed. Non-null means the
   * draft EXISTS and must not be created again.
   */
  draftId: Id | null;
  /** False for a "save draft" that never reached the server: phase 2 is skipped. */
  submit: boolean;
  /** Files to upload before the draft is made, in order. Each one that is uploaded
   * moves into `draft.attachments`, and that is written down before the next. */
  files?: QueuedFile[];
  /** The subject, so the toast that eventually reports the send can name the message
   * the user wrote minutes or hours earlier. */
  subject: string;
  /** Passed through to `EmailSubmission/set` when set (see MailActions.sendMessage). */
  identityId?: Id;
  /** Send Later's absolute instant, resolved when the user acted — not at drain time. */
  sendAt?: string;
  /** The key that makes a replay safe. Generated once per send; never regenerated. */
  idempotencyKey: string;
  /** SEND & ARCHIVE (#648): passed through to `EmailSubmission/set` as
   * `archiveOnSuccess`, so a held send archives its conversation only once the
   * server has actually sent it — the same rule as an immediate send. */
  archiveOnSuccess?: Id[];
  /** ENCRYPT (#47, ADR-038): passed through to `EmailSubmission/set` as `encrypt`.
   * ⚠ Carried so a send held while offline is STILL encrypted when it replays: a
   * queued send that lost this flag would go out in the clear. */
  encrypt?: boolean;
}

/**
 * The server's bound on an idempotency key
 * (`submissions_idempotency_key_bounded`, migration 00025). A key outside it is
 * REFUSED rather than trimmed — a truncated key could collide with another
 * action's and suppress a real send — so the generator below must stay inside it.
 */
export const KEY_MIN = 8;
export const KEY_MAX = 200;

/**
 * A fresh idempotency key for one send.
 *
 * Randomness, not a counter: two tabs of the same account share the queue's
 * storage but not its module state, and a counter would have them minting the same
 * key for different messages — which the server would read as a replay and answer
 * by suppressing the second send. Silently losing mail is the worst failure this
 * file can produce, so the key is drawn from the CSPRNG when there is one.
 *
 * The fallback is for a plain-http context, where `crypto.randomUUID` is absent
 * (it requires a secure context). It is weaker, and it is still per-send unique in
 * practice; the alternative — refusing to queue the send at all — would lose the
 * message for certain rather than probably.
 */
export function newIdempotencyKey(random?: Random): string {
  if (random) return `send-${random.uuid()}`;
  const c: Crypto | undefined = globalThis.crypto;
  if (typeof c?.randomUUID === "function") return `send-${c.randomUUID()}`;
  if (typeof c?.getRandomValues === "function") {
    const bytes = c.getRandomValues(new Uint8Array(16));
    let hex = "";
    for (const b of bytes) hex += b.toString(16).padStart(2, "0");
    return `send-${hex}`;
  }
  warnWeakKeysOnce();
  return `send-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}-${Math.random().toString(36).slice(2, 12)}`;
}

let warnedWeakKeys = false;

/** Said once per process, when the host gave no `Random` and the runtime has no
 * CSPRNG either, so a key is drawn from `Math.random` (ADR-060 section 2). */
function warnWeakKeysOnce(): void {
  if (warnedWeakKeys) return;
  warnedWeakKeys = true;
  console.warn(
    "mailroom: no Random was supplied and this runtime has no crypto; idempotency keys are weaker than usual. Pass a Random (uuid()) to the actions.",
  );
}

/** @internal Test hook: lets the once-per-process warning be observed again. */
export function resetWeakKeyWarning(): void {
  warnedWeakKeys = false;
}

/** True when `key` is one the server will accept. */
export function usableIdempotencyKey(key: string): boolean {
  return key.length >= KEY_MIN && key.length <= KEY_MAX;
}

/**
 * The `Email/set` create of a send's draft. It carries the send's own key: a
 * repeated create then gets the first draft, and the server keeps the keys of
 * drafts and of sends apart.
 */
export function keyedDraft(send: QueuedSend): Record<string, unknown> {
  return { ...send.draft, idempotencyKey: send.idempotencyKey };
}

/** Reads a queued action's payload back as a send, or null if it is not one. */
export function asQueuedSend(payload: PatchObject | null): QueuedSend | null {
  if (!payload || typeof payload !== "object") return null;
  const p = payload as Partial<QueuedSend>;
  if (typeof p.draft !== "object" || p.draft === null) return null;
  if (typeof p.idempotencyKey !== "string" || !usableIdempotencyKey(p.idempotencyKey)) return null;
  return {
    draft: p.draft as Record<string, unknown>,
    draftId: typeof p.draftId === "string" && p.draftId !== "" ? p.draftId : null,
    submit: p.submit !== false,
    subject: typeof p.subject === "string" ? p.subject : "",
    ...(typeof p.identityId === "string" ? { identityId: p.identityId } : {}),
    ...(typeof p.sendAt === "string" ? { sendAt: p.sendAt } : {}),
    idempotencyKey: p.idempotencyKey,
    ...(Array.isArray(p.archiveOnSuccess) &&
    p.archiveOnSuccess.length > 0 &&
    p.archiveOnSuccess.every((id) => typeof id === "string")
      ? { archiveOnSuccess: p.archiveOnSuccess }
      : {}),
    ...(p.encrypt === true ? { encrypt: true } : {}),
    ...(Array.isArray(p.files) && p.files.length > 0 ? { files: p.files.filter(isQueuedFile) } : {}),
  };
}

function isQueuedFile(f: unknown): f is QueuedFile {
  const v = f as Partial<QueuedFile> | null;
  return typeof v?.key === "string" && typeof v.name === "string" && typeof v.type === "string";
}

/** The send once `file`, the first of its files, was uploaded. */
export function withUploaded(send: QueuedSend, file: QueuedFile, blobId: BlobId): QueuedSend {
  const { files = [], ...rest } = send;
  const left = files.slice(1);
  const had = Array.isArray(send.draft["attachments"]) ? (send.draft["attachments"] as unknown[]) : [];
  return {
    ...rest,
    draft: { ...send.draft, attachments: [...had, { blobId, name: file.name, type: file.type }] },
    ...(left.length > 0 ? { files: left } : {}),
  };
}
