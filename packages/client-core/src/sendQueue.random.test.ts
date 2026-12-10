// SPDX-License-Identifier: AGPL-3.0-only

import { afterEach, describe, expect, it, vi } from "vitest";

import { newIdempotencyKey, resetWeakKeyWarning, usableIdempotencyKey } from "./sendQueue";

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  resetWeakKeyWarning();
});

describe("newIdempotencyKey with an injected Random", () => {
  it("uses the host's uuid and never warns", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => undefined);
    vi.stubGlobal("crypto", undefined);
    const key = newIdempotencyKey({ uuid: () => "11111111-2222-3333-4444-555555555555" });
    expect(key).toBe("send-11111111-2222-3333-4444-555555555555");
    expect(usableIdempotencyKey(key)).toBe(true);
    expect(warn).not.toHaveBeenCalled();
  });

  it("without one and without any crypto, falls back and warns once per process", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => undefined);
    vi.stubGlobal("crypto", undefined);
    const a = newIdempotencyKey();
    const b = newIdempotencyKey();
    expect(a).not.toBe(b);
    expect(usableIdempotencyKey(a)).toBe(true);
    expect(warn).toHaveBeenCalledTimes(1);
    expect(String(warn.mock.calls[0]?.[0])).toMatch(/weaker/);
  });

  it("does not warn when the runtime has a CSPRNG", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => undefined);
    vi.stubGlobal("crypto", { randomUUID: () => "u-1" });
    expect(newIdempotencyKey()).toBe("send-u-1");
    expect(warn).not.toHaveBeenCalled();
  });
});
