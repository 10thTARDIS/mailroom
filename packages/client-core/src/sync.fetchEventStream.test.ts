// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import type { AuthProvider, HttpTransport } from "./host";
import { fetchEventStream } from "./sync";

const enc = new TextEncoder();

/** A Response whose body yields the given chunks, then stays open until
 * cancelled (like a live stream) when `hold` is set. */
function streamResponse(chunks: string[], hold = false) {
  const state = { cancelled: false };
  let i = 0;
  const body = {
    getReader: () => ({
      read: async (): Promise<{ done: boolean; value?: Uint8Array }> => {
        if (i < chunks.length) return { done: false, value: enc.encode(chunks[i++] ?? "") };
        if (hold) await new Promise(() => undefined);
        return { done: true };
      },
      cancel: async () => {
        state.cancelled = true;
      },
    }),
  };
  const res = { ok: true, status: 200, type: "basic", headers: new Headers(), body } as unknown as Response;
  return { res, state };
}

const bearer: AuthProvider = {
  mode: "bearer",
  headers: async () => ({ Authorization: "Bearer tok" }),
  onUnauthorized: async () => "signedOut",
};

function collect() {
  const events: string[] = [];
  return {
    events,
    handlers: {
      onOpen: () => events.push("open"),
      onState: (d: string) => events.push(`state:${d}`),
      onError: () => events.push("error"),
    },
  };
}

const tick = () => new Promise((r) => setTimeout(r, 20));

describe("fetchEventStream", () => {
  it("parses state events across chunks, including one split mid-line, and sends the auth headers", async () => {
    const { res } = streamResponse([
      ": ping\n\nevent: state\nda",
      'ta: {"a":1}\n\nevent: sta',
      'te\ndata: {"b":\n',
      "data: 2}\r\n\r\nevent: other\ndata: ignored\n\n",
    ]);
    let seenInit: RequestInit | undefined;
    const transport: HttpTransport = {
      fetch: async (_u, init) => {
        seenInit = init;
        return res;
      },
    };
    const c = collect();
    const ch = fetchEventStream(transport, bearer, { retryMs: 1_000_000, origin: "https://mail.example.com" })("https://mail.example.com/jmap/eventsource/", c.handlers);
    await tick();
    ch?.close();
    expect(c.events.slice(0, 3)).toEqual(["open", 'state:{"a":1}', 'state:{"b":\n2}']);
    expect(c.events).not.toContain("state:ignored");
    expect((seenInit?.headers as Record<string, string>).Authorization).toBe("Bearer tok");
    expect((seenInit?.headers as Record<string, string>).Accept).toBe("text/event-stream");
    expect(seenInit && "credentials" in seenInit).toBe(false);
  });

  it("stops delivering and cancels the stream on close(), even if a chunk arrives late", async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => (release = r));
    let step = 0;
    const state = { cancelled: false };
    const res = {
      ok: true,
      status: 200,
      type: "basic",
      headers: new Headers(),
      body: {
        getReader: () => ({
          read: async (): Promise<{ done: boolean; value?: Uint8Array }> => {
            if (step++ === 0) return { done: false, value: enc.encode("event: state\ndata: 1\n\n") };
            await gate; // a chunk that lands after close()
            return { done: false, value: enc.encode("event: state\ndata: 2\n\n") };
          },
          cancel: async () => {
            state.cancelled = true;
          },
        }),
      },
    } as unknown as Response;
    const c = collect();
    const ch = fetchEventStream({ fetch: async () => res }, bearer, { retryMs: 1_000_000, origin: "https://mail.example.com" })("https://mail.example.com/s", c.handlers);
    await tick();
    expect(c.events).toEqual(["open", "state:1"]);
    ch?.close();
    release();
    await tick();
    expect(c.events).toEqual(["open", "state:1"]);
    expect(state.cancelled).toBe(true);
  });

  it("reports an error when the stream ends, and reconnects until closed", async () => {
    let n = 0;
    const transport: HttpTransport = {
      fetch: async () => {
        n++;
        return streamResponse(["event: state\ndata: x\n\n"]).res;
      },
    };
    const c = collect();
    const ch = fetchEventStream(transport, bearer, { retryMs: 5, origin: "https://mail.example.com" })("https://mail.example.com/s", c.handlers);
    await new Promise((r) => setTimeout(r, 60));
    ch?.close();
    const after = n;
    await new Promise((r) => setTimeout(r, 30));
    expect(after).toBeGreaterThan(1);
    expect(n).toBe(after);
    expect(c.events).toContain("error");
  });
});
