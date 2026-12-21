// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE NEGATIVE CONTROL FOR THE DIGEST'S ISOLATION TEST (#334).
//
// DigestView.test.tsx says every message frame is sandboxed. A check that cannot
// fail says nothing, so this file renders the same digest with the sandbox
// constant the reading pane gives its frames replaced by a deliberately unsafe
// one (a frame that keeps its origin), and requires the same checker to go red.
// If this file ever passes with an EMPTY problem list, the checker has stopped
// seeing sandboxes.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

import { DIGEST_IDS, frameProblems, seedDigest, store } from "./digestFixture";

const client = {
  fetchInlineImage: vi.fn(async () => new Blob([])),
  imageProxyEnabled: () => false,
  blobUrl: (blobId: string) => `/jmap/download/A/${blobId}`,
  fetchProxiedImage: vi.fn(async () => null),
};
const sync = { loadEmails: vi.fn(async () => undefined) };
const actions = new Proxy({}, { get: () => vi.fn(async () => true) });

vi.mock("../../state", () => ({
  useApp: () => ({ client, actions, sync, pushToast: vi.fn() }),
  useMailState: () => useSyncExternalStore(store.subscribe, store.getState),
}));
vi.mock("../shellContext", () => ({ useShell: () => ({ openViewer: vi.fn(), paneLayout: "right" }) }));
vi.mock("../messageDocument", async (orig) => ({
  ...(await orig<object>()),
  MESSAGE_SANDBOX: "allow-scripts allow-same-origin",
}));

import { DigestView } from "./DigestView";

let host: HTMLElement;
let root: Root;

beforeEach(() => {
  seedDigest();
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

describe("the isolation check against a deliberately unsandboxed digest", () => {
  it("goes red: every HTML frame is reported as keeping its origin", async () => {
    await act(async () => {
      root.render(<DigestView title="Newsletters" ids={DIGEST_IDS} partial={null} onSetRead={() => {}} onArchive={() => {}} onClose={() => {}} />);
    });
    const bad = frameProblems(document);
    expect(bad).toContain("frame 1 sandbox allows allow-same-origin");
    expect(bad).toContain("frame 2 sandbox allows allow-same-origin");
  });
});
